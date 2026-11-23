# ION catalog quality rules, rule set v2.
#
# Versioned Rego rules that any participant can run on a catalog -- a
# Provider Node before publishing, a Discovery Service on what it crawls, a
# Consumer Node on what it receives -- and reach the same result.
#
# The rule set checks the products (resources) of one catalog for eight
# things, defined in content.rego:
#
#   1. Image URL reachability          IMAGE_UNREACHABLE
#   2. Image clarity                   IMAGE_BLURRY
#   3. Image integrity                 IMAGE_CORRUPTED
#   4. Product image matching          IMAGE_PRODUCT_MISMATCH
#   5. Special character usage         TEXT_EXCESSIVE_SPECIAL_CHARACTERS
#   6. Product legality                PRODUCT_PROHIBITED,
#                                      PRODUCT_RESTRICTED_NOT_AGE_GATED,
#                                      PRODUCT_LEGALITY_CONCERN
#   7. Specification and description   SPEC_VALUE_CONFLICT,
#      consistency                     SPEC_DESCRIPTION_CONFLICT
#   8. Duplicate product entries       DUPLICATE_PRODUCT,
#                                      DUPLICATE_RESOURCE_ID
#
# This file holds what those checks share: reading the input, naming
# items, and the shape of a finding.
#
# Input: a Beckn 2.0 Catalog object, or {"catalog": {...}, "catalogId",
# "facts": {...}} as the service passes it (see content.rego for facts).
#
# Output: `findings`, one entry per failed check per product, and
# `not_run`, the checks that could not be run on a product.
package ion.catalog.quality

import rego.v1

ruleset := {"id": "ion-catalog-quality", "version": "2.0.0"}

# Every check, by reason code. appliesTo names the item type it is run
# against, so a score can count how many checks each item could have
# failed; needs names the input.facts a check depends on.
rules := content_rules

catalog := input.catalog if {
	is_object(input.catalog)
} else := input

resources := object.get(catalog, "resources", [])

catalog_id := id if {
	id := object.get(input, "catalogId", object.get(catalog, "id", ""))
	has_value(id)
} else := "catalog"

# An item without an id is still reported, by its position.
item_id(item, kind, i) := id if {
	id := object.get(item, "id", "")
	has_value(id)
} else := sprintf("%s[%d]", [kind, i])

# Every product the checks run against, so a score can count the checks
# each product passed as well as the ones it failed.
items contains {"itemType": "resource", "itemId": item_id(r, "resources", i)} if {
	some i, r in resources
}

has_value(v) if {
	is_string(v)
	trim_space(v) != ""
}

text_at(obj, path) if has_value(object.get(obj, path, ""))

finding(code, item_type, id, path) := {
	"code": code,
	"kind": rules[code].kind,
	"itemType": item_type,
	"itemId": id,
	"path": path,
	"message": rules[code].message,
}
