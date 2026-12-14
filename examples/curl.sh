#!/usr/bin/env bash
# Rota with curl: rotation, a country, and a sticky session.
# Needs: curl. Run: ROTA_USER=alice ROTA_PASS=secret ./curl.sh
set -euo pipefail

: "${ROTA_USER:?set ROTA_USER to a Rota proxy user}"
: "${ROTA_PASS:?set ROTA_PASS to its password}"
PROXY="${ROTA_PROXY:-localhost:8000}"
ECHO="https://api.ipify.org?format=json"

ip() { # $1 = username, with an optional target suffix
  curl -s --proxy "http://$PROXY" --proxy-user "$1:$ROTA_PASS" "$ECHO"
  echo
}

echo "Rotation: each request may leave from a different IP"
ip "$ROTA_USER"
ip "$ROTA_USER"

echo "Country: an exit in the US (needs a pool with a residential gateway)"
ip "$ROTA_USER-country-us"

SESSION="s$RANDOM$RANDOM"
echo "Sticky session $SESSION: the same IP twice, for up to 10 minutes"
ip "$ROTA_USER-session-$SESSION-ttl-10m"
ip "$ROTA_USER-session-$SESSION-ttl-10m"
