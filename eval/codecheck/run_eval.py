"""Measures how accurately the service detects code and scripts in product text.

Each case in cases.json is sent to the running service alone, as a
one-product catalog in the published format: POST /check. Nothing in the
service is bypassed: the same enrichment, prompt, model and Rego rule
produce the answer that production would.

The prediction is read from the report:
  TEXT_CODE_OR_SCRIPT finding  -> its detail "<CLASS> (<type>, severity <S>): <reason>"
  no finding, check was run    -> NORMAL
  check in notRun / error      -> not judged (left out of the scores)

Results are appended to the results file one line per case as they arrive,
so a stopped run continues where it left off when started again.

Usage:
  python3 -I eval/codecheck/run_eval.py eval/codecheck/cases.json \\
      eval/codecheck/results.jsonl eval/codecheck/report.md
  options: --url http://localhost:8088  --limit 10  --report-only
           --model "qwen2.5vl:3b via Ollama"
"""
import argparse
import json
import os
import re
import threading
import time
import urllib.error
import urllib.request
from concurrent.futures import ThreadPoolExecutor

CODE = "TEXT_CODE_OR_SCRIPT"
SYMBOLS = "TEXT_EXCESSIVE_SPECIAL_CHARACTERS"
CLASSES = ["NORMAL", "CODE_OR_SCRIPT", "OBFUSCATED_CODE", "SUSPICIOUS"]
DETAIL = re.compile(r"^(CODE_OR_SCRIPT|OBFUSCATED_CODE|SUSPICIOUS) \((.*?), severity (\w+)\): (.*)$", re.S)
BPP = "eval.local"
ATTRS = {
    "@type": "ion:IONTradeResource",
    "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeResource/v1/context.jsonld",
    "availability": {"status": "IN_STOCK"},
}


def envelope(case):
    rid = case["id"]
    cid = f"{BPP}/cat-codecheck-{rid}"
    res = {
        "id": rid,
        "descriptor": {"name": case["name"], "shortDesc": case["shortDesc"], "longDesc": case["longDesc"]},
        "resourceAttributes": ATTRS,
        "provider": {"id": "provider-eval-shop", "descriptor": {"name": "Eval Shop"}},
    }
    return {
        "catalogId": cid, "version": 1,
        "catalog": {
            "id": cid, "bppId": BPP, "bppUri": "http://eval.local/bpp/receiver", "isActive": True,
            "descriptor": {"name": "Code detection evaluation"},
            "provider": res["provider"], "resources": [res],
            "offers": [{"id": "offer-" + rid, "descriptor": {"name": "offer"}, "resourceIds": [rid]}],
        },
    }


def check(url, case):
    body = json.dumps(envelope(case)).encode()
    req = urllib.request.Request(url + "/check", data=body, method="POST", headers={
        "Content-Type": "application/json", "X-Request-ID": "eval-" + case["id"]})
    start = time.time()
    try:
        with urllib.request.urlopen(req, timeout=900) as r:
            report = json.load(r)
    except urllib.error.HTTPError as e:
        return {"error": f"HTTP {e.code}: {e.read()[:300].decode(errors='replace')}", "seconds": round(time.time() - start, 1)}
    except Exception as e:  # noqa: BLE001 - recorded and reported
        return {"error": str(e), "seconds": round(time.time() - start, 1)}
    item = next((i for i in report.get("items", []) if i.get("itemId") == case["id"]), {})
    findings = [f for f in report.get("findings", []) if f.get("itemId") == case["id"]]
    return {
        "seconds": round(time.time() - start, 1),
        "codes": sorted({f["code"] for f in findings}),
        "notRun": sorted(item.get("notRun", [])),
        "detail": next((f.get("detail", "") for f in findings if f["code"] == CODE), ""),
    }


