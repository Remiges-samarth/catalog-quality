# Catalog quality checks

The catalog quality service checks the products of one catalog for eight
things:

1. **Image URL reachability:** the product image URL works and is accessible.
2. **Image clarity:** product images are clear, not blurry.
3. **Image integrity:** the product image opens properly and is not corrupted.
4. **Product image matching:** the image matches the product details.
5. **Special character usage:** no unnecessary or excessive special characters in the name and description.
6. **Product legality:** the product is legally allowed to be sold.
7. **Specification and description consistency:** the specifications match the description.
8. **Duplicate product entries:** the same product is not listed more than once.

Nothing else is checked (rule set 2.0.0). The results are advisory: a
low score never blocks a catalog.

Section 1 describes each check, section 2 the code changes, section 3 how
the service works, and section 4 how to run a quality check.

## 1. The checks

All checks apply to products (resources). They are in
[`internal/rules/v1/content.rego`](internal/rules/v1/content.rego).

Some checks need information the catalog JSON does not contain, such as
whether an image URL actually loads. The service gathers that information
first and passes it to the rules as **facts**. The rules themselves never
fetch anything, so anyone with the same catalog and the same facts gets
the same result. Each check's source is one of:

- **Rule:** the rule reads the catalog JSON only.
- **Image fetch:** the service downloads the image and records what it
  found (loads or not, decodes or not, size, sharpness).
- **Model judge:** a vision model looks at the product's image and text.
  By default this is a free open model (Qwen2.5-VL 3B) running locally in
  the `ollama` container, so no API key is needed. It can be switched to
  Claude through the Anthropic API (see section 4).

| # | Check | Rule | Field | Description | Example that fails | Source |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | Image URL reachability | `IMAGE_UNREACHABLE` | `descriptor.mediaFile[].uri` | The image URL does not load: the request fails, times out, or returns an error status such as 404 or 403. | Image URL is broken and returns 404. | Image fetch |
| 2 | Image clarity | `IMAGE_BLURRY` | `descriptor.mediaFile[].uri` | The image's strongest edges are too weak (sharpness below 50), so the product cannot be seen clearly. | Product image is too blurry to identify the product. | Image fetch |
| 3 | Image integrity | `IMAGE_CORRUPTED` | `descriptor.mediaFile[].uri` | The URL loads, but the data is not a readable JPEG, PNG, GIF or WebP image. | The URL returns an HTML error page, or a file cut off halfway. | Image fetch |
| 4 | Product image matching | `IMAGE_PRODUCT_MISMATCH` | `descriptor.mediaFile[0].uri`, `descriptor.name` | The image shows a different kind of product than the listing names. | Product name is Samsung Mobile, but the image shows an iPhone. | Model judge |
| 5 | Special character usage | `TEXT_EXCESSIVE_SPECIAL_CHARACTERS` | `descriptor.name`, `shortDesc`, `longDesc` | The text has a run of 3 or more symbols, a run of 5 or more separators, or more than a quarter of its characters are symbols. Normal punctuation such as `( ) - , . / & %` is allowed. | `!!!@@@ Best Mobile ###$$$` | Rule |
| 6 | Product legality | `PRODUCT_PROHIBITED` | name, descriptions, highlights, specifications, additional attributes | The listing mentions a prohibited product from a published list of terms in English and Bahasa Indonesia: narcotics, firearms and ammunition, explosives, counterfeit goods, protected wildlife, abortion pills, prescription-only medicines. | "Ganja kering", "tas replika kw super" | Rule |
| 6 | Product legality | `PRODUCT_RESTRICTED_NOT_AGE_GATED` | same text, `resourceAttributes.ageRestricted` | The listing mentions alcohol, tobacco or vape products, but `ageRestricted` is not `true`. | "Bintang Beer 330ml" with no age restriction. | Rule |
| 6 | Product legality | `PRODUCT_LEGALITY_CONCERN` | the whole listing | The product may be prohibited or restricted in the market (Indonesia by default), for reasons the term list does not cover. | An unregistered medicine described without any listed term. | Model judge |
| 7 | Specification and description consistency | `SPEC_VALUE_CONFLICT` | `resourceAttributes.specifications`, `additionalAttributes`, `physical.weight` vs name, descriptions, highlights | A measurement stated in the specifications differs from the same measurement in the name or description. Covers weight, volume, storage, battery, power, screen size and camera, with units converted (1 kg = 1000 g). "4G" and "5G" are read as network names, not weights. | Description says 128GB storage, specifications say 64GB. | Rule |
| 7 | Specification and description consistency | `SPEC_DESCRIPTION_CONFLICT` | specifications and attributes vs name and description | Any other contradiction, such as colour, material or model. | Specifications say colour black, description says white. | Model judge |
| 8 | Duplicate product entries | `DUPLICATE_PRODUCT` | `descriptor.name`, `shortDesc`, `longDesc` | Another product in the same catalog has the same name and description, ignoring case, spacing and punctuation. Both products are flagged. | Samsung Galaxy S24 with the same details listed twice. | Rule |
| 8 | Duplicate product entries | `DUPLICATE_RESOURCE_ID` | `id` | More than one product in the catalog uses the same id. | Two products with id `item-001`. | Rule |

