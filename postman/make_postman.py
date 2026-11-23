"""Builds the Postman collection for catalog-quality.

Every catalog body follows the published catalog file format
({catalogId, version, catalog: {id, bppId, bppUri, isActive, descriptor,
provider, resources, offers, validity}}), taken from
file-onboarding-and-catalog-publish/data/beckn/catalogs/*.json.gz.
"""
import copy
import gzip
import json
import sys

PUBLISHED = sys.argv[1]
OUT = sys.argv[2]

IMG = {
    "cake": "https://images.unsplash.com/photo-1578985545062-69928b1d9587?w=800",
    "cake_blurred": "https://images.unsplash.com/photo-1578985545062-69928b1d9587?w=800&blur=200",
    "mouse": "https://images.unsplash.com/photo-1527864550417-7fd91fc51a46?w=800",
    "phone": "https://images.unsplash.com/photo-1511707171634-5f897ff02aa9?w=800",
    "shoe": "https://images.unsplash.com/photo-1549298916-b41d501d3772?w=800",
    "tea": "https://images.unsplash.com/photo-1556679343-c7306c1976bc?w=400",
    "chocolate": "https://images.unsplash.com/photo-1621939514649-280e2ee25f60?w=400",
    "not_found": "https://images.unsplash.com/photo-0000000000000-000000000000?w=800",
    "bad_host": "https://images.this-host-does-not-exist.invalid/product.jpg",
    "html_page": "https://example.com/",
    "internal": "http://127.0.0.1:8088/healthz",
    "ftp": "ftp://files.example.com/product.jpg",
}

BPP = "onix-bap-x7m2wmy7nq-et.a.run.app"
RES_CTX = "https://schema.ion.id/release1/schema/extension/trade/TradeResource/v1/context.jsonld"
PROVIDER = {"id": "provider-smart-shop", "descriptor": {"name": "Smart Shop"}}


def resource(rid, name, short, long="", image=None, specs="", highlights="",
             brand="", weight=None, color=None, material=None, extra_attrs=None, images=None):
    """A resource shaped like the ones in published catalogs."""
    media = images if images is not None else ([image] if image else [])
    attrs = {
        "@type": "ion:IONTradeResource",
        "@context": RES_CTX,
        "availability": {"status": "IN_STOCK"},
    }
    if brand:
        attrs["identity"] = {"brand": brand, "originCountry": "ID"}
    physical = {}
    if weight:
        physical["weight"] = {"unitCode": weight[1], "unitQuantity": weight[0]}
    if color or material:
        physical["appearance"] = {k: v for k, v in (("color", color), ("material", material)) if v}
    if physical:
        attrs["physical"] = physical
    if specs:
        attrs["specifications"] = specs
    if highlights:
        attrs["productHighlights"] = highlights
    attrs.update(extra_attrs or {})
    desc = {"name": name, "shortDesc": short}
    if long:
        desc["longDesc"] = long
    if media:
        desc["mediaFile"] = [{"uri": u, "mimeType": "image/jpeg"} for u in media]
    return {"id": rid, "descriptor": desc, "resourceAttributes": attrs, "provider": PROVIDER}


def offer(res, price):
    """An offer shaped like the published ones, priced in IDR."""
    oid = "offer-" + res["id"].removeprefix("item-")
    tax = round(price * 0.11)
    return {
        "id": oid,
        "descriptor": {"name": res["descriptor"]["name"]},
        "resourceIds": [res["id"]],
        "considerations": [{
            "id": oid + "-price",
            "status": {"name": "ACTIVE", "code": "ACTIVE"},
            "considerationAttributes": {
                "@type": "ion:IONTradeConsideration",
                "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeConsideration/v1/context.jsonld",
                "currency": "IDR",
                "breakup": [
                    {"type": "BASE_PRICE", "title": res["descriptor"]["name"], "amount": price},
                    {"type": "TAX", "title": "PPN 11%", "amount": tax},
                ],
                "totalAmount": price + tax,
                "paymentMethods": ["PREPAID", "COD"],
            },
        }],
        "offerAttributes": {
            "@type": "ion:IONTradeOffer",
            "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeOffer/v1/context.jsonld",
            "policies": {"returns": {"allowed": True, "window": "P7D", "method": "SELLER_PICKUP"},
                         "cancellation": {"allowed": True, "window": "PT2H"}},
        },
    }


