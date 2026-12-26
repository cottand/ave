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
	sendTimeout = 30 * time.Second
	// settling is how long a new subscription is kept even if its push service
	// says it is gone. FCM does so now and then in a subscription's first
	// seconds, and then accepts it.
	settling = time.Minute
	// recordOverhead is what encryption adds to a payload: 86 bytes of header,
	// a delimiter and a 16 byte tag.
	recordOverhead = 86 + 1 + 16
	// maxBodyRunes keeps payloads well under the 4 KB push services accept.
	maxBodyRunes = 240
)

// settlingRetries are the waits between tries for a settling subscription.
var settlingRetries = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}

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

	// now is replaced by tests; nil means time.Now.
	now func() time.Time
	wg  sync.WaitGroup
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
	subs, err := n.Store.ChatPushSubscriptions(ctx, chatID, n.time())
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
			if gone && n.settling(sub) {
				gone, err = n.retry(ctx, sub, p)
				if gone {
					log.Warn("push service doesn't know a new subscription yet")
					return
				}
			}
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

// settling is whether a subscription is too new to believe that it is gone.
func (n *Notifier) settling(sub domain.PushSubscription) bool {
	return n.time().Sub(sub.CreatedAt) < settling
}

func (n *Notifier) time() time.Time {
	if n.now != nil {
		return n.now()
	}
	return time.Now()
}

// retry sends to a settling subscription until its push service knows it.
func (n *Notifier) retry(ctx context.Context, sub domain.PushSubscription, p payload) (gone bool, err error) {
	for _, wait := range settlingRetries {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return true, nil
		}
		if gone, err = n.sendTo(ctx, sub, p); !gone {
			return false, err
		}
	}
	return true, nil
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
		HTTPClient: cmp.Or(n.Client, defaultClient),
		Subscriber: strings.TrimPrefix(n.Subject, "mailto:"),
		TTL:        int(ttl.Seconds()),
		// Without a size, webpush pads every message to 4096 bytes, which
		// Android doesn't get: Firefox's service refuses them, and Chrome is
		// reported to drop them silently. This fits the message, unpadded.
		RecordSize:      uint32(len(body) + recordOverhead),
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
