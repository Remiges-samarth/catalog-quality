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
	"sync"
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
	// Code is the code-or-script decision model's answer, keyed like
	// Judge. When present it is what the code check reports, instead of
	// the judge's codeCheck.
	Code map[string]judge.CodeCheck `json:"code"`
}

// CodeClassifier answers the code-or-script check for one product without
// a generative model (internal/codecheck).
type CodeClassifier interface {
	Classify(name, description string) judge.CodeCheck
}

// Enricher gathers facts. Either part may be nil to skip it.
type Enricher struct {
	Media     *media.Inspector
	MaxImages int
	Judge     judge.Judge
	MaxJudged int
	// Code, when set, answers the code check for every product; the
	// judge's own codeCheck is then not used.
	Code CodeClassifier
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
		Capabilities: map[string]bool{"media": e.Media != nil, "judge": e.Judge != nil, "code": e.Code != nil},
		Media:        map[string]media.Facts{},
		Judge:        map[string]judge.Verdict{},
		Code:         map[string]judge.CodeCheck{},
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

	// The three kinds of check gather their facts at the same time:
	//   - images: download and measure every image (rule-based checks);
	//   - code: the decision model reads each product's text;
	//   - judge: the AI model. Each product starts as soon as its own first
	//     image is downloaded, reusing that download.
	// The judge takes by far the longest, so the response takes about as
	// long as the judge alone.
	start := time.Now()
	var (
		mu       sync.Mutex
		images   = map[string]*media.Image{}
		ready    = map[string]chan struct{}{} // closed when that URL is inspected
		wg       sync.WaitGroup
		mediaOut = map[string]media.Facts{}
		codeOut  = map[string]judge.CodeCheck{}
		judgeOut = map[string]judge.Verdict{}
		judgeErr []error
		branches []string // which of the three ran, for the log
	)
	for u := range keep {
		ready[u] = make(chan struct{})
	}

	if e.Media != nil && len(uris) > 0 {
		branches = append(branches, "images")
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			outcomes := map[string]int{}
			e.Media.InspectEach(ctx, uris, keep, func(u string, img *media.Image) {
				mu.Lock()
				images[u] = img
				if img != nil {
					mediaOut[u] = img.Facts
					outcomes[media.Outcome(img.Facts)]++
				}
				mu.Unlock()
				if ch, ok := ready[u]; ok {
					close(ch)
				}
			})
			logger.LogActivity("image checks finished", map[string]any{
				"durationMs": logctx.Ms(start), "uniqueUrls": len(outcomes), "outcomes": outcomes,
				"secondsLeft": logctx.Remaining(ctx),
			})
		}()
	} else {
		// No images will be fetched: nobody waits for one.
		for _, ch := range ready {
			close(ch)
		}
	}

	if e.Code != nil {
		branches = append(branches, "code (decision model)")
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			answers := map[string]int{}
			for _, res := range resources {
				c := e.Code.Classify(res.name, res.desc)
				codeOut[res.key] = c
				answers[c.Classification]++
				if c.Classification != judge.CodeNormal {
					logger.LogActivity("code check flagged a product", map[string]any{
						"product": res.key, "classification": c.Classification, "detectedType": c.DetectedType,
						"confidence": c.Confidence, "evidence": c.Evidence,
					})
				}
			}
			logger.LogActivity("code check finished (decision model)", map[string]any{
				"durationMs": logctx.Ms(start), "products": len(resources), "answers": answers,
			})
		}()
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
				first := res.images[0]
				if ch, ok := ready[first]; ok {
					p.LoadImage = func(ctx context.Context) []byte {
						select {
						case <-ch:
						case <-ctx.Done():
							return nil
						}
						mu.Lock()
						defer mu.Unlock()
						if img := images[first]; img != nil {
							return img.Preview
						}
						return nil
					}
				}
			}
			products = append(products, p)
		}
		if overLimit > 0 {
			logger.Warn().LogActivity("judge limit reached: the remaining products are not judged", map[string]any{
				"limit": e.MaxJudged, "notJudged": overLimit, "setting": "JUDGE_MAX_PRODUCTS",
			})
		}
		branches = append(branches, "judge (AI)")
		wg.Add(1)
		go func() {
			defer wg.Done()
			start := time.Now()
			verdicts, errs := e.Judge.Judge(ctx, products)
			judgeOut, judgeErr = verdicts, errs
			fields := map[string]any{
				"durationMs": logctx.Ms(start), "sent": len(products), "judged": len(verdicts),
				"failed": len(errs), "skippedNoName": skippedNoName, "secondsLeft": logctx.Remaining(ctx),
			}
			if ctx.Err() != nil {
				logger.Warn().LogActivity("judging stopped: time budget used up (raise CHECK_TIMEOUT_SECONDS or lower JUDGE_MAX_PRODUCTS)", fields)
			} else {
				logger.LogActivity("judging finished", fields)
			}
		}()
	}

	wg.Wait()
	r.Facts.Media, r.Facts.Code, r.Facts.Judge = mediaOut, codeOut, judgeOut
	r.Errors = append(r.Errors, judgeErr...)
	logger.LogActivity("fact gathering finished", map[string]any{
		"durationMs": logctx.Ms(start), "ranInParallel": branches,
		"secondsLeft": logctx.Remaining(ctx),
	})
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
