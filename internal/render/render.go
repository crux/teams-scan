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
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
			i+1, c.LastActivity().Local().Format(timeFmt), "("+c.ChatType+")", c.Label(self))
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
		writeMessage(&b, m, "") // empty system/heartbeat entries are skipped
	}
	return b.String()
}

// messageText returns a message body as plain text.
func messageText(m graph.ChatMessage) string {
	if m.Body.ContentType == "text" {
		return strings.TrimSpace(m.Body.Content)
	}
	return HTMLToText(m.Body.Content)
}

// writeMessage renders one message: sender and time, text, attachments. Each
// line gets the given prefix ("> " quotes a reply). A message without text
// and attachments is skipped; the result reports whether it was written.
func writeMessage(b *strings.Builder, m graph.ChatMessage, prefix string) bool {
	text := messageText(m)
	if text == "" && len(m.Attachments) == 0 {
		return false
	}
	lines := []string{fmt.Sprintf("**%s** · %s", m.SenderName(), m.Created.Local().Format(timeFmt))}
	if text != "" {
		lines = append(lines, strings.Split(text, "\n")...)
	}
	for _, a := range m.Attachments {
		name := a.Name
		if name == "" {
			name = a.ContentType
		}
		lines = append(lines, fmt.Sprintf("[attachment: %s]", name))
	}
	for _, ln := range lines {
		b.WriteString(strings.TrimRight(prefix+ln, " "))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	return true
}

// oneLine collapses whitespace and shortens s to n runes for list output.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

// Teams prints one line per team: name and description (left out when it
// only repeats the name).
func Teams(w io.Writer, teams []graph.Team) {
	if len(teams) == 0 {
		fmt.Fprintln(w, "no teams")
		return
	}
	width := 0
	for _, t := range teams {
		width = max(width, utf8.RuneCountInString(t.DisplayName))
	}
	width = min(width, 32)
	for _, t := range teams {
		desc := oneLine(t.Description, 80)
		if strings.EqualFold(desc, t.DisplayName) {
			desc = ""
		}
		if t.IsArchived {
			desc = strings.TrimSpace("(archived) " + desc)
		}
		fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("%-*s  %s", width, t.DisplayName, desc), " "))
	}
}

// Channels prints the channels of one or more teams. With more than one
// team, channels are grouped under the team name.
func Channels(w io.Writer, groups []graph.TeamChannels) {
	if len(groups) == 0 {
		fmt.Fprintln(w, "no teams")
		return
	}
	indent := ""
	if len(groups) > 1 {
		indent = "  "
	}
	for gi, g := range groups {
		if len(groups) > 1 {
			if gi > 0 {
				fmt.Fprintln(w)
			}
			fmt.Fprintln(w, g.Team.DisplayName)
		}
		if len(g.Channels) == 0 {
			fmt.Fprintln(w, indent+"no channels")
			continue
		}
		width := 0
		for _, ch := range g.Channels {
			width = max(width, utf8.RuneCountInString(ch.DisplayName))
		}
		width = min(width, 32)
		for _, ch := range g.Channels {
			var extra []string
			if t := ch.MembershipType; t != "" && t != "standard" {
				extra = append(extra, "("+t+")")
			}
			// A General channel repeats the team description; skip that.
			if d := oneLine(ch.Description, 80); d != "" && !strings.EqualFold(d, oneLine(g.Team.Description, 80)) {
				extra = append(extra, d)
			}
			line := fmt.Sprintf("%s%-*s  %s", indent, width, ch.DisplayName, strings.Join(extra, " "))
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
	}
}

// ChannelThread renders the posts of a channel (oldest first) as markdown:
// each post with its subject, then its replies as quotes.
func ChannelThread(team, channel string, posts []graph.ChannelPost) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Teams channel: %s / %s (%d posts)\n\n", team, channel, len(posts))
	for _, p := range posts {
		if messageText(p.ChatMessage) == "" && len(p.Attachments) == 0 && len(p.Replies) == 0 {
			continue // deleted or empty post without a thread
		}
		b.WriteString("---\n\n")
		if s := strings.TrimSpace(p.Subject); s != "" {
			fmt.Fprintf(&b, "## %s\n\n", s)
		}
		if !writeMessage(&b, p.ChatMessage, "") {
			fmt.Fprintf(&b, "**%s** · %s\n(no text)\n\n", p.SenderName(), p.Created.Local().Format(timeFmt))
		}
		for _, r := range p.Replies {
			writeMessage(&b, r, "> ")
		}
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

// availabilityOrder ranks statuses from most to least reachable.
var availabilityOrder = map[string]int{
	"Available": 0, "AvailableIdle": 1, "Busy": 2, "BusyIdle": 3,
	"DoNotDisturb": 4, "BeRightBack": 5, "Away": 6, "Offline": 7,
	"PresenceUnknown": 8,
}

// SortPeople orders people by reachability, then by name.
func SortPeople(people []graph.Person) {
	rank := func(p graph.Person) int {
		if r, ok := availabilityOrder[p.Presence.Availability]; ok {
			return r
		}
		return len(availabilityOrder)
	}
	sort.SliceStable(people, func(i, j int) bool {
		ri, rj := rank(people[i]), rank(people[j])
		if ri != rj {
			return ri < rj
		}
		return people[i].Name < people[j].Name
	})
}

// Presence prints one line per person: name, availability, and the activity
// only where it adds information (plus an out-of-office note).
func Presence(w io.Writer, people []graph.Person) {
	if len(people) == 0 {
		fmt.Fprintln(w, "no people")
		return
	}
	width := 0
	for _, p := range people {
		width = max(width, utf8.RuneCountInString(p.Name))
	}
	width = min(width, 32)
	for _, p := range people {
		var extra []string
		if a := p.Presence.Activity; a != "" && a != p.Presence.Availability {
			extra = append(extra, a)
		}
		if p.Presence.IsOutOfOffice() {
			extra = append(extra, "out of office")
		}
		line := fmt.Sprintf("%-*s  %-15s %s", width, p.Name,
			p.Presence.Availability, strings.Join(extra, ", "))
		fmt.Fprintln(w, strings.TrimRight(line, " "))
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
	// Teams pads paragraphs with &nbsp;; treat it as a plain space so that
	// padding-only lines become empty and collapse below.
	s = strings.ReplaceAll(s, " ", " ")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = strings.TrimRightFunc(ln, unicode.IsSpace)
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
