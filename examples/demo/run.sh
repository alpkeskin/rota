#!/bin/sh
# Runs the demo and removes its containers, also after Ctrl-C.
cd "$(dirname "$0")" || exit 1
# Explicit, because COMPOSE_FILE or COMPOSE_PROJECT_NAME in the shell would aim `down -v` at another project.
compose() { docker compose -p rota-demo -f compose.yaml "$@"; }
trap 'compose down -v --remove-orphans >/dev/null 2>&1' EXIT
trap 'exit 130' INT TERM
compose --progress quiet run --rm --quiet-pull demo
