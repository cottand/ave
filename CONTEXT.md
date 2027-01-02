# Context

## Architecture

- **Layout**: `backend/` is the Go module `github.com/cottand/ave`, `frontend/` is the SvelteKit app, and `flake.nix` builds both (the frontend and Docker image are in `nix/`).
  `dev.sh` (run inside `nix develop`) starts the Go server on :5955 and the Vite dev server. Vite proxies `/api` to the Go server.
- **Backend**: cobra CLI (`cmd/`), with `ave serve` as the server. Config uses viper (`internal/config`) with precedence
  defaults < `--config` file < `AVE_*` env vars (e.g. `AVE_LISTEN_PORT`, `AVE_DATABASE_PATH`) < flags.
  Gin serves a JSON API under `/api` (`internal/server`) and the embedded SPA for every other path, falling back to `index.html`.
- **Embedding**: the SPA is embedded from `backend/web/dist` only with the `embed` build tag. Without it, `web.FS()` is nil and
  only the API is served, so plain `go build`/`go run` works with no frontend build. Nix copies the frontend build into
  `web/dist` and builds with `-tags embed`.
- **Database**: SQLite via GORM with the pure-Go `glebarez/sqlite` driver (no CGO, no daemon). The app creates the file on
  startup. `internal/store` holds the queries.
  - **Migrations** (`internal/store/migrations/NNNN_name.sql`, embedded): `Store.Migrate` applies, in file name order,
    each one the database hasn't had, in its own transaction, recording it in `schema_migrations`. A schema change is a
    new file; an applied migration is never edited. Foreign keys are off while migrating, since most SQLite changes
    rebuild a table (create the new one, copy, drop, rename), and `PRAGMA foreign_key_check` must pass before each
    migration commits.
  - The GORM models must describe the migrated schema: `TestMigrationsMatchModels` compares the two (columns, indexes,
    foreign keys and checks), so a model change needs a migration and the other way round. GORM never creates tables.
  - `0001_start` is the schema from before migrations. A database made then, without `schema_migrations`, is adopted
    when its schema is exactly `0001_start`'s, and refused otherwise.
- **Domain** (`internal/domain`): `Chat`, `User`, `Bot`, `UserMessage`, `BotMessage`. Messages have a timestamp, text,
  a chat, and a user or bot author. The API merges both message kinds into one timeline sorted by timestamp.
- **IDs** (`internal/id`): `<prefix>_<base58check(uuidv7)>`, with a prefix per table (`chat`, `user`, `turn`, …,
  the `*IDName` constants in `domain`). A row's ID is set with `id.New` where its struct is built, and a check constraint refuses an ID without its table's prefix.
