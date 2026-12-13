package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mochiii/editapply"
	"mochiii/protocol"
)

// HEADLESS RUNS, FOR SCRIPTS AND CI (2026-12-01; the approved plan's PR 7).
//
//	mochiii -p "fix the failing test in pkg/a" --allow edit,run --output json
//
// Nobody is there to answer a question, so what the run may do is said before
// it starts, by --allow, and every question the daemon asks is answered from it
// at once: a CI job never waits on an answer nobody will give. THE DAEMON HOLDS
// THE LINE THE FLAGS CANNOT MOVE (daemon/headless.go): an unattended connection
// is never offered run_command, code it cannot confine, or a third-party
// server it was not given, and never reads outside the project or runs a
// command in the project itself.
//
//   - always: reading, searching, listing, the repo map, compiler queries, and
//     proposing edits (a proposal writes nothing);
//   - --allow edit: the proposed edits are written to the checkout at the end,
//     with a backup (`edits undo` takes a run back); without it they are
//     reported as diffs and nothing is written;
//   - --allow run: sandbox_exec, which the daemon offers only where it confines it;
//   - --allow web: web search and fetch, off unattended by default;
//   - --allow mcp:<server>: that server's tools.
//
// `--prompt` with none of these flags is the one-shot path it always was
// (oneshot.go), byte for byte.

// The exit codes of a headless run, besides the daemon's own.
const (
	exitDone        = 0
	exitError       = 1
	exitUsage       = 2
	exitNeededAllow = 4 // it asked for something --allow did not give; the output names the flag
	exitLimit       = 5 // it did not finish: --max-calls, --timeout, the daemon's own limits, an unfinished --task
	exitInterrupted = 130
)

// headlessSchema is the json output's version. Fields are only ever added
// within one number (docs/REFERENCE.md says so to scripts).
const headlessSchema = 1

// headlessOptions are an unattended run's flags.
type headlessOptions struct {
	allowEdit, allowRun, allowWeb bool
	allowMCP                      []string
	output                        string // "text", "json" or "stream-json"
	maxCalls                      int
	timeout                       time.Duration
	maxTokens                     int     // --max-tokens: prompt and completion, every call
	maxUSD                        float64 // --max-usd, where the provider reports cost
	keepDaemon                    bool    // leave a daemon this run started running
	piped                         string  // text piped in on stdin, attached to the question (headlessstdin.go)
	model                         string
	trustProject                  bool
	save                          string
	task                          string // "", "fix", "debug", "refactor", "hunt"
	plan                          bool
	skill                         string                    // a skill to run for the question (skills.go)
	images                        []string                  // --image, absolute (headlessattach.go)
	proposals                     *[]protocol.EditBlockWire // a job's run keeps the exact changes here (jobsapply.go)
}

// headlessFlags is what main.go read, before it is checked.
type headlessFlags struct {
	allow, output, model, save, task string
	skill                            string
	maxCalls, maxTokens              int
	maxUSD                           float64
	timeout                          time.Duration
	trustProject, plan, keepDaemon   bool
	images                           *[]string // --image (newHeadlessFlags)
}

// any reports whether any headless flag was given: only then is a run headless.
func (f headlessFlags) any() bool {
	return f.allow != "" || f.output != "" || f.model != "" || f.save != "" || f.task != "" ||
		f.maxCalls != 0 || f.timeout != 0 || f.trustProject || f.plan || f.skill != "" ||
		f.maxTokens != 0 || f.maxUSD != 0 || f.keepDaemon || len(f.imageFlagPaths()) > 0
}

