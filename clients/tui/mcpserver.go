package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"mochiii/protocol"
)

// /mcp-server -- what tools the daemon offers, and the user's own MCP servers.
//
// THE DAEMON IS ASKED; NOTHING IS RUN HERE (FOUND 2026-10-11). This command used
// to start a second copy of the daemon binary and print what THAT said. The copy
// loaded a config for itself, which under run-tui.sh was not the one the running
// daemon had been given, so a daemon with its tools on was reported as "Agent
// mode is OFF". It also meant a slash command executed a program found on disk,
// which had to be defended twice against a repository shipping its own (see the
// history in slash_hostileworkspace_test.go). Both problems end the same way:
// the one process that knows the answer is asked for it over its socket.
//
// ADDING A SERVER IS TWO STEPS. The first request carries no acknowledgement, so
// the daemon stores nothing and answers with what the server would be able to
// do; the user types the server's name, and only that sends the request that
// adds it. A program that runs with the user's full privileges is not added by
// one keystroke.

// lastAuthID is the sign-in this client is waiting on, for a pasted address
// to finish (/mcp-server sign-in <address>). One at a time, as the user signs in.
var lastAuthID string

// errDaemonPredatesMCP is a daemon started before it could answer this.
var errDaemonPredatesMCP = errors.New("the running daemon is older than this client and cannot answer /mcp-server -- " +
	"restart it: ./run-tui.sh --stop && ./run-tui.sh")

// mcpResultMsg carries the daemon's answer back into Update, with the request
// it answers: an add that needs acknowledging is sent again from it.
type mcpResultMsg struct {
	req  protocol.MCPRequest
	resp protocol.MCPResponse
	err  error
}

// mcpServerUsage is what the command says when it cannot read what was typed.
const mcpServerUsage = "/mcp-server                                   the tools this daemon offers, and its MCP servers\n" +
	"/mcp-server add <name> [--env NAME] [--in-project] <command> [args…]   add an MCP server of your own\n" +
	"/mcp-server add <name> --transport http [--header Authorization] <url>   add a remote one\n" +
	"/mcp-server remove <name>                     remove one you added\n" +
	"/mcp-server disable <name>                    pause one you added, keeping it for later\n" +
	"/mcp-server enable <name>                     resume a paused one\n" +
	"/mcp-server keep <name> [off]                 keep one you added running between messages of this chat\n" +
	"/mcp-server check [<name>] [--timeout N]      start it now and say whether it works\n" +
	"/mcp-server get <name>                        everything about one server\n" +
	"/mcp-server key <name> <VARIABLE>             give it a key; you type the value next, hidden\n" +
	"/mcp-server header <name> <Header>            a remote server's header value, typed hidden\n" +
	"/mcp-server sign-in <name>                    sign in to a remote server in your browser\n" +
	"/mcp-server sign-out <name>                   forget that sign-in\n" +
	"/mcp-server approve <name> | reject <name>     a server this project's .mcp.json proposes\n\n" +
	"Example: /mcp-server add files npx -y @modelcontextprotocol/server-filesystem /home/me/notes\n\n" +
	"--env takes the NAME of a variable the server reads. Give its value with /mcp-server key, which hides what you " +
	"type; never type a secret on the command itself: it is stored and shown.\n" +
	"A server starts in a private folder of its own; --in-project starts it inside the project instead."

// sendMCP hands the daemon an MCPRequest and returns its answer.
func sendMCP(clientName string, req protocol.MCPRequest) (protocol.MCPResponse, error) {
	sess, err := connectToDaemon(clientName)
	if err != nil {
		return protocol.MCPResponse{}, err
	}
	defer func() { _ = sess.Close() }()
	if !hasFeature(sess.handshake, protocol.FeatureMCPAdmin) {
		return protocol.MCPResponse{}, errDaemonPredatesMCP
	}

	req.ProtocolVersion = protocol.ProtocolVersion
	req.MCP = true
	if err := sess.enc.Encode(req); err != nil {
		return protocol.MCPResponse{}, fmt.Errorf("sending the request: %w", err)
	}
	var resp protocol.MCPResponse
	if err := sess.dec.Decode(&resp); err != nil {
		return protocol.MCPResponse{}, fmt.Errorf("reading the answer: %w", err)
	}
	return resp, nil
}