- **Agents** (`internal/agent`): the bot runs on [Eino](https://github.com/cloudwego/eino) (v0.9, the Beta
  `AgenticMessage` path). `agent.New` builds an `adk.NewTypedChatModelAgent[*schema.AgenticMessage]` from an Eino
  model, the tools and the system prompt. Eino owns the tool loop, and middleware (e.g. summarization) can be added as
  `Handlers`. A run's new messages (tool calls, tool results, final answer) are the turn's output. Sources come from the
  reply's links that match `web_search` results (`internal/agent/sources`). There is an agent per available kind
  (`agent.Registry`), each with its own model (`internal/agent/models/...`) and catalog of models and efforts. The
  kind is part of the chat's model choice (`model.selected` = `<kind>/<model id>`), and the picker groups models by
  kind. Kinds, in default order (override with `agent.default_kind`):
  - `claude-cli` (available when the CLI is installed and logged in to a subscription, or has a setup-token): the official `claude -p` on a Claude subscription, as a single-step Eino model (Hermes
    `claude-subscription-directsdk` style):
    - history is replayed as stdin stream-json frames, using `shouldQuery:false` and zero-turn acks;
    - tools are injected through `CLAUDE_CODE_EXTRA_BODY`, and a hidden `ave claude-inert-mcp` subcommand lists them to
      the CLI and refuses to run them;
    - `--max-turns 1` and `--tools ""` stop the CLI after one model call;
    - a loopback relay set as `ANTHROPIC_BASE_URL` forwards exactly one Messages request, strips the CLI's
      `<system-reminder>` blocks, and captures the SSE response as the reply.

    It sets `CLAUDE_CODE_ENTRYPOINT=ave`, strips API keys and needs CLI ≥ 2.1.280. Login is `claude auth login`, or a
    `claude setup-token` token in `agent.claude_cli.oauth_token`. Stdin replay is undocumented CLI behaviour: a CLI
    update can break it, and `serve` checks the version.
  - `claude` (available with `ANTHROPIC_API_KEY` or `agent.claude.api_key`): eino-ext `agenticclaude`.
  - `fake` (available with `agent.fake.enabled`): echo, plus a scripted model for tests.

  Tools (`internal/agent/tools`), for every model:
  - `web_search` (DuckDuckGo, no key) and `web_fetch`, which turns a page or PDF into markdown (readability, then
    html-to-markdown) on the ave server. Its dialer refuses private, loopback, link-local and CGNAT (Tailscale)
    addresses on every connection, so redirects can't reach internal services.
  - `memory`: per user (`user_memories`). Facts (short, at most 4000 characters in total) are always in the system
    prompt; skills (titled how-tos) are listed by title and read on demand. It's added per run (`agent.WithMemory`), so
    the prompt changes only when the memory does. The UI's Memory drawer lists, edits and adds them
    (`/api/chats/:id/memory`).
  - `todo`: the turn's plan, saved on the turn and copied to its message, and shown live as a checklist.
  - `ask_user`: a question with optional choices. It records a pending approval and interrupts like the gate does, so
    the turn awaits, the approval card renders it as buttons, and the answer comes back as the decision's reason. It
    implements `agent.Ungated`, so the gate doesn't also ask about it.
  - `delegate`: a research helper (`agent.NewDelegate`), a separate agent on the same model with only `web_search`,
    `web_fetch` and `read_file` and no approver, returning just its report.
  - With a sandbox: `shell` (with `background: true`; `process` lists, reads, waits on and kills; state lives under
    `~/.ave/proc` on the machine) and `share_file` (`chat_files`, served from
    `/api/chats/:id/turns/:turnId/files/:callId` with `Content-Security-Policy: sandbox`).
  - `chat_search`: searches the chat's full history in an FTS5 table (`chat_search_index`, created in `0001_start` and
    backfilled when empty): user and bot messages, tool calls with their results (cut to 8k
    characters) and summaries. Queries are quoted (`store.MatchQuery`), so model input can't break them;
    `source_id` reads an entry with its neighbours.
  - Live progress: the agent reports tool calls as they're made (`agent.WithProgress`). The runner saves them on the
    turn (`live_steps`) and publishes a change, so the page shows a running turn's steps and plan.
  - Steps in the UI (`routes/chats/[id]/steps.svelte`): more than one collapse under "Used N tools", expanded while the
    turn runs. A browser `open` links to its page. Other steps open their text output in a sheet, fetched only then from
    `GET /api/chats/:id/turns/:turnId/outputs/:callId`, which reads the turn's stored messages, so outputs exist once
    the turn pauses or finishes.
  Plugins would use Eino's types as
  the boundary, with `AgenticMessage` JSON (its `Extra`/`any` fields serialize best-effort). `dev.sh` enables `fake`, and
  the others appear when their credentials do.
- **Sandbox** (`internal/sandbox`): a Linux machine per chat for the agent (Hermes "terminal backend" style).
  - An `Environment` (`Exec`, `ReadFile`, `WriteFile`, `Workdir`) comes from a `Provider` that returns the chat's
    environment, creating it on first use.
  - The turn runner puts the chat ID in the context (`sandbox.WithChat`), and the tools in
    `internal/agent/tools/sandbox.go` (`shell`, `read_file`, `write_file`, `edit_file`) look up the environment from it.
  - `sandbox.kind`:
    - `sprites`: Fly.io Sprites 2 via `sprites-go/v2`. One persistent Sprite per chat, named
      `<name_prefix>-<hash of chat ID>`, created at 2 CPU / 4 GB and warm-stopped after 1 min idle. Commands run with `sh -lc`
      over the exec WebSocket, so a timeout or a cancelled turn kills them on the Sprite. Reads go through exec, since
      Sprites 2 has no read API.
    - `none`: the default.
  - `sandbox/local` exists only for tests. The Sprites token comes from `SPRITES_TOKEN` and never enters a Sprite.
    `dev.sh` enables Sprites when `SPRITES_TOKEN` is set, with the name prefix `ave-dev`.
