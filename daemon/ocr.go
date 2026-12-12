package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mochiii/helper"
	"mochiii/protocol"
)

// A PICTURE FOR A MODEL THAT CANNOT SEE (2026-12-12, docs/IMAGES.md).
//
// Until this, a question with a picture stopped at "this model can't see
// images" whenever the model was text-only -- which is most models run on the
// person's own machine. Now the text in the picture is read here, by OCR, and
// the model gets that instead, with the person told so (a picture_read_as_text
// notice). Never silently: an answer about a screenshot the model only read
// the words of is a different answer, and the person decides whether it is
// good enough.
//
// WHEN: only for a model known to take no images -- a provider that refused
// one for it (refusesImages), or a local server that says so (Ollama's
// capabilities without "vision", localfacts.go) -- at the one place every
// model call passes, openCompletion. A model that can see always gets the
// picture.
//
// HOW: `mochiii __ocr` (helper/ocrrole.go), this same program, one process a
// picture, reading PaddleOCR's models through the ONNX Runtime code search
// already uses. The models (10 MB) and ONNX Runtime are downloaded on first
// use, pinned by size and sha256 like every model here. Nothing leaves the
// machine but the text, and that only to the model the picture was for.
//
// IF IT CANNOT RUN -- the static musl build has no ONNX Runtime, an Intel Mac
// has none, a download fails -- the question stops as it did before, with the
// same line.

// ocrModelBaseURL is monkt/paddleocr-onnx (Apache-2.0, PaddleOCR's models
// converted to ONNX), pinned to one revision.
const ocrModelBaseURL = "https://huggingface.co/monkt/paddleocr-onnx/resolve/7b02d0a30a07ba2b92ad1ff5a8941ae2c633de65"

// ocrModelAssets: PP-OCRv3 mobile detection, PP-OCRv5 English mobile
// recognition and its 436 characters. Sizes and checksums read off the
// downloaded files on 2026-12-12.
var ocrModelAssets = []modelAsset{
	{
		name:      "det.onnx",
		url:       ocrModelBaseURL + "/detection/v3/det.onnx",
		size:      2429873,
		sha256Hex: "ee40e80071ba3a320d4efda75f3e22047a7d049e9bf7bcaaf9daea23fc21b935",
	},
	{
		name:      "rec.onnx",
		url:       ocrModelBaseURL + "/languages/english/rec.onnx",
		size:      7830888,
		sha256Hex: "4e16deb22c4da6468bdca539b2cd3c8687825538b67109177c47d359ab994cd7",
	},
	{
		name:      "dict.txt",
		url:       ocrModelBaseURL + "/languages/english/dict.txt",
		size:      1416,
		sha256Hex: "e025a66d31f327ba0c232e03f407ae8d105e1e709e7ccb3f408aa778c24e70d6",
	},
}

// defaultOCRCacheDir is where ocrModelAssets are cached.
func defaultOCRCacheDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolving home directory: %w", err)
	}
	return filepath.Join(home, ".mochiii", "models", "paddleocr-en-v3det-v5rec"), nil
}

const (
	// ocrTimeout bounds one picture's process. A full screen of small code
	// text took 3.9 s on a laptop.
	ocrTimeout = 90 * time.Second
	// ocrMaxOutputBytes bounds what the process may write back.
	ocrMaxOutputBytes = 1 << 20
	// ocrCacheEntries bounds the pictures whose text is remembered. An agent
	// turn sends its question on every call, so the same picture comes back
	// within one turn; a few is enough.
	ocrCacheEntries = 16
)

// pictureText reads the text in one prepared picture. A variable so tests can
// stand in for the process.
var pictureText = ocrProcess

// ocrLogger is where the first-use download is logged; the daemon's log.
var ocrLogger = log.Default()

// ocrOne lets one picture be read at a time: the models take memory while
// they run, and two questions at once are rare.
var ocrOne = make(chan struct{}, 1)

