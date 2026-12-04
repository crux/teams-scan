// teams-scan is an on-demand, read-only Microsoft Teams chat query tool
// backed by Microsoft Graph: list chats, read transcripts, search messages -
// stdout-first markdown for consumption by LLM sessions (--save opt-in).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/crux/teams-scan/internal/bootstrap"
	"github.com/crux/teams-scan/internal/graph"
	"github.com/crux/teams-scan/internal/msauth"
	"github.com/crux/teams-scan/internal/render"
)

func usage() {
	fmt.Fprintln(os.Stderr, `usage: teams-scan <command> [flags] [args]

commands:
  setup                       one-time setup: create the Entra app and sign in
  login    [flags]            sign in via device code (tokens cached)
  status                      show config, session, and signed-in user
  chats    [flags]            list your recent chats (metadata)
  read     [flags] <id>       read a chat's messages as a transcript
  read     --team T <channel> read a team channel's posts with their replies
  search   [flags] <query>    search your chat messages
  presence [flags] [user...]  online status snapshot of colleagues
  teams    [flags]            list the teams you are a member of
  channels [flags] [team]     list the channels of one team, or of all teams
  version                     print the version (also --version)

flags (chats):    --max N  --json
flags (read):     --max N  --save DIR  --json  [--team NAME|ID]
flags (search):   --max N  --deep  --json
flags (presence): --chat ID | --org | <mail|id> ...   --json | --ndjson
flags (teams):    --json
flags (channels): --json
flags (login):    --deep  --presence  --teams

Teams and channels can be given by name (case-insensitive, an unambiguous
prefix is enough) or by id.

Opt-in features, each enabled once with a login flag:
  --deep      search --deep: server-side search over your full history
              (ChannelMessage.Read.All, may need admin approval)
  --presence  presence: own organization only; external chat members are
              skipped (Presence.Read.All, User.ReadBasic.All)
  --teams     teams, channels, read --team (Team.ReadBasic.All,
              Channel.ReadBasic.All, ChannelMessage.Read.All)
By default search scans recent messages of your recent chats (Chat.Read).

Exit codes: 0 success, 1 error, 2 usage, 3 a person must act - run
"teams-scan login" (session missing or expired, e.g. MFA) or
"teams-scan setup" (no config).

Flags come before positional arguments.`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "--version", "-version", "version":
		fmt.Println(versionString())
		return
	}
	cmds := map[string]func([]string) error{
		"setup":    cmdSetup,
		"login":    cmdLogin,
		"status":   func([]string) error { return cmdStatus() },
		"chats":    cmdChats,
		"read":     cmdRead,
		"search":   cmdSearch,
		"presence": cmdPresence,
		"teams":    cmdTeams,
		"channels": cmdChannels,
	}
	cmd, ok := cmds[os.Args[1]]
	if !ok {
		usage()
		os.Exit(2)
	}
	if err := cmd(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(exitCode(err))
	}
}

// Exit codes: 0 success, 1 error (network, Graph, input), 2 usage,
// 3 a person must act: run `teams-scan login` or `teams-scan setup`.
// Unattended callers use 3 to tell an expired session from a transient
// error.
func exitCode(err error) int {
	if errors.Is(err, msauth.ErrLoginRequired) || errors.Is(err, msauth.ErrSetupRequired) {
		return 3
	}
	return 1
}

func client() (*graph.Client, error) {
	auth, err := msauth.Load()
	if err != nil {
		return nil, err
	}
	return graph.New(auth), nil
}