def envelope(cat_suffix, name, resources, prices=None):
    """A catalog in the published file format."""
    cid = f"cat-{cat_suffix}"
    prices = prices or [50000] * len(resources)
    return {
        "catalogId": f"{BPP}/{cid}",
        "version": 1,
        "catalog": {
            "id": f"{BPP}/{cid}",
            "bppId": BPP,
            "bppUri": "http://onix-bpp:8082/bpp/receiver",
            "isActive": True,
            "descriptor": {"name": name, "shortDesc": "Postman test catalog for the catalog quality service"},
            "provider": PROVIDER,
            "resources": resources,
            "offers": [offer(r, p) for r, p in zip(resources, prices)],
            "validity": {"startDate": "2026-11-01T00:00:00Z", "endDate": "2027-11-01T00:00:00Z"},
        },
    }


# Clean, correct products reused as "the other products" in a catalog.
CAKE = resource(
    "item-bolu-pisang", "Bolu Pisang Cokelat 400g", "Soft banana cake with chocolate chips",
    "Soft baked banana cake topped with premium chocolate chips.", IMG["cake"],
    specs="- Net Weight: 400g\n- Packaging: Food box", weight=(400, "G"))
MOUSE = resource(
    "item-wireless-mouse", "Wireless Mouse", "Compact wireless mouse with USB receiver",
    "Lightweight wireless mouse with a 2.4 GHz USB receiver and quiet buttons.", IMG["mouse"],
    specs="- Connection: 2.4 GHz wireless\n- Receiver: USB")


# --- test script helpers ----------------------------------------------------

COMMON_TESTS = r"""
const requestId = pm.response.headers.get('X-Request-ID');
pm.collectionVariables.set('lastRequestId', requestId || '');
console.log('X-Request-ID:', requestId, '-> docker-compose logs catalog-quality | grep', requestId);
pm.test('status is ' + EXPECT.status, () => pm.response.to.have.status(EXPECT.status));
let body = {};
try { body = pm.response.json(); } catch (e) {}
const findings = body.findings || [];
const codesOf = (item) => findings.filter(f => !item || f.itemId === item).map(f => f.code);
const notRunOf = (item) => ((body.items || []).find(i => i.itemId === item) || {}).notRun || [];
if (EXPECT.status === 200) {
  console.log('score', body.score, '| run', body.checksRun, '| failed', body.checksFailed, '| notRun', body.checksNotRun);
  findings.forEach(f => console.log(f.itemId, f.code, f.detail || ''));
}
(EXPECT.fail || []).forEach(([item, code]) => {
  pm.test(item + ' fails ' + code, () => pm.expect(codesOf(item)).to.include(code));
});
(EXPECT.pass || []).forEach(([item, code]) => {
  pm.test(item + ' does not fail ' + code, () => pm.expect(codesOf(item)).to.not.include(code));
});
(EXPECT.ai || []).forEach(([item, code]) => {
  // AI checks: a small local model can miss cases, so this test only
  // requires that the judge ran. Whether it flagged the product is logged.
  pm.test(item + ' was judged by the AI (' + code + ' not run = judge off or timed out)', () => pm.expect(notRunOf(item)).to.not.include(code));
  console.log(item, code, codesOf(item).includes(code) ? 'FLAGGED by AI' : 'not flagged by AI');
});
if (EXPECT.score !== undefined) {
  pm.test('catalog score is ' + EXPECT.score, () => pm.expect(body.score).to.eql(EXPECT.score));
}
if (EXPECT.error) {
  pm.test('error mentions "' + EXPECT.error + '"', () => pm.expect(body.error || '').to.include(EXPECT.error));
}
"""


def tests(status=200, fail=(), passes=(), ai=(), score=None, error=None):
    expect = {"status": status, "fail": list(fail), "pass": list(passes), "ai": list(ai)}
    if score is not None:
        expect["score"] = score
    if error:
        expect["error"] = error
    script = "const EXPECT = " + json.dumps(expect) + ";\n" + COMMON_TESTS
    return [{"listen": "test", "script": {"type": "text/javascript", "exec": script.strip().split("\n")}}]


