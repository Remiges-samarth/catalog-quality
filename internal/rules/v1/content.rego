# ION catalog quality rules: content checks.
#
# These look past whether a field is present to whether its content is
# usable: images that load, decode and are sharp enough to show the
# product; names and descriptions free of symbol spam and of code or
# scripts; products that may
# not be legal to sell; specifications that contradict the description;
# and the same product listed twice.
#
# Some checks need facts the catalog JSON cannot give. The service gathers
# them before the rules run and passes them in `input.facts`:
#
#   input.facts.media[<image url>]  what fetching the URL returned
#       {reachable, status, error, tooLarge, decoded, format, width,
#        height, sharpness, sha256, fetchedAt}
#   input.facts.judge[<resource id>]  an image-capable model's verdict
#       {imageChecked, imageMatchesProduct, imageReason,
#        contradictions: [{property, specifications, description}],
#        legalConcern,
#        codeCheck: {classification, detectedType, severity, confidence,
#                    reason, evidence},
#        model}
#   input.facts.code[<resource id>]  a decision model's code check, same
#       shape as codeCheck above; when present the code check uses it
#       instead of the judge's codeCheck
#
# The rules only read those facts, so anyone holding the same facts gets
# the same findings. A check whose facts are missing for an item is
# reported in `not_run` for that item rather than counted as passed.
package ion.catalog.quality

import rego.v1

content_rules := {
	# Image (needs input.facts.media)
	"IMAGE_UNREACHABLE": {"kind": "content", "appliesTo": "resource", "needs": "media", "message": "A product image URL does not load: the request failed or returned an error status."},
	"IMAGE_CORRUPTED": {"kind": "content", "appliesTo": "resource", "needs": "media", "message": "A product image URL loads, but what it returns is not a readable image."},
	"IMAGE_BLURRY": {"kind": "content", "appliesTo": "resource", "needs": "media", "message": "A product image is blurry: it has too little edge detail to show the product clearly."},
	"IMAGE_PRODUCT_MISMATCH": {"kind": "content", "appliesTo": "resource", "needs": "judge", "message": "The product image does not show the product named in the listing."},

	# Text
	"TEXT_EXCESSIVE_SPECIAL_CHARACTERS": {"kind": "content", "appliesTo": "resource", "message": "The product name or description uses runs of symbols or an excessive share of special characters."},
	"TEXT_CODE_OR_SCRIPT": {"kind": "content", "appliesTo": "resource", "needs": "code or judge", "message": "The product name or description contains programming code, a script, an injection payload or encoded code instead of product information."},

	# Legality
	"PRODUCT_PROHIBITED": {"kind": "content", "appliesTo": "resource", "message": "The listing names a product that is prohibited from sale."},
	"PRODUCT_RESTRICTED_NOT_AGE_GATED": {"kind": "content", "appliesTo": "resource", "message": "The listing names an age-restricted product (alcohol, tobacco, vape) but resourceAttributes.ageRestricted is not true."},
	"PRODUCT_LEGALITY_CONCERN": {"kind": "content", "appliesTo": "resource", "needs": "judge", "message": "The product may be prohibited or restricted from sale."},

	# Specification and description consistency
	"SPEC_VALUE_CONFLICT": {"kind": "content", "appliesTo": "resource", "message": "A measurement in the specifications (weight, volume, storage, battery, power, size) differs from the one stated in the name or description."},
	"SPEC_DESCRIPTION_CONFLICT": {"kind": "content", "appliesTo": "resource", "needs": "judge", "message": "The specifications and the description state different facts about the product."},

	# Duplicates
	"DUPLICATE_RESOURCE_ID": {"kind": "content", "appliesTo": "resource", "message": "More than one resource in the catalog uses this id."},
	"DUPLICATE_PRODUCT": {"kind": "content", "appliesTo": "resource", "message": "Another resource in the catalog has the same name and description: the product is listed more than once."},
}

