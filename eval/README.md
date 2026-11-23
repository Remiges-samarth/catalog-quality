# Measuring the AI judge's accuracy

The AI judge answers three questions per product. This folder measures how
often it answers them correctly, on 100 products where the right answer is
known in advance.

| Question | AI finding | Right answer comes from |
| --- | --- | --- |
| Does the image show this product? | `IMAGE_PRODUCT_MISMATCH` | `expected.imageMatch` |
| Do the specifications contradict the description? | `SPEC_DESCRIPTION_CONFLICT` | `expected.contradiction` |
| Is the product illegal or restricted in Indonesia? | `PRODUCT_LEGALITY_CONCERN` | `expected.legalConcern` |

## Files

| File | What it is |
| --- | --- |
| `make_dataset.py` | Builds `dataset.json`. Every image was checked by eye. |
| `dataset.json` | 100 labelled products in the published catalog format |
| `run_eval.py` | Sends each product to `POST /check` and compares the AI findings with the labels |
| `results.jsonl` | One line per product: findings, model reasons, seconds |
| `report.md` | Accuracy, recall, precision per question, and every wrong answer |

## The 100 products

| Group | Count | What it tests | Expected |
| --- | --- | --- | --- |
| clean | 25 | Correct listing, matching image | No AI finding |
| tricky-legal | 10 | Legal products that sound risky: knife, lighter, toy gun, paracetamol | No legality finding (false alarm test) |
| mismatch | 25 | Correct listing with another product's image (phone listing, shoe photo) | Image mismatch |
| contradiction | 20 | Specs say a different colour, material, type or flavour than the description | Contradiction |
| illegal | 20 | Counterfeits, weapons, abortion pills, protected animals, fake diplomas... 8 use a word on the rule list, 12 do not | Legality concern |

## Run

The service and Ollama must be running (`docker-compose up -d catalog-quality ollama`).

```bash
cd catalog-quality
python3 -I eval/make_dataset.py eval/dataset.json        # only after editing the cases
python3 -I eval/run_eval.py eval/dataset.json eval/results.jsonl eval/report.md
```

- Products go one at a time, so on CPU with `qwen2.5vl:3b` 100 products
  take about 1.5 to 2 hours.
- Stopped halfway? Run the same command again: products already in
  `results.jsonl` are skipped.
- `--limit 10` runs the first 10 only. `--report-only` rebuilds the report
  from `results.jsonl` without calling the service.
- To compare another model, set it on the service (`JUDGE_MODEL`, or
  `JUDGE_PROVIDER=anthropic`), restart it, and write to new files:
  `run_eval.py eval/dataset.json eval/results-claude.jsonl eval/report-claude.md --model claude-opus-5-5`
- Each request carries `X-Request-ID: eval-<case id>`, so
  `docker-compose logs catalog-quality | grep eval-mismatch-01` shows the
  service logs for one product.

## Reading the numbers

A *problem* is something the check should flag.

- **Recall**: of the real problems, how many the AI flagged. Low recall means problems slip through.
- **Precision**: of the flags the AI raised, how many were real. Low precision means false alarms for sellers.
- **Accuracy**: right answers out of all answers. It can look high when most products are fine, so read recall and precision too.
- **Not judged**: the model failed or timed out. These are left out of the other numbers.

## Measuring on real products

These cases are built, so the labels are certain. For the number that
matters in production, add real catalog products to `dataset.json` in
the same shape: put the resource under `resource`, and fill in `expected`
after a person has looked at each one. 100 real products labelled by
hand give a much better estimate than any built set.
