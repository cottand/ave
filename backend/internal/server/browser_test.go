package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/cottand/ave/internal/browser"
	"github.com/cottand/ave/internal/sandbox/local"
	"github.com/cottand/ave/internal/turns"
)

// fakeBrowser mimics agent-browser's stream server: one frame, then a "got:"
// message for each message it receives.
func fakeBrowser(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(browserMaxInput)
		_ = c.Write(r.Context(), websocket.MessageText, []byte(`{"type":"frame","seq":1}`))
		for {
			_, msg, err := c.Read(r.Context())
			if err != nil {
				return
			}
			_ = c.Write(r.Context(), websocket.MessageText, append([]byte("got:"), msg...))
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

func TestBrowserStreamControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	st := testStore(t)
	hub := turns.NewHub()
	lease := browser.NewLease()
	lease.OnChange = hub.Publish
	h := &handlers{store: st, hub: hub, sandbox: &local.Provider{Root: t.TempDir()}, lease: lease, browserPort: fakeBrowser(t)}
	r := testAPI(h)
	me, cookie := signUp(t, r, "nico", "correct horse")
	srv := httptest.NewServer(r)
	defer srv.Close()

	ws, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/chats/"+me.ChatID+"/browser/stream",
		&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {cookie.String()}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.CloseNow()
	next := func() string {
		t.Helper()
		_, msg, err := ws.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return string(msg)
	}
	write := func(s string) {
		t.Helper()
		if err := ws.Write(ctx, websocket.MessageText, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}

	if got := next(); got != `{"type":"ave.control","held":false,"mine":false}` {
		t.Fatalf("first message = %s", got)
	}
	if got := next(); got != `{"type":"frame","seq":1}` {
		t.Fatalf("frames should be relayed, got %s", got)
	}

	write(`{"type":"input_mouse","x":1}`)
	write(`{"type":"ave.take"}`)
	for {
		got := next()
		if strings.HasPrefix(got, "got:") {
			t.Fatalf("input before taking control reached the browser: %s", got)
		}
		var status browserStatus
		if json.Unmarshal([]byte(got), &status) == nil && status.Mine {
			break
		}
	}
	if !lease.Held(me.ChatID) {
		t.Fatal("taking control should hold the chat's lease")
	}
	write(`{"type":"input_mouse","x":2}`)
	for {
		got := next()
		if strings.HasPrefix(got, "got:") {
			if got != `got:{"type":"input_mouse","x":2}` {
				t.Fatalf("unexpected input relayed: %s", got)
			}
			break
		}
	}

	ws.SetReadLimit(browserMaxInput)
	paste, _ := json.Marshal(map[string]string{"type": "input_insert_text", "text": strings.Repeat("pasted line\n", 20_000)})
	write(string(paste))
	for {
		got := next()
		if strings.HasPrefix(got, "got:") {
			if got != "got:"+string(paste) {
				t.Fatalf("a large paste should reach the browser whole, got %d bytes", len(got))
			}
			break
		}
	}

	_ = ws.Close(websocket.StatusNormalClosure, "")
	deadline := time.Now().Add(5 * time.Second)
	for lease.Held(me.ChatID) {
		if time.Now().After(deadline) {
			t.Fatal("leaving should release control")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
