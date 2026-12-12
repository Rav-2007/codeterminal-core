package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/webp"

	"mochiii/editapply"
	"mochiii/protocol"
)

// IMAGES WITH A QUESTION (docs/IMAGES.md).
//
// The terminal attaches a picture three ways -- a dragged-in path, @shot.png,
// ctrl+v with an image on the clipboard -- and sends each as a PATH
// (AttachedOutput, Kind "image", or a Kind "file" mention that turns out to be
// a picture). This daemon reads it, checks it, scales it and re-encodes it,
// and the provider gets it inside the question's message as an OpenAI-style
// content part. Nothing of it is stored: the stored question is what was typed,
// "[image 1: error.png] what's wrong here".
//
// WHAT IS CHECKED, IN ORDER, BEFORE ANYTHING IS DECODED:
//   - where it is: a project file through read_file's gate; anything outside
//     the project except a credential location (outsideReadRefusal), because the
//     user named it;
//   - its size on disk, at most maxImageFileBytes;
//   - its first bytes: PNG, JPEG, GIF or WebP (golang.org/x/image/webp, the
//     Go team's decoder, pure Go; an animated WebP is refused);
//   - its dimensions, from the header alone (DecodeConfig), at most
//     maxImagePixels -- so a small file that claims to be enormous (a
//     decompression bomb) never reaches the decoder.
//
// Then it is decoded, scaled to at most imageLongSide on its long side by
// shrinkImage (an area average, no dependency), and encoded again: PNG as PNG,
// JPEG as JPEG, GIF as a PNG of its first frame, WebP as PNG (lossless, keeps
// transparency; the 4 MB fallback below makes a photo a JPEG). Encoding it again is what
// drops EXIF, GPS and every other chunk the file carried.

const (
	// maxImagesPerQuestion bounds what one question carries.
	maxImagesPerQuestion = 4
	// maxImageFileBytes is the largest file read.
	maxImageFileBytes = 20 << 20
	// maxImagePixels is the most pixels decoded (50 megapixels).
	maxImagePixels = 50_000_000
	// imageLongSide is the long side an image is scaled down to: what the
	// common vision models take without scaling again themselves.
	imageLongSide    = 1568
	imageJPEGQuality = 85
	// maxImagePNGBytes is the largest PNG sent: a screenshot compresses far
	// below it, a photograph saved as PNG may not, and some providers refuse a
	// picture over 5 MB. One past it is sent as a JPEG instead.
	maxImagePNGBytes = 4 << 20
	// imageTokenArea is the pixels a model counts as one token, roughly
	// (width*height/750 is the common published estimate). Used only to size
	// requests, never to bill.
	imageTokenArea = 750
)

// AttachedKindImage is protocol's Kind for a picture, named here as well so
// the daemon's checks read as its own.
const attachedKindImage = protocol.AttachedKindImage

// imagePart is one image ready to send.
type imagePart struct {
	Mime string
	Data []byte // encoded, as sent
	W, H int
	From string // the tool that returned it (toolimages.go); "" for the question's own
	// Name is the file's name, for a model that cannot see it (ocr.go).
	Name string
}

func (p imagePart) dataURL() string {
	return "data:" + p.Mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
}

// tokens estimates what the image costs a model, for the size fit.
func (p imagePart) tokens() int {
	return max(p.W*p.H/imageTokenArea, 85)
}

// imageBytes is the images' share of messageBytes: their estimated tokens at
// four bytes a token, the size fit's rough rate for text. Never their base64,
// which is many times what they cost.
func imageBytes(m chatMessage) int {
	n := 0
	for _, p := range m.Images {
		n += p.tokens() * 4
	}
	return n
}

// contentPart is one part of an OpenAI-style content array.
type contentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

// MarshalJSON writes a message as it always was -- byte for byte -- unless it
// carries images. Then its content is the array every OpenAI-compatible
// endpoint takes: the text first, then each image as a data URL.
func (m chatMessage) MarshalJSON() ([]byte, error) {
	type plain chatMessage // the same fields, without this method
	if len(m.Images) == 0 {
		return json.Marshal(plain(m))
	}
	parts := []contentPart{{Type: "text", Text: m.Content}}
	for _, p := range m.Images {
		parts = append(parts, contentPart{Type: "image_url", ImageURL: &imageURL{URL: p.dataURL()}})
	}
	return json.Marshal(struct {
		plain
		Content []contentPart `json:"content"`
	}{plain(m), parts})
}

// hasImages reports whether any message carries an image.
func hasImages(messages []chatMessage) bool {
	for _, m := range messages {
		if len(m.Images) > 0 {
			return true
		}
	}
	return false
}