// submitMCP performs the round trip off the UI thread. A list starts the
// configured servers to ask them their tools, and an add starts the new one
// once: either can take seconds, and a synchronous call froze the client.
func submitMCP(clientName string, req protocol.MCPRequest) tea.Cmd {
	return func() tea.Msg {
		resp, err := sendMCP(clientName, req)
		return mcpResultMsg{req: req, resp: resp, err: err}
	}
}

// splitCommandLine cuts a line into words the way a shell user expects: on
// spaces, with "double" and 'single' quotes keeping a path with spaces whole.
// There is no escaping and no expansion -- nothing here is run by a shell.
func splitCommandLine(s string) ([]string, error) {
	var (
		words   []string
		current strings.Builder
		quote   rune
		inWord  bool
	)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				current.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, inWord = r, true
		case r == ' ' || r == '\t':
			if inWord {
				words = append(words, current.String())
				current.Reset()
				inWord = false
			}
		default:
			current.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("a %c quote is never closed", quote)
	}
	if inWord {
		words = append(words, current.String())
	}
	return words, nil
}

// looksLikeAssignment reports whether a word is NAME=VALUE in the shape a shell
// puts in front of a command.
func looksLikeAssignment(word string) bool {
	name, _, found := strings.Cut(word, "=")
	if !found || name == "" {
		return false
	}
	for i, r := range name {
		letter := r == '_' || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// errMCPSecret is the refusal for a value typed where only a name belongs. It
// never repeats what was typed.
var errMCPSecret = errors.New("that puts a VALUE on the command line, where it would be stored and shown. " +
	"Nothing was sent. Give the variable's NAME with --env NAME, and set its value in the daemon's " +
	"environment (export it, or put it in .env) before starting Mochiii")

// parseMCPAdd reads what follows "/mcp-server add": a name, any --env NAME
// and --in-project flags, then the command and its arguments.
func parseMCPAdd(words []string) (protocol.MCPRequest, error) {
	if len(words) == 0 {
		return protocol.MCPRequest{}, errors.New("add needs a name for the server and the command that runs it")
	}
	req := protocol.MCPRequest{Action: protocol.MCPActionAdd, Name: words[0]}
	rest := words[1:]
	for len(rest) > 0 {
		word := rest[0]
		switch {
		case word == "--":
			rest = rest[1:]
		case word == "--in-project":
			req.Cwd = protocol.MCPCwdWorkspace
			rest = rest[1:]
			continue
		case word == "--env":
			if len(rest) < 2 {
				return protocol.MCPRequest{}, errors.New("--env needs the name of a variable after it")
			}
			if strings.Contains(rest[1], "=") {
				return protocol.MCPRequest{}, errMCPSecret
			}
			req.Env = append(req.Env, rest[1])
			rest = rest[2:]
			continue
		case strings.HasPrefix(word, "--env="):
			name := strings.TrimPrefix(word, "--env=")
			if name == "" || strings.Contains(name, "=") {
				return protocol.MCPRequest{}, errMCPSecret
			}
			req.Env = append(req.Env, name)
			rest = rest[1:]
			continue
		case word == "--transport":
			if len(rest) < 2 || (rest[1] != "http" && rest[1] != "sse") {
				return protocol.MCPRequest{}, errors.New("--transport takes http or sse")
			}
			req.Transport = rest[1]
			rest = rest[2:]
			continue
		case word == "--header":
			// A header here is a NAME, or "Name: ${VAR}": its value is typed
			// hidden with /mcp-server key, never on this line, which is shown
			// and recalled.
			if len(rest) < 2 {
				return protocol.MCPRequest{}, errors.New("--header needs a header's name after it")
			}
			name, value, hasValue := strings.Cut(rest[1], ":")
			value = strings.TrimSpace(value)
			if hasValue && value != "" && !strings.Contains(value, "${") {
				return protocol.MCPRequest{}, errMCPSecret
			}
			if req.Headers == nil {
				req.Headers = map[string]string{}
			}
			req.Headers[strings.TrimSpace(name)] = value
			rest = rest[2:]
			continue
		}
		break
	}
	if req.Transport != "" {
		if len(rest) != 1 || len(req.Env) > 0 || req.Cwd != "" {
			return protocol.MCPRequest{}, errors.New("a remote server takes its URL, --transport and --header only")
		}
		req.URL = rest[0]
		return req, nil
	}
	if len(req.Headers) > 0 {
		return protocol.MCPRequest{}, errors.New("--header is for a remote server (--transport http <url>)")
	}
	if len(rest) == 0 {
		return protocol.MCPRequest{}, errors.New("add needs the command that runs the server, after its name")
	}
	// TOKEN=abc npx ... is how a shell is told to set a variable for one
	// command. It is not a command, and the value in it is exactly what must
	// not be stored.
	if looksLikeAssignment(rest[0]) {
		return protocol.MCPRequest{}, errMCPSecret
	}
	req.Command, req.Args = rest[0], rest[1:]
	// --api-key VALUE, NAME=value: the daemon refuses these too, but refusing
	// here means the line is not sent and not kept in the up-arrow recall
	// (mcpAddIsRefused). The rule is shared (protocol.FindArgKeys).
	if keys := protocol.FindArgKeys(req.Args); len(keys) > 0 {
		return protocol.MCPRequest{}, errors.New(protocol.ArgKeyRefusal(req.Name, keys[0]) + ". Nothing was sent")
	}
	return req, nil
}

// mcpAddIsRefused reports whether raw is a "/mcp-server add" this client will
// not send -- which is every one that could be carrying a secret. Such a line
// is kept out of the up-arrow recall, like a key typed after /connect.
func mcpAddIsRefused(raw string) bool {
	rest, ok := strings.CutPrefix(raw, "/mcp-server")
	if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
		return false
	}
	words, err := splitCommandLine(rest)
	if err != nil {
		return true
	}
	if len(words) == 0 || words[0] != "add" {
		return false
	}
	_, err = parseMCPAdd(words[1:])
	return err != nil
}

// handleMCPServerCommand is /mcp-server and its subcommands.
func (m chatModel) handleMCPServerCommand(args string) (tea.Model, tea.Cmd) {
	say := func(text string) {
		m.appendTurn(turn{role: roleAssistant, local: true, verbatim: true, text: text})
		m.resizeViewport()
		m.refreshViewport()
	}
	words, err := splitCommandLine(args)
	if err != nil {
		say("mcp-server: " + err.Error() + "\n\n" + mcpServerUsage)
		return m, nil
	}
	if len(words) == 0 || (len(words) == 1 && words[0] == "list") {
		say("asking the daemon which tools it offers…")
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionList})
	}
	switch words[0] {
	case "add":
		req, err := parseMCPAdd(words[1:])
		if err != nil {
			say("mcp-server: " + err.Error() + ".\n\n" + mcpServerUsage)
			return m, nil
		}
		// No acknowledgement yet: the daemon stores nothing and answers with
		// what this server would be able to do (handleMCPResult asks for the name).
		return m.submitMCPAdd(req)
	case "remove", "rm":
		if len(words) != 2 {
			say("mcp-server: remove takes the name of one server.\n\n" + mcpServerUsage)
			return m, nil
		}
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionRemove, Name: words[1]})
	case protocol.MCPActionEnable, protocol.MCPActionDisable:
		// Neither asks for the name to be typed: the program does not change,
		// and it was agreed to when the server was added (mcpSetDisabled).
		if len(words) != 2 {
			say("mcp-server: " + words[0] + " takes the name of one server.\n\n" + mcpServerUsage)
			return m, nil
		}
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: words[0], Name: words[1]})
	case protocol.MCPActionKeep:
		// /mcp-server keep <name> [off]: running between messages, or fresh each
		// request again (daemon mcpkeep.go).
		switch {
		case len(words) == 2:
			return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionKeep, Name: words[1]})
		case len(words) == 3 && words[2] == "off":
			return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionKeepOff, Name: words[1]})
		}
		say("mcp-server: keep takes the name of one server you added, and off to stop keeping it.\n\n" + mcpServerUsage)
		return m, nil
	case protocol.MCPActionGet:
		if len(words) != 2 {
			say("mcp-server: get takes the name of one server.\n\n" + mcpServerUsage)
			return m, nil
		}
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionGet, Name: words[1]})
	case protocol.MCPActionCheck:
		req := protocol.MCPRequest{Action: protocol.MCPActionCheck}
		for i := 1; i < len(words); i++ {
			switch {
			case words[i] == "--timeout" && i+1 < len(words):
				n, err := strconv.Atoi(words[i+1])
				if err != nil || n < 1 || n > 120 {
					say("mcp-server: --timeout takes seconds, 1 to 120.")
					return m, nil
				}
				req.ConnectTimeoutSeconds, i = n, i+1
			case req.Name == "" && !strings.HasPrefix(words[i], "-"):
				req.Name = words[i]
			default:
				say("mcp-server: check takes a server's name and --timeout seconds.\n\n" + mcpServerUsage)
				return m, nil
			}
		}
		say("starting " + map[bool]string{true: "every server", false: sanitizeText(req.Name)}[req.Name == ""] + " to see whether it works…")
		return m, submitMCP(m.clientName, req)
	case "sign-in":
		// /mcp-server sign-in <name> starts it; /mcp-server sign-in <address>
		// finishes one whose browser could not reach this machine.
		if len(words) != 2 {
			say("mcp-server: sign-in takes the server's name -- or, to finish one, the address the browser ended on.\n\n" + mcpServerUsage)
			return m, nil
		}
		if strings.Contains(words[1], "://") {
			if lastAuthID == "" {
				say("mcp-server: no sign-in is waiting; start one with /mcp-server sign-in <name>.")
				return m, nil
			}
			return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionAuthComplete,
				AuthID: lastAuthID, CallbackURL: words[1]})
		}
		say("asking " + sanitizeText(words[1]) + " where to sign in…")
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionAuthStart, Name: words[1]})
	case protocol.MCPActionApprove, protocol.MCPActionReject:
		// A server the project's .mcp.json proposes. Approve shows the warning
		// and waits for the name typed, as add does; reject is one request.
		if len(words) != 2 {
			say("mcp-server: " + words[0] + " takes the name of one server the project proposes.\n\n" + mcpServerUsage)
			return m, nil
		}
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: words[0], Name: words[1]})
	case "sign-out":
		if len(words) != 2 {
			say("mcp-server: sign-out takes the name of one server.\n\n" + mcpServerUsage)
			return m, nil
		}
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionSignOut, Name: words[1]})
	case "header":
		// A remote server's header value, typed hidden like a key.
		if len(words) != 3 {
			say("mcp-server: header takes the server's name and the header's name; you type the value next.\n\n" + mcpServerUsage)
			return m, nil
		}
		pending := protocol.MCPRequest{Action: protocol.MCPActionSetEnv, Name: words[1], HeaderName: words[2]}
		m.pendingMCPAdd = &pending
		m.input.EchoMode = textinput.EchoPassword
		m.input.Placeholder = "the value of the " + sanitizeText(words[2]) + " header — hidden; esc cancels"
		say("Type the value of " + sanitizeText(words[1]) + "'s " + sanitizeText(words[2]) + " header (for example " +
			"Bearer <token>) and press enter. It is not shown, and Mochiii keeps it in ~/.mochiii/mcp-secrets.json. Esc cancels.")
		return m, nil
	case "key":
		// THE VALUE IS NOT ON THIS LINE. It is typed next, into a hidden prompt,
		// and goes to the daemon only: never into the transcript or the up-arrow
		// recall (answerMCPAdd sends it and returns before either is written).
		if len(words) != 3 {
			say("mcp-server: key takes the server's name and the variable's name; you type the value next.\n\n" + mcpServerUsage)
			return m, nil
		}
		pending := protocol.MCPRequest{Action: protocol.MCPActionSetEnv, Name: words[1], EnvName: words[2]}
		m.pendingMCPAdd = &pending
		m.input.EchoMode = textinput.EchoPassword
		m.input.Placeholder = "the value of " + sanitizeText(words[2]) + " — hidden; esc cancels"
		say("Type the value of " + sanitizeText(words[2]) + " for " + sanitizeText(words[1]) + " and press enter. It is " +
			"not shown, and Mochiii keeps it in ~/.mochiii/mcp-secrets.json, readable only by you. Esc cancels.")
		return m, nil
	}
	say("mcp-server: " + sanitizeText(words[0]) + " is not something it does.\n\n" + mcpServerUsage)
	return m, nil
}

