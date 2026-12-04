package graph

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Team is a team the signed-in user is a member of.
type Team struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	IsArchived  bool   `json:"isArchived"`
}

// Channel is a channel of a team.
type Channel struct {
	ID             string `json:"id"`
	DisplayName    string `json:"displayName"`
	Description    string `json:"description"`
	MembershipType string `json:"membershipType"` // standard, private, shared
}

// TeamChannels pairs a team with its channels.
type TeamChannels struct {
	Team     Team      `json:"team"`
	Channels []Channel `json:"channels"`
}

// ChannelPost is a root post of a channel with its reply thread.
type ChannelPost struct {
	ChatMessage
	Subject      string        `json:"subject"`
	Replies      []ChatMessage `json:"replies"`
	RepliesCount int           `json:"replies@odata.count"`
}

// JoinedTeams lists the teams the user is a member of. Requires
// Team.ReadBasic.All.
func (c *Client) JoinedTeams() ([]Team, error) {
	var out []Team
	next := "/me/joinedTeams?$select=id,displayName,description,isArchived"
	for next != "" {
		var page struct {
			Value []Team `json:"value"`
			Next  string `json:"@odata.nextLink"`
		}
		if err := c.GetJSON(next, &page); err != nil {
			return out, err
		}
		out = append(out, page.Value...)
		next = page.Next
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].DisplayName) < strings.ToLower(out[j].DisplayName)
	})
	return out, nil
}

// Channels lists the channels of a team that the user can see. Requires
// Channel.ReadBasic.All.
func (c *Client) Channels(teamID string) ([]Channel, error) {
	var out []Channel
	next := "/teams/" + url.PathEscape(teamID) +
		"/channels?$select=id,displayName,description,membershipType"
	for next != "" {
		var page struct {
			Value []Channel `json:"value"`
			Next  string    `json:"@odata.nextLink"`
		}
		if err := c.GetJSON(next, &page); err != nil {
			return out, err
		}
		out = append(out, page.Value...)
		next = page.Next
	}
	return out, nil
}

// ResolveTeam finds a joined team by id or by name (case-insensitive; an
// unambiguous prefix also matches).
func (c *Client) ResolveTeam(key string) (*Team, error) {
	teams, err := c.JoinedTeams()
	if err != nil {
		return nil, err
	}
	names := make([]string, len(teams))
	ids := make([]string, len(teams))
	for i, t := range teams {
		names[i], ids[i] = t.DisplayName, t.ID
	}
	i, err := match("team", key, names, ids)
	if err != nil {
		return nil, err
	}
	return &teams[i], nil
}

// ResolveChannel finds a channel of a team by id or by name
// (case-insensitive; an unambiguous prefix also matches).
func (c *Client) ResolveChannel(teamID, key string) (*Channel, error) {
	chans, err := c.Channels(teamID)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(chans))
	ids := make([]string, len(chans))
	for i, ch := range chans {
		names[i], ids[i] = ch.DisplayName, ch.ID
	}
	i, err := match("channel", key, names, ids)
	if err != nil {
		return nil, err
	}
	return &chans[i], nil
}

// match returns the index of the entry whose id equals key, else whose name
// equals key case-insensitively, else whose name starts with key - if that
// prefix match is unique.
func match(kind, key string, names, ids []string) (int, error) {
	for i, id := range ids {
		if id == key {
			return i, nil
		}
	}
	lk := strings.ToLower(strings.TrimSpace(key))
	for i, n := range names {
		if strings.ToLower(n) == lk {
			return i, nil
		}
	}
	var hits []int
	for i, n := range names {
		if strings.HasPrefix(strings.ToLower(n), lk) {
			hits = append(hits, i)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	if len(hits) > 1 {
		return -1, fmt.Errorf("%s %q is ambiguous; available: %s", kind, key, strings.Join(quoted, ", "))
	}
	return -1, fmt.Errorf("no %s %q; available: %s", kind, key, strings.Join(quoted, ", "))
}

// ChannelPosts returns up to maxN root posts of a channel with their full
// reply threads, oldest post first and replies in order. Requires
// ChannelMessage.Read.All.
func (c *Client) ChannelPosts(teamID, channelID string, maxN int) ([]ChannelPost, error) {
	if maxN <= 0 {
		maxN = 20
	}
	base := "/teams/" + url.PathEscape(teamID) + "/channels/" + url.PathEscape(channelID) + "/messages"
	var out []ChannelPost
	next := base + "?$top=" + strconv.Itoa(min(maxN, 50)) + "&$expand=replies"
	for next != "" && len(out) < maxN {
		var page struct {
			Value []ChannelPost `json:"value"`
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
	for i := range out {
		p := &out[i]
		// The expansion can be cut short; fetch long threads completely.
		if p.RepliesCount > len(p.Replies) {
			replies, err := c.replies(base + "/" + url.PathEscape(p.ID) + "/replies?$top=50")
			if err != nil {
				return out, err
			}
			p.Replies = replies
		}
		sort.SliceStable(p.Replies, func(a, b int) bool {
			return p.Replies[a].Created.Before(p.Replies[b].Created)
		})
	}
	// The API returns the newest posts first; render chronologically.
	sort.SliceStable(out, func(a, b int) bool { return out[a].Created.Before(out[b].Created) })
	return out, nil
}

func (c *Client) replies(next string) ([]ChatMessage, error) {
	var out []ChatMessage
	for next != "" {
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
	return out, nil
}
