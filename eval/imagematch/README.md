# Image matching accuracy (Qwen2.5-VL 3B)

Measures how accurately the service's **product image matching** check
decides whether a product image matches the product's name and description.

It does not reimplement the check. It imports the service's packages and
runs each case through the same code path as `POST /check`:

| Step | Service code used |
| --- | --- |
| Fetch the image, decode it, resize it to a 448 px JPEG | `media.Inspector.Inspect` (`internal/media/inspect.go`) |
| Ask the model, with the service's prompt, JSON schema, temperature 0 | `judge.NewOllama(...).Judge` (`internal/judge/ollama.go`) |
| Prediction | `Verdict.ImageMatchesProduct`: `true` = MATCH, `false` = MISMATCH |

The prediction is compared with a label a person assigned. No other model
judges the answers.

## Files

| File | What it is |
| --- | --- |
| `dataset.csv` | 150 labelled cases (75 MATCH, 75 MISMATCH) |
| `make_dataset.py` | How `dataset.csv` and the edited images were built, and how they were labelled |
| `images/` | Blurred and darkened copies of the photos (the originals are Unsplash URLs) |
| `main.go`, `recorder.go`, `dataset.go`, `metrics.go` | The evaluation program |
| `results.csv` | Written by a run: one row per case |
| `results-summary.txt` | Written by a run: the summary printed at the end |

## The dataset

| Category | Cases | Expected | Difficulty |
| --- | --- | --- | --- |
| match: correct photo | 59 | MATCH | easy |
| match: blurred photo | 5 | MATCH | hard |
| match: dark photo | 5 | MATCH | hard |
| match: Bahasa listing | 6 | MATCH | medium (Indonesian text only) |
| mismatch: different product | 30 | MISMATCH | easy (phone listing, shoe photo) |
| mismatch: same brand | 5 | MISMATCH | medium (Apple iPhone listing, MacBook photo) |
| mismatch: look-alike | 22 | MISMATCH | hard (tomato vs apple, garlic vs onion, tea vs coffee) |
| mismatch: look-alike blurred | 12 | MISMATCH | very hard |
| mismatch: look-alike dark | 6 | MISMATCH | very hard |

Product types: electronics, fashion, beauty, food and drink, fruit and
vegetables.

**How the labels were made.** Every photo was opened and looked at, and
`make_dataset.py` records what it shows (`PHOTOS`, column `image_shows`).
A case is MATCH when the photo shows the kind of product the listing names,
and MISMATCH when it shows a different kind. This is the same rule the
service's prompt gives the model. Pairs a person could argue about (two
kinds of shoe, coffee beans vs a cup of coffee) were left out. Qwen played
no part in labelling.

**Adding your own cases.** Add rows to `dataset.csv` with the same columns.
`image` can be an `http(s)` URL, a path relative to the CSV's folder, or an
absolute path. Set `expected` only after a person has looked at the image.
Real catalog products labelled by hand estimate production accuracy better
than built cases. Do not rerun `make_dataset.py` after hand edits, because
it overwrites `dataset.csv`.

## Run

Ollama must be running with the model pulled:

```bash
docker-compose up -d ollama
docker-compose exec ollama ollama pull qwen2.5vl:3b
```

Then, from the repository root:

```bash
go run ./eval/imagematch                       # all 150 cases
go run ./eval/imagematch -limit 10             # quick check, first 10
go run ./eval/imagematch -only look-alike      # one group of categories
go run ./eval/imagematch -resume               # continue a stopped run
```

- Cases run one at a time. On a CPU, `qwen2.5vl:3b` takes about 30 s per
  image, so the full set takes about **75 minutes**. The network is needed
  for the Unsplash URLs.
- Ctrl-C stops the run and still prints the summary for the finished cases.
  `-resume` keeps the cases already answered in `results.csv` and retries
  the rest, including failed ones.
- Before the timed cases, one untimed request loads the model into memory
  (`-warmup=false` turns this off), so model load time does not inflate the
  average.

| Flag | Default | |
| --- | --- | --- |
| `-dataset` | `eval/imagematch/dataset.csv` | |
| `-out` | `eval/imagematch/results.csv` | the summary goes next to it as `*-summary.txt` |
| `-ollama` | `$OLLAMA_URL` or `http://localhost:11434` | |
| `-model` | `$JUDGE_MODEL` or `qwen2.5vl:3b` | |
| `-image-side` | `$JUDGE_IMAGE_SIDE` or 448 | must match the service for the numbers to apply to it |
| `-judge-timeout` | `$JUDGE_TIMEOUT_SECONDS` or 180s | |
| `-positive` | `MISMATCH` | class that precision and recall are about |
| `-workers` | 1 | cases sent to Ollama at once (see below) |
| `-limit`, `-only`, `-resume`, `-warmup` | | see above |

