package helper

import (
	"bufio"
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mochiii/helper/internal/ort"
)

// READING THE TEXT IN A PICTURE, FOR A MODEL THAT CANNOT SEE (2026-12-12).
//
// A question with a screenshot used to stop at "this model can't see images"
// whenever the model was text-only -- most local models. The daemon now runs
// this instead (`mochiii __ocr`, ocrrole.go): the picture's text is read here
// and goes to the model as text, and the person is told it was read, not seen.
//
// THE MODELS are PaddleOCR's (Apache-2.0), as ONNX, pinned by size and sha256
// in daemon/modelfetch.go and run through the same ONNX Runtime as code
// search:
//   - det.onnx, PP-OCRv3 mobile detection (2.4 MB): a probability map of where
//     text is, one value a pixel;
//   - rec.onnx, PP-OCRv5 English mobile recognition (7.8 MB): one text line,
//     48 pixels high, to a sequence of class scores;
//   - dict.txt, the 436 characters those classes are, after the CTC blank and
//     before the space.
//
// WHAT IS DONE HERE, as PaddleOCR's own inference does it, in plain Go:
// detection scales the picture to a multiple of 32, thresholds the map, and
// takes each connected region whose mean score passes as a text box, widened
// by the "unclip" distance the model was trained with. Each box is cut from the
// picture, scaled to 48 pixels high and recognised; the classes are decoded
// greedily (CTC: best class per step, repeats and blanks dropped). Boxes are
// put in reading order, rows top to bottom and boxes left to right.
//
// WHAT IT DOES NOT DO: text at an angle is read as its upright bounding box
// (screenshots are upright; a photographed page at a slant reads worse), and
// handwriting and non-Latin scripts are outside the English recogniser.

const (
	ocrDetFile  = "det.onnx"
	ocrRecFile  = "rec.onnx"
	ocrDictFile = "dict.txt"

	// ocrDetLongSide bounds the long side detection runs at. The daemon has
	// already scaled a picture to at most 1568 (daemon/images.go), and small
	// screenshot text is lost below its own size, so this leaves it alone.
	ocrDetLongSide = 1600
	// ocrDetThreshold is where a pixel counts as text, ocrBoxThreshold the
	// mean score a region needs, ocrUnclipRatio how far a box is widened:
	// PaddleOCR's defaults (det_db_thresh, det_db_box_thresh,
	// det_db_unclip_ratio).
	ocrDetThreshold = 0.3
	ocrBoxThreshold = 0.6
	ocrUnclipRatio  = 1.5
	// ocrMinBoxSide drops regions too small to hold a character.
	ocrMinBoxSide = 3

	// ocrRecHeight is the recogniser's input height, ocrRecMinWidth its
	// narrowest input (PaddleOCR's 3x48x320), ocrRecMaxWidth the widest line
	// recognised in one piece. A line wider than that is squeezed into it.
	ocrRecHeight   = 48
	ocrRecMinWidth = 320
	ocrRecMaxWidth = 3200
	// ocrDropScore drops a line the recogniser is unsure of (PaddleOCR's
	// drop_score).
	ocrDropScore = 0.5

	// ocrMaxBoxes bounds the lines read from one picture, ocrMaxTextBytes the
	// text returned. A page of code is under 100 lines.
	ocrMaxBoxes     = 400
	ocrMaxTextBytes = 32 << 10
)

// OCR reads the text in a picture.
type OCR struct {
	det, rec *ort.Session
	chars    []string // class i+1 is chars[i]; class len(chars)+1 is a space
}

// NewOCR opens the detection and recognition models in dir. ONNX Runtime
// must already be initialised.
func NewOCR(dir string) (*OCR, error) {
	chars, err := readOCRDict(filepath.Join(dir, ocrDictFile))
	if err != nil {
		return nil, err
	}
	det, err := ort.NewSession(filepath.Join(dir, ocrDetFile), []string{"x"}, []string{"fetch_name_0"}, 0)
	if err != nil {
		return nil, fmt.Errorf("opening the text detector: %w", err)
	}
	rec, err := ort.NewSession(filepath.Join(dir, ocrRecFile), []string{"x"}, []string{"fetch_name_0"}, 0)
	if err != nil {
		_ = det.Destroy()
		return nil, fmt.Errorf("opening the text recogniser: %w", err)
	}
	return &OCR{det: det, rec: rec, chars: chars}, nil
}

