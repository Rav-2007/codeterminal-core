package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// WEBP PICTURES (images.go, golang.org/x/image/webp). The fixtures in
// testdata/webp were written by Pillow (libwebp): a 40×20 lossless picture,
// red on the left and half-transparent blue on the right; a 3000×1000 lossy
// green one; a 30×30 lossy one with alpha; a two-frame animation.

func webpFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "webp", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A WEBP IS READ AND SENT AS PNG: lossless, so its transparency survives.
//
// Neuter checks: refuse "webp" in prepareImage; decode it as JPEG output.
func TestAWebPIsSentAsPNG(t *testing.T) {
	for _, c := range []struct {
		name string
		w, h int
	}{{"lossless.webp", 40, 20}, {"lossyalpha.webp", 30, 30}} {
		part, why := prepareImage(webpFixture(t, c.name))
		if why != "" {
			t.Fatalf("%s was refused: %s", c.name, why)
		}
		if part.Mime != "image/png" || part.W != c.w || part.H != c.h {
			t.Fatalf("%s went as %s %d×%d, want image/png %d×%d", c.name, part.Mime, part.W, part.H, c.w, c.h)
		}
		img, err := png.Decode(bytes.NewReader(part.Data))
		if err != nil {
			t.Fatalf("%s: what is sent is not a PNG: %v", c.name, err)
		}
		if c.name == "lossless.webp" {
			r, _, _, a := img.At(5, 5).RGBA()
			_, _, b2, a2 := img.At(35, 5).RGBA()
			if r>>8 != 255 || a>>8 != 255 || b2 == 0 || a2>>8 < 120 || a2>>8 > 136 {
				t.Errorf("the pixels changed: left %d/%d, right blue %d alpha %d", r>>8, a>>8, b2>>8, a2>>8)
			}
		}
	}
}

// A LARGE WEBP IS SCALED like any other picture.
//
// Neuter check: skip shrinkImage for WebP.
func TestALargeWebPIsScaled(t *testing.T) {
	part, why := prepareImage(webpFixture(t, "lossy.webp"))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if part.W != imageLongSide || part.H != imageLongSide*1000/3000 {
		t.Errorf("3000×1000 went as %d×%d, want %d on the long side", part.W, part.H, imageLongSide)
	}
}

// A WEBP THAT CLAIMS TOO MANY PIXELS is refused from its header, before the
// decoder allocates for it.
//
// Neuter check: read WebP's size by decoding the whole picture first.
func TestAnOversizeWebPIsRefusedFromItsHeader(t *testing.T) {
	_, why := prepareImage(webpHeaderClaiming(16000, 16000))
	if !strings.Contains(why, "megapixels") {
		t.Errorf("a WebP header claiming 256 megapixels: %q", why)
	}
}

// webpHeaderClaiming is a VP8X header for a w×h canvas and nothing after it.
func webpHeaderClaiming(w, h int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(4+8+10))
	b.WriteString("WEBPVP8X")
	_ = binary.Write(&b, binary.LittleEndian, uint32(10))
	b.Write([]byte{0, 0, 0, 0}) // flags and reserved
	b.Write([]byte{byte(w - 1), byte((w - 1) >> 8), byte((w - 1) >> 16)})
	b.Write([]byte{byte(h - 1), byte((h - 1) >> 8), byte((h - 1) >> 16)})
	return b.Bytes()
}

// A TRUNCATED OR ANIMATED WEBP is refused with a reason, never sent half-read.
//
// Neuter check: drop the animated case from imageUnreadable.
func TestABrokenOrAnimatedWebPIsRefused(t *testing.T) {
	whole := webpFixture(t, "lossy.webp")
	if _, why := prepareImage(whole[:len(whole)/2]); why != "it could not be read as an image" {
		t.Errorf("half a WebP: %q", why)
	}
	if _, why := prepareImage(webpFixture(t, "anim.webp")); !strings.Contains(why, "animated WebP") {
		t.Errorf("an animated WebP: %q", why)
	}
}

// FUZZ: whatever bytes a named file holds, prepareImage returns a picture
// within the bounds or a reason, and never panics.
func FuzzPrepareImage(f *testing.F) {
	for _, n := range []string{"lossless.webp", "lossyalpha.webp", "anim.webp"} {
		f.Add(webpFixture(f, n))
	}
	f.Add(webpHeaderClaiming(100, 100))
	var small bytes.Buffer
	_ = png.Encode(&small, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
	f.Add(small.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && int64(cfg.Width)*int64(cfg.Height) > 4_000_000 {
			t.Skip("a large claimed canvas: bounded by maxImagePixels, but slow to fuzz")
		}
		part, why := prepareImage(data)
		if why != "" {
			if len(part.Data) != 0 {
				t.Fatalf("refused (%s) but carries %d bytes", why, len(part.Data))
			}
			return
		}
		if part.W < 1 || part.H < 1 || part.W > imageLongSide || part.H > imageLongSide || len(part.Data) == 0 {
			t.Fatalf("accepted out of bounds: %d×%d, %d bytes", part.W, part.H, len(part.Data))
		}
	})
}
