#!/usr/bin/env bash
# Builds the vLLM CPU image from source, for x86 machines without an
# NVIDIA GPU. vLLM's prebuilt CPU image needs AVX-512 and stops with
# "illegal instruction" (exit 132) on AVX2-only CPUs, so this builds with
# AVX-512 off unless the CPU has it.
#
#   scripts/build-cpu-image.sh                 # tag from .env or default
#   MAX_JOBS=4 scripts/build-cpu-image.sh      # fewer compile jobs, less RAM
#
# Needs Docker with buildx (the build uses BuildKit cache mounts):
#   sudo apt install docker-buildx      (Ubuntu)
# Takes 30-60 minutes and about 10 GB of disk the first time.
set -euo pipefail

VLLM_VERSION="${VLLM_VERSION:-v0.10.2}"
IMAGE="${VLLM_CPU_IMAGE:-catalog-quality/vllm-cpu-avx2:${VLLM_VERSION}}"
MAX_JOBS="${MAX_JOBS:-6}"

if ! docker buildx version >/dev/null 2>&1; then
  echo "docker buildx is missing. Install it (Ubuntu: sudo apt install docker-buildx) and run this again." >&2
  exit 1
fi

if grep -qw avx512f /proc/cpuinfo; then
  DISABLE_AVX512=false
  echo "CPU has AVX-512: building with AVX-512."
elif grep -qw avx2 /proc/cpuinfo; then
  DISABLE_AVX512=true
  echo "CPU has AVX2 but not AVX-512: building with AVX-512 off."
else
  echo "vLLM's x86 CPU backend needs AVX2 or AVX-512; this CPU has neither." >&2
  exit 1
fi

SRC="$(mktemp -d)"
trap 'rm -rf "$SRC"' EXIT
git clone --quiet --depth 1 --branch "$VLLM_VERSION" https://github.com/vllm-project/vllm.git "$SRC/vllm"

# vLLM's setup.py reads MAX_JOBS, but its CPU Dockerfile does not pass it
# through; without it the build runs one compile job per thread, which can
# exhaust RAM on a laptop.
# vLLM's requirements leave many packages unpinned, so a build made today
# would install their latest versions (torchaudio built for a newer torch,
# transformers 5.x), which break this release. The constraints file pins
# every package to the version in vLLM's official image for this release.
CONSTRAINTS="$(dirname "$0")/../cpu-constraints-${VLLM_VERSION}.txt"
if [ ! -f "$CONSTRAINTS" ]; then
  echo "No $CONSTRAINTS for $VLLM_VERSION: create it from that release's official image (uv pip freeze)." >&2
  exit 1
fi
cp "$CONSTRAINTS" "$SRC/vllm/constraints.txt"
python3 - "$SRC/vllm/docker/Dockerfile.cpu" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
edits = [
    ("ENV VLLM_CPU_AVX512VNNI=${VLLM_CPU_AVX512VNNI}\n", "ARG MAX_JOBS=6\nENV MAX_JOBS=${MAX_JOBS}\n"),
    ('ENV UV_LINK_MODE="copy"\n', "COPY constraints.txt /workspace/constraints.txt\nENV UV_CONSTRAINT=/workspace/constraints.txt\n"),
]
for anchor, add in edits:
    if s.count(anchor) != 1:
        sys.exit(f"Dockerfile.cpu changed upstream: cannot place {add.split()[0]} after {anchor.strip()!r}")
    s = s.replace(anchor, anchor + add, 1)
open(p, "w").write(s)
PY

# Structured outputs (response_format json_schema) crash the engine on CPU
# in v0.10.2 with "logits must be of type float32": vLLM hands the model's
# bfloat16 logits to xgrammar's CPU kernel, which accepts only float32. The
# patch masks a float32 copy and writes it back. Masked tokens become -inf,
# which bfloat16 holds exactly, so answers are unchanged.
python3 - "$SRC/vllm/vllm/v1/worker/gpu_model_runner.py" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
old = """        xgr.apply_token_bitmask_inplace(
            logits,
            grammar_bitmask.to(self.device, non_blocking=True),
            indices=out_indices if not skip_out_indices else None,
        )
"""
new = """        # Patched by catalog-quality deployment/vllm: xgrammar's CPU kernel
        # accepts only float32 logits.
        target = logits
        if logits.device.type == "cpu" and logits.dtype != torch.float32:
            target = logits.float()
        xgr.apply_token_bitmask_inplace(
            target,
            grammar_bitmask.to(self.device, non_blocking=True),
            indices=out_indices if not skip_out_indices else None,
        )
        if target is not logits:
            logits.copy_(target)
"""
if s.count(old) != 1:
    sys.exit("gpu_model_runner.py changed upstream: CPU structured-output patch not applied; check whether it is still needed")
open(p, "w").write(s.replace(old, new, 1))
PY

docker buildx build --load \
  -f "$SRC/vllm/docker/Dockerfile.cpu" \
  --target vllm-openai \
  --build-arg VLLM_CPU_DISABLE_AVX512="$DISABLE_AVX512" \
  --build-arg MAX_JOBS="$MAX_JOBS" \
  -t "$IMAGE" \
  "$SRC/vllm"

echo "Built $IMAGE"
