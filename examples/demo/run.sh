#!/bin/sh
# Runs the demo and removes its containers, also after Ctrl-C.
cd "$(dirname "$0")" || exit 1
trap 'docker compose down -v --remove-orphans >/dev/null 2>&1' EXIT
trap 'exit 130' INT TERM
docker compose --progress quiet run --rm --quiet-pull demo
