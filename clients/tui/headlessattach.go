package tui

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mochiii/protocol"
)

// FILES AND PICTURES IN AN UNATTENDED RUN (2026-12-11).
//
//	mochiii -p "why does @app/retry.go:40-90 give up" --image ~/shot.png
//
// The chat's two ways in, for a script: an @name in the question attaches a
// project file, a folder's listing, or a picture in the project, exactly as
// in the chat (parseMentions, mention.go); --image attaches a picture from
// anywhere the chat would take one. The daemon reads, bounds, scrubs and
// refuses as it does for the chat -- the client sends only paths -- and says
// what it did with each, which the run reports: "attached" in the json, a line
// on stderr in text.

// imageFlag is --image, which may be given more than once.
type imageFlag struct{ paths *[]string }

func (f imageFlag) String() string {
	if f.paths == nil {
		return ""
	}
	return strings.Join(*f.paths, ",")
}

func (f imageFlag) Set(v string) error {
	*f.paths = append(*f.paths, v)
	return nil
}

// newHeadlessFlags is the headless flags with --image registered on fs; the
// rest are registered by main.go, as before.
func newHeadlessFlags(fs *flag.FlagSet) headlessFlags {
	hf := headlessFlags{images: new([]string)}
	fs.Var(imageFlag{hf.images}, "image", "unattended: attach this picture (png, jpeg, gif); may be given up to 4 times")
	return hf
}

// imageFlagPaths is what --image was given, or nil.
func (f headlessFlags) imageFlagPaths() []string {
	if f.images == nil {
		return nil
	}
	return *f.images
}

// headlessImagePaths checks --image's paths and makes each absolute: the
// daemon reads a relative path against the project, and a script means its own
// working folder. A usage error names the path and why.
func headlessImagePaths(paths []string) ([]string, error) {
	if len(paths) > maxImageChips {
		return nil, fmt.Errorf("--image takes at most %d pictures, not %d", maxImageChips, len(paths))
	}
	var out []string
	for _, p := range paths {
		typed := p
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			home, err := os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("--image %q: no home folder to read ~ from", typed)
			}
			p = filepath.Join(home, rest)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, fmt.Errorf("--image %q: %v", typed, err)
		}
		if !imageExts[strings.ToLower(filepath.Ext(abs))] {
			return nil, fmt.Errorf("--image %q is not a picture: it takes .png, .jpg, .jpeg or .gif", typed)
		}
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("--image %q: there is no such file", typed)
		}
		out = append(out, abs)
	}
	return out, nil
}

// headlessAttached is what the run's question carries: text piped in, the
// question's @names, and --image's pictures.
func headlessAttached(prompt, piped string, images []string) []protocol.AttachedOutput {
	atts := pipedAttachment(piped) // headlessstdin.go
	atts = append(atts, parseMentions(prompt)...)
	for _, p := range images {
		atts = append(atts, protocol.AttachedOutput{Kind: protocol.AttachedKindImage, Path: p})
	}
	return atts
}

// headlessAttachRefusal is why a daemon cannot take what the run attaches, or
// "": an older one would send the names as text and the pictures not at all.
func headlessAttachRefusal(hs protocol.HandshakeResponse, prompt string, images []string) string {
	restart := " -- restart it: ./run-tui.sh --stop && ./run-tui.sh"
	if len(parseMentions(prompt)) > 0 && !hasFeature(hs, protocol.FeatureAttachedFiles) {
		return "the running daemon is older than this client and cannot attach @files" + restart
	}
	if len(images) > 0 && !hasFeature(hs, protocol.FeatureAttachedImages) {
		return "the running daemon is older than this client and cannot attach pictures" + restart
	}
	return ""
}

// oneShotAttached is what a plain -p question carries: its @names, as in the
// chat, when the daemon can attach them. An older daemon is sent the question
// alone, as before -- the names then reach the model as the text they are.
func oneShotAttached(hs protocol.HandshakeResponse, prompt string) []protocol.AttachedOutput {
	if !hasFeature(hs, protocol.FeatureAttachedFiles) {
		return nil
	}
	return parseMentions(prompt)
}
