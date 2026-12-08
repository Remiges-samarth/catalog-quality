// Package media fetches catalog images and records facts about them --
// whether the URL answers, whether the bytes decode as an image, its size
// and how sharp it is -- so the Rego rules can judge image quality from
// recorded facts instead of fetching anything themselves.
package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "image/gif" // register decoders
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/ion/winroom/catalog-quality/internal/logctx"
)

// Facts is what was observed about one image URL.
type Facts struct {
	Reachable   bool   `json:"reachable"`
	Status      int    `json:"status,omitempty"`
	Error       string `json:"error,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
	TooLarge    bool   `json:"tooLarge,omitempty"`
	Decoded     bool   `json:"decoded"`
	Format      string `json:"format,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	// Sharpness is the strength of the image's strongest edges: the
	// 99.9th percentile of the absolute Laplacian of the image in
	// grayscale, scaled so its longer side is at most sharpnessSide
	// pixels. Blur weakens every edge, so a blurry image scores low even
	// where a sharp minimalist photo (few edges, plain background) scores
	// high. 0 to 1020; -1 when not measured.
	Sharpness float64   `json:"sharpness"`
	SHA256    string    `json:"sha256,omitempty"`
	FetchedAt time.Time `json:"fetchedAt"`
}

// Image is one inspected URL. Preview is set only for URLs the caller
// asked to keep: a JPEG no larger than previewSide on its longer side,
// small enough to hand to an image model.
type Image struct {
	Facts
	Preview []byte `json:"-"`
}

const (
	sharpnessSide  = 512
	previewSide    = 1024
	maxPixels      = 50_000_000
	maxRedirects   = 3
	userAgent      = "ion-catalog-quality/1.2 (catalog image check)"
	edgePercentile = 0.999
)

// Inspector fetches and measures images.
type Inspector struct {
	// PreviewSide is the longer side of kept previews, in pixels. Larger
	// previews show more detail to the judge but cost it more time.
	PreviewSide int
	client      *http.Client
	maxBytes    int64
	concurrency int
	now         func() time.Time
}

var errBlockedAddress = errors.New("address not allowed")

// New builds an Inspector. Unless allowPrivate is set, it refuses to
// connect to loopback, private, link-local and other internal addresses,
// so a catalog cannot make the service probe its own network.
func New(timeout time.Duration, maxBytes int64, concurrency int, allowPrivate bool) *Inspector {
	dialer := &net.Dialer{Timeout: timeout}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip := net.ParseIP(host)
			if ip == nil || internal(ip) {
				return fmt.Errorf("%w: %s", errBlockedAddress, host)
			}
			return nil
		}
	}
	transport := &http.Transport{
		Proxy:                 nil, // dial targets directly, so the address check sees them
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		MaxIdleConnsPerHost:   4,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   2 * timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("more than %d redirects", maxRedirects)
			}
			return nil
		},
	}
	if concurrency < 1 {
		concurrency = 1
	}
	return &Inspector{PreviewSide: previewSide, client: client, maxBytes: maxBytes, concurrency: concurrency, now: time.Now}
}

var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

func internal(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() ||
		cgnat.Contains(ip)
}

// Inspect fetches each URL once, at most concurrency at a time. keep names
// the URLs whose preview the caller needs.
func (in *Inspector) Inspect(ctx context.Context, uris []string, keep map[string]bool) map[string]*Image {
	out := make(map[string]*Image, len(uris))
	var mu sync.Mutex
	in.InspectEach(ctx, uris, keep, func(u string, img *Image) {
		mu.Lock()
		out[u] = img
		mu.Unlock()
	})
	return out
}

// InspectEach is Inspect with a callback: done is called once per unique
// URL as soon as that URL is inspected, from the fetching goroutine, so a
// caller can use one image while others are still downloading. done must
// be safe for concurrent use. InspectEach returns when every URL is done.
func (in *Inspector) InspectEach(ctx context.Context, uris []string, keep map[string]bool, done func(string, *Image)) {
	seen := make(map[string]bool, len(uris))
	sem := make(chan struct{}, in.concurrency)
	var wg sync.WaitGroup
	for _, u := range uris {
		if seen[u] {
			continue
		}
		seen[u] = true
		wg.Add(1)
		go func(u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			done(u, in.inspect(ctx, u, keep[u]))
		}(u)
	}
	wg.Wait()
}

