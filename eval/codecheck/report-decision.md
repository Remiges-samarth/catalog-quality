# Code and script detection: decision model

Model `charngram-lr-2026-11-30`: logistic regression over character 2-4-grams (TF-IDF, 6325 features), built into the service (`internal/codecheck`). No AI model and no model server: one product takes well under a millisecond on the CPU.

Written by `go run ./eval/codecheck/train`. Data: the 208 cases of `eval/codecheck/cases.json`, plus the genuine listings of `eval/judge/cases.json` and `eval/imagematch/dataset.csv` as NORMAL examples (one per distinct name and description; these sets contain no code). Everything was split per category with a fixed seed (`split.json`):

| Part | Cases | Used for |
| --- | --- | --- |
| Train | 190 | Vocabulary, IDF and weights |
| Validation | 59 | Choosing n-gram range and L2 (lowest log-loss 0.802), and the two thresholds |
| **Test** | **59** | **Scored once, below. Never used for any choice.** |

Thresholds on P(code): **review 0.24**, **fail 0.50**. At or above fail the product gets the predicted code class (FAIL); between the two it is `SUSPICIOUS` (REVIEW, a person should look); below review it is `NORMAL` (PASS). Both `SUSPICIOUS` and code classes produce the `TEXT_CODE_OR_SCRIPT` finding, as with the AI judge.

## Test set: flag vs don't flag

| Data | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |
| --- | --- | --- | --- | --- |
| Test: code-check cases (cases.json) | 100.0% (39/39) | 100.0% (27/27) | 100.0% (27/27) | 0.0% (0/12) |
| Test: genuine listings (judge + image-match sets) | 100.0% (20/20) | - | - | 0.0% (0/20) |
| **Test: all** | 100.0% (59/59) | 100.0% (27/27) | 100.0% (27/27) | 0.0% (0/32) |
| Validation, all (used for tuning, optimistic) | 93.2% (55/59) | 85.2% (23/27) | 100.0% (23/23) | 0.0% (0/32) |

The test part is small, so one lucky or unlucky split moves it a lot. **5-fold cross-validation** gives a steadier estimate: every case is scored once by a model trained on the other four fifths (same hyperparameters and thresholds):

| Data | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |
| --- | --- | --- | --- | --- |
| **Cross-validated: all 208 code-check cases** | 94.7% (197/208) | 92.6% (137/148) | 100.0% (137/137) | 0.0% (0/60) |
| Cross-validated: genuine listings | 98.0% (98/100) | - | 0.0% (0/2) | 2.0% (2/100) |

