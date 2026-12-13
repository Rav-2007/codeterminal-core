package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mochiii/editapply"
	"mochiii/protocol"
)

// IMAGES WITH A QUESTION (images.go). Each test names the guard it pins; the
// removal check takes the guard out and expects that test to fail.

// testPNG is a w×h PNG of a gradient, with a tEXt chunk holding marker put in
// after its header when marker is not "" -- what a phone's GPS note looks like
// to a decoder.
func testPNG(t *testing.T, w, h int, marker string) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if marker == "" {
		return b.Bytes()
	}
	data := b.Bytes()
	const afterIHDR = 8 + 4 + 4 + 13 + 4 // signature, then the IHDR chunk
	chunk := pngChunk("tEXt", []byte("Comment\x00"+marker))
	return append(append(append([]byte{}, data[:afterIHDR]...), chunk...), data[afterIHDR:]...)
}

func pngChunk(kind string, body []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	out = append(out, kind...)
	out = append(out, body...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(append([]byte(kind), body...)))
}

// pngHeaderClaiming is a PNG of nothing but a header that says w×h: it decodes
// its config and nothing else.
func pngHeaderClaiming(w, h uint32) []byte {
	ihdr := binary.BigEndian.AppendUint32(nil, w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	return append([]byte("\x89PNG\r\n\x1a\n"), pngChunk("IHDR", ihdr)...)
}

func TestImageFormatByItsFirstBytes(t *testing.T) {
	for _, c := range []struct {
		head []byte
		want string
	}{
		{[]byte("\x89PNG\r\n\x1a\nrest"), "png"},
		{[]byte{0xFF, 0xD8, 0xFF, 0xE0}, "jpeg"},
		{[]byte("GIF89a..."), "gif"},
		{[]byte("GIF87a..."), "gif"},
		{[]byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "webp"},
		{[]byte("package main"), ""},
		{[]byte("\x89PN"), ""},
	} {
		if got := imageFormat(c.head); got != c.want {
			t.Errorf("imageFormat(%q) = %q, want %q", c.head, got, c.want)
		}
	}
}

// A NAME IS NOT A FORMAT: a text file called shot.png is not an image.
//
// Neuter check: make prepareImage's "" case fall through.
func TestAFileThatIsNotAnImageIsRefused(t *testing.T) {
	if _, why := prepareImage([]byte("just text, named .png")); !strings.Contains(why, "not a PNG, JPEG, GIF or WebP") {
		t.Errorf("a text file was not refused as one: %q", why)
	}
	webp := []byte("RIFF\x10\x00\x00\x00WEBPVP8 \x00\x00\x00\x00")
	if _, why := prepareImage(webp); why != "it could not be read as an image" {
		t.Errorf("a broken WebP was not refused as unreadable: %q", why)
	}
}

// A DECOMPRESSION BOMB NEVER REACHES THE DECODER. A header that claims 100000
// × 100000 is refused from the header alone; decoding it would be the attack.
//
// Neuter check: remove the maxImagePixels comparison.
func TestTooManyPixelsAreRefusedBeforeDecoding(t *testing.T) {
	_, why := prepareImage(pngHeaderClaiming(100_000, 100_000))
	if !strings.Contains(why, "megapixels") {
		t.Fatalf("a header claiming 10 gigapixels was not refused by its size: %q", why)
	}
	// And one within the bound is decoded (and, being only a header, fails
	// there): the refusal above came before the decoder.
	if _, why := prepareImage(pngHeaderClaiming(100, 100)); why != "it could not be read as an image" {
		t.Errorf("a small header was not handed to the decoder: %q", why)
	}
}

// A LARGE IMAGE IS SCALED and every chunk it carried is gone.
//
// Neuter checks: skip shrinkImage; send the file's own bytes.
func TestAnImageIsScaledAndCarriesNothingElse(t *testing.T) {
	part, why := prepareImage(testPNG(t, 3000, 1000, "GPS 51.5007 -0.1246"))
	if why != "" {
		t.Fatalf("refused: %s", why)
	}
	if part.W != imageLongSide || part.H != 522 || part.Mime != "image/png" {
		t.Errorf("scaled to %d×%d %s, want %d×522 image/png", part.W, part.H, part.Mime, imageLongSide)
	}
	if bytes.Contains(part.Data, []byte("GPS")) {
		t.Error("the PNG's text chunk went to the provider")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(part.Data))
	if err != nil || cfg.Width != part.W || cfg.Height != part.H {
		t.Errorf("what is sent is not the %d×%d PNG it says: %+v %v", part.W, part.H, cfg, err)
	}

	// A JPEG stays a JPEG, without its EXIF.
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 40, 30)), nil); err != nil {
		t.Fatal(err)
	}
	exif := append([]byte{0xFF, 0xE1, 0x00, 0x16}, []byte("Exif\x00\x00GPS-SECRET-HERE")...)
	withExif := append(append([]byte{0xFF, 0xD8}, exif...), j.Bytes()[2:]...)
	part, why = prepareImage(withExif)
	if why != "" || part.Mime != "image/jpeg" || part.W != 40 || part.H != 30 {
		t.Fatalf("a JPEG came out as %s %d×%d (%s)", part.Mime, part.W, part.H, why)
	}
	if bytes.Contains(part.Data, []byte("GPS-SECRET")) {
		t.Error("the JPEG's EXIF went to the provider")
	}

	// A GIF goes as a PNG of its first frame.
	pal := image.NewPaletted(image.Rect(0, 0, 10, 10), []color.Color{color.Black, color.White})
	var g bytes.Buffer
	if err := gif.Encode(&g, pal, nil); err != nil {
		t.Fatal(err)
	}
	if part, why = prepareImage(g.Bytes()); why != "" || part.Mime != "image/png" {
		t.Errorf("a GIF went as %q (%s)", part.Mime, why)
	}
}

