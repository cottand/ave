# ave

## Running

- Development: `nix develop`, then `./dev.sh` (backend on :5955, Vite with hot reload, the echo agent enabled).
- Build: `nix build` gives the `ave` binary; `ave serve` starts it.
- Container: `nix build .#docker` (Linux), published as `ghcr.io/cottand/ave`.

## Configuration

Settings come from, lowest to highest precedence: defaults, a config file (`--config path.yaml`), environment
variables, then flags (`ave serve --host … --port … --dev`).

Each config key maps to an `AVE_`-prefixed variable,
with dots as underscores: `agent.claude.model` is `AVE_AGENT_CLAUDE_MODEL`.

| Variable | Default | What it does |
| --- | --- | --- |
| `AVE_LISTEN_HOST` | `127.0.0.1` | Address the HTTP server listens on (the image uses `0.0.0.0`). |
| `AVE_LISTEN_PORT` | `5955` | Port the HTTP server listens on. |
| `AVE_AUTH_ALLOW_SIGNUP` | `false` | Lets anyone sign up with a new name; otherwise only the first user can. |
| `AVE_DATABASE_PATH` | `ave.db` | SQLite database file, created on startup. |
| `AVE_AGENT_DEFAULT_KIND` | first available | Agent kind for chats that haven't picked a model: `claude-cli`, `claude` or `fake`. |
| `AVE_AGENT_FAKE_ENABLED` | `false` | Offers the echo agent, for development without credentials. |
| `AVE_AGENT_SYSTEM_PROMPT` | built in | The bot's system prompt. |
| `AVE_AGENT_TIMEOUT` | `30m` | Longest a turn may run (waiting for approval doesn't count). |
| `AVE_AGENT_SUMMARIZE_THRESHOLD_TOKENS` | `500000` | Context size at which a chat's older history is summarised before the next turn; `0` never summarises. |
| `AVE_AGENT_MAX_ITERATIONS` | `40` | Most model calls in one turn's tool loop. |
| `AVE_AGENT_CLAUDE_MODEL` | `claude-sonnet-5-6` | Default model for the Claude API agent. |
| `AVE_AGENT_CLAUDE_MAX_TOKENS` | `8192` | Maximum output tokens per Claude API call. |
| `AVE_AGENT_CLAUDE_API_KEY` | | Claude API key; enables the `claude` agent (falls back to `ANTHROPIC_API_KEY`). |
| `AVE_AGENT_CLAUDE_CLI_COMMAND` | `claude` | Path to the Claude Code CLI used by the subscription agent. |
| `AVE_AGENT_CLAUDE_CLI_MODEL` | `claude-sonnet-5-6` | Default model for the subscription agent. |
| `AVE_AGENT_CLAUDE_CLI_OAUTH_TOKEN` | | A `claude setup-token` token for the subscription agent, instead of `claude auth login`. |
| `AVE_AGENT_CLAUDE_CLI_WORKDIR` | `$TMPDIR/ave-claude-cli-<uid>` | Private, stable working directory for the CLI. |
| `AVE_AGENT_CLAUDE_CLI_MAX_CONCURRENT` | `2` | How many CLI model calls may run at once. |
| `AVE_AGENT_CLAUDE_CLI_UPSTREAM_URL` | `https://api.anthropic.com` | Where ave's relay forwards the CLI's API requests. |
| `AVE_TOOLS_WEB_SEARCH_MAX_RESULTS` | `5` | Results returned by each web search. |
| `AVE_TOOLS_APPROVAL_CLASSIFIER_MODEL` | `haiku-5-5` | Model auto approval mode uses to judge tool calls. |
| `AVE_SANDBOX_KIND` | `none` | Machine the agent runs commands on: `none` or `sprites`. |
| `AVE_SANDBOX_SPRITES_TOKEN` | | Fly.io Sprites token (falls back to `SPRITES_TOKEN`). |
| `AVE_SANDBOX_SPRITES_NAME_PREFIX` | `ave` | Prefix of each chat's Sprite name, to keep deployments apart. |
| `AVE_SANDBOX_SPRITES_MAX_CPUS` | `2` | CPUs of a new Sprite. |
| `AVE_SANDBOX_SPRITES_MAX_RAM_GB` | `4` | Memory of a new Sprite, in GB. |
| `AVE_SANDBOX_SPRITES_IDLE_TIMEOUT` | `1m` | Idle time before a Sprite is stopped (it wakes on the next command). |
| `AVE_SANDBOX_BROWSER_LOCALE` | `en-US` | Language of the agent's browser. |
| `AVE_SANDBOX_BROWSER_TIMEZONE` | | Time zone of the agent's browser, e.g. `Europe/London`; empty keeps the machine's (UTC on Sprites). |
| `AVE_PUSH_SUBJECT` | this repo's URL | Who push services can contact about your server: an `https:` URL or an email address. |
| `ANTHROPIC_API_KEY` | | Claude API key, used when `AVE_AGENT_CLAUDE_API_KEY` is unset. Never passed to the CLI. |
| `CLAUDE_CODE_OAUTH_TOKEN` | | Subscription token the CLI reads; also makes the subscription agent available. |
| `SPRITES_TOKEN` | | Sprites token, used when `AVE_SANDBOX_SPRITES_TOKEN` is unset. |

Agent kinds appear in the model picker when their credentials are present: the subscription agent when the `claude`
CLI is logged in (or has a token), the API agent with an API key, and the echo agent when enabled.

## Notifications

The bell in a chat's header turns on push notifications for that device: for replies, failed replies, approval
requests and questions, while nobody has the chat on screen.

- ave must be served over HTTPS (or `localhost`), and the server must be able to reach the browsers' push services.
- Notifications are encrypted so that push services can't read them. To keep that true against future quantum computers,
  serve ave through a proxy with the `X25519MLKEM768` key exchange (e.g. Caddy 2.10+, or nginx with OpenSSL 3.5+).
- Android: works in the browser or installed.
- iOS and iPadOS (16.4 or later): add ave to the Home Screen first (Share → Add to Home Screen) and open it from there.
