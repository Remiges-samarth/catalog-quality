"""Benchmarks Ollama and vLLM on the catalog-quality judge request.

Both servers get the same input: the judge's system prompt and answer
schema (judge-request.json), one product listing, and optionally its
448 px image. Ollama is called through its native /api/chat, as the
service's ollama provider does; vLLM through /v1/chat/completions, as the
vllm provider does. Both with temperature 0 and seed 1.

    python3 bench/benchmark.py --server ollama --out results-ollama.json
    python3 bench/benchmark.py --server vllm   --out results-vllm.json
    python3 bench/benchmark.py --report results-ollama.json results-vllm.json

Each scenario runs `n` requests with `c` in flight at once and records
per-request latency and tokens, plus CPU and memory of the server's
container sampled with `docker stats` while it runs. Only the standard
library is used.
"""
import argparse
import base64
import concurrent.futures as cf
import json
import os
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))

SCENARIOS = [
    # name, with image, concurrency, requests
    ("text, 1 at a time", False, 1, 4),
    ("text + image, 1 at a time", True, 1, 4),
    ("text + image, 4 at once", True, 4, 8),
]


def listing_text(p, with_image):
    head = "" if with_image else "No image is attached to this listing.\n"
    return (head + "<listing>\n"
            f"<name>{p['name']}</name>\n"
            f"<description>{p['description']}</description>\n"
            f"<specifications>{p['specifications']}</specifications>\n"
            "</listing>\n\nAnswer with the JSON object only.")


def post(url, body, timeout, headers=None):
    req = urllib.request.Request(url, data=json.dumps(body).encode(), headers={"Content-Type": "application/json", **(headers or {})})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        return json.load(resp)


def ollama_call(args, fx, p, with_image):
    msg = {"role": "user", "content": listing_text(p, with_image)}
    if with_image:
        msg["images"] = [b64(p["image"])]
    body = {"model": args.ollama_model, "stream": False, "format": fx["schema"],
            "options": {"temperature": 0, "seed": 1},
            "messages": [{"role": "system", "content": fx["system"]}, msg]}
    out = post(args.ollama_url.rstrip("/") + "/api/chat", body, args.timeout)
    return out["message"]["content"], out.get("prompt_eval_count", 0), out.get("eval_count", 0)


def vllm_call(args, fx, p, with_image):
    parts = []
    if with_image:
        parts.append({"type": "image_url", "image_url": {"url": "data:image/jpeg;base64," + b64(p["image"])}})
    parts.append({"type": "text", "text": listing_text(p, with_image)})
    body = {"model": args.vllm_model, "temperature": 0, "seed": 1, "max_tokens": 1024,
            "response_format": {"type": "json_schema", "json_schema": {"name": "verdict", "schema": fx["schema"], "strict": True}},
            "messages": [{"role": "system", "content": fx["system"]}, {"role": "user", "content": parts}]}
    headers = {"Authorization": "Bearer " + args.vllm_api_key} if args.vllm_api_key else {}
    out = post(args.vllm_url.rstrip("/") + "/chat/completions", body, args.timeout, headers)
    u = out.get("usage", {})
    return out["choices"][0]["message"]["content"], u.get("prompt_tokens", 0), u.get("completion_tokens", 0)


_b64 = {}


def b64(name):
    if name not in _b64:
        with open(os.path.join(HERE, name), "rb") as f:
            _b64[name] = base64.b64encode(f.read()).decode()
    return _b64[name]


class Sampler(threading.Thread):
    """Samples one container's CPU % and memory with docker stats."""

    def __init__(self, container):
        super().__init__(daemon=True)
        self.container, self.cpu, self.mem_mib, self.stop = container, [], [], threading.Event()

    def run(self):
        while not self.stop.is_set():
            try:
                out = subprocess.run(["docker", "stats", "--no-stream", "--format", "{{.CPUPerc}} {{.MemUsage}}", self.container],
                                     capture_output=True, text=True, timeout=20).stdout.split()
                self.cpu.append(float(out[0].rstrip("%")))
                self.mem_mib.append(to_mib(out[1]))
            except Exception:
                pass
            self.stop.wait(1)


def to_mib(s):
    units = {"KiB": 1 / 1024, "MiB": 1, "GiB": 1024, "kB": 1 / 1024, "MB": 1, "GB": 1024, "B": 1 / 1048576}
    for u in sorted(units, key=len, reverse=True):
        if s.endswith(u):
            return float(s[: -len(u)]) * units[u]
    return float(s)


def pct(values, q):
    v = sorted(values)
    if not v:
        return None
    k = (len(v) - 1) * q
    lo, hi = int(k), min(int(k) + 1, len(v) - 1)
    return v[lo] + (v[hi] - v[lo]) * (k - lo)