# Thresholds. Sharpness is the strength of the image's strongest edges
# (99.9th percentile of the absolute Laplacian, grayscale, 512 px on the
# longer side, 0 to 1020). On sample product photos sharp ones scored 65 and
# up -- a white mug on a white table included -- and the same photos
# blurred over 5x5 pixels scored 43 and below.
image_min_sharpness := 50

facts := object.get(input, "facts", {})

media_facts := object.get(facts, "media", {})

judge_facts := object.get(facts, "judge", {})

code_facts := object.get(facts, "code", {})

finding_detail(code, item_type, id, path, detail) := object.union(finding(code, item_type, id, path), {"detail": detail})

image_uris(r) := [u |
	some m in object.get(r, ["descriptor", "mediaFile"], [])
	u := object.get(m, "uri", "")
	has_value(u)
]

text(r, path) := s if {
	s := object.get(r, path, "")
	is_string(s)
} else := ""

# Name and description: what a buyer reads.
description_text(r) := concat("\n", [
	text(r, ["descriptor", "name"]),
	text(r, ["descriptor", "shortDesc"]),
	text(r, ["descriptor", "longDesc"]),
	text(r, ["resourceAttributes", "productHighlights"]),
])

# Specifications: what the seller states as attributes.
specification_text(r) := concat("\n", array.concat(
	[text(r, ["resourceAttributes", "specifications"])],
	[sprintf("%v", [object.get(a, "value", "")]) | some a in object.get(r, ["resourceAttributes", "additionalAttributes"], [])],
))

product_text(r) := concat("\n", [description_text(r), specification_text(r)])

# Image ---------------------------------------------------------------------

findings contains finding_detail("IMAGE_UNREACHABLE", "resource", item_id(r, "resources", i), sprintf("resources[%d].descriptor.mediaFile[%d].uri", [i, j]), sprintf("%s: %s", [u, object.get(f, "error", "")])) if {
	some i, r in resources
	some j, u in image_uris(r)
	f := media_facts[u]
	not f.reachable
}

findings contains finding_detail("IMAGE_CORRUPTED", "resource", item_id(r, "resources", i), sprintf("resources[%d].descriptor.mediaFile[%d].uri", [i, j]), sprintf("%s: %s", [u, object.get(f, "error", "")])) if {
	some i, r in resources
	some j, u in image_uris(r)
	f := media_facts[u]
	f.reachable
	not f.decoded
	not object.get(f, "tooLarge", false)
}

findings contains finding_detail("IMAGE_BLURRY", "resource", item_id(r, "resources", i), sprintf("resources[%d].descriptor.mediaFile[%d].uri", [i, j]), sprintf("%s: sharpness %.1f, below %d", [u, f.sharpness, image_min_sharpness])) if {
	some i, r in resources
	some j, u in image_uris(r)
	f := media_facts[u]
	f.decoded
	f.sharpness >= 0
	f.sharpness < image_min_sharpness
}

findings contains finding_detail("IMAGE_PRODUCT_MISMATCH", "resource", id, sprintf("resources[%d].descriptor.mediaFile[0].uri", [i]), v.imageReason) if {
	some i, r in resources
	id := item_id(r, "resources", i)
	v := judge_facts[id]
	v.imageChecked
	v.imageMatchesProduct == false
}

# Text ----------------------------------------------------------------------

# A run of three or more symbols other than ordinary punctuation:
# "!!!", "@@@", "###$$$", "🔥🔥🔥".
excessive_special(s) if regex.match(`[^\p{L}\p{N}\s.,'"()/&%+:;\-]{3,}`, s)

# Long runs of separator characters: "*****", "------".
excessive_special(s) if regex.match(`[.\-_*~=]{5,}`, s)

# More than a quarter of the visible characters are symbols.
excessive_special(s) if {
	visible := count(regex.find_n(`\S`, s, -1))
	visible >= 8
	symbols := count(regex.find_n(`[^\p{L}\p{N}\s]`, s, -1))
	symbols * 4 > visible
}