// handleMCPResult shows the daemon's answer, and opens the confirmation when an
// add is waiting for one.
func (m chatModel) handleMCPResult(msg mcpResultMsg) (tea.Model, tea.Cmd) {
	// The list the panel asked for is the panel's, and only the panel's.
	if msg.req.Action == protocol.MCPActionServers {
		return m.handleMCPPanelServers(msg)
	}
	// The add (or its key) this screen was waiting on is back: the box is
	// the user's again, and whatever was typed into it meanwhile is dropped
	// unsent -- it may be the key, typed before its prompt (submitMCPAdd).
	if addKeys.sending && mcpAddAnswer(msg.req) {
		addKeys.sending = false
		m.input.SetValue("")
		m.input.EchoMode = textinput.EchoNormal
		m.input.Placeholder = defaultInputPlaceholder
	}
	// A question already open in the box -- a name to agree to, a hidden key --
	// keeps its words in the panel over an answer that arrives meanwhile.
	asking := m.pendingMCPAdd != nil
	// A SIGN-IN: the address to open, then the wait, repeated until it ends.
	// Each wait is one short request; the daemon holds the browser's return.
	if msg.err == nil && msg.resp.Error == "" && msg.resp.AuthState == protocol.MCPAuthPending {
		lastAuthID = msg.resp.AuthID
		wait := submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionAuthWait, AuthID: msg.resp.AuthID})
		if msg.req.Action == protocol.MCPActionAuthStart {
			m.appendTurn(turn{role: roleAssistant, local: true, verbatim: true, text: "Open this address in your browser to sign in " +
				"(it is the server's own sign-in page):\n\n" + sanitizeText(msg.resp.AuthURL) + "\n\nWaiting for you to finish. " +
				"If your browser is on another machine, paste the address it ends on: /mcp-server sign-in <that address>"})
			m.resizeViewport()
			m.refreshViewport()
		}
		return m, wait
	}
	if msg.req.Action == protocol.MCPActionAuthWait || msg.req.Action == protocol.MCPActionAuthComplete {
		lastAuthID = ""
	}
	text := formatMCPResult(msg)
	verb, confirms := mcpConfirmVerbs[msg.req.Action]
	if msg.err == nil && msg.resp.Error == "" && msg.resp.NeedsAcknowledgement && confirms {
		pending := msg.req
		// An approval is of the definition the warning described, and no other.
		pending.Digest = msg.resp.Digest
		m.pendingMCPAdd = &pending
		m.input.Placeholder = "type " + sanitizeText(pending.Name) + " to " + verb[0] + " it — anything else cancels"
		text += "\n\nType the server's name (" + sanitizeText(pending.Name) + ") and press enter to " + verb[0] + " it. " +
			"Anything else, or esc, cancels and nothing is " + verb[1] + "."
		m.sayMCP(text, true)
		return m, nil
	}
	m.sayMCPUnless(asking, text, true)
	refresh := m.refreshMCPPanel()
	stored := msg.req.Action == protocol.MCPActionAdd || msg.req.Action == protocol.MCPActionAddJSON ||
		msg.req.Action == protocol.MCPActionUpdate
	if msg.err == nil && msg.resp.Ok && stored && msg.req.AcknowledgedUnconfined {
		if m.mcpPanel != nil {
			m.mcpPanel.focus = msg.req.Name
		}
		for _, info := range msg.resp.Servers {
			if info.Name == msg.req.Name {
				addKeys.server, addKeys.pending, addKeys.stored = info.Name, missingAddKeys(info), false
			}
		}
		next, cmd := m.askNextAddKey()
		return next, tea.Batch(cmd, refresh)
	}
	if msg.req.Action == protocol.MCPActionSetEnv && addKeys.server != "" && msg.req.Name == addKeys.server {
		addKeys.stored = addKeys.stored || (msg.err == nil && msg.resp.Ok)
		next, cmd := m.askNextAddKey()
		return next, tea.Batch(cmd, refresh)
	}
	// The start after a key was given: once it has answered, a pasted block
	// goes on to its next server (mcppaste.go).
	if msg.req.Action == protocol.MCPActionCheck && addKeys.checking != "" && msg.req.Name == addKeys.checking {
		addKeys.checking = ""
		return m, tea.Batch(refresh, m.addNext())
	}
	return m, refresh
}

