#!/usr/bin/env bash
# Stops the vLLM server. The model cache volume is kept, so the next start
# does not download the weights again. Ollama and the catalog-quality
# service are not touched.
set -euo pipefail
cd "$(dirname "$0")/.."
compose() { if docker compose version >/dev/null 2>&1; then docker compose "$@"; else docker-compose "$@"; fi; }
compose --profile gpu --profile cpu down