// selfName returns the signed-in user's display name (best-effort, "" on error)
// so 1:1 chat labels can exclude the user themselves.
func selfName(c *graph.Client) string {
	if me, err := c.Me(); err == nil {
		return me.DisplayName
	}
	return ""
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	yes := fs.Bool("yes", false, "skip the confirmation prompt")
	name := fs.String("name", "teams-scan", "app registration display name")
	viaClient := fs.String("via-client", "", "alternative bootstrap public client id")
	keep := fs.Bool("keep-bootstrap-consent", false, "do not remove the setup permissions afterwards")
	clientID := fs.String("client-id", "", "manual mode: client id of a portal-created app registration")
	tenantID := fs.String("tenant-id", "", "manual mode: directory (tenant) id")
	fs.Parse(args)

	if *clientID != "" || *tenantID != "" {
		if *clientID == "" || *tenantID == "" {
			return fmt.Errorf("manual mode needs both --client-id and --tenant-id")
		}
		if err := msauth.WriteConfig(msauth.Config{ClientID: *clientID, TenantID: *tenantID}); err != nil {
			return err
		}
		fmt.Println("Config written.")
		return cmdLogin(nil)
	}

	if auth, err := msauth.Load(); err == nil {
		cfg := auth.Config()
		fmt.Printf("Already set up (tenant %s, app %s).\n", cfg.TenantID, cfg.ClientID)
		if auth.HasSession() {
			fmt.Println("A session exists - you're good. See `teams-scan status`.")
		} else {
			fmt.Println("No session yet - run `teams-scan login`.")
		}
		fmt.Println("To redo setup, delete ~/.teams-scan/config.json first.")
		return nil
	}

	fmt.Println("teams-scan setup will:")
	fmt.Println("  1. Ask you to sign in once in the browser (device code).")
	fmt.Printf("  2. Create a read-only app registration %q in your Microsoft 365 tenant.\n", *name)
	fmt.Println("  3. Sign you in to it. Chat access is read-only, your own chats only.")
	fmt.Println("(Prefer doing this by hand? See the manual registration section in the README.)")
	if !*yes {
		fmt.Print("Proceed? [Y/n] ")
		var answer string
		fmt.Scanln(&answer)
		answer = strings.ToLower(strings.TrimSpace(answer))
		if answer != "" && answer != "y" && answer != "yes" {
			fmt.Println("Aborted - nothing was changed.")
			return nil
		}
	}
	return bootstrap.Run(os.Stdout, bootstrap.Options{
		Name:        *name,
		ViaClient:   *viaClient,
		KeepConsent: *keep,
	})
}

func cmdLogin(args []string) error {
	fs := flag.NewFlagSet("login", flag.ExitOnError)
	deep := fs.Bool("deep", false, "also request ChannelMessage.Read.All for server-side `search --deep`")
	presence := fs.Bool("presence", false, "also request Presence.Read.All + User.ReadBasic.All for `presence`")
	teams := fs.Bool("teams", false, "also request the teams and channels scopes for `teams`, `channels`, `read --team`")
	fs.Parse(args)
	auth, err := msauth.Load()
	if err != nil {
		return err
	}
	if !*deep && !*presence && !*teams {
		return auth.Login(os.Stdout)
	}
	if *teams {
		fmt.Println("Enabling teams and channels: requests Team.ReadBasic.All,")
		fmt.Println("Channel.ReadBasic.All and ChannelMessage.Read.All (may need admin approval).")
		if err := auth.SetTeams(true); err != nil {
			return err
		}
	}
	if *deep {
		fmt.Println("Enabling deep search: requests the broader ChannelMessage.Read.All")
		fmt.Println("permission (may need admin approval).")
		if err := auth.SetDeepSearch(true); err != nil {
			return err
		}
	}
	if *presence {
		fmt.Println("Enabling presence: requests Presence.Read.All and User.ReadBasic.All")
		fmt.Println("(status and basic profile of users in your organization).")
		if err := auth.SetPresence(true); err != nil {
			return err
		}
	}
	return auth.Upgrade(os.Stdout)
}

func cmdStatus() error {
	auth, err := msauth.Load()
	if err != nil {
		return err
	}
	cfg := auth.Config()
	fmt.Printf("tenant:    %s (%s)\n", cfg.TenantName, cfg.TenantID)
	fmt.Printf("client_id: %s\n", cfg.ClientID)
	if !auth.HasSession() {
		fmt.Println("session:   none - run `teams-scan login`")
		return nil
	}
	if exp := auth.ExpiresAt(); time.Now().Before(exp) {
		fmt.Printf("session:   access token valid for %s\n", time.Until(exp).Round(time.Second))
	} else {
		fmt.Println("session:   access token expired (will refresh silently)")
	}
	me, err := graph.New(auth).Me()
	if err != nil {
		return err
	}
	fmt.Printf("account:   %s (%s)\n", me.UserPrincipalName, me.DisplayName)
	return nil
}

func cmdChats(args []string) error {
	fs := flag.NewFlagSet("chats", flag.ExitOnError)
	maxN := fs.Int("max", 25, "maximum chats")
	asJSON := fs.Bool("json", false, "raw JSON output")
	fs.Parse(args)
	c, err := client()
	if err != nil {
		return err
	}
	chats, err := c.Chats(*maxN)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(chats)
	}
	render.Chats(os.Stdout, chats, selfName(c))
	return nil
}