// withoutImageData is messages with no images, for anything that sizes a
// request by its text (fitOutputCap).
func withoutImageData(messages []chatMessage) []chatMessage {
	if !hasImages(messages) {
		return messages
	}
	out := make([]chatMessage, len(messages))
	for i, m := range messages {
		m.Images = nil
		out[i] = m
	}
	return out
}

// imageFormat names an image by its first bytes: "png", "jpeg", "gif", "webp",
// or "" for anything else.
func imageFormat(head []byte) string {
	switch {
	case bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(head, []byte{0xFF, 0xD8, 0xFF}):
		return "jpeg"
	case bytes.HasPrefix(head, []byte("GIF87a")), bytes.HasPrefix(head, []byte("GIF89a")):
		return "gif"
	case len(head) >= 12 && bytes.Equal(head[:4], []byte("RIFF")) && bytes.Equal(head[8:12], []byte("WEBP")):
		return "webp"
	}
	return ""
}

// isImageFile reports whether the file at full starts like an image.
func isImageFile(full string) bool {
	f, err := os.Open(full)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }() // read-only
	head := make([]byte, 16)
	n, _ := f.Read(head)
	return imageFormat(head[:n]) != ""
}

// prepareImage checks, decodes, scales and encodes data again. refused says
// why it cannot go, in words for the user.
func prepareImage(data []byte) (part imagePart, refused string) {
	format := imageFormat(data)
	switch format {
	case "":
		return part, "it is not a PNG, JPEG, GIF or WebP image"
	}
	var cfg image.Config
	var err error
	if format == "webp" {
		cfg, err = webp.DecodeConfig(bytes.NewReader(data))
	} else {
		cfg, _, err = image.DecodeConfig(bytes.NewReader(data))
	}
	if err != nil {
		return part, imageUnreadable(format, data)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return part, fmt.Sprintf("it is %d×%d, more than the %d megapixels an image may have", cfg.Width, cfg.Height, maxImagePixels/1_000_000)
	}
	var img image.Image
	switch format {
	case "gif":
		img, err = gif.Decode(bytes.NewReader(data)) // the first frame
	case "webp":
		img, err = webp.Decode(bytes.NewReader(data))
	default:
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return part, imageUnreadable(format, data)
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	if long := max(w, h); long > imageLongSide {
		w, h = max(w*imageLongSide/long, 1), max(h*imageLongSide/long, 1)
		img = shrinkImage(img, w, h)
	}
	var out bytes.Buffer
	part = imagePart{W: w, H: h}
	if format == "jpeg" {
		part.Mime, err = "image/jpeg", jpeg.Encode(&out, img, &jpeg.Options{Quality: imageJPEGQuality})
	} else {
		part.Mime, err = "image/png", png.Encode(&out, img)
	}
	if err == nil && part.Mime == "image/png" && out.Len() > maxImagePNGBytes {
		out.Reset()
		part.Mime, err = "image/jpeg", jpeg.Encode(&out, img, &jpeg.Options{Quality: imageJPEGQuality})
	}
	if err != nil {
		return imagePart{}, "it could not be encoded again"
	}
	part.Data = out.Bytes()
	return part, ""
}

// shrinkImage scales src down to w×h by averaging each output pixel's area of
// the source, in premultiplied colour so edges against transparency do not
// darken. Only ever smaller: callers never ask for more pixels than src has.
func shrinkImage(src image.Image, w, h int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := y * sh / h
		y1 := max((y+1)*sh/h, y0+1)
		for x := 0; x < w; x++ {
			x0 := x * sw / w
			x1 := max((x+1)*sw/w, x0+1)
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r, g, bl, a, n = r+uint64(cr), g+uint64(cg), bl+uint64(cb), a+uint64(ca), n+1
				}
			}
			r, g, bl, a = r/n, g/n, bl/n, a/n
			if a == 0 {
				continue // transparent: the zero pixel
			}
			// Premultiplied 16-bit to straight 8-bit.
			dst.SetNRGBA(x, y, color.NRGBA{R: uint8(r * 0xff / a), G: uint8(g * 0xff / a), B: uint8(bl * 0xff / a), A: uint8(a >> 8)})
		}
	}
	return dst
}

// imageCandidate is one picture named with a question.
type imageCandidate struct {
	shown string // as the report names it
	full  string // where it is read from; "" when refused
	why   string
}

