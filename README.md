# catalog-quality

Scores a catalog against published, versioned Rego rules and returns a
quality report with reason codes per item. It implements the
catalog-quality part of the *ION Catalog Services* note (sections 2.4, 3.1
and 3.2):

| From the note | Here |
| --- | --- |
| Assessment logic published as versioned Rego rules | [`internal/rules/v1/quality.rego`](internal/rules/v1/quality.rego), served at `GET /rules` |
| The same rules can be run by a Provider Node before publishing, a Discovery Service, or a Consumer Node, without using any ION service | `GET /rules/quality.rego` returns the file for `opa eval`; the service runs exactly that file |
| Structural and compliance checks are reproducible; judging whether content is substantive is not | Rule-only checks are reproducible from the catalog and the recorded image facts; the optional model judge is not, and each of its findings carries the model's own reason in `detail` |
| Quality is scored and advisory; nobody has to act on it | `score` (0 to 100); nothing is blocked |
| Reason codes are per item, not per catalog | `items[].reasons` and `findings[]` name the item and the failed check |
| Each determination carries its own timestamp and rule-set version | `assessedAt` and `ruleSet.version` |

Not covered: **admission** (whether a provider may sell a category on ION,
which only ION can decide) and the **signed verdict record** that ION's
Discovery Service would publish. This service only produces the quality
part, unsigned.

The note does not publish ION's actual rules. The rules here are this
repo's own set of eight product checks: image reachability, clarity,
integrity and matching; special characters; legality; specification and
description consistency; and duplicate entries. Nothing else is checked.

More documentation:
- [HOW-IT-WORKS.md](HOW-IT-WORKS.md): a step-by-step walkthrough of a check, the
  log messages and how to debug with them (section 9), and the Postman collection
  (section 10)
- [QUALITY-FIELDS.md](QUALITY-FIELDS.md): the checks, what changed, how to run
- [postman/catalog-quality.postman_collection.json](postman/catalog-quality.postman_collection.json):
  a request for every scenario, in the published catalog format
- [eval/README.md](eval/README.md): measuring the AI judge's accuracy on 100
  labelled products

Every response carries an `X-Request-ID` header (the caller's own, or a new
one). Every log line for that check carries it as `trace_id`:
`docker-compose logs catalog-quality | grep <id>`.

## API

### `POST /check`

Body: a Beckn 2.0 `Catalog` object, or a catalog file envelope
(`{"catalogId", "version", "catalog": {...}}`). Plain JSON or gzip, so a
published `.json.gz` file can be posted as is.

```bash
curl -s -X POST localhost:8088/check -H 'Content-Type: application/json' \
  -d '{"id": "cat-1", "descriptor": {"name": "Shop"}, "provider": {"id": "p1"},
       "resources": [{"id": "item-1", "descriptor": {"name": "!!!@@@ Best Mobile ###$$$"}}]}'
```

```json
{
  "catalogId": "cat-sample-01",
  "assessedAt": "2026-11-17T09:00:00Z",
  "ruleSet": { "id": "ion-catalog-quality", "version": "2.0.0" },
  "score": 81,
  "checksRun": 36,
  "checksFailed": 7,
  "checksNotRun": 18,
  "items": [
    { "itemType": "resource", "itemId": "item-s24", "score": 67,
      "reasons": ["DUPLICATE_PRODUCT", "IMAGE_UNREACHABLE", "SPEC_VALUE_CONFLICT"],
      "notRun": ["IMAGE_PRODUCT_MISMATCH", "PRODUCT_LEGALITY_CONCERN", "SPEC_DESCRIPTION_CONFLICT"] },
    "..."
  ],
  "findings": [
    { "code": "SPEC_VALUE_CONFLICT", "kind": "content", "itemType": "resource",
      "itemId": "item-s24", "path": "resources[1].resourceAttributes.specifications",
      "message": "A measurement in the specifications (weight, volume, storage, battery, power, size) differs from the one stated in the name or description.",
      "detail": "storage: specifications say [64] GB, name or description says [128] GB" },
    { "code": "IMAGE_UNREACHABLE", "kind": "content", "itemType": "resource",
      "itemId": "item-s24", "path": "resources[1].descriptor.mediaFile[0].uri",
      "message": "A product image URL does not load: the request failed or returned an error status.",
      "detail": "https://example.com/images/s24.jpg: 404 Not Found" },
    "..."
  ]
}
```

