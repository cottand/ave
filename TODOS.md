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

- **More search backends**: SearXNG, Google, Bing via eino-ext.
- **Live events without refetching**: running turns' steps are saved on the turn, and a "changed" event makes the page
  reload everything. Sending the steps themselves over SSE would be lighter.
- **MCP follow-ups**:
  - encrypt `chat_secrets` values at rest (e.g. AES-GCM with a key from `AVE_SECRETS_KEY`);
  - OAuth: discovery from the `WWW-Authenticate` header and path-aware well-known URLs (mcp-go only tries the
    server's origin; Google's preset gives its metadata URL instead), and the RFC 8707 `resource` parameter;
  - cache tool lists between turns instead of connecting to every server each turn;
  - show MCP tool results' non-text content (images, resources), which arrive as raw result JSON today.
- **Delegate usage**: the helper agent's tokens aren't counted in the turn's usage.
- **Streaming**: text deltas over SSE so replies render as they are written.

## Sandbox

- **Checkpoints**: one `checkpoint` tool (create, list, restore) over Sprites checkpoints, which capture the filesystem
  in about a second. A safety net before risky changes.
- **Lifecycle**: delete a chat's Sprite with the chat; clean up Sprites idle for a long time.
- **Approval follow-ups**:
  - command-prefix rules (e.g. always allow `npm test`);
  - deny rules;
  - per-user or global rules;
  - classifier context beyond the current turn's request (recent tool results);
  - tuning the dangerous-pattern list.
- **Cheaper safety classifier**: auto mode currently asks a Claude model (an extra CLI or API call per non-read-only
  tool call, a few seconds each). Explore something like Jev, a small dedicated safety classifier, instead, to save the
  latency and the Anthropic usage. Keep the current fallback: any doubt, error or timeout asks the user.
- **More backends**: Docker/Podman (keyless dev), local VMs.
- **Network policy and URLs**: restrict a Sprite's egress; expose its HTTP services in the UI.
- **Browser follow-ups**:
  - an optional proxy (`--proxy`), e.g. through a home exit node: datacenter IPs are what strict bot checks block most;
  - tell the agent what the user did while they had control;
  - open the live view while a turn runs, not only once a browser step is recorded (needs live tool events);
  - ack pacing for slow links, forwarding the viewer's acks;
  - a full-desktop option (noVNC over a desktop, like Hermes), and cloud browser backends.

## Conversation and context

- **Context within a turn**: summaries happen between turns, so one very long turn can still overflow. Eino's
  `reduction` middleware (trimming old tool results mid-run) would cover it.
- **Busy-input modes**: besides batching, interrupt-and-restart and steering the running turn.

## UI

- **Wakeup follow-ups**: describe crons in words in the UI ("every weekday at 9:00").
- **Notification follow-ups**:
  - approve or deny from the notification (action buttons, which iOS doesn't show);
  - choose what notifies (replies, approvals, only wakeups);
  - treat a visible but idle desktop tab as not watching;
  - notice sooner when a watching device loses its network: its event stream looks open until TCP gives up, which
    silences notifications meanwhile;
  - retry when a push service is busy or down;
  - an app icon badge with the unread count.
  - a small `notify` tool, for reminders the agent decides are worth a ping.
- **Trace for agent activity** (https://shadcn-svelte.com/docs/components/trace): render each turn's work as a full Trace,
  not just the current one-line steps:
  - a line per tool call with its status (running, error);
  - collapsible tool input and output (e.g. shell output in a small CodeBlock);
  - grouped by turn, updating live once tool events stream.
- **Inline citations**: mark the cited spans rather than only a message-level sources list.

## Platform

- **Database migrations**: replace the single in-place start schema once there is data worth keeping.
- **Accounts**: change passwords, a CLI to add users when sign-ups are closed, and rate-limiting logins.