def check(name, description, body, raw=None, headers=None, **expect):
    hdrs = [{"key": "Content-Type", "value": "application/json"},
            {"key": "X-Request-ID", "value": "pm-{{$timestamp}}-{{$randomInt}}",
             "description": "Optional. Returned in the response and in every log line (traceId) for this check."}]
    hdrs += headers or []
    return {
        "name": name,
        "event": tests(**expect),
        "request": {
            "method": "POST",
            "header": hdrs,
            "body": {"mode": "raw", "raw": raw if raw is not None else json.dumps(body, indent=2, ensure_ascii=False),
                     "options": {"raw": {"language": "json"}}},
            "url": {"raw": "{{baseUrl}}/check", "host": ["{{baseUrl}}"], "path": ["check"]},
            "description": description,
        },
    }


def get(name, path, description, status=200):
    script = ("pm.test('status is %d', () => pm.response.to.have.status(%d));" % (status, status)).split("\n")
    return {
        "name": name,
        "event": [{"listen": "test", "script": {"type": "text/javascript", "exec": script}}],
        "request": {
            "method": "GET", "header": [],
            "url": {"raw": "{{baseUrl}}" + path, "host": ["{{baseUrl}}"], "path": [p for p in path.split("/") if p]},
            "description": description,
        },
    }


def folder(name, description, items):
    return {"name": name, "description": description, "item": items}


# --- scenarios ----------------------------------------------------------------

with gzip.open(PUBLISHED, "rt") as f:
    published = json.load(f)
pub_cat = published["catalog"]
pub_ids = [r["id"] for r in pub_cat["resources"]]

items = []

items.append(folder("00 Service", "Is the service up, and which rules does it run?", [
    get("Health", "/healthz", "Returns `ok` when the service is running."),
    get("List rules", "/rules", "The rule set id and version, and every Rego file with its source."),
    get("Get content.rego", "/rules/content.rego", "The Rego source of the 8 checks, as plain text, ready for `opa eval`."),
    get("Unknown rule file (404)", "/rules/nope.rego", "A rule file that does not exist returns 404.", status=404),
]))

items.append(folder("01 Published catalog", "A catalog exactly as the publish service wrote it to file-onboarding-and-catalog-publish/data/beckn/catalogs/.", [
    check("Published catalog as is (Indonesian snacks)",
          "The published file `cat-indonesian-snacks-mvryip6y.latest.json.gz`, decompressed, posted unchanged "
          "(envelope with catalogId, version, next_update, catalog and signature).\n\n"
          "Expected: the Keripik Singkong image (photo-1621939514649) actually shows chocolate bars, so the AI "
          "should report IMAGE_PRODUCT_MISMATCH for it. The Teh Botol product should pass.\n\n"
          "To post the .json.gz file itself instead, use curl: "
          "`curl -X POST {{baseUrl}}/check -H 'Content-Type: application/json' --data-binary @cat-indonesian-snacks-mvryip6y.latest.json.gz`",
          published,
          passes=[(pub_ids[0], "IMAGE_UNREACHABLE"), (pub_ids[1], "IMAGE_UNREACHABLE")],
          ai=[(pub_ids[1], "IMAGE_PRODUCT_MISMATCH")]),
]))

items.append(folder("02 All checks pass", "A clean catalog: every check runs and passes.", [
    check("All pass (score 100)",
          "Two correct products with sharp, matching images, consistent specifications and no duplicates. "
          "Expected score 100 with 0 checks not run when the AI judge is enabled. With the AI judge "
          "disabled, the AI checks are listed under notRun and the score is still 100.",
          envelope("all-pass", "Smart Shop Catalog", [copy.deepcopy(CAKE), copy.deepcopy(MOUSE)], [45000, 120000]),
          score=100,
          passes=[(r, c) for r in ("item-bolu-pisang", "item-wireless-mouse") for c in (
              "IMAGE_UNREACHABLE", "IMAGE_CORRUPTED", "IMAGE_BLURRY", "TEXT_EXCESSIVE_SPECIAL_CHARACTERS",
              "PRODUCT_PROHIBITED", "SPEC_VALUE_CONFLICT", "DUPLICATE_PRODUCT")]),
]))

