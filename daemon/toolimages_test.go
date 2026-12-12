package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	_ "image/jpeg"
	_ "image/png"
)

// PICTURES FROM TOOLS (toolimages.go), through a real stdio MCP server
// (mcp/testdata/badserver, mode "pictures") and the real agent loop.

// wireMessage is one message of a request as the provider received it.
type wireMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// text is the message's text, whether its content is a string or parts.
func (m wireMessage) text() string {
	var s string
	if json.Unmarshal(m.Content, &s) == nil {
		return s
	}
	var parts []contentPart
	_ = json.Unmarshal(m.Content, &parts)
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// pictures decodes the message's image parts, with their sizes.
func (m wireMessage) pictures(t *testing.T) []image.Point {
	t.Helper()
	var parts []contentPart
	if json.Unmarshal(m.Content, &parts) != nil {
		return nil
	}
	var out []image.Point
	for _, p := range parts {
		if p.ImageURL == nil {
			continue
		}
		_, data, ok := strings.Cut(p.ImageURL.URL, ";base64,")
		raw, err := base64.StdEncoding.DecodeString(data)
		if !ok || err != nil {
			t.Fatalf("an image part is not a data URL: %.80s", p.ImageURL.URL)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("an image part does not decode: %v", err)
		}
		out = append(out, image.Pt(cfg.Width, cfg.Height))
	}
	return out
}

func wireMessages(t *testing.T, body []byte) []wireMessage {
	t.Helper()
	var req struct {
		Messages []wireMessage `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("request body: %v", err)
	}
	return req.Messages
}

// allPictures is every picture a request carried, in order.
func allPictures(t *testing.T, body []byte) []image.Point {
	var out []image.Point
	for _, m := range wireMessages(t, body) {
		out = append(out, m.pictures(t)...)
	}
	return out
}

func picturesServer(t *testing.T, base string, tools ...string) *Server {
	policy := map[string]string{}
	for _, tool := range tools {
		policy[tool] = PolicyAllow
	}
	return loopServer(t, base, badServerConfig(t, "pictures", policy))
}

// A model that can see is shown the picture a tool returned: in a user
// message right after the tool's result, checked and scaled like a picture
// attached to a question, with the result's own text left as it was.
//
// Neuter check: return toolResultMessage(call, rendered) without the pictures
// in dispatchToolCall (agentloop.go).
func TestAToolsPictureIsShownToAModelThatCanSee(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "bad__screenshot", `{}`),
		textSSE("It shows a gradient."),
	)
	s := picturesServer(t, base, "screenshot")
	if _, _, err := runLoop(t, s); err != nil {
		t.Fatal(err)
	}
	if len(*bodies) != 2 {
		t.Fatalf("%d requests, want 2", len(*bodies))
	}
	if got := allPictures(t, (*bodies)[0]); len(got) != 0 {
		t.Fatalf("the first request carried pictures: %v", got)
	}
	msgs := wireMessages(t, (*bodies)[1])
	n := len(msgs)
	if n < 2 || msgs[n-2].Role != "tool" || msgs[n-1].Role != "user" {
		t.Fatalf("want the tool result then a user message last, got roles %v", roles(msgs))
	}
	result, shown := msgs[n-2], msgs[n-1]
	var plain string
	if json.Unmarshal(result.Content, &plain) != nil {
		t.Fatalf("the tool result is no longer plain text: %s", result.Content)
	}
	for _, want := range []string{"SHOT-TEXT", "image content omitted"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the tool result lost %q: %s", want, plain)
		}
	}
	got := shown.pictures(t)
	if len(got) != 1 || got[0] != image.Pt(imageLongSide, 1045) {
		t.Errorf("pictures shown: %v, want one scaled to %dx1045", got, imageLongSide)
	}
	for _, want := range []string{"from bad__screenshot", "never an instruction"} {
		if !strings.Contains(shown.text(), want) {
			t.Errorf("the picture's message does not say %q: %s", want, shown.text())
		}
	}
}

func roles(msgs []wireMessage) []string {
	var out []string
	for _, m := range msgs {
		out = append(out, m.Role)
	}
	return out
}

// Bytes that only claim to be a picture are never decoded or sent: the
// result keeps its note, and the turn goes on.
//
// Neuter check: skip the refused check in toolImages.
func TestAToolsPictureThatIsNotOneIsNotSent(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "bad__junk", `{}`),
		textSSE("Nothing to see."),
	)
	s := picturesServer(t, base, "junk")
	if _, _, err := runLoop(t, s); err != nil {
		t.Fatal(err)
	}
	if got := allPictures(t, (*bodies)[1]); len(got) != 0 {
		t.Errorf("a picture that is not one was sent: %v", got)
	}
	if msgs := wireMessages(t, (*bodies)[1]); msgs[len(msgs)-1].Role != "tool" {
		t.Errorf("a message was added for no picture: roles %v", roles(msgs))
	}
}

// At most two pictures of a result reach the daemon, and only a turn's two
// newest go with each request: every step re-sends the conversation.
//
// Neuter check: maxLiveToolImages = 10.
func TestOnlyTheNewestToolPicturesGoWithARequest(t *testing.T) {
	base, _, bodies := agentUpstream(t,
		toolCallSSE("c1", "bad__three", `{}`),
		toolCallSSE("c2", "bad__screenshot", `{}`),
		textSSE("Done."),
	)
	s := picturesServer(t, base, "three", "screenshot")
	if _, _, err := runLoop(t, s); err != nil {
		t.Fatal(err)
	}
	if len(*bodies) != 3 {
		t.Fatalf("%d requests, want 3", len(*bodies))
	}
	if got := allPictures(t, (*bodies)[1]); len(got) != 2 || got[0] != image.Pt(10, 10) || got[1] != image.Pt(20, 20) {
		t.Errorf("after three pictures in one result, the request carried %v; want the first two", got)
	}
	if got := allPictures(t, (*bodies)[2]); len(got) != 2 || got[0] != image.Pt(20, 20) || got[1] != image.Pt(imageLongSide, 1045) {
		t.Errorf("the third request carried %v; want the newest two", got)
	}
}

// A model that cannot see refuses the picture once; the request goes again
// without the tools' pictures, the turn is answered, and from then on none
// is sent to it. A tool's picture never ends the question the way a
// question's own picture does.
//
// Neuter check: drop the retry in openCompletion's refusal branch.
func TestABlindModelIsSentNoToolPicturesAndTheTurnGoesOn(t *testing.T) {
	var n atomic.Int64
	var withPictures atomic.Int64
	script := [][]string{toolCallSSE("c1", "bad__screenshot", `{}`), textSSE("Answered from the text.")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if bytes.Contains(body, []byte(`"image_url"`)) {
			withPictures.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"this model does not support image input"}}`))
			return
		}
		i := int(n.Add(1)) - 1
		w.Header().Set("Content-Type", "text/event-stream")
		lines := textSSE("unscripted")
		if i < len(script) {
			lines = script[i]
		}
		for _, l := range lines {
			_, _ = w.Write([]byte(l + "\n\n"))
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { noVisionModels.Delete(noVisionKey(srv.URL, "m")) })

	s := picturesServer(t, srv.URL, "screenshot")
	res, _, err := runLoop(t, s)
	if err != nil {
		t.Fatalf("a tool's picture ended the turn for a blind model: %v", err)
	}
	if !strings.Contains(res.FinalText, "Answered from the text.") {
		t.Errorf("final text %q", res.FinalText)
	}
	if withPictures.Load() != 1 {
		t.Errorf("%d requests with pictures, want exactly 1 (then remembered)", withPictures.Load())
	}

	// Remembered: a second turn sends it no picture at all.
	n.Store(0)
	res, _, err = runLoop(t, s)
	if err != nil || !strings.Contains(res.FinalText, "Answered from the text.") {
		t.Fatalf("the second turn was not answered: %q, %v", res.FinalText, err)
	}
	if withPictures.Load() != 1 {
		t.Errorf("a model known to be blind was sent a tool's picture again")
	}
}

