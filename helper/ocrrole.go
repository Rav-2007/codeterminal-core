package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	_ "image/gif" // the formats the daemon sends (daemon/images.go)
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"runtime"

	"mochiii/helper/internal/ort"
)

// THE OCR ROLE: `mochiii __ocr --model-dir D --onnxruntime-lib L`, one picture
// on standard input, one JSON object on standard output, then exit.
//
// ONE PROCESS A PICTURE, not a request to the embedder helper: that helper
// runs only when code search's model is downloaded, and OCR is for anyone with
// a model that cannot see. A process of its own also keeps the models' memory
// out of the daemon and gone when it ends: measured 2026-12-12, 108 MB at peak
// for a small picture, 387 MB for a full 1568x1000 screen of code (detection
// at that size is most of it). The
// daemon starts it only for a picture going to such a model
// (daemon/ocr.go), which is rare; opening the models takes a fraction of a
// second.

// OCRResult is what the role writes: the lines read, or why none could be.
type OCRResult struct {
	Lines []string `json:"lines"`
	Error string   `json:"error,omitempty"`
}

const (
	// ocrMaxInputBytes bounds the picture read. The daemon sends one it has
	// already scaled and encoded again, far under this.
	ocrMaxInputBytes = 24 << 20
	// ocrMaxPixels bounds the picture decoded, read from its header first.
	ocrMaxPixels = 50_000_000
)

// OCRMain runs the role and returns the process's exit status: 0 with the
// lines written, 1 with the reason written.
func OCRMain(args []string, stdin io.Reader, stdout io.Writer) int {
	fs := flag.NewFlagSet("mochiii __ocr", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	modelDir := fs.String("model-dir", "", "directory holding det.onnx, rec.onnx and dict.txt")
	lib := fs.String("onnxruntime-lib", "", "path to the onnxruntime shared library")
	if err := fs.Parse(args); err != nil {
		return ocrFail(stdout, err)
	}
	lines, err := readPictureText(*modelDir, *lib, stdin)
	if err != nil {
		return ocrFail(stdout, err)
	}
	if lines == nil {
		lines = []string{}
	}
	if err := json.NewEncoder(stdout).Encode(OCRResult{Lines: lines}); err != nil {
		return 1
	}
	return 0
}

func ocrFail(stdout io.Writer, err error) int {
	_ = json.NewEncoder(stdout).Encode(OCRResult{Error: err.Error()})
	return 1
}

func readPictureText(modelDir, lib string, stdin io.Reader) ([]string, error) {
	if runtime.GOOS == "darwin" && runtime.GOARCH == "amd64" {
		return nil, errors.New("there is no ONNX Runtime for Intel Macs")
	}
	if modelDir == "" || lib == "" {
		return nil, errors.New("--model-dir and --onnxruntime-lib are required")
	}
	data, err := io.ReadAll(io.LimitReader(stdin, ocrMaxInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the picture: %w", err)
	}
	if len(data) > ocrMaxInputBytes {
		return nil, fmt.Errorf("the picture is over %d MB", ocrMaxInputBytes>>20)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("reading the picture's header: %w", err)
	}
	if int64(cfg.Width)*int64(cfg.Height) > ocrMaxPixels {
		return nil, fmt.Errorf("the picture is %dx%d, over %d megapixels", cfg.Width, cfg.Height, ocrMaxPixels/1_000_000)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decoding the picture: %w", err)
	}
	if _, err := os.Stat(lib); err != nil {
		return nil, fmt.Errorf("onnxruntime shared library not found at %s: %w", lib, err)
	}
	if err := ort.Init(lib); err != nil {
		return nil, fmt.Errorf("initializing ONNX Runtime: %w", err)
	}
	defer ort.Destroy()
	o, err := NewOCR(modelDir)
	if err != nil {
		return nil, err
	}
	defer o.Close()
	return o.Read(img)
}