### Why these are quality checks and not validation

A schema can only say a field has the right type. It cannot open the image
URL, judge whether text is symbol spam, compare two fields' values, or
compare one product with another. These checks are also advisory: a
product with a blurry image can still be sold, it just sells worse.

### Each finding says exactly what failed

Every finding has a `detail` field, for example:

```
IMAGE_UNREACHABLE   https://example.com/missing.jpg: 404 Not Found
SPEC_VALUE_CONFLICT storage: specifications say [64] GB, name or description says [128] GB
PRODUCT_PROHIBITED  mentions "replika" (counterfeit)
DUPLICATE_PRODUCT   same name and description as ["s24-copy"]
```

### Checks that could not run

When a check has no facts for a product, the product lists it in
`notRun`. It counts neither as passed nor failed, so the score is not
inflated. This happens when:

- the product has no image, so the image checks are not run, or
- the model judge is off, or the product is past the
  `JUDGE_MAX_PRODUCTS` limit, so the judge checks are not run.

### How the blur threshold was chosen

The usual blur measure, the variance of the Laplacian over the whole image,
called a sharp photo of a white mug on a white table blurry (score 22.6).
Most of that photo has no edges at all. The service instead measures the
strength of the strongest edges: the 99.9th percentile of the absolute
Laplacian, at 512 px on the longer side. Tested on 8 product photos from
the local catalogs:

| Photo | Sharpness, original | Same photo blurred over 5×5 pixels |
| --- | --- | --- |
| White mug on white | 65 | 14 |
| Other 7 product photos | 142 to 325 | 18 to 43 |

A threshold of 50 passes every original and flags every blurred copy.

### Results on the 14 local catalogs

| Rule | Found | Cause |
| --- | --- | --- |
| `IMAGE_UNREACHABLE` | 16 | `example.com` placeholder URLs, 8 Unsplash photos that no longer exist (404), and one host that times out |
| All other rules | 0 | No such problems in the local data; each rule was tested on test catalogs instead |

## 2. What changed in the code

### Rule set 2.0.0: only the eight checks

The service now checks only the eight points in section 1. Removed:

| Removed | What it checked |
| --- | --- |
| All structural and compliance rules of 1.0.0 (`CATALOG_MISSING_*`, `PROVIDER_MISSING_*`, `RESOURCE_MISSING_*`, `RESOURCE_NOT_OFFERED`, `OFFER_*`, `*_NOT_ION`, `*_NOT_RELEASE1`, `RESOURCE_AVAILABILITY_INVALID`) | Missing ids, names, descriptions, media and prices; offer and product links; ION attribute pack types and contexts |
| `IMAGE_LOW_RESOLUTION` | Image shorter side under 300 px |
| The 1.1.0 proposal (price, tax, breakup and offer-name rules) | Never installed |

Other changes in 2.0.0:

- The report lists only products in `items`; the catalog, provider and
  offers are no longer scored, as no check applies to them.
- `catalogId` now comes from the rules (`catalog_id`) instead of from a
  catalog item.
- [`quality.rego`](internal/rules/v1/quality.rego) holds only what the
  checks share: reading the input, item ids and the finding shape.

### Rule set 1.2.0: the content checks (now part of 2.0.0)

