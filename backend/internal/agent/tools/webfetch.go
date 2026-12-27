package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"codeberg.org/readeck/go-readability/v2"
	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/ledongthuc/pdf"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	WebFetchName = "web_fetch"

	fetchTimeout     = 30 * time.Second
	maxFetchBytes    = 10 << 20
	defaultFetchSize = 15000
	maxFetchSize     = 60000
)

// NewWebFetch returns a tool that reads a web page or PDF as text. It runs on
// the ave server, so it refuses private and internal addresses.
func NewWebFetch() (tool.InvokableTool, error) {
	f := &webFetch{client: publicClient()}
	return utils.InferTool(WebFetchName,
		"Read a web page or PDF as clean markdown text: the page's main content, without menus or ads. Much faster "+
			"than the browser; use the browser only for pages that need JavaScript, logins or interaction. Long "+
			"pages are cut; pass offset to read on.", f.fetch)
}

type webFetch struct {
	client *http.Client
}

type WebFetchInput struct {
	URL      string `json:"url" jsonschema:"description=The http or https URL to read"`
	Offset   int    `json:"offset,omitempty" jsonschema:"description=Character to start from, to continue a long page"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"description=Characters to return. Default 15000, at most 60000"`
	Images   bool   `json:"include_image_links,omitempty" jsonschema:"description=Keep images as markdown image links. Off by default"`
}

func (f *webFetch) fetch(ctx context.Context, in WebFetchInput) (string, error) {
	u, err := url.Parse(strings.TrimSpace(in.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("invalid URL %q: give a full http or https URL", in.URL)
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ave/1.0; +https://github.com/cottand/ave)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/pdf,text/plain;q=0.9,*/*;q=0.8")

	res, err := f.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetching %s: %w", u, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 400 {
		return "", fmt.Errorf("fetching %s: HTTP %d", u, res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxFetchBytes+1))
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", u, err)
	}
	if len(body) > maxFetchBytes {
		return "", fmt.Errorf("%s is larger than %d MB", u, maxFetchBytes>>20)
	}

	title, text, err := extract(res.Request.URL, res.Header.Get("Content-Type"), body, markdownOptions{images: in.Images})
	if err != nil {
		return "", err
	}
	return page(res.Request.URL.String(), title, text, in.Offset, in.MaxChars), nil
}

// extract turns a response into a title and text, by its content type.
func extract(u *url.URL, contentType string, body []byte, opts markdownOptions) (title, text string, err error) {
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType == "" {
		mediaType = http.DetectContentType(body)
		mediaType, _, _ = mime.ParseMediaType(mediaType)
	}
	switch {
	case mediaType == "application/pdf" || bytes.HasPrefix(body, []byte("%PDF-")):
		text, err := pdfText(body)
		return "", text, err
	case mediaType == "text/html" || mediaType == "application/xhtml+xml":
		return htmlText(u, body, opts)
	case strings.HasPrefix(mediaType, "text/") || mediaType == "application/json" || strings.HasSuffix(mediaType, "+json") ||
		strings.HasSuffix(mediaType, "+xml") || mediaType == "application/xml":
		if !utf8.Valid(body) {
			return "", "", fmt.Errorf("%s is not valid UTF-8 text", u)
		}
		return "", string(body), nil
	default:
		return "", "", fmt.Errorf("%s is %s, which can't be read as text; download it on the machine instead", u, mediaType)
	}
}

type markdownOptions struct {
	// whole keeps the whole page rather than its main content.
	whole bool
	// images keeps images as markdown image links.
	images bool
}

// htmlText turns a page into markdown with absolute links. It keeps the
// page's main content unless whole, falling back to the whole page when
// readability finds no article.
func htmlText(u *url.URL, body []byte, opts markdownOptions) (string, string, error) {
	convert := func(n *html.Node) (string, error) {
		if !opts.images {
			dropImages(n)
		}
		md, err := htmltomarkdown.ConvertNode(n, converter.WithDomain(u.String()))
		return string(md), err
	}
	var title string
	if !opts.whole {
		article, err := readability.FromReader(bytes.NewReader(body), u)
		if err == nil && article.Node != nil {
			title = article.Title()
			md, err := convert(article.Node)
			if err == nil && len(strings.TrimSpace(md)) > 200 {
				return title, md, nil
			}
		}
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return "", "", fmt.Errorf("parsing %s: %w", u, err)
	}
	md, err := convert(doc)
	if err != nil {
		return "", "", fmt.Errorf("converting %s: %w", u, err)
	}
	return title, md, nil
}

// dropImages removes a page's images, and the links that only held one. It
// reports whether it removed any.
func dropImages(n *html.Node) bool {
	dropped := false
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch {
		case c.Type == html.ElementNode && (c.DataAtom == atom.Img || c.DataAtom == atom.Picture):
			n.RemoveChild(c)
			dropped = true
		case dropImages(c):
			dropped = true
			if c.DataAtom == atom.A && strings.TrimSpace(textOf(c)) == "" {
				n.RemoveChild(c)
			}
		}
		c = next
	}
	return dropped
}

func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(textOf(c))
	}
	return b.String()
}

func pdfText(body []byte) (string, error) {
	r, err := pdf.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return "", fmt.Errorf("reading PDF: %w", err)
	}
	plain, err := r.GetPlainText()
	if err != nil {
		return "", fmt.Errorf("reading PDF text: %w", err)
	}
	b, err := io.ReadAll(plain)
	if err != nil {
		return "", fmt.Errorf("reading PDF text: %w", err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return "", errors.New("the PDF has no extractable text (it may be scanned images)")
	}
	return string(b), nil
}

// page formats one window of a page's text, saying how to read on.
func page(u, title, text string, offset, maxChars int) string {
	if maxChars <= 0 {
		maxChars = defaultFetchSize
	}
	maxChars = min(maxChars, maxFetchSize)
	runes := []rune(strings.TrimSpace(text))
	offset = max(0, min(offset, len(runes)))
	end := min(offset+maxChars, len(runes))

	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "Title: %s\n", title)
	}
	fmt.Fprintf(&b, "URL: %s\n", u)
	if offset > 0 || end < len(runes) {
		fmt.Fprintf(&b, "Characters %d to %d of %d\n", offset, end, len(runes))
	}
	b.WriteString("\n")
	b.WriteString(string(runes[offset:end]))
	if end < len(runes) {
		fmt.Fprintf(&b, "\n\n[%d more characters; call again with offset %d]", len(runes)-end, end)
	}
	return b.String()
}

// publicClient only connects to public addresses: ave runs inside a private
// network, and a page could otherwise redirect the agent to internal
// services. The check runs on every connection, so redirects are covered.
func publicClient() *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			if !isPublic(ip) {
				return fmt.Errorf("%s is a private or internal address", ip)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        10,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// cgnat is the carrier-grade NAT range, which Tailscale uses.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func isPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !cgnat.Contains(ip)
}