func cmdRead(args []string) error {
	fs := flag.NewFlagSet("read", flag.ExitOnError)
	maxN := fs.Int("max", 30, "maximum messages (with --team: maximum posts, each with all replies)")
	save := fs.String("save", "", "write transcript to this directory instead of stdout")
	team := fs.String("team", "", "read a channel of this team (name or id) instead of a chat")
	asJSON := fs.Bool("json", false, "raw JSON output")
	fs.Parse(args)
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: teams-scan read [--max N] [--save DIR] <chat-id>\n" +
			"       teams-scan read --team <team> [--max N] [--save DIR] <channel>")
	}
	if *team != "" {
		return readChannel(*team, fs.Arg(0), *maxN, *save, *asJSON)
	}
	c, err := client()
	if err != nil {
		return err
	}
	chatID := fs.Arg(0)
	msgs, err := c.Messages(chatID, *maxN)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(msgs)
	}
	chat, err := c.GetChat(chatID)
	if err != nil {
		chat = nil // labeling falls back to "chat"; transcript still renders
	}
	self := selfName(c)
	md := render.Messages(chat, self, msgs)
	if *save != "" {
		label := "chat"
		if chat != nil {
			label = chat.Label(self)
		}
		path, err := render.Save(*save, render.Today(), label, md)
		if err != nil {
			return err
		}
		fmt.Println("saved:", path)
		return nil
	}
	fmt.Print(md)
	return nil
}

func cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	maxN := fs.Int("max", 25, "maximum results")
	deep := fs.Bool("deep", false, "server-side search over full history (needs deep search enabled)")
	asJSON := fs.Bool("json", false, "raw JSON output")
	fs.Parse(args)
	query := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if query == "" {
		return fmt.Errorf("usage: teams-scan search [--max N] [--deep] <query>")
	}
	auth, err := msauth.Load()
	if err != nil {
		return err
	}
	c := graph.New(auth)

	var hits []graph.SearchHit
	if *deep {
		if !auth.Config().DeepSearch {
			return fmt.Errorf("deep search is not enabled - run `teams-scan login --deep` once " +
				"to grant the broader permission, then retry")
		}
		hits, err = c.SearchDeep(query, *maxN)
		if err != nil {
			return err
		}
	} else {
		hits, err = c.SearchLocal(query, 20, 50, *maxN, selfName(c))
		if err != nil {
			return err
		}
	}
	if *asJSON {
		return printJSON(hits)
	}
	render.SearchHits(os.Stdout, hits)
	return nil
}

func cmdPresence(args []string) error {
	fs := flag.NewFlagSet("presence", flag.ExitOnError)
	chatID := fs.String("chat", "", "members of this chat (internal members only)")
	org := fs.Bool("org", false, "everyone in your organization")
	asJSON := fs.Bool("json", false, "raw JSON output")
	ndjson := fs.Bool("ndjson", false, "one JSON record per person and line, with sampled_at (for sampling)")
	fs.Parse(args)
	if *asJSON && *ndjson {
		return fmt.Errorf("use either --json or --ndjson")
	}

	modes := 0
	for _, set := range []bool{*chatID != "", *org, fs.NArg() > 0} {
		if set {
			modes++
		}
	}
	if modes != 1 {
		return fmt.Errorf("usage: teams-scan presence (--chat <chat-id> | --org | <mail|id> ...)")
	}

	auth, err := msauth.Load()
	if err != nil {
		return err
	}
	if !auth.Config().Presence {
		return fmt.Errorf("presence is not enabled - run `teams-scan login --presence` once " +
			"to grant the permission, then retry")
	}
	c := graph.New(auth)

	var people []graph.Person
	footer := ""
	switch {
	case *chatID != "":
		chat, err := c.GetChat(*chatID)
		if err != nil {
			return err
		}
		tenant := auth.Config().TenantID
		skipped := 0
		for _, m := range chat.Members {
			// Graph reports external users as "Offline" instead of failing,
			// so external members are skipped rather than shown wrongly.
			if m.UserID == "" || m.TenantID != tenant {
				skipped++
				continue
			}
			people = append(people, graph.Person{ID: m.UserID, Name: m.DisplayName, Mail: m.Email})
		}
		if skipped > 0 {
			footer = fmt.Sprintf("%d external member(s) skipped - presence covers your organization only", skipped)
		}
	case *org:
		users, err := c.Users()
		if err != nil {
			return err
		}
		for _, u := range users {
			people = append(people, graph.Person{ID: u.ID, Name: u.DisplayName, Mail: u.Mail})
		}
	default:
		for _, key := range fs.Args() {
			u, err := c.LookupUser(key)
			if err != nil {
				return fmt.Errorf("user %q: %w", key, err)
			}
			people = append(people, graph.Person{ID: u.ID, Name: u.DisplayName, Mail: u.Mail})
		}
	}

	people = dedupePeople(people)
	ids := make([]string, len(people))
	for i, p := range people {
		ids[i] = p.ID
	}
	sampledAt := time.Now().UTC().Format(time.RFC3339) // one value for the whole run
	presences, err := c.Presences(ids)
	if err != nil {
		return err
	}
	for i := range people {
		p, ok := presences[people[i].ID]
		if !ok {
			p = graph.Presence{ID: people[i].ID, Availability: "PresenceUnknown"}
		}
		people[i].Presence = p
	}
	render.SortPeople(people)

	if *ndjson {
		// The footer goes to stderr, so stdout stays pure NDJSON.
		if footer != "" {
			fmt.Fprintln(os.Stderr, footer)
		}
		return writePresenceNDJSON(people, sampledAt)
	}
	if *asJSON {
		return printJSON(people)
	}
	render.Presence(os.Stdout, people)
	if footer != "" {
		fmt.Println(footer)
	}
	return nil
}

