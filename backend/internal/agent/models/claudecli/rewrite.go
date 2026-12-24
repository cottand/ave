package claudecli

import (
	"bytes"
	"encoding/json"
	"strings"
)

// stripReminders removes the CLI's own <system-reminder> text blocks (account
// email, memory, CLAUDE.md context) from user messages. On a tool step the CLI
// puts them next to the tool results, where the model reads them as part of
// the tool's output. Anything that can't be parsed is forwarded unchanged.
func stripReminders(body []byte) []byte {
	var req map[string]json.RawMessage
	if json.Unmarshal(body, &req) != nil {
		return body
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(req["messages"], &messages) != nil {
		return body
	}

	changed := false
	for _, m := range messages {
		var role string
		if json.Unmarshal(m["role"], &role) != nil || role != "user" {
			continue
		}
		var blocks []json.RawMessage
		if json.Unmarshal(m["content"], &blocks) != nil {
			continue
		}
		kept := blocks[:0:0]
		for _, b := range blocks {
			if !isReminder(b) {
				kept = append(kept, b)
			}
		}
		if len(kept) == len(blocks) || len(kept) == 0 {
			continue
		}
		content, err := json.Marshal(kept)
		if err != nil {
			return body
		}
		m["content"] = content
		changed = true
	}
	if !changed {
		return body
	}

	encoded, err := json.Marshal(messages)
	if err != nil {
		return body
	}
	req["messages"] = encoded
	out, err := json.Marshal(req)
	if err != nil {
		return body
	}
	return out
}

func isReminder(raw json.RawMessage) bool {
	if !bytes.Contains(raw, []byte("system-reminder")) {
		return false
	}
	var b struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	return json.Unmarshal(raw, &b) == nil && b.Type == "text" &&
		strings.HasPrefix(strings.TrimSpace(b.Text), "<system-reminder>")
}
