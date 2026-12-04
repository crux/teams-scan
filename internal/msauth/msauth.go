// Package msauth implements the OAuth2 device-code flow against Microsoft
// Entra ID for a public client, with a local token cache and silent refresh.
package msauth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const baseScopes = "openid profile offline_access " +
	"https://graph.microsoft.com/Chat.Read https://graph.microsoft.com/User.Read"

// deepScope enables server-side chat search (Graph Search API over
// chatMessage), which Microsoft gates behind this broad, admin-consent
// permission. Opt-in only.
const deepScope = "https://graph.microsoft.com/ChannelMessage.Read.All"

// presenceScopes enable the presence snapshot: reading presence of users in
// the organization, plus basic profiles to resolve names and mail addresses.
// Opt-in only.
const presenceScopes = "https://graph.microsoft.com/Presence.Read.All " +
	"https://graph.microsoft.com/User.ReadBasic.All"

// teamsScopes enable teams and channels: list the joined teams and their
// channels, and read channel posts. The last scope is shared with deep
// search. Opt-in only.
const teamsScopes = "https://graph.microsoft.com/Team.ReadBasic.All " +
	"https://graph.microsoft.com/Channel.ReadBasic.All " +
	"https://graph.microsoft.com/ChannelMessage.Read.All"

// Config identifies the app registration and tenant. Written by setup,
// read from ~/.teams-scan/config.json.
type Config struct {
	ClientID   string `json:"client_id"`
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name,omitempty"`
	// DeepSearch, when true, adds the ChannelMessage.Read.All scope to
	// sign-ins so `search --deep` (server-side) works.
	DeepSearch bool `json:"deep_search,omitempty"`
	// Presence, when true, adds the presence scopes to sign-ins so
	// `presence` works.
	Presence bool `json:"presence,omitempty"`
	// Teams, when true, adds the teams scopes to sign-ins so `teams`,
	// `channels` and `read --team` work.
	Teams bool `json:"teams,omitempty"`
}

// scopes returns the scope set for sign-ins: the base scopes plus those of
// every enabled opt-in feature, each scope once.
func (c Config) scopes() string {
	parts := []string{baseScopes}
	if c.DeepSearch {
		parts = append(parts, deepScope)
	}
	if c.Presence {
		parts = append(parts, presenceScopes)
	}
	if c.Teams {
		parts = append(parts, teamsScopes)
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range strings.Fields(strings.Join(parts, " ")) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

type tokenCache struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type Auth struct {
	cfg   Config
	cache tokenCache
}

func Dir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ".teams-scan"
	}
	return filepath.Join(home, ".teams-scan")
}

func configPath() string { return filepath.Join(Dir(), "config.json") }
func tokenPath() string  { return filepath.Join(Dir(), "token.json") }

// WriteConfig persists the app/tenant identity to the config file.
func WriteConfig(cfg Config) error {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(), raw, 0o600)
}

// ErrLoginRequired marks failures that only an interactive sign-in can fix:
// no session, or a session the server refuses to renew (for example an
// expired MFA). The CLI exits with code 3 for it.
var ErrLoginRequired = errors.New("interactive login required")

// ErrSetupRequired marks a missing or incomplete configuration. The CLI
// exits with code 3 for it.
var ErrSetupRequired = errors.New("setup required")

func Load() (*Auth, error) {
	raw, err := os.ReadFile(configPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: no config at %s - run `teams-scan setup`", ErrSetupRequired, configPath())
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", configPath(), err)
	}
	a := &Auth{}
	if err := json.Unmarshal(raw, &a.cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", configPath(), err)
	}
	if a.cfg.ClientID == "" || a.cfg.TenantID == "" {
		return nil, fmt.Errorf("%w: %s misses client_id or tenant_id - run `teams-scan setup`",
			ErrSetupRequired, configPath())
	}
	if raw, err := os.ReadFile(tokenPath()); err == nil {
		_ = json.Unmarshal(raw, &a.cache) // corrupt cache just means re-login
	}
	return a, nil
}

func (a *Auth) Config() Config { return a.cfg }

// SetDeepSearch records whether deep (server-side) search is enabled and
// persists it to the config file.
func (a *Auth) SetDeepSearch(v bool) error {
	a.cfg.DeepSearch = v
	return WriteConfig(a.cfg)
}

// SetPresence records whether the presence snapshot is enabled and persists
// it to the config file.
func (a *Auth) SetPresence(v bool) error {
	a.cfg.Presence = v
	return WriteConfig(a.cfg)
}

// SetTeams records whether teams and channels are enabled and persists it
// to the config file.
func (a *Auth) SetTeams(v bool) error {
	a.cfg.Teams = v
	return WriteConfig(a.cfg)
}

// Upgrade applies a changed scope set to the session. It first tries a
// silent refresh, which succeeds when the user already consented to the
// scopes. Otherwise it falls back to an interactive device-code sign-in.
func (a *Auth) Upgrade(w io.Writer) error {
	if a.cache.RefreshToken != "" {
		form := url.Values{
			"client_id":     {a.cfg.ClientID},
			"grant_type":    {"refresh_token"},
			"refresh_token": {a.cache.RefreshToken},
			"scope":         {a.cfg.scopes()},
		}
		_, err := a.tokenRequest(form)
		if err == nil {
			fmt.Fprintln(w, "Session updated without sign-in (consent already in place).")
			return nil
		}
		fmt.Fprintf(w, "Silent update not possible (%v) - signing in.\n", err)
	}
	return a.Login(w)
}

// HasSession reports whether a refresh token is cached.
func (a *Auth) HasSession() bool { return a.cache.RefreshToken != "" }

// ExpiresAt returns the cached access token's expiry (zero if none).
func (a *Auth) ExpiresAt() time.Time { return a.cache.ExpiresAt }

