package server

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
)

const pushRoute = "/api/push/subscriptions"

// browserSubscription is a PushSubscription as browsers serialize it.
func browserSubscription(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]any{
		"endpoint":       endpoint,
		"expirationTime": nil,
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		},
	}
}

// devices are the endpoints that get a chat's notifications.
func devices(t *testing.T, st *store.Store, chatID string) string {
	t.Helper()
	subs, err := st.ChatPushSubscriptions(t.Context(), chatID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var endpoints []string
	for _, s := range subs {
		endpoints = append(endpoints, s.Endpoint)
	}
	return strings.Join(endpoints, " ")
}

func TestPushSubscriptions(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub(), allowSignup: true, pushPublicKey: "the-key"})
	const phone = "https://web.push.apple.com/phone"

	for _, tc := range [][2]string{{"GET", "/api/push/key"}, {"PUT", pushRoute}, {"DELETE", pushRoute}} {
		if w := request(r, tc[0], tc[1], browserSubscription(t, phone), nil); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out = %d", tc[0], tc[1], w.Code)
		}
	}

	nico, nicoCookie := signUp(t, r, "nico", "correct horse")
	mallory, malloryCookie := signUp(t, r, "mallory", "battery staple")
	if w := request(r, "GET", "/api/push/key", nil, nicoCookie); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"publicKey":"the-key"`) {
		t.Fatalf("key = %d %s", w.Code, w.Body)
	}

	// Opening a chat registers the device again, which must not add another.
	for range 2 {
		if w := request(r, "PUT", pushRoute, browserSubscription(t, phone), nicoCookie); w.Code != http.StatusNoContent {
			t.Fatalf("subscribing = %d %s", w.Code, w.Body)
		}
	}
	if got := devices(t, st, nico.ChatID); got != phone {
		t.Fatalf("devices = %q", got)
	}
	if got := devices(t, st, mallory.ChatID); got != "" {
		t.Fatalf("another user's devices = %q", got)
	}

	// Another user can't turn off a device that isn't theirs.
	request(r, "DELETE", pushRoute, map[string]string{"endpoint": phone}, malloryCookie)
	if got := devices(t, st, nico.ChatID); got != phone {
		t.Fatalf("devices after another user's delete = %q", got)
	}
	if w := request(r, "DELETE", pushRoute, map[string]string{"endpoint": phone}, nicoCookie); w.Code != http.StatusNoContent {
		t.Fatalf("unsubscribing = %d", w.Code)
	}
	if got := devices(t, st, nico.ChatID); got != "" {
		t.Fatalf("devices after unsubscribing = %q", got)
	}
}

func TestSigningOutStopsPush(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub()})
	me, phone := signUp(t, r, "nico", "correct horse")
	_, laptop := signIn(t, r, "nico", "correct horse")
	request(r, "PUT", pushRoute, browserSubscription(t, "https://web.push.apple.com/phone"), phone)
	request(r, "PUT", pushRoute, browserSubscription(t, "https://web.push.apple.com/laptop"), laptop)

	if w := request(r, "POST", "/api/logout", nil, phone); w.Code != http.StatusNoContent {
		t.Fatalf("logout = %d", w.Code)
	}
	if got := devices(t, st, me.ChatID); got != "https://web.push.apple.com/laptop" {
		t.Fatalf("devices after signing out on the phone = %q", got)
	}
}

func TestPushSubscriptionRejects(t *testing.T) {
	st := testStore(t)
	r := testAPI(&handlers{store: st, hub: turns.NewHub()})
	me, cookie := signUp(t, r, "nico", "correct horse")
	for name, tc := range map[string]struct {
		method string
		body   any
	}{
		"unknown service":  {"PUT", browserSubscription(t, "https://127.0.0.1/admin")},
		"no keys":          {"PUT", map[string]string{"endpoint": "https://web.push.apple.com/phone"}},
		"not an object":    {"PUT", "nope"},
		"delete with none": {"DELETE", map[string]string{}},
	} {
		if w := request(r, tc.method, pushRoute, tc.body, cookie); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d", name, w.Code)
		}
	}
	if got := devices(t, st, me.ChatID); got != "" {
		t.Errorf("rejected subscriptions were saved: %s", got)
	}
}

// Notifications are sent while nobody streams the chat, so a page that closes
// its stream must stop counting.
func TestEventStreamCountsAsWatching(t *testing.T) {
	hub := turns.NewHub()
	r := testAPI(&handlers{store: testStore(t), hub: hub})
	me, cookie := signUp(t, r, "nico", "correct horse")
	srv := httptest.NewServer(r)
	defer srv.Close()
	if hub.Watched(me.ChatID) {
		t.Fatal("watched before anyone opened it")
	}

	ctx, hide := context.WithCancel(t.Context())
	defer hide()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/chats/"+me.ChatID+"/events", nil)
	req.AddCookie(cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if !hub.Watched(me.ChatID) {
		t.Fatal("not watched while streaming")
	}
	hub.Publish(me.ChatID)
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || strings.TrimSpace(line) != "event:changed" {
		t.Fatalf("event = %q, %v", line, err)
	}

	hide()
	for deadline := time.Now().Add(5 * time.Second); hub.Watched(me.ChatID); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still watched after the stream closed")
		}
	}
}