// missingAddKeys is what a just-added server has no value for: its variables,
// then its headers.
func missingAddKeys(info protocol.MCPServerInfo) []addKey {
	var out []addKey
	for _, n := range info.EnvMissing {
		out = append(out, addKey{name: n})
	}
	for _, h := range info.HeadersMissing {
		out = append(out, addKey{name: h, header: true})
	}
	return out
}

// mcpConfirmVerbs are the requests the daemon answers with a warning to agree
// to, with the words for agreeing and for what did not happen. An add from the
// panel may be from JSON, or a change to one already added: each is agreed to
// by name, exactly as an add is.
var mcpConfirmVerbs = map[string][2]string{
	protocol.MCPActionAdd:     {"add", "added"},
	protocol.MCPActionAddJSON: {"add", "added"},
	protocol.MCPActionUpdate:  {"change", "changed"},
	protocol.MCPActionApprove: {"approve", "approved"},
}

// sayMCP puts an MCP answer in the transcript and, while the panel is open,
// under its list: the transcript is behind the panel.
func (m *chatModel) sayMCP(text string, verbatim bool) {
	m.sayMCPUnless(false, text, verbatim)
}

// sayMCPUnless is sayMCP that leaves the panel's words alone when keep is set.
func (m *chatModel) sayMCPUnless(keep bool, text string, verbatim bool) {
	m.appendTurn(turn{role: roleAssistant, local: true, verbatim: verbatim, text: text})
	m.resizeViewport()
	m.refreshViewport()
	if p := m.mcpPanel; p != nil {
		p.loading = false
		if !keep {
			p.notice = text
		}
	}
}