**Parallel runs (`-workers N`).** Ollama handles one request at a time
unless the server has `OLLAMA_NUM_PARALLEL` set, so extra workers only
wait in Ollama's queue. On a CPU-only machine, parallel requests also share
the same cores and memory. Measured on a 12-core, 16 GB machine with
`qwen2.5vl:3b`, over 6 cases:

| Ollama | Workers | Time per image |
| --- | --- | --- |
| default (1 slot) | 1 | ~30 s |
| `OLLAMA_NUM_PARALLEL=3` | 1 | 54 s |
| `OLLAMA_NUM_PARALLEL=3` | 3 | 45 s, plus one 180 s timeout |

So keep `-workers 1` on CPU. Raise it only where Ollama has a GPU and
`OLLAMA_NUM_PARALLEL` is at least the worker count, and compare the
"This run ... per image (throughput)" line. With more than one worker, each
case's `inference_ms` includes time spent waiting on the other requests, so
measure single-image latency with `-workers 1`.

Unit tests for the metric maths and the response classification, which do
not need Ollama: `go test ./eval/imagematch`.

## Results CSV

| Column | Meaning |
| --- | --- |
| `expected` | the manual label |
| `predicted` | MATCH / MISMATCH from the model; empty if it gave no valid answer |
| `correct` | YES / NO; empty if not scored |
| `outcome` | TP / TN / FP / FN |
| `status` | `OK`, `INVALID_RESPONSE`, `REQUEST_FAILED`, `IMAGE_FAILED` (below) |
| `inference_ms` | wall time of the service's judge call for this image |
| `ollama_total_ms`, `ollama_load_ms` | Ollama's own timing, and the part spent loading the model |
| `image_prep_ms` | fetching and resizing the image (not counted as inference) |
| `model_reason` | the model's one-line description of the image |
| `model_response` | the model's raw answer, exactly as Ollama returned it |
| `error` | why a case was not scored |

The raw answer is captured by a small pass-through proxy in the evaluation
process (`recorder.go`). The judge talks to the proxy instead of to Ollama,
so `error` messages name the proxy's `127.0.0.1` address rather than the
Ollama URL.

### Cases that are not scored

| Status | What happened | In accuracy / precision / recall? |
| --- | --- | --- |
| `OK` | valid verdict | yes |
| `INVALID_RESPONSE` | Ollama replied, but the answer is not the expected JSON or has no boolean `imageMatchesProduct` | no; counted in strict accuracy as wrong |
| `REQUEST_FAILED` | Ollama unreachable, timed out, HTTP error, or model error | no; counted in strict accuracy as wrong |
| `IMAGE_FAILED` | the image could not be fetched or decoded, so the model was not asked | no. This is a dataset problem: fix or replace the image |

Invalid answers are kept apart on purpose. The service's parser reads a
missing `imageMatchesProduct` as `false`, so scoring them would count
broken output as MISMATCH predictions.

## Reading the summary

The positive class is **MISMATCH**, because the check exists to catch
wrong images.

| | Predicted MISMATCH | Predicted MATCH |
| --- | --- | --- |
| **Expected MISMATCH** | TP: wrong image caught | FN: wrong image missed |
| **Expected MATCH** | FP: correct image flagged (false alarm) | TN: correct image passed |

- **Accuracy** = (TP + TN) / scored cases. Read it with the others: the
  dataset is half MATCH, so a model that always says MATCH scores 50%.
- **Precision** = TP / (TP + FP): when the check flags an image, how often
  it is really wrong. Low precision means sellers get false alarms.
- **Recall** = TP / (TP + FN): of the wrong images, how many it caught. Low
  recall means wrong images go live.
- **F1** = the harmonic mean of precision and recall, as one number.
- **Strict accuracy** counts invalid answers and failed requests as wrong.
  It is the accuracy the service delivers end to end, not only when the
  model answers.
- **Time per image**: average, median, 95th percentile, min and max of the
  judge call. The median is more robust than the average when a few calls
  are slow. The Ollama-reported time should be close to the wall time; a
  large gap points to network or proxy overhead.
- **By category** shows where errors come from. With this model, expect
  "correct photo" and "different product" near 100%, and the look-alike
  groups much lower: the model often describes the image as whatever the
  listing names (a dark lemon photo on an orange listing is described as
  "oranges").

`-positive MATCH` makes MATCH the positive class. The counts swap
(TP↔TN, FP↔FN) and precision and recall then describe how well the model
confirms correct images.

The numbers hold for this dataset, model, prompt and 448 px image size.
Change any of them (`JUDGE_IMAGE_SIDE`, `JUDGE_MODEL`, the prompt in
`internal/judge/judge.go`) and rerun to compare. Write each run to its own
file, for example `-out eval/imagematch/results-768px.csv`.
