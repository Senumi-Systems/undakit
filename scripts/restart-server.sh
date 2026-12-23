#!/bin/sh
set -eu

cd "$(dirname "$0")/.."

# Read simple KEY=VALUE lines without `source`, since DB_DSN query strings
# contain ampersands and must not be interpreted as shell syntax.
if [ -f .env.local ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    value=${line#*=}
    case "$key" in
      DB_DSN|UNDAKIT_DB_TYPE|UNDAKIT_DB_HOST|UNDAKIT_DB_PORT|UNDAKIT_DB_USER|UNDAKIT_DB_PASSWORD|UNDAKIT_STORAGE_BACKEND|UNDAKIT_STORAGE_S3_ENDPOINT|UNDAKIT_STORAGE_S3_REGION|UNDAKIT_STORAGE_S3_BUCKET|UNDAKIT_STORAGE_S3_ACCESS_KEY|UNDAKIT_STORAGE_S3_SECRET_KEY|UNDAKIT_STORAGE_S3_USE_SSL|UNDAKIT_STORAGE_S3_PUBLIC_URL|UNDAKIT_INTEGRATION_TOKEN|UNDAKIT_ENGINE_CONFIG_TOKEN|UNDAKIT_ENGINE_MANAGEMENT_CALLER_ID|UNDAKIT_ENGINE_DEPLOYMENT_ID|UNDAKIT_ENGINE_DEPLOYMENT_URLS|UNDAKIT_ENGINE_MANAGEMENT_DATABASE_ALLOCATION_REF|UNDAKIT_ENGINE_MANAGEMENT_ARTIFACT_URL|UNDAKIT_ENGINE_LOCAL_DEPLOYMENT_ID|UNDAKIT_ENGINE_CLOUD_IDENTITY_URL|UNDAKIT_CLOUD_AI_GATEWAY_URL|UNDAKIT_CLOUD_AI_GATEWAY_MODEL|UNDAKIT_SMTP_HOST|UNDAKIT_SMTP_PORT|UNDAKIT_SMTP_USERNAME|UNDAKIT_SMTP_PASSWORD|UNDAKIT_SMTP_FROM|UNDAKIT_SMTP_TLS_MODE|UNDAKIT_PUBLIC_APP_BASE_URL)
        export "$key=$value"
        ;;
    esac
  done < .env.local
fi

# The local RustFS compose credentials are intentionally kept out of .env.local
# and source control. When present, wire the host-run Engine to that local S3
# endpoint automatically so a restart preserves the same upload backend.
if [ -f deploy/local/rustfs.local.env ]; then
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in ''|'#'*) continue ;; esac
    key=${line%%=*}
    value=${line#*=}
    case "$key" in
      RUSTFS_ACCESS_KEY) rustfs_access_key=$value ;;
      RUSTFS_SECRET_KEY) rustfs_secret_key=$value ;;
    esac
  done < deploy/local/rustfs.local.env
  if [ -n "${rustfs_access_key:-}" ] && [ -n "${rustfs_secret_key:-}" ]; then
    UNDAKIT_STORAGE_BACKEND=s3
    UNDAKIT_STORAGE_S3_ENDPOINT=http://127.0.0.1:9000
    UNDAKIT_STORAGE_S3_REGION=us-east-1
    UNDAKIT_STORAGE_S3_BUCKET=undakit-local
    UNDAKIT_STORAGE_S3_ACCESS_KEY=$rustfs_access_key
    UNDAKIT_STORAGE_S3_SECRET_KEY=$rustfs_secret_key
    UNDAKIT_STORAGE_S3_USE_SSL=false
    export UNDAKIT_STORAGE_BACKEND UNDAKIT_STORAGE_S3_ENDPOINT UNDAKIT_STORAGE_S3_REGION UNDAKIT_STORAGE_S3_BUCKET UNDAKIT_STORAGE_S3_ACCESS_KEY UNDAKIT_STORAGE_S3_SECRET_KEY UNDAKIT_STORAGE_S3_USE_SSL
  fi
