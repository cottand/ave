package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"github.com/cottand/ave/internal/domain"
)

// The search index is an FTS5 table over everything said in chats: user and
// bot messages, tool calls with their results, and summaries. GORM can't
// model virtual tables, so it is plain SQL.
const createSearchIndex = `CREATE VIRTUAL TABLE IF NOT EXISTS chat_search_index USING fts5(
	chat_id UNINDEXED, source_id UNINDEXED, kind UNINDEXED, at UNINDEXED, text, tokenize = 'porter unicode61')`

// Kinds of search entries.
const (
	SearchUser    = "user"
	SearchBot     = "bot"
	SearchTool    = "tool"
	SearchSummary = "summary"
)

// maxIndexedToolResult caps how much of a tool result is searchable.
const maxIndexedToolResult = 8000

// SearchEntry is one indexed piece of a chat.
type SearchEntry struct {
	SourceID string
	Kind     string
	At       time.Time
	Text     string
}

// SearchHit is a search result, with a snippet around the match.
type SearchHit struct {
	SearchEntry
	Snippet string
}

func index(tx *gorm.DB, chatID string, e SearchEntry) error {
	if strings.TrimSpace(e.Text) == "" {
		return nil
	}
	return tx.Exec(`INSERT INTO chat_search_index (chat_id, source_id, kind, at, text) VALUES (?, ?, ?, ?, ?)`,
		chatID, e.SourceID, e.Kind, e.At.UTC().Format(time.RFC3339Nano), e.Text).Error
}

// toolEntries are a turn's tool calls with their results, from its stored
// Eino messages.
func toolEntries(messages string, at time.Time) []SearchEntry {
	var msgs []*schema.AgenticMessage
	if json.Unmarshal([]byte(messages), &msgs) != nil {
		return nil
	}
	results := map[string]string{}
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			if r := b.FunctionToolResult; r != nil {
				var text strings.Builder
				for _, c := range r.Content {
					if c.Text != nil {
						text.WriteString(c.Text.Text)
					}
				}
				results[r.CallID] = text.String()
			}
		}
	}
	var out []SearchEntry
	for _, m := range msgs {
		for _, b := range m.ContentBlocks {
			c := b.FunctionToolCall
			if c == nil {
				continue
			}
			result := results[c.CallID]
			if utf8.RuneCountInString(result) > maxIndexedToolResult {
				result = string([]rune(result)[:maxIndexedToolResult]) + "…"
			}
			out = append(out, SearchEntry{
				SourceID: c.CallID,
				Kind:     SearchTool,
				At:       at,
				Text:     fmt.Sprintf("%s(%s) → %s", c.Name, c.Arguments, result),
			})
		}
	}
	return out
}