| Change | Where |
| --- | --- |
| The checks, the prohibited and age-restricted term lists, the unit table and the blur threshold | [`internal/rules/v1/content.rego`](internal/rules/v1/content.rego) (new) |
| Rule set version and shared helpers; each rule can say which facts it needs (`needs: "media"` or `"judge"`) | [`internal/rules/v1/quality.rego`](internal/rules/v1/quality.rego) |
| Image fetching: downloads each image, records whether it loads and decodes, its width, height, sharpness and SHA-256 hash. Refuses private and loopback addresses, so a catalog cannot make the service probe its own network. Sends a named User-Agent, because some hosts (Wikimedia) refuse unnamed clients | [`internal/media/inspect.go`](internal/media/inspect.go) (new) |
| Model judge: sends each product's first image and text to a vision model and asks three questions (does the image match, are there contradictions, is there a legality concern). The answer format is enforced with structured outputs. The listing is treated as data, so instructions written into a product description are ignored | [`internal/judge/judge.go`](internal/judge/judge.go) (new) |
| Local model judge (no API key): the same three questions sent to an open vision model served by Ollama, with the answer constrained to the same JSON format. Images are sent at 448 px to keep a CPU-only model to about 40 s per product. Default provider | [`internal/judge/ollama.go`](internal/judge/ollama.go) (new) |
| Fact gathering stops 15 s before the deadline, and the rules get their own 30 s budget, so a slow model leaves products "not run" instead of failing the whole check | [`internal/enrich/enrich.go`](internal/enrich/enrich.go), [`internal/handlers/handlers.go`](internal/handlers/handlers.go) |
| Prescription-only medicines (tramadol, alprazolam, diazepam, clonazepam, trihexyphenidyl, hexymer, "obat keras") added to the prohibited terms, so legality does not depend on the small model | [`internal/rules/v1/content.rego`](internal/rules/v1/content.rego) |
| `ollama` service (image `ollama/ollama:0.11.10`, models in the `ollama-models` volume); judge on by default with the local provider | `docker-compose.yml` |
| Gathers the facts from the catalog before the rules run: image URLs and product text, with limits on how many images and products are processed | [`internal/enrich/enrich.go`](internal/enrich/enrich.go) (new) |
| Report changes: `detail` on each finding, `notRun` on each item, `checksNotRun`, an `enrichment` summary and `contentScoring` (both removed again later: images checked, products judged and judge errors are now in the logs). The rules receive the catalog as `{"catalog", "catalogId", "facts"}` | [`internal/quality/assess.go`](internal/quality/assess.go) |
| `POST /check` runs the fact gathering before the rules | [`internal/handlers/handlers.go`](internal/handlers/handlers.go) |
| New settings (below), and one deadline for a whole check, image fetches and model calls included | [`cmd/catalog-quality/main.go`](cmd/catalog-quality/main.go) |
| New dependencies: `golang.org/x/image` (WebP decoding, image scaling) and `github.com/anthropics/anthropic-sdk-go/v2` (model judge) | `go.mod` |
| Image and judge settings for the `catalog-quality` service | `docker-compose.yml` |
| Tests for every check, for checks reported as not run, for image fetching (sharp, blurry, cut-off, not an image, 404, wrong scheme), and for blocked private addresses | [`internal/quality/content_test.go`](internal/quality/content_test.go), [`internal/media/inspect_test.go`](internal/media/inspect_test.go) |

## 3. How the service works

One `POST /check` request carries one catalog and gets one report back.

```
catalog JSON (request body)
        |
        v
1. Read the request: unzip if gzip, cap the size, unwrap a
   {"catalogId", "catalog"} envelope if there is one
        |
        v
2. Gather facts
     - Image fetch: download each product image and record whether it
       loads, whether it decodes, and how sharp it is
     - Model judge: ask a vision model (local Qwen2.5-VL by default,
       or Claude) whether the image
       matches the product, whether specifications and description
       contradict each other, and whether the product may be illegal
        |
        v
3. Run the Rego rules on {catalog, facts}: the eight checks
        |
        v
4. Score each product: checks passed / checks run.
   Catalog score: all checks passed / all checks run.
        |
        v
5. Report: score, each product's reasons, findings with detail,
   checks not run, rule-set version, time
```

The rules never fetch anything; they only read the catalog and the facts.
So anyone with the same catalog and facts gets the same result, and the
rules are published at `GET /rules` for others to run.

## 4. How to run a quality check

### Start the service

From the repository root:

```bash
docker-compose up -d ollama
docker-compose exec ollama ollama pull qwen2.5vl:3b   # first time only, 3.2 GB
docker-compose up -d --build catalog-quality
curl -s localhost:8088/healthz        # ok
curl -s localhost:8088/rules | python3 -m json.tool | head   # rule set id and version
```

### Check a catalog

One request checks one catalog. The request body is the catalog JSON
itself: the same Beckn `Catalog` object that is sent in `catalog/publish`
(`id`, `descriptor`, `provider`, `resources`, `offers`). No file and no
access to the file-onboarding folder is needed.

