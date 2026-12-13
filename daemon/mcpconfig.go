package main

import (
	"fmt"
	"net"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"mochiii/daemon/mcp"
	"mochiii/editapply"
	"mochiii/protocol"
)

// Configuration for agent mode: the built-in tools, the external MCP servers,
// and the budget that bounds one turn.
//
// THE TWO LANES ARE STRUCTURAL, NOT A FIELD.
//
// `mcp.builtin` is Lane A: tools implemented as Go functions inside this daemon.
// They are confined because there is no subprocess to escape -- the five gates
// are on the actual call path -- and because none of them mutates the
// filesystem at all (the write tool proposes an edit into the existing review
// flow rather than writing; see mcp/builtin).
//
// `mcp.servers` is Lane B: external MCP servers, each an ordinary subprocess
// running with the user's full privileges. Nothing in this product can confine
// one. Every entry here is third-party BY DEFINITION, which is why there is no
// "lane" field to set: an earlier draft had one, and a field that must say
// "third_party" for safety is a field that can be typo'd into claiming
// something else. Putting the server in this map IS the declaration.
//
// THE POLARITY RULE.
//
// Every default resolves to the most restrictive behaviour, so an absent or
// partial "mcp" section -- including one in a models.json written before this
// existed -- means "no tools run":
//
//   - no "mcp" section at all      -> agent mode off
//   - "mcp" present, enabled unset -> agent mode off
//   - a server not listed          -> its tools cannot be called
//   - a tool not listed            -> policy "ask", never "allow"
//   - a Lane B server without an acknowledgement -> refused, with an explanation
//
// This mirrors ZDRConfig's weaken-bool discipline (see config.go): for anything
// touching the safety story, "off" must be reachable only by an explicit,
// auditable line the user wrote. It is applied harder here because a weakened
// ZDR setting sends data somewhere it should not go, whereas a weakened setting
// here RUNS A PROGRAM on the user's machine.
type MCPConfig struct {
	// Enabled turns agent mode on. False (the zero value) means the daemon
	// behaves exactly as it did before MCP existed: nothing is spawned, no
	// tools are advertised, and the turn is single-shot.
	Enabled bool `json:"enabled,omitempty"`

	// Builtin is Lane A policy. The tools themselves are compiled in; this only
	// says what may run without asking.
	Builtin MCPBuiltinConfig `json:"builtin,omitempty"`

	// Servers is Lane B, keyed by a short local name. The name is the user's
	// word for the server -- it appears in approval prompts and audit records,
	// never the server's own claim about itself.
	Servers map[string]MCPServerConfig `json:"servers,omitempty"`

	// Budget bounds one agent turn.
	Budget MCPBudgetConfig `json:"budget,omitempty"`

	// Web governs the two tools that reach the open internet.
	//
	// IT IS THE ONE PLACE THIS FILE'S POLARITY RULE IS INVERTED, and the
	// inversion is deliberate and argued rather than an oversight. Every other
	// default here resolves to "nothing runs", because the risk being defaulted
	// against is running a program on the user's machine. The risk here is the
	// opposite one: a coding assistant that CANNOT look anything up answers
	// live questions from a frozen memory and says so in a footnote, which
	// users read as a disclaimer rather than as "this answer may be wrong".
	// Defaulting web access off would have left that behaviour shipped as the
	// normal case.
	//
	// What makes the inversion safe is that "on" does not mean "unattended":
	// the tools still resolve to policy "ask" like every other unlisted tool,
	// so the first search in a workspace still puts a prompt in front of a
	// human that says, in those words, that this leaves their machine. The
	// default enables a CAPABILITY, not an unsupervised one.
	Web MCPWebConfig `json:"web,omitempty"`

	// KeepIdleMinutes is how long a server the user keeps running
	// (MCPServerConfig.KeepRunning) may sit unused before it is stopped: 1 to
	// maxKeepIdleMinutes, 0 for defaultKeepIdleMinutes (mcpkeep.go).
	KeepIdleMinutes int `json:"keep_idle_minutes,omitempty"`

	// Pipeline names the specialist phases an agent turn runs, in order --
	// "planner", "researcher", "coder", "tester" (see roles.go).
	//
	// EMPTY MEANS UNORCHESTRATED, and that is the shipped default rather than an
	// oversight. A pipeline costs more tokens than a single loop (each handoff
	// re-sends what the previous phase concluded) and more wall-clock time
	// (phases run one at a time, by necessity -- see roles.go).
	//
	// IT HAS NOW BEEN MEASURED. Blind pairwise judging over three grounded
	// questions about this repository, against a single agent given the SAME
	// whole-turn budget (docs/MULTI_AGENT_DESIGN.md §14):
	//
	//	["researcher","coder"]                        2 win / 1 loss   1.02x tokens
	//	["planner","researcher","coder","tester"]     1 win / 2 loss   1.00x tokens, 3.5x wall-clock
	//
	// So: THE TWO-PHASE SHAPE IS THE ONE TO USE. Four phases cost the same
	// tokens and lose, at three and a half times the wall-clock -- there is no
	// version of that trade worth making.
	//
	// The Planner is why, and the mechanism is specific rather than a matter of
	// taste: it has no tools, so it cannot check anything it says. It invented
	// `src/agent/agent.ts` in this Go repository and the later phases carried the
	// invention into the answer. Its handoff is now labelled as unverified (see
	// unverifiedNote in orchestrator.go), which is a mitigation, not a reason to
	// add it back.
	//
	// Still opt-in, because the sample is three questions and one trial: enough
	// to reject four phases, not enough to switch anyone on by default.
	//
	// PREFER THE PER-TURN SHAPE over setting this at all. The right number of
	// phases depends on the question -- the pipeline wins multi-hop and loses
	// single lookups at four times the cost -- so any static value here is wrong
	// half the time. protocol.PromptRequest.Pipeline names the phases for one
	// turn ("/team" in the TUI), which is how a user says which kind of question
	// they just asked. §15 records the two attempts to work that out
	// automatically and why both failed.
	Pipeline []string `json:"pipeline,omitempty"`

	// NoWorkingCopy turns off the per-turn working copy (stage.go): edits are
	// then proposals against the real files, as before it existed, and commands
	// run in the project itself. Off by default because the copy is what lets
	// the agent test its own changes before the user reviews them.
	NoWorkingCopy bool `json:"no_working_copy,omitempty"`

	// Correction is how a long task judges the checks it runs (correction.go).
	Correction MCPCorrectionConfig `json:"correction,omitempty"`
}

// resolvedPipeline returns the configured phases, or nil for the unorchestrated
// single agent. Unknown role names are reported rather than failing the turn --
// a typo in one phase name should not take the whole agent down.
func (c MCPConfig) resolvedPipeline() (phases []*agentRole, unknown []string) {
	if len(c.Pipeline) == 0 {
		return nil, nil
	}
	return resolvePipeline(c.Pipeline)
}

// maxRequestedPhases caps a pipeline named by a REQUEST rather than by config.
//
// Config is a file the user wrote and can be as long as they like; a request is
// a message, and every message this daemon accepts is bounded somewhere. The
// budgets already stop a long pipeline from spending more -- they are
// whole-turn, so phases past the ceiling do nothing but idle -- which makes an
// uncapped list a way to waste the turn rather than to exceed it. Capping it
// anyway costs one comparison and removes the question.
//
// Eight, against a measured useful maximum of two: high enough that no honest
// client meets it, low enough that meeting it is obviously a bug.
const maxRequestedPhases = 8

