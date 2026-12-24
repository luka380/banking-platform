#!/usr/bin/env bash
# Creates .env files for local use with fresh random secrets. Existing files are never overwritten.
#
#   scripts/init-env.sh          .env for the main stack
#   scripts/init-env.sh --banks  also backend/bank1/.env and backend/bank2/.env for the cross-bank stacks
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."

secret() { openssl rand -hex "$1"; }

create() { # path, bank code, bank name
  local file="$1"
  if [ -e "$file" ]; then
    echo "$file already exists, left unchanged"
    return
  fi
  sed -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$(secret 16)|" \
      -e "s|^PASSWORD_PEPPER=.*|PASSWORD_PEPPER=$(secret 32)|" \
      -e "s|^CARD_ENCRYPTION_KEY=.*|CARD_ENCRYPTION_KEY=$(secret 32)|" \
      -e "s|^INFLUX_TOKEN=.*|INFLUX_TOKEN=$(secret 32)|" \
      -e "s|^INFLUX_ADMIN_PASSWORD=.*|INFLUX_ADMIN_PASSWORD=$(secret 16)|" \
      -e "s|^GRAFANA_ADMIN_PASSWORD=.*|GRAFANA_ADMIN_PASSWORD=$(secret 16)|" \
      -e "s|^ADMIN_PASSWORD=.*|ADMIN_PASSWORD=Aa10$(secret 10)|" \
      -e "s|^VERIFICATION_DEV_CODE=.*|VERIFICATION_DEV_CODE=111111|" \
      -e "s|^OWN_BANK_CODE=.*|OWN_BANK_CODE=$2|" \
      -e "s|^OWN_BANK_NAME=.*|OWN_BANK_NAME=\"$3\"|" \
      -e "s|^OWN_BANK_DISPLAY_NAME=.*|OWN_BANK_DISPLAY_NAME=\"$3\"|" \
      .env.example > "$file"
  echo "created $file"
}

create .env 111 "EXBanka"
if [ "${1:-}" = "--banks" ]; then
  create backend/bank1/.env 111 "EXBanka One"
  create backend/bank2/.env 222 "EXBanka Two"
fi
