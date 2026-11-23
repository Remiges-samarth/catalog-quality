// Package quality assesses a catalog against the published rule set and
// turns the rules' findings into a quality report: a score with
// reason codes per item, stamped with the time and the rule-set version
// applied (ION Catalog Services note, sections 3.1 and 3.2).
package quality

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/open-policy-agent/opa/v1/rego"

	"github.com/ion/winroom/catalog-quality/internal/rules"
)

const query = `ruleset := data.ion.catalog.quality.ruleset
rules := data.ion.catalog.quality.rules
findings := data.ion.catalog.quality.findings
items := data.ion.catalog.quality.items
not_run := data.ion.catalog.quality.not_run
catalog_id := data.ion.catalog.quality.catalog_id`

// RuleSet names the rules a report was produced with.
type RuleSet struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// Finding is one failed check on one item.
type Finding struct {
	Code     string `json:"code"`
	Kind     string `json:"kind"` // structural, compliance or content
	ItemType string `json:"itemType"`
	ItemID   string `json:"itemId"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	// Detail says what exactly failed: the URL, the value, the term.
	Detail string `json:"detail,omitempty"`
}

// Item is one catalog element with its own score and reason codes.
type Item struct {
	ItemType string   `json:"itemType"`
	ItemID   string   `json:"itemId"`
	Score    int      `json:"score"`
	Reasons  []string `json:"reasons"`
	// NotRun lists checks that could not be run on this item, because the
	// facts they need were not gathered. They count neither way.
	NotRun []string `json:"notRun,omitempty"`
}

// Report is the quality determination for one catalog.
type Report struct {
	CatalogID    string    `json:"catalogId"`
	AssessedAt   time.Time `json:"assessedAt"`
	RuleSet      RuleSet   `json:"ruleSet"`
	Score        int       `json:"score"`
	ChecksRun    int       `json:"checksRun"`
	ChecksFailed int       `json:"checksFailed"`
	ChecksNotRun int       `json:"checksNotRun"`
	Items        []Item    `json:"items"`
	Findings     []Finding `json:"findings"`
}

type ruleMeta struct {
	Kind      string `json:"kind"`
	AppliesTo string `json:"appliesTo"`
	Needs     string `json:"needs"`
}

type notRun struct {
	ItemType string `json:"itemType"`
	ItemID   string `json:"itemId"`
	Code     string `json:"code"`
}

type itemKey struct {
	ItemType string `json:"itemType"`
	ItemID   string `json:"itemId"`
}

// Assessor evaluates catalogs against one compiled rule set.
type Assessor struct {
	query rego.PreparedEvalQuery
}

// New compiles the given rule set once, for reuse across assessments.
func New(ctx context.Context, mods []rules.Module) (*Assessor, error) {
	opts := []func(*rego.Rego){rego.Query(query)}
	for _, m := range mods {
		opts = append(opts, rego.Module(m.Name, m.Source))
	}
	pq, err := rego.New(opts...).PrepareForEval(ctx)
	if err != nil {
		return nil, fmt.Errorf("quality: compiling rules: %w", err)
	}
	return &Assessor{query: pq}, nil
}

// Unwrap returns the Catalog object inside a catalog file envelope
// ({"catalogId", "version", "catalog": {...}}) and the envelope's
// catalogId, or body itself when it is not an envelope.
func Unwrap(body map[string]any) (catalog map[string]any, catalogID string) {
	if inner, ok := body["catalog"].(map[string]any); ok {
		id, _ := body["catalogId"].(string)
		return inner, id
	}
	return body, ""
}

// Assess runs the rules on body -- a decoded Catalog object or catalog
// file envelope -- with the gathered facts (nil for none), and scores the
// result. now stamps the report.
func (a *Assessor) Assess(ctx context.Context, body map[string]any, facts any, now time.Time) (Report, error) {
	catalog, id := Unwrap(body)
	input := map[string]any{"catalog": catalog}
	if id != "" {
		input["catalogId"] = id
	}
	if facts != nil {
		input["facts"] = facts
	}
	// Through JSON, so typed facts reach Rego as plain values.
	var plain map[string]any
	if err := convert(input, &plain); err != nil {
		return Report{}, fmt.Errorf("quality: preparing input: %w", err)
	}
	rs, err := a.query.Eval(ctx, rego.EvalInput(plain))
	if err != nil {
		return Report{}, fmt.Errorf("quality: evaluating rules: %w", err)
	}
	if len(rs) != 1 {
		return Report{}, fmt.Errorf("quality: rules returned %d results, want 1", len(rs))
	}
	b := rs[0].Bindings

	var (
		ruleSet  RuleSet
		meta     map[string]ruleMeta
		findings []Finding
		items    []itemKey
		skipped  []notRun
		catID    string
	)
	for name, dst := range map[string]any{"ruleset": &ruleSet, "rules": &meta, "findings": &findings, "items": &items, "not_run": &skipped, "catalog_id": &catID} {
		if err := convert(b[name], dst); err != nil {
			return Report{}, fmt.Errorf("quality: reading %s: %w", name, err)
		}
	}

	report := score(findings, items, meta, skipped)
	report.CatalogID = catID
	report.AssessedAt = now.UTC()
	report.RuleSet = ruleSet
	return report, nil
}

// score counts, per item, the checks that apply to its type and could be
// run, and the distinct checks it failed, and scores each item and the
// whole catalog as the percentage of checks passed.
func score(findings []Finding, items []itemKey, meta map[string]ruleMeta, skipped []notRun) Report {
	perType := map[string]int{}
	for _, m := range meta {
		perType[m.AppliesTo]++
	}
	notRunBy := map[itemKey][]string{}
	for _, s := range skipped {
		k := itemKey{s.ItemType, s.ItemID}
		notRunBy[k] = append(notRunBy[k], s.Code)
	}

	failed := map[itemKey]map[string]bool{}
	for _, f := range findings {
		k := itemKey{f.ItemType, f.ItemID}
		if failed[k] == nil {
			failed[k] = map[string]bool{}
		}
		failed[k][f.Code] = true
	}

	var r Report
	for _, it := range items {
		skip := notRunBy[it]
		sort.Strings(skip)
		run, codes := perType[it.ItemType]-len(skip), failed[it]
		reasons := make([]string, 0, len(codes))
		for c := range codes {
			reasons = append(reasons, c)
		}
		sort.Strings(reasons)
		r.Items = append(r.Items, Item{ItemType: it.ItemType, ItemID: it.ItemID, Score: percent(run-len(codes), run), Reasons: reasons, NotRun: skip})
		r.ChecksRun += run
		r.ChecksFailed += len(codes)
		r.ChecksNotRun += len(skip)
	}
	r.Score = percent(r.ChecksRun-r.ChecksFailed, r.ChecksRun)

	sort.Slice(r.Items, func(i, j int) bool {
		return itemLess(r.Items[i].ItemType, r.Items[i].ItemID, r.Items[j].ItemType, r.Items[j].ItemID)
	})
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].ItemType != findings[j].ItemType || findings[i].ItemID != findings[j].ItemID {
			return itemLess(findings[i].ItemType, findings[i].ItemID, findings[j].ItemType, findings[j].ItemID)
		}
		if findings[i].Code != findings[j].Code {
			return findings[i].Code < findings[j].Code
		}
		return findings[i].Path < findings[j].Path
	})
	r.Findings = findings
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	return r
}

var typeOrder = map[string]int{"catalog": 0, "provider": 1, "resource": 2, "offer": 3}

func itemLess(t1, id1, t2, id2 string) bool {
	if t1 != t2 {
		return typeOrder[t1] < typeOrder[t2]
	}
	return id1 < id2
}

func percent(part, whole int) int {
	if whole == 0 {
		return 100
	}
	return int(math.Round(100 * float64(part) / float64(whole)))
}

// convert copies a Rego result value (plain maps, slices and numbers)
// into a typed Go value through JSON.
func convert(v any, dst any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}