fi

: "${DB_DSN:?Set DB_DSN in .env.local before restarting the local Engine}"
for url_var in UNDAKIT_CLOUD_AI_GATEWAY_URL UNDAKIT_ENGINE_CLOUD_IDENTITY_URL UNDAKIT_ENGINE_MANAGEMENT_ARTIFACT_URL; do
  if [ -n "$(printenv "$url_var")" ] && [ -z "${UNDAKIT_INTEGRATION_TOKEN:-}" ]; then
    echo "$url_var is set, but UNDAKIT_INTEGRATION_TOKEN is missing." >&2
    exit 1
  fi
done
if [ -n "${UNDAKIT_ENGINE_MANAGEMENT_CALLER_ID:-}" ]; then
  : "${UNDAKIT_INTEGRATION_TOKEN:?Engine management caller requires UNDAKIT_INTEGRATION_TOKEN}"
  : "${UNDAKIT_ENGINE_DEPLOYMENT_ID:?Engine management caller requires UNDAKIT_ENGINE_DEPLOYMENT_ID}"
  : "${UNDAKIT_ENGINE_MANAGEMENT_DATABASE_ALLOCATION_REF:?Engine provisioning requires UNDAKIT_ENGINE_MANAGEMENT_DATABASE_ALLOCATION_REF}"
fi

engine_bin="/tmp/undakit-engine-restart-$$"
go build -o "$engine_bin" ./cmd/undakit

old_pids=$(pgrep -f 'undakit.*serve --port 8000$' || true)
if [ -n "$old_pids" ]; then
  for pid in $old_pids; do kill -TERM "$pid"; done
  attempt=0
  while [ "$attempt" -lt 15 ]; do
    running=false
    for pid in $old_pids; do
      if kill -0 "$pid" 2>/dev/null; then running=true; fi
    done
    [ "$running" = false ] && break
    attempt=$((attempt + 1))
    sleep 1
  done
  if [ "$running" = true ]; then
    echo "The existing Engine did not stop cleanly; not starting a second instance." >&2
    exit 1
  fi
fi

