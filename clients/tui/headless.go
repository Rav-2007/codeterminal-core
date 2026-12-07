package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	output                        string // "text" or "json"
	maxCalls                      int
	timeout                       time.Duration
	model                         string
	trustProject                  bool
	save                          string
	task                          string // "", "fix", "debug", "refactor", "hunt"
	plan                          bool
	skill                         string // a skill to run for the question (skills.go)
}

// headlessFlags is what main.go read, before it is checked.
type headlessFlags struct {
	allow, output, model, save, task string
	skill                            string
	maxCalls                         int
	timeout                          time.Duration
	trustProject, plan               bool
}

// any reports whether any headless flag was given: only then is a run headless.
func (f headlessFlags) any() bool {
	return f.allow != "" || f.output != "" || f.model != "" || f.save != "" || f.task != "" ||
		f.maxCalls != 0 || f.timeout != 0 || f.trustProject || f.plan || f.skill != ""
}

// parseHeadlessFlags checks the flags; an error is a usage error (exit 2).
func parseHeadlessFlags(f headlessFlags) (headlessOptions, error) {
	o := headlessOptions{output: "text", maxCalls: f.maxCalls, timeout: f.timeout, model: f.model,
		trustProject: f.trustProject, save: f.save, plan: f.plan, skill: strings.TrimSpace(f.skill)}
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
	switch f.output {
	case "", "text":
	case "json":
		o.output = "json"
	default:
		return o, fmt.Errorf("--output is text or json, not %q", f.output)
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
	for _, s := range o.allowMCP {
		caps = append(caps, protocol.CapAllowMCPPrefix+s)
	}
	return caps
}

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
	case req.Tool == "sandbox_exec":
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
	Instructions headlessInstrUse     `json:"instructions"`
	DurationMS   int64                `json:"duration_ms"`
	Error        string               `json:"error,omitempty"`
	BackupDir    string               `json:"backup_dir,omitempty"`
	Saved        string               `json:"saved,omitempty"`
	Task         *protocol.TaskStatus `json:"task,omitempty"`
}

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
		Tools: []headlessTool{}, Instructions: headlessInstrUse{File: protocol.InstructionsFile}}
	code := exitDone
	finish := func() int {
		res.DurationMS = time.Since(started).Milliseconds()
		if o.output == "json" {
			data, _ := json.MarshalIndent(res, "", "  ")
			say(env.out, "%s\n", data)
		}
		return code
	}
	fail := func(stop, msg string, c int) int {
		res.Stop, res.Error, code = stop, msg, c
		if o.output != "json" && res.Result != "" {
			say(env.out, "%s\n", cleanAnswer(res.Result))
		}
		if o.output != "json" {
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
	if o.skill != "" && !hasFeature(sess.handshake, protocol.FeatureSkills) {
		_ = sess.Close()
		return fail("error:daemon", "the running daemon is older than this client and has no skills "+
			"-- restart it: ./run-tui.sh --stop && ./run-tui.sh", exitError)
	}
	res.Instructions.Used = o.trustProject && headlessInstructionsExist(workspaceRoot)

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
	// then only a backstop, a little past them. A long task's segments keep
	// their own budget, so a --task run is stopped here as before.
	daemonStops := hasFeature(sess.handshake, protocol.FeatureUnattendedLimits) && o.task == ""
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
		if tok.TaskStatus != nil { // a long task's state comes in its own message, just before the Done
			res.Task = tok.TaskStatus
		}
		if a := tok.ToolActivity; a != nil {
			if round.Len() > 0 {
				if o.output != "json" && strings.TrimSpace(round.String()) != "" {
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
			if o.output != "json" {
				if line := oneShotActivityLine(*a); line != "" {
					say(env.err, "%s\n", sanitizeText(line))
				}
			}
		}
		if req := tok.ToolApproval; req != nil {
			decision, needs := o.answerFor(*req)
			if needs != "" {
				res.Denied = append(res.Denied, headlessDenial{Tool: req.Tool, Needs: needs})
				if o.output != "json" {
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
		if tok.Token != "" {
			answer.WriteString(tok.Token)
			round.WriteString(tok.Token)
		}
		if tok.Done {
			final = tok
			break
		}
	}
	res.Result = finalText()
	if o.output != "json" {
		say(stdout, "%s\n", cleanAnswer(res.Result))
	}
	if final.Incomplete != nil {
		res.Stop = "incomplete:" + final.Incomplete.Reason
	}
	if u := final.Usage; u != nil {
		res.Usage = headlessUsage{Calls: u.Calls, PromptTokens: u.PromptTokens, CompletionTokens: u.CompletionTokens, CostUSD: u.CostUSD}
		res.Model = u.Model
	}
	if final.TaskStatus != nil {
		res.Task = final.TaskStatus
	}
	res.Stop, code = unfinishedExit(res.Stop, res.Task, code)

	res.Edits, res.BackupDir = headlessEdits(workspaceRoot, final.EditProposals, o.allowEdit)
	if o.output != "json" {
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
	setDaemonWorkspaceRoot(root)
	launch.noIndex = true // exact search and grep need no model download: a CI job starts in seconds
	prepareDaemon(root, launch, false)
	return runHeadless(prompt, o, root, oneShotIO{in: os.Stdin, out: os.Stdout, err: os.Stderr})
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