def run(args):
    with open(os.path.join(HERE, "judge-request.json")) as f:
        fx = json.load(f)
    call = ollama_call if args.server == "ollama" else vllm_call
    container = args.container or args.server
    products = fx["products"]

    # Warm-up: loads the model, so load time is not counted as latency.
    print(f"[{args.server}] warm-up...", flush=True)
    t = time.time()
    call(args, fx, products[0], True)
    print(f"[{args.server}] warm-up done in {time.time() - t:.1f}s", flush=True)

    results = {"server": args.server, "model": args.ollama_model if args.server == "ollama" else args.vllm_model,
               "host": host_info(), "scenarios": []}
    for name, with_image, c, n in SCENARIOS:
        sampler = Sampler(container)
        sampler.start()
        reqs = []

        def one(i):
            p = products[i % len(products)]
            t0 = time.time()
            try:
                text, pin, pout = call(args, fx, p, with_image)
                json.loads(text)
                return {"ok": True, "seconds": time.time() - t0, "prompt_tokens": pin, "output_tokens": pout}
            except Exception as e:  # recorded, not raised: a failed request is a result too
                detail = e.read().decode()[:200] if isinstance(e, urllib.error.HTTPError) else str(e)[:200]
                return {"ok": False, "seconds": time.time() - t0, "error": detail}

        start = time.time()
        with cf.ThreadPoolExecutor(max_workers=c) as pool:
            reqs = list(pool.map(one, range(n)))
        wall = time.time() - start
        sampler.stop.set()
        sampler.join()
        ok = [r for r in reqs if r["ok"]]
        lat = [r["seconds"] for r in ok]
        out_tokens = sum(r["output_tokens"] for r in ok)
        s = {
            "scenario": name, "image": with_image, "concurrency": c, "requests": n, "ok": len(ok),
            "errors": [r["error"] for r in reqs if not r["ok"]],
            "wall_seconds": round(wall, 1),
            "latency_avg": round(statistics.mean(lat), 1) if lat else None,
            "latency_p50": round(pct(lat, 0.5), 1) if lat else None,
            "latency_p95": round(pct(lat, 0.95), 1) if lat else None,
            "requests_per_second": round(len(ok) / wall, 4),
            "requests_per_minute": round(60 * len(ok) / wall, 2),
            "prompt_tokens_avg": round(statistics.mean(r["prompt_tokens"] for r in ok)) if ok else None,
            "output_tokens_avg": round(out_tokens / len(ok)) if ok else None,
            "output_tokens_per_second": round(out_tokens / wall, 2),
            "cpu_percent_avg": round(statistics.mean(sampler.cpu), 0) if sampler.cpu else None,
            "cpu_percent_max": round(max(sampler.cpu), 0) if sampler.cpu else None,
            "mem_mib_max": round(max(sampler.mem_mib)) if sampler.mem_mib else None,
        }
        results["scenarios"].append(s)
        print(f"[{args.server}] {name}: {len(ok)}/{n} ok, avg {s['latency_avg']}s, p95 {s['latency_p95']}s, "
              f"{s['requests_per_minute']} req/min, {s['output_tokens_per_second']} tok/s, "
              f"CPU avg {s['cpu_percent_avg']}%, mem max {s['mem_mib_max']} MiB", flush=True)
    with open(args.out, "w") as f:
        json.dump(results, f, indent=2)
    print(f"wrote {args.out}")


def host_info():
    info = {"cpus": os.cpu_count()}
    try:
        with open("/proc/cpuinfo") as f:
            info["cpu"] = next(l.split(":", 1)[1].strip() for l in f if l.startswith("model name"))
        with open("/proc/meminfo") as f:
            info["ram_gib"] = round(int(f.readline().split()[1]) / 1048576, 1)
    except Exception:
        pass
    try:
        gpu = subprocess.run(["nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader"],
                             capture_output=True, text=True, timeout=10).stdout.strip()
        info["gpu"] = gpu or "none"
    except Exception:
        info["gpu"] = "none (nvidia-smi not found)"
    return info


def report(paths):
    runs = [json.load(open(p)) for p in paths]
    h = runs[0]["host"]
    print(f"Host: {h.get('cpu')}, {h.get('cpus')} threads, {h.get('ram_gib')} GiB RAM, GPU: {h.get('gpu')}\n")
    print("| Scenario | Server | OK | Avg latency (s) | P95 latency (s) | Req/min | Output tok/s | Prompt tok | Output tok | CPU avg / max % | Mem max (MiB) |")
    print("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
    for i, (name, *_rest) in enumerate(SCENARIOS):
        for r in runs:
            s = r["scenarios"][i]
            print(f"| {name} | {r['server']} | {s['ok']}/{s['requests']} | {s['latency_avg']} | {s['latency_p95']} | "
                  f"{s['requests_per_minute']} | {s['output_tokens_per_second']} | {s['prompt_tokens_avg']} | {s['output_tokens_avg']} | "
                  f"{s['cpu_percent_avg']} / {s['cpu_percent_max']} | {s['mem_mib_max']} |")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--server", choices=["ollama", "vllm"])
    ap.add_argument("--out")
    ap.add_argument("--report", nargs="+", metavar="RESULTS_JSON")
    ap.add_argument("--container", help="container to sample (default: the server name)")
    ap.add_argument("--ollama-url", default="http://localhost:11434")
    ap.add_argument("--ollama-model", default="qwen2.5vl:3b")
    ap.add_argument("--vllm-url", default="http://localhost:8000/v1")
    ap.add_argument("--vllm-model", default="Qwen/Qwen2.5-VL-3B-Instruct")
    ap.add_argument("--vllm-api-key", default=os.environ.get("VLLM_API_KEY", ""))
    ap.add_argument("--timeout", type=float, default=900)
    args = ap.parse_args()
    if args.report:
        report(args.report)
    elif args.server and args.out:
        run(args)
    else:
        ap.error("give --server and --out, or --report")


if __name__ == "__main__":
    sys.exit(main())
