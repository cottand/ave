# TODOs

Things we agreed to do later, roughly grouped. The v0 agent design is in `CONTEXT.md`.

## Agents

- **claude-cli relay optimisation**: the Hermes `claude-subscription-directsdk` plugin points `ANTHROPIC_BASE_URL` at
  a loopback relay that:
  - moves the "Today's date" line into the system prompt;
  - strips the CLI's account-email reminder;
  - places `cache_control` breakpoints;
  - forwards only one upstream request per turn;
  - reports the caller as itself rather than `sdk-cli` (measured ~1.7x slower usage-window burn under `sdk-cli`).

  It only makes sense if subscription limits become a problem. It rewrites official-client traffic, so check
  Anthropic's terms first.
- **claude-cli fidelity**:
  - Parse `--output-format stream-json` for structured citations instead of the inline "Sources:" text.
  - Get a real web search count; the CLI's result `usage` reports 0.
  - Find a lighter way to pass history than rendering the transcript into one prompt.
- **More adapters**: OpenAI, ollama, Bedrock / Vertex (the Claude SDK has `bedrock` and `vertex` packages).
- **Plugin system**: load third-party adapters as Wasm modules via wazero or Extism, not wasmer-go, which needs CGO. The
  host must provide HTTP (with an allowlist) and config/secrets. Boundary types are already plain JSON for this.
- **Per-chat agent binding**: chats choose their bot/agent instead of one global `agent.*` config, possibly with several
  bots per chat.

## Tools and progress

- **Self-owned tools (Hermes-style)**: portable `web_search` / `web_extract` with pluggable backends, replacing Claude's
  server-side search, plus a tool abstraction shared by all adapters.
- **Tool-use reporting**: emit `agent.Event`s (tool started/finished, search queries) and render them as Trace lines.
- **Streaming**: text deltas over SSE so replies render as they are written.

## Conversation and context

- **Faithful replay**: send stored raw provider output (`turns.raw`) back to the same provider instead of plain text,
  together with prompt caching.
- **Context management**: compress or summarise old turns once the transcript nears the context window (cf. Hermes'
  `ContextEngine`: prune old tool output first, then summarise the middle, keeping the head and tail).
- **Busy-input modes**: besides batching, interrupt-and-restart and steering the running turn.

## UI

- **Markdown rendering** of bot replies (they currently show raw markdown).
- **Inline citations**: mark the cited spans rather than only a message-level sources list.

## Platform

- **Docker image for claude-cli**: the image doesn't include the `claude` CLI. It is unfree in nixpkgs, so the image
  would need `allowUnfree`, plus a way to log in or pass `CLAUDE_CODE_OAUTH_TOKEN`.
- **Database migrations**: replace the single in-place start schema once there is data worth keeping.
- **Accounts**: real users instead of the default user.