// addKeys is what a just-added server reads that Mochiii has no value for,
// asked for one at a time with the hidden key prompt. FOUND 2026-10-30: an add
// that needed a token said so only in a note, and the server looked added while
// every call failed. Package state, like lastAuthID: one add is open at a time.
var addKeys struct {
	server  string
	pending []addKey // still to ask; the first is the one being asked
	stored  bool     // a value was kept: start the server again once all are answered
	// checking is the server started again with its keys, until it answers.
	checking string
	// sending: an add, or a key for one, is on its way to the daemon and its
	// answer may open a question in the box. Until it is back nothing typed
	// is sent to the model (submitMCPAdd). sendingName is the server's name.
	sending     bool
	sendingName string
}

// submitMCPAdd sends an add -- or the line that answers one of its questions --
// whose answer may open a question in the box: the server's name to agree to,
// or a hidden key.
//
// FOUND 2026-11-17 (custom-MCP test): the add starts the server before its key
// is asked for, which takes seconds, and the box was ordinary input meanwhile.
// A key typed in that gap, before its hidden prompt was on screen, went to the
// model provider as a chat message; a slash command typed then was stored as
// the key. Asking for the key first is not possible here: which keys are
// missing is known only once the daemon has the server (a value may be stored
// already, or passed through from the daemon's environment). So until the
// answer is back the box is HIDDEN and SENDS NOTHING: enter refuses with one
// line (refuseWhileAdding), and the answer clears what was typed, unsent.
func (m chatModel) submitMCPAdd(req protocol.MCPRequest) (tea.Model, tea.Cmd) {
	addKeys.sending, addKeys.sendingName = true, req.Name
	m.input.SetValue("")
	m.input.EchoMode = textinput.EchoPassword
	m.input.Placeholder = "adding " + sanitizeText(req.Name) + "… wait for its question; nothing typed here is sent"
	return m, submitMCP(m.clientName, req)
}

