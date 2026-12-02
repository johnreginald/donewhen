# Sessions and token usage

DoneWhen can record every Claude Code and OpenCode session: its project, branch, tickets, tokens and cost. You see where tokens go without reading local files.

## What is sent

`donewhen sessions push` reads Claude Code transcripts (`~/.claude/projects/*/*.jsonl`), or OpenCode's own database with `--opencode`. It reads only these fields of each line:

| Field | Used for |
|---|---|
| `sessionId` | the session id |
| `cwd` | the project path (from the first line) |
| `gitBranch` | the branch of each message, and so its ticket key (`feature/biz-277-home` → `BIZ-277`) |
| `timestamp` | start and end time, and the time of each message |
| `message.id` (or the line `uuid` when there is no id) | counting each message once |
| `message.model`, `message.usage` | the tokens of each message |

For each subagent transcript `<session>/subagents/**/agent-<id>.jsonl` it also reads `agent-<id>.meta.json` next to it (BIZ-282), and only these keys:

| Key | Used for |
|---|---|
| `agentType` | the run's type: `implementer`, `reviewer`, `tester`, `general-purpose`, `Explore`, `Plan`, `fork`… |
| `description` | the short task title the coordinator gave the run ("Build BIZ-278 sessions backend"), cut at 300 characters |
| `model` | the run's model, when the file has it |

The run id is the `<id>` of the file name. A run without a meta file is still sent, with its id only. `description` is the **only free text** that leaves the machine.

It **never sends message text, tool input or tool output.** The parser does not even decode them. Message ids are opaque ids, not content. With `--opencode` every field comes from SQL `json_extract`, so the text is not read out of the database either.

- Claude Code writes one line per content block of a message. The same `message.id` can appear on several lines. The importer sends each message once.
- Subagent transcripts are under `<session>/subagents/`, at any depth (also `workflows/wf_*/`). Only `agent-*.jsonl` files are transcripts; `journal.jsonl` is not. Their messages go to the parent session.
- Lines with the model `<synthetic>` are not model calls. The importer skips them.

## OpenCode sessions

`donewhen sessions push --opencode` reads OpenCode's own database (`$XDG_DATA_HOME/opencode/opencode.db`, else `~/.local/share/opencode/opencode.db`; change it with `--db`). It opens the file read-only, so a running OpenCode keeps working. One query reads the session rows and one per 200 sessions reads their model responses; the message text is never selected.

| OpenCode | Used for |
|---|---|
| `session_v2.id` | the session id |
| `session_v2.directory` | the project path |
| `session_v2.parent_id` | the run a child session is: its messages carry the child's id as `agentId` |
| `session_v2.agent`, `session_v2.title` | the run's type and its description — the title may name a ticket ("Research and plan MMY-61") |
| `session_message.id` | counting each response once |
| `message.data` → `tokens`, `cost`, `time.created` | the tokens, the cost and the time of each response |

- A child session is OpenCode's subagent run, the same shape as a Claude Code subagent transcript: its messages belong to the top-level session, attributed by `agentId`. A child of a child is its own run. Only top-level sessions are sent, so no message is claimed twice.
- Reasoning tokens count as **output tokens**: these providers charge the same rate for them.
- A response with no model or no time is skipped: the server refuses a message without a model.
- `--since` skips a top-level session whose whole tree last changed before the date.
- **OpenCode records no git branch.** No message carries one, so no message earns a ticket key from a branch. Keys come from a run's description instead (the server reads `BIZ-278` in "Build BIZ-278 sessions backend"), and only when that prefix is a real issue prefix of some workspace.
- **The cost is the one OpenCode recorded**, sent as `costUsd` when it is not zero. OpenCode prices by plan, not by list price: a token an OpenCode Go membership includes is recorded at $0, which means "nothing to charge here", not "this had no price". So a zero is left to the server, which prices a model it knows from its table — that is how a plan's tokens get a list price. A model the table does not know still costs 0. See Cost below.

## Each message counts once

The server stores one row per message (`ai_session_messages`). A message id is unique in a workspace: **the first session that sends it keeps it.**

