package helper

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mochiii/helper/internal/ort"
)

// realOCR opens the OCR models from the daemon's cache (or the folder
// MOCHIII_OCR_TEST_MODEL_DIR names), or skips: they are downloaded on first
// use, for a model that cannot see.
func realOCR(t *testing.T) *OCR {
	t.Helper()
	home, _ := os.UserHomeDir()
	dir := os.Getenv("MOCHIII_OCR_TEST_MODEL_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".mochiii", "models", "paddleocr-en-v3det-v5rec")
	}
	if _, err := os.Stat(filepath.Join(dir, ocrRecFile)); err != nil {
		t.Skipf("OCR models not cached at %s: %v", dir, err)
	}
	lib := filepath.Join(home, ".mochiii", "models", "onnxruntime-1.26.0", "libonnxruntime.so")
	if _, err := os.Stat(lib); err != nil {
		t.Skipf("onnxruntime not cached: %v", err)
	}
	var initErr error
	ortOnce.Do(func() { initErr = ort.Init(lib) })
	if initErr != nil {
		t.Skipf("initializing ONNX Runtime: %v", initErr)
	}
	o, err := NewOCR(dir)
	if err != nil {
		t.Fatalf("opening the OCR models: %v", err)
	}
	t.Cleanup(o.Close)
	return o
}

// THE CASE: a screenshot of a Go panic reads back line for line, in order,
// the blank line gone.
//
// Neuter checks: drop the unclip widening; keep repeats in ctcDecode; sort
// rows bottom to top; build RunFloat's tensor as int64.
func TestOCRReadsAScreenshotLineForLine(t *testing.T) {
	o := realOCR(t)
	f, err := os.Open(filepath.Join("testdata", "ocr_trace.png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.Read(img)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"panic: runtime error: index out of range [3] with length 3",
		"goroutine 1 [running]:",
		"main.parse(0xc000012345, 0x3)",
		"/home/user/app/retry.go:42 +0x1d",
		"exit status 2",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("read:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	blank, err := o.Read(image.NewGray(image.Rect(0, 0, 300, 200)))
	if err != nil || len(blank) != 0 {
		t.Errorf("a picture with no text read %q, %v", blank, err)
	}
}

// CTC: the best class at each step, repeats and blanks dropped, the class past
// the character list a space.
//
// Neuter checks: keep repeats; keep blanks; drop the space class.
func TestCTCDecodeDropsRepeatsAndBlanks(t *testing.T) {
	chars := []string{"a", "b"}
	// classes: 0 blank, 1 a, 2 b, 3 space
	steps := [][]float32{
		{0, 1, 0, 0}, {0, 1, 0, 0}, // a a -> a
		{1, 0, 0, 0},                 // blank
		{0, 1, 0, 0},                 // a again, after a blank
		{0, 0, 0, 1},                 // space
		{0, 0, .8, 0}, {0, 0, .6, 0}, // b b -> b
	}
	var out []float32
	for _, s := range steps {
		out = append(out, s...)
	}
	text, score := ctcDecode(out, len(steps), 4, chars)
	if text != "aa b" {
		t.Errorf("decoded %q, want %q", text, "aa b")
	}
	if score < 0.9 || score > 1 {
		t.Errorf("score %v", score)
	}
	if text, _ := ctcDecode(make([]float32, 8), 2, 4, chars); text != "" {
		t.Errorf("all blank decoded %q", text)
	}
}

// A box read without confidence, or as nothing but spaces, is dropped.
//
// Neuter checks: drop the score test; drop the empty test.
func TestAnUnsureBoxIsDropped(t *testing.T) {
	for _, c := range []struct {
		text  string
		score float32
		keep  bool
	}{{"exit status 2", 0.93, true}, {"~=-", 0.31, false}, {"   ", 0.99, false}, {"ok", ocrDropScore, true}} {
		if got := keepRecognised(c.text, c.score); got != c.keep {
			t.Errorf("keepRecognised(%q, %v) = %t", c.text, c.score, got)
		}
	}
}

// Detection runs at multiples of 32, the long side bounded.
func TestDetectionSizes(t *testing.T) {
	for _, c := range []struct{ w, h, ww, wh int }{
		{820, 220, 832, 224}, {10, 10, 32, 32}, {3200, 1000, 1600, 512},
	} {
		if w, h := detSize(c.w, c.h); w != c.ww || h != c.wh {
			t.Errorf("detSize(%d,%d) = %d,%d, want %d,%d", c.w, c.h, w, h, c.ww, c.wh)
		}
	}
}

// Each connected region over the threshold whose mean score passes is a box,
// widened and scaled back; a faint region and a speck are not.
//
// Neuter checks: drop the mean-score test; drop the minimum side.
func TestTextBoxesFromAProbabilityMap(t *testing.T) {
	w, h := 64, 32
	prob := make([]float32, w*h)
	fill := func(x0, y0, x1, y1 int, v float32) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				prob[y*w+x] = v
			}
		}
	}
	fill(4, 4, 30, 10, 0.9)   // text
	fill(40, 20, 60, 26, 0.4) // faint: over the pixel threshold, under the box one
	fill(2, 28, 4, 30, 0.9)   // a speck
	boxes := textBoxes(prob, w, h, 2, 2, 128, 64)
	if len(boxes) != 1 {
		t.Fatalf("boxes %v, want one", boxes)
	}
	b := boxes[0]
	// 26x6, unclip d = 156*1.5/64 = 3.66, scaled by 2.
	if b.Min.X != 0 || b.Min.Y != 0 || b.Max.X != 68 || b.Max.Y != 28 {
		t.Errorf("box %v, want (0,0)-(68,28)", b)
	}
}

// Rows top to bottom, boxes left to right in a row, a wide gap kept wide.
//
// Neuter check: drop the left-to-right sort within a row.
func TestReadingOrder(t *testing.T) {
	got := readingOrder([]ocrLine{
		{box: image.Rect(210, 40, 270, 60), text: "world"},
		{box: image.Rect(10, 0, 80, 20), text: "first"},
		{box: image.Rect(10, 42, 100, 62), text: "hello"},
		{box: image.Rect(108, 41, 160, 61), text: "there"},
	})
	want := []string{"first", "hello there    world"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The role refuses what it should before loading any model: no flags, a
// picture too big, bytes that are not a picture. Each says why, as JSON.
func TestTheOCRRoleRefusesBeforeLoading(t *testing.T) {
	for name, c := range map[string]struct {
		args  []string
		input []byte
		want  string
	}{
		"no flags":    {nil, []byte("x"), "required"},
		"not a image": {[]string{"--model-dir", "m", "--onnxruntime-lib", "l"}, []byte("hello"), "header"},
		"too big":     {[]string{"--model-dir", "m", "--onnxruntime-lib", "l"}, bytes.Repeat([]byte{0}, ocrMaxInputBytes+1), "over"},
		"bad flag":    {[]string{"--nope"}, nil, "nope"},
	} {
		var out bytes.Buffer
		if code := OCRMain(c.args, bytes.NewReader(c.input), &out); code != 1 {
			t.Errorf("%s: exit %d", name, code)
		}
		var res OCRResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil || !strings.Contains(res.Error, c.want) {
			t.Errorf("%s: %q (%v), want an error naming %q", name, out.String(), err, c.want)
		}
	}
}
