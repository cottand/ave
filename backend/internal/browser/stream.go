package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"

	"github.com/cottand/ave/internal/sandbox"
)

// relayPy pipes stdin to agent-browser's stream port and the port to stdout,
// so a sandbox stream becomes a TCP connection inside the machine.
const relayPy = `import os, socket, sys, threading
try:
    s = socket.create_connection(("127.0.0.1", int(sys.argv[1])))
except OSError as e:
    sys.stderr.write("browser stream unavailable: %s\n" % e)
    sys.exit(3)
def up():
    while True:
        d = os.read(0, 65536)
        if not d:
            break
        s.sendall(d)
    s.shutdown(socket.SHUT_WR)
threading.Thread(target=up, daemon=True).start()
while True:
    d = s.recv(65536)
    if not d:
        break
    os.write(1, d)
`

// RelayCommand connects the stream to agent-browser's stream server, with
// python3 or, failing that, nc. Python is tried by running it, since some
// systems have a python3 stub that only prints an error.
func RelayCommand(port int) string {
	p := strconv.Itoa(port)
	return `if python3 -c "import socket" 2>/dev/null; then exec python3 -c ` + sandbox.Quote(relayPy) + ` ` + p +
		`; elif command -v nc >/dev/null; then exec nc 127.0.0.1 ` + p +
		`; else echo "python3 or nc is needed for the browser stream" >&2; exit 3; fi`
}

// ErrNotRunning means the sandbox has no browser to stream yet.
var ErrNotRunning = errors.New("the browser isn't running")

// Dial opens agent-browser's stream WebSocket inside the sandbox, tunnelled
// through a stream session. Frames are capped at maxFps per second.
func Dial(ctx context.Context, s sandbox.Streamer, port, maxFps int) (*websocket.Conn, error) {
	rwc, err := s.Stream(ctx, RelayCommand(port))
	if err != nil {
		return nil, err
	}
	conn := &streamConn{rwc: rwc}
	dialed := false
	client := &http.Client{Transport: &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			if dialed {
				return nil, errors.New("the browser stream is single-use")
			}
			dialed = true
			return conn, nil
		},
	}}
	// agent-browser only accepts loopback hosts; with no Origin header it
	// treats us as a server-side client.
	url := fmt.Sprintf("ws://127.0.0.1:%d/?maxFps=%d", port, maxFps)
	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		_ = rwc.Close()
		return nil, fmt.Errorf("%w: %w", ErrNotRunning, err)
	}
	ws.SetReadLimit(16 << 20)
	return ws, nil
}

// streamConn presents a sandbox stream as a net.Conn for the HTTP client.
type streamConn struct {
	rwc io.ReadWriteCloser
}

func (c *streamConn) Read(p []byte) (int, error)       { return c.rwc.Read(p) }
func (c *streamConn) Write(p []byte) (int, error)      { return c.rwc.Write(p) }
func (c *streamConn) Close() error                     { return c.rwc.Close() }
func (c *streamConn) LocalAddr() net.Addr              { return dummyAddr{} }
func (c *streamConn) RemoteAddr() net.Addr             { return dummyAddr{} }
func (c *streamConn) SetDeadline(time.Time) error      { return nil }
func (c *streamConn) SetReadDeadline(time.Time) error  { return nil }
func (c *streamConn) SetWriteDeadline(time.Time) error { return nil }

type dummyAddr struct{}

func (dummyAddr) Network() string { return "sandbox" }
func (dummyAddr) String() string  { return "sandbox" }
