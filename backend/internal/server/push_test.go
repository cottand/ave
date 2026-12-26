package server

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cottand/ave/internal/config"
	"github.com/cottand/ave/internal/domain"
	"github.com/cottand/ave/internal/store"
	"github.com/cottand/ave/internal/turns"
)

func pushServer(t *testing.T) (*httptest.Server, *store.Store, *turns.Hub, domain.Chat) {
	t.Helper()
	st, err := store.Open(config.Database{Path: filepath.Join(t.TempDir(), "ave.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, chat, err := st.Login(t.Context(), "nico")
	if err != nil {
		t.Fatal(err)
	}
	hub := turns.NewHub()
	srv := httptest.NewServer(New(Options{Store: st, Hub: hub, PushPublicKey: "the-key"}))
	t.Cleanup(srv.Close)
	return srv, st, hub, chat
}

func request(t *testing.T, method, url, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = res.Body.Close() })
	return res
}

// browserSubscription is a PushSubscription as browsers serialize it.
func browserSubscription(t *testing.T, endpoint string) string {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{
		"endpoint":       endpoint,
		"expirationTime": nil,
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestPushKey(t *testing.T) {
	srv, _, _, _ := pushServer(t)
	var got struct{ PublicKey string }
	if err := json.NewDecoder(request(t, "GET", srv.URL+"/api/push/key", "").Body).Decode(&got); err != nil || got.PublicKey != "the-key" {
		t.Fatalf("key = %q, %v", got.PublicKey, err)
	}
}

func TestPushSubscriptionLifecycle(t *testing.T) {
	srv, st, _, chat := pushServer(t)
	const endpoint = "https://web.push.apple.com/device"
	subscribe := srv.URL + "/api/chats/" + chat.ID + "/push/subscriptions"
	devices := func() []domain.PushSubscription {
		t.Helper()
		subs, err := st.ChatPushSubscriptions(t.Context(), chat.ID)
		if err != nil {
			t.Fatal(err)
		}
		return subs
	}

	// Opening a chat registers the device again, which must not add another.
	for range 2 {
		if res := request(t, "PUT", subscribe, browserSubscription(t, endpoint)); res.StatusCode != http.StatusNoContent {
			t.Fatalf("subscribing: %s", res.Status)
		}
	}
	if subs := devices(); len(subs) != 1 || subs[0].Endpoint != endpoint || subs[0].UserID != chat.UserID {
		t.Fatalf("devices = %+v", subs)
	}

	if res := request(t, "DELETE", srv.URL+"/api/push/subscriptions", `{"endpoint":"`+endpoint+`"}`); res.StatusCode != http.StatusNoContent {
		t.Fatalf("unsubscribing: %s", res.Status)
	}
	if subs := devices(); len(subs) != 0 {
		t.Fatalf("devices after unsubscribing = %+v", subs)
	}
}

func TestPushSubscriptionRejects(t *testing.T) {
	srv, st, _, chat := pushServer(t)
	good := browserSubscription(t, "https://web.push.apple.com/device")
	for name, tc := range map[string]struct {
		method, path, body string
		want               int
	}{
		"unknown service":  {"PUT", "/api/chats/" + chat.ID + "/push/subscriptions", browserSubscription(t, "https://127.0.0.1/admin"), http.StatusBadRequest},
		"no keys":          {"PUT", "/api/chats/" + chat.ID + "/push/subscriptions", `{"endpoint":"https://web.push.apple.com/device"}`, http.StatusBadRequest},
		"not JSON":         {"PUT", "/api/chats/" + chat.ID + "/push/subscriptions", `nope`, http.StatusBadRequest},
		"unknown chat":     {"PUT", "/api/chats/chat_nope/push/subscriptions", good, http.StatusNotFound},
		"delete with none": {"DELETE", "/api/push/subscriptions", `{}`, http.StatusBadRequest},
	} {
		if res := request(t, tc.method, srv.URL+tc.path, tc.body); res.StatusCode != tc.want {
			t.Errorf("%s: got %s, want %d", name, res.Status, tc.want)
		}
	}
	if subs, _ := st.ChatPushSubscriptions(t.Context(), chat.ID); len(subs) != 0 {
		t.Errorf("rejected subscriptions were saved: %+v", subs)
	}
}

// Notifications are sent while nobody streams the chat, so a page that closes
// its stream must stop counting.
func TestEventStreamCountsAsWatching(t *testing.T) {
	srv, _, hub, chat := pushServer(t)
	if hub.Watched(chat.ID) {
		t.Fatal("watched before anyone opened it")
	}
	ctx, hide := context.WithCancel(t.Context())
	defer hide()
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/chats/"+chat.ID+"/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if !hub.Watched(chat.ID) {
		t.Fatal("not watched while streaming")
	}
	hub.Publish(chat.ID)
	if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || strings.TrimSpace(line) != "event:changed" {
		t.Fatalf("event = %q, %v", line, err)
	}

	hide()
	for deadline := time.Now().Add(5 * time.Second); hub.Watched(chat.ID); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("still watched after the stream closed")
		}
	}
}