// mcpAddAnswer says whether req is the kind submitMCPAdd sends, so its answer
// ends the wait.
func mcpAddAnswer(req protocol.MCPRequest) bool {
	switch req.Action {
	case protocol.MCPActionAdd, protocol.MCPActionAddJSON, protocol.MCPActionUpdate, protocol.MCPActionApprove,
		protocol.MCPActionSetEnv:
		return req.Name == addKeys.sendingName
	}
	return false
}

// refuseWhileAdding is enter while an add is on its way: nothing is sent, and
// what was typed is dropped, since it may be the key typed early.
func (m chatModel) refuseWhileAdding() (tea.Model, tea.Cmd) {
	m.input.SetValue("")
	m.sayMCP("Not sent: Mochiii is still adding "+sanitizeText(addKeys.sendingName)+". Wait for its question, and "+
		"type a key only in its hidden prompt; what you typed was discarded.", false)
	return m, nil
}

// looksLikeCommand says whether a line typed into a hidden key prompt is one
// of this client's commands rather than a value. A value may start with "/"
// (a path), so only a command this client knows counts.
func looksLikeCommand(raw string) bool {
	if _, isModel := parseModelCommand(raw); isModel {
		return true
	}
	return !parseSlash(raw).RawPassthrough || strings.HasPrefix(raw, commandTeam) || strings.HasPrefix(raw, commandTeamShape)
}

