# teams-scan

Let Claude Code (or any LLM CLI assistant) read your Microsoft Teams chats:
on-demand, read-only access from the command line - "what did I discuss
with X", "pull up that chat", "search my chats for Y". Stdout-first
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
```

All read commands accept `--json`.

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

## Setup

```
go install github.com/crux/teams-scan/cmd/teams-scan@latest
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
  presence, also add `Presence.Read.All` and `User.ReadBasic.All`.

Then:

```
teams-scan setup --client-id <application id> --tenant-id <directory id>
```

## Security model

- Delegated `Chat.Read` only by default: the cached token cannot exceed
  reading the signed-in user's own chats.
- Deep search is strictly opt-in because `ChannelMessage.Read.All` is a
  much broader, admin-consented permission. If you never enable it, the
  token can never carry it.
- Presence is opt-in for the same reason. Its two scopes read the status
  and the basic profile of all users in the organization.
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