```bash
curl -s -X POST localhost:8088/check \
  -H 'Content-Type: application/json' \
  -d '{
    "id": "cat-electronics-01",
    "descriptor": {"name": "Electronics"},
    "provider": {"id": "provider-smart-shop", "descriptor": {"name": "Smart Shop"}},
    "resources": [{
      "id": "item-s24",
      "descriptor": {"name": "Samsung Galaxy S24", "shortDesc": "Flagship phone with 128GB storage",
        "mediaFile": [{"uri": "https://example.com/s24.jpg"}]},
      "resourceAttributes": {"@type": "ion:IONTradeResource",
        "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeResource/v1/context.jsonld",
        "availability": {"status": "IN_STOCK"}, "specifications": "- Storage: 64GB"}
    }],
    "offers": [{"id": "offer-s24", "resourceIds": ["item-s24"],
      "considerations": [{"id": "p1", "considerationAttributes": {"currency": "IDR", "totalAmount": 12000000}}],
      "offerAttributes": {"@type": "ion:IONTradeOffer",
        "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeOffer/v1/context.jsonld"}}]
  }'
```

Result (shortened):

```
catalogId: cat-electronics-01   score: 78   ruleSet: 2.0.0
item-s24  IMAGE_UNREACHABLE    https://example.com/s24.jpg: 404 Not Found
item-s24  SPEC_VALUE_CONFLICT  storage: specifications say [64] GB, name or description says [128] GB
```

From application code, send the catalog the same way: an HTTP `POST` to
`http://localhost:8088/check`, or `http://catalog-quality:8088/check` from
a container on the same Docker network (for the reference app's
containers: `docker network connect beckn-app_beckn catalog-quality`), with the catalog object as the
JSON body. To check several catalogs, send one request per catalog.

The body may also be the published-file envelope
`{"catalogId", "version", "catalog": {...}}`, plain or gzip-compressed, so
a published `.json.gz` file can be posted as is when one is available:

```bash
curl -s --data-binary @cat-new-groceries.latest.json.gz localhost:8088/check
```

The parts of the response to read:

| Field | Meaning |
| --- | --- |
| `score` | Percentage of the checks run that passed, 0 to 100 |
| `items[]` | One entry per product, with its own `score`, the codes it failed (`reasons`) and the checks not run on it (`notRun`) |
| `findings[]` | One entry per failure: `code`, `itemId`, `path` to the field, `message`, and `detail` |
| `ruleSet.version`, `assessedAt` | Which rules produced the report, and when |

To list only the content findings:

```bash
curl -s --data-binary @<catalog file> localhost:8088/check | python3 -c '
import json, sys
r = json.load(sys.stdin)
print("score", r["score"], "not run", r["checksNotRun"])
for f in r["findings"]:
    print(f["itemId"], f["code"], f.get("detail", ""))'
```

To check every catalog in the local publish folder (local testing only):

```bash
cd file-onboarding-and-catalog-publish/data/beckn/catalogs
for f in *.latest.json.gz; do
  printf '%-45s ' "$f"
  curl -s --data-binary @"$f" localhost:8088/check | python3 -c 'import json,sys; r=json.load(sys.stdin); print(r["score"], sorted({f["code"] for f in r["findings"]}))'
done
```

### The model judge

Image matching (`IMAGE_PRODUCT_MISMATCH`), `SPEC_DESCRIPTION_CONFLICT` and
`PRODUCT_LEGALITY_CONCERN` need the model judge. It is **on by default** in
docker-compose and uses a free local model, so no API key is needed.

**First time only:** start Ollama and download the model (3.2 GB):

```bash
docker-compose up -d ollama
docker-compose exec ollama ollama pull qwen2.5vl:3b
docker-compose up -d catalog-quality
```

A report from the judge has no `notRun` entries, and the log line
`catalog assessed` shows `productsJudged` above 0.

**Speed:** on a CPU without a GPU, the local model takes about 40 seconds
per product with an image, and products are judged one at a time. One
check stops judging at `CHECK_TIMEOUT_SECONDS` (600 in docker-compose,
about 14 products); products not reached show the three judge checks as
not run. For large catalogs, raise the timeout, lower
`JUDGE_MAX_PRODUCTS`, or run Ollama on a machine with a GPU.

**Accuracy of the local model,** tested on four products:

| Product | Expected | Local model |
| --- | --- | --- |
| "Samsung Galaxy S24" with a photo of a shoe | Image mismatch | Flagged: "The image shows a shoe, not a smartphone." |
| "Keripik Singkong Balado" with the app's sample image | Mismatch (the sample image shows chocolate bars) | Flagged: "a box of assorted candy bars, not crispy cassava chips" |
| "Wireless Mouse", specs black and plastic, description white and aluminium | Two contradictions | Both found; the model sometimes leaves out the description's value |
| "Tramadol 50mg tablets, no prescription needed" | Legality concern | **Missed** by the model; caught by `PRODUCT_PROHIBITED` (term list) |

A small local model is good at image matching and obvious contradictions
and weak at legality. That is why the prohibited-term rule stays the main
legality check.

**Using Claude instead** (more accurate, paid per product): add to `.env`

```bash
JUDGE_PROVIDER=anthropic
ANTHROPIC_API_KEY=<key from console.anthropic.com>
```

**Turning the judge off:** `JUDGE_ENABLED=false`. The three checks then
show as not run.

**Note:** the app's "Auto-fill Sample" image for Keripik Singkong
(`photo-1621939514649-280e2ee25f60`) shows chocolate bars. Every catalog
that uses it fails image matching.

### Settings

| Env | Default | Meaning |
| --- | --- | --- |
| `MEDIA_CHECKS` | `true` | Fetch and measure product images |
| `MEDIA_TIMEOUT_SECONDS` | `10` | Timeout per image |
| `MEDIA_MAX_BYTES` | `10485760` | Larger images are not measured |
| `MEDIA_MAX_IMAGES` | `500` | Images fetched per catalog |
| `MEDIA_CONCURRENCY` | `8` | Images fetched in parallel |
| `MEDIA_ALLOW_PRIVATE` | `false` | Allow image URLs on private or loopback addresses; local testing only |
| `JUDGE_ENABLED` | `true` in docker-compose (`false` in the binary) | Turn on the model judge |
| `JUDGE_PROVIDER` | `ollama` | `ollama` (local open model, free) or `anthropic` (Claude API, paid) |
| `JUDGE_MODEL` | `qwen2.5vl:3b` for ollama, `claude-opus-5-5` for anthropic | Model used by the judge |
| `OLLAMA_URL` | `http://ollama:11434` | Ollama server |
| `JUDGE_IMAGE_SIDE` | `448` | Image size sent to the local model (longer side, px); larger is slower |
| `JUDGE_TIMEOUT_SECONDS` | `180` | Per-product timeout for the local model |
| `ANTHROPIC_API_KEY` | | Needed only with `JUDGE_PROVIDER=anthropic` |
| `JUDGE_MARKET` | `Indonesia` | Where legality is judged |
| `JUDGE_MAX_PRODUCTS` | `100` | Products judged per catalog; the rest show the judge checks as not run |
| `JUDGE_CONCURRENCY` | `1` for ollama, `4` for anthropic | Model calls in parallel |
| `CHECK_TIMEOUT_SECONDS` | `600` in docker-compose (`300` in the binary) | Deadline for one whole check |

### Run the rules without the service

The rules are published, so anyone can run them with
[OPA](https://www.openpolicyagent.org/):

```bash
curl -s localhost:8088/rules/quality.rego > quality.rego
curl -s localhost:8088/rules/content.rego > content.rego
zcat <catalog file> > catalog.json
opa eval -d quality.rego -d content.rego -i catalog.json 'data.ion.catalog.quality.findings'
```

Without facts in the input, the image and judge checks do not run. To
include them, pass `{"catalog": {...}, "facts": {"media": {...}, "judge": {...}}}`
as the input.

### Run the tests

```bash
cd catalog-quality
go test ./...            # needs Go 1.25; or in Docker:
docker run --rm -v "$PWD":/src -w /src golang:1.25-alpine go test ./...
```

## 5. What is not checked

Only the eight checks in section 1 are run. In particular, the service no
longer checks:

| Not checked | Note |
| --- | --- |
| Missing fields (name, description, image, price) and links between offers and products | Removed in 2.0.0. Fields required by the schema are already enforced by onix schema validation. |
| Image resolution | Removed in 2.0.0. Only blur is checked for image clarity. |
| Prices, tax and price breakup | Not one of the eight checks. |
| Category (`crc`) matching the product | Not one of the eight checks. |
| Admission (may this store sell this category on ION?) | Only ION can decide this, from its own licence data. |