// parseHeadlessFlags checks the flags; an error is a usage error (exit 2).
func parseHeadlessFlags(f headlessFlags) (headlessOptions, error) {
	o := headlessOptions{output: "text", maxCalls: f.maxCalls, timeout: f.timeout, model: f.model,
		trustProject: f.trustProject, save: f.save, plan: f.plan, skill: strings.TrimSpace(f.skill),
		maxTokens: f.maxTokens, maxUSD: f.maxUSD, keepDaemon: f.keepDaemon}
	for _, item := range strings.Split(f.allow, ",") {
		item = strings.TrimSpace(strings.ToLower(item))
		switch {
		case item == "":
		case item == "edit":
			o.allowEdit = true
		case item == "run":
			o.allowRun = true
		case item == "web":
			o.allowWeb = true
		case strings.HasPrefix(item, "mcp:") && len(item) > len("mcp:"):
			o.allowMCP = append(o.allowMCP, strings.TrimPrefix(item, "mcp:"))
		default:
			return o, fmt.Errorf("--allow takes edit, run, web and mcp:<server>, comma-separated; %q is none of them", item)
		}
	}
	images, err := headlessImagePaths(f.imageFlagPaths()) // headlessattach.go
	if err != nil {
		return o, err
	}
	o.images = images
	switch f.output {
	case "", "text":
	case "json", "stream-json":
		o.output = f.output
	default:
		return o, fmt.Errorf("--output is text, json or stream-json, not %q", f.output)
	}
	switch f.task {
	case "":
	case modeFix, modeDebug, modeRefactor, modeHunt:
		o.task = f.task
	default:
		return o, fmt.Errorf("--task is fix, debug, refactor or hunt, not %q", f.task)
	}
	switch {
	case o.task != "" && o.plan:
		return o, errors.New("--task and --plan cannot be used together")
	case o.skill != "" && !skillNamePattern.MatchString(o.skill):
		return o, fmt.Errorf("--skill takes a skill's name (lowercase letters, digits and -), not %q", o.skill)
	case o.skill != "" && o.task != "":
		return o, errors.New("--skill and --task cannot be used together: a skill runs as one turn")
	case f.maxCalls < 0:
		return o, errors.New("--max-calls must be 0 (no limit) or more")
	case f.timeout < 0:
		return o, errors.New("--timeout must be 0 (no limit) or more")
	case f.maxTokens < 0:
		return o, errors.New("--max-tokens must be 0 (no limit) or more")
	case math.IsNaN(f.maxUSD) || math.IsInf(f.maxUSD, 0) || f.maxUSD < 0:
		return o, errors.New("--max-usd must be a number of dollars, 0 (no limit) or more")
	case f.maxUSD > 0 && usdMicros(f.maxUSD) < 1:
		return o, errors.New("--max-usd must be at least $0.000001")
	}
	return o, nil
}

// capabilities are what the run declares: unattended, and what it was allowed.
func (o headlessOptions) capabilities() []string {
	caps := []string{protocol.CapToolApproval, protocol.CapUnattended}
	if !o.allowWeb {
		caps = append(caps, protocol.CapNoNetworkTools)
	}
	if o.trustProject {
		caps = append(caps, protocol.CapTrustProject)
	}
	if o.save == "" {
		caps = append(caps, protocol.CapNoPersist)
	}
	if !o.allowEdit {
		caps = append(caps, protocol.CapProposeOnly)
	}
	if o.maxCalls > 0 {
		caps = append(caps, protocol.CapMaxCallsPrefix+strconv.Itoa(o.maxCalls))
	}
	if o.timeout > 0 {
		caps = append(caps, protocol.CapTimeoutMSPrefix+strconv.FormatInt(o.timeout.Milliseconds(), 10))
	}
	if o.maxTokens > 0 {
		caps = append(caps, protocol.CapMaxTokensPrefix+strconv.Itoa(o.maxTokens))
	}
	if o.maxUSD > 0 {
		caps = append(caps, protocol.CapMaxUSDMicrosPrefix+strconv.FormatInt(usdMicros(o.maxUSD), 10))
	}
	for _, s := range o.allowMCP {
		caps = append(caps, protocol.CapAllowMCPPrefix+s)
	}
	return caps
}

// usdMicros is dollars in millionths, as protocol.CapMaxUSDMicrosPrefix takes them.
func usdMicros(usd float64) int64 { return int64(math.Round(usd * 1e6)) }

// machine says the output is for a program (json or stream-json): stdout holds
// only that, and nothing is narrated on stderr.
func (o headlessOptions) machine() bool { return o.output != "text" }

// mode is the request's mode: a long task, plan, or none.
func (o headlessOptions) mode() string {
	switch {
	case o.task != "":
		return o.task
	case o.plan:
		return modePlan
	}
	return ""
}