// ocrProcess runs `mochiii __ocr` over data.
func ocrProcess(ctx context.Context, data []byte) ([]string, error) {
	if !helper.CodeSearchBuilt {
		return nil, errors.New("this build of Mochiii has no ONNX Runtime")
	}
	select {
	case ocrOne <- struct{}{}:
		defer func() { <-ocrOne }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ortDir, err := defaultONNXRuntimeCacheDir()
	if err != nil {
		return nil, err
	}
	lib, err := EnsureONNXRuntimeLib(ctx, ortDir, ocrLogger)
	if err != nil {
		return nil, err
	}
	modelDir, err := defaultOCRCacheDir()
	if err != nil {
		return nil, err
	}
	if _, err := EnsureModelFiles(ctx, modelDir, ocrModelAssets, ocrLogger); err != nil {
		return nil, err
	}
	bin, err := ownProgram()
	if err != nil {
		return nil, fmt.Errorf("finding this program to run OCR: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, ocrTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, ocrRoleArg, "--model-dir", modelDir, "--onnxruntime-lib", lib)
	cmd.Env = helperEnv()
	cmd.Stdin = bytes.NewReader(data)
	out := &boundedBuffer{max: ocrMaxOutputBytes}
	cmd.Stdout = out
	runErr := cmd.Run()
	var res helper.OCRResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		if runErr != nil {
			return nil, fmt.Errorf("the OCR process: %w", runErr)
		}
		return nil, fmt.Errorf("reading the OCR process's answer: %w", err)
	}
	if res.Error != "" {
		return nil, errors.New(res.Error)
	}
	if runErr != nil {
		return nil, fmt.Errorf("the OCR process: %w", runErr)
	}
	return res.Lines, nil
}

// boundedBuffer keeps at most max bytes and drops the rest.
type boundedBuffer struct {
	bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

var _ io.Writer = (*boundedBuffer)(nil)

// ocrCache remembers what pictures said, by their bytes' sha256.
var ocrCache struct {
	sync.Mutex
	lines map[[32]byte][]string
}

func readPicture(ctx context.Context, data []byte) ([]string, error) {
	key := sha256.Sum256(data)
	ocrCache.Lock()
	lines, ok := ocrCache.lines[key]
	ocrCache.Unlock()
	if ok {
		return lines, nil
	}
	lines, err := pictureText(ctx, data)
	if err != nil {
		return nil, err
	}
	ocrCache.Lock()
	if ocrCache.lines == nil || len(ocrCache.lines) >= ocrCacheEntries {
		ocrCache.lines = map[[32]byte][]string{}
	}
	ocrCache.lines[key] = lines
	ocrCache.Unlock()
	return lines, nil
}

// pictureNoticeKey carries a turn's way of telling its person that a
// picture was read as text (withImages installs it).
type pictureNoticeKey struct{}

func withPictureNotice(ctx context.Context, notice func(protocol.Degradation)) context.Context {
	return context.WithValue(ctx, pictureNoticeKey{}, notice)
}

// readTextInstead returns messages with every picture replaced by the text
// OCR read from it, and true; or false, logged, when OCR could not run.
func readTextInstead(ctx context.Context, model string, messages []chatMessage) ([]chatMessage, bool) {
	out := append([]chatMessage(nil), messages...)
	var names []string
	for i, m := range out {
		if len(m.Images) == 0 {
			continue
		}
		var b strings.Builder
		b.WriteString(m.Content)
		for n, p := range m.Images {
			lines, err := readPicture(ctx, p.Data)
			if err != nil {
				ocrLogger.Printf("OCR for %s (a model that takes no images): %v", model, err)
				return nil, false
			}
			name := pictureName(p, n)
			names = append(names, name)
			b.WriteString("\n\n")
			b.WriteString(ocrBlock(name, lines))
		}
		out[i].Content = b.String()
		out[i].Images = nil
	}
	if notice, ok := ctx.Value(pictureNoticeKey{}).(func(protocol.Degradation)); ok && len(names) > 0 {
		notice(protocol.Degradation{
			Component: protocol.DegradedPictureReadAsText,
			Detail: "this model can't see pictures, so the text in " + strings.Join(names, ", ") +
				" was read on this machine (OCR) and sent instead: layout, colours and anything that isn't text never reached it",
		})
	}
	return out, true
}

// pictureName is how a picture is named to the model and the person.
func pictureName(p imagePart, n int) string {
	if p.Name != "" {
		return p.Name
	}
	return fmt.Sprintf("image %d", n+1)
}

// ocrBlockEnd closes a picture's text. The picture's own text cannot end the
// block early: a line of it that says the same is changed (ocrBlock).
const ocrBlockEnd = "[end of the text read from "

// ocrBlock is one picture's text as the model reads it: what it is, then the
// text, scrubbed of credentials as a typed question is (a screenshot of a
// terminal holds keys as often as a paste does), then where it ends.
func ocrBlock(name string, lines []string) string {
	if len(lines) == 0 {
		return "[" + name + ": a picture the model cannot see. OCR found no text in it.]"
	}
	text, _ := scrub(strings.Join(lines, "\n"), false)
	text = strings.ReplaceAll(text, ocrBlockEnd, "(end of the text read from ")
	return "[" + name + ": a picture the model cannot see. Its text, read by OCR -- the layout, colours " +
		"and anything that is not text are lost, and a character may be misread:]\n" +
		text + "\n" + ocrBlockEnd + name + "]"
}
