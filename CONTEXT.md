# Context

## Architecture

- **Layout**: `backend/` is the Go module `github.com/cottand/ave`, `frontend/` is the SvelteKit app, and `flake.nix` builds both.
  `dev.sh` (run inside `nix develop`) starts the Go server on :5955 and the Vite dev server. Vite proxies `/api` to the Go server.
- **Backend**: cobra CLI (`cmd/`), with `ave serve` as the server. Config uses viper (`internal/config`) with precedence
  defaults < `--config` file < `AVE_*` env vars (e.g. `AVE_LISTEN_PORT`, `AVE_DATABASE_PATH`) < flags.
  Gin serves a JSON API under `/api` (`internal/server`) and the embedded SPA for every other path, falling back to `index.html`.
- **Embedding**: the SPA is embedded from `backend/web/dist` only with the `embed` build tag. Without it, `web.FS()` is nil and
  only the API is served, so plain `go build`/`go run` works with no frontend build. Nix copies the frontend build into
  `web/dist` and builds with `-tags embed`.
- **Database**: SQLite via GORM with the pure-Go `glebarez/sqlite` driver (no CGO, no daemon). The app creates the file on
  startup. `internal/store` holds the queries. There are no migrations: `Store.Migrate` (AutoMigrate) is the single
  start schema, edited in place, and the dev DB (`.dev/ave.db`) is deleted when the schema changes.
- **Domain** (`internal/domain`): `Chat`, `User`, `Bot`, `UserMessage`, `BotMessage`. Messages have a timestamp, text,
  a chat, and a user or bot author. Startup ensures a default chat and a default user. The API merges both message
  kinds into one timeline sorted by timestamp.
- **IDs** (`internal/id`): `<prefix>_<base58check(uuidv7)>`, with prefixes `chat`, `user`, `bot`, `usermsg`, `botmsg` and
  `turn`. IDs are set in GORM `BeforeCreate` hooks.
- **Agents** (`internal/agent`): bot replies come from an `agent.Agent` adapter (`Reply(ctx, Request, emit) (Result,
  error)`). Adapters are stateless: each call gets the full plain-text transcript. All boundary types are plain JSON data,
  so adapters could later run out of process (e.g. as Wasm plugins). `agent.kind` selects one of:
  - `claude`: Claude Messages API with an API key and its server-side web search (`internal/agent/claude`).
  - `claude-cli`: runs the official `claude -p` on a Claude subscription, using `claude auth login` or a
    `claude setup-token` token in `agent.claude_cli.oauth_token` (`internal/agent/claudecli`). It runs in an empty temp
    dir with only WebSearch allowed, and API keys are removed from its environment.
  - `fake`: echo (`internal/agent/fake`).

  `dev.sh` picks `claude` when an API key is set and `fake` otherwise; set `AVE_AGENT_KIND=claude-cli` for the subscription. Web search is a Claude-internal detail for now; portable, self-owned tools come later.
- **Turns** (`internal/turns`): a turn is one agent run. It claims every unanswered user message in the chat, so messages
  sent while a turn runs are batched into the next one. One worker per chat runs turns in order. A turn records
  status/error, agent and model, token usage and the adapter's raw output (stored for future faithful replay). Failed turns
  can be retried, and a new user message supersedes them. On startup, `running` turns are marked failed and pending work
  resumes. The transcript groups messages by turn, so a reply follows the messages it answered.
- **Live updates**: `GET /api/chats/:id/events` is an SSE stream of "changed" pings from an in-process hub. The page
  refetches messages and active turns on each ping and renders "Thinking…" and failure rows.
- **Frontend**: SvelteKit 3 SPA (adapter-static, `ssr = false`). Config lives in `vite.config.ts` (there is no
  `svelte.config.js`), and `#lib` replaces `$lib`. UI uses shadcn-svelte: components are copied into
  `src/lib/components/ui` via the shadcn CLI and committed. The theme is the CSS variables in `src/app.css`. The chat
  page uses `MessageScroller` + `Message` + `Bubble`, and `composer.svelte` posts messages and scrolls to the end.
- **Packaging**: `nix build` produces the single `ave` binary. `nix build .#docker` (Linux only) produces a layered image
  (UID 1000, listening on `0.0.0.0:5955`, DB in the `/data` volume). `.github/workflows/image.yml` builds amd64 and arm64
  natively and pushes a multi-arch manifest to `ghcr.io/cottand/ave` on `main`.
- **Git**: the repo must use SHA-1 object format, because Nix can't read SHA-256 git repos as flakes.

## Adding dependencies

Go dependencies are vendored: after `go get` (in `backend/`), run `go mod tidy && go mod vendor` and commit `vendor/` alongside
`go.mod`/`go.sum` (the nix build uses `vendorHash = null`, so no hash needs updating). Frontend dependencies are
managed with bun: after `bun add` (in `frontend/`), commit `frontend/bun.lock`, then in `flake.nix` set the `nodeModules` `outputHash` to
`lib.fakeHash`, run `nix build`, and replace it with the `got:` hash nix reports.