// addKey is one value a just-added server has none for: a variable, or -- for
// a remote server -- a header (a pasted "Bearer YOUR_TOKEN", 2026-11-02).
type addKey struct {
	name   string
	header bool
}

func (k addKey) String() string {
	if k.header {
		return "its " + k.name + " header"
	}
	return k.name
}

// askingAddKey says whether req is the hidden prompt askNextAddKey opened.
func askingAddKey(req protocol.MCPRequest) bool {
	if req.Action != protocol.MCPActionSetEnv || addKeys.server == "" || req.Name != addKeys.server || len(addKeys.pending) == 0 {
		return false
	}
	k := addKeys.pending[0]
	if k.header {
		return req.HeaderName == k.name
	}
	return req.HeaderName == "" && req.EnvName == k.name
}

// askNextAddKey opens the hidden prompt for the next key, or -- when none is
// left -- starts the server again if a key was given, so it is tried with it.
func (m chatModel) askNextAddKey() (tea.Model, tea.Cmd) {
	server := addKeys.server
	if len(addKeys.pending) == 0 {
		stored := addKeys.stored
		addKeys.server, addKeys.stored = "", false
		// The keys of this server are answered. With none given there is
		// nothing to try again, and a pasted block goes on at once; with one,
		// it goes on once the server has been started with it.
		if !stored || server == "" {
			return m, m.addNext()
		}
		addKeys.checking = server
		m.sayMCP("starting "+sanitizeText(server)+" again with its key…", false)
		return m, submitMCP(m.clientName, protocol.MCPRequest{Action: protocol.MCPActionCheck, Name: server})
	}
	k := addKeys.pending[0]
	pending := protocol.MCPRequest{Action: protocol.MCPActionSetEnv, Name: server, EnvName: k.name}
	what, reads, example := "the value of "+sanitizeText(k.name), " reads "+sanitizeText(k.name), ""
	if k.header {
		pending = protocol.MCPRequest{Action: protocol.MCPActionSetEnv, Name: server, HeaderName: k.name}
		what = "the value of the " + sanitizeText(k.name) + " header"
		reads, example = " sends the "+sanitizeText(k.name)+" header", " (for example Bearer <token>)"
	}
	m.pendingMCPAdd = &pending
	m.input.EchoMode = textinput.EchoPassword
	m.input.Placeholder = what + " — hidden; enter skips"
	m.sayMCP(sanitizeText(server)+reads+", which Mochiii has no value for. Type it"+example+" and press "+
		"enter: it is not shown, and Mochiii keeps it in ~/.mochiii/mcp-secrets.json, readable only by you. Enter on its "+
		"own skips it; esc skips the rest.", true)
	return m, nil
}

// skipAddKeys drops n of the keys still to ask (all, for n < 0) and says which
// the server stays without -- the same names its note and status line give.
func (m chatModel) skipAddKeys(n int) (tea.Model, tea.Cmd) {
	if n < 0 || n > len(addKeys.pending) {
		n = len(addKeys.pending)
	}
	skipped := addKeys.pending[:n]
	addKeys.pending = addKeys.pending[n:]
	if len(skipped) > 0 {
		names := make([]string, len(skipped))
		for i, k := range skipped {
			names[i] = k.String()
		}
		how := "/mcp-server key " + sanitizeText(addKeys.server) + " " + sanitizeText(skipped[0].name)
		if skipped[0].header {
			how = "/mcp-server header " + sanitizeText(addKeys.server) + " " + sanitizeText(skipped[0].name)
		}
		m.sayMCP("Skipped "+sanitizeText(strings.Join(names, ", "))+": "+sanitizeText(addKeys.server)+" stays added "+
			"without it, marked as needing it. Set it later with "+how+", or in /mcp.", false)
	}
	return m.askNextAddKey()
}

// formatMCPResult turns the response into the lines a user reads. Everything in
// it came from the daemon -- some of it from a third-party server's own
// description of its tools -- so all of it is sanitized on the way to a terminal.
func formatMCPResult(msg mcpResultMsg) string {
	if msg.err != nil {
		if errors.Is(msg.err, errDaemonPredatesMCP) {
			return "mcp-server: " + msg.err.Error()
		}
		return "mcp-server failed: " + sanitizeText(msg.err.Error())
	}
	r := msg.resp
	if r.Error != "" {
		return "mcp-server: " + sanitizeText(r.Error)
	}
	var b strings.Builder
	switch {
	case r.Report != "":
		// The report opens with each server's status line (daemon writeServerStatus).
		b.WriteString(strings.TrimRight(sanitizeText(r.Report), "\n"))
		if added := userServerNames(r.Servers); len(added) > 0 {
			b.WriteString("\n\nMCP servers you added: " + strings.Join(added, ", ") + " (/mcp-server remove <name>).")
		} else if r.AgentMode {
			b.WriteString("\n\nAdd an MCP server of your own with /mcp-server add <name> <command> [args…].")
		}
	default:
		b.WriteString(sanitizeText(r.Detail))
	}
	for _, note := range r.Notes {
		b.WriteString("\n\nNOTE: " + sanitizeText(note))
	}
	return b.String()
}

