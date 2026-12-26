// Package push sends Web Push notifications to the devices users turned them
// on for: browsers and installed web apps, including on Android and iOS.
package push

import (
	"cmp"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/SherClockHolmes/webpush-go"

	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

const (
	// ttl is how long push services keep a notification for an offline device.
	ttl         = 24 * time.Hour
	sendTimeout = 15 * time.Second
	// maxBodyRunes keeps payloads well under the 4 KB push services accept.
	maxBodyRunes = 240
)

// Notification is what a device shows.
type Notification struct {
	Title string
	Body  string
}

// payload is the JSON the service worker receives.
type payload struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// URL opens when the notification is tapped. It doubles as its tag, so a
	// chat's newer notification replaces its older one.
	URL string `json:"url"`
}

type Notifier struct {
	Store *store.Store
	// Keys identify this server to push services.
	Keys domain.PushKeys
	// Subject is who push services can contact: an https URL or an email.
	Subject string
	// Watching is whether someone has the chat on screen, which needs no
	// notification.
	Watching func(chatID string) bool
	// Client is used to reach push services; nil means a default one.
	Client *http.Client

	wg sync.WaitGroup
}

// EnsureKeys returns the server's VAPID keys, generating them on first use.
// Subscriptions are bound to them, so they must outlive restarts.
func EnsureKeys(ctx context.Context, st *store.Store) (domain.PushKeys, error) {
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return domain.PushKeys{}, err
	}
	return st.EnsurePushKeys(ctx, domain.PushKeys{Public: public, Private: private})
}

// Notify tells the chat's owner on all their devices, in the background,
// unless someone is looking at the chat.
func (n *Notifier) Notify(chatID string, note Notification) {
	if n.Watching != nil && n.Watching(chatID) {
		return
	}
	n.wg.Go(func() {
		// Not tied to the server's context, so that a notification about
		// finished work isn't lost to a shutdown.
		ctx, cancel := context.WithTimeout(context.Background(), sendTimeout)
		defer cancel()
		n.send(ctx, chatID, note)
	})
}

// Wait blocks until notifications being sent are done.
func (n *Notifier) Wait() {
	n.wg.Wait()
}

func (n *Notifier) send(ctx context.Context, chatID string, note Notification) {
	log := slog.With("chat", chatID)
	subs, err := n.Store.ChatPushSubscriptions(ctx, chatID)
	if err != nil {
		log.Error("loading push subscriptions", "err", err)
		return
	}
	p := payload{Title: note.Title, Body: preview(note.Body), URL: "/chats/" + chatID}
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Go(func() {
			// Endpoints are secret: anyone who has one can try to push to it.
			log := log.With("service", host(sub.Endpoint))
			gone, err := n.sendTo(ctx, sub, p)
			if gone {
				log.Info("push subscription expired")
				err = n.Store.DeletePushSubscription(ctx, sub.Endpoint)
			}
			if err != nil {
				log.Warn("sending push notification", "err", err)
			}
		})
	}
	wg.Wait()
}

// sendTo delivers to one device. gone means its subscription no longer exists.
func (n *Notifier) sendTo(ctx context.Context, sub domain.PushSubscription, p payload) (gone bool, err error) {
	// Encoded per device, since webpush appends its padding to the slice.
	body, err := json.Marshal(p)
	if err != nil {
		return false, err
	}
	res, err := webpush.SendNotificationWithContext(ctx, body, &webpush.Subscription{
		Endpoint: sub.Endpoint,
		Keys:     webpush.Keys{P256dh: sub.P256dh, Auth: sub.Auth},
	}, &webpush.Options{
		HTTPClient:      cmp.Or(n.Client, defaultClient),
		Subscriber:      strings.TrimPrefix(n.Subject, "mailto:"),
		TTL:             int(ttl.Seconds()),
		Urgency:         webpush.UrgencyHigh,
		VAPIDPublicKey:  n.Keys.Public,
		VAPIDPrivateKey: n.Keys.Private,
	})
	if err != nil {
		// The client's errors quote the whole URL.
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return false, err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return true, nil
	case res.StatusCode >= 300:
		reason, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return false, fmt.Errorf("push service answered %s: %s", res.Status, strings.TrimSpace(string(reason)))
	}
	return false, nil
}

// defaultClient doesn't follow redirects, which could lead away from the push
// services ValidateSubscription allows.
var defaultClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// services are the push services of the major browsers. A leading dot matches
// subdomains.
var services = []string{
	"fcm.googleapis.com",         // Chrome and others based on it, including on Android
	".push.apple.com",            // Safari, and every browser on iOS
	".push.services.mozilla.com", // Firefox
	".notify.windows.com",        // Edge on Windows
}

// ValidateSubscription checks a subscription sent by a browser. Endpoints are
// limited to known push services, since the server makes requests to them.
func ValidateSubscription(sub domain.PushSubscription) error {
	u, err := url.Parse(sub.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || !knownService(u.Hostname()) {
		return errors.New("endpoint is not a supported push service")
	}
	// Encrypting to a key that isn't on the curve would fail on every send.
	key, err := decodeKey(sub.P256dh)
	if err == nil {
		_, err = ecdh.P256().NewPublicKey(key)
	}
	if err != nil {
		return errors.New("keys.p256dh is not a P-256 public key")
	}
	if key, err := decodeKey(sub.Auth); err != nil || len(key) != 16 {
		return errors.New("keys.auth must be 16 bytes")
	}
	return nil
}

func knownService(host string) bool {
	host = strings.ToLower(host)
	for _, s := range services {
		if host == s || strings.HasPrefix(s, ".") && strings.HasSuffix(host, s) {
			return true
		}
	}
	return false
}

func decodeKey(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func host(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Host
}

var (
	markdownLink   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	markdownMarker = regexp.MustCompile("(?m)^\\s*(?:#{1,6}|>)\\s+|\\*\\*|`+")
)

// preview is a message as a notification shows it: on one line, without the
// most common markdown, and cut short.
func preview(text string) string {
	text = markdownLink.ReplaceAllString(text, "$1")
	text = markdownMarker.ReplaceAllString(text, "")
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > maxBodyRunes {
		text = strings.TrimSpace(string(r[:maxBodyRunes-1])) + "…"
	}
	return text
}
