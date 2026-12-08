# vLLM on Google Colab: Setup Guide (Trial)

This guide explains how to run the `Qwen/Qwen2.5-VL-3B-Instruct` model with **vLLM** on a free **Google Colab T4 GPU**, expose it through a **Cloudflare Quick Tunnel**, and point the local **catalog-quality service** at it.

> **This is a temporary trial setup, not production infrastructure.** Colab sessions end, tunnel URLs change, and nothing here has an uptime guarantee. The existing Ollama setup is not changed by anything in this guide.

Each step is marked with where it runs:

- 🟦 **Colab**: a cell in the Colab notebook (lines starting with `!` run as shell commands)
- 🟩 **Local**: a terminal on your own machine, in the `catalog-quality` repository

---

## Contents

1. [Overview](#1-overview)
2. [Google Colab setup](#2-google-colab-setup)
3. [Install vLLM](#3-install-vllm)
4. [Restart and verify the runtime](#4-restart-and-verify-the-runtime)
5. [Start the vLLM server](#5-start-the-vllm-server)
6. [Test the API inside Colab](#6-test-the-api-inside-colab)
7. [Set up the Cloudflare Quick Tunnel](#7-set-up-the-cloudflare-quick-tunnel)
8. [Test the remote API](#8-test-the-remote-api)
9. [Connect the catalog-quality service](#9-connect-the-catalog-quality-service)
10. [Troubleshooting](#10-troubleshooting)
11. [Startup checklist](#11-startup-checklist)
12. [Limitations and security](#12-limitations-and-security)

---

## 1. Overview

### Why Google Colab

The catalog-quality AI checks need a vision-language model. On a laptop CPU one product takes 20–80 seconds. Colab Free gives temporary access to an **NVIDIA Tesla T4 GPU (15 GB)** at no cost, which is enough to run a 3-billion-parameter model quickly. It is a cheap way to try GPU inference before paying for a GPU server.

### Why vLLM

vLLM is an inference server built for GPUs:

- **OpenAI-compatible API** (`/v1/models`, `/v1/chat/completions`), which the service's `vllm` provider already speaks.
- **Continuous batching**: several requests share the GPU at the same time instead of waiting in a queue.
- **PagedAttention**: the model's working memory (KV cache) is allocated in small blocks, so more requests fit in GPU memory.
- **Structured output**: the answer can be forced to match a JSON schema, which the service uses for every product.
- **Image input** for Qwen2.5-VL.

### How the Colab GPU serves the model

1. vLLM downloads the model weights from Hugging Face into the Colab machine (about 7.5 GB).
2. It loads them into GPU memory and reserves the rest of the allowed GPU memory for the KV cache.
3. It listens on `localhost:8000` **inside Colab**.
4. For each request it turns the text and image into tokens, runs them through the model on the GPU, and returns the answer.

### How the local service reaches Colab

A Colab machine has no public address, so your laptop cannot connect to it directly. `cloudflared` runs in Colab and opens an **outgoing** connection to Cloudflare, which gives it a public HTTPS name such as `https://some-random-words.trycloudflare.com`. Requests to that name are forwarded down the connection to vLLM on Colab's port 8000.

```mermaid
flowchart LR
    subgraph Local["🟩 Your machine"]
        P["Postman / eval script"] -->|POST /check| S["catalog-quality service (Go)<br/>image checks · AI judge · Rego rules"]
    end
    subgraph CF["Cloudflare"]
        T["Quick Tunnel<br/>https://….trycloudflare.com"]
    end
    subgraph Colab["🟦 Google Colab (T4 GPU)"]
        C["cloudflared"] --> V["vLLM server<br/>localhost:8000"]
        V --> M["Qwen/Qwen2.5-VL-3B-Instruct<br/>on the GPU"]
    end
    S -->|"HTTPS + Bearer API key<br/>POST /v1/chat/completions"| T
    T --> C
    M -. JSON answer .-> S
```

### What happens to one product

```mermaid
sequenceDiagram
    participant S as catalog-quality (local)
    participant T as Cloudflare Tunnel
    participant V as vLLM (Colab)
    participant G as T4 GPU
    S->>S: image checks, 448 px preview
    S->>T: POST /v1/chat/completions<br/>(prompt + listing text + image + JSON schema)
    T->>V: forward request
    V->>V: check API key, model, size, image
    V->>G: read input (prefill), write answer token by token
    G-->>V: JSON answer (forced to match the schema)
    V-->>T: HTTP 200
    T-->>S: answer
    S->>S: validate JSON → facts → Rego rules decide pass/fail
```

The model never decides pass or fail. Its answer becomes facts, and the service's rules make the decision. An invalid or cut-off answer is reported as "not judged", never as "passed".

---

## 2. Google Colab setup

1. Open <https://colab.research.google.com> and sign in with a Google account.
2. Click **File → New notebook in Drive**.
3. Select the GPU: **Runtime → Change runtime type → Hardware accelerator: T4 GPU → Save**.
4. Click **Connect** (top right) if the notebook is not connected yet.

### Verify the GPU 🟦 Colab

```python
!nvidia-smi
```

The output should contain a line naming **Tesla T4** with about **15360MiB** of memory, and a **CUDA Version** in the header. If the command is not found or no GPU is listed, the runtime has no GPU.

### When a GPU is unavailable

Colab Free gives GPUs only when capacity is available and limits how long and how often each account can use one. If you see "Cannot connect to GPU backend" or no T4 is offered:

- Wait and try again later (often a few hours).
- Disconnect other Colab sessions you have open: **Runtime → Manage sessions**.
- Do not leave an idle GPU session open; it counts against your usage.
- A paid Colab plan or another GPU provider is the only guaranteed option.

---

## 3. Install vLLM

🟦 **Colab**

```bash
!python -m pip install -U uv

!uv pip install --system \
  "vllm==0.34.0" \
  --extra-index-url https://wheels.vllm.ai/0.34.0/cu130 \
  --torch-backend=cu130
```

What each part does:

| Part | Meaning |
|---|---|
| `pip install -U uv` | Installs `uv`, a much faster package installer than pip. |
| `--system` | Installs into Colab's own Python instead of a virtual environment, so `vllm` is on the normal path. |
| `"vllm==0.34.0"` | Pins the exact vLLM version, so every session gets the same build. |
| `--extra-index-url https://wheels.vllm.ai/0.34.0/cu130` | vLLM's own package index for this release, built for CUDA 13.0. |
| `--torch-backend=cu130` | Tells `uv` to pick the PyTorch, TorchAudio and TorchVision builds made for CUDA 13.0. |

### Why CUDA 13.0, and why versions must match

vLLM contains compiled GPU code. That code, PyTorch, TorchAudio and TorchVision must all be built for **the same CUDA version and the same PyTorch version**. If one package is built for a different CUDA or PyTorch, you get errors such as `undefined symbol`, `CUDA error: no kernel image is available`, or `libcudart.so.12: cannot open shared object file`.

vLLM 0.34.0's wheels on that index are built for CUDA 13.0, so the whole set is pinned to `cu130`. The installation can take several minutes.

---

## 4. Restart and verify the runtime

Installing replaces packages that Colab has already loaded (for example PyTorch), so the running Python process still holds the old versions. Restart it:

**Runtime → Restart session** (or **Restart runtime**), then confirm.

Restarting keeps installed packages and files in `/content`. Disconnecting or **deleting** the runtime removes them.

### Verify the versions 🟦 Colab

```python
import torch
import torchaudio
import torchvision
import vllm

print("PyTorch:", torch.__version__, torch.version.cuda)
print("TorchAudio:", torchaudio.__version__)
print("TorchVision:", torchvision.__version__)
print("vLLM:", vllm.__version__)
```

Expected output for the environment this guide was written for:

```text
PyTorch: 2.14.0+cu130 13.0
TorchAudio: 2.11.0+cu130
TorchVision: 0.29.0+cu130
vLLM: 0.34.0
```

The important parts are:

- vLLM is `0.34.0`.
- Every PyTorch package ends in `+cu130`.
- `torch.version.cuda` is `13.0`.

Also check that PyTorch can see the GPU:

```python
print(torch.cuda.is_available(), torch.cuda.get_device_name(0))
# expected: True Tesla T4
```

### Diagnosing a CUDA mismatch

| Symptom | Likely cause | Fix |
|---|---|---|
| A package ends in `+cu126`, `+cu128` or `+cpu` instead of `+cu130` | Colab's preinstalled build was kept | Rerun the install from section 3, then restart the session |
| `undefined symbol` when importing `torchaudio` or `vllm` | TorchAudio or vLLM built for a different PyTorch | Rerun the install so `uv` resolves the whole set together, then restart |
| `torch.cuda.is_available()` is `False` | No GPU attached, or the driver is too old for CUDA 13.0 | Check `nvidia-smi`. The driver must support CUDA 13.0 (shown as "CUDA Version: 13.x" or higher) |
| Imports still show old versions | Session not restarted | Runtime → Restart session |

---

## 5. Start the vLLM server

🟦 **Colab**

```python
import subprocess

log_file = open("/content/vllm.log", "w")

process = subprocess.Popen(
    [
        "vllm", "serve", "Qwen/Qwen2.5-VL-3B-Instruct",
        "--host", "0.0.0.0",
        "--port", "8000",
        "--max-model-len", "4096",
        "--gpu-memory-utilization", "0.90",
        "--api-key", "test-secret-key"
    ],
    stdout=log_file,
    stderr=subprocess.STDOUT,
    start_new_session=True
)

print("vLLM process started:", process.pid)
```

This starts vLLM **in the background**, so the cell finishes at once and the notebook stays usable. All server output goes to `/content/vllm.log`.

| Option | Meaning |
|---|---|
| `Qwen/Qwen2.5-VL-3B-Instruct` | The Hugging Face model to serve. This is also the model name clients must send. |
| `--host 0.0.0.0 --port 8000` | Listen on port 8000 on all interfaces inside Colab. `cloudflared` reaches it at `localhost:8000`. |
| `--max-model-len 4096` | Longest request plus answer, in tokens. The service's request (prompt, listing, image and an answer of up to 1024 tokens) fits in this. Smaller values save GPU memory; larger values allow longer listings. |
| `--gpu-memory-utilization 0.90` | vLLM may use 90% of the T4's 15 GB. After the model weights (about 7.5 GB), the rest becomes KV cache, which decides how many requests can run at once. Lower it (for example `0.80`) if you get out-of-memory errors. |
| `--api-key test-secret-key` | Every request must send `Authorization: Bearer test-secret-key`; requests without it get HTTP 401. **Change this value** to your own secret before exposing the server through a tunnel. |
| `start_new_session=True` | Keeps vLLM running when the cell ends. |

### Model download

On the first start in a session, vLLM downloads the model (about 7.5 GB) from Hugging Face into `~/.cache/huggingface`. This takes a few minutes. A new Colab session starts with an empty disk, so the download happens again.

The T4 does not support bfloat16, so vLLM runs the model in float16. A warning about this in the log is normal.

### Watch the logs 🟦 Colab

```python
!tail -40 /content/vllm.log
```

Run it again every 30–60 seconds. The server is ready when the log shows lines like these (exact wording can vary between vLLM versions):

```text
INFO ... Starting vLLM API server ... on http://0.0.0.0:8000
INFO ... Application startup complete.
```

Before that you will see the download progress, the weights loading, the KV cache size, and CUDA graph capture. If the log ends with a `Traceback` or `Error`, the server stopped; see [Troubleshooting](#10-troubleshooting).

To check that the process is still alive:

```python
print("running" if process.poll() is None else f"stopped with code {process.returncode}")
```

To stop the server:

```python
import os, signal
os.killpg(process.pid, signal.SIGTERM)
```

---

## 6. Test the API inside Colab

🟦 **Colab**

```python
import requests

r = requests.get(
    "http://localhost:8000/v1/models",
    headers={"Authorization": "Bearer test-secret-key"},
    timeout=30,
)
print(r.status_code)
print(r.json())
```

Expected: status **200** and a model list containing `Qwen/Qwen2.5-VL-3B-Instruct`. This is the response captured during the trial on 2026-11-25 (shortened):

```json
{"object": "list",
 "data": [{"id": "Qwen/Qwen2.5-VL-3B-Instruct", "object": "model",
           "owned_by": "vllm", "max_model_len": 4096, ...}]}
```

| Result | Meaning |
|---|---|
| `200` with the model listed | Server ready |
| `401` | Wrong or missing API key |
| `ConnectionError` / connection refused | Server not started yet or crashed; check `/content/vllm.log` |

---

## 7. Set up the Cloudflare Quick Tunnel

### What it does and why it is needed

vLLM listens on `localhost:8000` **inside Colab**. That address only means "this Colab machine"; your laptop cannot reach it, and Colab does not accept incoming connections from the internet.

`cloudflared` solves this:

1. It connects **out** from Colab to Cloudflare.
2. Cloudflare gives it a random public HTTPS address under `trycloudflare.com`.
3. Requests to that address are sent through the connection to `http://localhost:8000` in Colab.

A **Quick Tunnel** needs no Cloudflare account, which suits a trial.

### Download and start 🟦 Colab

```bash
!wget -q https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-amd64 -O cloudflared

!chmod +x cloudflared

!./cloudflared tunnel --url http://localhost:8000
```

The last command keeps running and the cell does not finish. **That is expected: the tunnel works only while this command runs.** Do not stop the cell.

Look in its output for a box like this, which holds the URL:

```text
INF +--------------------------------------------------------------------------------------------+
INF |  Your quick Tunnel has been created! Visit it at (it may take some time to be reachable):  |
INF |  https://some-random-words.trycloudflare.com                                               |
INF +--------------------------------------------------------------------------------------------+
```

Copy the `https://….trycloudflare.com` address. It can take 10–30 seconds before it starts answering.

**Optional: run the tunnel in the background.** A running cell blocks the notebook from running other cells, so you may prefer this instead of the last command above:

```python
import subprocess, re, time

tunnel_log = open("/content/cloudflared.log", "w")
tunnel = subprocess.Popen(
    ["./cloudflared", "tunnel", "--url", "http://localhost:8000"],
    stdout=tunnel_log, stderr=subprocess.STDOUT, start_new_session=True,
)
for _ in range(30):
    time.sleep(2)
    found = re.findall(r"https://[a-z0-9-]+\.trycloudflare\.com", open("/content/cloudflared.log").read())
    if found:
        print("Tunnel URL:", found[0])
        break
else:
    print("No URL yet; check /content/cloudflared.log")
```

### Important

- **The URL changes every time a tunnel is started**: after a Colab restart, a new session, or restarting `cloudflared`. Update the service configuration each time.
- **The tunnel must stay running** for the whole time you use the server.
- Do not commit tunnel URLs to Git; they are temporary and point at your server.

---

## 8. Test the remote API

This test can run 🟦 in Colab or 🟩 on your own machine. Running it locally proves the full path works.

```python
import requests

BASE_URL = "https://YOUR-TUNNEL-URL"      # the URL from section 7, no trailing slash
API_KEY = "test-secret-key"               # the value given to --api-key

r = requests.get(
    f"{BASE_URL}/v1/models",
    headers={"Authorization": f"Bearer {API_KEY}"},
    timeout=30,
)
print(r.status_code)
print(r.text[:500])
```

The same check with `curl` 🟩 Local:

```bash
curl -H "Authorization: Bearer test-secret-key" https://YOUR-TUNNEL-URL/v1/models
```

Expected: **HTTP 200** and the model list, as in section 6.

| Result | Meaning |
|---|---|
| `200` | Tunnel and server both work |
| `401 Unauthorized` | API key is wrong or missing |
| `502 Bad Gateway` / `530` | The tunnel is up but vLLM on port 8000 is not answering (not started, still loading, or crashed) |
| `404` on the whole host, DNS error, connection error | Tunnel URL is old or the tunnel stopped |
| Timeout | Tunnel still starting; wait 30 s and retry |

### Full API test 🟩 Local

The repository has a standard-library smoke test that checks health, the model list, text and image inference, JSON output, 4 concurrent requests, and that invalid requests are rejected:

```bash
python3 deployment/vllm/scripts/smoke_test.py \
  --base https://YOUR-TUNNEL-URL \
  --key test-secret-key
```

During the trial on 2026-11-25 against the Colab T4, all 13 tests passed. Text answers took about 1.9 s and image answers about 1.0 s.

---

## 9. Connect the catalog-quality service

### Why not `localhost`

`http://localhost:8000` on your machine points at **your machine**, not at Colab. The only way in from outside is the tunnel URL, so `VLLM_BASE_URL` must be the tunnel URL plus `/v1`.

### Configuration

The service selects its AI provider with **`JUDGE_PROVIDER`**. It does **not** read `AI_PROVIDER`. AI checks only run when **`JUDGE_ENABLED=true`** (the program's default is `false`; the root `docker-compose.yml` sets it to `true`).

```env
JUDGE_ENABLED=true
JUDGE_PROVIDER=vllm
VLLM_BASE_URL=https://YOUR-TUNNEL-URL/v1
VLLM_API_KEY=test-secret-key
VLLM_MODEL=Qwen/Qwen2.5-VL-3B-Instruct
```

| Variable | Meaning |
|---|---|
| `JUDGE_ENABLED` | Turns the AI checks on. |
| `JUDGE_PROVIDER` | `ollama` (default), `vllm` or `anthropic`. An unknown value stops the service at startup; it never silently falls back. |
| `VLLM_BASE_URL` | Tunnel URL **with `/v1`** at the end. |
| `VLLM_API_KEY` | Same value as `--api-key` in section 5. |
| `VLLM_MODEL` | Must match the `id` returned by `/v1/models`. |

Optional settings that matter over a tunnel:

| Variable | Default | Advice |
|---|---|---|
| `JUDGE_TIMEOUT_SECONDS` | `180` | Keep it below about 100. Cloudflare Quick Tunnels cut off requests that take longer than about 100 s, and on a T4 one product takes about 5 s. |
| `JUDGE_CONCURRENCY` | `4` for vllm | Products sent at once; vLLM batches them on the GPU. |
| `VLLM_MAX_TOKENS` | `1024` | Longest answer. Must fit within `--max-model-len` together with the request. |

### Run the service against vLLM 🟩 Local

**Option A: run the program directly (recommended for the trial).** This leaves the Docker setup and Ollama untouched. Port 8089 is used so it does not clash with the Docker service on 8088.

```bash
PORT=8089 \
JUDGE_ENABLED=true \
JUDGE_PROVIDER=vllm \
VLLM_BASE_URL=https://YOUR-TUNNEL-URL/v1 \
VLLM_API_KEY=test-secret-key \
VLLM_MODEL=Qwen/Qwen2.5-VL-3B-Instruct \
JUDGE_TIMEOUT_SECONDS=90 \
JUDGE_CONCURRENCY=4 \
go run ./cmd/catalog-quality
```

**Option B: Docker Compose.** The root `docker-compose.yml` passes `JUDGE_PROVIDER`, `VLLM_BASE_URL`, `VLLM_MODEL` and `VLLM_API_KEY` through from your shell. It does not pass `JUDGE_TIMEOUT_SECONDS` or `JUDGE_CONCURRENCY`, so the defaults (180 s, 4) apply.

```bash
JUDGE_PROVIDER=vllm \
VLLM_BASE_URL=https://YOUR-TUNNEL-URL/v1 \
VLLM_API_KEY=test-secret-key \
docker-compose up -d catalog-quality
```

### Check that it connected

Within a few seconds of startup the service logs one of these:

- `vllm ready`: it reached Colab and the model is served.
- `vllm not ready: AI checks will fail until this is fixed`: the URL, key or model name is wrong, or Colab is down. The service keeps running, and products are reported as "not judged".

Check the service itself (use port 8088 for Option B):

```bash
curl http://localhost:8089/healthz
```

### Run a catalog-quality test 🟩 Local

- **Postman:** import `postman/catalog-quality.postman_collection.json` and set the collection variable `baseUrl` to `http://localhost:8089`. The requests that exercise the AI checks are folder 01, folder 04, 6c, 7b, folder 09 and folder 11 (with CODE_CHECK_PROVIDER=judge).
- **Code-detection accuracy evaluation (208 cases):**

  ```bash
  python3 -I eval/codecheck/run_eval.py eval/codecheck/cases.json \
    eval/codecheck/results-vllm-colab.jsonl eval/codecheck/report-vllm-colab.md \
    --url http://localhost:8089 --parallel 4 \
    --model "Qwen/Qwen2.5-VL-3B-Instruct via vLLM 0.34.0 on Colab T4"
  ```

  Results are appended as they arrive, so a stopped run continues where it left off. Delete the results file to start over.

In each report, a judged product shows the model as `vllm/Qwen/Qwen2.5-VL-3B-Instruct`.

### Switch between Ollama and vLLM

No code changes are needed; only the environment changes, followed by a restart of the service.

| To use | Set |
|---|---|
| Ollama (default) | `JUDGE_PROVIDER=ollama`, or leave it unset. Uses `OLLAMA_URL` and `JUDGE_MODEL`. |
| vLLM on Colab | `JUDGE_PROVIDER=vllm` plus the `VLLM_*` variables above |

With Option A, running the Docker service on 8088 (Ollama) and the direct program on 8089 (vLLM) side by side lets you compare both providers on the same request.

---

## 10. Troubleshooting

| Problem | What you see | What to do |
|---|---|---|
| **Colab GPU unavailable** | "Cannot connect to GPU backend", or `nvidia-smi` not found | Check Runtime → Change runtime type is T4 GPU. If none is offered, close other sessions (Runtime → Manage sessions) and try again later. See section 2. |
| **`vllm: command not found`** | `FileNotFoundError: 'vllm'` from `Popen` | The install failed or went into a different environment. Rerun section 3 (with `--system`), restart the session, and check with `!which vllm`. |
| **PyTorch / TorchAudio CUDA mismatch** | `undefined symbol`, `+cu126` or `+cpu` versions, `libcudart.so.*` errors | Rerun the section 3 install so all packages resolve together for `cu130`, restart the session, and rerun the section 4 check. |
| **vLLM server startup failure** | `process.poll()` returns a code; `Traceback` in `/content/vllm.log` | Read the last 80 lines: `!tail -80 /content/vllm.log`. The cause is usually one of the rows below. Fix it, then rerun section 5. |
| **CUDA out of memory** | `CUDA out of memory` or "No available memory for the cache blocks" | Stop any other GPU use in the notebook, restart the session, then start with `--gpu-memory-utilization 0.80` and/or `--max-model-len 3072`. Also add `"--max-num-seqs", "8"` to lower concurrency. |
| **Model download failure** | `HTTPError`, `ConnectionError` or `429` from `huggingface.co` in the log | Retry after a minute. Check disk space with `!df -h /content`. If Hugging Face rate-limits anonymous downloads, add a token: `import os; os.environ["HF_TOKEN"] = "hf_..."` before starting vLLM. Never save the token in the notebook you share. |
| **Cloudflare tunnel not connecting** | No `trycloudflare.com` URL appears, or `failed to connect` | Rerun the download; check `!./cloudflared --version`. Wait 30 s; quick tunnels sometimes take a moment. Restart `cloudflared` to get a new URL. |
| **HTTP 401 Unauthorized** | `{"error": "Unauthorized"}` | The `Authorization: Bearer …` value does not match `--api-key`. Check `VLLM_API_KEY` on your machine. |
| **HTTP 502 Bad Gateway** (or 530) | Returned by Cloudflare | The tunnel works but vLLM is not answering on port 8000. Check `process.poll()` and `/content/vllm.log`; wait if the model is still loading. |
| **Tunnel URL unavailable or expired** | DNS error, `404`, or a Cloudflare error page for the whole host | The tunnel stopped or was restarted, or the session ended. Start a new tunnel (section 7), copy the new URL, update `VLLM_BASE_URL`, and restart the service. |
| **HTTP 524 / request cut off** | A request fails after about 100 s | Quick Tunnels limit how long one request may take. Keep `JUDGE_TIMEOUT_SECONDS` below 100; check that the server is not overloaded. |
| **Colab runtime disconnected** | "Runtime disconnected" banner; the tunnel and server are gone | Reconnect. If the runtime was reset, packages and the downloaded model are lost: repeat from section 3. The service on your machine reports products as "not judged" until it is pointed at a new tunnel URL. |
| **Service logs `vllm not ready`** | At service startup | Run the section 8 test from your machine with the same URL and key. Check that `VLLM_BASE_URL` ends with `/v1` and that `VLLM_MODEL` matches `/v1/models`. |
| **Products "not judged": answer cut off at max_tokens** | In the service log | The model looped until the answer limit. It happens occasionally on unusual listings; the product is left out rather than guessed. No action is needed unless it is frequent. |

---

## 11. Startup checklist

Follow this each time you start a new trial session.

🟦 **Colab**

- [ ] Open Colab and the vLLM notebook.
- [ ] Select **T4 GPU** (Runtime → Change runtime type).
- [ ] Verify the GPU with `!nvidia-smi` (Tesla T4 listed).
- [ ] Install vLLM if required (section 3; needed in every new runtime).
- [ ] Restart the session if you installed packages.
- [ ] Verify package versions (section 4: vLLM 0.34.0, `+cu130`, CUDA available).
- [ ] Start vLLM (section 5).
- [ ] Check the logs until "Application startup complete." appears.
- [ ] Test the local API: `/v1/models` returns 200 (section 6).
- [ ] Start the Cloudflare Tunnel (section 7).
- [ ] Copy the new `https://….trycloudflare.com` URL.

🟩 **Local**

- [ ] Test the remote API: `/v1/models` through the tunnel returns 200 (section 8).
- [ ] Update `VLLM_BASE_URL` (and `VLLM_API_KEY` if changed) in your shell, not in committed files.
- [ ] Start the service and look for `vllm ready` in its log.
- [ ] Run a catalog-quality test (Postman or the eval, section 9).

---

## 12. Limitations and security

### Limitations

- **GPU availability is not guaranteed.** Colab Free hands out GPUs when capacity allows and limits usage per account.
- **Sessions are temporary.** Idle sessions disconnect after a while, and every session has a maximum lifetime. When it ends, the server, the tunnel, the installed packages and the downloaded model are gone.
- **No uptime guarantee.** The service on your machine must be expected to lose its AI provider at any time; it reports affected products as "not judged".
- **Downloads repeat.** Each new session downloads the packages and the 7.5 GB model again, which adds several minutes to startup.
- **Quick Tunnels are for experiments.** They have no uptime guarantee, a random URL that changes, and a limit of about 100 s per request. Production use needs a fixed GPU server with a stable address.

### Security

- **Never commit API keys, Hugging Face tokens or tunnel URLs to Git.** Pass them as environment variables in your shell. Do not write them into `docker-compose.yml`, `.env` files that are tracked, or shared notebooks.
- **Keep the API key enabled.** The tunnel URL is public; anyone who finds it can send requests. Without `--api-key` they could use your GPU freely. Replace `test-secret-key` with a long random value, for example from `python3 -c "import secrets; print(secrets.token_urlsafe(32))"`.
- **Do not send sensitive catalog data** to this trial endpoint. Requests pass through Cloudflare and Google machines you do not control. Use test or public catalog data only.
- **Stop the server and tunnel when you are done** (stop the cells, or Runtime → Disconnect and delete runtime), so the public URL stops working.
