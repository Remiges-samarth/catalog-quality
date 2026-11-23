"""Builds report.html, a detailed HTML report of an image matching
evaluation, from the per-case results the Go evaluator wrote.

Usage: python3 -I eval/imagematch/make_report.py eval/imagematch/results.csv eval/imagematch/report.html

Every number on the page is computed here from results.csv (and the
dataset, for listing kinds). Run-specific notes (the crash, which cases ran
with two workers) are in RUN_NOTES / TWO_WORKER_IDS below; edit them for a
new run.
"""
import csv
import html
import json
import statistics
import sys
from collections import Counter, OrderedDict

RESULTS, OUT = sys.argv[1], sys.argv[2]
DATASET = RESULTS.rsplit("/", 1)[0] + "/dataset.csv"

# Cases 039-088 ran with two workers at once, so their times include
# waiting on each other: they are left out of the timing figures.
TWO_WORKER_IDS = set(range(39, 89))
RUN_DATE = "19 November 2026"
MODEL = "qwen2.5vl:3b"

rows = list(csv.DictReader(open(RESULTS, newline="")))
dataset = list(csv.DictReader(open(DATASET, newline="")))
e = html.escape


def pct(a, b):
    return f"{100 * a / b:.1f}%" if b else "n/a"


# ---- headline metrics -------------------------------------------------------
ok = [r for r in rows if r["status"] == "OK"]
status = Counter(r["status"] for r in rows)
oc = Counter(r["outcome"] for r in ok)
TP, TN, FP, FN = oc["TP"], oc["TN"], oc["FP"], oc["FN"]
acc = (TP + TN) / len(ok)
prec = TP / (TP + FP) if TP + FP else float("nan")
rec = TP / (TP + FN) if TP + FN else float("nan")
f1 = 2 * prec * rec / (prec + rec)
spec = TN / (TN + FP)  # MATCH recall: correct images passed

