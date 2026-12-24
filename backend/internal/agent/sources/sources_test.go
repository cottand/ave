package sources

import (
	"reflect"
	"testing"
)

func TestExtract(t *testing.T) {
	searched := map[string]string{"https://a.example/x": "A title"}
	cases := []struct {
		name, in, text string
		urls           []string
	}{
		{
			name: "inline link from a search",
			in:   "See [a](https://a.example/x) and [b](https://b.example/).",
			text: "See [a](https://a.example/x) and [b](https://b.example/).",
			urls: []string{"https://a.example/x"},
		},
		{
			name: "trailing sources list is removed",
			in:   "Answer.\n\nSources:\n- [B](https://b.example/)\n- [A](https://a.example/x)\n",
			text: "Answer.",
			urls: []string{"https://b.example/", "https://a.example/x"},
		},
		{
			name: "sources heading followed by prose is kept",
			in:   "Answer.\n\n## Sources\nI could not find any.",
			text: "Answer.\n\n## Sources\nI could not find any.",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text, cites := Extract(c.in, searched)
			if text != c.text {
				t.Fatalf("text = %q, want %q", text, c.text)
			}
			var urls []string
			for _, ci := range cites {
				urls = append(urls, ci.URL)
			}
			if !reflect.DeepEqual(urls, c.urls) {
				t.Fatalf("urls = %v, want %v", urls, c.urls)
			}
		})
	}
}
