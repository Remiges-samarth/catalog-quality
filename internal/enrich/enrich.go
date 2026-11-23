// Package enrich gathers the facts the content rules need but cannot get
// from the catalog JSON alone: what each image URL actually returns, and,
// when a judge is configured, a model's verdict on each product. The facts
// go into the Rego input next to the catalog, so the rules stay pure and
// anyone holding the same facts reaches the same result.
package enrich

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ion/winroom/catalog-quality/internal/judge"
	"github.com/ion/winroom/catalog-quality/internal/logctx"
	"github.com/ion/winroom/catalog-quality/internal/media"
)

// Facts is the "facts" member of the Rego input.
type Facts struct {
	// Capabilities says which kinds of fact were gathered at all.
	Capabilities map[string]bool `json:"capabilities"`
	// Media is keyed by image URL.
	Media map[string]media.Facts `json:"media"`
	// Judge is keyed by resource id, or "resources[i]" for one without.
	Judge map[string]judge.Verdict `json:"judge"`
}

// Enricher gathers facts. Either part may be nil to skip it.
type Enricher struct {
	Media     *media.Inspector
	MaxImages int
	Judge     judge.Judge
	MaxJudged int
}

// Result is the gathered facts plus what went wrong while gathering them.
type Result struct {
	Facts  Facts
	Errors []error
}

type resource struct {
	key    string
	name   string
	desc   string
	specs  string
	images []string
}

// reserve is the time Run leaves before ctx's deadline, so the rules can
// still run on whatever facts were gathered.
const reserve = 15 * time.Second

// Run gathers facts for catalog, an unwrapped Catalog object. It stops
// early enough before ctx's deadline for the rules to run; products not
// judged by then report the judge checks as not run.
func (e *Enricher) Run(ctx context.Context, catalog map[string]any) Result {
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline.Add(-reserve))
		defer cancel()
	}
	r := Result{Facts: Facts{
		Capabilities: map[string]bool{"media": e.Media != nil, "judge": e.Judge != nil},
		Media:        map[string]media.Facts{},
		Judge:        map[string]judge.Verdict{},
	}}
	logger := logctx.From(ctx)
	resources := collect(catalog)

	// Fetch every image (up to MaxImages), keeping a preview of each
	// product's first image for the judge.
	var uris []string
	keep := map[string]bool{}
	totalImages, noImage := 0, 0
	for _, res := range resources {
		totalImages += len(res.images)
		if len(res.images) == 0 {
			noImage++
		}
		for i, u := range res.images {
			if e.MaxImages > 0 && len(uris) >= e.MaxImages {
				break
			}
			uris = append(uris, u)
			if i == 0 && e.Judge != nil {
				keep[u] = true
			}
		}
	}
	logger.LogActivity("fact gathering started", map[string]any{
		"resources":             len(resources),
		"imageUrls":             totalImages,
		"resourcesWithoutImage": noImage,
		"imageChecks":           e.Media != nil,
		"judge":                 e.Judge != nil,
		"secondsLeft":           logctx.Remaining(ctx),
	})
	if e.Media != nil && len(uris) < totalImages {
		logger.Warn().LogActivity("image limit reached: the remaining images are not checked", map[string]any{
			"limit": e.MaxImages, "notChecked": totalImages - len(uris), "setting": "MEDIA_MAX_IMAGES",
		})
	}

	var images map[string]*media.Image
	if e.Media != nil && len(uris) > 0 {
		start := time.Now()
		images = e.Media.Inspect(ctx, uris, keep)
		outcomes := map[string]int{}
		for u, img := range images {
			if img != nil {
				r.Facts.Media[u] = img.Facts
				outcomes[media.Outcome(img.Facts)]++
			}
		}
		logger.LogActivity("image checks finished", map[string]any{
			"durationMs": logctx.Ms(start), "uniqueUrls": len(images), "outcomes": outcomes,
			"secondsLeft": logctx.Remaining(ctx),
		})
	}

	if e.Judge != nil {
		var products []judge.Product
		skippedNoName, overLimit := 0, 0
		for _, res := range resources {
			if res.name == "" {
				skippedNoName++
				logger.Debug0().LogActivity("product not sent to the judge: it has no name", map[string]any{"product": res.key})
				continue
			}
			if e.MaxJudged > 0 && len(products) >= e.MaxJudged {
				overLimit++
				continue
			}
			p := judge.Product{Key: res.key, Name: res.name, Description: res.desc, Specifications: res.specs}
			if len(res.images) > 0 {
				if img := images[res.images[0]]; img != nil {
					p.Image = img.Preview
				}
			}
			products = append(products, p)
		}
		if overLimit > 0 {
			logger.Warn().LogActivity("judge limit reached: the remaining products are not judged", map[string]any{
				"limit": e.MaxJudged, "notJudged": overLimit, "setting": "JUDGE_MAX_PRODUCTS",
			})
		}
		start := time.Now()
		verdicts, errs := e.Judge.Judge(ctx, products)
		r.Facts.Judge = verdicts
		r.Errors = append(r.Errors, errs...)
		fields := map[string]any{
			"durationMs": logctx.Ms(start), "sent": len(products), "judged": len(verdicts),
			"failed": len(errs), "skippedNoName": skippedNoName, "secondsLeft": logctx.Remaining(ctx),
		}
		if ctx.Err() != nil {
			logger.Warn().LogActivity("judging stopped: time budget used up (raise CHECK_TIMEOUT_SECONDS or lower JUDGE_MAX_PRODUCTS)", fields)
		} else {
			logger.LogActivity("judging finished", fields)
		}
	}
	return r
}

func collect(catalog map[string]any) []resource {
	list, _ := catalog["resources"].([]any)
	out := make([]resource, 0, len(list))
	for i, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		key, _ := m["id"].(string)
		if strings.TrimSpace(key) == "" {
			key = fmt.Sprintf("resources[%d]", i)
		}
		desc, _ := m["descriptor"].(map[string]any)
		attrs, _ := m["resourceAttributes"].(map[string]any)

		res := resource{key: key, name: str(desc, "name")}
		res.desc = join(str(desc, "shortDesc"), str(desc, "longDesc"), str(attrs, "productHighlights"))
		res.specs = specs(attrs)
		files, _ := desc["mediaFile"].([]any)
		for _, f := range files {
			if fm, ok := f.(map[string]any); ok {
				if u := str(fm, "uri"); u != "" {
					res.images = append(res.images, u)
				}
			}
		}
		out = append(out, res)
	}
	return out
}

// specs renders everything the seller stated about the product as
// attributes: the free-text specifications plus the structured attribute
// pack (weight, colour, material and so on), without JSON-LD noise.
func specs(attrs map[string]any) string {
	if attrs == nil {
		return ""
	}
	rest := map[string]any{}
	for k, v := range attrs {
		switch k {
		case "@type", "@context", "specifications", "productHighlights", "availability":
			continue
		}
		rest[k] = v
	}
	var parts []string
	if s := str(attrs, "specifications"); s != "" {
		parts = append(parts, s)
	}
	if len(rest) > 0 {
		if b, err := json.Marshal(rest); err == nil {
			parts = append(parts, "Attributes: "+string(b))
		}
	}
	return strings.Join(parts, "\n")
}

func str(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return strings.TrimSpace(s)
}

func join(parts ...string) string {
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	return strings.Join(keep, "\n")
}
