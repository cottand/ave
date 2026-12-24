// Package tools holds the tools ave's agent can call.
package tools

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino-ext/components/tool/duckduckgo/v2"
	"github.com/cloudwego/eino/components/tool"
)

const WebSearchName = "web_search"

const webSearchDesc = "Search the web with DuckDuckGo. Returns result titles, URLs and summaries. " +
	"Use it for current events or anything you are unsure about, and cite the URLs you rely on."

func NewWebSearch(ctx context.Context, maxResults int) (tool.InvokableTool, error) {
	return duckduckgo.NewTextSearchTool(ctx, &duckduckgo.Config{
		ToolName:   WebSearchName,
		ToolDesc:   webSearchDesc,
		MaxResults: maxResults,
	})
}

// ParseWebSearchResult returns the URLs in a web_search result, mapped to
// their titles.
func ParseWebSearchResult(result string) map[string]string {
	var res duckduckgo.TextSearchResponse
	if json.Unmarshal([]byte(result), &res) != nil {
		return nil
	}
	urls := make(map[string]string, len(res.Results))
	for _, r := range res.Results {
		if r != nil && r.URL != "" {
			urls[r.URL] = r.Title
		}
	}
	return urls
}