// The scaler averages: a black and white checkerboard comes out grey, not
// black or white as a nearest-pixel pick would.
func TestShrinkImageAverages(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			v := uint8(0)
			if (x+y)%2 == 0 {
				v = 255
			}
			src.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
		}
	}
	got := shrinkImage(src, 2, 2).NRGBAAt(0, 0)
	if got.R < 120 || got.R > 135 || got.A != 255 {
		t.Errorf("a checkerboard shrank to %+v, want mid grey", got)
	}
}

// oldChatMessage is chatMessage as it was before images: what every request
// without one must still be, byte for byte.
type oldChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// A REQUEST WITHOUT AN IMAGE IS BYTE FOR BYTE WHAT IT WAS.
func TestAMessageWithoutImagesIsUnchanged(t *testing.T) {
	msgs := []chatMessage{
		{Role: "system", Content: "be brief <&>"},
		{Role: "user", Content: "why?\n\"quoted\""},
		{Role: "assistant", Content: "", ToolCalls: []toolCall{{ID: "c1", Type: "function", Function: toolCallFunction{Name: "read_file", Arguments: `{"path":"a"}`}}}},
		{Role: "tool", Content: "text", ToolCallID: "c1", Name: "read_file"},
	}
	for _, m := range msgs {
		got, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		want, _ := json.Marshal(oldChatMessage{m.Role, m.Content, m.ToolCalls, m.ToolCallID, m.Name})
		if !bytes.Equal(got, want) {
			t.Errorf("a message without images changed:\n got %s\nwant %s", got, want)
		}
	}
}

// WITH ONE, its content is the OpenAI content array: the text, then each image.
func TestAMessageWithImagesIsAContentArray(t *testing.T) {
	m := chatMessage{Role: "user", Content: "[image 1: a.png] what is this", Images: []imagePart{{Mime: "image/png", Data: []byte("PNGDATA"), W: 2, H: 2}}}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("not one content array: %s (%v)", raw, err)
	}
	if got.Role != "user" || len(got.Content) != 2 || got.Content[0].Type != "text" || got.Content[0].Text != m.Content ||
		got.Content[1].Type != "image_url" || got.Content[1].ImageURL.URL != "data:image/png;base64,UE5HREFUQQ==" {
		t.Errorf("the content array is wrong: %s", raw)
	}
	if strings.Count(string(raw), `"content"`) != 1 {
		t.Errorf("content written twice: %s", raw)
	}
}

