package mcp

import (
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A result hands the daemon at most MaxImagesPerResult pictures, each at most
// MaxImageBytes; an empty or oversized one is skipped and only named in the
// text, as every picture always was.
//
// Neuter check: drop the size or count check in callImages.
func TestAResultHandsOnBoundedPictures(t *testing.T) {
	big := make([]byte, MaxImageBytes+1)
	got := callImages([]sdk.Content{
		&sdk.TextContent{Text: "text"},
		&sdk.ImageContent{MIMEType: "image/png", Data: nil},
		&sdk.ImageContent{MIMEType: "image/png", Data: big},
		&sdk.ImageContent{MIMEType: "image/png", Data: []byte("1")},
		&sdk.AudioContent{MIMEType: "audio/wav", Data: []byte("a")},
		&sdk.ImageContent{MIMEType: "image/jpeg\nforged", Data: []byte("2")},
		&sdk.ImageContent{MIMEType: "image/gif", Data: []byte("3")},
	})
	if len(got) != MaxImagesPerResult || string(got[0].Data) != "1" || string(got[1].Data) != "2" {
		t.Fatalf("got %+v, want the two small pictures, in order", got)
	}
	if got[1].MIMEType != "image/jpeg forged" {
		t.Errorf("a server's type word was kept as sent: %q", got[1].MIMEType)
	}
	text := renderCallResult(&sdk.CallToolResult{Content: []sdk.Content{&sdk.ImageContent{MIMEType: "image/png", Data: big}}})
	if text == "" {
		t.Error("an oversized picture is no longer named in the text")
	}
}
