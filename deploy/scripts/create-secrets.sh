#!/usr/bin/env bash
# Creates the Kubernetes Secrets the charts read. Existing Secrets are never changed.
#
#   scripts/create-secrets.sh instance1 [settings-file]
#   scripts/create-secrets.sh monitoring
#
# Passwords and keys are random. The optional settings file holds KEY=VALUE lines, see
# secrets.env.example; its values are added and win over the random ones.
set -euo pipefail
umask 077

target="${1:-}"
settings="${2:-}"
case "$target" in
  instance1|instance2|instance3) ns="project-exbanka-$target"; name=bank-secrets ;;
  monitoring) ns=monitoring; name=grafana-admin ;;
  *) echo "Usage: $0 <instance1|instance2|instance3|monitoring> [settings-file]" >&2; exit 1 ;;
esac

kubectl create namespace "$ns" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
if kubectl get secret "$name" -n "$ns" >/dev/null 2>&1; then
  echo "Secret $name already exists in $ns, left unchanged"
  exit 0
fi

# One file per key, so that no value appears on a command line.
dir="$(mktemp -d)"
trap 'rm -rf "$dir"' EXIT
put() { printf '%s' "$2" > "$dir/$1"; }

if [ "$target" = monitoring ]; then
  put admin-user admin
  put admin-password "$(openssl rand -hex 16)"
else
  put POSTGRES_PASSWORD "$(openssl rand -hex 16)"
  put PASSWORD_PEPPER "$(openssl rand -hex 32)"
  put CARD_ENCRYPTION_KEY "$(openssl rand -hex 32)"
  put INFLUX_TOKEN "$(openssl rand -hex 32)"
  put INFLUX_ADMIN_PASSWORD "$(openssl rand -hex 16)"
  put ADMIN_PASSWORD "Aa10$(openssl rand -hex 10)"
  put ADMIN_EMAIL admin+testadmin@admin.com
  openssl ecparam -genkey -name prime256v1 -noout | openssl pkcs8 -topk8 -nocrypt > "$dir/JWT_EC_PRIVATE_KEY"
  put JWT_EC_KID main-key
fi

if [ -n "$settings" ]; then
  while IFS='=' read -r key value || [ -n "$key" ]; do
    case "$key" in ''|\#*) continue ;; esac
    [ -z "$value" ] || put "$key" "$value"
  done < "$settings"
fi

kubectl create secret generic "$name" -n "$ns" --from-file="$dir"
