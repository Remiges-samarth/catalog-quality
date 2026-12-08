#!/usr/bin/env bash
# Checks the vLLM server: /health, /v1/models, and the served model name.
#   scripts/health-check.sh [base url]     (default http://localhost:8000)
set -euo pipefail
cd "$(dirname "$0")/.."
BASE="${1:-http://localhost:${VLLM_PORT:-8000}}"
AUTH=()
KEY="${VLLM_API_KEY:-$( [ -f .env ] && grep -E '^VLLM_API_KEY=' .env | cut -d= -f2- || true)}"
[ -n "$KEY" ] && AUTH=(-H "Authorization: Bearer $KEY")

code="$(curl -s -o /dev/null -w '%{http_code}' "$BASE/health" || true)"
if [ "$code" != 200 ]; then
  echo "FAIL /health answered ${code:-nothing} (is the vllm container running? docker logs vllm)"
  exit 1
fi
echo "OK   /health"
models="$(curl -sf "${AUTH[@]}" "$BASE/v1/models")" || { echo "FAIL /v1/models"; exit 1; }
echo "OK   /v1/models: $(echo "$models" | python3 -c 'import json,sys; print(", ".join(m["id"] + " (max_model_len " + str(m.get("max_model_len")) + ")" for m in json.load(sys.stdin)["data"]))')"
