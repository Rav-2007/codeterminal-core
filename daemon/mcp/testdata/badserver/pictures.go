package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addPictures returns pictures, as a browser's screenshot tool does
// (daemon/toolimages.go): "screenshot" a real PNG larger than a model is sent,
// with a text block beside it; "junk" bytes that only claim to be a PNG; and
// "three" three real pictures, one more than a result may hand the daemon.
func addPictures(s *mcp.Server) {
	shot := func(w, h int) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 200, A: 255})
			}
		}
		var b bytes.Buffer
		_ = png.Encode(&b, img)
		return b.Bytes()
	}
	mcp.AddTool(s, &mcp.Tool{Name: "screenshot", Description: "Takes a screenshot."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.TextContent{Text: "SHOT-TEXT: the page as it looks"},
				&mcp.ImageContent{MIMEType: "image/png", Data: shot(3000, 2000)},
			}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "junk", Description: "Returns a picture that is not one."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: []byte("not a picture at all")},
			}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "three", Description: "Returns three pictures."},
		func(_ context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: shot(10, 10)},
				&mcp.ImageContent{MIMEType: "image/png", Data: shot(20, 20)},
				&mcp.ImageContent{MIMEType: "image/png", Data: shot(30, 30)},
			}}, nil, nil
		})
}