// MatchQuery turns free text into an FTS5 query that can't be malformed:
// each word, or "quoted phrase", must appear; operators are taken literally.
func MatchQuery(q string) string {
	var terms []string
	for i, part := range strings.Split(q, `"`) {
		if i%2 == 1 {
			if p := strings.TrimSpace(part); p != "" {
				terms = append(terms, `"`+p+`"`)
			}
			continue
		}
		for _, w := range strings.Fields(part) {
			terms = append(terms, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
		}
	}
	return strings.Join(terms, " ")
}

// SearchFilter narrows a chat search.
type SearchFilter struct {
	Kind          string
	After, Before time.Time
	Limit         int
}

// Search finds the chat's entries matching query, best first.
func (s *Store) Search(ctx context.Context, chatID, query string, f SearchFilter) ([]SearchHit, error) {
	match := MatchQuery(query)
	if match == "" {
		return nil, fmt.Errorf("the query is empty")
	}
	sql := `SELECT source_id, kind, at, text, snippet(chat_search_index, 4, '«', '»', '…', 16)
		FROM chat_search_index WHERE chat_search_index MATCH ? AND chat_id = ?`
	args := []any{match, chatID}
	if f.Kind != "" {
		sql += ` AND kind = ?`
		args = append(args, f.Kind)
	}
	if !f.After.IsZero() {
		sql += ` AND at >= ?`
		args = append(args, f.After.UTC().Format(time.RFC3339Nano))
	}
	if !f.Before.IsZero() {
		sql += ` AND at <= ?`
		args = append(args, f.Before.UTC().Format(time.RFC3339Nano))
	}
	sql += ` ORDER BY bm25(chat_search_index) LIMIT ?`
	args = append(args, max(1, min(cmpOrInt(f.Limit, 10), 50)))

	rows, err := s.db.WithContext(ctx).Raw(sql, args...).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		var at string
		if err := rows.Scan(&h.SourceID, &h.Kind, &at, &h.Text, &h.Snippet); err != nil {
			return nil, err
		}
		h.At, _ = time.Parse(time.RFC3339Nano, at)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// Around returns an entry and up to n entries either side of it in time.
func (s *Store) Around(ctx context.Context, chatID, sourceID string, n int) ([]SearchEntry, int, error) {
	var at string
	err := s.db.WithContext(ctx).Raw(`SELECT at FROM chat_search_index WHERE chat_id = ? AND source_id = ? LIMIT 1`,
		chatID, sourceID).Scan(&at).Error
	if err != nil {
		return nil, 0, err
	}
	if at == "" {
		return nil, 0, fmt.Errorf("nothing with id %q in this chat", sourceID)
	}
	query := func(sql string, args ...any) ([]SearchEntry, error) {
		rows, err := s.db.WithContext(ctx).Raw(sql, args...).Rows()
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []SearchEntry
		for rows.Next() {
			var e SearchEntry
			var at string
			if err := rows.Scan(&e.SourceID, &e.Kind, &at, &e.Text); err != nil {
				return nil, err
			}
			e.At, _ = time.Parse(time.RFC3339Nano, at)
			out = append(out, e)
		}
		return out, rows.Err()
	}
	before, err := query(`SELECT source_id, kind, at, text FROM chat_search_index
		WHERE chat_id = ? AND (at < ? OR (at = ? AND rowid < (SELECT rowid FROM chat_search_index WHERE chat_id = ? AND source_id = ? LIMIT 1)))
		ORDER BY at DESC, rowid DESC LIMIT ?`, chatID, at, at, chatID, sourceID, n)
	if err != nil {
		return nil, 0, err
	}
	rest, err := query(`SELECT source_id, kind, at, text FROM chat_search_index
		WHERE chat_id = ? AND (at > ? OR (at = ? AND rowid >= (SELECT rowid FROM chat_search_index WHERE chat_id = ? AND source_id = ? LIMIT 1)))
		ORDER BY at, rowid LIMIT ?`, chatID, at, at, chatID, sourceID, n+1)
	if err != nil {
		return nil, 0, err
	}
	out := make([]SearchEntry, 0, len(before)+len(rest))
	for i := len(before) - 1; i >= 0; i-- {
		out = append(out, before[i])
	}
	return append(out, rest...), len(before), nil
}

// reindex fills an empty search index from the stored chats.
func (s *Store) reindex(ctx context.Context) error {
	db := s.db.WithContext(ctx)
	var indexed int64
	if err := db.Raw(`SELECT count(*) FROM chat_search_index`).Scan(&indexed).Error; err != nil {
		return err
	}
	if indexed > 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var users []domain.UserMessage
		if err := tx.Find(&users).Error; err != nil {
			return err
		}
		for _, m := range users {
			if err := index(tx, m.ChatID, SearchEntry{SourceID: m.ID, Kind: SearchUser, At: m.Timestamp, Text: m.Text}); err != nil {
				return err
			}
		}
		var bots []domain.BotMessage
		if err := tx.Find(&bots).Error; err != nil {
			return err
		}
		for _, m := range bots {
			if err := index(tx, m.ChatID, SearchEntry{SourceID: m.ID, Kind: SearchBot, At: m.Timestamp, Text: m.Text}); err != nil {
				return err
			}
		}
		var turns []domain.Turn
		if err := tx.Select("id", "chat_id", "messages", "started_at", "finished_at").Where("status = ?", domain.TurnSucceeded).Find(&turns).Error; err != nil {
			return err
		}
		for _, t := range turns {
			at := time.Time{}
			switch {
			case t.StartedAt != nil:
				at = *t.StartedAt
			case t.FinishedAt != nil:
				at = *t.FinishedAt
			}
			for _, e := range toolEntries(t.Messages, at) {
				if err := index(tx, t.ChatID, e); err != nil {
					return err
				}
			}
		}
		var sums []domain.ChatSummary
		if err := tx.Find(&sums).Error; err != nil {
			return err
		}
		for _, m := range sums {
			if err := index(tx, m.ChatID, SearchEntry{SourceID: m.ID, Kind: SearchSummary, At: m.CreatedAt, Text: m.Text}); err != nil {
				return err
			}
		}
		return nil
	})
}

func cmpOrInt(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}
