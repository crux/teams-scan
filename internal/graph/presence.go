package graph

import (
	"fmt"
	"net/url"
	"strings"
)

// Presence is one user's Teams status at the time of the request.
type Presence struct {
	ID           string `json:"id"`
	Availability string `json:"availability"` // Available, Busy, Away, Offline, ...
	Activity     string `json:"activity"`     // InAMeeting, InACall, OffWork, ...
	OutOfOffice  *struct {
		IsOutOfOffice bool `json:"isOutOfOffice"`
	} `json:"outOfOfficeSettings"`
}

// IsOutOfOffice reports whether the user set an out-of-office status.
func (p Presence) IsOutOfOffice() bool {
	return p.OutOfOffice != nil && p.OutOfOffice.IsOutOfOffice
}

// Person pairs a directory user with a presence snapshot.
type Person struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Mail     string   `json:"mail,omitempty"`
	Presence Presence `json:"presence"`
}

// DirUser is a user from the organization directory (basic profile only).
type DirUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Mail        string `json:"mail"`
	UPN         string `json:"userPrincipalName"`
}

// maxPresenceIDs is the Graph limit of ids per getPresencesByUserId call.
const maxPresenceIDs = 650

// Presences returns the presence of the given users, keyed by user id.
// Requires Presence.Read.All. Only users in the signed-in user's tenant give
// meaningful results: for external users Graph returns "Offline" instead of
// an error, so callers must filter external users before they call this.
func (c *Client) Presences(ids []string) (map[string]Presence, error) {
	out := map[string]Presence{}
	for start := 0; start < len(ids); start += maxPresenceIDs {
		end := min(start+maxPresenceIDs, len(ids))
		var resp struct {
			Value []Presence `json:"value"`
		}
		body := map[string][]string{"ids": ids[start:end]}
		if err := c.PostJSON("/communications/getPresencesByUserId", body, &resp); err != nil {
			return out, err
		}
		for _, p := range resp.Value {
			out[p.ID] = p
		}
	}
	return out, nil
}

// LookupUser resolves a user by object id, user principal name, or mail
// address. A mail address can differ from the UPN, so a failed direct lookup
// of an address falls back to a mail filter. Requires User.ReadBasic.All.
func (c *Client) LookupUser(key string) (*DirUser, error) {
	const sel = "$select=id,displayName,mail,userPrincipalName"
	u := &DirUser{}
	err := c.GetJSON("/users/"+url.PathEscape(key)+"?"+sel, u)
	if err == nil || !strings.Contains(key, "@") || !strings.Contains(err.Error(), "HTTP 404") {
		return u, err
	}
	var page struct {
		Value []DirUser `json:"value"`
	}
	filter := "mail eq '" + strings.ReplaceAll(key, "'", "''") + "'"
	if ferr := c.GetJSON("/users?$filter="+url.QueryEscape(filter)+"&"+sel, &page); ferr != nil {
		return nil, ferr
	}
	if len(page.Value) == 0 {
		return nil, fmt.Errorf("no user with address %s in this organization", key)
	}
	return &page.Value[0], nil
}

// Users lists all users in the organization directory. Requires
// User.ReadBasic.All.
func (c *Client) Users() ([]DirUser, error) {
	var out []DirUser
	next := "/users?$select=id,displayName,mail,userPrincipalName&$top=999"
	for next != "" {
		var page struct {
			Value []DirUser `json:"value"`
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
