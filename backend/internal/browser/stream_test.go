package browser

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/cottand/ave/internal/sandbox/local"
)

// fakeStreamServer mimics agent-browser's stream server: it sends one frame,
// then reports each message it receives back as a "got" message.
func fakeStreamServer(t *testing.T) (port int, origins chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origins = make(chan string, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origins <- r.Header.Get("Origin")
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		ctx := r.Context()
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"frame","seq":1,"data":"AAAA"}`))
		for {
			_, msg, err := c.Read(ctx)
			if err != nil {
				return
			}
			_ = c.Write(ctx, websocket.MessageText, append([]byte("got:"), msg...))
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port, origins
}

func TestDialTunnelsTheStream(t *testing.T) {
	port, origins := fakeStreamServer(t)
	env := &local.Environment{Dir: t.TempDir()}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	ws, err := Dial(ctx, env, port, 8)
	if err != nil {
		t.Fatalf("%v", err)
	}
	defer ws.CloseNow()

	if origin := <-origins; origin != "" {
		t.Fatalf("agent-browser rejects browser origins; we must send none, sent %q", origin)
	}
	_, frame, err := ws.Read(ctx)
	if err != nil || string(frame) != `{"type":"frame","seq":1,"data":"AAAA"}` {
		t.Fatalf("frame = %q, %v", frame, err)
	}
	if err := ws.Write(ctx, websocket.MessageText, []byte(`{"type":"input_mouse"}`)); err != nil {
		t.Fatal(err)
	}
	_, echo, err := ws.Read(ctx)
	if err != nil || string(echo) != `got:{"type":"input_mouse"}` {
		t.Fatalf("input should reach the browser, got %q, %v", echo, err)
	}
}

func TestDialWithoutBrowser(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := Dial(ctx, &local.Environment{Dir: t.TempDir()}, port, 8)
	if !errors.Is(err, ErrNotRunning) {
		t.Fatalf("expected ErrNotRunning, got %v", err)
	}
}
