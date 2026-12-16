#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
has_colima() { command -v colima >/dev/null 2>&1; }
if has_colima; then
  # Isolated config avoids host credential helpers; images are public.
  export DOCKER_CONFIG="${TMPDIR:-/tmp}/cloud-pricer-docker"
  mkdir -p "$DOCKER_CONFIG"
  if [[ ! -f "$DOCKER_CONFIG/config.json" ]]; then printf '%s\n' '{}' > "$DOCKER_CONFIG/config.json"; fi
  export DOCKER_HOST="unix://${HOME}/.colima/default/docker.sock"
  unset DOCKER_CONTEXT
fi
# A docker-compose on PATH may be a non-working shim, so probe the plugin first.
if docker compose version >/dev/null 2>&1; then
  compose() { docker compose "$@"; }
else
  compose() { docker-compose "$@"; }
fi
case "${1:-up}" in
  up)
    if has_colima; then colima status >/dev/null 2>&1 || colima start --cpu 4 --memory 6; fi
    compose up -d --build --wait --wait-timeout 240
    ;;
  load) shift; compose --profile load run --rm loadgen "$@" ;;
  verify) PYTHONDONTWRITEBYTECODE=1 python3 scripts/verify.py ;;
  demo) shift; exec env PYTHONDONTWRITEBYTECODE=1 python3 scripts/fault_demo.py "$@" ;;
  stop|start)
    action="$1"; shift
    for service in "$@"; do
      case "$service" in
        pricing|ingestion|pricing-db|ingestion-db|otel-collector|tempo|loki|prometheus|grafana|alert-receiver) ;;
        *) echo "Unknown service: $service" >&2; exit 2 ;;
      esac
    done
    compose "$action" "$@"
    ;;
  down) compose --profile load down --remove-orphans ;;
  shutdown) compose --profile load down --remove-orphans; if has_colima; then colima stop; fi ;;
  logs) shift; compose logs --tail=100 "$@" ;;
  ps) shift; compose ps "$@" ;;
  *) printf 'Usage: %s {up|down|shutdown|load|verify|demo --help|stop [service...]|start [service...]|logs [service]|ps}\n' "$0"; exit 2 ;;
esac
