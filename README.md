# ave

**ave** is a self-hostable AI assistant with the following goals:

- **Security**: An agent should be able to do dangerous actions without you needing to worry about it. By default, agents cannot
  execute any code in the machine where ave is hosted.
- **Privacy**: To the extent that you need to share your prompts with the LLM provider (say, Anthropic), you should not
  otherwise need to trust a 3rd party with access to all your personal data (eg, email) to benefit.
- **Server-first**: Your laptop is not the right place to be running a 24/7 assistant.
- **Scaling to zero**: Most of the time, when you're not using your agent, you should not need to pay for server costs.
- **Lean & Pluggable**: Other features are designed around our needs (eg, a bias towards a specific vendor or tool), but
  you should be able to extend them via plugins. Otherwise, there is no complex disk state required other than the
  SQLite DB.

## Requirements

- **An LLM Provider**, such as the `claude` CLI, or any ChatGPT-compatible API
- **A persistent SQLite DB**. We do not discard supporting PostgreSQL in the future. If you need backups or a more
  disk-less deployment, you could use [Litestream](https://litestream.io/).

## Running

- Development: `nix develop`, then `./dev.sh`
- Build: `nix build` gives the `ave` binary; `ave serve` starts it.
- Container: `nix build .#docker` (Linux), published as `ghcr.io/cottand/ave`.

## Approach

Unlike other AI Assistants, 

## Configuration

Settings come from, lowest to highest precedence: defaults, a config file (`--config path.yaml`), environment
variables, then flags (`ave serve --host … --port … --dev`).

Each key maps to an `AVE_`-prefixed environment variable, with dots as underscores: `agent.claude.max_tokens` is
`AVE_AGENT_CLAUDE_MAX_TOKENS`. Durations are written like `30m` or `1h30m`.

```yaml
listen:
  host: 0.0.0.0
database:
  path: /var/lib/ave/ave.db
agent:
  default_kind: claude-cli
  timeout: 1h
  claude_cli:
    model: claude-opus-5-6
sandbox:
  kind: sprites
  sprites:
    idle_timeout: 5m
  browser:
    timezone: Europe/London
```

| Key | Default | What it does |
| --- | --- | --- |
| `listen.host` | `127.0.0.1` | Address the HTTP server listens on (the image uses `0.0.0.0`). |
| `listen.port` | `5955` | Port the HTTP server listens on. |
| `auth.allow_signup` | `false` | Lets anyone sign up with a new name; otherwise only the first user can. |
| `auth.cloudflare_access.enabled` | `false` | Signs in requests that come through Cloudflare Access by their email, with no login screen. |
| `auth.cloudflare_access.team_domain` | | Your Zero Trust team domain, e.g. `myteam.cloudflareaccess.com`. |
| `auth.cloudflare_access.audience` | | The Access application's AUD tag. |
| `database.path` | `ave.db` | SQLite database file, created on startup. |
| `agent.default_kind` | first available | Agent kind for chats that haven't picked a model: `claude-cli`, `claude` or `fake`. |
| `agent.fake.enabled` | `false` | Offers the echo agent, for development without credentials. |
| `agent.system_prompt` | built in | The bot's system prompt. |
| `agent.timeout` | `30m` | Longest a turn may run (waiting for approval doesn't count). |
| `agent.summarize.threshold_tokens` | `500000` | Context size at which a chat's older history is summarised before the next turn; `0` never summarises. |
| `agent.max_iterations` | `40` | Most model calls in one turn's tool loop. |
| `agent.claude.model` | `claude-sonnet-5-6` | Default model for the Claude API agent. |
| `agent.claude.max_tokens` | `8192` | Maximum output tokens per Claude API call. |
| `agent.claude.api_key` | | Claude API key; enables the `claude` agent (falls back to `ANTHROPIC_API_KEY`). |
| `agent.claude_cli.command` | `claude` | Path to the Claude Code CLI used by the subscription agent. |
| `agent.claude_cli.model` | `claude-sonnet-5-6` | Default model for the subscription agent. |
| `agent.claude_cli.oauth_token` | | A `claude setup-token` token for the subscription agent, instead of `claude auth login`. |
| `agent.claude_cli.workdir` | `$TMPDIR/ave-claude-cli-<uid>` | Private, stable working directory for the CLI. |
| `agent.claude_cli.max_concurrent` | `2` | How many CLI model calls may run at once. |
| `agent.claude_cli.upstream_url` | `https://api.anthropic.com` | Where ave's relay forwards the CLI's API requests. |
| `tools.web_search.max_results` | `5` | Results returned by each web search. |
| `tools.approval.classifier_model` | `haiku-5-5` | Model auto approval mode uses to judge tool calls. |
| `sandbox.kind` | `none` | Machine the agent runs commands on: `none` or `sprites`. |
| `sandbox.sprites.token` | | Fly.io Sprites token (falls back to `SPRITES_TOKEN`). |
| `sandbox.sprites.name_prefix` | `ave` | Prefix of each chat's Sprite name, to keep deployments apart. |
| `sandbox.sprites.max_cpus` | `2` | CPUs of a new Sprite. |
| `sandbox.sprites.max_ram_gb` | `4` | Memory of a new Sprite, in GB. |
| `sandbox.sprites.idle_timeout` | `1m` | Idle time before a Sprite is stopped (it wakes on the next command). |
| `sandbox.browser.locale` | `en-US` | Language of the agent's browser. |
| `sandbox.browser.timezone` | | Time zone of the agent's browser, e.g. `Europe/London`; empty keeps the machine's (UTC on Sprites). |

To sign in with Cloudflare Access instead of ave's login screen, see [docs/cloudflare-access.md](docs/cloudflare-access.md).

ave also reads these variables, which have no config key:

- `ANTHROPIC_API_KEY`: Claude API key, used when `agent.claude.api_key` is unset. Never passed to the CLI.
- `CLAUDE_CODE_OAUTH_TOKEN`: subscription token the CLI reads; also makes the subscription agent available.
- `SPRITES_TOKEN`: Sprites token, used when `sandbox.sprites.token` is unset.

Agent kinds appear in the model picker when their credentials are present: the subscription agent when the `claude`
CLI is logged in (or has a token), the API agent with an API key, and the echo agent when enabled.