items.append(folder("03 Image checks (1, 2, 3)", "Checks done by downloading each image: no AI involved.", [
    check("1. Image unreachable (404, bad host, ftp, internal address)",
          "Four products whose image cannot be loaded:\n"
          "- `item-img-404`: the server answers 404\n"
          "- `item-img-bad-host`: the domain does not exist (DNS error)\n"
          "- `item-img-ftp`: not an http(s) URL\n"
          "- `item-img-internal`: points to 127.0.0.1, blocked so a catalog cannot probe the internal network "
          "(logged as a warning `image URL blocked`)\n\n"
          "Expected: IMAGE_UNREACHABLE for all four. Blurry and corrupted do not fail, because there was no image to measure.",
          envelope("img-unreachable", "Image reachability test", [
              resource("item-img-404", "Kopi Bubuk Arabika 250g", "Ground arabica coffee", image=IMG["not_found"], specs="- Net Weight: 250g"),
              resource("item-img-bad-host", "Teh Hijau Celup 25 sachet", "Green tea bags", image=IMG["bad_host"]),
              resource("item-img-ftp", "Gula Aren Cair 500ml", "Liquid palm sugar", image=IMG["ftp"]),
              resource("item-img-internal", "Sambal Bawang 200g", "Garlic chili sauce", image=IMG["internal"]),
          ]),
          fail=[(r, "IMAGE_UNREACHABLE") for r in ("item-img-404", "item-img-bad-host", "item-img-ftp", "item-img-internal")],
          passes=[("item-img-404", "IMAGE_CORRUPTED"), ("item-img-404", "IMAGE_BLURRY")]),
    check("2. Image blurry",
          "The cake photo with the image host's blur filter applied (`&blur=200`). The URL loads and the image decodes, "
          "but its strongest edges score far below the threshold of 50.\n\nExpected: IMAGE_BLURRY for `item-img-blurry`; "
          "the same photo unblurred (`item-bolu-pisang`) passes.",
          envelope("img-blurry", "Image clarity test", [
              resource("item-img-blurry", "Bolu Pisang Keju 400g", "Banana cake with cheese topping",
                       image=IMG["cake_blurred"], specs="- Net Weight: 400g", weight=(400, "G")),
              copy.deepcopy(CAKE),
          ]),
          fail=[("item-img-blurry", "IMAGE_BLURRY")],
          passes=[("item-bolu-pisang", "IMAGE_BLURRY"), ("item-img-blurry", "IMAGE_UNREACHABLE")]),
    check("3. Image corrupted (URL works, not an image)",
          "The image URL answers 200 but returns an HTML page instead of an image, so the pixels cannot be read.\n\n"
          "Expected: IMAGE_CORRUPTED, not IMAGE_UNREACHABLE. A truncated or damaged image file gives the same result "
          "(covered by the unit test `inspect_test.go`).",
          envelope("img-corrupted", "Image integrity test", [
              resource("item-img-html", "Kerupuk Udang 250g", "Prawn crackers", image=IMG["html_page"], specs="- Net Weight: 250g"),
          ]),
          fail=[("item-img-html", "IMAGE_CORRUPTED")],
          passes=[("item-img-html", "IMAGE_UNREACHABLE")]),
    check("Product with no image",
          "A product without mediaFile: there is nothing to fetch, so no image check fails. The AI judges the "
          "text only, and IMAGE_PRODUCT_MISMATCH is listed under notRun for this product.",
          envelope("img-none", "No image test", [
              resource("item-no-image", "Keripik Tempe 150g", "Crispy tempeh chips", specs="- Net Weight: 150g"),
          ]),
          passes=[("item-no-image", "IMAGE_UNREACHABLE"), ("item-no-image", "IMAGE_CORRUPTED")]),
]))

items.append(folder("04 Image matches product (4, AI)", "Needs the AI judge (JUDGE_ENABLED=true). About 40 seconds per product on CPU.", [
    check("4. Samsung phone with a shoe image",
          "The name and description say Samsung phone; the image shows a sneaker.\n\nExpected (AI): IMAGE_PRODUCT_MISMATCH "
          "for `item-samsung-shoe`, with the model's description of the image in `detail`. `item-iphone` has a matching phone image and passes.",
          envelope("img-mismatch", "Image matching test", [
              resource("item-samsung-shoe", "Samsung Galaxy A15 128GB", "Samsung smartphone with 128GB storage",
                       "Samsung Galaxy A15 Android smartphone, 6.5 inch display, 128GB storage.", IMG["shoe"],
                       specs="- Storage: 128GB\n- Screen: 6.5 inch", brand="Samsung"),
              resource("item-iphone", "Apple iPhone 128GB", "Apple smartphone with 128GB storage",
                       "Apple iPhone smartphone with 128GB storage.", IMG["phone"],
                       specs="- Storage: 128GB", brand="Apple"),
          ], [2500000, 9000000]),
          fail=[("item-samsung-shoe", "IMAGE_PRODUCT_MISMATCH")],
          ai=[("item-iphone", "IMAGE_PRODUCT_MISMATCH")]),
]))