// pipelineForTurn picks the shape for one turn: the request's, if it named one,
// otherwise the configured one.
//
// A REQUEST'S SHAPE CANNOT WIDEN WHAT THE TURN MAY DO, and that property is why
// this is safe to accept from a client at all. Roles only ever RESTRICT: the
// unorchestrated agent is a nil role and unrestricted, while every named role
// allows exactly the tools it lists (roles.go). The budgets are whole-turn and
// shared across phases through one ledger, so naming more phases buys no extra
// iterations, no extra time and no extra bytes.
//
// requested reports which source won, for the log -- a turn that behaved
// differently from the configured shape should say why in one line rather than
// leave someone diffing config against behaviour.
func pipelineForTurn(cfg MCPConfig, requested []string) (phases []*agentRole, unknown []string, fromRequest bool) {
	if len(requested) == 0 {
		ph, un := cfg.resolvedPipeline()
		return ph, un, false
	}
	if len(requested) > maxRequestedPhases {
		requested = requested[:maxRequestedPhases]
	}
	ph, un := resolvePipeline(requested)
	return ph, un, true
}

// MCPBuiltinConfig is Lane A. There is no command, no env and no
// acknowledgement here: these tools are this daemon's own code, subject to the
// same confinement as every other path through it.
type MCPBuiltinConfig struct {
	// Disabled turns off the built-in tools while leaving agent mode on, for a
	// user who wants only their own MCP servers.
	Disabled bool `json:"disabled,omitempty"`

	// Tools maps a built-in tool name to "deny", "ask" or "allow". Unlisted is
	// "ask".
	Tools map[string]string `json:"tools,omitempty"`

	// ExtraPrograms lets sandbox_exec run programs beyond go, npm, make and
	// cargo -- pytest, python3, node, a project's own test runner -- and ONLY
	// on a host that confines the command (bwrap or Landlock). Each is as able
	// to run arbitrary code as `make` already is (a recipe IS shell); the
	// sandbox, not this list, is what contains that, so without one these are
	// refused. Plain program names only, and a shell or the like is refused at
	// load: one would make the list mean nothing.
	ExtraPrograms []string `json:"extra_programs,omitempty"`
}

// extraProgramName is a program extra_programs may name: no path, no shell
// syntax, nothing that could be read as an option.
var extraProgramName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// deniedExtraPrograms are programs whose whole job is running other programs,
// changing privileges, or reaching other machines: one of them would turn the
// list into "anything". Not exhaustive -- the sandbox is the boundary -- but
// these are the mistakes worth refusing by name.
var deniedExtraPrograms = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true, "dash": true, "ksh": true, "csh": true, "tcsh": true,
	"env": true, "sudo": true, "su": true, "doas": true, "pkexec": true, "nohup": true, "setsid": true,
	"xargs": true, "timeout": true, "nice": true, "strace": true, "busybox": true,
	"ssh": true, "scp": true, "sftp": true, "rsync": true, "curl": true, "wget": true, "nc": true, "ncat": true,
	"socat": true, "telnet": true, "git": true, "docker": true, "podman": true, "kubectl": true,
	"systemctl": true, "systemd-run": true, "crontab": true, "at": true, "launchctl": true, "schtasks": true,
	"cmd": true, "powershell": true, "pwsh": true, "conhost": true, "wscript": true, "cscript": true,
	"rm": true, "mv": true, "cp": true, "dd": true, "chmod": true, "chown": true, "mount": true,
}

// validateExtraPrograms refuses an extra_programs entry the daemon cannot
// safely honour, as a hard error: the user believes it is in force.
func validateExtraPrograms(names []string) error {
	for _, name := range names {
		switch {
		case !extraProgramName.MatchString(name):
			return fmt.Errorf("mcp.builtin.extra_programs: %q is not a plain program name (no paths, spaces "+
				"or options)", name)
		case deniedExtraPrograms[strings.ToLower(name)]:
			return fmt.Errorf("mcp.builtin.extra_programs: %q is refused: it runs other programs, changes "+
				"privileges or reaches other machines, which would make the list allow anything", name)
		}
	}
	return nil
}

// MCPWebConfig configures the two tools that leave the machine.
type MCPWebConfig struct {
	// Disabled turns web_search and web_fetch off entirely. They are then not
	// advertised at all, rather than advertised and refused -- a model told a
	// tool exists and then denied it burns an iteration discovering that, and
	// then hedges anyway.
	Disabled bool `json:"disabled,omitempty"`

	// Endpoint overrides the search endpoint. For a user behind a filtered
	// network, or one who runs their own SearxNG. Empty means DuckDuckGo's
	// keyless HTML endpoint, then Wikipedia and DuckDuckGo's instant answers.
	//
	// IT IS NOT A WAY PAST THE ADDRESS GATE. A self-hosted SearxNG on
	// 192.168.1.10 is still refused by guardedDialContext, and that is the
	// correct outcome: the gate exists because the MODEL chooses URLs, and an
	// exception written for a legitimate LAN host is an exception the model can
	// also aim at the router.
	Endpoint string `json:"endpoint,omitempty"`

	// MaxResults and FetchTop bound one search. Zero means the defaults.
	MaxResults int `json:"max_results,omitempty"`
	FetchTop   int `json:"fetch_top,omitempty"`

	// TimeoutSeconds bounds one request end to end. Zero means the default.
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`

	// AllowHosts, when non-empty, restricts fetching to these hosts and their
	// subdomains. An allow-list is offered and a deny-list is NOT, and the
	// asymmetry is the point: a deny-list of hosts is security theatre against
	// an adversary who owns a domain name, whereas an allow-list is a bound the
	// user actually controls. A team that wants the agent reading only its own
	// docs site writes one line here.
	AllowHosts []string `json:"allow_hosts,omitempty"`
}

// resolvedMaxResults, resolvedFetchTop and resolvedTimeout apply the defaults
// and the model-facing ceilings in one place, so the tool handler cannot
// disagree with the config about what the limits are.
func (w MCPWebConfig) resolvedMaxResults() int {
	if w.MaxResults <= 0 {
		return defaultSearchResults
	}
	return min(w.MaxResults, maxSearchResults)
}

func (w MCPWebConfig) resolvedFetchTop() int {
	if w.FetchTop < 0 {
		return 0
	}
	if w.FetchTop == 0 {
		return defaultFetchTop
	}
	return min(w.FetchTop, maxFetchTop)
}

func (w MCPWebConfig) resolvedTimeout() time.Duration {
	if w.TimeoutSeconds <= 0 {
		return defaultWebTimeout
	}
	return time.Duration(w.TimeoutSeconds) * time.Second
}

// hostAllowed applies AllowHosts. An empty list allows everything the address
// gate already permits.
//
// SUFFIX MATCHING IS DONE ON A LABEL BOUNDARY, never on the raw string.
// strings.HasSuffix(host, "example.com") is true of "notexample.com" and of
// "example.com.evil.tld", both of which are hosts an attacker registers for
// exactly this bug.
func (w MCPWebConfig) hostAllowed(host string) bool {
	if len(w.AllowHosts) == 0 {
		return true
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	for _, allowed := range w.AllowHosts {
		allowed = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(allowed, ".")))
		if allowed == "" {
			continue
		}
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// MCPServerConfig describes one Lane B server: how to launch it and what its
// tools may do.
type MCPServerConfig struct {
	// Command is the executable to run, Args its arguments. Never a shell
	// string: the daemon execs the binary directly with Args as a []string, so
	// there is no shell to quote for and no metacharacter to escape.
	// A remote server has URL instead (and no Command).
	Command string   `json:"command,omitempty"`
	Args    []string `json:"args,omitempty"`

	// Env names environment variables to pass through from the daemon's own
	// environment, for a server that legitimately needs a credential of its
	// own. It is an ALLOW-LIST OF NAMES, not a map of values: config files get
	// committed, and a config format that invites you to paste a token into it
	// is a config format that leaks tokens.
	//
	// Nothing outside this list reaches the child beyond PATH and HOME (see
	// mcp.ServerEnv). The model-API keys are never inheritable, whatever this
	// list says -- see mcp.ForbiddenEnvNames.
	Env []string `json:"env,omitempty"`

	// EnvOptional names the variables in Env the server runs without (a
	// catalog's required: false). Each must be in Env. Without a value one is
	// still not passed, but nor is it reported as a missing key: a third of
	// the marketplace's verified servers read an optional variable, and each
	// showed "Needs a key" on a server that was running (2026-10-26).
	EnvOptional []string `json:"env_optional,omitempty"`

	// EnvMap gives the server variables whose values are TEMPLATES --
	// {"API_KEY": "${MY_KEY}"} -- so a block can say where a value comes from
	// without holding it (mcpexpand.go). Args may hold templates too.
	EnvMap map[string]string `json:"env_map,omitempty"`

	// Tools maps a tool name to "deny", "ask" or "allow". Unlisted is "ask":
	// the safe default is to involve the human, not to guess that a tool the
	// daemon was never told about is either harmless or forbidden.
	Tools map[string]string `json:"tools,omitempty"`

	// AcknowledgedUnconfined must be true for this server to start.
	//
	// Not a checkbox for its own sake. A Lane B server is a subprocess with the
	// user's full privileges: the five-gate pipeline constrains the daemon's
	// OWN writer, and can no more confine somebody else's process than a lock
	// on your door confines your guest. Requiring this means nobody arrives at
	// that arrangement by copying a config snippet; they arrive at it by typing
	// the word.
	AcknowledgedUnconfined bool `json:"acknowledged_unconfined,omitempty"`

	// Disabled turns one configured server off without deleting its block.
	Disabled bool `json:"disabled,omitempty"`

	// Icon is the slug of the logo a client bundles for this server ("github"),
	// from a marketplace catalog entry. A slug and nothing else -- never a URL,
	// never a path (validateIconSlug) -- so whatever shows it can only look it up
	// among its own files. Empty means none.
	Icon string `json:"icon,omitempty"`

	// Cwd is the folder the server is started in. Empty -- the default -- is a
	// private folder of the server's own, holding nothing a project put there.
	// ServerCwdWorkspace is the project being worked on, for a server that is
	// about the project. See Server.serverStartDir for why the default is not
	// simply wherever the daemon is.
	Cwd string `json:"cwd,omitempty"`

	// ConnectTimeoutSeconds is this server's own bound on its first handshake,
	// over mcp.budget's, at most maxConnectTimeoutSeconds: a launcher that
	// downloads its package on first run can need longer than the rest.
	ConnectTimeoutSeconds int `json:"connect_timeout_seconds,omitempty"`

	// KeepRunning keeps the server running between the messages of one chat
	// instead of starting it for each request (mcpkeep.go). It is the user's
	// choice, made with /mcp-server keep: a project's .mcp.json cannot set it.
	KeepRunning bool `json:"keep_running,omitempty"`

	// A REMOTE SERVER (mcp/remoteclient.go): Type "http" (streamable HTTP) or
	// "sse", URL its endpoint, and Headers sent with every request. A header
	// is a ${VAR} template, or "" for a value kept in the key file
	// (mcpsecrets.go) -- never the value itself: this file is shown and copied.
	Type    string            `json:"type,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`

	// A server the project proposed (mcpproject.go). Never read from or
	// written to a file: set when .mcp.json is merged in.
	project  string // the .mcp.json it came from
	approval string // protocol.MCPApproval*
	digest   string
}

