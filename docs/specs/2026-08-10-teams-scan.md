# teams-scan v1

Personal Go CLI that reads Microsoft Teams chats via Microsoft Graph and
renders them as markdown for LLM sessions. Sibling of outlook-scan; same
architecture, auth model, and on-demand/no-mirror philosophy.

## Decision record (2026-08-10)

- Separate repo, not a monorepo with outlook-scan: keeps each tool small
  and single-purpose, keeps two least-privilege app registrations (a mail
  token cannot read chats and vice versa), and preserves outlook-scan's
  established public identity. Shared code (msauth, graph client core,
  bootstrap) is currently copied byte-compatibly; extract to a shared lib
  only when a third tool appears (rule of three).
- Chat.Read consent probed successfully against the tenant before any
  code (15 chats + real messages returned).

## Commands

`setup` / `login` / `status` (identical machinery to outlook-scan),
plus:

- `chats [--max N]` - list chats via
  `/me/chats?$expand=members,lastMessagePreview`, newest message first.
  Graph sorts on the server (`$orderby=lastMessagePreview/createdDateTime
  desc`), so `--max N` returns the N most recent chats. The date shown is
  the time of the last message. (Fixed 2026-12-04: the client sorted only
  the first N chats from the API, by `lastUpdatedDateTime`, which is the
  last change of the chat properties, not the last message.) 1:1 chats
  labelled by the other member, group/meeting chats by topic.
- `read [--save DIR] <chat-id>` - `/me/chats/{id}/messages`, rendered
  chronologically; HTML bodies converted to text; attachments noted.
- `search [--deep] <query>` - see below.

## Search: tiered by privilege

Microsoft gates the Graph Search API for `chatMessage` behind
`Chat.Read` AND `ChannelMessage.Read.All` (confirmed by a 403 during
development). `ChannelMessage.Read.All` reads ALL channel messages
org-wide and needs admin consent - too broad to require by default for a
"search my chats" tool.

- Default: `SearchLocal` - client-side scan of recent messages of recent
  chats (bounded: 20 chats x 50 messages), `Chat.Read` only. Honest about
  its limited reach.
- Opt-in: `SearchDeep` - the server-side Search API over full history.
  Enabled by `login --deep`, which adds `ChannelMessage.Read.All` to the
  requested scopes (persisted as `deep_search: true` in config so refresh
  keeps it). `search --deep` errors with a clear hint if not enabled.

Deep search is requested as a dynamic scope at sign-in; whether it
succeeds depends on the tenant's admin-consent policy for
`ChannelMessage.Read.All`.

## Out of scope for v1

Channel (team) messages beyond what deep search surfaces; posting or
reacting (read-only); attachment content download (chat attachments are
often SharePoint links rather than inline bytes - noted, not fetched).

## Verified 2026-08-10

`chats`, `read`, default `search`, and deep `search` (after `login --deep`)
all verified against the live tenant. Note: the Search API returns a
different chatMessage shape than the chat endpoint - sender under
`from.emailAddress.name` and the text only in the hit `summary`, not
`body` - handled in SearchDeep.