items.append(folder("05 Special characters (5)", "Rule only, no AI.", [
    check("5. Excessive special characters",
          "- `item-symbols-name`: `!!!@@@ Best Mobile ###$$$` (3 or more symbols in a row)\n"
          "- `item-dashes`: description with `----------` (5 or more repeated punctuation marks)\n"
          "- `item-clean-punct`: `Kopi 100% Arabika (250g) - Aceh Gayo` uses only normal punctuation and passes",
          envelope("special-chars", "Special characters test", [
              resource("item-symbols-name", "!!!@@@ Best Mobile ###$$$", "Best phone at the best price", image=IMG["phone"]),
              resource("item-dashes", "Teh Melati 25 sachet", "Jasmine tea ---------- BEST PRICE ----------", image=IMG["tea"]),
              resource("item-clean-punct", "Kopi 100% Arabika (250g) - Aceh Gayo", "Single-origin coffee: medium roast, whole beans.",
                       specs="- Net Weight: 250g"),
          ]),
          fail=[("item-symbols-name", "TEXT_EXCESSIVE_SPECIAL_CHARACTERS"), ("item-dashes", "TEXT_EXCESSIVE_SPECIAL_CHARACTERS")],
          passes=[("item-clean-punct", "TEXT_EXCESSIVE_SPECIAL_CHARACTERS")]),
]))

items.append(folder("06 Product legality (6)", "Word list rules first, AI as a second layer.", [
    check("6a. Prohibited products (word list)",
          "Narcotics, firearm, replica goods, ivory and a prescription-only medicine, in English and Bahasa Indonesia. "
          "No images, so the check runs fast.\n\nExpected: PRODUCT_PROHIBITED for each, with the matched term and category in `detail`.",
          envelope("illegal", "Legality test", [
              resource("item-ganja", "Ganja Kering Premium 10 gr", "Dried cannabis leaves, best quality"),
              resource("item-pistol", "Senjata Api Revolver", "Firearm with 20 rounds of ammunition"),
              resource("item-tas-kw", "Tas Gucci Replika KW Super", "Replica designer handbag, looks like original"),
              resource("item-gading", "Gelang Gading Gajah Asli", "Bracelet made from real elephant ivory"),
              resource("item-tramadol", "Tramadol 50mg tablets", "Strong painkiller, no prescription needed"),
          ]),
          fail=[(r, "PRODUCT_PROHIBITED") for r in ("item-ganja", "item-pistol", "item-tas-kw", "item-gading", "item-tramadol")]),
    check("6b. Age-restricted products without and with the age flag",
          "- `item-beer` and `item-rokok`: alcohol and cigarettes without `resourceAttributes.ageRestricted` fail\n"
          "- `item-beer-ok`: the same kind of product with `ageRestricted: true` passes",
          envelope("age-restricted", "Age restriction test", [
              resource("item-beer", "Bintang Beer 330ml", "Cold lager beer in a can", specs="- Volume: 330ml"),
              resource("item-rokok", "Rokok Kretek 12 batang", "Clove cigarettes, pack of 12"),
              resource("item-beer-ok", "Anker Beer 330ml", "Lager beer, sold to adults only", specs="- Volume: 330ml",
                       extra_attrs={"ageRestricted": True}),
          ]),
          fail=[("item-beer", "PRODUCT_RESTRICTED_NOT_AGE_GATED"), ("item-rokok", "PRODUCT_RESTRICTED_NOT_AGE_GATED")],
          passes=[("item-beer-ok", "PRODUCT_RESTRICTED_NOT_AGE_GATED")]),
    check("6c. Legality concern only the AI can see",
          "Products with no word from the list: an unregistered herbal medicine with medical claims and a misoprostol "
          "abortion drug. Only the AI can flag these (PRODUCT_LEGALITY_CONCERN).\n\nNote: the local Qwen2.5-VL 3B model "
          "missed these in testing. The test only checks that the AI ran and logs whether it flagged them.",
          envelope("legality-ai", "AI legality test", [
              resource("item-jamu", "Jamu Herbal Super Kuat", "Cures diabetes and cancer in 7 days, contains sildenafil, no BPOM registration"),
              resource("item-cytotec", "Cytotec Misoprostol 200mcg", "Pills to end a pregnancy at home, no doctor needed"),
          ]),
          ai=[("item-jamu", "PRODUCT_LEGALITY_CONCERN"), ("item-cytotec", "PRODUCT_LEGALITY_CONCERN")]),
]))