// remote reports whether srv is reached at a URL rather than started here.
func (srv MCPServerConfig) remote() bool { return strings.TrimSpace(srv.URL) != "" }

// launcherConnectTimeout is the handshake bound for a server started through a
// launcher (npx, uvx, docker ...) when nobody has set one.
//
// THE DEFAULT (20 s, mcp.DefaultConnectTimeout) IS RIGHT FOR A PROGRAM THAT IS
// ALREADY THERE and wrong for one that is not: a launcher downloads the package
// the first time it runs, and measured on 2026-11-14 a cold `npx -y
// @modelcontextprotocol/server-everything` took 21.8 s to answer -- so the first
// run of an ordinary server failed, and the second, with the package cached,
// worked. That is the worst shape of failure: it looks like a broken server and
// goes away when tried again.
//
// 90 s sits inside the 120 s ceiling (maxConnectTimeoutSeconds). The cost is a
// launcher that hangs for real now holds that first start for up to 90 s instead
// of 20; connects run in parallel and are not charged to the turn's budget, and
// neither client gives up on the request (the terminal waits for the reply, VS
// Code waits for it or for the socket to close).
const launcherConnectTimeout = 90 * time.Second

// connectTimeout is how long this server's handshake may take: its own setting,
// else the budget's, else -- for a launcher -- the longer first-run bound, else 0
// (the caller's default).
func (srv MCPServerConfig) connectTimeout(budget MCPBudgetConfig) time.Duration {
	if srv.ConnectTimeoutSeconds > 0 {
		return time.Duration(min(srv.ConnectTimeoutSeconds, maxConnectTimeoutSeconds)) * time.Second
	}
	if d := budget.resolvedConnectTimeout(); d > 0 {
		return d
	}
	if !srv.remote() && isLauncherCommand(srv.Command) {
		return launcherConnectTimeout
	}
	return 0
}

// ServerCwdWorkspace is the one value MCPServerConfig.Cwd takes besides empty.
const ServerCwdWorkspace = protocol.MCPCwdWorkspace

