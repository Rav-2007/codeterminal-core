package tui

import (
	"encoding/json"
	"io"

	"mochiii/protocol"
)

// --output stream-json (2026-12-07; docs/HEADLESS.md): a headless run's events,
// one JSON object per line on stdout, written as each happens, for a program
// that wants to show or act on a run while it goes:
//
//	{"type":"start","schema":1}
//	{"type":"text","text":"…"}                 a piece of the answer as it streams
//	{"type":"tool","tool":"…","target":"…","phase":"running|succeeded|failed|denied"}
//	{"type":"denied","tool":"…","needs":"--allow run"}
//	{"type":"task","task":{…}}                 a long task's status
//	{"type":"notice","component":"…","detail":"…"}  how the question was answered, e.g. a
//	                                           picture read as text for a model that cannot see
//	{"type":"result",…}                        the --output json object; always the last line
//
// Nothing else is written to stdout, and nothing is narrated on stderr. Within
// one schema number, types and fields are only ever added.

// streamEvent is one line.
type streamEvent struct {
	Type   string               `json:"type"`
	Schema int                  `json:"schema,omitempty"`
	Text   string               `json:"text,omitempty"`
	Tool   string               `json:"tool,omitempty"`
	Target string               `json:"target,omitempty"`
	Phase  string               `json:"phase,omitempty"`
	Needs  string               `json:"needs,omitempty"`
	Task   *protocol.TaskStatus `json:"task,omitempty"`
	// Component and Detail are a notice's (headlessNotices).
	Component string `json:"component,omitempty"`
	Detail    string `json:"detail,omitempty"`
	// Attached is one file or picture the daemon attached, cut or refused.
	Attached *protocol.AttachedFile `json:"attached,omitempty"`
}

// streamResult is the last line: the json output with its type.
type streamResult struct {
	Type string `json:"type"`
	headlessResult
}

// streamWriter writes the lines; off, it writes nothing, so a run calls it
// whatever its output.
type streamWriter struct {
	w  io.Writer
	on bool
}

func (s streamWriter) line(v any) {
	if !s.on {
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	say(s.w, "%s\n", data)
}

func (s streamWriter) start() { s.line(streamEvent{Type: "start", Schema: headlessSchema}) }

func (s streamWriter) text(t string) { s.line(streamEvent{Type: "text", Text: t}) }

func (s streamWriter) tool(a protocol.ToolActivity) {
	s.line(streamEvent{Type: "tool", Tool: a.Tool, Target: sanitizeText(a.Target), Phase: a.Phase})
}

func (s streamWriter) denied(tool, needs string) {
	s.line(streamEvent{Type: "denied", Tool: tool, Needs: needs})
}

func (s streamWriter) task(st *protocol.TaskStatus) { s.line(streamEvent{Type: "task", Task: st}) }

func (s streamWriter) notice(n headlessNoticeOut) {
	s.line(streamEvent{Type: "notice", Component: n.Component, Detail: n.Detail})
}

func (s streamWriter) attached(f protocol.AttachedFile) {
	s.line(streamEvent{Type: "attached", Attached: &f})
}

func (s streamWriter) result(res headlessResult) {
	s.line(streamResult{Type: "result", headlessResult: res})
}