// Close releases both sessions.
func (o *OCR) Close() {
	_ = o.det.Destroy()
	_ = o.rec.Destroy()
}

func readOCRDict(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("opening the character list: %w", err)
	}
	defer func() { _ = f.Close() }() // read-only: a close error loses nothing
	var chars []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		chars = append(chars, strings.TrimRight(sc.Text(), "\r"))
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("reading the character list: %w", err)
	}
	if len(chars) == 0 {
		return nil, errors.New("the character list is empty")
	}
	return chars, nil
}

// Read returns the picture's text, one string a line of text in reading
// order, and nothing at all for a picture with no text.
func (o *OCR) Read(img image.Image) ([]string, error) {
	b := img.Bounds()
	if b.Dx() < 4 || b.Dy() < 4 {
		return nil, nil
	}
	w, h := detSize(b.Dx(), b.Dy())
	in := normalizeDet(scaleRGB(img, w, h), w, h)
	out, err := o.det.RunFloat([]int64{1, 3, int64(h), int64(w)}, in)
	if err != nil {
		return nil, fmt.Errorf("detecting text: %w", err)
	}
	if len(out.Shape) != 4 || out.Shape[2] != int64(h) || out.Shape[3] != int64(w) {
		return nil, fmt.Errorf("the text detector returned shape %v for a %dx%d picture", out.Shape, w, h)
	}
	boxes := textBoxes(out.Data, w, h, float64(b.Dx())/float64(w), float64(b.Dy())/float64(h), b.Dx(), b.Dy())

	var lines []ocrLine
	for _, r := range boxes {
		text, score, err := o.recognise(img, r.Add(b.Min))
		if err != nil {
			return nil, err
		}
		if !keepRecognised(text, score) {
			continue
		}
		lines = append(lines, ocrLine{box: r, text: text})
	}
	return readingOrder(lines), nil
}

// keepRecognised is whether a recognised box is kept: some text, read with
// enough confidence. A box the recogniser is unsure of is usually not text at
// all -- an icon, a rule, a bit of a picture -- and would reach the model as
// noise.
func keepRecognised(text string, score float32) bool {
	return score >= ocrDropScore && strings.TrimSpace(text) != ""
}

// recognise reads one box.
func (o *OCR) recognise(img image.Image, r image.Rectangle) (string, float32, error) {
	cw := int(math.Ceil(float64(ocrRecHeight) * float64(r.Dx()) / float64(r.Dy())))
	cw = min(max(cw, 1), ocrRecMaxWidth)
	width := max(cw, ocrRecMinWidth)
	crop := scaleRGB(subImage(img, r), cw, ocrRecHeight)
	in := normalizeRec(crop, cw, width)
	out, err := o.rec.RunFloat([]int64{1, 3, ocrRecHeight, int64(width)}, in)
	if err != nil {
		return "", 0, fmt.Errorf("recognising text: %w", err)
	}
	if len(out.Shape) != 3 || out.Shape[2] != int64(len(o.chars)+2) {
		return "", 0, fmt.Errorf("the text recogniser returned shape %v; its character list has %d", out.Shape, len(o.chars))
	}
	text, score := ctcDecode(out.Data, int(out.Shape[1]), int(out.Shape[2]), o.chars)
	return text, score, nil
}

// detSize is the size detection runs at: the long side at most
// ocrDetLongSide, each side a multiple of 32 and at least 32.
func detSize(w, h int) (int, int) {
	scale := 1.0
	if long := max(w, h); long > ocrDetLongSide {
		scale = float64(ocrDetLongSide) / float64(long)
	}
	round := func(v int) int {
		r := int(math.Round(float64(v)*scale/32)) * 32
		return max(r, 32)
	}
	return round(w), round(h)
}