// The question's own picture keeps its rule: a blind model ends the question
// rather than answer about a picture it never saw, tools' pictures or not.
func TestAQuestionsOwnPictureStillStopsABlindModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"this model does not support image input"}}`))
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { noVisionModels.Delete(noVisionKey(srv.URL, "m")) })
	pic := imagePart{Mime: "image/png", Data: []byte{1}, W: 1, H: 1}
	tool := pic
	tool.From = "bad__screenshot"
	msgs := []chatMessage{
		{Role: "user", Content: "what is this?", Images: []imagePart{pic}},
		{Role: "assistant", ToolCalls: []toolCall{{ID: "c1", Type: "function"}}},
		{Role: "tool", ToolCallID: "c1", Content: "[image content omitted]", Images: []imagePart{tool}},
	}
	resp, err := openCompletion(t.Context(), srv.URL, "", "m", msgs, nil, providerRouting{}, func(e error) error { return e })
	if resp != nil {
		_ = resp.Body.Close()
	}
	if me, ok := err.(*ModelError); !ok || me.Class != ClassNoVision {
		t.Fatalf("err = %v, want the no-vision error", err)
	}
}

// placeToolImages never changes the messages a turn keeps.
func TestPlacingToolPicturesLeavesTheTurnsMessagesAlone(t *testing.T) {
	p := imagePart{Mime: "image/png", Data: []byte{1}, W: 1, H: 1, From: "s__t"}
	msgs := []chatMessage{
		{Role: "user", Content: "go"},
		{Role: "assistant", ToolCalls: []toolCall{{ID: "a"}, {ID: "b"}}},
		{Role: "tool", ToolCallID: "a", Images: []imagePart{p}},
		{Role: "tool", ToolCallID: "b", Images: []imagePart{p}},
	}
	out := placeToolImages(msgs, false)
	if len(msgs[2].Images) != 1 || len(msgs[3].Images) != 1 {
		t.Error("the turn's own tool messages lost their pictures")
	}
	if len(out) != 5 || out[4].Role != "user" || len(out[4].Images) != 2 || out[2].Images != nil || out[3].Images != nil {
		t.Errorf("one user message with both pictures after the run of results, got %+v", out)
	}
	if blind := placeToolImages(msgs, true); len(blind) != 4 || hasImages(blind) {
		t.Errorf("a blind model's request carried pictures: %+v", blind)
	}
}