- **Browser** (`internal/browser`, tool in `internal/agent/tools/browser.go`): with a sandbox, the agent gets a
  `browser` tool driving Vercel's agent-browser CLI in the chat's machine.
  - It installs agent-browser (pinned `browser.Version`) under `~/.ave/agent-browser` on first use, plus Chrome for
    Testing, and its system libraries when sudo works.
  - To look less automated (`browser.Setup`, a shell prelude to every command), it runs headed under Xvfb when the
    machine has it (installed with apt when sudo works; otherwise headless, whose User-Agent says `HeadlessChrome`).
    It also hides `navigator.webdriver`, shows a 960×1000 page (to fit the live view beside the chat) on a 1920×1200 screen, and uses the configured locale and time zone
    (`sandbox.browser.*`). A persistent profile in `~/.ave/browser-profile` keeps cookies and logins across turns and
    restarts.
  - Actions use element refs from `snapshot -i`, or CSS-pixel coordinates from a screenshot. Actions that change the
    page return a fresh snapshot.
  - `read` returns the rendered page as paginated markdown with absolute links, the same way `web_fetch` pages its
    text. It evaluates the page's URL, title and HTML into `.ave/page.json` (a page is larger than a command's output
    can be), and ave converts it with `web_fetch`'s readability and html-to-markdown code; `whole` skips readability,
    for search results and listings. Both drop images, and links that only held one, unless `include_image_links`. The explicit `snapshot` action adds link URLs (`-u`); the snapshot returned after
    an action leaves them out, since they double its size on link-heavy pages.
  - `screenshot` returns a JPEG image part. Tools with image results are Eino `EnhancedInvokableTool`s, gated by
    `guard.GateEnhanced`. The claude-cli model sends them as image blocks in `tool_result`.
  - Earlier turns' images are replaced by a text note when the transcript is replayed. The UI shows them as thumbnails
    via `GET /api/chats/:id/turns/:turnId/screenshots/:callId`.
  - Live view: agent-browser's stream server listens on `127.0.0.1:9223` inside the machine. `GET
    /api/chats/:id/browser/stream` is a WebSocket: ave tunnels to that port through an exec session (`sandbox.Streamer`
    running a python3/nc byte relay; Sprites has no port forwarding) and relays frames, url and tab messages to the UI.
  - A viewer sends `ave.take`/`ave.release` to take control. Only the holder's `input_*` events reach the browser, and
    the browser tool refuses actions while anyone holds control. Control is per chat, in memory, and released when the
    viewer disconnects.
  - Pasting: the browser's clipboard isn't the user's, so the paste shortcut isn't forwarded as a key. The page's
    `paste` event sends the text as `input_insert_text` (at most 1 MB, agent-browser's limit; the viewer socket reads
    up to 4 MiB to fit it JSON-escaped). Copying out of the browser isn't supported yet.
  - The UI panel sits beside the chat (a drawer on phones). It opens when a new browser step appears, and only streams
    while visible, since an open stream keeps the Sprite awake.
- **Turns** (`internal/turns`): a turn is one agent run. It claims every unanswered user message in the chat, so messages
  sent while a turn runs are batched into the next one. One worker per chat runs turns in order. A turn records
  status/error, agent and model, token usage, and the run's Eino messages as JSON. Later turns replay those messages, so
  the model sees its earlier tool calls and results. Failed turns
  can be retried, and a new user message supersedes them. On startup, `running` turns are marked failed and pending work
  resumes. The transcript groups messages by turn, so a reply follows the messages it answered.
  - The model sees each user message wrapped as `<ave_msg_zzzz sent_at="<RFC 3339>" timezone="<IANA>">…</ave_msg_zzzz>`
    (`agent.WrapUserText`). The composer sends the browser's time zone, kept in `user_messages.timezone`; `sent_at`
    is in that zone with its offset, or in UTC with no `timezone` when it is unknown or invalid. A wakeup's message
    takes the zone of the user's latest message, not its cron's. The unusual name avoids clashes with pasted code, and the same tag typed by the user is
    escaped, in any case and spacing, so attributes can't be forged. The system prompt explains the tag and has no date or time, and the
    attributes come only from stored messages, so a replayed transcript keeps its cached prefix. New metadata goes in
    as attributes.
- **MCP connectors** (`internal/agent/tools/mcp.go`): per-chat remote MCP servers (`chat_mcp_servers`: name, URL,
  Streamable HTTP or SSE, headers, auth header and prefix, `secret_id`, disabled, allowed tools) and `chat_secrets`
  (name and value; plain text for now, and never returned by the API). Users manage both in the UI's Connections
  drawer, where Test connects and lists the tools.
  - Each turn connects to the chat's enabled servers (eino-ext `components/tool/mcp` over `mark3labs/mcp-go`) and runs
    on `Agent.With`, a sibling agent with those tools added, since Eino fixes an agent's tools when it's built.
  - Tools are named `<server>__<tool>`. They're never read-only, so they follow the approval mode.
  - A server that fails to connect is left out and named in the turn's system prompt (`<mcp>` section).
  - Remote servers only: http is accepted only on loopback, for development.
  - OAuth (`internal/agent/tools/mcpoauth.go`, on mcp-go's `transport.OAuthHandler`): a server with `oauth` set signs
    in instead of sending its secret. The flow:
    - **Discovery.** It finds its authorization server from the MCP server's origin: protected resource metadata,
      then authorization server metadata, then default endpoints.
    - **Client.** Without an `oauth_client_id` it registers ave dynamically, once per redirect URI. With one, the
      server's secret is that client's secret.
    - **Sign-in.** "Sign in" posts to `/api/chats/:id/mcp/:mcpId/oauth`, which stores a PKCE verifier and a state
      (10 minutes, single use) and returns the authorization URL.
    - **Callback.** The provider returns to the public `/api/oauth/callback`. It has no session, since the
      `SameSite=Strict` cookie isn't sent from another site, so the state alone ties it to the sign-in. It trades the
      code for tokens and redirects to `/chats/:id?mcp=<name>`, or adds `&mcp_error=`. The page then opens
      Connections with the result.
    - **Redirect URI.** It is the start request's `Origin` plus the callback path, so it follows however the browser
      reaches ave.
    - **Storage.** Tokens, the client and the sign-in in progress are in `chat_mcp_oauth`, in plain text like
      secrets and never returned by the API.
    - **Turns.** Each turn connects with a database-backed `TokenStore`, so refreshed tokens are kept. A server with
      no usable sign-in is left out with "the user needs to sign in". Changing a server's URL, OAuth setting,
      client ID or metadata URL signs it out.
    - **Per-server settings.** `oauth_metadata_url` names the authorization server's metadata, skipping discovery.
      `oauth_auth_params` is a query string added to the authorization URL; it can't replace the flow's own
      parameters (`tools.ReservedAuthParams`). Nothing is provider-specific in Go: presets fill these in.
  - **Connector presets** (`routes/chats/[id]/connectors.ts`): "Add" first offers a preset, which fills in a server,
    and the form shows only what that preset needs until "All settings" is opened. Secrets can be created inside
    the server form.
    - **Notion:** OAuth with dynamic client registration.
    - **GitHub:** `https://api.githubcopilot.com/mcp/` with a personal access token as a bearer secret, since its
      OAuth needs a pre-registered app.
    - **Google:** one Workspace service per server (Gmail, Calendar, Drive, Docs, Sheets, Slides, Tasks), using
      the scopes from Google's setup guide. The user brings a Web application client marked "Use this client for
      an AI-powered agent", because Google has no dynamic client registration. The metadata URL is
      `accounts.google.com`'s openid-configuration, because Google publishes discovery only at the path-aware URL,
      which mcp-go doesn't try. The sign-in parameters are `access_type=offline&prompt=consent`, because Web
      clients otherwise get no refresh token.
    - **Custom:** the full form.