// scaleRGB samples img to w x h, bilinear, as 8-bit RGB triples.
func scaleRGB(img image.Image, w, h int) []uint8 {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	src := make([]uint8, sw*sh*3)
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			// A transparent pixel reads as white, as a screenshot's page does.
			if a < 0xffff {
				inv := 0xffff - a
				r, g, bl = r+inv, g+inv, bl+inv
			}
			i := (y*sw + x) * 3
			src[i], src[i+1], src[i+2] = uint8(r>>8), uint8(g>>8), uint8(bl>>8)
		}
	}
	out := make([]uint8, w*h*3)
	fx := float64(sw) / float64(w)
	fy := float64(sh) / float64(h)
	for y := 0; y < h; y++ {
		sy := (float64(y)+0.5)*fy - 0.5
		y0 := int(math.Floor(sy))
		dy := sy - float64(y0)
		y0c, y1c := clampInt(y0, sh-1), clampInt(y0+1, sh-1)
		for x := 0; x < w; x++ {
			sx := (float64(x)+0.5)*fx - 0.5
			x0 := int(math.Floor(sx))
			dx := sx - float64(x0)
			x0c, x1c := clampInt(x0, sw-1), clampInt(x0+1, sw-1)
			for c := 0; c < 3; c++ {
				p00 := float64(src[(y0c*sw+x0c)*3+c])
				p01 := float64(src[(y0c*sw+x1c)*3+c])
				p10 := float64(src[(y1c*sw+x0c)*3+c])
				p11 := float64(src[(y1c*sw+x1c)*3+c])
				v := p00*(1-dx)*(1-dy) + p01*dx*(1-dy) + p10*(1-dx)*dy + p11*dx*dy
				out[(y*w+x)*3+c] = uint8(math.Round(v))
			}
		}
	}
	return out
}

func clampInt(v, hi int) int { return min(max(v, 0), hi) }

// Detection's input: channels in PaddleOCR's order (blue, green, red, as
// OpenCV reads a file), each value scaled to 0..1 and normalised with the
// ImageNet mean and deviation, in that same channel order.
var (
	detMean = [3]float32{0.485, 0.456, 0.406}
	detStd  = [3]float32{0.229, 0.224, 0.225}
)

func normalizeDet(rgb []uint8, w, h int) []float32 {
	out := make([]float32, 3*w*h)
	plane := w * h
	for i := 0; i < plane; i++ {
		for c := 0; c < 3; c++ {
			v := float32(rgb[i*3+(2-c)]) / 255 // c 0 is blue
			out[c*plane+i] = (v - detMean[c]) / detStd[c]
		}
	}
	return out
}

// normalizeRec is recognition's input: blue, green, red, each to -1..1, the
// crop on the left of a width-wide tensor and zeros after it.
func normalizeRec(rgb []uint8, cw, width int) []float32 {
	out := make([]float32, 3*ocrRecHeight*width)
	plane := ocrRecHeight * width
	for y := 0; y < ocrRecHeight; y++ {
		for x := 0; x < cw; x++ {
			for c := 0; c < 3; c++ {
				v := float32(rgb[(y*cw+x)*3+(2-c)]) / 255
				out[c*plane+y*width+x] = (v - 0.5) / 0.5
			}
		}
	}
	return out
}