// imageCandidates finds the pictures a question names: every Kind "image"
// entry, and every whole-file mention (Kind "file", no lines) that is an image
// in the project. A mention that is not an image is attachedfile.go's.
func (s *Server) imageCandidates(atts []protocol.AttachedOutput) []imageCandidate {
	root, rootErr := s.realWorkspaceRoot()
	var out []imageCandidate
	seen := make(map[string]bool)
	for _, a := range atts {
		typed := strings.TrimSpace(a.Path)
		if typed == "" || seen[a.Kind+"\x00"+typed] {
			continue
		}
		seen[a.Kind+"\x00"+typed] = true
		switch a.Kind {
		case protocol.AttachedKindFile:
			if a.Lines != "" || rootErr != nil {
				continue
			}
			rel, ok := projectRelative(root, typed)
			if !ok {
				continue
			}
			full, err := editapply.ResolveSafeTargetPath(root, rel)
			if err != nil || !isImageFile(full) {
				continue
			}
			out = append(out, imageCandidate{shown: "@" + filepath.ToSlash(rel), full: full})
		case attachedKindImage:
			out = append(out, s.imageAt(root, rootErr, typed))
		}
	}
	return out
}

// imageAt judges a picture named by path: in the project, by read_file's gate;
// outside it, anywhere but a credential location.
func (s *Server) imageAt(root string, rootErr error, typed string) imageCandidate {
	c := imageCandidate{shown: clipName(filepath.Base(typed))}
	abs, isAbs := expandOutsidePath(typed)
	if !isAbs {
		if rootErr != nil {
			c.why = "no project is open here"
			return c
		}
		rel, ok := projectRelative(root, typed)
		if !ok {
			c.why = "it is outside the project"
			return c
		}
		full, err := editapply.ResolveSafeTargetPath(root, rel)
		if err != nil {
			if c.why = attachedRefusal(rel, err); c.why == "" {
				c.why = "there is no such file"
			}
			return c
		}
		c.full = full
		return c
	}
	if rootErr == nil && withinDir(root, abs) {
		if rel, err := filepath.Rel(root, abs); err == nil {
			return s.imageAt(root, rootErr, filepath.ToSlash(rel))
		}
	}
	// Judged as written and where it leads (outsideReadRefusal resolves it).
	if why := outsideReadRefusal(abs); why != "" {
		c.why = "it is in a credential location, which is never read"
		return c
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		c.why = "there is no such file"
		return c
	}
	c.full = real
	return c
}

// readImages reads and prepares the candidates, and reports each.
func readImages(cands []imageCandidate) ([]imagePart, []protocol.AttachedFile) {
	var parts []imagePart
	var report []protocol.AttachedFile
	for _, c := range cands {
		r := protocol.AttachedFile{Path: c.shown, Kind: attachedKindImage}
		switch {
		case c.why != "":
			r.Refused = c.why
		case len(parts) == maxImagesPerQuestion:
			r.Refused = fmt.Sprintf("at most %d images go with one question", maxImagesPerQuestion)
		default:
			info, err := os.Stat(c.full)
			switch {
			case err != nil || !info.Mode().IsRegular():
				r.Refused = "it is not a file that can be read"
			case info.Size() > maxImageFileBytes:
				r.Refused = fmt.Sprintf("it is %d MB; an image may be %d MB", info.Size()>>20, maxImageFileBytes>>20)
			default:
				data, _, err := readBoundedFile(c.full, maxImageFileBytes)
				if err != nil {
					r.Refused = "it could not be read"
					break
				}
				part, why := prepareImage(data)
				if why != "" {
					r.Refused = why
					break
				}
				part.Name = shownPictureName(c.shown)
				parts = append(parts, part)
				r.Bytes = len(part.Data)
				r.Lines = fmt.Sprintf("%d×%d", part.W, part.H)
			}
		}
		report = append(report, r)
	}
	return parts, report
}

// withImages puts the pictures a question names into its message -- the last
// user message, the question -- and tells the client what it did with each.
// A /team pipeline and a long task build their own messages, and take the
// pictures from this one (questionImages): every phase, and every segment of a
// task's run, sees them (2026-12-11).
//
// The context it returns carries the turn's way of saying a picture was read
// as text, for a model that cannot see (ocr.go): once a turn, however many
// calls the turn makes.
func (s *Server) withImages(ctx context.Context, enc *json.Encoder, req protocol.PromptRequest, messages []chatMessage) (context.Context, []chatMessage) {
	cands := s.imageCandidates(req.Attached)
	if len(cands) == 0 {
		return ctx, messages
	}
	parts, report := readImages(cands)
	if err := enc.Encode(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion,
		TokenExtras: protocol.TokenExtras{Attached: report}}); err != nil {
		s.logger.Printf("attached images notice write error: %v", err)
	}
	if len(parts) == 0 {
		return ctx, messages
	}
	var told sync.Once
	ctx = withPictureNotice(ctx, func(d protocol.Degradation) {
		told.Do(func() {
			if err := enc.Encode(protocol.TokenResponse{ProtocolVersion: protocol.ProtocolVersion,
				Degraded: []protocol.Degradation{d}}); err != nil {
				s.logger.Printf("picture read as text notice write error: %v", err)
			}
		})
	})
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "user" {
			out := append([]chatMessage(nil), messages...)
			out[i].Images = parts
			return ctx, out
		}
	}
	return ctx, messages
}