def predicted(result):
    """(class, detected type, severity, reason), or None when not judged."""
    if "error" in result or CODE in result["notRun"]:
        return None
    if CODE not in result["codes"]:
        return ("NORMAL", "None", "LOW", "")
    m = DETAIL.match(result["detail"])
    if not m:
        return ("UNPARSED", "", "", result["detail"])
    return m.groups()


def load_results(path):
    done = {}
    if os.path.exists(path):
        with open(path) as f:
            for line in f:
                if line.strip():
                    r = json.loads(line)
                    done[r["id"]] = r
    return done


def pct(a, b):
    return f"{100 * a / b:.1f}%" if b else "-"


def ratio(a, b):
    return a / b if b else 0.0


def esc(s, n=90):
    s = " ".join(str(s).split())
    s = s if len(s) <= n else s[:n] + "…"
    return s.replace("|", "\\|").replace("<", "&lt;").replace(">", "&gt;")


def binary(pairs):
    """pairs: (expected flagged, predicted flagged). Positive = should be flagged."""
    tp = sum(e and p for e, p in pairs)
    fp = sum((not e) and p for e, p in pairs)
    fn = sum(e and not p for e, p in pairs)
    tn = sum((not e) and not p for e, p in pairs)
    prec, rec = ratio(tp, tp + fp), ratio(tp, tp + fn)
    f1 = ratio(2 * prec * rec, prec + rec)
    return {"tp": tp, "fp": fp, "fn": fn, "tn": tn, "n": len(pairs),
            "acc": ratio(tp + tn, len(pairs)), "prec": prec, "rec": rec, "f1": f1, "fpr": ratio(fp, fp + tn)}


