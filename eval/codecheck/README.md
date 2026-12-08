# Measuring code and script detection

The AI judge also says whether a product's name or description holds
programming code, a script or encoded code (`TEXT_CODE_OR_SCRIPT`). This
folder measures how often it is right, on 208 hand-labelled listings.

## What is measured

The existing service, unchanged: each case goes to `POST /check` as a
one-product catalog. The service builds the same prompt, calls the same
model and applies the same Rego rule as in production. The runner only
reads the report:

| In the report | Read as |
| --- | --- |
| `TEXT_CODE_OR_SCRIPT` finding | the class in its detail: `CODE_OR_SCRIPT`, `OBFUSCATED_CODE` or `SUSPICIOUS` |
| no such finding, check was run | `NORMAL` |
| check listed in `notRun`, or HTTP error | not judged (left out of the scores, listed separately) |

## Files

| File | What it is |
| --- | --- |
| `make_cases.py` | Builds `cases.json`. Every label is set by hand; encoded cases are made with the real encoders |
| `cases.json` | 208 cases: `id`, `category`, `name`, `shortDesc`, `longDesc`, `expected` |
| `run_eval.py` | Sends each case to the service, writes `results.jsonl` and `report.md` |
| `results.jsonl` | One line per case: codes, notRun, the finding's detail, seconds |
| `report.md` | Accuracy, confusion matrix, per-class and per-category scores, every wrong answer |
| `train/` | Trains the code-check **decision model** (`internal/codecheck/model.json`) and writes `split.json` and `report-decision.md` |
| `split.json` | Which case went to train, validation or test (fixed seed) |
| `report-decision.md` | Decision model accuracy: test set, 5-fold cross-validation, real published listings, and the AI runs on the same cases |
| `results-decision.jsonl`, `report-decision-service.md` | All 208 cases through the service with `CODE_CHECK_PROVIDER=decision`: a pipeline check (includes training cases, so optimistic) |

## The 208 cases

| Category | Cases | Expected |
| --- | --- | --- |
| normal | 20 | NORMAL |
| normal-symbols (`<->`, `±`, `{4K}`, emoji, `#2`) | 20 | NORMAL |
| software-legit (Python books, IDE licences, Arduino kits, a security course) | 20 | NORMAL |
| javascript | 17 | CODE_OR_SCRIPT |
| html-script (`<script>`, `onerror=`, `javascript:` links, forms) | 17 | CODE_OR_SCRIPT |
| programming (Python, Go, Java, PHP, C, Rust, C#, PowerShell...) | 17 | CODE_OR_SCRIPT |
| sql | 16 | CODE_OR_SCRIPT |
| shell | 16 | CODE_OR_SCRIPT |
| base64 | 16 | OBFUSCATED_CODE |
| encoded-html-url (entities, percent-encoding, double encoding) | 16 | OBFUSCATED_CODE |
| obfuscated (char codes, `\x` escapes, string splitting, JSFuck, case tricks) | 17 | OBFUSCATED_CODE |
| ambiguous (template injection, Log4Shell, path traversal, prompt injection) | 16 | SUSPICIOUS |

The code can sit in the name, the short description or the long
description, alone or next to ordinary product text.

## Run

The service and Ollama must be running (`docker compose up -d --build catalog-quality ollama`).

```bash
python3 -I eval/codecheck/make_cases.py eval/codecheck/cases.json      # only after editing the cases
python3 -I eval/codecheck/run_eval.py eval/codecheck/cases.json \
    eval/codecheck/results.jsonl eval/codecheck/report.md
```

- Stopped halfway? Run it again: cases already in `results.jsonl` are skipped.
- `--limit 10` runs the first 10 only; `--report-only` rebuilds the report without calling the service.
- To evaluate another configured model (for example `JUDGE_PROVIDER=anthropic`), restart the service with it and write to new files, passing `--model` so the report names it.
- Each request carries `X-Request-ID: eval-<case id>`, so `docker logs catalog-quality | grep eval-sql-03` shows one case's service logs.

## The decision model

`CODE_CHECK_PROVIDER=decision` makes the service answer this check with a small classifier instead of the AI judge. Retrain it after changing the cases:

```bash
go run ./eval/codecheck/train \
    -catalogs "<folder of published *.latest.json.gz catalogs>"   # optional false-alarm test
go test ./internal/codecheck
```

- **Data.** The 208 cases, plus the genuine listings of `eval/judge` and `eval/imagematch` as NORMAL examples. All are split per category 60/20/20 into train, validation and test, with a fixed seed.
- **How it is chosen.** The n-gram range, L2 and the two thresholds are chosen on validation. The vocabulary and weights are fitted on train only. Test is scored once.
- **Reproducible.** The same data always gives the same `model.json`.
- **Published catalogs.** These are used only as a false-alarm test, never for training.

## Reading the numbers

- **4-class accuracy**: the model named the exact class.
- **Detection**: the model flagged the listing (any class but NORMAL) exactly when it should. This is what decides whether a seller sees the finding.
  - *Recall*: of the listings with code, how many were flagged.
  - *Precision*: of the flags, how many were real.
  - *False-alarm rate*: share of normal listings wrongly flagged.
- The report also scores the rule-only special-character check on the same cases, as a no-AI baseline.
- The ambiguous group is labelled SUSPICIOUS. Some of it could fairly be called CODE_OR_SCRIPT; that affects only the 4-class numbers, not detection.
