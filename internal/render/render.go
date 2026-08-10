// Package render turns Graph Teams chats and messages into markdown for
// stdout or files.
package render

import (
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/crux/teams-scan/internal/graph"
)

const timeFmt = "2006-01-02 15:04"

// Chats prints a compact one-line-per-chat overview.
func Chats(w io.Writer, chats []graph.Chat, self string) {
	if len(chats) == 0 {
		fmt.Fprintln(w, "no chats")
		return
	}
	for i, c := range chats {
		fmt.Fprintf(w, "%2d. [%s] %-9s %s\n",
			i+1, c.Updated.Local().Format(timeFmt), "("+c.ChatType+")", c.Label(self))
		fmt.Fprintf(w, "    id: %s\n", c.ID)
	}
}

// Messages renders a chat transcript (oldest first) as markdown.
func Messages(chat *graph.Chat, self string, msgs []graph.ChatMessage) string {
	var b strings.Builder
	title := "chat"
	if chat != nil {
		title = chat.Label(self)
	}
	fmt.Fprintf(&b, "# Teams chat: %s (%d messages)\n\n", title, len(msgs))
	for _, m := range msgs {
		text := HTMLToText(m.Body.Content)
		if m.Body.ContentType == "text" {
			text = strings.TrimSpace(m.Body.Content)
		}
		if text == "" && len(m.Attachments) == 0 {
			continue // skip empty system/heartbeat entries
		}
		fmt.Fprintf(&b, "**%s** · %s\n", m.SenderName(), m.Created.Local().Format(timeFmt))
		if text != "" {
			b.WriteString(text)
			b.WriteString("\n")
		}
		for _, a := range m.Attachments {
			name := a.Name
			if name == "" {
				name = a.ContentType
			}
			fmt.Fprintf(&b, "[attachment: %s]\n", name)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// SearchHits renders search results as a compact list.
func SearchHits(w io.Writer, hits []graph.SearchHit) {
	if len(hits) == 0 {
		fmt.Fprintln(w, "no matches")
		return
	}
	for i, h := range hits {
		text := HTMLToText(h.Message.Body.Content)
		text = strings.Join(strings.Fields(text), " ")
		if len(text) > 100 {
			text = text[:100] + "…"
		}
		fmt.Fprintf(w, "%2d. [%s] %s: %s\n",
			i+1, h.Message.Created.Local().Format(timeFmt), h.Message.SenderName(), text)
		if h.ChatID != "" {
			fmt.Fprintf(w, "    chat: %s\n", h.ChatID)
		}
	}
}

var (
	reTag       = regexp.MustCompile(`(?s)<[^>]+>`)
	reBreak     = regexp.MustCompile(`(?i)<br\s*/?>`)
	reBlockEnd  = regexp.MustCompile(`(?i)</(p|div|li)>`)
	reManyBlank = regexp.MustCompile(`\n{3,}`)
)

// HTMLToText converts Teams message HTML to readable plain text: block
// elements become line breaks, tags are stripped, entities decoded.
func HTMLToText(s string) string {
	if s == "" {
		return ""
	}
	s = reBreak.ReplaceAllString(s, "\n")
	s = reBlockEnd.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimRight(ln, " \t")
	}
	s = strings.Join(lines, "\n")
	s = reManyBlank.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// Slug builds a filesystem-safe fragment from a label.
func Slug(s string, maxLen int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "-"):
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > maxLen {
		out = strings.Trim(out[:maxLen], "-")
	}
	if out == "" {
		out = "chat"
	}
	return out
}

// Save writes content to dir with a date-slug name, avoiding collisions.
func Save(dir, date, label, content string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	base := date + "-" + Slug(label, 60)
	path := filepath.Join(dir, base+".md")
	for i := 1; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		path = filepath.Join(dir, fmt.Sprintf("%s-%d.md", base, i))
	}
	return path, os.WriteFile(path, []byte(content), 0o644)
}

// Today returns the local date for filename stamping when a chat has no
// single date.
func Today() string { return time.Now().Local().Format("2006-01-02") }