def write_report(cases, results, path, model):
    rows = []  # (case, result, predicted tuple)
    not_judged = []
    for c in cases:
        r = results.get(c["id"])
        if r is None:
            continue
        p = predicted(r)
        if p is None:
            not_judged.append((c, r))
        else:
            rows.append((c, r, p))
    run = len(rows) + len(not_judged)
    secs = [r["seconds"] for _, r, _ in rows]
    all_secs = secs + [r["seconds"] for _, r in not_judged]
    n = len(rows)

    # 4-class
    labels = CLASSES + (["UNPARSED"] if any(p[0] == "UNPARSED" for _, _, p in rows) else [])
    cm = {e: {g: 0 for g in labels} for e in CLASSES}
    for c, _, p in rows:
        cm[c["expected"]][p[0]] += 1
    correct = sum(cm[k][k] for k in CLASSES)
    per_class = {}
    for k in CLASSES:
        tp = cm[k][k]
        fp = sum(cm[e][k] for e in CLASSES if e != k)
        fn = sum(cm[k][g] for g in labels if g != k)
        prec, rec = ratio(tp, tp + fp), ratio(tp, tp + fn)
        per_class[k] = {"support": tp + fn, "prec": prec, "rec": rec, "f1": ratio(2 * prec * rec, prec + rec)}
    macro_f1 = sum(v["f1"] for v in per_class.values()) / len(CLASSES)

    # Binary: should the listing be flagged at all?
    model_bin = binary([(c["expected"] != "NORMAL", p[0] != "NORMAL") for c, _, p in rows])
    rule_bin = binary([(c["expected"] != "NORMAL", SYMBOLS in r["codes"]) for c, r, _ in rows])

    L = [
        "# Code and script detection: accuracy of the existing AI judge",
        "",
        f"Model: `{model}`, called through the running service (`POST /check`) with its unchanged prompt, "
        f"answer schema and `{CODE}` rule.",
        "",
        f"Cases in dataset: {len(cases)}. Run: {run}. Judged: {n}. Not judged (error, timeout, model declined): {len(not_judged)}. "
        f"Time per product: average {ratio(sum(secs), len(secs)):.1f} s when answered; "
        f"whole run {sum(all_secs) / 60:.0f} min including timeouts.",
        "",
        "## Headline",
        "",
        "| Measure | Value |",
        "| --- | --- |",
        f"| **4-class accuracy** (exact classification) | **{pct(correct, n)}** ({correct}/{n}) |",
        f"| Macro F1 (4 classes, unweighted) | {macro_f1:.3f} |",
        f"| **Detection accuracy** (flag vs don't flag) | **{pct(model_bin['tp'] + model_bin['tn'], n)}** |",
        f"| Detection recall (code/script listings flagged) | {pct(model_bin['tp'], model_bin['tp'] + model_bin['fn'])} ({model_bin['tp']}/{model_bin['tp'] + model_bin['fn']}) |",
        f"| Detection precision (flags that were real) | {pct(model_bin['tp'], model_bin['tp'] + model_bin['fp'])} ({model_bin['tp']}/{model_bin['tp'] + model_bin['fp']}) |",
        f"| Detection F1 | {model_bin['f1']:.3f} |",
        f"| False-alarm rate on normal listings | {pct(model_bin['fp'], model_bin['fp'] + model_bin['tn'])} ({model_bin['fp']}/{model_bin['fp'] + model_bin['tn']}) |",
        "",
        "*4-class accuracy* asks for the exact category. *Detection* asks only whether the listing gets flagged "
        "(any class other than NORMAL), which is what the service's finding does; SUSPICIOUS counts as a flag.",
        "",
        "## Confusion matrix (4 classes)",
        "",
        "Rows: expected (ground truth). Columns: what the model answered.",
        "",
        "| Expected \\ Predicted | " + " | ".join(labels) + " | Total |",
        "| --- | " + " | ".join("---" for _ in labels) + " | --- |",
    ]
    for e in CLASSES:
        cells = [f"**{cm[e][g]}**" if g == e else str(cm[e][g]) for g in labels]
        L.append(f"| **{e}** | " + " | ".join(cells) + f" | {sum(cm[e].values())} |")
    L += ["", "## Per class", "", "| Class | Cases | Precision | Recall | F1 |", "| --- | --- | --- | --- | --- |"]
    for k, v in per_class.items():
        L.append(f"| {k} | {v['support']} | {v['prec']:.3f} | {v['rec']:.3f} | {v['f1']:.3f} |")

    L += ["", "## Detection (flag vs don't flag)", "",
          "| | Predicted: flagged | Predicted: not flagged |", "| --- | --- | --- |",
          f"| **Expected: code / script / suspicious** | {model_bin['tp']} caught (TP) | {model_bin['fn']} missed (FN) |",
          f"| **Expected: normal** | {model_bin['fp']} false alarm (FP) | {model_bin['tn']} correct (TN) |",
          "",
          "For comparison, the existing rule-only special-character check "
          f"(`{SYMBOLS}`, no AI) used as a code detector on the same cases: accuracy {pct(rule_bin['tp'] + rule_bin['tn'], rule_bin['n'])}, "
          f"recall {pct(rule_bin['tp'], rule_bin['tp'] + rule_bin['fn'])}, precision {pct(rule_bin['tp'], rule_bin['tp'] + rule_bin['fp'])}, "
          f"false alarms on normal listings {rule_bin['fp']}/{rule_bin['fp'] + rule_bin['tn']}.",
          "", "## By category", "",
          "| Category | Expected | Cases | Exact class right | Flag decision right | What the model answered |",
          "| --- | --- | --- | --- | --- | --- |"]
    cats = []
    for c in cases:
        if c["category"] not in cats:
            cats.append(c["category"])
    for cat in cats:
        sub = [(c, p) for c, _, p in rows if c["category"] == cat]
        if not sub:
            continue
        exp = sub[0][0]["expected"]
        exact = sum(p[0] == c["expected"] for c, p in sub)
        flag = sum((p[0] != "NORMAL") == (c["expected"] != "NORMAL") for c, p in sub)
        dist = {}
        for _, p in sub:
            dist[p[0]] = dist.get(p[0], 0) + 1
        L.append(f"| {cat} | {exp} | {len(sub)} | {pct(exact, len(sub))} | {pct(flag, len(sub))} | "
                 + ", ".join(f"{k} {v}" for k, v in sorted(dist.items(), key=lambda x: -x[1])) + " |")

    wrong = [(c, p) for c, _, p in rows if p[0] != c["expected"]]
    L += ["", f"## Every wrong answer ({len(wrong)})", "",
          "Flag decision wrong = the listing was flagged when it should not be, or missed when it should be flagged. "
          "Class only = flagged correctly, but under another category.", "",
          "| Case | Expected | Predicted | Kind | Text (shortened) | Model's reason |", "| --- | --- | --- | --- | --- | --- |"]
    for c, p in sorted(wrong, key=lambda x: ((x[1][0] != "NORMAL") == (x[0]["expected"] != "NORMAL"), x[0]["id"])):
        kind = "class only" if (p[0] != "NORMAL") == (c["expected"] != "NORMAL") else (
            "**missed**" if c["expected"] != "NORMAL" else "**false alarm**")
        text = " / ".join(x for x in (c["name"], c["shortDesc"], c["longDesc"]) if x)
        L.append(f"| {c['id']} | {c['expected']} | {p[0]} | {kind} | `{esc(text)}` | {esc(p[3], 140)} |")

    if not_judged:
        L += ["", f"## Not judged ({len(not_judged)})", "", "| Case | Why |", "| --- | --- |"]
        for c, r in not_judged:
            L.append(f"| {c['id']} | {esc(r.get('error') or 'check reported as not run (model failed or timed out)', 160)} |")

    L += ["", "## Method", "",
          "- Dataset: `cases.json`, built by `make_cases.py`; every label set by hand. Encoded cases are produced with "
          "the standard Base64, URL and HTML-entity encoders from a readable payload, so their labels are certain.",
          "- Each case is a one-product catalog sent to `POST /check`; no image is attached, so only the text questions apply.",
          "- The model is asked about code in the same call as its other checks (image, contradictions, legality), exactly as in production.",
          "- The ambiguous group is labelled SUSPICIOUS. Reasonable reviewers could call some of those CODE_OR_SCRIPT; "
          "the detection numbers are not affected by that choice, since both are flags.",
          "- These are built cases. Real seller text is mostly normal, so measure precision on a sample of real listings before relying on it."]
    with open(path, "w") as f:
        f.write("\n".join(L) + "\n")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cases")
    ap.add_argument("results")
    ap.add_argument("report")
    ap.add_argument("--url", default="http://localhost:8088")
    ap.add_argument("--limit", type=int, default=0)
    ap.add_argument("--report-only", action="store_true")
    ap.add_argument("--model", default="qwen2.5vl:3b via Ollama")
    ap.add_argument("--parallel", type=int, default=1, help="cases sent at once (default 1)")
    a = ap.parse_args()

    with open(a.cases) as f:
        cases = json.load(f)
    if a.limit:
        cases = cases[:a.limit]
    results = load_results(a.results)
    if not a.report_only:
        todo = [c for c in cases if c["id"] not in results]
        lock = threading.Lock()
        done = [0]

        def run_one(c):
            r = check(a.url, c)
            r["id"] = c["id"]
            p = predicted(r)
            with lock:
                results[c["id"]] = r
                with open(a.results, "a") as f:
                    f.write(json.dumps(r, ensure_ascii=False) + "\n")
                done[0] += 1
                print(f"[{done[0]}/{len(todo)}] {c['id']}: expected {c['expected']}, got {p[0] if p else 'NOT JUDGED'} ({r['seconds']} s)", flush=True)

        # Several one-product catalogs in flight lets a batching server
        # (vLLM) work on them together; each case is still judged alone.
        with ThreadPoolExecutor(max_workers=max(1, a.parallel)) as pool:
            list(pool.map(run_one, todo))
    write_report(cases, results, a.report, a.model)
    print("report written to", a.report)


if __name__ == "__main__":
    main()