func endpointFor(tenant, kind string) string {
	return "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/" + kind
}

func (a *Auth) endpoint(kind string) string {
	return endpointFor(a.cfg.TenantID, kind)
}

// Token returns a valid access token, refreshing silently when needed.
func (a *Auth) Token() (string, error) {
	if a.cache.AccessToken != "" && time.Now().Add(2*time.Minute).Before(a.cache.ExpiresAt) {
		return a.cache.AccessToken, nil
	}
	if a.cache.RefreshToken == "" {
		return "", fmt.Errorf("%w: no session - run `teams-scan login`", ErrLoginRequired)
	}
	form := url.Values{
		"client_id":     {a.cfg.ClientID},
		"grant_type":    {"refresh_token"},
		"refresh_token": {a.cache.RefreshToken},
		"scope":         {a.cfg.scopes()},
	}
	tok, err := a.tokenRequest(form)
	if err != nil {
		if needsLogin(err) {
			return "", fmt.Errorf("%w: session expired - run `teams-scan login` (%v)", ErrLoginRequired, err)
		}
		return "", fmt.Errorf("token refresh failed: %w", err)
	}
	return tok, nil
}

// Invalidate drops the cached access token, so the next Token call
// refreshes it. The Graph client calls it after a 401.
func (a *Auth) Invalidate() { a.cache.AccessToken = "" }

// needsLogin reports whether a token endpoint error can only be fixed by an
// interactive sign-in. invalid_grant covers expired or revoked sessions,
// expired MFA (AADSTS50078) and password changes. Network errors and
// server errors do not qualify; a later retry may succeed.
func needsLogin(err error) bool {
	var oe *oauthError
	if !errors.As(err, &oe) {
		return false
	}
	switch oe.Code {
	case "invalid_grant", "interaction_required", "consent_required", "login_required",
		"invalid_client", "unauthorized_client":
		return true
	}
	return false
}

// TokenResult is the outcome of a device-code flow.
type TokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
}

// RunDeviceCode executes a device-code flow against the given tenant
// ("organizations" or a tenant id) for an arbitrary public client and
// scope string, printing sign-in instructions to w. Nothing is persisted.
func RunDeviceCode(w io.Writer, tenant, clientID, scope string) (*TokenResult, error) {
	form := url.Values{"client_id": {clientID}, "scope": {scope}}
	resp, err := http.PostForm(endpointFor(tenant, "devicecode"), form)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var dc struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
		Error           string `json:"error"`
		ErrorDesc       string `json:"error_description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&dc); err != nil {
		return nil, err
	}
	if dc.Error != "" {
		return nil, fmt.Errorf("device code request: %s: %s", dc.Error, dc.ErrorDesc)
	}
	fmt.Fprintf(w, "To sign in, open %s and enter code: %s\n", dc.VerificationURI, dc.UserCode)
	fmt.Fprintf(w, "(code valid for %d minutes; waiting for sign-in...)\n", dc.ExpiresIn/60)

	interval := time.Duration(max(dc.Interval, 5)) * time.Second
	deadline := time.Now().Add(time.Duration(dc.ExpiresIn) * time.Second)
	form = url.Values{
		"client_id":   {clientID},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"device_code": {dc.DeviceCode},
	}
	for time.Now().Before(deadline) {
		time.Sleep(interval)
		resp, err := http.PostForm(endpointFor(tenant, "token"), form)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			tok := &TokenResult{}
			if err := json.Unmarshal(body, tok); err != nil {
				return nil, err
			}
			return tok, nil
		}
		oe := &oauthError{}
		if json.Unmarshal(body, oe) == nil && oe.Code != "" {
			switch oe.Code {
			case "authorization_pending":
				continue
			case "slow_down":
				interval += 5 * time.Second
				continue
			}
			return nil, oe
		}
		return nil, fmt.Errorf("token endpoint: HTTP %d", resp.StatusCode)
	}
	return nil, errors.New("device code expired before sign-in completed")
}

// Login runs the device-code flow for the configured app and caches the
// resulting tokens.
func (a *Auth) Login(w io.Writer) error {
	tok, err := RunDeviceCode(w, a.cfg.TenantID, a.cfg.ClientID, a.cfg.scopes())
	if err != nil {
		return err
	}
	a.cache.AccessToken = tok.AccessToken
	a.cache.RefreshToken = tok.RefreshToken
	a.cache.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	if err := a.save(); err != nil {
		return err
	}
	fmt.Fprintf(w, "Signed in. Tokens cached at %s\n", tokenPath())
	return nil
}

type oauthError struct {
	Code string `json:"error"`
	Desc string `json:"error_description"`
}

func (e *oauthError) Error() string {
	d := e.Desc
	if i := strings.IndexByte(d, '\n'); i > 0 {
		d = d[:i]
	}
	return e.Code + ": " + d
}

// tokenRequest posts to the token endpoint, updates and persists the cache.
func (a *Auth) tokenRequest(form url.Values) (string, error) {
	resp, err := http.PostForm(a.endpoint("token"), form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		oe := &oauthError{}
		if json.Unmarshal(body, oe) == nil && oe.Code != "" {
			return "", oe
		}
		return "", fmt.Errorf("token endpoint: HTTP %d", resp.StatusCode)
	}
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &tok); err != nil {
		return "", err
	}
	a.cache.AccessToken = tok.AccessToken
	a.cache.ExpiresAt = time.Now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	if tok.RefreshToken != "" { // rotation: keep old one if none returned
		a.cache.RefreshToken = tok.RefreshToken
	}
	return tok.AccessToken, a.save()
}

func (a *Auth) save() error {
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(a.cache)
	if err != nil {
		return err
	}
	return os.WriteFile(tokenPath(), raw, 0o600)
}
