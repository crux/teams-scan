# teams-scan

Let Claude Code (or any LLM CLI assistant) read your Microsoft Teams chats
and channels: on-demand, read-only access from the command line - "what
did I discuss with X", "pull up that chat", "search my chats for Y",
"what's new in the devops channel", "who is online". Stdout-first
markdown, backed by the Microsoft Graph API; no IT ticket or admin
approval required in most tenants (`teams-scan setup` registers its own
least-privilege app).

Sibling of [outlook-scan](https://github.com/crux/outlook-scan) - same
design, same auth model, Teams chats instead of mail.

## Commands

```
teams-scan setup                       one-time setup: create the Entra app and sign in
teams-scan status                      config, session, signed-in account
teams-scan chats [--max N]             list your recent chats (type, label, id)
teams-scan read [--save DIR] <chat-id> a chat's messages as a chronological transcript
teams-scan search [--deep] <query>     search your chat messages
teams-scan presence <mail|id> ...      status snapshot of colleagues
teams-scan presence --chat <chat-id>   status of the internal members of one chat
teams-scan presence --org              status of everyone in your organization
teams-scan teams                       list the teams you are a member of
teams-scan channels [team]             list the channels of one team, or of all teams
teams-scan read --team <team> <channel> a channel's posts with their reply threads
teams-scan version                     print the version (also --version)
```

All read commands accept `--json`. `presence` also accepts `--ndjson`
for sampling (see below).

### Search: local by default, deep on request

- **Default** (`teams-scan search "vpn"`) scans the recent messages of your
  recent chats client-side. Needs only `Chat.Read`. Sees what it scans -
  recent messages of recent chats - not full server history.
- **Deep** (`teams-scan search --deep "vpn"`) uses the server-side Graph
  Search API over your full chat history. Microsoft gates chat-message
  search behind the broad `ChannelMessage.Read.All` permission, so it is
  opt-in: run `teams-scan login --deep` once (may require admin approval)
  to grant it, then `--deep` works.

### Presence: a status snapshot

`teams-scan presence` shows the Teams status of colleagues at the moment
you run it. Each line shows the name, the availability (Available, Busy,
Away, Offline, ...) and the activity when it adds information. The list
starts with the most reachable people.

- Presence covers users of your own organization only. For external
  users, Graph returns "Offline" instead of an error. Thus
  `presence --chat` skips external members and reports how many it
  skipped.
- Presence is opt-in. Run `teams-scan login --presence` once. It adds
  `Presence.Read.All` and `User.ReadBasic.All`. If you already gave
  consent, the session updates without a new sign-in.
- For sampling, `--ndjson` writes one JSON object per person and line:
  `sampled_at`, `id`, `mail`, `name`, `availability`, `activity`,
  `out_of_office`. `sampled_at` is RFC 3339 in UTC and has the same value
  for all lines of one run. Each line is a complete record, so a job can
  append the output to a file. Notes such as skipped external members go
  to stderr.

### Teams and channels

`teams-scan teams` lists the teams you are a member of.
`teams-scan channels` lists their channels. With a team argument, it
lists the channels of that team only. `teams-scan read --team <team>
<channel>` shows the newest posts of a channel, oldest first. Each post
shows its subject and its complete reply thread. `--max` sets the number
of posts.

Give a team or a channel by name or by id. A name match ignores case, and
an unambiguous prefix is enough: `teams-scan read --team dev General`.

Teams and channels are opt-in. Run `teams-scan login --teams` once. It
adds `Team.ReadBasic.All`, `Channel.ReadBasic.All` and
`ChannelMessage.Read.All`. The last one is shared with deep search and
may need admin approval.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. |
| 1 | Error: network, Graph or input. A later retry can succeed. |
| 2 | Unknown command. |
| 3 | A person must act: run `teams-scan login` (no session, or the session expired, for example after an MFA sign-in frequency ran out) or `teams-scan setup` (no config). |

The error line on stderr names the command to run. A scheduled job can
use code 3 to tell an expired session from a transient error.

## Install

### macOS - Homebrew (recommended)

```sh
brew install crux/tap/teams-scan
```

### Go (every platform)

```sh
go install github.com/crux/teams-scan/cmd/teams-scan@latest
```

`@main` installs the newest commit instead of the newest release. Such a
build reports a Go pseudo-version (`teams-scan --version`). If the shell
does not find `teams-scan` afterwards, add `$(go env GOPATH)/bin` to your
PATH.

### Direct download

Download the archive for your system from the
[releases page](https://github.com/crux/teams-scan/releases). Each
archive has a `.sha256` file next to it. It shows that the download is
complete. It does not prove where the file comes from.

## Platform support

Releases ship archives for macOS (Apple Silicon and Intel) and for Linux
on x86-64. Linux x86-64 was tested on Fedora 45, including the
device-code login on a machine without a browser.

**Linux arm64 and Windows: not released yet.** The code is pure Go,
without CGO and without platform-specific calls, so both build and are
expected to work. They are not tested on real hardware, so no archives
ship for them. Install with `go install` there. On Windows, note that
`~/.teams-scan/token.json` relies on the permissions of your user
profile; the Unix mode `0600` has no effect on that system.

## Setup

```
teams-scan setup
```

`setup` explains what it will do, asks once, and handles the rest: one
browser sign-in, a read-only app registration named `teams-scan` in your
tenant, sign-in to it. The temporary setup permissions it borrows are
removed again automatically; what persists is the app registration,
`~/.teams-scan/config.json`, and your chat session
(`~/.teams-scan/token.json`, 0600, read-only). `teams-scan setup --help`
shows the knobs.

### Manual registration (locked-down tenants, or by preference)

In the [Entra admin center](https://entra.microsoft.com) → *App
registrations* → *New registration*:

- Name e.g. `teams-scan`; single tenant; no redirect URI needed.
- *Authentication* → enable **Allow public client flows**.
- *API permissions* → *Microsoft Graph* → *Delegated* → add `Chat.Read`
  (`User.Read` and `offline_access` come in at sign-in). For deep search,
  also add `ChannelMessage.Read.All` and grant admin consent. For
  presence, also add `Presence.Read.All` and `User.ReadBasic.All`. For
  teams and channels, also add `Team.ReadBasic.All`,
  `Channel.ReadBasic.All` and `ChannelMessage.Read.All`.

Then:

```
teams-scan setup --client-id <application id> --tenant-id <directory id>
```

## Claude Code integration

`skill/SKILL.md` teaches Claude Code the commands and conventions. Copy
it to `~/.claude/skills/teams-scan/SKILL.md`. Personalize the
description with your account if you like. Then "check my Teams chats"
works in any session.

## Security model

- Delegated permissions only: a token acts as the signed-in user and
  cannot read more than that user can.
- By default teams-scan asks only for `Chat.Read`. Deep search, presence,
  and teams and channels are opt-in, because their permissions reach
  further: `ChannelMessage.Read.All` reads the posts of all channels you
  can see, `Presence.Read.All` and `User.ReadBasic.All` read the status
  and the basic profile of all users in the organization.
- The opt-in flags decide what teams-scan asks for, not what a token
  carries. Microsoft puts every permission that you consented to for the
  app registration into each token, on every machine. Example: after
  `login --deep` on one machine, a token on a second machine also carries
  `ChannelMessage.Read.All`, even when its config does not enable deep
  search. To limit an unattended machine, give it its own app
  registration (`teams-scan setup --name <other-name>` on that machine)
  and enable only what it needs there. `Chat.Read` is always part of the
  sign-in.
- Sessions: a tenant with an MFA sign-in-frequency policy ends the
  session when the MFA expires (`AADSTS50078`). Run `teams-scan login`
  again. The login keeps the opt-in scopes from the config.
- Revocation: delete `~/.teams-scan/token.json`; revoke the user's
  sessions or delete the app registration tenant-side.

## Design notes

- Pure Go stdlib; no external dependencies.
- Chat message bodies (HTML) are converted to readable plain text.
- Transcripts render chronologically; 1:1 chats are labelled by the other
  participant, group/meeting chats by their topic.
- Throttling (429/503) is honored via `Retry-After`.

## Development

`make` is the entry point. `make help` lists the targets.

```sh
make build     # bin/teams-scan for this machine
make install   # the dev build into $(go env GOPATH)/bin
make check     # go vet, go test, gofmt check - what CI runs
```

A dev build reports a Go pseudo-version, so `teams-scan --version` shows
the release it builds on, the commit, and `+dirty` for uncommitted
changes.

When Homebrew installed the release as well, its copy usually comes
first in PATH. `which -a teams-scan` shows the order.
`brew unlink teams-scan` lets the dev build win; `brew link teams-scan`
switches back.

### Deploy to your own machines

`make deploy` puts the dev build on other machines of yours over ssh,
without a release:

```sh
cp deploy.conf.example deploy.conf   # once; name your targets there
make deploy                          # check, then build and copy to every target
make deploy TARGET=devbox            # only one target
```

Each target in `deploy.conf` names an ssh host, a directory and the
platform (`linux/amd64`, for example). `deploy.conf` stays local; git
ignores it. The script builds the working tree for each platform with
the release flags, but keeps Go's own version stamp. So `teams-scan
--version` on the target shows the commit, and `+dirty` for uncommitted
changes. It copies the binary to `teams-scan.new` and renames it over
`teams-scan`. A job that starts during the deploy thus runs the old or
the new file, never a half-copied one. A target that already has the
same binary is left alone. Config and token on the target stay
untouched.

## Releasing

For maintainers. Releases come only from CI.

1. Commit and push to `main`.
2. Run `make release VERSION=x.y.z`. The target checks the repo, creates
   the tag `vx.y.z` and pushes it.
3. The `Release` workflow builds the macOS archives, creates the GitHub
   release with notes from the commit log, and updates the Homebrew tap.

Secrets: `HOMEBREW_TAP_TOKEN` - a fine-grained token with Contents read
and write on `crux/homebrew-tap` only; expires 2027-01-30.

The moving parts: `Makefile`, `release.env`, `scripts/`,
`.github/workflows/`.

## License

MIT. See [LICENSE](LICENSE).
