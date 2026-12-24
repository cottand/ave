// Package sources finds the web sources a reply relies on.
package sources

import (
	"regexp"
	"strings"
)

type Citation struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	CitedText string `json:"citedText"`
}

var (
	markdownLink   = regexp.MustCompile(`\[([^\]]+)\]\((https?://[^)\s]+)\)`)
	sourcesHeading = regexp.MustCompile(`(?i)^\s*(#{1,6}\s*)?(\*\*|__)?sources:?(\*\*|__)?:?\s*$`)
	listItem       = regexp.MustCompile(`^\s*([-*+]|\d+\.)\s+`)
)

// Extract returns the reply text without a trailing "Sources:" list, and the
// web sources the reply links to. A link counts as a source when a search
// returned its URL (searched maps URLs to titles), or when it is listed in the
// removed section.
func Extract(text string, searched map[string]string) (string, []Citation) {
	body, listed := splitSourcesSection(strings.TrimSpace(text))

	var citations []Citation
	seen := map[string]bool{}
	add := func(label, url string) {
		if seen[url] {
			return
		}
		seen[url] = true
		title := searched[url]
		if title == "" {
			title = label
		}
		citations = append(citations, Citation{URL: url, Title: title})
	}
	for _, m := range markdownLink.FindAllStringSubmatch(body, -1) {
		if _, ok := searched[m[2]]; ok {
			add(m[1], m[2])
		}
	}
	for _, m := range markdownLink.FindAllStringSubmatch(listed, -1) {
		add(m[1], m[2])
	}
	return body, citations
}

// splitSourcesSection cuts a trailing "Sources:" heading followed only by list
// items of links, returning the remaining text and the cut section.
func splitSourcesSection(text string) (string, string) {
	lines := strings.Split(text, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if !sourcesHeading.MatchString(lines[i]) {
			continue
		}
		tail := lines[i+1:]
		links := 0
		for _, l := range tail {
			if strings.TrimSpace(l) == "" {
				continue
			}
			if !listItem.MatchString(l) || !markdownLink.MatchString(l) {
				return text, ""
			}
			links++
		}
		if links == 0 {
			return text, ""
		}
		return strings.TrimSpace(strings.Join(lines[:i], "\n")), strings.Join(tail, "\n")
	}
	return text, ""
}
