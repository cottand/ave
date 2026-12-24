#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

trap 'trap - EXIT INT TERM; kill 0' EXIT INT TERM

export AVE_DATABASE_PATH="$root/.dev/ave.db"
if [[ -z "${AVE_AGENT_KIND:-}" ]]; then
	if [[ -n "${ANTHROPIC_API_KEY:-}${AVE_AGENT_CLAUDE_API_KEY:-}" ]]; then
		export AVE_AGENT_KIND=claude
	else
		export AVE_AGENT_KIND=fake
	fi
fi
if [[ -z "${AVE_SANDBOX_KIND:-}" && -n "${SPRITES_TOKEN:-}" ]]; then
	export AVE_SANDBOX_KIND=sprites
fi
export AVE_SANDBOX_SPRITES_NAME_PREFIX="${AVE_SANDBOX_SPRITES_NAME_PREFIX:-ave-dev}"

(cd "$root/backend" && go run . serve --dev) &
backend=$!
(cd "$root/frontend" && bun install && bun run dev) &
frontend=$!

while kill -0 "$backend" 2>/dev/null && kill -0 "$frontend" 2>/dev/null; do
	sleep 1
done
