#!/usr/bin/env bash
# Starts the vLLM server and waits until it answers.
#   scripts/start.sh gpu     # NVIDIA GPU (default)
#   scripts/start.sh cpu     # CPU image from scripts/build-cpu-image.sh
set -euo pipefail
cd "$(dirname "$0")/.."

PROFILE="${1:-gpu}"
case "$PROFILE" in
  gpu|cpu) ;;
  *) echo "usage: $0 [gpu|cpu]" >&2; exit 2 ;;
esac
if [ ! -f .env ]; then
  cp .env.example .env
  echo "Created .env from .env.example"
fi
compose() { if docker compose version >/dev/null 2>&1; then docker compose "$@"; else docker-compose "$@"; fi; }

if [ "$PROFILE" = gpu ] && ! docker info 2>/dev/null | grep -qi 'runtimes:.*nvidia'; then
  echo "warning: Docker has no nvidia runtime; the gpu profile needs the NVIDIA Container Toolkit." >&2
fi

compose --profile "$PROFILE" up -d
PORT="$(grep -E '^VLLM_PORT=' .env | cut -d= -f2)"
PORT="${PORT:-8000}"
echo "Waiting for http://localhost:$PORT/health (first start downloads the model and can take many minutes)..."
for _ in $(seq 1 180); do
  if curl -sf "http://localhost:$PORT/health" >/dev/null; then
    echo "vLLM is up."
    exec "$(dirname "$0")/health-check.sh"
  fi
  if ! docker ps --format '{{.Names}}' | grep -qx vllm; then
    echo "The vllm container stopped. Last log lines:" >&2
    docker logs --tail 40 vllm >&2 || true
    exit 1
  fi
  sleep 10
done
echo "vLLM did not become healthy in 30 minutes; see: docker logs vllm" >&2
exit 1
