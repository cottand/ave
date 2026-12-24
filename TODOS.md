# TODOs

Things we agreed to do later, roughly grouped. The current agent design is in `CONTEXT.md`.

## Agents

- **claude-cli relay body rewrites** (Hermes `admission.py`), mostly for prompt-cache hits on the subscription:
  - move the CLI's trailing "Today's date" line into its environment system message;
  - drop the CLI's opening-turn context before ave's first user frame;
  - pin `cache_control` breakpoints on content that recurs across steps;
  - set `eager_input_streaming` on tools;
  - gzip large bodies.

  ave currently strips only `<system-reminder>` blocks.
- **claude-cli usage policy**: detect extra usage or overage (`rate_limit_event`, "third-party apps now draw from…")
  and allow, notify or stop, as Hermes' `extra_usage` does. Retry with `resets_at`.
- **claude-cli thinking replay**: replay signed thinking blocks verbatim (Hermes' carrier) when extended thinking is on.
- **More models**: eino-ext OpenAI, ollama, Gemini; Bedrock / Vertex via `agenticclaude`.
- **Plugin system**: load third-party models and tools as Wasm modules via wazero or Extism, not wasmer-go, which needs
  CGO. The host must provide HTTP (with an allowlist) and config/secrets. The boundary is Eino's types, as JSON.
- **Per-chat agent binding**: chats choose their bot/agent instead of one global `agent.*` config, possibly with several
  bots per chat.

## Tools and progress

- **More tools**: `web_extract` (fetch a page), plus pluggable search backends (SearXNG, Google, Bing via eino-ext).
- **Live tool events**: publish tool calls over SSE while the turn runs (Eino agent events or callbacks), not only
  after it ends.
- **Streaming**: text deltas over SSE so replies render as they are written.

## Sandbox

- **Checkpoints**: `checkpoint` / `restore` tools (Sprites checkpoints capture the filesystem in about a second).
- **Background processes**: a tool to start long-running jobs or services and check on them.
- **Lifecycle**: delete a chat's Sprite with the chat; clean up Sprites idle for a long time.
- **Approval follow-ups**:
  - command-prefix rules (e.g. always allow `npm test`);
  - deny rules;
  - per-user or global rules;
  - approval notifications outside the chat;
  - classifier context beyond the current turn's request (recent tool results);
  - tuning the dangerous-pattern list.
- **Cheaper safety classifier**: auto mode currently asks a Claude model (an extra CLI or API call per non-read-only
  tool call, a few seconds each). Explore something like Jev, a small dedicated safety classifier, instead, to save the
  latency and the Anthropic usage. Keep the current fallback: any doubt, error or timeout asks the user.
- **More backends**: Docker/Podman (keyless dev), local VMs.
- **Network policy and URLs**: restrict a Sprite's egress; expose its HTTP services in the UI.

## Conversation and context

- **Context management**: wire Eino's `summarization` and `reduction` middlewares, both generic over AgenticMessage, as
  `Handlers`. Persist summaries across turns, since the middleware only rewrites the state of one run.
- **Busy-input modes**: besides batching, interrupt-and-restart and steering the running turn.

## UI

- **Trace for agent activity** (https://shadcn-svelte.com/docs/components/trace): render each turn's work as a full Trace,
  not just the current one-line steps:
  - a line per tool call with its status (running, error);
  - collapsible tool input and output (e.g. shell output in a small CodeBlock);
  - grouped by turn, updating live once tool events stream.
- **Inline citations**: mark the cited spans rather than only a message-level sources list.

## Platform

- **Docker image for claude-cli**: the image doesn't include the `claude` CLI. It is unfree in nixpkgs, so the image
  would need `allowUnfree`, plus a way to log in or pass `CLAUDE_CODE_OAUTH_TOKEN`.
- **Database migrations**: replace the single in-place start schema once there is data worth keeping.
- **Accounts**: real users instead of the default user.
