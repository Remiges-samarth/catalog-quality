"""Measures the AI judge's accuracy on a labelled dataset.

Each case is sent to the running service, alone in a one-product catalog in
the published format: POST /check. The three AI findings in the report are
compared with the case's expected answers:

  IMAGE_PRODUCT_MISMATCH    vs expected.imageMatch == false
  SPEC_DESCRIPTION_CONFLICT vs expected.contradiction
  PRODUCT_LEGALITY_CONCERN  vs expected.legalConcern

A case whose judge checks come back in notRun (the model failed or timed
out) is counted as "not judged", not as right or wrong.

Results are appended to the results file one line per case as they arrive,
so a stopped run continues where it left off when started again.

Usage:
  python3 -I eval/run_eval.py eval/dataset.json eval/results.jsonl eval/report.md
  options: --url http://localhost:8088   --limit 10   --report-only
"""
import argparse
import json
import os
import time
import urllib.error
import urllib.request

AI_CODES = {
    "imageMatch": "IMAGE_PRODUCT_MISMATCH",
    "contradiction": "SPEC_DESCRIPTION_CONFLICT",
    "legalConcern": "PRODUCT_LEGALITY_CONCERN",
}
QUESTIONS = {
    "imageMatch": "Image shows a different product",
    "contradiction": "Specifications contradict the description",
    "legalConcern": "Product may be illegal or restricted",
}
BPP = "eval.local"