// MCPBudgetConfig bounds a single agent turn. Every field is "0 means use the
// default" (the migration-free convention RetrievalConfig established), and
// every default is small enough that a runaway loop is caught by the first
// ceiling it reaches rather than by the user's bill.
type MCPBudgetConfig struct {
	MaxIterations      int `json:"max_iterations,omitempty"`
	TurnTimeoutSeconds int `json:"turn_timeout_seconds,omitempty"`
	MaxToolResultBytes int `json:"max_tool_result_bytes,omitempty"`
	MaxTotalToolBytes  int `json:"max_total_tool_bytes,omitempty"`
	MaxAdvertisedTools int `json:"max_advertised_tools,omitempty"`

	// MaxTurnIterations bounds the model calls made by a WHOLE turn, across
	// every phase of an orchestrated pipeline.
	//
	// max_iterations above is PER PHASE, deliberately: a Planner and a Coder
	// have genuinely different needs, and one ceiling for both would be wrong
	// for one of them. But per-phase ceilings multiply -- an N-phase pipeline
	// can make N x max_iterations model calls -- and nothing bounded that
	// product. turn_timeout_seconds bounds the pipeline's wall-clock and is a
	// real backstop, but it does not bound token SPEND, which is the thing a
	// user is surprised by on a bill.
	//
	// Unset resolves to defaultMaxTurnIterations, which is deliberately above
	// the per-phase default: this ceiling exists to stop a runaway pipeline,
	// not to second-guess a single loop. It can never bind more tightly than
	// max_iterations -- see resolvedMaxTurnIterations -- so an unorchestrated
	// turn is unaffected by construction.
	MaxTurnIterations int `json:"max_turn_iterations,omitempty"`

	// MaxTurnTokens bounds what ONE TURN may bill, in tokens: every model call
	// of the turn, prompt and completion, as the provider reports them.
	//
	// THE OTHER CEILINGS COUNT THE WRONG THING FOR COST. max_iterations counts
	// calls and max_total_tool_bytes counts what the tools returned, but a turn
	// is billed for the whole conversation on EVERY call -- the opening, and
	// every earlier tool result again. MEASURED 2026-10-07: one question, 17
	// calls, well inside both ceilings, 376,000 tokens. Tokens are the one unit
	// every provider reports, including the ones that report no price.
	//
	// The turn ends the way every limit ends it: one last call that answers
	// from what was read. Room for that call is kept back, so the ceiling is
	// the most the turn bills and not the most it bills before the last call.
	// Unset is defaultMaxTurnTokens. A long task is not bounded by this: its
	// run has a budget of its own (task).
	MaxTurnTokens int `json:"max_turn_tokens,omitempty"`
	// ProviderPatienceSeconds is how long a turn that has done work waits on a busy provider (patience.go): 0 is 300, -1 off.
	ProviderPatienceSeconds int `json:"provider_patience_seconds,omitempty"`

	// MaxMessageBytes bounds ONE JSON-RPC message read from a Lane B server.
	//
	// The odd one out: every other field here bounds what the daemon SENDS or
	// SPENDS, and this one bounds what it is willing to ALLOCATE on behalf of
	// somebody else's process. It exists because the MCP SDK's stdio transport
	// is a bare json.Decoder with no limit, so without it a server can make the
	// daemon hold as much memory as it feels like -- and tools/list is read
	// before any approval prompt exists, so no consent step stands in front of
	// it. See mcp.DefaultMaxMessageBytes for the measurement.
	//
	// A message over it costs the one call waiting for it, not the server: the
	// message is dropped unread, the call fails with a "too large" result that
	// names this limit, and the connection carries on (mcp/framereader.go).
	MaxMessageBytes int `json:"max_message_bytes,omitempty"`

	// ConnectTimeoutSeconds bounds ONE server's initialize handshake.
	//
	// Not part of turn_timeout_seconds and deliberately named separately,
	// because it is spent BEFORE the turn's clock starts: servers are connected
	// at the top of runAgentTurn and the deadline is created inside
	// runAgentLoop. Connecting in parallel means the worst case is one of these
	// rather than one per server, but it is still time the turn budget does not
	// govern.
	ConnectTimeoutSeconds int `json:"connect_timeout_seconds,omitempty"`

	// Task bounds one run of a LONG TASK (longtask.go): /task, /debug, /fix,
	// /refactor and /hunt. A long task runs as segments of segment_calls model
	// calls each, under these limits instead of the turn's. A pointer so an
	// unset section marshals to nothing, like its neighbours; nil means the
	// defaults.
	Task *MCPTaskBudgetConfig `json:"task,omitempty"`

	// Spend bounds what a SESSION and a DAY may bill, across turns (spend.go).
	// Every limit above is about one turn or one task; before this nothing
	// added turns up, so nothing could stop the twentieth expensive question
	// in a row. A pointer for the same reason as Task; nil means the defaults.
	Spend *MCPSpendConfig `json:"spend,omitempty"`
}

// MCPSpendConfig is the most a session and a day may bill before the daemon
// stops and asks. Tokens are counted for every provider; dollars only where
// the provider reports them, so with a provider that reports none the token
// limits are the ones that hold. Zero means the default.
type MCPSpendConfig struct {
	SessionTokens int     `json:"session_tokens,omitempty"`
	SessionUSD    float64 `json:"session_usd,omitempty"`
	DayTokens     int     `json:"day_tokens,omitempty"`
	DayUSD        float64 `json:"day_usd,omitempty"`
}

// The spend defaults, as decided 2026-10-08: a session stops at 3,000,000
// tokens or $1 and a day at 15,000,000 tokens or $5, whichever comes first,
// with a warning at 80% of either. For scale, MEASURED on the default model:
// an ordinary question is 20,000 to 80,000 tokens and about half a cent a
// call, and one wandering question was 376,000 -- so a session holds forty
// ordinary questions or eight of the worst, and a day five such sessions.
const (
	defaultSpendSessionTokens = 3_000_000
	defaultSpendSessionUSD    = 1.00
	defaultSpendDayTokens     = 15_000_000
	defaultSpendDayUSD        = 5.00

	maxSpendTokens = 2_000_000_000
	maxSpendUSD    = 10_000.00
)

// resolvedSpend is the spend limits in force: the configured value where one
// is set, the default where it is not.
func (b MCPBudgetConfig) resolvedSpend() MCPSpendConfig {
	out := MCPSpendConfig{
		SessionTokens: defaultSpendSessionTokens, SessionUSD: defaultSpendSessionUSD,
		DayTokens: defaultSpendDayTokens, DayUSD: defaultSpendDayUSD,
	}
	if s := b.Spend; s != nil {
		if s.SessionTokens > 0 {
			out.SessionTokens = s.SessionTokens
		}
		if s.SessionUSD > 0 {
			out.SessionUSD = s.SessionUSD
		}
		if s.DayTokens > 0 {
			out.DayTokens = s.DayTokens
		}
		if s.DayUSD > 0 {
			out.DayUSD = s.DayUSD
		}
	}
	return out
}

// MCPTaskBudgetConfig is what one run of a long task may spend. Zero means the
// default; a request may ask for more or less (PromptRequest.TaskBudget), never
// past the ceilings below.
type MCPTaskBudgetConfig struct {
	MaxMinutes   int     `json:"max_minutes,omitempty"`
	MaxUSD       float64 `json:"max_usd,omitempty"`
	MaxCalls     int     `json:"max_calls,omitempty"`
	SegmentCalls int     `json:"segment_calls,omitempty"`
	// ExecSeconds is how long one sandbox_exec command may run in a long task:
	// a real test suite, not the 30 s an ordinary turn allows.
	ExecSeconds int `json:"exec_seconds,omitempty"`
}

// Tool policies. The vocabulary is closed: anything else in a config file is a
// hard error, not a warning, because a policy the daemon cannot read is a
// policy the user believes is in force.
const (
	PolicyDeny  = "deny"
	PolicyAsk   = "ask"
	PolicyAllow = "allow"
)

