package enrich

import (
	"context"
	"testing"

	"github.com/ion/winroom/catalog-quality/internal/judge"
)

type fakeCode struct{ seen map[string]string }

func (f *fakeCode) Classify(name, description string) judge.CodeCheck {
	f.seen[name] = description
	if name == "bad" {
		return judge.CodeCheck{Classification: judge.CodeOrScript}
	}
	return judge.CodeCheck{Classification: judge.CodeNormal}
}

func TestRunWithCodeClassifier(t *testing.T) {
	code := &fakeCode{seen: map[string]string{}}
	e := &Enricher{Code: code}
	catalog := map[string]any{"resources": []any{
		map[string]any{"id": "p1", "descriptor": map[string]any{"name": "bad", "shortDesc": "short", "longDesc": "long"}},
		map[string]any{"descriptor": map[string]any{"name": "good"}},
	}}
	r := e.Run(context.Background(), catalog)
	if !r.Facts.Capabilities["code"] || r.Facts.Capabilities["judge"] || r.Facts.Capabilities["media"] {
		t.Errorf("capabilities = %v", r.Facts.Capabilities)
	}
	if r.Facts.Code["p1"].Classification != judge.CodeOrScript || r.Facts.Code["resources[1]"].Classification != judge.CodeNormal {
		t.Errorf("code facts = %+v", r.Facts.Code)
	}
	if code.seen["bad"] != "short\nlong" {
		t.Errorf("description given to the classifier = %q, want the short and long description", code.seen["bad"])
	}
}