- **Summaries** (`turns.Runner.summarize`): each turn records the size of its last model call (`context_tokens`).
  Before a fresh turn, if the previous turn reached `agent.summarize.threshold_tokens` (default 500k) or failed for
  being too long, the turn's model summarises everything but the last 3 turns, folding in the previous summary
  (`Agent.Summarize`; tool output cut to 2k characters). The summary is saved in `chat_summaries`, and
  `TranscriptFrom` replays it, tagged `source="summary"`, followed by the messages after its cut-off. Messages are
  never deleted: the UI shows a "Conversation summarised" divider at the cut-off, and `chat_search` finds what
  summaries left out.
- **Wakeups** (`internal/wakeups`, tools in `internal/agent/tools/wakeups.go`): the agent can wake itself up in a chat.
  - `chat_wakeups` rows hold a cron (`internal/schedule`: 5 fields or `@daily`/`@every`), its IANA time zone (default
    UTC), a prompt and a mode. Crons and zones are checked against strict patterns before parsing, so malformed input
    gets a clear error. The modes are `periodic`, `periodic_disabled`, `one_off_pending`, `one_off_completed` and
    `one_off_cancelled`. Rows are never deleted.
  - Tools: `schedule_wakeup` (one-offs also take `delay` or `at`, stored as a one-shot cron), `list_wakeups`
    (read-only) and `update_wakeup` (change, stop, restart). Limits: periodic at most every 5 minutes, 10 active per
    chat.
  - The scheduler checks `next_run_at` every 15s. Firing posts the prompt as a user message with `wakeup_id` set, using
    the chat's current model settings, and kicks the turn runner. A periodic wakeup then schedules its next match after
    now, so downtime fires it once, and it skips a run while its last message is unanswered. It doesn't deny pending
    approvals.
  - The wakeup prompt tells the agent the user is probably away when one fires: no questions, choose and say so, put
    the result in the reply, and don't widen a check into a fix.
  - The safety classifier reads the turn's request from the database, labelling wakeup-posted messages
    (`guard.WakeupLabel`), and is stricter about calls beyond what the wakeup's prompt asks.
  - The model sees the prompt as a user message with `source="wakeup" wakeup_id="<id>"`. The UI shows wakeup messages distinctly and the
    active wakeups as header chips, which the user can stop (`PATCH /api/chats/:id/wakeups/:wakeupId`).