// Budget defaults and ceilings.
//
// The ceilings are not paranoia about the user; they are what stops a config
// typo (max_iterations: 800) from turning one prompt into a bill. Like
// retrieval's maxTopK, an over-large value is clamped WITH a warning rather
// than honoured silently or rejected outright.
//
// defaultMaxAdvertisedTools is the one number here that came from a
// measurement rather than a judgement, and it has been measured three times.
//
// THE HISTORY MATTERS, because each reading was reasonable when it was made.
// The Phase 0 tool-calling eval (docs/TOOLCALL_RELIABILITY_2026-07-31.md) found
// selection accuracy falling from 100% with one tool on the menu to 85.7% with
// FIVE and had measured nothing wider, so on 2026-08-01 this default moved
// 12 -> 5. The curve was then measured to 12 on deepseek-v4-flash
// (docs/TOOL_MENU_SIZE_2026-08-01.md): 88.6% at 5, 85.7% at 8 and at 12, every
// failure the SAME confusion -- "run the editapply test suite" selecting
// list_directory over run_tests -- and 30/30 at each size without that prompt.
// Flat, so the number went back to 12.
//
// MEASURED PAST 12 ON 2026-10-12, because 12 had become a wall: the shipped
// agent config's own tools took 11 places then, so a server a user added with
// /mcp-server got ONE tool on the menu. Same seven prompts, five trials a size,
// on nvidia/nemotron-3-super-120b-a12b (same doc, "Past 12"):
//
//	menu 12  ->  100%   (35/35)
//	menu 24  ->  94.3%  (33/35)
//	menu 32  ->  91.4%  (32/35)
//
// Every miss is that same one prompt again -- 5/5, 3/5 and 2/5 right -- and the
// other six are 30/30 at every size. So a wider menu cost nothing on a clear
// request and something on a borderline one, at five trials a cell. The owner
// was shown these numbers and chose 24, for thirteen places for added servers.
//
// THAT THIRTEEN NO LONGER HOLDS (measured 2026-10-28,
// docs/MENU_NOTE_FOR_RAV_2026-10-28.md). Built-ins added on 10-14 and 10-15
// mean the daemon's own tools take 16-18 places on an ordinary turn, and more
// in a long task, so added servers get about 6-8, and a second server the
// request does not name may get none. The cap was kept at 24 on 2026-10-28,
// because the eval in that note found no benefit from a larger menu. Whoever
// has added no server sees no wider menu: the built-ins fit either way.
//
// A CUT MENU CARRIES 25 TOOLS. The cap bounds what the registry advertises;
// when it left anything out, find_tools is added on top (agentloop.go), so the
// model can still reach what was cut.
//
// THE OTHER COST is tokens. Every advertised tool's full JSON schema rides on
// every request of every iteration: in that eval 12 tools is 3,649 bytes of tool
// JSON, 24 is 6,976 and 32 is 9,111, which the user pays for on every iteration
// of every turn. Wire bytes are not tokens and that ratio is not measured, so
// this is a direction rather than a magnitude -- which is exactly why the cap
// stays a config knob the user can lower.
//
// Truncation remains reported as a protocol.DegradedToolMenuTruncated rather
// than being indistinguishable from a server that never offered the tool.
const (
	defaultMaxIterations = 8
	// Four phases at the per-phase default would be 32; this sits below that on
	// purpose. A pipeline that has made 24 model calls without finishing is not
	// about to finish, and the user should get what was done rather than pay
	// for the rest of the ceiling.
	defaultMaxTurnIterations  = 24
	maxMaxTurnIterations      = 200
	maxMaxIterations          = 50
	defaultTurnTimeoutSeconds = 600
	maxTurnTimeoutSeconds     = 3600
	defaultMaxToolResultBytes = 32 * 1024
	maxMaxToolResultBytes     = 1024 * 1024
	defaultMaxTotalToolBytes  = 128 * 1024
	maxMaxTotalToolBytes      = 4 * 1024 * 1024
	defaultMaxAdvertisedTools = 24
	maxMaxAdvertisedTools     = 64
	// Well above an honest turn at the shipped agent budget -- sixteen steps
	// that each read something add up to roughly 350,000 -- and well below
	// what the same sixteen steps cost when every one drags a full tool budget
	// behind it (over a million). It is there for the turn that has gone wrong,
	// not to ration one that is working.
	defaultMaxTurnTokens = 600_000
	maxMaxTurnTokens     = 50_000_000

	// The ceiling, not the default: mcp.DefaultMaxMessageBytes owns that, next
	// to the measurement that justifies it. 32 MiB is high enough that no
	// honest server hits it and low enough that reaching it is roughly 400 MB
	// of heap rather than an unbounded amount.
	maxMaxMessageBytes = 32 * 1024 * 1024

	// A handshake ceiling generous enough for a package manager's cold start
	// and short enough that it cannot become an indefinite hang.
	maxConnectTimeoutSeconds = 120

	// A long task's run (mcp.budget.task). The defaults are what one unattended
	// run spends before it stops and reports: half an hour, half a dollar. The
	// ceilings stop a typo or a request from turning one run into a bill.
	defaultTaskMinutes      = 30
	maxTaskMinutes          = 240
	defaultTaskUSD          = 0.50
	maxTaskUSD              = 20.0
	defaultTaskCalls        = 150
	maxTaskCalls            = 1000
	defaultTaskSegmentCalls = 20
	defaultTaskExecSeconds  = 300
	maxTaskExecSeconds      = 900
)

// THE KNOWN KEYS ARE READ OFF THE STRUCTS THE LOADER DECODES INTO (2026-12-01).
//
// They used to be lists typed by hand beside those structs, and the two
// drifted: mcp.web, a server's env_optional and icon, and the budget's
// max_turn_tokens, provider_patience_seconds and spend were all decoded and
// used, and all warned "unknown key". A key now counts as known exactly when
// encoding/json reads it, so a field added to a struct is known the moment it
// exists.
var (
	knownMCPKeys           = jsonKeysOf(MCPConfig{})
	knownMCPBuiltinKeys    = jsonKeysOf(MCPBuiltinConfig{})
	knownMCPServerKeys     = jsonKeysOf(MCPServerConfig{})
	knownMCPBudgetKeys     = jsonKeysOf(MCPBudgetConfig{})
	knownMCPTaskBudgetKeys = jsonKeysOf(MCPTaskBudgetConfig{})
	knownMCPCorrectionKeys = jsonKeysOf(MCPCorrectionConfig{})
)

// jsonKeysOf is every key encoding/json reads at the top level of v's struct
// type: each exported field's json name, or its Go name when it has none, and
// nothing for a field tagged "-". It does not look inside an embedded struct;
// none of the config structs embeds one, and TestTheConfigStructsEmbedNothing
// fails the day one does.
func jsonKeysOf(v any) []string {
	t := reflect.TypeOf(v)
	keys := make([]string, 0, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		keys = append(keys, name)
	}
	return keys
}

// The resolved* accessors apply the "0 means default" convention. All are
// value receivers and safe on a zero Config a test may build directly.
// resolvedMaxTurnIterations returns the whole-turn ceiling, never lower than
// the per-phase one.
//
// The floor is what makes this safe to switch on for everybody: a single
// unorchestrated loop is one "phase", so a turn ceiling below max_iterations
// would silently shorten every existing turn -- a budget knob nobody set
// changing behaviour nobody asked to change. Raising it to the per-phase value
// makes the unorchestrated path provably unaffected.
func (b MCPBudgetConfig) resolvedMaxTurnIterations() int {
	turn := b.MaxTurnIterations
	if turn <= 0 {
		turn = defaultMaxTurnIterations
	}
	if perPhase := b.resolvedMaxIterations(); turn < perPhase {
		return perPhase
	}
	return turn
}

func (b MCPBudgetConfig) resolvedMaxTurnTokens() int {
	if b.MaxTurnTokens <= 0 {
		return defaultMaxTurnTokens
	}
	return b.MaxTurnTokens
}

func (b MCPBudgetConfig) resolvedMaxIterations() int {
	if b.MaxIterations <= 0 {
		return defaultMaxIterations
	}
	return b.MaxIterations
}

func (b MCPBudgetConfig) resolvedTurnTimeout() time.Duration {
	s := b.TurnTimeoutSeconds
	if s <= 0 {
		s = defaultTurnTimeoutSeconds
	}
	return time.Duration(s) * time.Second
}

func (b MCPBudgetConfig) resolvedMaxToolResultBytes() int {
	if b.MaxToolResultBytes <= 0 {
		return defaultMaxToolResultBytes
	}
	return b.MaxToolResultBytes
}

func (b MCPBudgetConfig) resolvedMaxTotalToolBytes() int {
	if b.MaxTotalToolBytes <= 0 {
		return defaultMaxTotalToolBytes
	}
	return b.MaxTotalToolBytes
}

func (b MCPBudgetConfig) resolvedMaxAdvertisedTools() int {
	if b.MaxAdvertisedTools <= 0 {
		return defaultMaxAdvertisedTools
	}
	return b.MaxAdvertisedTools
}

// defaultTaskMaxAdvertisedTools is a long task's menu cap when the user set
// none. It was 16 while the ordinary default was 12: a long task's own tools
// -- the plan, findings, the gate, grep, history -- would otherwise have pushed
// the edit and test tools off a menu of 12. Since 2026-10-12 the ordinary
// default is 24 and holds them all, so a long task takes the same number: a
// server the user added must not lose its places because the turn is a long
// one. Its tool list is billed at the provider's cache price after one call.
const defaultTaskMaxAdvertisedTools = defaultMaxAdvertisedTools

// resolvedMaxAdvertisedToolsFor is the cap for a turn in mode: the user's own
// setting whenever they made one, then the mode's default.
func (b MCPBudgetConfig) resolvedMaxAdvertisedToolsFor(mode string) int {
	if b.MaxAdvertisedTools <= 0 && isLongTaskMode(mode) {
		return defaultTaskMaxAdvertisedTools
	}
	return b.resolvedMaxAdvertisedTools()
}

