package tools

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
)

func TestFetchExtractsArticles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Otters</title></head><body>
<nav><a href="/">Home</a> <a href="/about">About</a></nav>
<article><h1>Otters</h1><p>` + strings.Repeat("Otters hold hands while they sleep so they don't drift apart. ", 10) + `</p>
<p>See <a href="/more">more</a>.</p></article>
<footer>Copyright</footer></body></html>`))
	}))
	defer srv.Close()

	// The test server is on loopback, which the real client refuses.
	f := &webFetch{client: srv.Client()}
	out, err := f.fetch(t.Context(), WebFetchInput{URL: srv.URL + "/otters"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Title: Otters") || !strings.Contains(out, "hold hands") || !strings.Contains(out, "[more]("+srv.URL+"/more)") {
		t.Fatalf("unexpected page:\n%s", out)
	}
	if strings.Contains(out, "Copyright") || strings.Contains(out, "About") {
		t.Fatalf("navigation and footers should be dropped:\n%s", out)
	}
}

func TestFetchPages(t *testing.T) {
	text := strings.Repeat("abcdefghij", 10)
	out := page("https://example.com", "", text, 0, 30)
	if !strings.Contains(out, "Characters 0 to 30 of 100") || !strings.Contains(out, "call again with offset 30") {
		t.Fatalf("first window:\n%s", out)
	}
	out = page("https://example.com", "", text, 90, 30)
	if !strings.HasSuffix(out, "abcdefghij") || strings.Contains(out, "call again") {
		t.Fatalf("last window:\n%s", out)
	}
}

func TestFetchRefusesInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("secret"))
	}))
	defer srv.Close()
	f := &webFetch{client: publicClient()}
	if _, err := f.fetch(t.Context(), WebFetchInput{URL: srv.URL}); err == nil || !strings.Contains(err.Error(), "private or internal") {
		t.Fatalf("loopback should be refused, got %v", err)
	}
	for addr, public := range map[string]bool{
		"1.1.1.1": true, "2606:4700::1111": true, "127.0.0.1": false, "10.0.0.5": false, "192.168.1.1": false,
		"100.100.1.1": false, "169.254.169.254": false, "::1": false, "fd00::1": false, "::ffff:10.0.0.1": false, "0.0.0.0": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != public {
			t.Errorf("isPublic(%s) = %v, want %v", addr, got, public)
		}
	}
	if _, err := f.fetch(t.Context(), WebFetchInput{URL: "file:///etc/passwd"}); err == nil {
		t.Fatal("only http and https URLs are allowed")
	}
}

func TestImageLinks(t *testing.T) {
	u, _ := url.Parse("https://example.com/otters")
	body := []byte(`<p>An otter <img src="/otter.jpg" alt="otter"> and a <a href="/file/otter"><img src="/thumb.jpg"></a>
<a href="/gallery"><img src="/g.jpg"> Gallery</a></p>`)

	_, text, err := extract(u, "text/html", body, markdownOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, ".jpg") || strings.Contains(text, "/file/otter") || !strings.Contains(text, "[Gallery](https://example.com/gallery)") {
		t.Fatalf("images, and links that only held one, should be dropped by default, got %q", text)
	}

	_, text, err = extract(u, "text/html", body, markdownOptions{images: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "![otter](https://example.com/otter.jpg)") || !strings.Contains(text, "(https://example.com/file/otter)") {
		t.Fatalf("include_image_links should keep images, got %q", text)
	}
}

func TestExtractText(t *testing.T) {
	u, _ := url.Parse("https://example.com/data.json")
	if _, text, err := extract(u, "application/json", []byte(`{"a":1}`), markdownOptions{}); err != nil || text != `{"a":1}` {
		t.Fatalf("json = %q, %v", text, err)
	}
	if _, text, err := extract(u, "text/html", []byte(`<p>See <a href="/more">more</a></p>`), markdownOptions{}); err != nil ||
		!strings.Contains(text, "[more](https://example.com/more)") {
		t.Fatalf("a page without an article should keep absolute links, got %q, %v", text, err)
	}
	if _, _, err := extract(u, "image/png", []byte{0x89, 'P', 'N', 'G'}, markdownOptions{}); err == nil {
		t.Fatal("images can't be read as text")
	}
}