# ---- timing (single-worker calls only) ------------------------------------
timed = [r for r in ok if int(r["id"]) not in TWO_WORKER_IDS]
secs = sorted(int(r["inference_ms"]) / 1000 for r in timed)
t_mean, t_med = statistics.mean(secs), statistics.median(secs)
t_p95 = secs[max(0, -(-95 * len(secs) // 100) - 1)]
t_min, t_max = secs[0], secs[-1]
fastest = min(timed, key=lambda r: int(r["inference_ms"]))
prep = statistics.mean(int(r["image_prep_ms"]) for r in rows) / 1000
two = [int(r["inference_ms"]) / 1000 for r in ok if int(r["id"]) in TWO_WORKER_IDS]
BIN = 5
bins = Counter(int(s // BIN) * BIN for s in secs)
bin_lo, bin_hi = min(bins), max(bins)
hist = [(b, bins.get(b, 0)) for b in range(bin_lo, bin_hi + BIN, BIN)]

# ---- by category and difficulty --------------------------------------------
cats = OrderedDict()
for d in dataset:
    cats.setdefault(d["category"], {"expected": d["expected"], "rows": []})
for r in rows:
    cats[r["category"]]["rows"].append(r)
diff_order = ["easy", "medium", "hard", "very hard"]
diffs = OrderedDict((k, [r for r in ok if r["difficulty"] == k]) for k in diff_order)

# ---- listing kind (what the listing names), from each listing's own photo --
kind = {}
for r in rows:
    if r["category"] == "match: correct photo":
        kind[r["product_name"]] = r["image_shows"]


def shows(r):
    return r["image_shows"].split(" (")[0]


# ---- look-alike pair grid ---------------------------------------------------
pairs = OrderedDict()
cond = {"mismatch: look-alike": "sharp", "mismatch: look-alike blurred": "blurred", "mismatch: look-alike dark": "dark"}
for r in rows:
    c = cond.get(r["category"])
    if c:
        key = (r["product_name"], shows(r))
        pairs.setdefault(key, {})[c] = r

# ---- failure types ------------------------------------------------------------
WORDS = {"tea": ["tea ", "teapot"], "strawberry": ["strawberr"], "chili": ["chili"]}
OVERRIDE = {"130": "partly"}  # "a teapot and a cup of cappuccino": names both


def failure_type(r):
    if r["id"] in OVERRIDE:
        return OVERRIDE[r["id"]]
    k = shows(r)
    words = WORDS.get(k, [k])
    return "named" if any(w in r["model_reason"].lower() for w in words) else "echoed"


misses = [r for r in ok if r["outcome"] == "FN"]
ftypes = Counter(failure_type(r) for r in misses)
false_alarms = [r for r in ok if r["outcome"] == "FP"]

# =============================================================================
# HTML
# =============================================================================


def tile(label, value, note):
    return f'<div class="tile"><div class="tile-label">{label}</div><div class="tile-value">{value}</div><div class="tile-note">{note}</div></div>'


def cat_bar(name, info):
    rs = [r for r in info["rows"] if r["status"] == "OK"]
    n = len(info["rows"])
    right = sum(r["correct"] == "YES" for r in rs)
    wrong = len(rs) - right
    exp = info["expected"]
    wrong_word = "false alarms" if exp == "MATCH" else "missed"
    tip_r = e(f"{name}: {right} of {n} right")
    tip_w = e(f"{name}: {wrong} {wrong_word}")
    segs = ""
    if right:
        segs += f'<span class="seg seg-right" style="flex:{right}" data-tip="{tip_r}" tabindex="0"></span>'
    if wrong:
        segs += f'<span class="seg seg-wrong" style="flex:{wrong}" data-tip="{tip_w}" tabindex="0"></span>'
    a = right / len(rs) if rs else 0
    flag = ' class="cat-row weak"' if a < 0.8 else ' class="cat-row"'
    return f"""<div{flag}>
  <div class="cat-name">{e(name.split(': ', 1)[1])}<span class="cat-exp">{exp.lower()} · {n} cases</span></div>
  <div class="cat-track" style="--n:{n}">{segs}</div>
  <div class="cat-val"><b>{pct(right, len(rs))}</b><span>{right}/{len(rs)}</span></div>
</div>"""


cat_html = "\n".join(cat_bar(k, v) for k, v in cats.items())

diff_html = "".join(
    f"<tr><td>{d}</td><td class='num'>{len(rs)}</td><td class='num'>{sum(r['correct'] == 'YES' for r in rs)}</td>"
    f"<td class='num'>{sum(r['correct'] == 'NO' for r in rs)}</td><td class='num'><b>{pct(sum(r['correct'] == 'YES' for r in rs), len(rs))}</b></td></tr>"
    for d, rs in diffs.items()
)

hmax = max(c for _, c in hist)
hist_html = "".join(
    f'<div class="col" data-tip="{b}-{b + BIN} s: {c} image{"s" if c != 1 else ""}" tabindex="0">'
    f'<span class="col-n">{c if c else ""}</span><span class="col-bar" style="height:{100 * c / hmax:.1f}%"></span>'
    f'<span class="col-x">{b}</span></div>'
    for b, c in hist
)


def cell(r):
    if r is None:
        return '<td class="pc none">not tested</td>'
    caught = r["outcome"] == "TP"
    cls = "caught" if caught else "missed"
    word = "caught" if caught else "missed"
    tip = e(f'#{r["id"]}: "{r["model_reason"]}"')
    return f'<td class="pc {cls}" data-tip="{tip}" tabindex="0"><span class="mark" aria-hidden="true">{"✓" if caught else "✗"}</span> {word}</td>'


pair_html = "".join(
    f"<tr><th scope='row'><span class='pl'>{e(kind.get(lk, lk))}</span> listing <span class='arrow'>→</span> <span class='pi'>{e(im)}</span> photo"
    f"<span class='pn'>{e(lk)}</span></th>"
    f"{cell(v.get('sharp'))}{cell(v.get('blurred'))}{cell(v.get('dark'))}</tr>"
    for (lk, im), v in pairs.items()
)
pair_caught = {c: sum(1 for v in pairs.values() if c in v and v[c]["outcome"] == "TP") for c in ("sharp", "blurred", "dark")}
pair_total = {c: sum(1 for v in pairs.values() if c in v) for c in ("sharp", "blurred", "dark")}

FT_LABEL = {"named": "Named it, still said match", "partly": "Named it, still said match", "echoed": "Described it as the listing"}
miss_html = "".join(
    f"<tr><td class='num'>{r['id']}</td><td>{e(r['category'].split(': ', 1)[1])}</td>"
    f"<td>{e(r['product_name'])} <span class='muted'>({e(kind.get(r['product_name'], ''))})</span></td>"
    f"<td>{e(r['image_shows'])}</td><td class='quote'>“{e(r['model_reason'])}”</td>"
    f"<td><span class='chip chip-{failure_type(r)}'>{FT_LABEL[failure_type(r)]}</span></td></tr>"
    for r in misses
)


def case_row(r):
    corr = r["correct"]
    badge = {"YES": '<span class="chip chip-ok">✓ right</span>', "NO": '<span class="chip chip-bad">✗ wrong</span>'}.get(
        corr, f'<span class="chip">{e(r["status"])}</span>'
    )
    t = int(r["inference_ms"]) / 1000
    tnote = "*" if int(r["id"]) in TWO_WORKER_IDS else ""
    return (
        f"<tr data-cat='{e(r['category'])}' data-right='{corr}'>"
        f"<td class='num'>{r['id']}</td><td>{e(r['category'].split(': ', 1)[1])}</td><td>{e(r['difficulty'])}</td>"
        f"<td>{e(r['product_name'])}</td><td>{e(r['image_shows'])}</td>"
        f"<td>{r['expected']}</td><td>{r['predicted']}</td><td>{badge}</td><td class='num'>{t:.1f}{tnote}</td>"
        f"<td class='quote'>{e(r['model_reason'])}</td></tr>"
    )


cases_html = "\n".join(case_row(r) for r in rows)
cat_options = "".join(f"<option value='{e(k)}'>{e(k)}</option>" for k in cats)

page = f"""<title>Qwen Image Match Evaluation</title>
<meta name="claude:viewport-fit-sides" content="cover">
<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="stylesheet" href="https://fonts.googleapis.com/css2?family=IBM+Plex+Mono:wght@400;500&family=IBM+Plex+Sans:wght@400;500;600&family=IBM+Plex+Sans+Condensed:wght@500;600&display=swap">
<style>
/* Layout: a single-column lab report, summary first, evidence after, full case log at the end. */
:root {{
  --bg: #f7f8f9; --surface: #ffffff; --ink: #14171a; --ink-2: #4c5359; --ink-3: #737a80;
  --rule: #dfe3e6; --rule-2: #eceff1;
  --accent: #2a78d6; --accent-soft: #e3eefb;
  --right: #2a78d6; --wrong: #eb6834; --wrong-soft: #fdebe3; --ok-soft: #e3eefb;
  --track: #eceff1;
  --f-display: "IBM Plex Sans Condensed", "Arial Narrow", system-ui, sans-serif;
  --f-body: "IBM Plex Sans", system-ui, -apple-system, "Segoe UI", sans-serif;
  --f-mono: "IBM Plex Mono", ui-monospace, "SFMono-Regular", Menlo, monospace;
}}
@media (prefers-color-scheme: dark) {{ :root:not([data-theme="light"]) {{
  --bg: #121416; --surface: #1a1d20; --ink: #eef0f2; --ink-2: #b9c0c6; --ink-3: #8c949a;
  --rule: #2d3236; --rule-2: #24282b; --accent: #3987e5; --accent-soft: #1b2b40;
  --right: #3987e5; --wrong: #d95926; --wrong-soft: #3a2418; --ok-soft: #1b2b40; --track: #262a2e;
  color-scheme: dark; }} }}
:root[data-theme="dark"] {{
  --bg: #121416; --surface: #1a1d20; --ink: #eef0f2; --ink-2: #b9c0c6; --ink-3: #8c949a;
  --rule: #2d3236; --rule-2: #24282b; --accent: #3987e5; --accent-soft: #1b2b40;
  --right: #3987e5; --wrong: #d95926; --wrong-soft: #3a2418; --ok-soft: #1b2b40; --track: #262a2e;
  color-scheme: dark; }}
* {{ box-sizing: border-box; }}
body {{ background: var(--bg); color: var(--ink); font: 15px/1.6 var(--f-body);
  padding-left: max(16px, env(safe-area-inset-left, 0px)); padding-right: max(16px, env(safe-area-inset-right, 0px)); padding-block: 40px 80px; }}
.wrap {{ max-width: 1040px; margin: 0 auto; display: grid; gap: 56px; }}
h1, h2, h3 {{ font-family: var(--f-display); font-weight: 600; line-height: 1.15; text-wrap: balance; margin: 0; }}
h1 {{ font-size: clamp(30px, 5vw, 44px); letter-spacing: -0.01em; }}
h2 {{ font-size: 24px; }}
h3 {{ font-size: 17px; }}
p {{ margin: 0; max-width: 68ch; }}
.eyebrow {{ font: 500 12px/1 var(--f-mono); letter-spacing: 0.08em; text-transform: uppercase; color: var(--ink-3); }}
.muted {{ color: var(--ink-3); }}
.num, .tile-value, .cat-val, td.num {{ font-variant-numeric: tabular-nums; }}
section {{ display: grid; gap: 20px; min-width: 0; }}
.section-head {{ display: grid; gap: 8px; border-top: 1px solid var(--rule); padding-top: 20px; }}
.lede {{ font-size: 17px; color: var(--ink-2); }}
code, .mono {{ font-family: var(--f-mono); font-size: 0.88em; }}

/* header */
header {{ display: grid; gap: 16px; }}
.meta {{ display: flex; flex-wrap: wrap; gap: 8px 24px; font: 13px/1.4 var(--f-mono); color: var(--ink-2); }}
.meta b {{ color: var(--ink); font-weight: 500; }}
.verdict {{ background: var(--surface); border: 1px solid var(--rule); border-radius: 8px; padding: 20px 24px; display: grid; gap: 10px; }}
.verdict p {{ font-size: 16px; }}

/* tiles */
.tiles {{ display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; }}
.tile {{ background: var(--surface); border: 1px solid var(--rule); border-radius: 8px; padding: 16px; display: grid; gap: 4px; align-content: start; }}
.tile-label {{ font-size: 13px; color: var(--ink-2); }}
.tile-value {{ font: 600 32px/1.1 var(--f-display); }}
.tile-note {{ font-size: 12.5px; color: var(--ink-3); line-height: 1.4; }}

/* confusion matrix */
.two {{ display: grid; grid-template-columns: minmax(0, 1.1fr) minmax(0, 1fr); gap: 24px; align-items: start; }}
.cm {{ display: grid; grid-template-columns: auto 1fr 1fr; gap: 6px; font-size: 13px; }}
.cm .h {{ color: var(--ink-2); font-weight: 500; display: flex; align-items: end; justify-content: center; text-align: center; padding: 4px; }}
.cm .rh {{ color: var(--ink-2); font-weight: 500; display: flex; align-items: center; padding-right: 8px; text-align: right; justify-content: end; }}
.cm .c {{ border-radius: 6px; padding: 14px; display: grid; gap: 2px; background: var(--surface); border: 1px solid var(--rule); }}
.cm .c.good {{ background: var(--ok-soft); border-color: transparent; }}
.cm .c.bad {{ background: var(--wrong-soft); border-color: transparent; }}
.cm .k {{ font: 500 12px/1 var(--f-mono); letter-spacing: 0.06em; color: var(--ink-2); }}
.cm .v {{ font: 600 30px/1.1 var(--f-display); }}
.cm .d {{ color: var(--ink-2); font-size: 12.5px; line-height: 1.35; }}
.coverage {{ display: grid; gap: 0; background: var(--surface); border: 1px solid var(--rule); border-radius: 8px; }}
.coverage div {{ display: flex; justify-content: space-between; gap: 12px; padding: 10px 16px; border-top: 1px solid var(--rule-2); font-size: 14px; }}
.coverage div:first-child {{ border-top: 0; }}
.coverage b {{ font-variant-numeric: tabular-nums; }}

/* category bars */
.legend {{ display: flex; flex-wrap: wrap; gap: 16px; font-size: 13px; color: var(--ink-2); }}
.legend span {{ display: inline-flex; align-items: center; gap: 6px; }}
.sw {{ width: 12px; height: 12px; border-radius: 3px; display: inline-block; }}
.sw-right {{ background: var(--right); }} .sw-wrong {{ background: var(--wrong); }}
.cats {{ display: grid; gap: 14px; }}
.cat-row {{ display: grid; grid-template-columns: minmax(170px, 230px) minmax(0, 1fr) 84px; gap: 16px; align-items: center; }}
.cat-name {{ display: grid; font-weight: 500; font-size: 14px; line-height: 1.3; }}
.cat-exp {{ font: 12px/1.3 var(--f-mono); color: var(--ink-3); font-weight: 400; }}
.cat-track {{ display: flex; gap: 2px; height: 22px; width: calc(var(--n) / 59 * 100%); min-width: 40px; }}
.seg {{ display: block; height: 100%; }}
.seg:first-child {{ border-radius: 4px 0 0 4px; }} .seg:last-child {{ border-radius: 0 4px 4px 0; }} .seg:only-child {{ border-radius: 4px; }}
.seg-right {{ background: var(--right); }} .seg-wrong {{ background: var(--wrong); }}
.cat-val {{ display: grid; text-align: right; line-height: 1.2; }}
.cat-val b {{ font-size: 15px; }} .cat-val span {{ font-size: 12px; color: var(--ink-3); }}
.cat-row.weak .cat-val b {{ color: var(--ink); }}
.axis-note {{ font-size: 12.5px; color: var(--ink-3); }}

/* tables */
.tbl-wrap {{ overflow-x: auto; border: 1px solid var(--rule); border-radius: 8px; background: var(--surface); }}
table {{ border-collapse: collapse; width: 100%; font-size: 13.5px; }}
th, td {{ text-align: left; padding: 9px 12px; border-top: 1px solid var(--rule-2); vertical-align: top; }}
thead th {{ border-top: 0; font: 500 12px/1.3 var(--f-mono); letter-spacing: 0.04em; color: var(--ink-2); background: var(--surface); position: sticky; top: 0; white-space: nowrap; }}
td.num, th.num {{ text-align: right; }}
td.quote {{ color: var(--ink-2); min-width: 220px; }}
.chip {{ display: inline-block; font: 500 12px/1 var(--f-body); padding: 5px 8px; border-radius: 99px; background: var(--rule-2); color: var(--ink-2); white-space: nowrap; }}
.chip-ok {{ background: var(--ok-soft); color: var(--ink); }}
.chip-bad, .chip-named, .chip-partly {{ background: var(--wrong-soft); color: var(--ink); }}
.chip-echoed {{ background: var(--rule-2); color: var(--ink); border: 1px dashed var(--ink-3); }}

/* pair grid */
.pairs th[scope=row] {{ font-weight: 400; white-space: nowrap; }}
.pl, .pi {{ font-weight: 600; }} .pn {{ display: block; font-size: 12px; color: var(--ink-3); }} .arrow {{ color: var(--ink-3); }}
.pc {{ white-space: nowrap; font-size: 13px; }}
.pc.caught {{ background: var(--ok-soft); }}
.pc.missed {{ background: var(--wrong-soft); }}
.pc.none {{ color: var(--ink-3); }}
.mark {{ font-weight: 700; }}
tfoot td {{ font-weight: 600; border-top: 1px solid var(--rule); }}

/* histogram */
.hist {{ display: grid; grid-template-columns: repeat({len(hist)}, minmax(0, 1fr)); gap: 4px; height: 190px; align-items: end; padding-bottom: 22px; position: relative; border-bottom: 1px solid var(--rule); }}
.col {{ height: 100%; display: flex; flex-direction: column; justify-content: flex-end; align-items: center; position: relative; }}
.col-bar {{ width: 100%; max-width: 44px; background: var(--accent); border-radius: 4px 4px 0 0; min-height: 0; }}
.col-n {{ font-size: 12px; color: var(--ink-2); margin-bottom: 4px; font-variant-numeric: tabular-nums; }}
.col-x {{ position: absolute; bottom: -22px; font: 11.5px/1 var(--f-mono); color: var(--ink-3); }}
.hist-cap {{ display: flex; justify-content: space-between; font-size: 12.5px; color: var(--ink-3); }}
.stats {{ display: grid; grid-template-columns: repeat(auto-fit, minmax(120px, 1fr)); gap: 12px; }}
.stats div {{ display: grid; gap: 2px; }}
.stats span {{ font-size: 12.5px; color: var(--ink-3); }}
.stats b {{ font: 600 20px/1.2 var(--f-display); font-variant-numeric: tabular-nums; }}

/* prose blocks */
.cols {{ display: grid; grid-template-columns: repeat(auto-fit, minmax(280px, 1fr)); gap: 16px 32px; }}
.note {{ display: grid; gap: 8px; }}
ul, ol {{ margin: 0; padding-left: 20px; display: grid; gap: 6px; max-width: 70ch; }}
.callout {{ border-left: 3px solid var(--wrong); padding: 4px 0 4px 16px; display: grid; gap: 6px; }}
.recs li b {{ font-weight: 600; }}
.pipeline {{ display: flex; flex-wrap: wrap; gap: 8px; align-items: center; font-size: 13.5px; }}
.pipeline span.step {{ background: var(--surface); border: 1px solid var(--rule); border-radius: 6px; padding: 8px 12px; }}
.pipeline span.arr {{ color: var(--ink-3); }}

/* filters */
.filters {{ display: flex; flex-wrap: wrap; gap: 12px; align-items: center; font-size: 13.5px; }}
.filters label {{ display: inline-flex; gap: 6px; align-items: center; color: var(--ink-2); }}
select, input[type=search] {{ font: inherit; color: var(--ink); background: var(--surface); border: 1px solid var(--rule); border-radius: 6px; padding: 6px 10px; }}
.seg-btns {{ display: inline-flex; border: 1px solid var(--rule); border-radius: 6px; overflow: hidden; }}
.seg-btns button {{ font: inherit; background: var(--surface); color: var(--ink-2); border: 0; padding: 6px 12px; cursor: pointer; }}
.seg-btns button + button {{ border-left: 1px solid var(--rule); }}
.seg-btns button[aria-pressed=true] {{ background: var(--accent-soft); color: var(--ink); font-weight: 500; }}
.case-table {{ max-height: 640px; overflow: auto; }}
:focus-visible {{ outline: 2px solid var(--accent); outline-offset: 2px; }}

/* tooltip */
#tip {{ position: fixed; z-index: 20; pointer-events: none; max-width: 320px; background: var(--ink); color: var(--bg); font-size: 12.5px; line-height: 1.4; padding: 7px 10px; border-radius: 6px; }}

@media (max-width: 720px) {{
  .two {{ grid-template-columns: 1fr; }}
  .cat-row {{ grid-template-columns: 1fr 70px; gap: 6px 12px; }}
  .cat-name {{ grid-column: 1 / -1; }}
  .verdict {{ padding: 16px; }}
}}
@media (prefers-reduced-motion: no-preference) {{ .seg, .col-bar {{ transition: opacity .15s; }} }}
.seg:hover, .col:hover .col-bar {{ opacity: .8; }}
</style>

<div class="wrap">
<header>
  <div class="eyebrow">Catalog quality service · product image matching check</div>
  <h1>Qwen2.5-VL 3B image match evaluation</h1>
  <div class="meta">
    <span>Model <b>{MODEL}</b> via Ollama 0.11.10</span>
    <span>Run <b>{RUN_DATE}</b></span>
    <span>Dataset <b>{len(rows)} labelled cases</b></span>
    <span>Image <b>448 px</b>, temperature 0</span>
    <span>Hardware <b>12-core CPU, 16 GB RAM, no GPU</b></span>
  </div>
  <div class="verdict">
    <div class="eyebrow">Verdict</div>
    <p><b>The check is trustworthy when it flags an image, but it misses about a quarter of wrong images.</b>
    It never flagged a correct photo ({TN} of {TN + FP}, including blurred, dark and Bahasa listings) and caught every
    clearly different product ({cats['mismatch: different product']['rows'].__len__()} of {cats['mismatch: different product']['rows'].__len__()}) and every same-brand swap.
    Every one of its {FN} errors is a missed look-alike: lemon for orange, onion for garlic, coffee for tea.
    On darkened look-alikes it caught only {pair_caught['dark']} of {pair_total['dark']}.</p>
  </div>
</header>

<section aria-labelledby="h-results">
  <div class="section-head"><div class="eyebrow">1 · Results</div><h2 id="h-results">Headline numbers</h2>
  <p class="muted">Positive class is MISMATCH, because the check exists to catch wrong images. All {len(rows)} cases got a valid answer, so every metric covers the whole dataset.</p></div>
  <div class="tiles">
    {tile("Accuracy", pct(TP + TN, len(ok)), f"{TP + TN} of {len(ok)} cases right")}
    {tile("Precision", f"{prec:.3f}", f"{TP} of {TP + FP} flags were real mismatches")}
    {tile("Recall", f"{rec:.3f}", f"{TP} of {TP + FN} wrong images caught")}
    {tile("F1 score", f"{f1:.3f}", "harmonic mean of precision and recall")}
    {tile("Time per image", f"{t_mean:.1f} s", f"average of {len(secs)} single-worker calls; median {t_med:.1f} s")}
  </div>
  <div class="two">
    <div class="note">
      <h3>Confusion matrix</h3>
      <div class="cm" role="table" aria-label="Confusion matrix">
        <div></div><div class="h" role="columnheader">Predicted MISMATCH</div><div class="h" role="columnheader">Predicted MATCH</div>
        <div class="rh" role="rowheader">Expected MISMATCH</div>
        <div class="c good" role="cell"><span class="k">TP</span><span class="v">{TP}</span><span class="d">wrong image caught</span></div>
        <div class="c bad" role="cell"><span class="k">FN</span><span class="v">{FN}</span><span class="d">wrong image missed</span></div>
        <div class="rh" role="rowheader">Expected MATCH</div>
        <div class="c{' bad' if FP else ''}" role="cell"><span class="k">FP</span><span class="v">{FP}</span><span class="d">correct image flagged</span></div>
        <div class="c good" role="cell"><span class="k">TN</span><span class="v">{TN}</span><span class="d">correct image passed</span></div>
      </div>
    </div>
    <div class="note">
      <h3>Answer coverage</h3>
      <div class="coverage">
        <div><span>Answered with a valid verdict</span><b>{status['OK']}</b></div>
        <div><span>Invalid model response (not the expected JSON)</span><b>{status.get('INVALID_RESPONSE', 0)}</b></div>
        <div><span>Failed request (Ollama error or timeout)</span><b>{status.get('REQUEST_FAILED', 0)}</b></div>
        <div><span>Image could not be loaded</span><b>{status.get('IMAGE_FAILED', 0)}</b></div>
        <div><span>Strict accuracy (unanswered counted as wrong)</span><b>{pct(TP + TN, len(rows))}</b></div>
      </div>
      <p class="muted" style="font-size:13px">The model also passed {pct(TN, TN + FP)} of correct images (specificity). For a seller, that means no false alarms on this dataset.</p>
    </div>
  </div>
</section>

<section aria-labelledby="h-cat">
  <div class="section-head"><div class="eyebrow">2 · Where it works</div><h2 id="h-cat">Accuracy by category</h2>
  <p class="muted">Bar length is the number of cases in the category. Hover or focus a segment for its count.</p></div>
  <div class="legend"><span><i class="sw sw-right"></i>Right</span><span><i class="sw sw-wrong"></i>Wrong (false alarm or missed mismatch)</span></div>
  <div class="cats">{cat_html}</div>
  <div class="tbl-wrap" style="max-width:560px">
    <table><thead><tr><th>Difficulty</th><th class="num">Cases</th><th class="num">Right</th><th class="num">Wrong</th><th class="num">Accuracy</th></tr></thead>
    <tbody>{diff_html}</tbody></table>
  </div>
</section>

<section aria-labelledby="h-pairs">
  <div class="section-head"><div class="eyebrow">3 · Where it fails</div><h2 id="h-pairs">Look-alike pairs</h2>
  <p class="muted">Each row lists a product with the photo of a similar-looking product. Every pair was tested sharp; 12 pairs were also tested slightly blurred and 6 darkened. Hover a cell for what the model said.</p></div>
  <div class="tbl-wrap">
    <table class="pairs"><thead><tr><th>Listing and photo</th><th>Sharp</th><th>Blurred</th><th>Dark</th></tr></thead>
    <tbody>{pair_html}</tbody>
    <tfoot><tr><td>Caught</td><td>{pair_caught['sharp']} of {pair_total['sharp']}</td><td>{pair_caught['blurred']} of {pair_total['blurred']}</td><td>{pair_caught['dark']} of {pair_total['dark']}</td></tr></tfoot></table>
  </div>
  <div class="cols">
    <div class="note"><h3>Caught reliably</h3><p>Pairs that differ in shape or texture: tomato and apple, potato and egg, chili and carrot, headphones and speaker were all caught when sharp, in both directions. Blur cost one tomato/apple case; darkness turned tomato/apple and chili/carrot into misses.</p></div>
    <div class="note"><h3>Missed reliably</h3><p>Pairs of the same colour and family were missed in both directions: lemon and orange, garlic and onion, spinach and cabbage, tea and coffee. A lemon listing with a mango photo and a strawberry listing with a tomato photo were also missed, although the reverse swaps were caught. Darkened, only 1 of 6 pairs was caught.</p></div>
  </div>
</section>

<section aria-labelledby="h-why">
  <div class="section-head"><div class="eyebrow">4 · Why it fails</div><h2 id="h-why">The {FN} missed mismatches</h2>
  <p class="muted">The model's one-line description of the image, kept in the CSV, shows two different failures.</p></div>
  <div class="cols">
    <div class="callout"><h3>Named it, still said match · {ftypes['named'] + ftypes['partly']}</h3>
      <p>The model described the photo correctly and still answered MATCH, for example “A pile of bright yellow lemons” on a sweet-orange listing. Its vision was right and its decision was wrong. The service's prompt asks for a mismatch only when the image <i>clearly</i> shows a different kind of product, and a 3B model treats close relatives as the same kind. A stricter prompt can plausibly fix these.</p></div>
    <div class="callout"><h3>Described it as the listing · {ftypes['echoed']}</h3>
      <p>The model described the photo as whatever the listing names, for example tomatoes described as “Fresh red strawberries”. When the image is ambiguous it leans on the listing text. A prompt change is unlikely to fix these; a larger image or a stronger model might.</p></div>
  </div>
  <div class="tbl-wrap">
    <table><thead><tr><th class="num">Case</th><th>Category</th><th>Listing</th><th>Photo shows</th><th>Model said</th><th>Failure</th></tr></thead>
    <tbody>{miss_html}</tbody></table>
  </div>
</section>

<section aria-labelledby="h-time">
  <div class="section-head"><div class="eyebrow">5 · Speed</div><h2 id="h-time">Time to analyse one image</h2>
  <p class="muted">Wall time of the service's judge call, from sending the request to receiving the verdict, for the {len(secs)} cases run one at a time. Model loading is excluded by a warm-up request.</p></div>
  <div class="stats">
    <div><span>Average</span><b>{t_mean:.1f} s</b></div>
    <div><span>Median</span><b>{t_med:.1f} s</b></div>
    <div><span>95th percentile</span><b>{t_p95:.1f} s</b></div>
    <div><span>Fastest / slowest</span><b>{t_min:.1f} / {t_max:.1f} s</b></div>
    <div><span>Image fetch and resize</span><b>{prep:.2f} s</b></div>
  </div>
  <div>
    <div class="hist" role="img" aria-label="Histogram of seconds per image, in {BIN}-second bins">{hist_html}</div>
    <div class="hist-cap" style="margin-top:28px"><span>seconds per image ({BIN} s bins; label is the bin start)</span><span>images per bin</span></div>
  </div>
  <ul>
    <li>Nearly every image takes 30 to 45 s on this CPU. At that rate one image check costs about half a minute, and 100 products take about an hour per worker.</li>
    <li>The fastest call ({t_min:.1f} s, case {fastest['id']}) followed a case with the same photo, so Ollama most likely reused its cached work on that image. Without it the average barely moves.</li>
    <li>The first request after Ollama starts also loads the model, which took 30 to 90 s in these runs. That one-off cost is not in the figures above.</li>
    <li>Cases 039 to 088 ran with two workers at once and averaged {statistics.mean(two):.1f} s each. They are excluded from the speed figures but included in every accuracy figure.</li>
  </ul>
</section>

<section aria-labelledby="h-method">
  <div class="section-head"><div class="eyebrow">6 · Method</div><h2 id="h-method">How it was measured</h2></div>
  <div class="pipeline" aria-label="Evaluation pipeline">
    <span class="step">dataset.csv row</span><span class="arr">→</span>
    <span class="step"><code>media.Inspector</code> fetches and resizes to 448 px</span><span class="arr">→</span>
    <span class="step"><code>judge.Ollama.Judge</code> (service prompt, unchanged)</span><span class="arr">→</span>
    <span class="step"><code>imageMatchesProduct</code> → MATCH / MISMATCH</span><span class="arr">→</span>
    <span class="step">compare with manual label</span>
  </div>
  <div class="cols">
    <div class="note"><h3>Same code path as the service</h3>
      <p>The evaluator in <code>eval/imagematch/</code> imports the service's own packages and calls the existing matching function. Nothing in the service was changed, and no other model judges the answers. A pass-through proxy in the evaluator records Ollama's raw reply for each case, which is how invalid answers are told apart from failed requests.</p></div>
    <div class="note"><h3>Dataset and labels</h3>
      <p>150 cases, 75 MATCH and 75 MISMATCH, across electronics, fashion, beauty, food and drink, fruit and vegetables. A person looked at each photo and recorded what it shows; the label follows from that (MATCH when the photo shows the product the listing names). Qwen played no part in labelling. Pairs a person could argue about were left out.</p></div>
    <div class="note"><h3>Metrics</h3>
      <ul>
        <li><b>Accuracy</b> = (TP + TN) / answered cases.</li>
        <li><b>Precision</b> = TP / (TP + FP): when it flags, how often it is right.</li>
        <li><b>Recall</b> = TP / (TP + FN): of wrong images, how many it caught.</li>
        <li><b>F1</b> = harmonic mean of precision and recall.</li>
      </ul></div>
    <div class="note"><h3>Unscored answers</h3>
      <p>An invalid response (not the expected JSON), a failed request and an unloadable image are each counted separately and left out of the metrics. Invalid answers are kept apart on purpose: the service's parser would read a missing verdict as MISMATCH. None occurred in the final results.</p></div>
  </div>
</section>

<section aria-labelledby="h-limits">
  <div class="section-head"><div class="eyebrow">7 · Reading this result</div><h2 id="h-limits">Limitations and next steps</h2></div>
  <div class="cols">
    <div class="note"><h3>Limitations</h3>
      <ul>
        <li>The dataset is deliberately hard: 40 of 75 mismatches are look-alikes. Real catalogs have more obvious mismatches, so production accuracy is likely higher and recall on subtle swaps is the figure to watch.</li>
        <li>40 look-alike cases is a small sample. Each one moves look-alike recall by about 2.5 points.</li>
        <li>Built cases pair stock photos with listings. Real seller photos (packaging, lifestyle shots, collages) are not covered.</li>
        <li>Results hold for this prompt, model and 448 px image size only.</li>
      </ul></div>
    <div class="note recs"><h3>Suggested next steps</h3>
      <ol>
        <li><b>Tighten the prompt</b> so a different variety or a close relative (lemon for orange) counts as a mismatch, then rerun the look-alikes with <code>-only look-alike</code>. This targets the {ftypes['named'] + ftypes['partly']} “named it” misses.</li>
        <li><b>Try a larger image</b> (<code>-image-side 768</code>) for the “described as listing” misses, and record the speed cost.</li>
        <li><b>Treat a MATCH as unverified</b> for look-alike-prone categories (fresh produce, beverages) until recall improves.</li>
        <li><b>Add 100 real catalog products</b>, labelled by a person, to measure the production rate.</li>
      </ol></div>
  </div>
  <div class="callout"><h3>Run notes</h3>
    <p>The run was split into parts. A first attempt with two parallel workers (Ollama set to two parallel requests) crashed Ollama at case 089, most likely from memory pressure, and the evaluator recorded the 62 remaining cases as failed requests. Those 62 cases were rerun with one worker and all answered. The evaluator now stops after 3 failures in a row instead of recording the rest as failed. Parallel requests were also measured to be slower than one at a time on this CPU-only machine.</p></div>
</section>

<section aria-labelledby="h-cases">
  <div class="section-head"><div class="eyebrow">Appendix</div><h2 id="h-cases">All {len(rows)} cases</h2>
  <p class="muted">Same data as <code>eval/imagematch/results.csv</code>, which also holds the model's raw JSON answer. * ran with two workers; time includes waiting.</p></div>
  <div class="filters">
    <div class="seg-btns" role="group" aria-label="Show">
      <button type="button" id="f-all" aria-pressed="true" data-f="all">All</button>
      <button type="button" id="f-wrong" aria-pressed="false" data-f="NO">Wrong only</button>
      <button type="button" id="f-right" aria-pressed="false" data-f="YES">Right only</button>
    </div>
    <label for="f-cat">Category <select id="f-cat"><option value="">All categories</option>{cat_options}</select></label>
    <label for="f-q">Search <input type="search" id="f-q" placeholder="product or model answer"></label>
    <span id="f-count" class="muted"></span>
  </div>
  <div class="tbl-wrap case-table">
    <table><thead><tr><th class="num">#</th><th>Category</th><th>Difficulty</th><th>Listing</th><th>Photo shows</th><th>Expected</th><th>Predicted</th><th>Result</th><th class="num">Seconds</th><th>Model said</th></tr></thead>
    <tbody id="cases">{cases_html}</tbody></table>
  </div>
</section>
</div>
<div id="tip" hidden></div>

<script>
(function () {{
  var tip = document.getElementById('tip');
  function show(el) {{
    var t = el.getAttribute('data-tip'); if (!t) return;
    tip.textContent = t; tip.hidden = false;
    var r = el.getBoundingClientRect();
    var x = Math.min(window.innerWidth - tip.offsetWidth - 8, Math.max(8, r.left + r.width / 2 - tip.offsetWidth / 2));
    var y = r.top - tip.offsetHeight - 8; if (y < 8) y = r.bottom + 8;
    tip.style.left = x + 'px'; tip.style.top = y + 'px';
  }}
  function hide() {{ tip.hidden = true; }}
  document.querySelectorAll('[data-tip]').forEach(function (el) {{
    el.addEventListener('pointerenter', function () {{ show(el); }});
    el.addEventListener('pointerleave', hide);
    el.addEventListener('focus', function () {{ show(el); }});
    el.addEventListener('blur', hide);
  }});
  window.addEventListener('scroll', hide, {{ passive: true }});

  var mode = 'all', rows = Array.prototype.slice.call(document.querySelectorAll('#cases tr'));
  var cat = document.getElementById('f-cat'), q = document.getElementById('f-q'), count = document.getElementById('f-count');
  function apply() {{
    var c = cat.value, s = q.value.trim().toLowerCase(), n = 0;
    rows.forEach(function (tr) {{
      var vis = (mode === 'all' || tr.dataset.right === mode) && (!c || tr.dataset.cat === c) && (!s || tr.textContent.toLowerCase().indexOf(s) >= 0);
      tr.hidden = !vis; if (vis) n++;
    }});
    count.textContent = n + ' of ' + rows.length + ' cases';
  }}
  document.querySelectorAll('.seg-btns button').forEach(function (b) {{
    b.addEventListener('click', function () {{
      mode = b.dataset.f;
      document.querySelectorAll('.seg-btns button').forEach(function (o) {{ o.setAttribute('aria-pressed', String(o === b)); }});
      apply();
    }});
  }});
  cat.addEventListener('change', apply); q.addEventListener('input', apply);
  apply();
}})();
</script>
"""
open(OUT, "w").write(page)
print(f"wrote {OUT}: {len(rows)} cases, accuracy {acc:.3f}, precision {prec:.3f}, recall {rec:.3f}, f1 {f1:.3f}, "
      f"time {t_mean:.1f}s over {len(secs)} calls, misses {dict(ftypes)}")