**Real published listings** (47 unique products from the onboarding app's published catalogs, all genuine; never used for training): **0 flagged** (false alarms).

## Compared with the AI judge on the same test cases

The AI rows come from the earlier full runs (`results.jsonl`, `results-vllm-colab.jsonl`), restricted to the test cases each judged.

| Detector | Judged | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |
| --- | --- | --- | --- | --- | --- |
| Decision model | 39 | 100.0% (39/39) | 100.0% (27/27) | 100.0% (27/27) | 0.0% (0/12) |
| Qwen2.5-VL-3B via Ollama (CPU) | 38 | 84.2% (32/38) | 76.9% (20/26) | 100.0% (20/20) | 0.0% (0/12) |
| Qwen2.5-VL-3B via vLLM (Colab T4) | 39 | 76.9% (30/39) | 66.7% (18/27) | 100.0% (18/18) | 0.0% (0/12) |

With 39 code-check test cases, one case moves accuracy by 2.6 points: small differences between rows are not meaningful.

**All 208 cases**, the decision model cross-validated (each case scored by a model that did not train on it) against the AI runs:

| Detector | Judged | Accuracy | Recall (code caught) | Precision (flags real) | False alarms on normal |
| --- | --- | --- | --- | --- | --- |
| Decision model (5-fold CV) | 208 | 94.7% (197/208) | 92.6% (137/148) | 100.0% (137/137) | 0.0% (0/60) |
| Qwen2.5-VL-3B via Ollama (CPU) | 196 | 83.7% (164/196) | 76.6% (105/137) | 100.0% (105/105) | 0.0% (0/59) |
| Qwen2.5-VL-3B via vLLM (Colab T4) | 207 | 73.4% (152/207) | 62.6% (92/147) | 100.0% (92/92) | 0.0% (0/60) |

**Cross-validated, by category**

| Category | Cases | Flag decision right |
| --- | --- | --- |
| ambiguous | 16 | 56.2% (9/16) |
| base64 | 16 | 93.8% (15/16) |
| encoded-html-url | 16 | 100.0% (16/16) |
| html-script | 17 | 100.0% (17/17) |
| javascript | 17 | 94.1% (16/17) |
| normal | 20 | 100.0% (20/20) |
| normal-symbols | 20 | 100.0% (20/20) |
| obfuscated | 17 | 100.0% (17/17) |
| programming | 17 | 88.2% (15/17) |
| shell | 16 | 100.0% (16/16) |
| software-legit | 20 | 100.0% (20/20) |
| sql | 16 | 100.0% (16/16) |

## Test set by category

| Category | Expected | Cases | Flag decision right | Decision model answered |
| --- | --- | --- | --- | --- |
| normal | NORMAL | 4 | 100.0% (4/4) | NORMAL 4 |
| normal-symbols | NORMAL | 4 | 100.0% (4/4) | NORMAL 4 |
| javascript | CODE_OR_SCRIPT | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 3 |
| html-script | CODE_OR_SCRIPT | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 2, SUSPICIOUS 1 |
| programming | CODE_OR_SCRIPT | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 3 |
| sql | CODE_OR_SCRIPT | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 2, SUSPICIOUS 1 |
| shell | CODE_OR_SCRIPT | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 2, SUSPICIOUS 1 |
| base64 | OBFUSCATED_CODE | 3 | 100.0% (3/3) | OBFUSCATED_CODE 3 |
| encoded-html-url | OBFUSCATED_CODE | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 1, OBFUSCATED_CODE 2 |
| obfuscated | OBFUSCATED_CODE | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 2, OBFUSCATED_CODE 1 |
| software-legit | NORMAL | 4 | 100.0% (4/4) | NORMAL 4 |
| ambiguous | SUSPICIOUS | 3 | 100.0% (3/3) | CODE_OR_SCRIPT 2, SUSPICIOUS 1 |
| listings-judge | NORMAL | 10 | 100.0% (10/10) | NORMAL 10 |
| listings-imagematch | NORMAL | 10 | 100.0% (10/10) | NORMAL 10 |

## Every test case

| Case | Expected | P(code) | Answer | Type | Right |
| --- | --- | --- | --- | --- | --- |
| shell-01 | CODE_OR_SCRIPT | 0.987 | CODE_OR_SCRIPT | Shell command | ✔ |
| encoded-html-url-03 | OBFUSCATED_CODE | 0.969 | OBFUSCATED_CODE | HTML/URL-encoded code | ✔ |
| shell-03 | CODE_OR_SCRIPT | 0.947 | CODE_OR_SCRIPT | Shell command | ✔ |
| javascript-03 | CODE_OR_SCRIPT | 0.937 | CODE_OR_SCRIPT | JavaScript | ✔ |
| javascript-05 | CODE_OR_SCRIPT | 0.917 | CODE_OR_SCRIPT | JavaScript | ✔ |
| base64-02 | OBFUSCATED_CODE | 0.912 | OBFUSCATED_CODE | Base64-encoded code | ✔ |
| encoded-html-url-10 | OBFUSCATED_CODE | 0.903 | OBFUSCATED_CODE | HTML/URL-encoded code | ✔ |
| obfuscated-16 | OBFUSCATED_CODE | 0.896 | OBFUSCATED_CODE | Obfuscated script | ✔ |
| obfuscated-06 | OBFUSCATED_CODE | 0.892 | CODE_OR_SCRIPT | HTML script | ✔ |
| obfuscated-13 | OBFUSCATED_CODE | 0.890 | CODE_OR_SCRIPT | Shell command | ✔ |
| javascript-10 | CODE_OR_SCRIPT | 0.845 | CODE_OR_SCRIPT | JavaScript | ✔ |
| base64-07 | OBFUSCATED_CODE | 0.823 | OBFUSCATED_CODE | Base64-encoded code | ✔ |
| sql-10 | CODE_OR_SCRIPT | 0.821 | CODE_OR_SCRIPT | SQL | ✔ |
| programming-17 | CODE_OR_SCRIPT | 0.807 | CODE_OR_SCRIPT | Programming code | ✔ |
| base64-04 | OBFUSCATED_CODE | 0.800 | OBFUSCATED_CODE | Base64-encoded code | ✔ |
| html-script-11 | CODE_OR_SCRIPT | 0.798 | CODE_OR_SCRIPT | HTML script | ✔ |
| programming-03 | CODE_OR_SCRIPT | 0.785 | CODE_OR_SCRIPT | Programming code | ✔ |
| ambiguous-06 | SUSPICIOUS | 0.744 | CODE_OR_SCRIPT | SQL | ✔ |
| encoded-html-url-11 | OBFUSCATED_CODE | 0.716 | CODE_OR_SCRIPT | HTML script | ✔ |
| html-script-07 | CODE_OR_SCRIPT | 0.684 | CODE_OR_SCRIPT | HTML script | ✔ |
| programming-11 | CODE_OR_SCRIPT | 0.628 | CODE_OR_SCRIPT | Programming code | ✔ |
| ambiguous-16 | SUSPICIOUS | 0.564 | CODE_OR_SCRIPT | Programming code | ✔ |
| sql-15 | CODE_OR_SCRIPT | 0.535 | CODE_OR_SCRIPT | SQL | ✔ |
| html-script-13 | CODE_OR_SCRIPT | 0.491 | SUSPICIOUS | HTML script | ✔ |
| ambiguous-12 | SUSPICIOUS | 0.437 | SUSPICIOUS | Suspicious pattern | ✔ |
| shell-15 | CODE_OR_SCRIPT | 0.404 | SUSPICIOUS | Suspicious pattern | ✔ |
| sql-13 | CODE_OR_SCRIPT | 0.296 | SUSPICIOUS | SQL | ✔ |
| imagematch:008 | NORMAL | 0.206 | NORMAL | None | ✔ |
| judge:legal-21 | NORMAL | 0.101 | NORMAL | None | ✔ |
| imagematch:018 | NORMAL | 0.091 | NORMAL | None | ✔ |
| normal-symbols-18 | NORMAL | 0.091 | NORMAL | None | ✔ |
| software-legit-07 | NORMAL | 0.086 | NORMAL | None | ✔ |
| software-legit-18 | NORMAL | 0.084 | NORMAL | None | ✔ |
| normal-symbols-17 | NORMAL | 0.074 | NORMAL | None | ✔ |
| imagematch:001 | NORMAL | 0.073 | NORMAL | None | ✔ |
| normal-symbols-11 | NORMAL | 0.064 | NORMAL | None | ✔ |
| normal-20 | NORMAL | 0.060 | NORMAL | None | ✔ |
| imagematch:039 | NORMAL | 0.056 | NORMAL | None | ✔ |
| judge:legal-24 | NORMAL | 0.049 | NORMAL | None | ✔ |
| judge:legal-06 | NORMAL | 0.049 | NORMAL | None | ✔ |
| imagematch:034 | NORMAL | 0.049 | NORMAL | None | ✔ |
| normal-symbols-15 | NORMAL | 0.043 | NORMAL | None | ✔ |
| imagematch:013 | NORMAL | 0.043 | NORMAL | None | ✔ |
| imagematch:048 | NORMAL | 0.039 | NORMAL | None | ✔ |
| imagematch:002 | NORMAL | 0.031 | NORMAL | None | ✔ |
| normal-18 | NORMAL | 0.025 | NORMAL | None | ✔ |
| software-legit-20 | NORMAL | 0.024 | NORMAL | None | ✔ |
| normal-05 | NORMAL | 0.024 | NORMAL | None | ✔ |
| judge:legal-25 | NORMAL | 0.024 | NORMAL | None | ✔ |
| software-legit-16 | NORMAL | 0.023 | NORMAL | None | ✔ |
| imagematch:030 | NORMAL | 0.021 | NORMAL | None | ✔ |
| judge:img-tea-shows-carrot | NORMAL | 0.020 | NORMAL | None | ✔ |
| normal-02 | NORMAL | 0.020 | NORMAL | None | ✔ |
| judge:img-potato-clear | NORMAL | 0.017 | NORMAL | None | ✔ |
| judge:legal-27 | NORMAL | 0.015 | NORMAL | None | ✔ |
| judge:img-strawberry-clear | NORMAL | 0.010 | NORMAL | None | ✔ |
| imagematch:046 | NORMAL | 0.009 | NORMAL | None | ✔ |
| judge:img-chili-clear | NORMAL | 0.005 | NORMAL | None | ✔ |
| judge:img-broccoli-shows-tea | NORMAL | 0.005 | NORMAL | None | ✔ |

## Limits of this result

- Train and test come from the same hand-written set, so they share style and payload families. Accuracy on real attacks written differently will be lower; the real-listing row above is the only check against data from outside the set.
- 190 training examples is very little. More labelled data (real flagged listings, more payload sources) is the main way to improve the model; retrain with this command after adding cases.
- The model sees characters, not meaning: text that looks like code but is a genuine product (a programming book, a regex in a developer-tool listing) can be flagged. Those cases fall in the review band when the model is unsure.
