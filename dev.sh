#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

trap 'trap - EXIT INT TERM; kill 0' EXIT INT TERM

export AVE_DATABASE_PATH="$root/.dev/ave.db"

(cd "$root/backend" && go run . serve --dev) &
backend=$!
(cd "$root/frontend" && bun install && bun run dev) &
frontend=$!

while kill -0 "$backend" 2>/dev/null && kill -0 "$frontend" 2>/dev/null; do
	sleep 1
done
