"""Tests a running vLLM server's API end to end.

    python3 scripts/smoke_test.py [--base http://localhost:8000]

Checks /health, /v1/models, text inference, image inference, structured
JSON output, concurrent requests, and that invalid requests get a 4xx
answer instead of a crash. Prints one PASS/FAIL line per test and exits
non-zero if any failed. Only the standard library is used.
"""
import argparse
import base64
import concurrent.futures as cf
import json
import os
import sys
import time
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
IMAGE = os.path.join(HERE, "..", "bench", "phone-448.jpg")


def request(method, url, body=None, raw=None, key="", timeout=600):
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    headers = {"Content-Type": "application/json"}
    if key:
        headers["Authorization"] = "Bearer " + key
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            text = r.read().decode()
            return r.status, (json.loads(text) if text.strip().startswith(("{", "[")) else text)
    except urllib.error.HTTPError as e:
        text = e.read().decode()
        try:
            return e.code, json.loads(text)
        except ValueError:
            return e.code, text


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://localhost:8000")
    ap.add_argument("--model", default="Qwen/Qwen2.5-VL-3B-Instruct")
    ap.add_argument("--key", default=os.environ.get("VLLM_API_KEY", ""))
    args = ap.parse_args()
    base, model, key = args.base.rstrip("/"), args.model, args.key
    chat = base + "/v1/chat/completions"
    failed = 0

    def check(name, ok, detail):
        nonlocal failed
        failed += 0 if ok else 1
        print(f"{'PASS' if ok else 'FAIL'}  {name}: {detail}", flush=True)

    def ask(messages, **extra):
        t = time.time()
        code, out = request("POST", chat, {"model": model, "messages": messages, "temperature": 0, "max_tokens": 64, **extra}, key=key)
        return code, out, time.time() - t

    code, _ = request("GET", base + "/health")
    check("GET /health", code == 200, f"HTTP {code}")

    code, out = request("GET", base + "/v1/models", key=key)
    ids = [m["id"] for m in out.get("data", [])] if isinstance(out, dict) else []
    check("GET /v1/models", code == 200 and model in ids, f"HTTP {code}, models {ids}")

    code, out, secs = ask([{"role": "user", "content": "What is the capital of Indonesia? Answer with one word."}])
    text = out["choices"][0]["message"]["content"] if code == 200 else out
    check("text inference", code == 200 and "jakarta" in str(text).lower(), f"HTTP {code} in {secs:.1f}s, answer {text!r}")

    with open(IMAGE, "rb") as f:
        data_url = "data:image/jpeg;base64," + base64.b64encode(f.read()).decode()
    code, out, secs = ask([{"role": "user", "content": [
        {"type": "image_url", "image_url": {"url": data_url}},
        {"type": "text", "text": "What kind of product is shown in this image? Answer in a few words."}]}])
    text = out["choices"][0]["message"]["content"] if code == 200 else out
    usage = out.get("usage", {}) if code == 200 else {}
    check("image inference", code == 200 and any(w in str(text).lower() for w in ("phone", "smartphone", "iphone", "mobile")),
          f"HTTP {code} in {secs:.1f}s, {usage.get('prompt_tokens')} prompt tokens, answer {text!r}")

    schema = {"type": "object", "additionalProperties": False, "required": ["product", "isElectronics"],
              "properties": {"product": {"type": "string"}, "isElectronics": {"type": "boolean"}}}
    code, out, secs = ask([{"role": "user", "content": "Classify the product 'Samsung Galaxy A15 smartphone'."}],
                          response_format={"type": "json_schema", "json_schema": {"name": "c", "schema": schema, "strict": True}})
    try:
        parsed = json.loads(out["choices"][0]["message"]["content"])
        ok = code == 200 and set(parsed) == {"product", "isElectronics"} and parsed["isElectronics"] is True
    except Exception as e:  # any shape problem is a failed test
        parsed, ok = repr(e), False
    check("structured JSON output", ok, f"HTTP {code} in {secs:.1f}s, answer {parsed}")

    questions = ["capital of France", "capital of Japan", "capital of Italy", "capital of Egypt"]
    t = time.time()
    with cf.ThreadPoolExecutor(max_workers=len(questions)) as pool:
        results = list(pool.map(lambda q: ask([{"role": "user", "content": f"What is the {q}? One word."}]), questions))
    wall = time.time() - t
    answers = [r[1]["choices"][0]["message"]["content"].strip() if r[0] == 200 else f"HTTP {r[0]}" for r in results]
    slowest = max(r[2] for r in results)
    check("4 concurrent requests", all(r[0] == 200 for r in results),
          f"all done in {wall:.1f}s (slowest single request {slowest:.1f}s), answers {answers}")

    invalid = [
        ("unknown model", {"model": "no-such-model", "messages": [{"role": "user", "content": "hi"}]}, None, 404),
        ("malformed JSON body", None, b'{"model": ', 400),
        ("missing messages", {"model": model}, None, 400),
        ("max_tokens beyond context", {"model": model, "messages": [{"role": "user", "content": "hi"}], "max_tokens": 10_000_000}, None, 400),
        ("broken image data", {"model": model, "messages": [{"role": "user", "content": [
            {"type": "image_url", "image_url": {"url": "data:image/jpeg;base64,bm90IGFuIGltYWdl"}},
            {"type": "text", "text": "What is this?"}]}]}, None, 400),
    ]
    for name, body, raw, want in invalid:
        code, out = request("POST", chat, body, raw=raw, key=key, timeout=120)
        msg = (out.get("message") or out.get("error", {}).get("message", "")) if isinstance(out, dict) else str(out)
        check(f"invalid request: {name}", code == want, f"HTTP {code} (want {want}): {str(msg)[:120]}")

    code, _ = request("GET", base + "/health")
    check("server still healthy after invalid requests", code == 200, f"HTTP {code}")
    print(f"\n{'all tests passed' if not failed else f'{failed} test(s) failed'}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
