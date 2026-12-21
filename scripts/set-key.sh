#!/usr/bin/env bash
# Saves the OpenAI key to .env without showing it on screen or in shell history.
set -euo pipefail
cd "$(dirname "$0")/.."

git check-ignore -q .env || { echo "Stopped: .env is not ignored by git."; exit 1; }

read -rsp "Paste the OpenAI key (it stays hidden), then press Enter: " key
echo
key="$(printf '%s' "$key" | tr -d '[:space:]')"
[[ "$key" == sk-* ]] || { echo "That doesn't look like an OpenAI key (it should start with sk-). Nothing saved."; exit 1; }

# The key goes to curl on standard input, so it never appears in the process list.
code="$(printf 'header = "Authorization: Bearer %s"\n' "$key" |
  curl -sS -m 20 -o /dev/null -w '%{http_code}' -K - https://api.openai.com/v1/models/gpt-6-luna || true)"

umask 077
touch .env
{ grep -v '^OPENAI_API_KEY=' .env || true; printf 'OPENAI_API_KEY=%s\n' "$key"; } > .env.tmp
mv .env.tmp .env

case "$code" in
  200) echo "Saved. OpenAI accepted the key and it can use gpt-6-luna." ;;
  401) echo "Saved, but OpenAI rejected the key (401). Check it and run this again." ;;
  *)   echo "Saved, but the check returned $code. The key may lack access to gpt-6-luna." ;;
esac