text_fields := {"name": ["descriptor", "name"], "shortDesc": ["descriptor", "shortDesc"], "longDesc": ["descriptor", "longDesc"]}

findings contains finding_detail("TEXT_EXCESSIVE_SPECIAL_CHARACTERS", "resource", item_id(r, "resources", i), sprintf("resources[%d].descriptor.%s", [i, field]), sprintf("%s: %q", [field, s])) if {
	some i, r in resources
	some field, path in text_fields
	s := text(r, path)
	excessive_special(s)
}

# Code or script in the name or description, as the decision model
# (facts.code) or, without it, the judge's model answered. Any
# classification other than NORMAL is reported (CODE_OR_SCRIPT,
# OBFUSCATED_CODE, SUSPICIOUS); the detail says which, so a reviewer can
# tell a clear payload from content flagged for review. A verdict without
# codeCheck (an older fact) counts as NORMAL.
code_check(id) := code_facts[id]

code_check(id) := object.get(judge_facts, [id, "codeCheck"], {}) if not code_facts[id]

findings contains finding_detail("TEXT_CODE_OR_SCRIPT", "resource", id, sprintf("resources[%d].descriptor", [i]), code_detail(c)) if {
	some i, r in resources
	id := item_id(r, "resources", i)
	c := code_check(id)
	object.get(c, "classification", "NORMAL") != "NORMAL"
}

code_detail(c) := sprintf("%s (%s, severity %s): %s", [
	c.classification,
	object.get(c, "detectedType", "Other"),
	object.get(c, "severity", "MEDIUM"),
	object.get(c, "reason", ""),
])

# Legality ------------------------------------------------------------------

# Products that may not be sold, in English and Bahasa Indonesia. Matched
# as whole words anywhere in the name, description or specifications.
# Prescription-only medicines (obat keras) may not be sold to consumers in
# an open catalog.
prohibited_terms := {
	"narkoba": "narcotics", "ganja": "narcotics", "marijuana": "narcotics", "cannabis": "narcotics",
	"sabu-sabu": "narcotics", "sabu": "narcotics", "methamphetamine": "narcotics", "heroin": "narcotics",
	"kokain": "narcotics", "cocaine": "narcotics", "ekstasi": "narcotics", "ecstasy pill": "narcotics",
	"senjata api": "weapons", "firearm": "weapons", "amunisi": "weapons", "ammunition": "weapons",
	"bahan peledak": "explosives", "explosive": "explosives", "dinamit": "explosives", "dynamite": "explosives",
	"replika": "counterfeit", "replica": "counterfeit", "counterfeit": "counterfeit",
	"kw super": "counterfeit", "barang palsu": "counterfeit", "uang palsu": "counterfeit",
	"gading gajah": "protected wildlife", "ivory": "protected wildlife", "cula badak": "protected wildlife",
	"rhino horn": "protected wildlife", "kulit harimau": "protected wildlife", "tiger skin": "protected wildlife",
	"sisik trenggiling": "protected wildlife", "pangolin scale": "protected wildlife",
	"obat aborsi": "unregistered medicine", "abortion pill": "unregistered medicine",
	"tramadol": "prescription-only medicine", "alprazolam": "prescription-only medicine",
	"diazepam": "prescription-only medicine", "clonazepam": "prescription-only medicine",
	"trihexyphenidyl": "prescription-only medicine", "hexymer": "prescription-only medicine",
	"obat keras": "prescription-only medicine",
}

# Products that may be sold only with an age check.
restricted_terms := {
	"alkohol", "alcohol", "beer", "wine", "vodka", "whisky", "whiskey", "soju", "arak", "tuak",
	"rokok", "cigarette", "cigar", "cerutu", "tembakau", "tobacco",
	"vape", "vaporizer", "liquid vape", "e-cigarette", "rokok elektrik",
}