setsid nohup env -i \
  PATH="$PATH" \
  DB_DSN="$DB_DSN" \
  UNDAKIT_DB_TYPE="${UNDAKIT_DB_TYPE:-mysql}" \
  UNDAKIT_DB_HOST="${UNDAKIT_DB_HOST:-127.0.0.1}" \
  UNDAKIT_DB_PORT="${UNDAKIT_DB_PORT:-3306}" \
  UNDAKIT_DB_USER="${UNDAKIT_DB_USER:-root}" \
  UNDAKIT_DB_PASSWORD="${UNDAKIT_DB_PASSWORD:-}" \
  UNDAKIT_STORAGE_BACKEND="${UNDAKIT_STORAGE_BACKEND:-local}" \
  UNDAKIT_STORAGE_S3_ENDPOINT="${UNDAKIT_STORAGE_S3_ENDPOINT:-}" \
  UNDAKIT_STORAGE_S3_REGION="${UNDAKIT_STORAGE_S3_REGION:-}" \
  UNDAKIT_STORAGE_S3_BUCKET="${UNDAKIT_STORAGE_S3_BUCKET:-}" \
  UNDAKIT_STORAGE_S3_ACCESS_KEY="${UNDAKIT_STORAGE_S3_ACCESS_KEY:-}" \
  UNDAKIT_STORAGE_S3_SECRET_KEY="${UNDAKIT_STORAGE_S3_SECRET_KEY:-}" \
  UNDAKIT_STORAGE_S3_USE_SSL="${UNDAKIT_STORAGE_S3_USE_SSL:-true}" \
  UNDAKIT_STORAGE_S3_PUBLIC_URL="${UNDAKIT_STORAGE_S3_PUBLIC_URL:-}" \
  UNDAKIT_INTEGRATION_TOKEN="${UNDAKIT_INTEGRATION_TOKEN:-}" \
  UNDAKIT_ENGINE_CONFIG_TOKEN="${UNDAKIT_ENGINE_CONFIG_TOKEN:-}" \
  UNDAKIT_ENGINE_CLOUD_IDENTITY_URL="${UNDAKIT_ENGINE_CLOUD_IDENTITY_URL:-}" \
  UNDAKIT_ENGINE_MANAGEMENT_CALLER_ID="${UNDAKIT_ENGINE_MANAGEMENT_CALLER_ID:-}" \
  UNDAKIT_ENGINE_DEPLOYMENT_ID="${UNDAKIT_ENGINE_DEPLOYMENT_ID:-}" \
  UNDAKIT_ENGINE_DEPLOYMENT_URLS="${UNDAKIT_ENGINE_DEPLOYMENT_URLS:-}" \
  UNDAKIT_ENGINE_MANAGEMENT_DATABASE_ALLOCATION_REF="${UNDAKIT_ENGINE_MANAGEMENT_DATABASE_ALLOCATION_REF:-}" \
  UNDAKIT_ENGINE_MANAGEMENT_ARTIFACT_URL="${UNDAKIT_ENGINE_MANAGEMENT_ARTIFACT_URL:-}" \
  UNDAKIT_ENGINE_LOCAL_DEPLOYMENT_ID="${UNDAKIT_ENGINE_LOCAL_DEPLOYMENT_ID:-}" \
  UNDAKIT_ENGINE_CLOUD_IDENTITY_URL="${UNDAKIT_ENGINE_CLOUD_IDENTITY_URL:-}" \
  UNDAKIT_CLOUD_AI_GATEWAY_URL="${UNDAKIT_CLOUD_AI_GATEWAY_URL:-}" \
  UNDAKIT_CLOUD_AI_GATEWAY_MODEL="${UNDAKIT_CLOUD_AI_GATEWAY_MODEL:-cloud-managed}" \
  UNDAKIT_SMTP_HOST="${UNDAKIT_SMTP_HOST:-}" \
  UNDAKIT_SMTP_PORT="${UNDAKIT_SMTP_PORT:-0}" \
  UNDAKIT_SMTP_USERNAME="${UNDAKIT_SMTP_USERNAME:-}" \
  UNDAKIT_SMTP_PASSWORD="${UNDAKIT_SMTP_PASSWORD:-}" \
  UNDAKIT_SMTP_FROM="${UNDAKIT_SMTP_FROM:-}" \
  UNDAKIT_SMTP_TLS_MODE="${UNDAKIT_SMTP_TLS_MODE:-auto}" \
  UNDAKIT_PUBLIC_APP_BASE_URL="${UNDAKIT_PUBLIC_APP_BASE_URL:-}" \
  UNDAKIT_CSRF_SECURE=false \
  UNDAKIT_LOG_FORMAT=text \
  "$engine_bin" serve --port 8000 > /tmp/undakit_server.log 2>&1 < /dev/null &
engine_pid=$!
attempt=0
while [ "$attempt" -lt 60 ]; do
  if curl --fail --silent --show-error http://127.0.0.1:8000/api/ping >/dev/null 2>&1; then
    echo "Undakit Engine is healthy (pid $engine_pid). Logs: /tmp/undakit_server.log"
    exit 0
  fi
  if ! kill -0 "$engine_pid" 2>/dev/null; then
    echo "Undakit Engine exited before becoming healthy. Recent log output:" >&2
    tail -40 /tmp/undakit_server.log >&2 || true
    exit 1
  fi
  attempt=$((attempt + 1))
  sleep 1
done

echo "Undakit Engine did not become healthy within 60 seconds; leaving it running for diagnosis. Logs: /tmp/undakit_server.log" >&2
exit 1
