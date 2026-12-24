package claudecli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const upstreamIdleTimeout = 180 * time.Second

var consumedBody = []byte(`{"type":"error","error":{"type":"invalid_request_error","message":"AVE_MODEL_ADMISSION_CONSUMED"}}`)

// hopByHop headers are connection-specific and never forwarded.
var hopByHop = map[string]bool{
	"connection": true, "keep-alive": true, "proxy-connection": true, "transfer-encoding": true, "te": true,
	"trailer": true, "upgrade": true, "host": true, "content-length": true, "accept-encoding": true,
}

// relay is the CLI's ANTHROPIC_BASE_URL for one model step. It forwards the
// CLI's first Messages request upstream (only stripping the CLI's injected
// reminders), keeps a copy of the streamed response, and refuses any further
// request, so the CLI makes exactly one model call.
type relay struct {
	upstream string
	client   *http.Client
	prefix   string
	server   *http.Server
	url      string

	mu sync.Mutex
	// admitted counts requests forwarded upstream; denied counts refused ones.
	admitted, denied int
	// authRetry is set after a 401 authentication_error, which the CLI answers
	// by refreshing its OAuth token and resending once.
	authRetry bool
	status    int
	errBody   []byte
	// capture holds the admitted request's response.
	capture *capture
}

func startRelay(upstream string) (*relay, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return nil, err
	}
	r := &relay{
		upstream: strings.TrimSuffix(upstream, "/"),
		client:   &http.Client{},
		prefix:   "/admit/" + base64.RawURLEncoding.EncodeToString(token),
	}
	r.url = "http://" + ln.Addr().String() + r.prefix
	r.server = &http.Server{Handler: r, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = r.server.Serve(ln) }()
	return r, nil
}

// close waits for in-flight requests to finish.
func (r *relay) close() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = r.server.Shutdown(ctx)
}

func (r *relay) admit() *capture {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.admitted == 0 || r.authRetry {
		r.admitted++
		r.authRetry = false
		r.capture = &capture{}
		return r.capture
	}
	r.denied++
	return nil
}

func (r *relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	if req.URL.Path != r.prefix+"/v1/messages" {
		http.NotFound(w, req)
		return
	}
	capt := r.admit()
	if capt == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write(consumedBody)
		return
	}

	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body = stripReminders(body)
	ctx, cancel := context.WithCancel(req.Context())
	defer cancel()
	resp, err := r.forward(ctx, req, body)
	if err != nil {
		r.fail(0, []byte(err.Error()))
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	for k, vs := range resp.Header {
		if !hopByHop[strings.ToLower(k)] {
			w.Header()[k] = vs
		}
	}
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)

	idle := time.AfterFunc(upstreamIdleTimeout, cancel)
	defer idle.Stop()
	var errBody bytes.Buffer
	buf := make([]byte, 64<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			idle.Reset(upstreamIdleTimeout)
			chunk := buf[:n]
			if resp.StatusCode == http.StatusOK {
				capt.feed(chunk)
			} else if errBody.Len() < 64<<10 {
				errBody.Write(chunk)
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				r.fail(resp.StatusCode, []byte("upstream stream interrupted: "+readErr.Error()))
				return
			}
			break
		}
	}
	if resp.StatusCode != http.StatusOK {
		r.fail(resp.StatusCode, errBody.Bytes())
	} else {
		r.mu.Lock()
		r.status = http.StatusOK
		r.mu.Unlock()
	}
}

// forward sends the request upstream, retrying once on a transport error,
// since nothing has reached the CLI yet.
func (r *relay) forward(ctx context.Context, in *http.Request, body []byte) (*http.Response, error) {
	var lastErr error
	for range 2 {
		out, err := http.NewRequestWithContext(ctx, http.MethodPost, r.upstream+"/v1/messages", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		out.URL.RawQuery = in.URL.RawQuery
		for k, vs := range in.Header {
			if !hopByHop[strings.ToLower(k)] {
				out.Header[k] = vs
			}
		}
		out.Header.Set("Accept-Encoding", "identity")
		resp, err := r.client.Do(out)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}

func (r *relay) fail(status int, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status = status
	r.errBody = body
	if status == http.StatusUnauthorized && apiErrorType(body) == "authentication_error" && r.admitted == 1 {
		r.authRetry = true
	}
}

type relayResult struct {
	admitted, denied int
	status           int
	errBody          []byte
	capture          *capture
}

// result reports how the relay's admitted request went.
func (r *relay) result() relayResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	return relayResult{admitted: r.admitted, denied: r.denied, status: r.status, errBody: r.errBody, capture: r.capture}
}

func apiErrorType(body []byte) string {
	var e struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Error.Type
}

// apiErrorMessage extracts the message from an API error body.
func apiErrorMessage(status int, body []byte) string {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return fmt.Sprintf("%d %s: %s", status, e.Error.Type, e.Error.Message)
	}
	if status == 0 {
		return strings.TrimSpace(string(body))
	}
	return fmt.Sprintf("%d %s", status, strings.TrimSpace(string(body)))
}