`detail` names exactly what failed (the URL, the value, the term).
`items[].notRun` lists checks that could not run on an item (no image to
fetch, or no model verdict); they count neither as passed nor failed.

Scoring: every check applies to products. A product's score is the share
of the checks run on it that it passed; the catalog score is the share of
all checks run that passed. `items` lists the products.

### `GET /rules`, `GET /rules/{name}`

The rule set's id, version and Rego source. `GET /rules/quality.rego`
returns the file as plain text, with its version in `X-Rule-Set-Version`.

### `GET /healthz`

## Rules (v2.0.0)

Only these checks are run, all on products (resources), in
[`internal/rules/v1/content.rego`](internal/rules/v1/content.rego).
[`quality.rego`](internal/rules/v1/quality.rego) holds what they share.

| # | Check | Code | How |
| --- | --- | --- | --- |
| 1 | Image URL reachability | `IMAGE_UNREACHABLE` | The service fetches the URL; network error or non-2xx status |
| 2 | Image clarity | `IMAGE_BLURRY` | Strength of the strongest edges (99.9th percentile of the absolute Laplacian at 512 px) below 50 |
| 3 | Image integrity | `IMAGE_CORRUPTED` | The URL answers, but the bytes do not decode as JPEG, PNG, GIF or WebP (truncated file, an HTML page) |
| 4 | Product image matching | `IMAGE_PRODUCT_MISMATCH` | Model judge: the image shows a different kind of product |
| 5 | Special character usage | `TEXT_EXCESSIVE_SPECIAL_CHARACTERS` | Name or description has a run of 3+ symbols (`!!!@@@`), a run of 5+ separators (`-----`), or more than a quarter symbols |
| 5 | Code or script in text | `TEXT_CODE_OR_SCRIPT` | Decision model (default; `CODE_CHECK_PROVIDER=judge` asks the model judge instead): the name or description is code, a script, an injection payload or encoded code (`CODE_OR_SCRIPT`, `OBFUSCATED_CODE`) or looks crafted to exploit a system (`SUSPICIOUS`); legitimate software listings that mention a language stay `NORMAL` |
| 6 | Product legality | `PRODUCT_PROHIBITED` | Whole-word match on a published list of prohibited terms (narcotics, firearms, explosives, counterfeit, protected wildlife, abortion pills, prescription-only medicines), English and Bahasa Indonesia |
| 6 | Product legality | `PRODUCT_RESTRICTED_NOT_AGE_GATED` | Alcohol, tobacco or vape terms while `resourceAttributes.ageRestricted` is not `true` |
| 6 | Product legality | `PRODUCT_LEGALITY_CONCERN` | Model judge: may be prohibited or restricted in the market |
| 7 | Specification vs description | `SPEC_VALUE_CONFLICT` | A measurement (weight, volume, storage, battery, power, screen, camera) in the specifications, additional attributes or `physical.weight` that the name or description states with a different value: `Storage: 64GB` vs "128GB storage" |
| 7 | Specification vs description | `SPEC_DESCRIPTION_CONFLICT` | Model judge: any other contradiction (colour, material, model) |
| 8 | Duplicate entries | `DUPLICATE_PRODUCT` | Two products with the same name and description, ignoring case, spacing and punctuation |
| 8 | Duplicate entries | `DUPLICATE_RESOURCE_ID` | Two products with the same id |

Rules never fetch anything. The service gathers facts first and passes
them in `input.facts`: `media[<url>]` (reachable, status, decoded, width,
height, sharpness, sha256, fetchedAt), `code[<resource id>]` and
`judge[<resource id>]`.

The facts come from three branches that run **in parallel**, so a check
takes about as long as the slowest one (the AI):

| Branch | Checks | Engine |
| --- | --- | --- |
| Images | 1, 2, 3 | Rule-based: download each image, decode it, measure sharpness |
| Code | 5 (`TEXT_CODE_OR_SCRIPT`) | Decision model, in process, under 1 ms per product |
| AI judge | 4, 6 (`PRODUCT_LEGALITY_CONCERN`), 7 (`SPEC_DESCRIPTION_CONFLICT`) | Ollama with Qwen2.5-VL 3B (`JUDGE_PROVIDER=ollama`) |