// answerFor is the run's answer to one question, and the flag that would have
// changed a no ("" for a yes).
func (o headlessOptions) answerFor(req protocol.ToolApprovalRequest) (decision, needs string) {
	switch {
	case req.Lane != protocol.LaneFirstParty:
		for _, s := range o.allowMCP {
			if s == req.Server {
				return protocol.ApprovalApprove, ""
			}
		}
		return protocol.ApprovalDeny, "--allow mcp:" + req.Server
	case strings.HasPrefix(req.Tool, "propose_") || req.Tool == "rename_symbol":
		// A proposal writes nothing: --allow edit decides at the end whether
		// the proposals are written.
		return protocol.ApprovalApprove, ""
	case req.Tool == "sandbox_exec" || req.Tool == "run_skill_script": // a skill's script is a command too
		if o.allowRun && req.Confined {
			return protocol.ApprovalApprove, ""
		}
		return protocol.ApprovalDeny, "--allow run"
	case req.ReachesNetwork:
		if o.allowWeb {
			return protocol.ApprovalApprove, ""
		}
		return protocol.ApprovalDeny, "--allow web"
	}
	// Deleting, moving, a program the call would start: nothing --allow gives.
	return protocol.ApprovalDeny, "a person: an unattended run does not " + headlessVerb(req.Tool)
}

func headlessVerb(tool string) string {
	switch tool {
	case "delete_path":
		return "delete files"
	case "move_path":
		return "move files"
	}
	return "run " + tool
}

// headlessResult is the json output (schema 1).
type headlessResult struct {
	Schema       int                  `json:"schema"`
	Result       string               `json:"result"`
	Stop         string               `json:"stop"` // "done", "incomplete:<reason>", "error:<class>"
	Edits        []headlessEdit       `json:"edits"`
	Denied       []headlessDenial     `json:"denied"`
	Tools        []headlessTool       `json:"tools"`
	Usage        headlessUsage        `json:"usage"`
	Model        string               `json:"model,omitempty"`
	Fallback     string               `json:"fallback,omitempty"` // the backup answered, and why (docs/PROVIDER_FALLBACK.md)
	Instructions headlessInstrUse     `json:"instructions"`
	DurationMS   int64                `json:"duration_ms"`
	Error        string               `json:"error,omitempty"`
	BackupDir    string               `json:"backup_dir,omitempty"`
	Saved        string               `json:"saved,omitempty"`
	Task         *protocol.TaskStatus `json:"task,omitempty"`
	// Notices are what the person would be told in the chat about how the
	// question was answered (headlessNotice). Absent when there are none.
	Notices []headlessNoticeOut `json:"notices,omitempty"`
	// Attached is what the daemon did with each @file and picture: attached,
	// cut, or refused and why. Always present, empty when there were none.
	Attached []protocol.AttachedFile `json:"attached"`
}

// headlessNoticeOut is one notice in the json: which, and in words.
type headlessNoticeOut struct {
	Component string `json:"component"`
	Detail    string `json:"detail"`
}

// headlessNotices are the daemon's notices a headless run passes on: the
// ones that change what the answer is about. A picture read as text by OCR
// for a model that cannot see (2026-12-12) is the first: the answer is about
// the picture's words, not the picture. Every other notice stays where it was
// -- not written -- so a run's output is unchanged by them.
var headlessNotices = map[string]bool{protocol.DegradedPictureReadAsText: true}

type headlessEdit struct {
	File    string `json:"file"`
	Applied bool   `json:"applied"`
	Diff    string `json:"diff"`
	Refused string `json:"refused,omitempty"`
}

type headlessDenial struct {
	Tool  string `json:"tool"`
	Needs string `json:"needs"`
}

type headlessTool struct {
	Tool    string `json:"tool"`
	Target  string `json:"target,omitempty"`
	Outcome string `json:"outcome"`
}