// textBoxes turns detection's probability map (w x h) into boxes on the
// original picture (ow x oh): each connected region of pixels over the
// threshold whose mean score passes, widened by the unclip distance and
// scaled back by sx, sy.
func textBoxes(prob []float32, w, h int, sx, sy float64, ow, oh int) []image.Rectangle {
	seen := make([]bool, w*h)
	var boxes []image.Rectangle
	stack := make([]int, 0, 1024)
	for start := range prob {
		if seen[start] || prob[start] <= ocrDetThreshold {
			continue
		}
		seen[start] = true
		stack = append(stack[:0], start)
		minX, minY, maxX, maxY := w, h, -1, -1
		var sum float64
		n := 0
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%w, p/w
			minX, maxX = min(minX, x), max(maxX, x)
			minY, maxY = min(minY, y), max(maxY, y)
			sum += float64(prob[p])
			n++
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				nx, ny := x+d[0], y+d[1]
				if nx < 0 || ny < 0 || nx >= w || ny >= h {
					continue
				}
				q := ny*w + nx
				if !seen[q] && prob[q] > ocrDetThreshold {
					seen[q] = true
					stack = append(stack, q)
				}
			}
		}
		bw, bh := maxX-minX+1, maxY-minY+1
		if bw < ocrMinBoxSide || bh < ocrMinBoxSide || sum/float64(n) < ocrBoxThreshold {
			continue
		}
		// The region the model marks is the text's core; PaddleOCR widens it
		// by area x ratio / perimeter on every side to cover the whole text.
		d := float64(bw*bh) * ocrUnclipRatio / float64(2*(bw+bh))
		r := image.Rect(
			int(math.Floor((float64(minX)-d)*sx)), int(math.Floor((float64(minY)-d)*sy)),
			int(math.Ceil((float64(maxX+1)+d)*sx)), int(math.Ceil((float64(maxY+1)+d)*sy)),
		).Intersect(image.Rect(0, 0, ow, oh))
		if r.Dx() < ocrMinBoxSide || r.Dy() < ocrMinBoxSide {
			continue
		}
		boxes = append(boxes, r)
		if len(boxes) == ocrMaxBoxes {
			break
		}
	}
	return boxes
}

// ctcDecode reads the recogniser's output, steps x classes: the best class at
// each step, repeats and the blank (class 0) dropped. The score is the mean
// probability of the characters kept.
func ctcDecode(out []float32, steps, classes int, chars []string) (string, float32) {
	var sb strings.Builder
	var total float32
	kept := 0
	prev := -1
	for t := 0; t < steps; t++ {
		row := out[t*classes : (t+1)*classes]
		best, bestP := 0, row[0]
		for c, p := range row {
			if p > bestP {
				best, bestP = c, p
			}
		}
		if best != 0 && best != prev {
			switch {
			case best <= len(chars):
				sb.WriteString(chars[best-1])
			default:
				sb.WriteByte(' ')
			}
			total += bestP
			kept++
		}
		prev = best
	}
	if kept == 0 {
		return "", 0
	}
	return sb.String(), total / float32(kept)
}

// ocrLine is one recognised box.
type ocrLine struct {
	box  image.Rectangle
	text string
}

// readingOrder puts boxes into rows -- a box whose middle lies inside a row's
// height joins it -- rows top to bottom, boxes left to right, and returns one
// string a row. Boxes far apart in a row are kept apart by more space, as a
// table's columns are.
func readingOrder(lines []ocrLine) []string {
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].box.Min.Y < lines[j].box.Min.Y })
	type row struct {
		top, bottom int
		boxes       []ocrLine
	}
	var rows []*row
	for _, l := range lines {
		mid := (l.box.Min.Y + l.box.Max.Y) / 2
		var into *row
		for _, r := range rows {
			if mid >= r.top && mid < r.bottom {
				into = r
				break
			}
		}
		if into == nil {
			into = &row{top: l.box.Min.Y, bottom: l.box.Max.Y}
			rows = append(rows, into)
		}
		into.boxes = append(into.boxes, l)
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].top < rows[j].top })
	var out []string
	size := 0
	for _, r := range rows {
		sort.SliceStable(r.boxes, func(i, j int) bool { return r.boxes[i].box.Min.X < r.boxes[j].box.Min.X })
		var sb strings.Builder
		for i, b := range r.boxes {
			if i > 0 {
				gap := b.box.Min.X - r.boxes[i-1].box.Max.X
				if gap > 2*b.box.Dy() {
					sb.WriteString("    ")
				} else {
					sb.WriteByte(' ')
				}
			}
			sb.WriteString(strings.TrimSpace(b.text))
		}
		line := sb.String()
		if size+len(line) > ocrMaxTextBytes {
			break
		}
		size += len(line) + 1
		out = append(out, line)
	}
	return out
}

// subImage is the part of img inside r.
func subImage(img image.Image, r image.Rectangle) image.Image {
	if s, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		return s.SubImage(r)
	}
	return cropped{img, r}
}

type cropped struct {
	image.Image
	r image.Rectangle
}

func (c cropped) Bounds() image.Rectangle { return c.r }