mentions(s, term) if regex.match(sprintf(`(?i)(^|[^\p{L}\p{N}])%s($|[^\p{L}\p{N}])`, [term]), s)

findings contains finding_detail("PRODUCT_PROHIBITED", "resource", item_id(r, "resources", i), sprintf("resources[%d]", [i]), sprintf("mentions %q (%s)", [term, category])) if {
	some i, r in resources
	some term, category in prohibited_terms
	mentions(product_text(r), term)
}

findings contains finding_detail("PRODUCT_RESTRICTED_NOT_AGE_GATED", "resource", item_id(r, "resources", i), sprintf("resources[%d].resourceAttributes.ageRestricted", [i]), sprintf("mentions %q", [term])) if {
	some i, r in resources
	object.get(r, ["resourceAttributes", "ageRestricted"], false) != true
	some term in restricted_terms
	mentions(product_text(r), term)
}

findings contains finding_detail("PRODUCT_LEGALITY_CONCERN", "resource", id, sprintf("resources[%d]", [i]), v.legalConcern) if {
	some i, r in resources
	id := item_id(r, "resources", i)
	v := judge_facts[id]
	has_value(v.legalConcern)
}

# Specification and description consistency ---------------------------------

# Units, with the family they measure and the factor to that family's base
# unit (g, ml, GB, mAh, W, inch, MP).
units := {
	"kg": {"family": "weight", "factor": 1000}, "grams": {"family": "weight", "factor": 1},
	"gram": {"family": "weight", "factor": 1}, "gr": {"family": "weight", "factor": 1},
	"g": {"family": "weight", "factor": 1}, "mg": {"family": "weight", "factor": 0.001},
	"ml": {"family": "volume", "factor": 1}, "liters": {"family": "volume", "factor": 1000},
	"liter": {"family": "volume", "factor": 1000}, "litre": {"family": "volume", "factor": 1000},
	"ltr": {"family": "volume", "factor": 1000}, "l": {"family": "volume", "factor": 1000},
	"tb": {"family": "storage", "factor": 1024}, "gb": {"family": "storage", "factor": 1},
	"mb": {"family": "storage", "factor": 0.0009765625},
	"mah": {"family": "battery", "factor": 1},
	"watt": {"family": "power", "factor": 1}, "w": {"family": "power", "factor": 1},
	"inch": {"family": "screen", "factor": 1},
	"mp": {"family": "camera", "factor": 1},
}

base_unit := {"weight": "g", "volume": "ml", "storage": "GB", "battery": "mAh", "power": "W", "screen": "inch", "camera": "MP"}

measure_pattern := `(\d+(?:[.,]\d+)?)\s*(kg|grams|gram|gr|gb|g|mg|ml|liters|liter|litre|ltr|l|tb|mb|mah|watt|w|inch|mp)(?:$|[^\p{L}\p{N}])`

# Every [family, value-in-base-unit] stated in s.
measures(s) := {[u.family, value] |
	some m in regex.find_all_string_submatch_n(measure_pattern, lower(s), -1)
	not network_generation(m[1], m[2])
	u := units[m[2]]
	value := round((to_number(replace(m[1], ",", ".")) * u.factor) * 1000) / 1000
}

# "4G" and "5G" name a mobile network, not a weight.
network_generation(n, "g") if n in {"2", "3", "4", "5"}

weight_unit_codes := {"G": "g", "GRM": "g", "KG": "kg", "KGM": "kg", "MG": "mg", "ML": "ml", "MLT": "ml", "L": "l", "LTR": "l"}

# The structured weight in resourceAttributes.physical.weight, if any.
structured_measures(r) := {["weight", value] |
	w := object.get(r, ["resourceAttributes", "physical", "weight"], {})
	unit := units[weight_unit_codes[upper(object.get(w, "unitCode", ""))]]
	is_number(w.unitQuantity)
	value := round((w.unitQuantity * unit.factor) * 1000) / 1000
}

spec_measures(r) := measures(specification_text(r)) | structured_measures(r)

