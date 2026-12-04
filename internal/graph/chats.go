package graph

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ChatMember struct {
	DisplayName string `json:"displayName"`
	UserID      string `json:"userId"`
	TenantID    string `json:"tenantId"`
	Email       string `json:"email"`
}

type Chat struct {
	ID       string       `json:"id"`
	Topic    string       `json:"topic"`
	ChatType string       `json:"chatType"`
	Updated  time.Time    `json:"lastUpdatedDateTime"` // last change of chat properties
	Members  []ChatMember `json:"members"`
	// LastMessage is the newest message (from $expand=lastMessagePreview).
	LastMessage *struct {
		Created time.Time `json:"createdDateTime"`
	} `json:"lastMessagePreview,omitempty"`
}

// LastActivity returns the time of the newest message. It falls back to
// the last property change for a chat without messages.
func (c Chat) LastActivity() time.Time {
	if c.LastMessage != nil && !c.LastMessage.Created.IsZero() {
		return c.LastMessage.Created
	}
	return c.Updated
}

// Label returns a human name for the chat: its topic if set, otherwise the
// member names joined (excluding self when selfName is provided).
func (c Chat) Label(selfName string) string {
	if t := strings.TrimSpace(c.Topic); t != "" {
		return t
	}
	var names []string
	for _, m := range c.Members {
		if m.DisplayName == "" || m.DisplayName == selfName {
			continue
		}
		names = append(names, m.DisplayName)
	}
	if len(names) == 0 {
		return "(no named members)"
	}
	return strings.Join(names, ", ")
}

// MessageFrom covers both shapes Graph uses: the chat endpoint nests the
// sender under "user", the Search API under "emailAddress".
type MessageFrom struct {
	User *struct {
		DisplayName string `json:"displayName"`
	} `json:"user"`
	EmailAddress *struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	} `json:"emailAddress"`
}

type ChatAttachment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ContentType string `json:"contentType"`
	ContentURL  string `json:"contentUrl"`
}

type ChatMessage struct {
	ID          string       `json:"id"`
	Created     time.Time    `json:"createdDateTime"`
	From        *MessageFrom `json:"from"`
	MessageType string       `json:"messageType"` // "message", "systemEventMessage", ...
	Body        struct {
		ContentType string `json:"contentType"` // "html" or "text"
		Content     string `json:"content"`
	} `json:"body"`
	Attachments []ChatAttachment `json:"attachments"`
}

// SenderName returns the display name of the message author, or a placeholder
// for system messages and unknown senders.
func (m ChatMessage) SenderName() string {
	if m.From != nil {
		if m.From.User != nil && m.From.User.DisplayName != "" {
			return m.From.User.DisplayName
		}
		if m.From.EmailAddress != nil && m.From.EmailAddress.Name != "" {
			return m.From.EmailAddress.Name
		}
	}
	if m.MessageType != "" && m.MessageType != "message" {
		return "(system)"
	}
	return "(unknown)"
}

// Chats lists the user's chats, newest message first. Graph sorts on the
// server, so --max N returns the N most recent chats, not N arbitrary ones.
func (c *Client) Chats(maxN int) ([]Chat, error) {
	if maxN <= 0 {
		maxN = 25
	}
	var out []Chat
	next := "/me/chats?$expand=members,lastMessagePreview" +
		"&$orderby=" + url.QueryEscape("lastMessagePreview/createdDateTime desc") +
		"&$top=" + strconv.Itoa(min(maxN, 50))
	for next != "" && len(out) < maxN {
		var page struct {
			Value []Chat `json:"value"`
			Next  string `json:"@odata.nextLink"`
		}
		if err := c.GetJSON(next, &page); err != nil {
			return out, err
		}
		out = append(out, page.Value...)
		next = page.Next
	}
	if len(out) > maxN {
		out = out[:maxN]
	}
	return out, nil
}

// GetChat fetches one chat's metadata (with members).
func (c *Client) GetChat(chatID string) (*Chat, error) {
	ch := &Chat{}
	err := c.GetJSON("/me/chats/"+url.PathEscape(chatID)+"?$expand=members", ch)
	return ch, err
}