// THE SIZE FIT COUNTS AN IMAGE BY WHAT IT COSTS, not by its base64.
//
// Neuter check: drop imageBytes from messageBytes.
func TestTheSizeFitCountsImages(t *testing.T) {
	part := imagePart{Mime: "image/png", Data: bytes.Repeat([]byte{1}, 3<<20), W: 1568, H: 882}
	m := chatMessage{Role: "user", Content: "q", Images: []imagePart{part}}
	if got, want := messageBytes(m), 1+part.tokens()*4; got != want {
		t.Errorf("messageBytes = %d, want %d (the image at its token estimate)", got, want)
	}
	// A local window: the cap leaves room for the image's tokens, and is not
	// floored by megabytes of base64 it never sends as text.
	noImage := fitOutputCap(1<<20, 32000, []chatMessage{{Role: "user", Content: "q"}}, nil)
	withImage := fitOutputCap(1<<20, 32000, []chatMessage{m}, nil)
	if noImage-withImage < part.tokens()-10 || withImage <= localOutputFloor {
		t.Errorf("fitOutputCap: %d without the image, %d with it; want about %d less", noImage, withImage, part.tokens())
	}
}

// A MODEL THAT TAKES NO IMAGES is learned from its refusal once; from then on
// a question with one stops before anything is sent, and one without still
// goes. The picture is never dropped to answer anyway.
//
// Neuter checks: never store into noVisionModels; skip the Load check.
func TestAModelThatCannotSeeIsLearnedOnce(t *testing.T) {
	sent, withImage := 0, 0
	saved := providerHTTP
	t.Cleanup(func() { providerHTTP = saved })
	providerHTTP = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sent++
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"image_url"`)) {
			withImage++
			return &http.Response{StatusCode: 400, Status: "400 Bad Request", Header: http.Header{},
				Body: io.NopCloser(strings.NewReader(`{"error":{"message":"This model does not support image input"}}`))}, nil
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	base, model := "https://blind.example/v1", "blind-model-"+t.Name()
	pic := []chatMessage{{Role: "user", Content: "look", Images: []imagePart{{Mime: "image/png", Data: []byte("x"), W: 1, H: 1}}}}
	pass := func(err error) error { return err }

	for i := 0; i < 2; i++ {
		resp, err := openCompletion(context.Background(), base, "k", model, pic, nil, providerRouting{}, pass)
		if resp != nil {
			_ = resp.Body.Close()
		}
		var me *ModelError
		if !errors.As(err, &me) || me.Class != ClassNoVision {
			t.Fatalf("try %d: %v, want the no-vision refusal", i+1, err)
		}
		if !strings.Contains(me.Error(), "/model") {
			t.Errorf("the refusal does not say what to do: %q", me.Error())
		}
	}
	if withImage != 1 {
		t.Errorf("the image was sent %d times; once is how it is learned", withImage)
	}
	resp, err := openCompletion(context.Background(), base, "k", model, []chatMessage{{Role: "user", Content: "text"}}, nil, providerRouting{}, pass)
	if err != nil {
		t.Fatalf("a question without an image to the same model: %v", err)
	}
	_ = resp.Body.Close()
	if sent != 2 {
		t.Errorf("%d requests went out, want 2 (the refused image, then the text)", sent)
	}
	if refusesImages(400, "max_tokens is too large") || refusesImages(500, "image") || !refusesImages(422, "Model does not support multimodal input") ||
		refusesImages(400, "messages.0.content.1.image.source.base64: image exceeds 5 MB maximum") {
		t.Error("refusesImages judges the wrong refusals")
	}
}

// imageProject is a test server with the given files, as bytes.
func imageProject(t *testing.T, files map[string][]byte) *Server {
	t.Helper()
	s := builtinTestServer(t)
	for rel, body := range files {
		full := filepath.Join(s.workspace, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// imagesFor runs withImages on a two-message request and returns the messages
// and the report the client was sent.
func imagesFor(t *testing.T, s *Server, req protocol.PromptRequest) ([]chatMessage, []protocol.AttachedFile) {
	t.Helper()
	var wire bytes.Buffer
	msgs := []chatMessage{{Role: "system", Content: "sys"}, {Role: "user", Content: "[image 1: a.png] what is it"}}
	_, got := s.withImages(context.Background(), json.NewEncoder(&wire), req, msgs)
	if len(msgs[1].Images) != 0 {
		t.Error("withImages changed the caller's slice")
	}
	var report []protocol.AttachedFile
	dec := json.NewDecoder(&wire)
	for dec.More() {
		var tok protocol.TokenResponse
		if err := dec.Decode(&tok); err != nil {
			t.Fatal(err)
		}
		report = append(report, tok.Attached...)
	}
	return got, report
}

func imageEntry(path string) protocol.AttachedOutput {
	return protocol.AttachedOutput{Kind: protocol.AttachedKindImage, Path: path}
}

// THE CASE: a project image, by path and by @mention, joins the question's
// message -- and only its message: the text is what was typed, so what is
// stored is too.
//
// Neuter check: make imageCandidates return nil.
func TestAnAttachedImageJoinsTheQuestion(t *testing.T) {
	s := imageProject(t, map[string][]byte{"shots/a.png": testPNG(t, 20, 10, ""), "notes.txt": []byte("text")})
	got, report := imagesFor(t, s, protocol.PromptRequest{Attached: []protocol.AttachedOutput{
		imageEntry("shots/a.png"), mention("shots/a.png", ""), mention("notes.txt", "")}})
	if len(report) != 2 || report[0].Refused != "" || report[0].Kind != protocol.AttachedKindImage || report[0].Lines != "20×10" ||
		report[1].Path != "@shots/a.png" || report[1].Refused != "" {
		t.Fatalf("report = %+v; want the image by path and by mention, and not the text file", report)
	}
	if len(got[1].Images) != 2 || got[1].Content != "[image 1: a.png] what is it" || len(got[0].Images) != 0 {
		t.Errorf("the images did not join the question alone: %+v", got)
	}
	// The @file reader leaves the picture to this one.
	if _, ok := readOneAttached(context.Background(), s.workspace, "shots/a.png", "", 1<<16, false); ok {
		t.Error("an image mention was also read as a text file")
	}
}

// WHERE A PICTURE MAY COME FROM: anywhere the user can name, but never a
// credential location, and in the project only through read_file's gate.
//
// Neuter checks: skip outsideReadRefusal on the path; skip it after links;
// skip ResolveSafeTargetPath.
func TestAnImageIsRefusedWhereAReadIsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	pic := testPNG(t, 4, 4, "")
	outside := filepath.Join(t.TempDir(), "shot.png")
	link := filepath.Join(t.TempDir(), "innocent.png")
	for path, body := range map[string][]byte{outside: pic, filepath.Join(home, ".ssh", "key.png"): pic} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(home, ".ssh", "key.png"), link); err != nil {
		t.Fatal(err)
	}
	s := imageProject(t, map[string][]byte{".git/x.png": pic, ".env.png": pic})
	cases := map[string]string{
		"~/.ssh/key.png": "credential location",
		link:             "credential location", // judged where it leads
		".git/x.png":     ".git",
		"../up.png":      "outside the project",
	}
	if runtime.GOOS != "windows" {
		cases["/proc/self/x"] = "credential location" // a Unix path; not absolute on Windows
	}
	for path, want := range cases {
		_, report := imagesFor(t, s, protocol.PromptRequest{Attached: []protocol.AttachedOutput{imageEntry(path)}})
		if len(report) != 1 || !strings.Contains(report[0].Refused, want) {
			t.Errorf("%s: report %+v, want refused with %q", path, report, want)
		}
	}
	got, report := imagesFor(t, s, protocol.PromptRequest{Attached: []protocol.AttachedOutput{imageEntry(outside)}})
	if len(report) != 1 || report[0].Refused != "" || len(got[1].Images) != 1 {
		t.Errorf("a picture outside the project, named by the user, was not attached: %+v", report)
	}
}

// BOUNDS: at most maxImagesPerQuestion. A /team run and a long task take them
// too (2026-12-11; imagetasks_test.go follows them to the provider).
//
// Neuter check: drop the count check.
func TestImagesAreBoundedAndGoWithTeamAndTasks(t *testing.T) {
	files := map[string][]byte{}
	var atts []protocol.AttachedOutput
	for _, n := range []string{"1", "2", "3", "4", "5"} {
		files[n+".png"] = testPNG(t, 4, 4, "")
		atts = append(atts, imageEntry(n+".png"))
	}
	s := imageProject(t, files)
	got, report := imagesFor(t, s, protocol.PromptRequest{Attached: atts})
	if len(got[1].Images) != maxImagesPerQuestion || len(report) != 5 || !strings.Contains(report[4].Refused, "at most") {
		t.Errorf("five images: %d sent, report %+v", len(got[1].Images), report)
	}
	for name, req := range map[string]protocol.PromptRequest{
		"/team":     {Pipeline: []string{"plan", "build"}, Attached: atts[:1]},
		"long task": {Task: "t1", Attached: atts[:1]},
	} {
		got, report := imagesFor(t, s, req)
		if len(got[1].Images) != 1 || len(report) != 1 || report[0].Refused != "" {
			t.Errorf("%s did not take the image: %+v", name, report)
		}
	}
	if err := os.WriteFile(filepath.Join(s.workspace, "big.png"), make([]byte, maxImageFileBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, report := imagesFor(t, s, protocol.PromptRequest{Attached: []protocol.AttachedOutput{imageEntry("big.png")}}); len(report) != 1 || !strings.Contains(report[0].Refused, "MB") {
		t.Errorf("a file over the size bound: %+v", report)
	}
}

// THROUGH THE WIRE: the picture reaches the provider in the question's message,
// once; the client is told; the stored chat keeps the label and not the picture.
//
// Neuter check: take s.withImages off server.go's messages line.
func TestAnImageReachesTheProviderOnceAndIsNotStored(t *testing.T) {
	upstream, bodies := scriptedUpstream(t, []string{deltaLine("a stack trace", "")})
	memStore, _ := openTestMemoryStore(t)
	root, err := editapply.ResolveRealWorkspaceRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "shot.png"), testPNG(t, 30, 20, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := robustnessServer(t, upstream.URL, root, memStore)

	question := "[image 1: shot.png] what is this?"
	hs, responses := runPromptTurn(t, srv, protocol.PromptRequest{Prompt: question, Attached: []protocol.AttachedOutput{imageEntry("shot.png")}})
	offered := false
	for _, f := range hs.Features {
		offered = offered || f == protocol.FeatureAttachedImages
	}
	if !offered {
		t.Errorf("the handshake does not say this daemon takes images: %v", hs.Features)
	}
	told := false
	for _, r := range responses {
		for _, a := range r.Attached {
			told = told || (a.Kind == protocol.AttachedKindImage && a.Refused == "" && a.Lines == "30×20")
		}
	}
	if !told {
		t.Errorf("the client was not told the picture went: %+v", responses)
	}
	if len(*bodies) != 1 || strings.Count((*bodies)[0], `"type":"image_url"`) != 1 || !strings.Contains((*bodies)[0], "data:image/png;base64,") {
		t.Fatalf("the provider did not get the picture once in the question: %d bodies", len(*bodies))
	}

	turns, err := memStore.LoadAllTurns(context.Background(), tscope(root))
	if err != nil || len(turns) == 0 {
		t.Fatalf("the exchange was not stored (%v), so this test checks nothing about what is", err)
	}
	for _, turn := range turns {
		if strings.Contains(turn.Content, "base64") || strings.Contains(turn.Content, "image_url") {
			t.Errorf("the picture was stored in the chat (%s turn)", turn.Role)
		}
	}
	if turns[0].Content != question {
		t.Errorf("the stored question is %q, want what was typed", turns[0].Content)
	}
	runPromptTurn(t, srv, protocol.PromptRequest{Prompt: "and then?"})
	if len(*bodies) != 2 || strings.Contains((*bodies)[1], "image_url") {
		t.Errorf("the picture attached to one question went again with the next")
	}
}

// A PHOTOGRAPH THAT WOULD BE A HUGE PNG goes as a JPEG: some providers refuse
// a picture over 5 MB, and a refusal is not a reason to answer without it.
//
// Neuter check: drop the maxImagePNGBytes fallback.
func TestAPhotoTooBigAsPNGGoesAsJPEG(t *testing.T) {
	if testing.Short() {
		t.Skip("encodes a 1568×1568 noise image")
	}
	img := image.NewNRGBA(image.Rect(0, 0, imageLongSide, imageLongSide))
	x := uint32(2463534242)
	for i := range img.Pix {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		img.Pix[i] = uint8(x)
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if b.Len() <= maxImagePNGBytes {
		t.Fatalf("the noise PNG is only %d bytes; the test needs one past the bound", b.Len())
	}
	part, why := prepareImage(b.Bytes())
	if why != "" || part.Mime != "image/jpeg" || len(part.Data) > maxImagePNGBytes {
		t.Errorf("a %d-byte PNG photo went as %s, %d bytes (%s)", b.Len(), part.Mime, len(part.Data), why)
	}
}