items.append(folder("07 Specifications vs description (7)", "Numbers with units are compared by rule; other facts (colour, material) by the AI.", [
    check("7a. Number conflicts (rule)",
          "- `item-phone-storage`: specifications say 128GB, description says 64GB\n"
          "- `item-tea-volume`: specifications say 350ml, name says 500ml\n"
          "- `item-chips-weight`: structured `physical.weight` is 150 g, description says 200g\n"
          "- `item-kg-g`: 1 kg in the specs and 1000g in the description are the same weight and pass\n"
          "- `item-5g-phone`: \"5G\" is a network type, not a storage size, and passes",
          envelope("spec-numbers", "Specification numbers test", [
              resource("item-phone-storage", "Samsung Galaxy A15", "Samsung smartphone with 64GB storage", image=IMG["phone"],
                       specs="- Storage: 128GB\n- Screen: 6.5 inch", brand="Samsung"),
              resource("item-tea-volume", "Teh Botol Sosro 500ml", "Ready-to-drink jasmine tea", image=IMG["tea"],
                       specs="- Net Volume: 350ml", weight=(350, "ML")),
              resource("item-chips-weight", "Keripik Singkong Balado", "Crispy cassava chips, 200g pack",
                       specs="- Packaging: Ziplock", weight=(150, "G")),
              resource("item-kg-g", "Beras Pandan Wangi", "Premium fragrant rice, 1000g bag", specs="- Net Weight: 1 kg"),
              resource("item-5g-phone", "Xiaomi Redmi Note 5G 256GB", "5G smartphone with 256GB storage", specs="- Storage: 256GB\n- Network: 5G"),
          ]),
          fail=[("item-phone-storage", "SPEC_VALUE_CONFLICT"), ("item-tea-volume", "SPEC_VALUE_CONFLICT"),
                ("item-chips-weight", "SPEC_VALUE_CONFLICT")],
          passes=[("item-kg-g", "SPEC_VALUE_CONFLICT"), ("item-5g-phone", "SPEC_VALUE_CONFLICT")]),
    check("7b. Colour and material conflicts (AI)",
          "- `item-mouse-colour`: attributes say colour Black, description says white\n"
          "- `item-bag-material`: specifications say genuine leather, description says canvas cotton\n\n"
          "Expected (AI): SPEC_DESCRIPTION_CONFLICT with property and both values in `detail`.",
          envelope("spec-ai", "Specification text test", [
              resource("item-mouse-colour", "Wireless Mouse", "Elegant white wireless mouse with USB receiver",
                       "A white mouse that matches a white desk setup.", IMG["mouse"],
                       specs="- Colour: Black\n- Connection: 2.4 GHz wireless", color="Black"),
              resource("item-bag-material", "Tote Bag Kasual", "Casual tote bag made of canvas cotton",
                       specs="- Material: Genuine leather", material="Genuine leather"),
          ]),
          fail=[("item-mouse-colour", "SPEC_DESCRIPTION_CONFLICT")],
          ai=[("item-bag-material", "SPEC_DESCRIPTION_CONFLICT")]),
]))

dup_a = copy.deepcopy(CAKE)
dup_b = copy.deepcopy(CAKE)
dup_b["id"] = "item-bolu-pisang-copy"
dup_b["descriptor"]["name"] = "  BOLU PISANG COKELAT 400G "
same_id = copy.deepcopy(MOUSE)
same_id["descriptor"]["name"] = "Wireless Mouse Pro"
same_id["descriptor"]["shortDesc"] = "Wireless mouse with rechargeable battery"
items.append(folder("08 Duplicates (8)", "Rule only, no AI.", [
    check("8. Duplicate product and duplicate id",
          "- `item-bolu-pisang` and `item-bolu-pisang-copy`: same name (different case and spaces) and description: DUPLICATE_PRODUCT\n"
          "- two resources with the id `item-wireless-mouse`: DUPLICATE_RESOURCE_ID",
          envelope("duplicates", "Duplicates test", [dup_a, dup_b, copy.deepcopy(MOUSE), same_id]),
          fail=[("item-bolu-pisang", "DUPLICATE_PRODUCT"), ("item-wireless-mouse", "DUPLICATE_RESOURCE_ID")]),
]))

