#!/usr/bin/env bash
# Refresh NEXUS_SALESFORCE_* in .env from an org you've already authorized with
# the Salesforce CLI (one-time: `sf org login web --alias nexus-dev`).
#
# `sf org display` uses the stored refresh token to mint a fresh access token
# when the old one has expired, so you never need to re-run `sf org login`.
#
# Usage: scripts/sf-token.sh [org-alias-or-username]   (default: $SF_ORG or nexus-dev)
# Env:   ENV_FILE=path/to/.env  (default: <repo>/.env)
#
# Safety: the token is never printed, never put on a command line (visible in
# `ps`), and .env is rewritten atomically with 0600 permissions.
set -euo pipefail
umask 077

org="${1:-${SF_ORG:-nexus-dev}}"
env_file="${ENV_FILE:-$(cd "$(dirname "$0")/.." && pwd)/.env}"

command -v sf >/dev/null || { echo "sf CLI not found" >&2; exit 1; }
command -v jq >/dev/null || { echo "jq not found" >&2; exit 1; }

if ! json="$(sf org display --target-org "$org" --json 2>/dev/null)"; then
  echo "could not read org '$org'. Authorize once with:" >&2
  echo "  sf org login web --alias $org" >&2
  exit 1
fi

url="$(jq -r '.result.instanceUrl // empty' <<<"$json")"

# Newer sf CLIs redact the token in `org display`; `org auth show-access-token`
# reveals it (--json skips the confirmation prompt).
if ! tjson="$(sf org auth show-access-token --target-org "$org" --json 2>/dev/null)"; then
  echo "could not read access token for org '$org'" >&2
  exit 1
fi
token="$(jq -r '.result.accessToken // empty' <<<"$tjson")"

if [[ -z "$token" || -z "$url" ]]; then
  echo "sf returned no access token / instance URL for '$org'" >&2
  exit 1
fi
if [[ "$token" == *REDACTED* ]]; then
  echo "sf returned a redacted access token for '$org'; refusing to write it" >&2
  exit 1
fi

[[ -f "$env_file" ]] || touch "$env_file"
tmp="$(mktemp "$env_file.XXXXXX")"
trap 'rm -f "$tmp"' EXIT

# Values travel via the environment (ENVIRON), not argv, and awk does no
# escape processing on them. Replace existing keys in place; append if missing.
SF_URL="$url" SF_TOKEN="$token" awk '
  BEGIN { u = "NEXUS_SALESFORCE_BASE_URL"; t = "NEXUS_SALESFORCE_ACCESS_TOKEN" }
  index($0, u "=") == 1 { print u "=" ENVIRON["SF_URL"];   su = 1; next }
  index($0, t "=") == 1 { print t "=" ENVIRON["SF_TOKEN"]; st = 1; next }
  { print }
  END {
    if (!su) print u "=" ENVIRON["SF_URL"]
    if (!st) print t "=" ENVIRON["SF_TOKEN"]
  }
' "$env_file" >"$tmp"

chmod 600 "$tmp"
mv "$tmp" "$env_file"
trap - EXIT

echo "Updated $env_file for org '$org' ($url). Restart nexus to pick it up."