- **Model and effort**: each agent kind has a catalog (`GET /api/agent`) of versioned models (`opus-5-6` → called as
  `claude-opus-5-6`) and effort levels. A user message stores the model and effort it was sent with; a turn uses the
  newest message's choice. The pickers' current selection is saved per chat in `chat_settings`, keyed on
  `(chat_id, setting_key)`, with dotted keys: `model.selected` = `<kind>/<model id>`, and
  `models.<kind>.effort.selected` for the effort.
- **Guardrails** (`internal/guard`): every tool is wrapped by a gate. The chat setting `tools.approval.mode` is `ask`
  (the default), `auto` or `yolo`. Decision order:
  1. YOLO allows everything.
  2. Read-only calls (`web_search`, `read_file`, `list_wakeups`, and the browser's `snapshot`, `read`, `get_text`, `get_url` and `screenshot`)
     and the chat's "always allow" rules (`tool_rules`: a whole tool, or an
     exact call) pass.
  3. Ask mode asks.
  4. Auto mode always asks about a list of dangerous patterns (privilege escalation, `curl | sh`, pushes, remote
     connections, credentials, writes outside home), and lets a classifier model (`tools.approval.classifier_model`,
     default Haiku 5.5) judge the rest against the user's request, asking on doubt, error or timeout.

  Asking pauses the run with an Eino interrupt. The checkpoint goes in `turn_checkpoints`, the turn becomes `awaiting`,
  and the UI shows an approval card. Once every pending call is answered (`POST /api/chats/:id/approvals/:id`), the
  turn resumes from its checkpoint. A new message while a turn is awaiting denies its pending calls with the message as
  the reason, and that turn continues. Every decision, automatic or not, is kept in `tool_approvals` and shown on the
  reply's steps.
