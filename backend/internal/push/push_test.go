package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
)

// device is a browser with a subscription: it can decrypt what it is sent.
type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) device {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	return device{key: key, auth: auth}
}

func (d device) subscription(endpoint, userID string) domain.PushSubscription {
	return domain.PushSubscription{
		Endpoint:  endpoint,
		UserID:    userID,
		SessionID: "session of " + userID,
		P256dh:    base64.RawURLEncoding.EncodeToString(d.key.PublicKey().Bytes()),
		Auth:      base64.RawURLEncoding.EncodeToString(d.auth),
	}
}

// decrypt reads an aes128gcm body as RFC 8291 has browsers do it.
func (d device) decrypt(t *testing.T, body []byte) payload {
	t.Helper()
	salt, sender, sealed := body[:16], body[21:21+65], body[21+65:]
	pub, err := ecdh.P256().NewPublicKey(sender)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := d.key.ECDH(pub)
	if err != nil {
		t.Fatal(err)
	}
	info := "WebPush: info\x00" + string(d.key.PublicKey().Bytes()) + string(sender)
	ikm, _ := hkdf.Key(sha256.New, secret, d.auth, info, 32)
	key, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, sealed, nil)
	if err != nil {
		t.Fatalf("decrypting: %v", err)
	}
	var p payload
	if err := json.Unmarshal(bytes.TrimSuffix(bytes.TrimRight(plain, "\x00"), []byte{2}), &p); err != nil {
		t.Fatalf("payload %q: %v", plain, err)
	}
	return p
}

// service stands in for the push services, answering by endpoint path.
type service struct {
	mu     sync.Mutex
	status map[string]int
	// settlesAfter is how many pushes a path answers with its status before
	// accepting them; 0 means it never does.
	settlesAfter map[string]int
	tries        map[string]int
	got          map[string][]byte
	header       http.Header
}

func (s *service) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.got == nil {
		s.got = map[string][]byte{}
		s.tries = map[string]int{}
	}
	s.tries[r.URL.Path]++
	s.got[r.URL.Path] = body
	s.header = r.Header
	status := s.status[r.URL.Path]
	if after := s.settlesAfter[r.URL.Path]; status == 0 || after > 0 && s.tries[r.URL.Path] > after {
		status = http.StatusCreated
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: http.NoBody, Request: r}, nil
}

func setup(t *testing.T, svc *service) (*Notifier, *store.Store, domain.Chat) {
	t.Helper()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, chat := signUp(t, st, "nico")
	keys, err := EnsureKeys(t.Context(), st)
	if err != nil {
		t.Fatal(err)
	}
	return &Notifier{Store: st, Keys: keys, Subject: "https://example.com", Client: &http.Client{Transport: svc}}, st, chat
}