// Messages returns up to maxN messages of a chat, oldest first.
func (c *Client) Messages(chatID string, maxN int) ([]ChatMessage, error) {
	if maxN <= 0 {
		maxN = 30
	}
	var out []ChatMessage
	next := "/me/chats/" + url.PathEscape(chatID) + "/messages?$top=" + strconv.Itoa(min(maxN, 50))
	for next != "" && len(out) < maxN {
		var page struct {
			Value []ChatMessage `json:"value"`
			Next  string        `json:"@odata.nextLink"`
		}
		if err := c.GetJSON(next, &page); err != nil {
			return out, err
		}
		out = append(out, page.Value...)
		next = page.Next
	}
	if len(out) > maxN {
		out = out[:maxN]
	}
	// API returns newest first; render chronologically.
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created.Before(out[j].Created) })
	return out, nil
}

// SearchHit pairs a matched message with the chat it was found in.
type SearchHit struct {
	ChatID    string
	ChatLabel string
	Message   ChatMessage
}

// SearchLocal scans the recent messages of the user's recent chats client-side
// and returns messages whose text contains query (case-insensitive). This is
// the default search: it needs only Chat.Read, but sees only what it scans
// (recent messages of recent chats), not full server history.
func (c *Client) SearchLocal(query string, chatsN, perChat, maxHits int, self string) ([]SearchHit, error) {
	if chatsN <= 0 {
		chatsN = 20
	}
	if perChat <= 0 {
		perChat = 50
	}
	if maxHits <= 0 {
		maxHits = 25
	}
	needle := strings.ToLower(query)
	chats, err := c.Chats(chatsN)
	if err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, ch := range chats {
		if len(hits) >= maxHits {
			break
		}
		msgs, err := c.Messages(ch.ID, perChat)
		if err != nil {
			continue // skip an unreadable chat rather than fail the whole search
		}
		label := ch.Label(self)
		for _, m := range msgs {
			if strings.Contains(strings.ToLower(stripTags(m.Body.Content)), needle) {
				hits = append(hits, SearchHit{ChatID: ch.ID, ChatLabel: label, Message: m})
				if len(hits) >= maxHits {
					break
				}
			}
		}
	}
	return hits, nil
}

// SearchDeep runs a server-side search over all chat messages via the Graph
// Search API. Requires the ChannelMessage.Read.All scope (see `login --deep`);
// without it Graph returns 403.
func (c *Client) SearchDeep(query string, maxN int) ([]SearchHit, error) {
	if maxN <= 0 {
		maxN = 25
	}
	req := map[string]any{
		"requests": []map[string]any{{
			"entityTypes": []string{"chatMessage"},
			"query":       map[string]string{"queryString": query},
			"from":        0,
			"size":        min(maxN, 25),
		}},
	}
	var resp struct {
		Value []struct {
			HitsContainers []struct {
				Hits []struct {
					Summary  string `json:"summary"`
					Resource struct {
						ChatMessage
						ChatID string `json:"chatId"`
					} `json:"resource"`
				} `json:"hits"`
			} `json:"hitsContainers"`
		} `json:"value"`
	}
	if err := c.PostJSON("/search/query", req, &resp); err != nil {
		return nil, err
	}
	var hits []SearchHit
	for _, v := range resp.Value {
		for _, hc := range v.HitsContainers {
			for _, h := range hc.Hits {
				m := h.Resource.ChatMessage
				// The Search API omits the message body; its snippet lives
				// in the hit summary. Use it as the displayed text.
				if strings.TrimSpace(m.Body.Content) == "" {
					m.Body.ContentType = "text"
					m.Body.Content = strings.TrimSpace(h.Summary)
				}
				hits = append(hits, SearchHit{ChatID: h.Resource.ChatID, Message: m})
			}
		}
	}
	return hits, nil
}

var reAnyTag = regexp.MustCompile(`(?s)<[^>]+>`)

// stripTags coarsely removes HTML tags for text matching (kept local to avoid
// importing the render package).
func stripTags(s string) string { return reAnyTag.ReplaceAllString(s, " ") }