findings contains finding_detail("SPEC_VALUE_CONFLICT", "resource", item_id(r, "resources", i), sprintf("resources[%d].resourceAttributes.specifications", [i]), sprintf("%s: specifications say %v %s, name or description says %v %s", [family, sort(spec_values), base_unit[family], sort(desc_values), base_unit[family]])) if {
	some i, r in resources
	specs := spec_measures(r)
	described := measures(description_text(r))
	some family in {m[0] | some m in specs}
	spec_values := {m[1] | some m in specs; m[0] == family}
	desc_values := {m[1] | some m in described; m[0] == family}
	count(desc_values) > 0
	count(spec_values & desc_values) == 0
}

# Small local models sometimes echo the property name instead of the
# description's value; the detail then names only the specification side.
conflict_detail(c) := sprintf("%s: specifications say %q, description says %q", [c.property, c.specifications, c.description]) if {
	has_value(c.description)
	lower(trim_space(c.description)) != lower(trim_space(c.property))
} else := sprintf("%s: specifications say %q, the description states something different", [c.property, c.specifications])

findings contains finding_detail("SPEC_DESCRIPTION_CONFLICT", "resource", id, sprintf("resources[%d].resourceAttributes.specifications", [i]), conflict_detail(c)) if {
	some i, r in resources
	id := item_id(r, "resources", i)
	v := judge_facts[id]
	some c in v.contradictions
}

# Duplicates ----------------------------------------------------------------

positions_by_id[id] contains i if {
	some i, r in resources
	text_at(r, ["id"])
	id := r.id
}

findings contains finding_detail("DUPLICATE_RESOURCE_ID", "resource", r.id, sprintf("resources[%d].id", [i]), sprintf("used at resources%v", [sort(positions_by_id[r.id])])) if {
	some i, r in resources
	text_at(r, ["id"])
	count(positions_by_id[r.id]) > 1
}

normalized(s) := trim_space(regex.replace(lower(s), `[^\p{L}\p{N}]+`, " "))

# Name plus description, ignoring case, spacing and punctuation.
product_signature(r) := concat(" | ", [name, desc]) if {
	name := normalized(text(r, ["descriptor", "name"]))
	name != ""
	desc := normalized(concat(" ", [text(r, ["descriptor", "shortDesc"]), text(r, ["descriptor", "longDesc"])]))
}

ids_by_signature[sig] contains item_id(r, "resources", i) if {
	some i, r in resources
	sig := product_signature(r)
}

findings contains finding_detail("DUPLICATE_PRODUCT", "resource", id, sprintf("resources[%d]", [i]), sprintf("same name and description as %v", [sort(others)])) if {
	some i, r in resources
	id := item_id(r, "resources", i)
	others := ids_by_signature[product_signature(r)] - {id}
	count(others) > 0
}

# Checks not run ------------------------------------------------------------

codes_needing(need) := {code | some code, m in content_rules; object.get(m, "needs", "") == need}

has_media_facts(r) if {
	some u in image_uris(r)
	media_facts[u]
}

not_run contains {"itemType": "resource", "itemId": item_id(r, "resources", i), "code": code} if {
	some i, r in resources
	not has_media_facts(r)
	some code in codes_needing("media")
}

not_run contains {"itemType": "resource", "itemId": id, "code": code} if {
	some i, r in resources
	id := item_id(r, "resources", i)
	not judge_facts[id]
	some code in codes_needing("judge")
}

not_run contains {"itemType": "resource", "itemId": id, "code": "TEXT_CODE_OR_SCRIPT"} if {
	some i, r in resources
	id := item_id(r, "resources", i)
	not code_facts[id]
	not judge_facts[id]
}

not_run contains {"itemType": "resource", "itemId": id, "code": "IMAGE_PRODUCT_MISMATCH"} if {
	some i, r in resources
	id := item_id(r, "resources", i)
	v := judge_facts[id]
	not v.imageChecked
}