// signUp creates a user who is signed in for an hour.
func signUp(t *testing.T, st *store.Store, name string) (domain.User, domain.Chat) {
	t.Helper()
	user, chat, err := st.CreateUser(t.Context(), name, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateSession(t.Context(), user.ID, "session of "+user.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	return user, chat
}

func save(t *testing.T, st *store.Store, subs ...domain.PushSubscription) {
	t.Helper()
	for _, sub := range subs {
		if err := st.SavePushSubscription(t.Context(), sub); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNotifiesOwnersDevices(t *testing.T) {
	svc := &service{}
	n, st, chat := setup(t, svc)
	other, _ := signUp(t, st, "someone else")
	android, iphone, theirs := newDevice(t), newDevice(t), newDevice(t)
	save(t, st,
		android.subscription("https://fcm.googleapis.com/fcm/send/android", chat.UserID),
		iphone.subscription("https://web.push.apple.com/iphone", chat.UserID),
		theirs.subscription("https://web.push.apple.com/theirs", other.ID),
	)

	n.Notify(chat.ID, Notification{Title: "Claude", Body: "All **done**, see [the log](https://x.test)."})
	n.Wait()

	if len(svc.got) != 2 {
		t.Fatalf("pushed to %d devices, want the owner's 2", len(svc.got))
	}
	want := payload{Title: "Claude", Body: "All done, see the log.", URL: "/chats/" + chat.ID}
	if got := android.decrypt(t, svc.got["/fcm/send/android"]); got != want {
		t.Errorf("android got %+v", got)
	}
	if got := iphone.decrypt(t, svc.got["/iphone"]); got != want {
		t.Errorf("iphone got %+v", got)
	}
	if auth := svc.header.Get("Authorization"); !strings.HasPrefix(auth, "vapid t=") || !strings.Contains(auth, "k="+n.Keys.Public) {
		t.Errorf("authorization = %q", auth)
	}
	if svc.header.Get("Urgency") != "high" || svc.header.Get("TTL") != "86400" {
		t.Errorf("headers = %v", svc.header)
	}
}

// Android is reported not to get messages padded to webpush's default of 4096 bytes.
// 2820 is the limit web-push-php keeps to for them.
func TestMessagesAreSmallEnoughForAndroid(t *testing.T) {
	svc := &service{}
	n, st, chat := setup(t, svc)
	d := newDevice(t)
	save(t, st, d.subscription("https://fcm.googleapis.com/a", chat.UserID))
	// "<" takes the most bytes in JSON, as \u003c.
	for _, body := range []string{"hi", strings.Repeat("<", 1000), strings.Repeat("🔔", 1000)} {
		n.Notify(chat.ID, Notification{Title: "Claude needs your approval", Body: body})
		n.Wait()
		sent := svc.got["/a"]
		if got := d.decrypt(t, sent); got.Body != preview(body) {
			t.Errorf("got %q", got.Body)
		}
		if len(sent) > 2820 {
			t.Errorf("a %d byte message was sent as %d bytes", len(body), len(sent))
		}
		if body == "hi" && len(sent) > 300 {
			t.Errorf("a short message was padded to %d bytes", len(sent))
		}
	}
}

func TestSkipsWatchedChats(t *testing.T) {
	svc := &service{}
	n, st, chat := setup(t, svc)
	save(t, st, newDevice(t).subscription("https://web.push.apple.com/a", chat.UserID))
	n.Watching = func(id string) bool { return id == chat.ID }
	n.Notify(chat.ID, Notification{Title: "Claude"})
	n.Wait()
	if len(svc.got) != 0 {
		t.Fatal("a chat on screen should not notify")
	}
}

func TestForgetsExpiredDevices(t *testing.T) {
	svc := &service{status: map[string]int{"/gone": http.StatusGone, "/busy": http.StatusTooManyRequests}}
	n, st, chat := setup(t, svc)
	n.now = func() time.Time { return time.Now().Add(settling) }
	for _, path := range []string{"gone", "busy", "ok"} {
		save(t, st, newDevice(t).subscription("https://web.push.apple.com/"+path, chat.UserID))
	}
	n.Notify(chat.ID, Notification{Title: "Claude"})
	n.Wait()

	subs, err := st.ChatPushSubscriptions(context.Background(), chat.ID, time.Now())
	if err != nil || len(subs) != 2 {
		t.Fatalf("subscriptions = %v, %v, want all but the gone one", subs, err)
	}
	for _, s := range subs {
		if strings.HasSuffix(s.Endpoint, "gone") {
			t.Error("the expired subscription was kept")
		}
	}
}

func TestKeepsNewDevicesThatLookGone(t *testing.T) {
	defer func(waits []time.Duration) { settlingRetries = waits }(settlingRetries)
	settlingRetries = []time.Duration{time.Millisecond, time.Millisecond}
	svc := &service{
		status:       map[string]int{"/soon": http.StatusGone, "/later": http.StatusGone},
		settlesAfter: map[string]int{"/soon": 2},
	}
	n, st, chat := setup(t, svc)
	soon := newDevice(t)
	save(t, st,
		soon.subscription("https://fcm.googleapis.com/soon", chat.UserID),
		newDevice(t).subscription("https://fcm.googleapis.com/later", chat.UserID),
	)
	n.Notify(chat.ID, Notification{Title: "Claude", Body: "hi"})
	n.Wait()

	if svc.tries["/soon"] != 3 || svc.tries["/later"] != 3 {
		t.Errorf("tries = %v, want 3 each", svc.tries)
	}
	if got := soon.decrypt(t, svc.got["/soon"]); got.Body != "hi" {
		t.Errorf("the retry sent %+v", got)
	}
	if subs, err := st.ChatPushSubscriptions(t.Context(), chat.ID, time.Now()); err != nil || len(subs) != 2 {
		t.Errorf("subscriptions = %v, %v, want both kept", subs, err)
	}
}

func TestSignedOutDevicesGetNothing(t *testing.T) {
	svc := &service{}
	n, st, chat := setup(t, svc)
	save(t, st, newDevice(t).subscription("https://web.push.apple.com/a", chat.UserID))

	n.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	n.Notify(chat.ID, Notification{Title: "Claude"})
	n.Wait()
	if len(svc.got) != 0 {
		t.Error("notified a device whose session expired")
	}

	n.now = nil
	if err := st.DeleteSession(t.Context(), "session of "+chat.UserID, time.Now()); err != nil {
		t.Fatal(err)
	}
	// Signing in again must not bring back a device that signed out.
	if err := st.CreateSession(t.Context(), chat.UserID, "session of "+chat.UserID, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	n.Notify(chat.ID, Notification{Title: "Claude"})
	n.Wait()
	if len(svc.got) != 0 {
		t.Error("notified a device that signed out")
	}
}

func TestDeviceMovesToNewUser(t *testing.T) {
	_, st, chat := setup(t, &service{})
	other, otherChat := signUp(t, st, "someone else")
	d := newDevice(t)
	save(t, st, d.subscription("https://web.push.apple.com/a", chat.UserID), d.subscription("https://web.push.apple.com/a", other.ID))
	if subs, _ := st.ChatPushSubscriptions(t.Context(), chat.ID, time.Now()); len(subs) != 0 {
		t.Errorf("the previous user still has %d devices", len(subs))
	}
	if subs, _ := st.ChatPushSubscriptions(t.Context(), otherChat.ID, time.Now()); len(subs) != 1 {
		t.Errorf("the new user has %d devices, want 1", len(subs))
	}
}

func TestKeysAreStable(t *testing.T) {
	n, st, _ := setup(t, &service{})
	again, err := EnsureKeys(t.Context(), st)
	if err != nil || again != n.Keys {
		t.Fatalf("keys changed: %v", err)
	}
}

func TestValidateSubscription(t *testing.T) {
	d := newDevice(t)
	for endpoint, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/x":             true,
		"https://web.push.apple.com/x":                      true,
		"https://updates.push.services.mozilla.com/wpush/x": true,
		"https://wns2-par02p.notify.windows.com/w/?token=x": true,
		"http://fcm.googleapis.com/x":                       false,
		"https://fcm.googleapis.com:8443/x":                 false,
		"https://fcm.googleapis.com@127.0.0.1/x":            false,
		"https://evilpush.apple.com/x":                      false,
		"https://fcm.googleapis.com.evil.test/x":            false,
		"https://169.254.169.254/latest":                    false,
		"":                                                  false,
	} {
		if err := ValidateSubscription(d.subscription(endpoint, "")); (err == nil) != ok {
			t.Errorf("%q: %v", endpoint, err)
		}
	}
	bad := d.subscription("https://web.push.apple.com/x", "")
	bad.Auth = "short"
	if ValidateSubscription(bad) == nil {
		t.Error("accepted a bad auth secret")
	}
	offCurve := d.subscription("https://web.push.apple.com/x", "")
	offCurve.P256dh = base64.RawURLEncoding.EncodeToString(append([]byte{4}, make([]byte, 64)...))
	if ValidateSubscription(offCurve) == nil {
		t.Error("accepted a public key that isn't on the curve")
	}
}

func TestPreview(t *testing.T) {
	for in, want := range map[string]string{
		"## Title\n\nSome `code` and **bold**": "Title Some code and bold",
		"2 * 3 # not a heading":                "2 * 3 # not a heading",
		strings.Repeat("é", 300):               strings.Repeat("é", maxBodyRunes-1) + "…",
	} {
		if got := preview(in); got != want {
			t.Errorf("preview(%q) = %q", in, got)
		}
	}
}
