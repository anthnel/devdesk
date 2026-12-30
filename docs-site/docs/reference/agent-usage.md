# Agent usage

`:agent-usage` (alias `:au`) lists the Claude Code sessions found on this machine,
newest first, with their project and last activity. Sessions are read from
`$CLAUDE_CONFIG_DIR/projects`, or `~/.claude/projects`. Claude Code deletes old
transcripts itself, so old sessions disappear from the list too.

## Keys

| Key | Does |
|---|---|
| `→` / `enter` | Open a session's agents |
| `←` / `esc` | Back to the sessions |
| `tab` | Switch between the **Agents** and **Breakdown** tabs |
| `/` | Filter by project or session ID |
| `.` | Cycle the sort: tree, largest total first, smallest first |
| `ctrl+r` | Read again |

## What a session shows

- **Agents:** the orchestrator and each sub-agent as a tree, with state (running,
  idle, done, unknown), tool calls, duration, models, tokens and share of the
  session total. An agent with no new transcript line for 5 minutes is idle.
- **Breakdown:** the whole session's tokens by category, model and agent, as a
  percentage of tokens.
- A `≥` marks a figure that is a floor because a transcript may be incomplete.

An open session updates every 2 s while it is active. Updates pause after
5 minutes without activity, or while the terminal is not focused. The list of
sessions is not live.

## Costs

DevDesk ships no prices. `Est. cost` is an estimate computed from the prices you
set in the context file, in USD per million tokens; a model with no price shows a
dash.

```yaml
agent_usage:
  prices:
    claude-example-model:
      input: 3
      output: 15
      cache_write_5m: 3.75
      cache_write_1h: 6
      cache_read: 0.3
```

Model names match without regard to case, with or without a `-YYYYMMDD` suffix.
Prices are read at startup and on a context switch. When Claude Code recorded a
total for the session, the header shows it as `Billed`, and `Unattributed` is the
part the estimate does not explain.

## Privacy

Token counts, model names, agent types, the working directory and dates are read.
Prompts, replies, tool output and file paths are never displayed or logged.