// presenceRecord is one NDJSON line of `presence --ndjson`: a flat,
// self-contained sample, for append-only files.
type presenceRecord struct {
	SampledAt    string `json:"sampled_at"`
	ID           string `json:"id"`
	Mail         string `json:"mail"`
	Name         string `json:"name"`
	Availability string `json:"availability"`
	Activity     string `json:"activity"`
	OutOfOffice  bool   `json:"out_of_office"`
}

func writePresenceNDJSON(people []graph.Person, sampledAt string) error {
	enc := json.NewEncoder(os.Stdout) // Encode writes one line per value
	enc.SetEscapeHTML(false)
	for _, p := range people {
		rec := presenceRecord{
			SampledAt:    sampledAt,
			ID:           p.ID,
			Mail:         p.Mail,
			Name:         p.Name,
			Availability: p.Presence.Availability,
			Activity:     p.Presence.Activity,
			OutOfOffice:  p.Presence.IsOutOfOffice(),
		}
		if err := enc.Encode(rec); err != nil {
			return err
		}
	}
	return nil
}

// dedupePeople drops repeated user ids, keeping the first occurrence.
func dedupePeople(people []graph.Person) []graph.Person {
	seen := map[string]bool{}
	out := people[:0]
	for _, p := range people {
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		out = append(out, p)
	}
	return out
}

// teamsClient returns a Graph client after it checks that the teams feature
// is enabled.
func teamsClient() (*graph.Client, error) {
	auth, err := msauth.Load()
	if err != nil {
		return nil, err
	}
	if !auth.Config().Teams {
		return nil, fmt.Errorf("teams and channels are not enabled - run `teams-scan login --teams` " +
			"once to grant the permissions, then retry")
	}
	return graph.New(auth), nil
}

func cmdTeams(args []string) error {
	fs := flag.NewFlagSet("teams", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "raw JSON output")
	fs.Parse(args)
	c, err := teamsClient()
	if err != nil {
		return err
	}
	teams, err := c.JoinedTeams()
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(teams)
	}
	render.Teams(os.Stdout, teams)
	return nil
}

func cmdChannels(args []string) error {
	fs := flag.NewFlagSet("channels", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "raw JSON output")
	fs.Parse(args)
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: teams-scan channels [--json] [team]")
	}
	c, err := teamsClient()
	if err != nil {
		return err
	}
	var teams []graph.Team
	if fs.NArg() == 1 {
		t, err := c.ResolveTeam(fs.Arg(0))
		if err != nil {
			return err
		}
		teams = []graph.Team{*t}
	} else if teams, err = c.JoinedTeams(); err != nil {
		return err
	}
	var groups []graph.TeamChannels
	for _, t := range teams {
		chans, err := c.Channels(t.ID)
		if err != nil {
			return fmt.Errorf("channels of %q: %w", t.DisplayName, err)
		}
		groups = append(groups, graph.TeamChannels{Team: t, Channels: chans})
	}
	if *asJSON {
		return printJSON(groups)
	}
	render.Channels(os.Stdout, groups)
	return nil
}

// readChannel prints (or saves) the posts of a team channel with their
// reply threads.
func readChannel(teamKey, channelKey string, maxN int, save string, asJSON bool) error {
	c, err := teamsClient()
	if err != nil {
		return err
	}
	team, err := c.ResolveTeam(teamKey)
	if err != nil {
		return err
	}
	channel, err := c.ResolveChannel(team.ID, channelKey)
	if err != nil {
		return err
	}
	posts, err := c.ChannelPosts(team.ID, channel.ID, maxN)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(posts)
	}
	md := render.ChannelThread(team.DisplayName, channel.DisplayName, posts)
	if save != "" {
		path, err := render.Save(save, render.Today(), team.DisplayName+"-"+channel.DisplayName, md)
		if err != nil {
			return err
		}
		fmt.Println("saved:", path)
		return nil
	}
	fmt.Print(md)
	return nil
}