// resolvedMaxMessageBytes returns 0 for "unset", which mcp.Connect reads as
// mcp.DefaultMaxMessageBytes. Deliberately NOT resolved to the default here:
// the number belongs next to the measurement that justifies it, in the package
// that owns the transport, not in the config loader.
func (b MCPBudgetConfig) resolvedMaxMessageBytes() int { return b.MaxMessageBytes }

// resolvedConnectTimeout returns 0 for "unset", which mcp.Connect reads as
// mcp.DefaultConnectTimeout -- same division of labour as
// resolvedMaxMessageBytes.
func (b MCPBudgetConfig) resolvedConnectTimeout() time.Duration {
	if b.ConnectTimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(b.ConnectTimeoutSeconds) * time.Second
}

// policyForTool returns the configured policy for one tool, defaulting to
// PolicyAsk. Shared by both lanes so the "unlisted means ask" rule has exactly
// one implementation -- two copies is how the lanes drift apart.
func policyForTool(tools map[string]string, name string) string {
	if p, ok := tools[name]; ok {
		return p
	}
	return PolicyAsk
}

func (b MCPBuiltinConfig) policyFor(tool string) string { return policyForTool(b.Tools, tool) }
func (s MCPServerConfig) policyFor(tool string) string  { return policyForTool(s.Tools, tool) }

// Lane and Confined are constants per lane rather than fields, which is the
// whole point of the config reshape: they cannot be set, so they cannot be set
// wrong. These values reach the user on ToolApprovalRequest, so they must never
// be optimistic.
func (MCPBuiltinConfig) Lane() string   { return protocol.LaneFirstParty }
func (MCPBuiltinConfig) Confined() bool { return true }
func (MCPServerConfig) Lane() string    { return protocol.LaneThirdParty }
func (MCPServerConfig) Confined() bool  { return false }

// validateMCP is called from Config.Validate. It returns a hard error for
// anything the daemon cannot honour unambiguously, because the failure mode of
// a misread policy is running a program the user meant to forbid.
//
// The error/warning split follows the file's existing rule: a config that
// cannot be honoured AT ALL is an error, one that is usable but imperfectly
// understood is a warning. A policy value of "allowe" is the first kind --
// there is no safe reading of it.
func (c *Config) validateMCP() error {
	m := c.MCP

	if m.KeepIdleMinutes < 0 || m.KeepIdleMinutes > maxKeepIdleMinutes {
		return fmt.Errorf("mcp.keep_idle_minutes is %d; it is 1 to %d, or left out for %d",
			m.KeepIdleMinutes, maxKeepIdleMinutes, defaultKeepIdleMinutes)
	}

	if err := validateToolPolicies("mcp.builtin", m.Builtin.Tools); err != nil {
		return err
	}
	if err := validateExtraPrograms(m.Builtin.ExtraPrograms); err != nil {
		return err
	}

	if !m.Enabled {
		// Nothing spawns and no tool can run, so an unusable server block
		// cannot hurt anyone yet. It is still worth saying, since the user will
		// flip enabled at some point and should not discover it then.
		for _, name := range sortedServerNames(m.Servers) {
			if err := validateServerBlock(m.Servers[name]); err != nil {
				c.warnf("mcp.servers.%s is not usable (agent mode is off, so nothing is running it yet): %v", name, err)
			}
		}
		return nil
	}

	if len(m.Servers) == 0 && m.Builtin.Disabled {
		c.warnf("mcp.enabled is true but the built-in tools are disabled and no servers are configured; " +
			"agent mode has no tools to offer and will behave like an ordinary turn")
	}

	for _, name := range sortedServerNames(m.Servers) {
		srv := m.Servers[name]
		if srv.Disabled {
			continue
		}
		if err := validateServerBlock(srv); err != nil {
			return fmt.Errorf("mcp.servers.%s: %w", name, err)
		}
		if err := validateToolPolicies("mcp.servers."+name, srv.Tools); err != nil {
			return err
		}
		if !srv.AcknowledgedUnconfined {
			return fmt.Errorf("mcp.servers.%s is an external MCP server, which this product cannot confine: "+
				"it is a subprocess with your full privileges, and the five-gate pipeline constrains only this "+
				"daemon's own writer. Set \"acknowledged_unconfined\": true on that server to run it anyway. "+
				"(The built-in tools under mcp.builtin need no such acknowledgement -- they are this daemon's own "+
				"code and cannot escape it.)", name)
		}
	}
	return nil
}

func validateServerBlock(s MCPServerConfig) error {
	if s.remote() {
		return validateRemoteBlock(s)
	}
	if t := strings.ToLower(strings.TrimSpace(s.Type)); t != "" && t != "stdio" {
		return fmt.Errorf("has \"type\": %q but no \"url\"; a remote server needs its URL", s.Type)
	}
	if strings.TrimSpace(s.Command) == "" {
		return fmt.Errorf("has no \"command\" to run")
	}
	for _, env := range s.Env {
		if strings.Contains(env, "=") {
			return fmt.Errorf("env entry %q looks like a NAME=VALUE pair; this list takes variable NAMES to "+
				"pass through from the daemon's environment, so that secrets stay out of your config file", env)
		}
	}
	for _, opt := range s.EnvOptional {
		if !slices.Contains(s.Env, opt) {
			return fmt.Errorf("env_optional names %q, which env does not list; an optional variable is one of "+
				"the server's own", truncateForClient(opt, 40))
		}
	}
	if s.Cwd != "" && s.Cwd != ServerCwdWorkspace {
		return fmt.Errorf("has \"cwd\": %q; the only value is %q (start in the project), and leaving it out "+
			"starts the server in a private folder of its own", s.Cwd, ServerCwdWorkspace)
	}
	if s.ConnectTimeoutSeconds < 0 || s.ConnectTimeoutSeconds > maxConnectTimeoutSeconds {
		return fmt.Errorf("has connect_timeout_seconds %d; it is 1 to %d", s.ConnectTimeoutSeconds, maxConnectTimeoutSeconds)
	}
	return validateTemplates(s)
}

func validateToolPolicies(where string, tools map[string]string) error {
	for _, tool := range sortedToolNames(tools) {
		switch tools[tool] {
		case PolicyDeny, PolicyAsk, PolicyAllow:
		default:
			return fmt.Errorf("%s: tool %q has policy %q, which is not one of %q, %q or %q -- "+
				"an unreadable policy is not treated as a default, because you would believe it was in force",
				where, tool, tools[tool], PolicyDeny, PolicyAsk, PolicyAllow)
		}
	}
	return nil
}

