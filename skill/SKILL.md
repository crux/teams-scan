---
name: teams-scan
description: Read and search the user's Microsoft Teams chats, list teams and channels, read channel posts, and check colleagues' online status via the teams-scan CLI. Use when asked to check Teams chats, find a conversation, read a chat or a channel, search chat messages, list teams or channels, or whether someone is online, available, or busy.
---

<!--
Claude Code skill for teams-scan. Copy this directory to
~/.claude/skills/teams-scan/ and personalize the description with the
user's name/account if desired.
-->

# teams-scan - on-demand Microsoft Teams chat access via Graph

A read-only CLI (`teams-scan`, expected on PATH) that queries Teams chats
live. Nothing is stored locally unless `--save` is passed.

## Ground rules

- **Stdout first.** Print results into the session; use `--save DIR` only
  when the user explicitly wants a transcript kept.
- Chat ids look like `19:...@thread.v2` or `19:...@unq.gbl.spaces` - long,
  always quote them.
- Read-only: the tool cannot send, edit, or react to messages.

## Commands

```bash
teams-scan chats [--max N]
    # recent chats: "N. [date] (type) label" + id line
    # type = oneOnOne | group | meeting. 1:1s labelled by the other person.

teams-scan read [--save DIR] [--max N] "CHAT-ID"
    # chat messages, chronological, as a markdown transcript

teams-scan search [--deep] [--max N] "query"
    # default: local scan of recent messages of recent chats (Chat.Read only,
    #   limited reach). Prints "N. [date] sender: text" + chat id.
    # --deep: server-side full-history search; needs deep search enabled once
    #   via `teams-scan login --deep` (broader permission, may need admin).

teams-scan presence "MAIL-or-ID" ...      # named colleagues
teams-scan presence --chat "CHAT-ID"      # internal members of one chat
teams-scan presence --org                 # everyone in the organization
    # status snapshot: "name  availability  [activity, out of office]",
    # most reachable first. Own organization only - external chat members
    # are skipped (Graph would report them falsely as Offline).
    # Needs presence enabled once via `teams-scan login --presence`.
    # --ndjson: one JSON record per person and line (sampled_at, id, mail,
    #   name, availability, activity, out_of_office), for scripts/sampling.

teams-scan teams                          # teams you are a member of
teams-scan channels ["TEAM"]              # channels of one team, or of all teams
teams-scan read --team "TEAM" [--max N] "CHANNEL"
    # newest N posts of a channel (default 30), oldest first; each post with
    # its subject and full reply thread (replies quoted with "> ").
    # TEAM / CHANNEL: name (case-insensitive, unambiguous prefix ok) or id.
    # Needs teams enabled once via `teams-scan login --teams`.

teams-scan chats | status | login | setup
```

All read commands accept `--json`.

## Typical flows

- "Check my Teams chats" → `teams-scan chats`, summarize; offer `read` for any.
- "What did I discuss with X" → `teams-scan chats` to find the id, then
  `teams-scan read "<id>"`.
- "Search my chats for X" → `teams-scan search "X"`. If the user needs full
  history and hits are missing, mention `--deep` (and that it needs a
  one-time `login --deep`).
- "Save that conversation" → `teams-scan read --save DIR "<id>"`.
- "Is X online?" → `teams-scan presence "x@company"`. If only a name is
  known, find the address via `teams-scan presence --org --json` first.
- "Who from that chat is around?" → `teams-scan presence --chat "<id>"`.
- "Which teams / channels do I have?" → `teams-scan channels` (all teams
  with their channels in one call).
- "What's new in the devops channel?" → `teams-scan read --team devops
  General`; use `--max` for more or fewer posts.

## Troubleshooting

- Exit code 3 always means a person must act: run `teams-scan login` (or
  `teams-scan setup`, as the error line says). Exit code 1 is an ordinary
  error; a retry can help.
- `no session` / refresh failure → run `teams-scan login`, relay the URL +
  code at once, wait. The code expires after 15 minutes.
- `AADSTS50078` (MFA expired) → the tenant's MFA policy ended the session;
  run `teams-scan login` again. Opt-in scopes stay enabled.
- `deep search is not enabled` → run `teams-scan login --deep` once.
- `presence is not enabled` → run `teams-scan login --presence` once.
- `teams and channels are not enabled` → run `teams-scan login --teams` once.
- `no team "x"` / `ambiguous` → the error lists the available names; retry
  with one of them.
- Default search only sees recent messages of recent chats; for older
  material use `--deep` (once enabled) or `read` the specific chat.