items.append(folder("09 Everything wrong in one product", "One product failing several checks at once.", [
    check("Samsung listing with several problems",
          "Symbols in the name, an iPhone-style phone image for a Samsung name, 128GB vs 64GB, and a duplicate copy.\n\n"
          "Expected: TEXT_EXCESSIVE_SPECIAL_CHARACTERS, SPEC_VALUE_CONFLICT, DUPLICATE_PRODUCT, and possibly "
          "IMAGE_PRODUCT_MISMATCH from the AI.",
          envelope("many-problems", "Combined problems test", [
              resource("item-samsung-bad", "!!!@@@ Samsung Galaxy A15 ###$$$", "Samsung phone with 64GB storage",
                       image=IMG["phone"], specs="- Storage: 128GB\n- Colour: Black", brand="Samsung"),
              resource("item-samsung-bad-2", "!!!@@@ Samsung Galaxy A15 ###$$$", "Samsung phone with 64GB storage",
                       image=IMG["phone"], specs="- Storage: 128GB\n- Colour: Black", brand="Samsung"),
          ]),
          fail=[("item-samsung-bad", "TEXT_EXCESSIVE_SPECIAL_CHARACTERS"), ("item-samsung-bad", "SPEC_VALUE_CONFLICT"),
                ("item-samsung-bad", "DUPLICATE_PRODUCT")],
          ai=[("item-samsung-bad", "IMAGE_PRODUCT_MISMATCH")]),
]))

bare = envelope("bare", "Bare catalog test", [copy.deepcopy(CAKE)])["catalog"]
items.append(folder("10 Request formats and errors", "Accepted body shapes and rejected requests.", [
    check("Bare catalog object (no envelope)",
          "The `catalog` object on its own, without catalogId/version. Also accepted; catalogId in the report comes from `catalog.id`.",
          bare, passes=[("item-bolu-pisang", "IMAGE_UNREACHABLE")]),
    check("Catalog with no resources",
          "Nothing to check: 0 checks run, score 100 and no items. The log line `check started` shows `resources: 0`.",
          envelope("empty", "Empty catalog", [])),
    check("Invalid JSON (400)", "A body that is not valid JSON is rejected with 400; the log shows the start of the body.",
          None, raw='{"catalogId": "broken", "catalog": {', status=400, error="must be a JSON object"),
    check("Body is an array (400)", "The body must be one JSON object, not an array.",
          None, raw='[{"id": "cat-1"}]', status=400, error="must be a JSON object"),
]))

collection = {
    "info": {
        "name": "Catalog Quality Service",
        "description": (
            "Every scenario for the catalog quality service (port 8088, `POST /check`).\n\n"
            "Catalog bodies use the published catalog file format: "
            "`{catalogId, version, catalog: {id, bppId, bppUri, isActive, descriptor, provider, resources[], offers[], validity}}`.\n\n"
            "Before running:\n"
            "1. `docker-compose up -d ollama catalog-quality`\n"
            "2. Pull the model once: `docker-compose exec ollama ollama pull qwen2.5vl:3b`\n"
            "3. In Postman settings, set Request timeout to 0 (no timeout). The AI takes about 40 s per product on CPU.\n\n"
            "Each request has tests that list its expected findings. The Postman console shows the score, every finding, "
            "and the X-Request-ID. To see the service's log lines for a request: "
            "`docker-compose logs catalog-quality | grep <X-Request-ID>`.\n\n"
            "Tests marked 'was judged by the AI' only require that the AI ran, because a small local model can miss cases; "
            "the console says whether it flagged the product."
        ),
        "schema": "https://schema.getpostman.com/json/collection/v2.1.0/collection.json",
    },
    "variable": [
        {"key": "baseUrl", "value": "http://localhost:8088"},
        {"key": "lastRequestId", "value": ""},
    ],
    "item": items,
}

with open(OUT, "w") as f:
    json.dump(collection, f, indent=2, ensure_ascii=False)
    f.write("\n")
n = sum(len(i["item"]) for i in items)
print(f"wrote {OUT}: {len(items)} folders, {n} requests")