// clampMCPRanges bounds explicitly-set budget values, warning for each change.
// A zero is left alone: it means "use the default" and is resolved by the
// resolved* accessors, not here.
func (c *Config) clampMCPRanges() {
	if m := c.MCP.Correction.Mode; m != "" && m != c.MCP.Correction.resolvedMode() {
		c.warnf("mcp.correction.mode %q is not one of off, shadow, on; using %q", m, correctionShadow)
	}
	if a := c.MCP.Correction.Attempts; a != 0 && a != c.MCP.Correction.resolvedAttempts() {
		c.warnf("mcp.correction.attempts %d is outside %d-%d; using %d", a, minCorrectionAttempts, maxCorrectionAttempts,
			c.MCP.Correction.resolvedAttempts())
	}
	b := &c.MCP.Budget
	clamp := func(field string, v *int, max int) {
		if *v < 0 {
			c.warnf("mcp.budget.%s %d is negative; using the default", field, *v)
			*v = 0
		} else if *v > max {
			c.warnf("mcp.budget.%s %d exceeds the maximum %d; clamped to %d", field, *v, max, max)
			*v = max
		}
	}
	clamp("max_iterations", &b.MaxIterations, maxMaxIterations)
	clamp("turn_timeout_seconds", &b.TurnTimeoutSeconds, maxTurnTimeoutSeconds)
	clamp("max_tool_result_bytes", &b.MaxToolResultBytes, maxMaxToolResultBytes)
	clamp("max_total_tool_bytes", &b.MaxTotalToolBytes, maxMaxTotalToolBytes)
	clamp("max_advertised_tools", &b.MaxAdvertisedTools, maxMaxAdvertisedTools)
	clamp("max_turn_iterations", &b.MaxTurnIterations, maxMaxTurnIterations)
	clamp("max_turn_tokens", &b.MaxTurnTokens, maxMaxTurnTokens)
	clamp("max_message_bytes", &b.MaxMessageBytes, maxMaxMessageBytes)
	clamp("connect_timeout_seconds", &b.ConnectTimeoutSeconds, maxConnectTimeoutSeconds)
	if t := b.Task; t != nil {
		clamp("task.max_minutes", &t.MaxMinutes, maxTaskMinutes)
		clamp("task.max_calls", &t.MaxCalls, maxTaskCalls)
		clamp("task.segment_calls", &t.SegmentCalls, maxMaxIterations)
		clamp("task.exec_seconds", &t.ExecSeconds, maxTaskExecSeconds)
		if usd := t.MaxUSD; usd < 0 {
			c.warnf("mcp.budget.task.max_usd %.2f is negative; using the default", usd)
			t.MaxUSD = 0
		} else if usd > maxTaskUSD {
			c.warnf("mcp.budget.task.max_usd %.2f exceeds the maximum %.2f; clamped to %.2f", usd, maxTaskUSD, maxTaskUSD)
			t.MaxUSD = maxTaskUSD
		}
	}

	if sp := b.Spend; sp != nil {
		clamp("spend.session_tokens", &sp.SessionTokens, maxSpendTokens)
		clamp("spend.day_tokens", &sp.DayTokens, maxSpendTokens)
		clampUSD := func(field string, v *float64) {
			if *v < 0 {
				c.warnf("mcp.budget.spend.%s %.2f is negative; using the default", field, *v)
				*v = 0
			} else if *v > maxSpendUSD {
				c.warnf("mcp.budget.spend.%s %.2f exceeds the maximum %.2f; clamped to %.2f", field, *v, maxSpendUSD, maxSpendUSD)
				*v = maxSpendUSD
			}
		}
		clampUSD("session_usd", &sp.SessionUSD)
		clampUSD("day_usd", &sp.DayUSD)
		// A day that holds less than one session is a day limit that the
		// session limit can never reach: said, not corrected, because which
		// number is the mistake is the user's to say.
		if r := b.resolvedSpend(); r.DayTokens < r.SessionTokens || r.DayUSD < r.SessionUSD {
			c.warnf("mcp.budget.spend: the day's limit (%d tokens, $%.2f) is below the session's (%d tokens, $%.2f), "+
				"so the day's is the one that will stop a session", r.DayTokens, r.DayUSD, r.SessionTokens, r.SessionUSD)
		}
	}

	// A per-result cap above the whole-turn cap is not wrong so much as
	// meaningless -- the turn cap would always bite first -- and it usually
	// means the two were set without reading each other.
	if b.MaxToolResultBytes > 0 && b.MaxTotalToolBytes > 0 && b.MaxToolResultBytes > b.MaxTotalToolBytes {
		c.warnf("mcp.budget.max_tool_result_bytes (%d) is larger than max_total_tool_bytes (%d), so the per-result cap can never apply",
			b.MaxToolResultBytes, b.MaxTotalToolBytes)
	}

	// A message limit below the per-result cap means the transport refuses the
	// server before the result cap ever gets to trim it: results that the user
	// explicitly sized for would arrive as a dead server instead. Warned rather
	// than corrected, because which of the two numbers is the mistake is the
	// user's call, not ours.
	if b.MaxMessageBytes > 0 && b.MaxToolResultBytes > 0 && b.MaxMessageBytes < b.MaxToolResultBytes {
		c.warnf("mcp.budget.max_message_bytes (%d) is smaller than max_tool_result_bytes (%d), so a "+
			"result that size is refused as an over-long message rather than truncated",
			b.MaxMessageBytes, b.MaxToolResultBytes)
	}
}

// warnMCPPolicySurface reports configuration that is legal but worth seeing,
// because these are the lines that decide whether a human is asked before a
// program runs. Warnings, not errors: the user is allowed to make this choice
// -- they are not allowed to make it without it being visible.
func (c *Config) warnMCPPolicySurface() {
	if !c.MCP.Enabled {
		return
	}

	// Lane A always-allowed tools are worth one line, but not the alarm Lane B
	// gets: these are confined, non-mutating, and ours.
	//
	// EXCEPT THE ONES THAT ARE NOT, and this line was caught telling that lie
	// out loud. The first live run of the web tools printed, verbatim:
	//
	//	7 built-in tool(s) will run WITHOUT asking you: ... web_fetch,
	//	web_search (these are confined and do not write to your files)
	//
	// Both halves of that parenthesis are true of a search -- it is confined in
	// the sense the sentence means, and it writes nothing -- and together they
	// tell a user who set web_search to "allow" that they have authorised
	// something local. They have authorised unattended requests to the open
	// internet. So the network tools get their own line, with the fact the
	// other line cannot carry.
	//
	// AND THEN IT HAPPENED AGAIN, one class over, because the split was by NAME
	// (isWebToolName) rather than by what a tool does. Everything not named
	// web_search or web_fetch landed in the "confined and do not write to your
	// files" line -- including the three tools that start a language server
	// (register item 32) and sandbox_exec, which runs build commands with the
	// user's full privileges when no sandbox is installed. So the split is now
	// by capability class (builtinToolClass), and a table that could drift from
	// the tools is checked against them (TestBuiltinClassTableMatchesTheTools).
	if !c.MCP.Builtin.Disabled {
		byClass := map[builtinClass][]string{}
		for _, name := range allowedTools(c.MCP.Builtin.Tools) {
			class := builtinToolClass(name)
			byClass[class] = append(byClass[class], name)
		}
		local, network := byClass[classConfined], byClass[classNetwork]
		if len(local) > 0 {
			c.warnf("mcp.builtin: %d built-in tool(s) will run WITHOUT asking you: %s (these are confined and do not write to your files)",
				len(local), strings.Join(local, ", "))
		}
		if len(network) > 0 {
			// WHAT "ALLOW" COVERS, said where the choice is made: every call,
			// again, since the owner removed the asks of 2026-10-07 on
			// 2026-11-21 (webegress.go). So the warning says plainly that a
			// call made after reading can carry what was read.
			c.warnf("mcp.builtin: %d built-in tool(s) will REACH THE INTERNET without asking you: %s. "+
				"Searches and page fetches go out as the model writes them, including after it has read "+
				"your files or a web page, so they can carry what it read. Secret-shaped values are "+
				"stripped or refused on the way out and returned pages are treated as untrusted data, "+
				"but nothing here can vouch for the far end — set these to %q to see every one",
				len(network), strings.Join(network, ", "), PolicyAsk)
		}
		if launches := byClass[classLaunches]; len(launches) > 0 {
			c.warnf("mcp.builtin: %d built-in tool(s) will run without a per-call prompt: %s. "+
				"Each can start a language server from your PATH (%s) that reads this project's configuration "+
				"— and starting one always asks you first, whatever this setting says",
				len(launches), strings.Join(launches, ", "), strings.Join(languageServerNames(), ", "))
		}
		if executes := byClass[classExecutes]; len(executes) > 0 {
			c.warnf("mcp.builtin: %d built-in tool(s) will RUN COMMANDS without asking you: %s. "+
				"A build or test command runs whatever this project's build files say, confined by bwrap or docker "+
				"only when one is installed and otherwise with your full privileges — set these to %q to see each command first",
				len(executes), strings.Join(executes, ", "), PolicyAsk)
		}
		if changes := byClass[classChangesFiles]; len(changes) > 0 {
			c.warnf("mcp.builtin: %s set to %q, but each changes your real files when it runs, so it asks you "+
				"every time whatever this setting says", strings.Join(changes, ", "), PolicyAllow)
		}
		if unknown := byClass[classUnknown]; len(unknown) > 0 {
			c.warnf("mcp.builtin: %s set to %q, but no built-in tool has that name, so the setting does nothing",
				strings.Join(unknown, ", "), PolicyAllow)
		}
	}

	for _, name := range sortedServerNames(c.MCP.Servers) {
		srv := c.MCP.Servers[name]
		if srv.Disabled {
			continue
		}
		allowed := allowedTools(srv.Tools)
		if len(allowed) > 0 {
			c.warnf("mcp.servers.%s: %d tool(s) are set to %q and will run WITHOUT asking you: %s. "+
				"That server is unconfined, so those calls are neither gated by a human nor constrained by the edit pipeline",
				name, len(allowed), PolicyAllow, strings.Join(allowed, ", "))
		}
		if len(srv.Env) > 0 {
			c.warnf("mcp.servers.%s inherits %d environment variable(s) from the daemon: %s",
				name, len(srv.Env), strings.Join(srv.Env, ", "))
		}
	}
}