// shownPictureName is a picture's file name as the model and the person read
// it: the last element, without the @ of a mention, on one line, without the
// brackets that frame it.
func shownPictureName(shown string) string {
	name := strings.TrimPrefix(shown[strings.LastIndexAny(shown, `/\`)+1:], "@")
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == '[' || r == ']' || r == 0x7f {
			return -1
		}
		return r
	}, neutralizeInvisible(name))
	return truncateRunes(name, 120)
}

// MODELS THAT CANNOT SEE. A model is not known to take images until it has,
// so a picture is sent; a refusal that names images is remembered for that
// endpoint and model, and from then on a question with a picture stops before
// anything is sent or billed (openCompletion). Never by dropping the picture
// and answering anyway: an answer about an image the model never saw is worse
// than no answer. Since 2026-12-12 the picture's TEXT goes instead, read by
// OCR on this machine, and the person is told (ocr.go); only when OCR cannot
// run does the question stop.

var noVisionModels sync.Map // apiBase + "\x00" + model -> true

func noVisionKey(apiBase, model string) string {
	return strings.TrimRight(apiBase, "/") + "\x00" + model
}

// visionRefusalPhrases are how providers say a model takes no images.
var visionRefusalPhrases = []string{"image", "vision", "modalit", "multimodal", "image_url"}

// refusesImages reports whether a provider's refusal of a request that carried
// images says the model takes none.
func refusesImages(status int, body string) bool {
	if status != 400 && status != 404 && status != 415 && status != 422 {
		return false
	}
	low := strings.ToLower(body)
	// "image exceeds 5 MB maximum" names images and is about a size: the model
	// can see, it was sent too much. Never remembered as blind.
	if containsAny(low, imageSizePhrases) {
		return false
	}
	return containsAny(low, visionRefusalPhrases)
}

// imageSizePhrases are how providers say a picture was too big.
var imageSizePhrases = []string{"exceed", "too large", "too big", "maximum size", "max size", "size limit", "dimensions"}

func noVisionError(model string) *ModelError {
	return (&ModelError{Class: ClassNoVision, detail: "the model takes no images: " + model}).withModelName(model)
}

// imageUnreadable is why a picture that passed its first-bytes check could not
// be read. An animated WebP is named: the decoder takes still pictures only.
func imageUnreadable(format string, data []byte) string {
	if format == "webp" && webpAnimated(data) {
		return "it is an animated WebP: save one frame as PNG"
	}
	return "it could not be read as an image"
}

// webpAnimated reports whether a WebP's extended header (VP8X) sets the
// animation flag: RIFF size WEBP, then the VP8X chunk, whose first payload byte
// carries the flags, animation being 0x02.
func webpAnimated(data []byte) bool {
	return len(data) >= 21 && bytes.Equal(data[12:16], []byte("VP8X")) && data[20]&0x02 != 0
}

// questionImages is the pictures withImages put on the question: the last
// message's, when it is the user's.
func questionImages(messages []chatMessage) []imagePart {
	if n := len(messages); n > 0 && messages[n-1].Role == "user" {
		return messages[n-1].Images
	}
	return nil
}

// withQuestionImages puts parts on the last message, when it is the user's: a
// /team phase's step, which carries the request.
func withQuestionImages(messages []chatMessage, parts []imagePart) []chatMessage {
	if n := len(messages); len(parts) > 0 && n > 0 && messages[n-1].Role == "user" {
		messages[n-1].Images = parts
	}
	return messages
}

const (
	taskPicturesNote = "The pictures with the request are not kept with the task: if it is resumed later, " +
		"they are gone. Write what they show that matters to the task into your plan or findings."
	taskPicturesGoneNote = "The pictures the task started with are no longer available: work from what " +
		"your task state says they showed."
)

// takePictures gives a long task's run the pictures its request carried, for
// every segment's message (segmentMessages), and returns what the opening
// segment's closing note adds about them. The pictures are held in memory for
// this run only and never written to the ledger, which keeps only how many
// there were: a resumed run that started with some, and was given none again,
// is told they are gone and reports it as a degradation.
func (r *taskRun) takePictures(messages []chatMessage, onDegraded func(protocol.Degradation)) string {
	r.images = questionImages(messages)
	if len(r.images) > 0 {
		r.ledger.Pictures = max(r.ledger.Pictures, len(r.images))
		return " " + taskPicturesNote
	}
	if !r.resumed || r.ledger.Pictures == 0 {
		return ""
	}
	if onDegraded != nil {
		onDegraded(protocol.Degradation{Component: protocol.DegradedImages, Detail: "the pictures this task started " +
			"with were not kept, so this run works from its notes about them; to show them again, attach them to /task resume"})
	}
	return " " + taskPicturesGoneNote
}