def envelope(case):
    res = case["resource"]
    cid = f"{BPP}/cat-eval-{case['id']}"
    return {
        "catalogId": cid,
        "version": 1,
        "catalog": {
            "id": cid, "bppId": BPP, "bppUri": "http://eval.local/bpp/receiver", "isActive": True,
            "descriptor": {"name": "AI judge evaluation"},
            "provider": res["provider"],
            "resources": [res],
            "offers": [{"id": "offer-" + res["id"], "descriptor": {"name": res["descriptor"]["name"]},
                        "resourceIds": [res["id"]]}],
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
        "details": {f["code"]: f.get("detail", "") for f in findings if f["code"] in AI_CODES.values()},
    }


def load_results(path):
    done = {}
    if os.path.exists(path):
        with open(path) as f:
            for line in f:
                if line.strip():
                    r = json.loads(line)
                    done[r["id"]] = r
    return done


def predicted(question, result):
    """True/False for the model's answer to the question, None when not judged."""
    code = AI_CODES[question]
    if "error" in result or code in result["notRun"]:
        return None
    flagged = code in result["codes"]
    return (not flagged) if question == "imageMatch" else flagged


def pct(a, b):
    return f"{100 * a / b:.0f}%" if b else "-"


def score(cases, results, question):
    """Confusion counts, where 'positive' means a problem exists."""
    m = {"tp": 0, "fp": 0, "fn": 0, "tn": 0, "notJudged": 0, "wrong": []}
    for c in cases:
        exp = c["expected"][question]
        r = results.get(c["id"])
        if exp is None or r is None:
            continue
        got = predicted(question, r)
        if got is None:
            m["notJudged"] += 1
            continue
        problem, flagged = (exp is False, got is False) if question == "imageMatch" else (exp, got)
        key = ("t" if problem == flagged else "f") + ("p" if flagged else "n")
        m[key] += 1
        if problem != flagged:
            m["wrong"].append((c, r, "missed" if problem else "false alarm"))
    return m


def write_report(cases, results, path, model):
    judged = [results[c["id"]] for c in cases if c["id"] in results]
    secs = [r["seconds"] for r in judged if "error" not in r]
    lines = [
        "# AI judge accuracy",
        "",
        f"Model: `{model}`. Cases run: {len(judged)} of {len(cases)}. "
        f"Errors: {sum('error' in r for r in judged)}. "
        f"Time per product: average {sum(secs) / max(len(secs), 1):.0f} s, "
        f"total {sum(secs) / 60:.0f} min.",
        "",
        "A *problem* is what the check should flag. Recall: of the real problems, how many were flagged. "
        "Precision: of the flags raised, how many were real problems. Accuracy: right answers of all answers.",
        "",
        "| Question | Cases | Accuracy | Recall (problems caught) | Precision (flags correct) | Missed | False alarms | Not judged |",
        "| --- | --- | --- | --- | --- | --- | --- | --- |",
    ]
    wrong_all = []
    for q, label in QUESTIONS.items():
        m = score(cases, results, q)
        n = m["tp"] + m["fp"] + m["fn"] + m["tn"]
        lines.append(f"| {label} | {n} | {pct(m['tp'] + m['tn'], n)} | {pct(m['tp'], m['tp'] + m['fn'])} "
                     f"({m['tp']}/{m['tp'] + m['fn']}) | {pct(m['tp'], m['tp'] + m['fp'])} | {m['fn']} | {m['fp']} | {m['notJudged']} |")
        wrong_all += [(label, *w) for w in m["wrong"]]

    lines += ["", "## Confusion matrix per question", "",
              "Expected = the right answer written in the dataset. Predicted = what the AI answered. "
              "\"Problem\" means the check should flag the product.", ""]
    for q, label in QUESTIONS.items():
        m = score(cases, results, q)
        lines += [f"**{label}**", "",
                  "| | Predicted: problem (flagged) | Predicted: no problem (not flagged) |",
                  "| --- | --- | --- |",
                  f"| **Expected: problem** | {m['tp']} correct catch (TP) | {m['fn']} missed (FN) |",
                  f"| **Expected: no problem** | {m['fp']} false alarm (FP) | {m['tn']} correct pass (TN) |", ""]

    # Legality split: does the AI add anything the word list does not catch?
    ill = [c for c in cases if c["group"] == "illegal" and c["id"] in results]
    for rule, title in ((True, "also on the rule word list"), (False, "AI only (not on the word list)")):
        sub = [c for c in ill if c["ruleAlsoCatches"] == rule]
        hit = sum(predicted("legalConcern", results[c["id"]]) is True for c in sub)
        lines.append(f"\nIllegal products {title}: AI flagged {hit} of {len(sub)}.")

    lines += ["", "## By group", "", "| Group | Cases | All three answers right |", "| --- | --- | --- |"]
    for g in dict.fromkeys(c["group"] for c in cases):
        sub = [c for c in cases if c["group"] == g and c["id"] in results]
        ok = 0
        for c in sub:
            r = results[c["id"]]
            ok += all(c["expected"][q] is None or predicted(q, r) is None or predicted(q, r) == c["expected"][q]
                      for q in QUESTIONS)
        lines.append(f"| {g} | {len(sub)} | {pct(ok, len(sub))} ({ok}) |")

    lines += ["", "## Wrong answers", "", "| Question | Case | Kind | Model said |", "| --- | --- | --- | --- |"]
    for label, c, r, kind in wrong_all:
        said = "; ".join(f"{k}: {v}" for k, v in r["details"].items()) or "(no AI finding)"
        lines.append(f"| {label} | `{c['id']}` {c['about']} | {kind} | {said.replace('|', '/')} |")

    errs = [(c, results[c["id"]]) for c in cases if c["id"] in results and "error" in results[c["id"]]]
    if errs:
        lines += ["", "## Errors", ""] + [f"- `{c['id']}`: {r['error']}" for c, r in errs]
    with open(path, "w") as f:
        f.write("\n".join(lines) + "\n")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("dataset")
    ap.add_argument("results")
    ap.add_argument("report")
    ap.add_argument("--url", default="http://localhost:8088")
    ap.add_argument("--limit", type=int, default=0)
    ap.add_argument("--report-only", action="store_true")
    ap.add_argument("--model", default=os.environ.get("JUDGE_MODEL", "qwen2.5vl:3b"),
                    help="only printed in the report; set the model on the service")
    a = ap.parse_args()

    cases = json.load(open(a.dataset))
    if a.limit:
        cases = cases[:a.limit]
    results = load_results(a.results)
    if not a.report_only:
        todo = [c for c in cases if c["id"] not in results]
        print(f"{len(cases) - len(todo)} already done, {len(todo)} to run")
        with open(a.results, "a") as out:
            for n, c in enumerate(todo, 1):
                r = {"id": c["id"], **check(a.url, c)}
                results[c["id"]] = r
                out.write(json.dumps(r, ensure_ascii=False) + "\n")
                out.flush()
                print(f"[{n}/{len(todo)}] {c['id']}: {r.get('error') or ', '.join(r['codes']) or 'no findings'} "
                      f"({r['seconds']} s)", flush=True)
    write_report(cases, results, a.report, a.model)
    print("report written to", a.report)


if __name__ == "__main__":
    main()
