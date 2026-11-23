package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// photo draws a product-like image: a checkerboard, sharp when blur is 0
// and smeared by a box blur of the given radius otherwise.
func photo(w, h, blur int) []byte {
	src := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if (x/16+y/16)%2 == 0 {
				src.SetGray(x, y, color.Gray{Y: 230})
			} else {
				src.SetGray(x, y, color.Gray{Y: 30})
			}
		}
	}
	img := image.Image(src)
	if blur > 0 {
		dst := image.NewGray(src.Bounds())
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				sum, n := 0, 0
				for dy := -blur; dy <= blur; dy++ {
					for dx := -blur; dx <= blur; dx++ {
						if p := (image.Point{x + dx, y + dy}); p.In(src.Bounds()) {
							sum += int(src.GrayAt(p.X, p.Y).Y)
							n++
						}
					}
				}
				dst.SetGray(x, y, color.Gray{Y: uint8(sum / n)})
			}
		}
		img = dst
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90})
	return buf.Bytes()
}

func TestInspect(t *testing.T) {
	sharp, blurry, small := photo(600, 600, 0), photo(600, 600, 12), photo(120, 90, 0)
	mux := http.NewServeMux()
	serve := func(path string, body []byte) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(body)
		})
	}
	serve("/sharp.jpg", sharp)
	serve("/blurry.jpg", blurry)
	serve("/small.jpg", small)
	serve("/truncated.jpg", sharp[:len(sharp)/2])
	serve("/html.jpg", []byte("<html>not an image</html>"))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	in := New(5*time.Second, 1<<20, 4, true)
	u := func(p string) string { return srv.URL + p }
	got := in.Inspect(context.Background(), []string{
		u("/sharp.jpg"), u("/blurry.jpg"), u("/small.jpg"), u("/truncated.jpg"), u("/html.jpg"), u("/missing.jpg"), "ftp://example.com/x.jpg",
	}, map[string]bool{u("/sharp.jpg"): true})

	s := got[u("/sharp.jpg")]
	if !s.Reachable || !s.Decoded || s.Width != 600 || s.Sharpness < 200 || len(s.Preview) == 0 {
		t.Errorf("sharp: %+v", s.Facts)
	}
	if b := got[u("/blurry.jpg")]; !b.Decoded || b.Sharpness >= 50 {
		t.Errorf("blurry: sharpness %.1f, want under 50", b.Sharpness)
	}
	if sm := got[u("/small.jpg")]; sm.Width != 120 || sm.Height != 90 {
		t.Errorf("small: %dx%d", sm.Width, sm.Height)
	}
	for _, p := range []string{"/truncated.jpg", "/html.jpg"} {
		if c := got[u(p)]; !c.Reachable || c.Decoded || c.Error == "" {
			t.Errorf("%s: want reachable but not decoded, got %+v", p, c.Facts)
		}
	}
	if m := got[u("/missing.jpg")]; m.Reachable || m.Status != 404 {
		t.Errorf("missing: %+v", m.Facts)
	}
	if f := got["ftp://example.com/x.jpg"]; f.Reachable || f.Error == "" {
		t.Errorf("ftp: %+v", f.Facts)
	}
	if got[u("/blurry.jpg")].Preview != nil {
		t.Error("preview kept for a URL not asked for")
	}
}

func TestPrivateAddressesBlocked(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(photo(400, 400, 0)) }))
	defer srv.Close()
	got := New(5*time.Second, 1<<20, 1, false).Inspect(context.Background(), []string{srv.URL + "/x.jpg"}, nil)
	if f := got[srv.URL+"/x.jpg"]; f.Reachable || !strings.Contains(f.Error, "not allowed") {
		t.Errorf("loopback image fetched: %+v", f.Facts)
	}
}