type headlessUsage struct {
	Calls            int     `json:"calls"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	// CostMissing says a call's cost was not reported, so cost_usd is a lower
	// bound (a provider that reports none: --max-tokens is the cap there).
	CostMissing bool `json:"cost_missing,omitempty"`
}

type headlessInstrUse struct {
	File string `json:"file"`
	Used bool   `json:"used"`
}

// runHeadless runs one unattended question and returns the process's exit code.
func runHeadless(prompt string, o headlessOptions, workspaceRoot string, env oneShotIO) int {
	started := time.Now()
	setDaemonWindowID(newWindowID()) // its own chat: never the terminal's
	res := headlessResult{Schema: headlessSchema, Stop: "done", Edits: []headlessEdit{}, Denied: []headlessDenial{},
		Tools: []headlessTool{}, Attached: []protocol.AttachedFile{}, Instructions: headlessInstrUse{File: protocol.InstructionsFile}}
	code := exitDone
	stream := streamWriter{w: env.out, on: o.output == "stream-json"} // headlessstream.go
	finish := func() int {
		res.DurationMS = time.Since(started).Milliseconds()
		switch o.output {
		case "json":
			data, _ := json.MarshalIndent(res, "", "  ")
			say(env.out, "%s\n", data)
		case "stream-json":
			stream.result(res)
		}
		return code
	}
	fail := func(stop, msg string, c int) int {
		res.Stop, res.Error, code = stop, msg, c
		if !o.machine() && res.Result != "" {
			say(env.out, "%s\n", cleanAnswer(res.Result))
		}
		if !o.machine() {
			say(env.err, "error: %s\n", msg)
		}
		return finish()
	}

	sess, err := connectToDaemon("mochiii-headless", o.capabilities()...)
	if err != nil {
		return fail("error:connect", err.Error(), exitError)
	}
	if !hasFeature(sess.handshake, protocol.FeatureUnattended) {
		_ = sess.Close()
		return fail("error:daemon", "the running daemon is older than this client and cannot run unattended "+
			"-- restart it: ./run-tui.sh --stop && ./run-tui.sh", exitError)
	}
	// NO KEY, NOTHING SENT (2026-12-10): the question would go out with no
	// credential and the provider would refuse it -- every night, for a
	// scheduled job (jobsrun.go). The daemon says so on the handshake.
	if sess.handshake.NeedsAPIKey {
		_ = sess.Close()
		return fail("error:no_key", "no API key is stored, so nothing was sent: store one with `mochiii connect` "+
			"(or start the background service with MOCHIII_API_KEY set)", exitError)
	}
	if o.skill != "" && !hasFeature(sess.handshake, protocol.FeatureSkills) {
		_ = sess.Close()
		return fail("error:daemon", "the running daemon is older than this client and has no skills "+
			"-- restart it: ./run-tui.sh --stop && ./run-tui.sh", exitError)
	}
	if (o.maxTokens > 0 || o.maxUSD > 0) && !hasFeature(sess.handshake, protocol.FeatureUnattendedSpend) {
		_ = sess.Close()
		return fail("error:daemon", "the running daemon is older than this client and cannot hold --max-tokens or "+
			"--max-usd -- restart it: ./run-tui.sh --stop && ./run-tui.sh", exitError)
	}
	if o.piped != "" && !hasFeature(sess.handshake, protocol.FeatureAttachedOutput) {
		_ = sess.Close()
		return fail("error:daemon", "the running daemon is older than this client and cannot take text piped in "+
			"-- restart it: ./run-tui.sh --stop && ./run-tui.sh", exitError)
	}
	if why := headlessAttachRefusal(sess.handshake, prompt, o.images); why != "" { // headlessattach.go
		_ = sess.Close()
		return fail("error:daemon", why, exitError)
	}
	res.Instructions.Used = o.trustProject && headlessInstructionsExist(workspaceRoot)
	stream.start()

	// A limit or an interrupt closes the connection under the read below, which
	// is what unblocks it; why is kept so the result can say.
	var (
		stopMu  sync.Mutex
		stopWhy string
	)
	stop := func(why string) {
		stopMu.Lock()
		if stopWhy == "" {
			stopWhy = why
		}
		stopMu.Unlock()
		_ = sess.Close()
	}
	stopped := func() string {
		stopMu.Lock()
		defer stopMu.Unlock()
		return stopWhy
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// A daemon with FeatureUnattendedLimits ends the turn at the limits itself,
	// with an answer and the bill (daemon/headless.go); the client's own stop is
	// then only a backstop, a little past them. A long task is held to them by
	// a daemon with FeatureUnattendedSpend too; against an older one a --task
	// run is stopped here as before.
	daemonStops := hasFeature(sess.handshake, protocol.FeatureUnattendedLimits) &&
		(o.task == "" || hasFeature(sess.handshake, protocol.FeatureUnattendedSpend))
	if o.timeout > 0 {
		backstop := o.timeout
		if daemonStops {
			backstop += unattendedStopGrace
		}
		timer := time.AfterFunc(backstop, func() { stop("timeout") })
		defer timer.Stop()
	}
	callLimit := o.maxCalls
	if daemonStops {
		callLimit += maxCallsInOneRound
	}
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupts)
	go func() {
		select {
		case <-interrupts:
			stop("interrupted")
		case <-ctx.Done():
		}
	}()
	defer func() { _ = sess.Close() }()

	if err := sess.enc.Encode(protocol.PromptRequest{
		ProtocolVersion: protocol.ProtocolVersion,
		Prompt:          prompt,
		Mode:            o.mode(),
		Tier:            o.model,
		Session:         clientSession,
		PromptExtras:    protocol.PromptExtras{Skill: o.skill},
		Attached:        headlessAttached(prompt, o.piped, o.images), // headlessattach.go
	}); err != nil {
		return fail("error:send", "sending the question: "+err.Error(), exitError)
	}

	restoreSIGPIPE := ignoreSIGPIPE()
	defer restoreSIGPIPE()
	stdout := &brokenPipeWriter{w: env.out}
	// answer is every round's text; round is the text since the last tool
	// call. The answer a script wants is the last round's: the earlier ones
	// are what the model said before calling a tool ("let me read a.go"), and
	// joined together they repeated themselves (2026-12-02). They go to stderr
	// with the tool lines in text output.
	var answer, round strings.Builder
	finalText := func() string {
		if t := strings.TrimSpace(round.String()); t != "" {
			return t
		}
		return strings.TrimSpace(answer.String())
	}
	calls := 0
	var final protocol.TokenResponse
	for {
		var tok protocol.TokenResponse
		if err := sess.dec.Decode(&tok); err != nil {
			switch why := stopped(); {
			case why == "interrupted":
				res.Result = finalText()
				return fail("incomplete:interrupted", "interrupted", exitInterrupted)
			case why != "":
				res.Result = finalText()
				return fail("incomplete:"+why, "stopped by --"+why, exitLimit)
			}
			return fail("error:stream", "the daemon closed the connection before the answer ended", exitError)
		}
		if tok.Error != "" {
			res.Result = answer.String()
			class := tok.ErrorClass
			if class == "" {
				class = "daemon"
			}
			return fail("error:"+class, sanitizeText(tok.Error), exitError)
		}
		for _, d := range tok.Degraded {
			if !headlessNotices[d.Component] {
				continue
			}
			n := headlessNoticeOut{Component: d.Component, Detail: sanitizeText(d.Detail)}
			res.Notices = append(res.Notices, n)
			stream.notice(n)
			if !o.machine() {
				say(env.err, "note: %s\n", n.Detail)
			}
		}
		for _, f := range tok.Attached { // what the daemon did with each file and picture
			f.Path, f.Lines, f.Refused = sanitizeText(f.Path), sanitizeText(f.Lines), sanitizeText(f.Refused)
			res.Attached = append(res.Attached, f)
			stream.attached(f)
			if !o.machine() {
				say(env.err, "%s\n", attachedLine(f))
			}
		}
		if tok.TaskStatus != nil { // a long task's state comes in its own message, just before the Done
			res.Task = tok.TaskStatus
			stream.task(tok.TaskStatus)
		}
		if a := tok.ToolActivity; a != nil {
			stream.tool(*a)
			if round.Len() > 0 {
				if !o.machine() && strings.TrimSpace(round.String()) != "" {
					say(env.err, "%s\n", cleanAnswer(strings.TrimSpace(round.String())))
				}
				round.Reset()
			}
			if a.Phase == protocol.ToolPhaseRunning {
				calls++
				if o.maxCalls > 0 && calls > callLimit {
					stop("max-calls")
				}
			}
			if outcome := headlessOutcome(a.Phase); outcome != "" {
				res.Tools = append(res.Tools, headlessTool{Tool: a.Tool, Target: sanitizeText(a.Target), Outcome: outcome})
			}
			if !o.machine() {
				if line := oneShotActivityLine(*a); line != "" {
					say(env.err, "%s\n", sanitizeText(line))
				}
			}
		}
		if req := tok.ToolApproval; req != nil {
			decision, needs := o.answerFor(*req)
			if needs != "" {
				res.Denied = append(res.Denied, headlessDenial{Tool: req.Tool, Needs: needs})
				stream.denied(req.Tool, needs)
				if !o.machine() {
					say(env.err, "denied %s: it needs %s\n", req.Tool, needs)
				}
			}
			if err := sess.enc.Encode(protocol.ToolApprovalResponse{
				ProtocolVersion: protocol.ProtocolVersion,
				Approval:        decision == protocol.ApprovalApprove,
				CallID:          req.CallID,
				ArgumentsSHA256: req.ArgumentsSHA256,
				Decision:        decision,
			}); err != nil {
				return fail("error:approval", "answering a question: "+err.Error(), exitError)
			}
		}
		if note := fallbackNote(tok.Degraded); note != "" && res.Fallback == "" {
			// The answer is not the provider in use's: said on stderr, and in the JSON.
			res.Fallback = note
			if !o.machine() {
				say(env.err, "note: %s\n", note)
			}
		}
		if tok.Token != "" {
			answer.WriteString(tok.Token)
			round.WriteString(tok.Token)
			stream.text(tok.Token)
		}
		if tok.Done {
			final = tok
			break
		}
	}
	res.Result = finalText()
	if !o.machine() {
		say(stdout, "%s\n", cleanAnswer(res.Result))
	}
	if final.Incomplete != nil {
		res.Stop = "incomplete:" + final.Incomplete.Reason
	}
	if u := final.Usage; u != nil {
		res.Usage = headlessUsage{Calls: u.Calls, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens,
			CostUSD: u.CostUSD, CostMissing: u.CostMissing}
		res.Model = u.Model
	}
	if final.TaskStatus != nil {
		res.Task = final.TaskStatus
	}
	res.Stop, code = unfinishedExit(res.Stop, res.Task, code)

	res.Edits, res.BackupDir = headlessEdits(workspaceRoot, final.EditProposals, o.allowEdit)
	keepProposals(o, final.EditProposals) // jobsapply.go
	if !o.machine() {
		for _, e := range res.Edits {
			switch {
			case e.Applied:
				say(env.err, "edited %s\n", e.File)
			case e.Refused != "":
				say(env.err, "not written %s: %s\n", e.File, e.Refused)
			default:
				say(env.err, "proposed %s (not written: --allow edit writes it)\n%s\n", e.File, e.Diff)
			}
		}
		if res.BackupDir != "" {
			say(env.err, "backup: %s (restore with: mochiii edits undo)\n", res.BackupDir)
		}
	}
	if o.save != "" {
		if err := saveHeadlessChat(o.save); err != nil {
			say(env.err, "warning: the run was not saved: %v\n", err)
		} else {
			res.Saved = o.save
		}
	}
	if len(res.Denied) > 0 {
		code = exitNeededAllow
	}
	return finish()
}

// headlessOutcome is a tool phase as the json reports it, "" for none.
func headlessOutcome(phase string) string {
	switch phase {
	case protocol.ToolPhaseSucceeded:
		return "ok"
	case protocol.ToolPhaseFailed:
		return "failed"
	case protocol.ToolPhaseDenied:
		return "denied"
	}
	return ""
}

// headlessInstructionsExist reports whether the project has a MOCHIII.md,
// for the json's instructions.used.
func headlessInstructionsExist(root string) bool {
	if root == "" {
		return false
	}
	fi, err := os.Stat(root + string(os.PathSeparator) + protocol.InstructionsFile)
	return err == nil && fi.Mode().IsRegular()
}

// headlessEdits writes the proposals when write is set, with one backup for
// the run, and describes every one. A proposal outside the project is never
// written by an unattended run.
func headlessEdits(root string, proposals []protocol.EditBlockWire, write bool) ([]headlessEdit, string) {
	out := []headlessEdit{}
	backup := ""
	for _, block := range blocksFromWire(proposals) {
		e := headlessEdit{File: sanitizeText(block.FilePath), Diff: headlessDiff(block)}
		prepared, err := editapply.PrepareEditAnywhere(root, block)
		switch {
		case err != nil:
			e.Refused = sanitizeText(err.Error())
		case prepared.OutsideRoot != "":
			e.Refused = "it is outside the project, which an unattended run never writes"
		case write:
			if backup == "" {
				dir, err := editapply.NewBackupSessionDir(root)
				if err != nil {
					e.Refused = "no backup could be made: " + sanitizeText(err.Error())
					break
				}
				backup = dir
			}
			if err := editapply.Apply(root, prepared, backup); err != nil {
				e.Refused = sanitizeText(err.Error())
				break
			}
			e.Applied = true
		}
		out = append(out, e)
	}
	return out, backup
}

// headlessDiff is a proposal as - and + lines.
func headlessDiff(b editapply.EditBlock) string {
	var lines []string
	if b.Search != "" {
		for _, l := range strings.Split(strings.TrimSuffix(b.Search, "\n"), "\n") {
			lines = append(lines, "- "+l)
		}
	}
	for _, l := range strings.Split(strings.TrimSuffix(b.Replace, "\n"), "\n") {
		lines = append(lines, "+ "+l)
	}
	return sanitizeText(strings.Join(lines, "\n"))
}

// saveHeadlessChat keeps this run's chat under name, as /save would.
func saveHeadlessChat(name string) error {
	sess, err := connectToDaemon("mochiii-headless")
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	if err := sess.enc.Encode(protocol.HistoryRequest{ProtocolVersion: protocol.ProtocolVersion, Chats: true,
		Action: protocol.HistorySave, Name: name}); err != nil {
		return err
	}
	var resp protocol.HistoryResponse
	if err := sess.dec.Decode(&resp); err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	return nil
}

// runHeadlessFromFlags is main's way in: the flags checked, the daemon for the
// folder found or started, then the run.
func runHeadlessFromFlags(promptFlag string, hf headlessFlags, workspace string, launch launchOptions) int {
	o, err := parseHeadlessFlags(hf)
	if err != nil {
		say(os.Stderr, "error: %v\n", err)
		return exitUsage
	}
	prompt := strings.TrimSpace(promptFlag)
	if prompt == "" {
		say(os.Stderr, "error: an unattended run needs its question: -p \"...\"\n")
		return exitUsage
	}
	root, err := editapply.ResolveRealWorkspaceRoot(workspace)
	if err != nil {
		say(os.Stderr, "error: %v\n", err)
		return exitUsage
	}
	// Read before the daemon starts: a build piped in may take minutes to end.
	o.piped = readPipedInput(os.Stdin, pipedWaitNote, os.Stderr) // headlessstdin.go
	setDaemonWorkspaceRoot(root)
	launch.noIndex = true // exact search and grep need no model download: a CI job starts in seconds
	started := prepareDaemon(root, launch, false)
	code := runHeadless(prompt, o, root, oneShotIO{in: os.Stdin, out: os.Stdout, err: os.Stderr})
	afterRun(started, o.keepDaemon, stopDaemon, os.Stderr)
	return code
}

// afterRun stops the daemon a run started, unless the run was told to keep it
// (--keep-daemon): a script or a scheduled job leaves no service behind. A
// daemon that was already running is never stopped, and a stop that fails is
// said on stderr without changing the run's exit code.
func afterRun(started, keep bool, stop func(io.Writer) error, errOut io.Writer) {
	if !started || keep {
		return
	}
	if err := stop(io.Discard); err != nil && !errors.Is(err, errNoDaemonRunning) {
		say(errOut, "warning: the background service this run started was not stopped: %v\n", err)
	}
}

// unfinishedExit is the stop and exit code of a run that ended without an
// error: a turn the daemon cut off (stop already says incomplete:<reason>), or
// a long task whose last state is not finished, is never exit 0. A script, and
// the CI workflow docs/HEADLESS.md shows, takes 0 to mean the work is done.
func unfinishedExit(stop string, task *protocol.TaskStatus, code int) (string, int) {
	if stop == "done" && task != nil && task.State != protocol.TaskStateFinished {
		stop = "incomplete:task_" + task.State
	}
	if strings.HasPrefix(stop, "incomplete:") && code == exitDone {
		code = exitLimit
	}
	return stop, code
}

// unattendedStopGrace is how far past --timeout the client waits for a daemon
// that stops the turn itself (FeatureUnattendedLimits): the daemon keeps up to
// 45 s inside the limit for the answer, and this covers that call running long.
const unattendedStopGrace = time.Minute

// maxCallsInOneRound is how far past --max-calls the client counts before it
// hangs up on a daemon that stops the turn itself: the daemon checks between
// the model's rounds, and one round may call several tools at once (the menu
// offers at most 24).
const maxCallsInOneRound = 24

// cleanAnswer is text as it may reach a terminal: escape sequences removed.
func cleanAnswer(text string) string {
	var s escSanitizer
	return s.Write(text) + s.Flush()
}
