# Teams and channels

## Goal

List the teams of the user and their channels, and read the posts of a
channel. The v1 spec kept channels out of scope. This spec adds them.

## Commands

- `teams` - the joined teams: name and description. A description that
  only repeats the name is left out.
- `channels [team]` - the channels of one team. Without an argument, the
  channels of all teams, grouped by team. The description of a General
  channel repeats the team description, so it is left out.
- `read --team <team> <channel>` - the newest posts of a channel, shown
  oldest first. Each post shows its subject and its complete reply
  thread. `--max` sets the number of posts. `--save` and `--json` work as
  for chats.

A team or a channel is given by id or by name. A name match ignores case.
An unambiguous prefix also matches. If no entry or more than one entry
matches, the error lists the available names.

## Graph calls

- `GET /me/joinedTeams` - the joined teams.
- `GET /teams/{id}/channels` - the channels of a team that the user can
  see.
- `GET /teams/{id}/channels/{id}/messages?$top=N&$expand=replies` - the
  root posts with their replies. The response gives
  `replies@odata.count`. If the expansion holds fewer replies than this
  count, the client gets the complete thread from
  `.../messages/{id}/replies`.

The API returns the newest posts first. The client sorts posts and
replies chronologically.

## Permissions

Teams and channels are opt-in. `login --teams` sets `teams: true` in the
config and adds three delegated scopes:

- `Team.ReadBasic.All` - names and descriptions of the joined teams.
- `Channel.ReadBasic.All` - names and descriptions of their channels.
- `ChannelMessage.Read.All` - the posts of channels. Deep search uses the
  same scope and it may need admin approval.

The client merges the scopes of all enabled features and sends each
scope once. In the probe, the first two scopes needed no admin consent.

## Rendering

Channel posts use the same message renderer as chats. A reply is a
quote (`> `) below its post. A post without text, without attachments and
without replies (for example a deleted post) is skipped.

Teams pads paragraphs with `&nbsp;`. The HTML converter now treats a
non-breaking space as a space, so padding-only lines collapse. This also
improves chat transcripts.

## Verified 2026-12-03

`teams`, `channels` with and without a team, a name prefix, the error for
an unknown team, `read --team` with replies, and `--json` against the live
tenant. `login --teams` updated the session without a new sign-in.