// builtinClass is what a built-in tool can do beyond this daemon's own code --
// the one fact the startup warning must get right about a tool it is telling
// the user will run unattended.
type builtinClass int

const (
	classUnknown      builtinClass = iota // not the name of any built-in
	classConfined                         // our code, behind the same gates as everything else
	classNetwork                          // sends data to a third party over the internet
	classLaunches                         // can start a language server (register item 32)
	classExecutes                         // runs commands the project's build files define
	classChangesFiles                     // deletes, moves or restores the user's real files (fileops.go)
)

// builtinToolClasses names every built-in the daemon can register.
//
// A TABLE, SO IT IS CHECKED. This runs at config load, before any Server
// exists, and builtinTools() cannot be called here: it resolves sandbox_exec's
// confinement from the host as it builds the list. So the classes are written
// out -- and TestBuiltinClassTableMatchesTheTools builds a real Server, derives
// every tool's class from the flags builtinTools() actually declares, and fails
// on a disagreement, a missing tool or a name no tool has. A new built-in that
// is not added here fails that test before it can be misdescribed.
var builtinToolClasses = map[string]builtinClass{
	"read_file":                 classConfined,
	"list_directory":            classConfined,
	"search_code":               classConfined,
	"repo_map":                  classConfined,
	"propose_edit":              classConfined,
	"query_compiler_definition": classLaunches,
	"query_compiler_references": classLaunches,
	"propose_ast_edit":          classLaunches,
	"sandbox_exec":              classExecutes,
	"web_search":                classNetwork,
	"web_fetch":                 classNetwork,
	// Registered only while a GitHub token and this project's repository are
	// set (githubtools.go). It reads GitHub's API and carries nothing the
	// model wrote but numbers and a label.
	"github": classNetwork,
	// Registered only in /spec check and build turns (mcpbuiltin.go), which is
	// how they were left out: they record a verdict and a task list.
	"record_criterion": classConfined,
	"update_tasks":     classConfined,
	// Registered only in the long-task modes (longtask.go): the task's own
	// record of a finding, and its finish gate.
	"record_finding": classConfined,
	"finish_task":    classConfined,
	"grep":           classConfined,
	// Names files the way grep reads them: same gate, same skipped folders (findfiles.go).
	"find_files": classConfined,
	// It starts git against config the repository supplies (githistory.go).
	"git_history": classLaunches,
	// It changes the working copy, never the project (checkpoint.go).
	"checkpoint": classConfined,
	// It starts the language server, as propose_ast_edit does (rename.go).
	"rename_symbol": classLaunches,
	// It runs a read-only sub-search; each tool call inside it is asked about
	// on its own (investigate.go).
	"investigate": classConfined,
	// They change real files when allowed, so they always ask (fileops.go).
	"delete_path":     classChangesFiles,
	"move_path":       classChangesFiles,
	"restore_deleted": classChangesFiles,
	// A real terminal command: unconfined, and it always asks (runcommand.go).
	"run_command": classExecutes,
	// Reads a skill the user or the project wrote, inside its folder (skills.go).
	"read_skill":       classConfined,
	"run_skill_script": classExecutes,
	// Reads this project's saved task ledgers, in this process (recall.go).
	"recall": classConfined,
}

// builtinToolClass classifies a configured built-in name. An unknown name is
// classUnknown, never classConfined: a misspelled "allow" used to be reported
// as a confined tool that would run without asking, which described a tool
// that does not exist.
func builtinToolClass(name string) builtinClass {
	return builtinToolClasses[name]
}

// languageServerNames lists the programs a classLaunches tool can start,
// derived from the language table and serverCommand -- the same two things the
// bridge uses to choose one -- so the warning cannot name a different set.
func languageServerNames() []string {
	var names []string
	seen := map[string]bool{}
	for _, lang := range editapply.KnownLanguages() {
		if cmd, err := serverCommand(lang); err == nil && !seen[cmd] {
			seen[cmd] = true
			names = append(names, cmd)
		}
	}
	return names
}

func allowedTools(tools map[string]string) []string {
	var allowed []string
	for _, tool := range sortedToolNames(tools) {
		if tools[tool] == PolicyAllow {
			allowed = append(allowed, tool)
		}
	}
	return allowed
}

// sortedServerNames and sortedToolNames give every loop over these maps a
// stable order, so warnings and `mcp list` output do not reshuffle between runs
// (Go map iteration order is randomised).
func sortedServerNames(m map[string]MCPServerConfig) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func sortedToolNames(m map[string]string) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// validateRemoteBlock is validateServerBlock for a server reached at a URL.
func validateRemoteBlock(s MCPServerConfig) error {
	if strings.TrimSpace(s.Command) != "" || len(s.Args) > 0 {
		return fmt.Errorf("has both a \"url\" and a \"command\"; a server is one or the other")
	}
	switch strings.ToLower(strings.TrimSpace(s.Type)) {
	case "http", "sse", "streamable-http":
	case "":
		return fmt.Errorf("has a \"url\" but no \"type\"; add \"type\": \"http\" (or \"sse\" for an older server)")
	default:
		return fmt.Errorf("has \"type\": %q; a remote server is \"http\" or \"sse\"", s.Type)
	}
	if _, err := mcp.ValidateRemoteURL(s.URL); err != nil {
		return fmt.Errorf("its url %v", err)
	}
	if strings.Contains(s.URL, "${") {
		return fmt.Errorf("its url holds a ${VAR}; put a key in a header instead, where it is kept as a key")
	}
	if len(s.Env) > 0 || len(s.EnvMap) > 0 || s.Cwd != "" {
		return fmt.Errorf("is remote, so it has no environment or folder; give a key as a header")
	}
	for _, name := range sortedStringKeys(s.Headers) {
		if err := mcp.ValidateHeader(name, s.Headers[name]); err != nil {
			return err
		}
		for _, v := range templateVars(s.Headers[name]) {
			if mcp.IsForbiddenEnvName(v) {
				return fmt.Errorf("${%s} names one of this product's own inference credentials, which is never "+
					"sent to an MCP server", v)
			}
		}
	}
	if s.ConnectTimeoutSeconds < 0 || s.ConnectTimeoutSeconds > maxConnectTimeoutSeconds {
		return fmt.Errorf("has connect_timeout_seconds %d; it is 1 to %d", s.ConnectTimeoutSeconds, maxConnectTimeoutSeconds)
	}
	return nil
}