func (in *Inspector) inspect(ctx context.Context, rawURL string, keepPreview bool) *Image {
	img := &Image{Facts: Facts{Sharpness: -1, FetchedAt: in.now().UTC()}}
	start := time.Now()
	var finalURL string
	defer func() { logImage(ctx, rawURL, finalURL, img, start) }()

	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		img.Error = "not an http(s) URL"
		return img
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		img.Error = err.Error()
		return img
	}
	req.Header.Set("Accept", "image/*")
	// Some image hosts (Wikimedia among them) refuse clients that do not
	// name themselves.
	req.Header.Set("User-Agent", userAgent)
	resp, err := in.client.Do(req)
	if err != nil {
		img.Error = err.Error()
		return img
	}
	defer resp.Body.Close()
	if resp.Request != nil && resp.Request.URL.String() != rawURL {
		finalURL = resp.Request.URL.String()
	}
	img.Status = resp.StatusCode
	img.ContentType = resp.Header.Get("Content-Type")
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		img.Error = resp.Status
		return img
	}
	img.Reachable = true

	data, err := io.ReadAll(io.LimitReader(resp.Body, in.maxBytes+1))
	if err != nil {
		img.Error = "reading body: " + err.Error()
		return img
	}
	if int64(len(data)) > in.maxBytes {
		img.TooLarge = true
		img.Error = fmt.Sprintf("larger than %d bytes", in.maxBytes)
		return img
	}
	img.Bytes = len(data)
	sum := sha256.Sum256(data)
	img.SHA256 = hex.EncodeToString(sum[:])

	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		img.Error = "not a decodable image: " + err.Error()
		return img
	}
	img.Format, img.Width, img.Height = format, cfg.Width, cfg.Height
	if cfg.Width*cfg.Height > maxPixels {
		img.Error = "too many pixels to measure"
		img.Decoded = true
		return img
	}
	decoded, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		img.Error = "image data is corrupted: " + err.Error()
		return img
	}
	img.Decoded = true
	img.Sharpness = Sharpness(decoded)
	if keepPreview {
		img.Preview = preview(decoded, in.PreviewSide)
	}
	return img
}

// Outcome names what happened to one image, for the logs.
func Outcome(f Facts) string {
	switch {
	case strings.Contains(f.Error, errBlockedAddress.Error()):
		return "blocked"
	case !f.Reachable:
		return "unreachable"
	case f.TooLarge:
		return "too_large"
	case !f.Decoded:
		return "corrupted"
	case f.Sharpness < 0:
		return "not_measured"
	default:
		return "ok"
	}
}

// logImage writes one line per image: debug when it loaded and decoded,
// info when the URL failed or the image did not decode (a catalog
// problem, reported as a finding), warn when the address was blocked.
func logImage(ctx context.Context, rawURL, finalURL string, img *Image, start time.Time) {
	logger := logctx.From(ctx)
	outcome := Outcome(img.Facts)
	fields := map[string]any{
		"url":        rawURL,
		"outcome":    outcome,
		"status":     img.Status,
		"durationMs": logctx.Ms(start),
		"bytes":      img.Bytes,
		"format":     img.Format,
		"width":      img.Width,
		"height":     img.Height,
		"sharpness":  img.Sharpness,
	}
	if finalURL != "" {
		fields["redirectedTo"] = finalURL
	}
	if img.Error != "" {
		fields["error"] = img.Error
	}
	if img.ContentType != "" {
		fields["contentType"] = img.ContentType
	}
	if len(img.Preview) > 0 {
		fields["previewBytes"] = len(img.Preview)
	}
	switch outcome {
	case "ok":
		logger.Debug0().LogActivity("image checked", fields)
	case "blocked":
		logger.Warn().LogActivity("image URL blocked: it points to an internal address", fields)
	default:
		logger.LogActivity("image problem", fields)
	}
}

// Sharpness returns the 99.9th percentile of the absolute 4-neighbour
// Laplacian of src in grayscale, after scaling it down to at most
// sharpnessSide pixels on its longer side so the value does not depend on
// the upload size.
//
// The whole-image Laplacian variance, the usual blur measure, mistakes a
// sharp photo of a white mug on a white table for a blurry one, because
// most of it has no edges at all. The strongest edges do not depend on how
// much of the picture is plain: on sample product photos sharp ones scored
// 65 and up, and the same photos blurred over 5x5 pixels 43 and below.
func Sharpness(src image.Image) float64 {
	gray := scaleGray(src, sharpnessSide)
	b := gray.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 3 || h < 3 {
		return 0
	}
	edges := make([]float64, 0, (w-2)*(h-2))
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			c := 4 * float64(gray.GrayAt(b.Min.X+x, b.Min.Y+y).Y)
			l := c -
				float64(gray.GrayAt(b.Min.X+x-1, b.Min.Y+y).Y) -
				float64(gray.GrayAt(b.Min.X+x+1, b.Min.Y+y).Y) -
				float64(gray.GrayAt(b.Min.X+x, b.Min.Y+y-1).Y) -
				float64(gray.GrayAt(b.Min.X+x, b.Min.Y+y+1).Y)
			if l < 0 {
				l = -l
			}
			edges = append(edges, l)
		}
	}
	sort.Float64s(edges)
	return edges[int(edgePercentile*float64(len(edges)-1))]
}

func fit(w, h, side int) (int, int) {
	if w <= side && h <= side {
		return w, h
	}
	if w >= h {
		return side, max(1, h*side/w)
	}
	return max(1, w*side/h), side
}

func scaleGray(src image.Image, side int) *image.Gray {
	b := src.Bounds()
	w, h := fit(b.Dx(), b.Dy(), side)
	dst := image.NewGray(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	return dst
}

func preview(src image.Image, side int) []byte {
	if side <= 0 {
		side = previewSide
	}
	b := src.Bounds()
	w, h := fit(b.Dx(), b.Dy(), side)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85}); err != nil {
		return nil
	}
	return buf.Bytes()
}