// userServerNames is the names of the servers the user added, with what each
// runs, for the line under a list.
func userServerNames(servers []protocol.MCPServerInfo) []string {
	var out []string
	for _, srv := range servers {
		if srv.Source == protocol.MCPSourceUser {
			paused := ""
			if srv.Disabled {
				paused = ", disabled"
			}
			out = append(out, sanitizeText(srv.Name)+" ("+sanitizeText(srv.Command)+paused+")")
		}
	}
	return out
}

// answerMCPAdd takes the line typed while an add waits for its confirmation.
// The server's name, exactly, adds it; anything else cancels -- and gives the
// text back, because the likeliest "anything else" is the user's next question,
// typed without noticing a confirmation was open.
func (m chatModel) answerMCPAdd(raw string) (tea.Model, tea.Cmd) {
	if m.pendingMCPAdd == nil {
		return m.refuseWhileAdding() // startTurn: an add is on its way, no question is open yet
	}
	req := *m.pendingMCPAdd
	addKey := askingAddKey(req)
	if raw == "" && !addKey {
		return m, nil // as before: an empty line answers nothing
	}
	// The hidden prompt takes the value and nothing else: a command typed there
	// is neither stored nor run, and the prompt stays open.
	if addKey && looksLikeCommand(raw) {
		m.input.SetValue("")
		m.sayMCP("That is a command, not the value of "+sanitizeText(addKeys.pending[0].String())+": nothing was stored. "+
			"Type the value, or press enter on its own to skip it.", false)
		return m, nil
	}
	m.endMCPConfirm()
	if addKey && raw == "" {
		return m.skipAddKeys(1)
	}
	if addKey {
		addKeys.pending = addKeys.pending[1:]
	}
	if req.Action == protocol.MCPActionSetEnv {
		// The hidden key prompt: the line is the value, sent and forgotten.
		m.input.SetValue("")
		req.EnvValue = raw
		what := req.EnvName
		if req.HeaderName != "" {
			what = "the " + req.HeaderName + " header"
		}
		m.sayMCP("saving the value of "+sanitizeText(what)+"…", false)
		if addKey {
			return m.submitMCPAdd(req) // the next key's prompt opens with the answer
		}
		return m, submitMCP(m.clientName, req)
	}
	if raw != req.Name {
		m.input.SetValue(raw)
		m.input.SetCursor(len(raw))
		m.sayMCP("Not added: the server's name was not typed, so nothing was stored. What you typed is back in the "+
			"box.", false)
		return m, nil
	}
	m.input.SetValue("")
	req.AcknowledgedUnconfined = true
	m.sayMCP("adding "+sanitizeText(req.Name)+" and starting it once to see what it offers…", false)
	if m.mcpPanel != nil {
		m.mcpPanel.loading = true
	}
	return m.submitMCPAdd(req)
}

// cancelMCPAdd is esc while an add waits for its confirmation.
func (m chatModel) cancelMCPAdd() (tea.Model, tea.Cmd) {
	if askingAddKey(*m.pendingMCPAdd) {
		m.endMCPConfirm()
		m.input.SetValue("")
		return m.skipAddKeys(-1)
	}
	what := "Not added; nothing was stored."
	if m.pendingMCPAdd.Action == protocol.MCPActionSetEnv {
		what = "Cancelled; no value was stored."
	}
	m.endMCPConfirm()
	m.input.SetValue("")
	m.sayMCP(what, false)
	return m, nil
}

// endMCPConfirm puts the prompt back to ordinary input.
func (m *chatModel) endMCPConfirm() {
	m.pendingMCPAdd = nil
	m.input.Placeholder = defaultInputPlaceholder
	m.input.EchoMode = textinput.EchoNormal
}