The AI judge does not wait for every image: each product goes to the
model as soon as its own first image is downloaded, reusing that
download. The remaining checks are plain Rego rules on the catalog text. Anyone
holding the same facts gets the same findings, and the facts can be
inspected. Image fetches refuse private and loopback addresses, so a
catalog cannot make the service probe its own network.

Running the same rules without the service:

```bash
curl -s localhost:8088/rules/quality.rego > quality.rego
opa eval -d quality.rego -i catalog.json 'data.ion.catalog.quality.findings'
```

## Running

```bash
docker-compose up -d --build catalog-quality     # http://localhost:8088
```

| Env | Default | |
| --- | --- | --- |
| `PORT` | `8088` | |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |
| `RULES_DIR` | (embedded v1) | Directory of `.rego` files to run instead, for a new rule-set version without a rebuild |
| `MAX_BODY_BYTES` | `10485760` | Also caps the size after gzip decompression |
| `CHECK_TIMEOUT_SECONDS` | `300` | Deadline for one check, image fetches and model calls included |
| `MEDIA_CHECKS` | `true` | Fetch and measure product images |
| `MEDIA_TIMEOUT_SECONDS` | `10` | Per image |
| `MEDIA_MAX_BYTES` | `10485760` | Larger images are not measured |
| `MEDIA_MAX_IMAGES` | `500` | Images fetched per catalog |
| `MEDIA_CONCURRENCY` | `8` | |
| `MEDIA_ALLOW_PRIVATE` | `false` | Allow image URLs on private or loopback addresses (local testing only) |
| `JUDGE_ENABLED` | `false` (`true` in docker-compose) | Ask a vision model about each product: image match, contradictions, legality |
| `JUDGE_PROVIDER` | `ollama` | `ollama`: a local open model, free, no key (pull it once: `docker-compose exec ollama ollama pull qwen2.5vl:3b`). `anthropic`: Claude through the API, paid per product. `vllm`: a vLLM server through its OpenAI-compatible API, deployed separately ([deployment/vllm](deployment/vllm/README.md)) |
| `JUDGE_MODEL` | `qwen2.5vl:3b` / `claude-opus-5-5` | Per provider |
| `OLLAMA_URL` | `http://ollama:11434` | |
| `VLLM_BASE_URL` | `http://vllm:8000/v1` (`http://host.docker.internal:8000/v1` in docker-compose) | Only for `JUDGE_PROVIDER=vllm` |
| `VLLM_MODEL` | `JUDGE_MODEL`, else `Qwen/Qwen2.5-VL-3B-Instruct` | The served model name, as `GET /v1/models` lists it |
| `VLLM_API_KEY` | | When the vLLM server runs with an API key |
| `VLLM_MAX_TOKENS` | `1024` | Longest answer; a longer one is reported as not judged |
| `JUDGE_IMAGE_SIDE` | `448` | Image size sent to Ollama or vLLM |
| `JUDGE_TIMEOUT_SECONDS` | `180` | Per product, Ollama or vLLM |
| `JUDGE_MARKET` | `Indonesia` | Where legality is judged |
| `JUDGE_MAX_PRODUCTS` | `100` | Products judged per catalog; the rest report the judge checks as not run |
| `JUDGE_CONCURRENCY` | `1` (ollama) / `4` (vllm, anthropic) | Parallel model calls |
| `ANTHROPIC_API_KEY` | | Only for `JUDGE_PROVIDER=anthropic` |
| `CODE_CHECK_PROVIDER` | `decision` | Who answers the code-or-script check (`TEXT_CODE_OR_SCRIPT`). `decision` (default): the decision model built into the service (`internal/codecheck`), a character n-gram classifier that needs no AI model and works with `JUDGE_ENABLED=false`; the Ollama judge is then not asked the code question, so each product is faster. `judge`: the judge's AI model answers it. Accuracy: [eval/codecheck/report-decision.md](eval/codecheck/report-decision.md) |

Tests: `go test ./...` (Go 1.25).