- **Users** (`internal/auth`, `server/auth.go`):
  - Users sign in with a name (case-insensitive) and a password, hashed with PBKDF2-SHA256 (stdlib `crypto/pbkdf2`).
  - `POST /api/login` only signs in: an unknown name is "wrong name or password". `POST /api/signup` creates the user
    and their single chat. Only the first user can sign up, unless `auth.allow_signup` is set. `GET /api/signup`
    says whether sign-ups are open and whether there are no users yet, so the page shows "Create an account" only
    when it would work, and opens on it for a new instance.
  - Sign-in creates a `sessions` row, keyed by the SHA-256 of a random token, and sets that token as the `ave_session`
    cookie for 30 days. The cookie is HttpOnly and `SameSite=Strict`, on `/api`, and Secure behind TLS or
    `X-Forwarded-Proto: https`.
  - `GET /api/me` is the signed-in user and their chat; `POST /api/logout` ends the session.
  - Cloudflare Access (`auth.cloudflare_access.*`, `internal/auth/access.go`): with it on, a request with a
    `Cf-Access-Jwt-Assertion` header is signed in by that token instead of a session. go-oidc verifies it against the
    team's `/cdn-cgi/access/certs` keys, the issuer `https://<team_domain>` and the AUD tag. An invalid token is a 401,
    even with a session.
    - The token's lowercased `email` maps to `users.email`. An unlinked email is linked to the browser's session
      user. Otherwise it is a 401 with `accessEmail`: the login page asks to sign in once, which links it, or offers
      "Create an account" with the email shown and an optional password while sign-ups are open. Emails only come
      from verified tokens, never from a form, so nobody can claim someone else's.
    - A user's link is never replaced, and an email links to one user.
    - On an Access request, logout also answers `/cdn-cgi/access/logout`, where the page goes, since Cloudflare would
      otherwise sign the browser straight back in.
  - Every route but `/health`, `/login` and `/logout` needs a session or an Access token (`requireUser`). Routes under
    `/api/chats/:id` also need the chat to be the caller's (`requireChat`); other users' chats are 404s.
  - `http.CrossOriginProtection` refuses cross-site state-changing requests, so other sites can't act through the
    user's browser.
  - A chat's messages are authored by its owner (`chats.user_id`).
- **Live updates**: `GET /api/chats/:id/events` is an SSE stream of "changed" pings from an in-process hub. On each
  ping the page refetches messages, turns and wakeups (`app:chat`). The chat, catalog, settings and rules are loaded
  by the chat's layout (`app:chat-settings`), and refetched only when the user changes them. It renders "Thinking…"
  and failure rows.
- **Frontend**: SvelteKit 3 SPA (adapter-static, `ssr = false`). Config lives in `vite.config.ts` (there is no
  `svelte.config.js`), and `#lib` replaces `$lib`. UI uses shadcn-svelte: components are copied into
  `src/lib/components/ui` via the shadcn CLI and committed. The theme is the CSS variables in `src/app.css`, light or
  dark to match the system. The chat
  page uses `MessageScroller` + `Message` + `Bubble`, and `composer.svelte` posts messages and scrolls to the end.
- **Packaging**: `nix build` produces the single `ave` binary. `nix build .#docker` (Linux only) produces a layered image
  (UID 1000, listening on `0.0.0.0:5955`, DB in the `/data` volume). `.github/workflows/image.yml` builds amd64 and arm64
  natively and pushes a multi-arch manifest to `ghcr.io/cottand/ave` on `main`. The image includes the `claude` CLI
  (nixpkgs `claude-code`, the only unfree package allowed), so the `claude-cli` kind is available once it's logged in. Its home is `/data/home`, so
  a login persists in the volume. Either pass `AVE_AGENT_CLAUDE_CLI_OAUTH_TOKEN` (a `claude setup-token` token), or log
  in once with `docker exec -it <container> claude auth login`.
- **Git**: the repo must use SHA-1 object format, because Nix can't read SHA-256 git repos as flakes.

## Adding dependencies

Go dependencies are vendored: after `go get` (in `backend/`), run `go mod tidy && go mod vendor` and commit `vendor/` alongside
`go.mod`/`go.sum` (the nix build uses `vendorHash = null`, so no hash needs updating). Frontend dependencies are
managed with bun: after `bun add` (in `frontend/`), commit `frontend/bun.lock`, then in `nix/frontend.nix` set the `nodeModules` `outputHash` to
`lib.fakeHash`, run `nix build`, and replace it with the `got:` hash nix reports.