- A resumed session copies earlier lines (same message ids) under its new session id. Those messages stay with the first session and are not counted again.
- A push is **additive and idempotent**: it adds the messages the server does not have yet. Sending the same push again changes nothing. Sending only part of a session (for example one subagent file) never reduces it.
- After each push the server rebuilds the session's per-model sums (`ai_session_usage`), its message count, its start and end (the times of its first and last message), and its `issueKeys` (the ticket keys of its messages' branches).
- Each message keeps the branch of its own line and the ticket key that branch names. A long session that moves from `feature/biz-10-a` to `feature/biz-11-b` counts each message for its own ticket.
- `--dir` sends the oldest files first, so a first session gets its messages before the session that resumed it.
- With `--file` (and the hook), the session pushed first keeps the shared messages. If you push a resumed session's file before the original session's file, the resumed session keeps the copied messages. The totals are still right; only which session shows them differs. Push with `--dir` to get the oldest-first order.

## Who made each message (BIZ-282)

Every message carries `agentId`: the subagent run whose transcript holds it. A message of the main transcript has none: it is the **coordinator's**. When a fork copies lines of the main transcript, the copy keeps the coordinator (the first file that holds a message id wins, and the main transcript is read first).

A message's ticket key:

| Message from | Key |
|---|---|
| a run whose `description` names a key (`BIZ-278`, upper case, with a real issue prefix) | that key |
| a run with no key in its description | the key of the message's branch |
| the coordinator | the key of the message's branch |

- A key counts only when its prefix is a real issue prefix: the workspace's own (preferred), one a branch of the session names, or another workspace's. So "Fix UTF-8 bug for BIZ-12" gives `BIZ-12`, and "ISO-8601" gives none.
- Each message also keeps its branch key (`branch_key`). Its `issue_key` is its run's key, else that branch key.
- Runs are stored in `ai_session_agents` (one row per run, unique per workspace; migration `0053_session_agents.sql`). A run belongs to the session that first sent it.
- **Re-push refreshes:** pushing a session again sets `agent_id` and `issue_key` on the messages that session already holds. A run that no longer names a key gives its messages their branch key back, so a wrong key is cleaned by a re-push. The refresh locks the session's rows in message id order, so two pushes of one session wait for each other. Tokens, cost and which session owns a message never change. A push from an older importer (no `agentId`) keeps the stored agent. To fix data saved before BIZ-282, run `donewhen sessions push --dir …` again.

### Coordinator overhead

A hub coordinator sits on one branch (say `feature/biz-102-app-list`) for days while its runs build other tickets. Its own messages would all count for BIZ-102. So the `ticket` summary keeps them apart:

- A message is **coordinator overhead** when its key comes only from its branch (the coordinator's own message, or a run with no key in its description), its session runs agents for another ticket, **and** no run of the session names the branch's ticket.
- Those messages form a separate row with `coordinator: true` and the branch key (the UI shows "Coordinator (branch BIZ-102)").
- A session opened on a ticket's own branch stays that ticket's work: it has no runs for other tickets, or it runs agents for its own ticket too (on `feature/biz-282-…`, runs for BIZ-282 and BIZ-281 → the coordinator's work stays on BIZ-282).
- Limit: a hub on a stale branch that once runs an agent for that branch's ticket counts all its coordinator work there. Move the hub to a branch without a ticket key (or `main`) to avoid it.
- The `issue` group does not split them: it keys every message by its key, as before.

## Cost

The server prices each model when it saves a session, unless the importer sent the cost with the message. The prices are in `internal/models/prices.go` (US dollars per million tokens).

- A message may carry `costUsd`. The importer sends it when it knows a cost of its own, and the server keeps it instead of pricing the message. Claude Code transcripts hold no cost, so the server prices those. The OpenCode importer sends the cost OpenCode recorded, but only when it is not zero: OpenCode writes 0 for a token its plan covers, which is not a price, so a 0 lets the server price the model from the table.
- Check the table against https://www.anthropic.com/pricing. Prices change.
- The cost is stored. A later price change does not rewrite old sessions.
- An unknown model costs 0. The session is still saved. A cost the importer sent is stored even when the model is unknown.
- Cache writes are priced by cache lifetime: 5-minute writes at 1.25 × input, 1-hour writes at 2 × input. The Claude importer reads `usage.cache_creation.ephemeral_5m_input_tokens` and `ephemeral_1h_input_tokens`. When a line has no split, the whole `cache_creation_input_tokens` counts as 5-minute. OpenCode records one cache-write number, which counts as 5-minute.
- Models other than Claude are keyed `provider/model` in the table, so two providers that serve one id at different prices stay apart. The two DeepSeek ids were checked against a recorded OpenCode total to five decimals.
- **A model a plan includes has no cost of its own until it has a row.** The two DeepSeek ids were checked against a recorded OpenCode total to five decimals. A row is what gives a plan's tokens a list price, so add one only when that is what you want to see: `opencode-go/deepseek-v4.1-flash` has a row for exactly that reason, and it books the plan's tokens at the model's published price rather than the $0 the plan charges.
- The longest model id prefix wins, so a row for `x/deepseek-v4.1-flash` also prices `x/deepseek-v4.1-flash-free`. Give a `-free` variant its own row with zero prices when the plan bills nothing for it.
- Because the stored cost is the sum of what the importer knew, the cost-by-kind chart needs a price row to split it. A model with a stored cost but no row shows its total with an empty kind breakdown.

## Send sessions by hand

```sh
export DONEWHEN_URL=https://donewhen.example.com
export DONEWHEN_TOKEN=donewhen_...        # or put the token in ~/.config/donewhen/token
export DONEWHEN_WORKSPACE=biz             # needed when the token is not pinned to one workspace

donewhen sessions push --file ~/.claude/projects/<project>/<session>.jsonl
donewhen sessions push --dir ~/.claude/projects --since 2026-11-01
donewhen sessions push --opencode [--db <opencode.db>] [--since 2026-11-01]
```

- `--dir` reads every `*.jsonl` file under the folder. `--since` skips sessions whose files all last changed before that date.
- `--opencode` reads OpenCode's database instead. `--db` names a database somewhere else; `--since` skips a top-level session whose whole tree last changed before that date.
- Exactly one of `--file`, `--dir` and `--opencode` is required.
- `--file` on a subagent file (`<session>/subagents/…/agent-*.jsonl`) sends it to its parent session. Any other file under `subagents/` (such as `journal.jsonl`) is refused with exit code `2`.
- A session goes in chunks of 2,000 messages per request, so a long session stays under the body size limit.
- It prints one line per session: `sent <id> <tokens> $<cost>`.
- The exit code is `1` if any session failed.
- Sending the same session again changes nothing. The numbers never double.

## Send each session when it ends (hook)

`scripts/claude-session-end.sh` is a Claude Code `SessionEnd` hook. It reads `transcript_path` from the hook input and runs `donewhen sessions push --file <path>` in the background. It always exits `0`, so a session never fails because of DoneWhen.

Add this to `~/.claude/settings.json`. The build does not change your settings: you add it yourself.

```json
{
  "env": {
    "DONEWHEN_URL": "https://donewhen.example.com",
    "DONEWHEN_WORKSPACE": "biz"
  },
  "hooks": {
    "SessionEnd": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/path/to/donewhen/scripts/claude-session-end.sh"
          }
        ]
      }
    ]
  }
}
```

- Keep the token in `~/.config/donewhen/token`, not in `settings.json`.
- The `donewhen` binary must be on `PATH`, or set `DONEWHEN_BIN` to its full path.
- The hook writes the push output to `~/.cache/donewhen/sessions.log` (change it with `DONEWHEN_SESSIONS_LOG`).

## API

All three routes are behind the workspace guard. `PUT` needs an API token or a browser session.

| Method | Path | Input | Result |
|---|---|---|---|
| PUT | `/api/sessions/{externalId}` | `projectPath`, `gitBranch`, `issueKeys`, `startedAt`, `endedAt`, `messages[]` (`id`, `model`, `at`, `branch`, `inputTokens`, `outputTokens`, `cacheReadTokens`, `cacheWrite5mTokens`, `cacheWrite1hTokens`, optional `costUsd`), at most 5,000 per request | `200` the whole saved session with `tokens` and `costUsd` |
| GET | `/api/sessions` | `from`, `to`, `project`, `issue`, `limit` (default 100, max 500) | sessions, newest first, with usage rows and totals; `messages` is the number of messages the session holds |
| GET | `/api/sessions/summary` | `from`, `to`, `project`, `issue`, `group=day\|project\|model\|issue\|kind\|agent_type\|agent\|ticket` | rows `{key, sessions, messages, tokens, cacheReadTokens, costUsd, …}` |

- PUT also takes `agents[]` (`id`, `type`, `description` at most 300 characters, `model`) and `agentId` per message (BIZ-282).
- PUT is additive: the server keeps messages it already has (see above), merges the metadata (earliest start, latest end, union of ticket keys, the branch of the latest push), then rebuilds the sums.
- A usage row has `cacheWriteTokens` (the sum) and `cacheWrite5mTokens`, `cacheWrite1hTokens`.
- A bad body → `400` with `"code": "invalid_session"`. Unknown fields are refused. A message id may appear only once per request.
- `costUsd` per message is optional: sent, the server stores it as the message's cost; absent, the server prices the message from `internal/models/prices.go`. A negative cost → `400`. An explicit `0` is kept: it means the provider billed nothing.
- The server adds the ticket keys of `gitBranch` to `issueKeys`.
- `from` and `to` take a date (`YYYY-MM-DD`, UTC) or an RFC 3339 time. A date in `to` includes that whole day.
- **Summary sums messages, not sessions**, so every grouping adds up to the real total:
  - `group=day`: by the UTC date of each message.
  - `group=issue`: by the ticket key of each message's branch; messages with no key are under `""`.
  - `group=model`: by each message's model.
  - `group=project`: by the project of the message's session.
  - `sessions` is the number of sessions with messages in the group.
  - `from`/`to` filter messages by their time; `issue` filters messages by their key.
  - `group=kind`: four rows `input`, `output`, `cache_read`, `cache_write`. Each model's stored cost is split by token count × the price table, then scaled so the four rows add up to the stored cost. No messages → no rows.
  - `group=agent_type`: `coordinator` and each run type; `runs` is the number of runs (for the coordinator: sessions). A run with no meta is `unknown`.
  - `group=agent`: one row per run: `key` (agent id), `type`, `description`, `issue` (the key its description names, else the most common key of its messages), `model`, `session`, `startedAt`, `endedAt`, `messages`.
  - `group=ticket`: one row per ticket key, plus coordinator rows (`coordinator: true`, see above). `costByType` and `runsByType` split the row by agent type; `lastAt` is its last message.
  - `group=day` rows also carry `kinds` (the day's cost by token kind) for the stacked chart.
  - Every row has `messages` and `cacheReadTokens` (the UI's "average context per message" = cache-read tokens ÷ messages).
- **List** keeps per-session totals. Each session also has `kinds` (its cost by token kind) and `agents` (its runs: `id`, `type`, `description`, `issue`, `model`, `messages`, `tokens`, `costUsd`). `from`/`to` return sessions with at least one message in range (a session with no messages: by its start). `issue` returns sessions with at least one message on that ticket's branch.
- Saving publishes a `session.saved` event. It writes no activity entry.
- The tables are `ai_sessions`, `ai_session_messages` and `ai_session_usage` (migration `0051_agent_sessions.sql`), and `ai_session_agents` (`0053_session_agents.sql`). Costs are `numeric(14,6)`.

## The Sessions page

Four views share one filter header (range, project, ticket; kept in the URL):

| View | Path | Shows |
|---|---|---|
| Overview | `/sessions` | 6 tiles, insights, cost per day stacked by token kind, money by kind and by agent type, top 5 tickets |
| Tickets | `/sessions/tickets` | one row per ticket: build (implementer), review (reviewer) and other cost, runs, tokens, last activity; coordinator rows apart. A row opens the Agents view for that ticket |
| Agents | `/sessions/agents` | one row per run; filter by type (`?type=`) and ticket; sort by cost or start |
| Sessions | `/sessions/list` | breakdown by project and model, and the list; the tickets cell is one line (`BIZ-101 +6`); an open row shows usage per model, cost per kind and the runs |

Insights (`insights()` in `web/src/lib/sessions.js`) each have a threshold and stay hidden below it: cache reads ≥ 50% of cost; the split by agent type; average context ≥ 100,000 tokens per message; one ticket ≥ 25% of cost; reviews ≥ 30% of build cost.
