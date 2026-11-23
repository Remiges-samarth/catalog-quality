package quality

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/ion/winroom/catalog-quality/internal/rules"
)

const goodCatalog = `{
  "id": "bpp.example.com/cat-groceries",
  "descriptor": {"name": "Groceries"},
  "provider": {"id": "provider-1", "descriptor": {"name": "Toko Contoh"}},
  "resources": [{
    "id": "item-1",
    "descriptor": {
      "name": "Keripik Singkong Balado 150 g",
      "shortDesc": "Crispy cassava chips",
      "mediaFile": [{"uri": "https://cdn.example.com/item-1.jpg", "mimeType": "image/jpeg"}]
    },
    "resourceAttributes": {
      "@type": "ion:IONTradeResource",
      "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeResource/v1/context.jsonld",
      "availability": {"status": "IN_STOCK"}
    }
  }],
  "offers": [{
    "id": "offer-1",
    "resourceIds": ["item-1"],
    "considerations": [{"id": "offer-1-price", "considerationAttributes": {"currency": "IDR", "totalAmount": 15000}}],
    "offerAttributes": {
      "@type": "ion:IONTradeOffer",
      "@context": "https://schema.ion.id/release1/schema/extension/trade/TradeOffer/v1/context.jsonld"
    }
  }]
}`

func newAssessor(t *testing.T) *Assessor {
	t.Helper()
	mods, err := rules.Load("")
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), mods)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func assess(t *testing.T, a *Assessor, doc string) Report {
	t.Helper()
	var in map[string]any
	if err := json.Unmarshal([]byte(doc), &in); err != nil {
		t.Fatal(err)
	}
	r, err := a.Assess(context.Background(), in, nil, time.Date(2026, 11, 16, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestGoodCatalogScoresFull(t *testing.T) {
	r := assess(t, newAssessor(t), goodCatalog)
	if r.Score != 100 || len(r.Findings) != 0 {
		t.Fatalf("score %d, findings %+v; want 100 and none", r.Score, r.Findings)
	}
	if r.CatalogID != "bpp.example.com/cat-groceries" {
		t.Fatalf("catalogId %q", r.CatalogID)
	}
	if r.RuleSet.ID != "ion-catalog-quality" || r.RuleSet.Version == "" {
		t.Fatalf("ruleSet %+v", r.RuleSet)
	}
	if len(r.Items) != 1 || r.Items[0].ItemType != "resource" {
		t.Fatalf("items %+v; want the 1 resource", r.Items)
	}
}

func TestEnvelopeIsUnwrapped(t *testing.T) {
	a := newAssessor(t)
	plain := assess(t, a, goodCatalog)
	wrapped := assess(t, a, `{"catalogId": "bpp.example.com/cat-groceries", "version": 3, "catalog": `+goodCatalog+`}`)
	if !reflect.DeepEqual(plain, wrapped) {
		t.Fatalf("envelope report differs\nplain   %+v\nwrapped %+v", plain, wrapped)
	}
}

func TestItemWithoutIDReportedByPosition(t *testing.T) {
	r := assess(t, newAssessor(t), `{"id": "c", "descriptor": {"name": "C"}, "provider": {"id": "p", "descriptor": {"name": "P"}}, "resources": [{"descriptor": {"name": "x"}}]}`)
	for _, it := range r.Items {
		if it.ItemType == "resource" {
			if it.ItemID != "resources[0]" {
				t.Fatalf("resource id %q; want resources[0]", it.ItemID)
			}
			return
		}
	}
	t.Fatal("resource item missing")
}
