// daemonClient speaks the Mochiii daemon's wire protocol (see
// protocol/protocol.go) from the extension host. Framing is newline-
// delimited JSON, one message per line, exactly as the daemon and the TUI
// client (clients/tui/daemonconn.go, stream.go) already do it -- this is a
// straight reimplementation in TypeScript, not a new protocol.
//
// The wire protocol is one prompt per connection (see daemon/server.go's
// handleConn), so every prompt opens a fresh socket; there is no persistent
// session at the transport level.

import * as crypto from 'crypto';
import * as fs from 'fs';
import * as net from 'net';
import * as os from 'os';
import * as path from 'path';

export const PROTOCOL_VERSION = 1;

// RESTART_HINT is what a user is told to do when the daemon cannot be reached,
// and the single place it is spelled. Every message below and the panel's
// first-run text (see chatPanel.ts) use this exact string, so they cannot drift.
//
// IT NAMES A COMMAND PALETTE ENTRY, NOT A SHELL COMMAND. It used to be
// `./daemon/mochiii-daemon`, from when the extension genuinely did not
// start the daemon and a user had to run one by hand in a terminal. The
// extension has managed the daemon since it gained a supervisor
// (daemonSupervisor.ts), so that instruction became advice to start a SECOND
// daemon which could only lose the bind and exit -- telling the user to do the
// one thing the supervisor exists to prevent.
//
// The title must stay byte-identical to contributes.commands in package.json,
// or this sends the user to a palette entry that does not exist. That is not
// hypothetical: the titles read "Mochiii: ..." while every message in the
// UI said "Mochiii", so searching the palette for the name in the error found
// nothing. They now agree.
export const RESTART_HINT = 'run "Mochiii: Restart Daemon" from the Command Palette';

// HANDSHAKE_TIMEOUT_MS bounds connectToDaemon's dial + handshake round trip.
const HANDSHAKE_TIMEOUT_MS = 5000;

// PROBE_TIMEOUT_MS bounds probeDaemon, which runs during activate(). Shorter
// than HANDSHAKE_TIMEOUT_MS on purpose: a healthy local daemon answers in under
// a millisecond, and this budget is paid on the startup path where the
// alternative to waiting is simply starting one.
const PROBE_TIMEOUT_MS = 2000;

export interface Turn {
  role: string;
  content: string;
  // incomplete mirrors protocol.Turn.Incomplete: the IncompleteInfo.reason slug
  // when THIS assistant turn was cut off rather than finished, carried back so
  // the next request's context says so. A slug, never prose -- the daemon owns
  // the wording it renders into the model's context (daemon/history.go).
  //
  // Without it the cut-off notice reached the webview and stopped there, and
  // the truncated text went back up as ordinary history: the model was re-shown
  // its own half-finished answer as though it had chosen to end there.
  incomplete?: string;
}

export interface HandshakeRequest {
  protocol_version: number;
  client_name: string;
  // capabilities mirrors protocol.HandshakeRequest.Capabilities: what THIS
  // client can do beyond the base protocol, negotiated rather than versioned so
  // an older client is unaffected by a capability it never declares.
  //
  // CAP_TOOL_APPROVAL is a promise, not a feature flag. The daemon runs its
  // agentic loop only for a client that declares it, and then SUSPENDS a turn
  // waiting for an answer, for as long as the person takes -- so a client that
  // declares it and cannot render an approval leaves every tool call waiting
  // for an answer that never comes. Declare it only where it can be honoured.
  capabilities?: string[];
}

// CAP_TOOL_APPROVAL mirrors protocol.CapToolApproval.
export const CAP_TOOL_APPROVAL = 'tool_approval';
// CAP_NO_NETWORK_TOOLS mirrors protocol.CapNoNetworkTools: neither offer nor
// run a tool that reaches the internet (daemon/localhandler.go).
export const CAP_NO_NETWORK_TOOLS = 'no_network_tools';
// FEATURE_LOCAL_IN_FORCE mirrors protocol.FeatureLocalInForce: prompts go to a
// model on this computer (a loopback address).
export const FEATURE_LOCAL_IN_FORCE = 'local_model_in_force';

// Decisions a client may return on a ToolApprovalResponse, mirroring
// protocol.Approval*. Anything not in this set is treated by the daemon as a
// denial -- an invented verb is not a permission.
export const APPROVAL_APPROVE = 'approve';
export const APPROVAL_DENY = 'deny';
export const APPROVAL_APPROVE_FOR_TURN = 'approve_for_turn';
export const APPROVAL_CANCEL_TURN = 'cancel_turn';
// APPROVAL_APPROVE_FOR_SPEC: this exact command, in this turn and later ones,
// while the same spec stays active. Only an answer to a request carrying
// spec_grant; the daemon refuses it anywhere else.
export const APPROVAL_APPROVE_FOR_SPEC = 'approve_for_spec';

// Trust lanes, mirroring protocol.Lane*. LANE_THIRD_PARTY is an ordinary
// subprocess running with the user's full privileges and nothing in this
// product can confine it -- see ToolApprovalRequest.confined.
export const LANE_FIRST_PARTY = 'first_party';
export const LANE_THIRD_PARTY = 'third_party';

export interface HandshakeResponse {
  protocol_version: number;
  ok: boolean;
  error?: string;
  daemon_version?: string;
  persisted_history?: Turn[];
  /**
   * The daemon's answer to "would a prompt sent now go out with no key?" --
   * decided there, because the inputs (environment, stored credential, base)
   * live there. Read fresh on every handshake.
   */
  needs_api_key?: boolean;
  /**
   * The revision of the workspace's shared chat that persisted_history is
   * (protocol.HandshakeResponse.ChatRevision). The chat is one conversation per
   * workspace, written by this panel and the terminal client alike; the
   * revision is how each keeps up with what the other added. Opaque: compare
   * and send back, never parse. Absent from a daemon with no memory or one
   * older than revisions -- then nothing here keeps up, as before.
   */
  chat_revision?: string;
  /**
   * What this daemon can do that an older one cannot (protocol.Feature*).
   * Absent from a daemon older than the list, which then has none of them.
   */
  features?: string[];
  /**
   * This project's MOCHIII.md and the answer about it (protocol.InstructionsState),
   * sent only to a client that declared CAP_INSTRUCTIONS, and only when there is
   * a file, an answer or a skill to report.
   */
  instructions?: InstructionsState;
}

/** protocol.ConnectRequest. The key crosses the local, peer-authenticated socket and nothing else. */
export interface ConnectRequest {
  protocol_version: number;
  connect: true;
  api_key?: string;
  api_base?: string;
  no_verify?: boolean;
  show?: boolean;
  forget?: boolean;
  // choose_model / clear_model mirror protocol.ConnectRequest: make a tier
  // the daemon's own default, saved beside the key in force when there is one.
  choose_model?: string;
  clear_model?: boolean;
  // The request is about the BACKUP key (protocol.ConnectRequest.Backup): asked
  // only when the provider in use cannot answer. Sent only to a daemon naming
  // FEATURE_BACKUP_KEY (sendConnect).
  backup?: boolean;
}

/** protocol.FeatureBackupKey: the daemon keeps a backup key. */
export const FEATURE_BACKUP_KEY = 'backup_key';

/** The terminal's errDaemonPredatesBackup. */
export const DAEMON_PREDATES_BACKUP =
  'the Mochiii service answering here predates the backup key, so nothing was sent and the key in use is ' +
  'unchanged -- restart it: run "Mochiii: Restart Daemon"';

/** protocol.ConnectResponse. masked_key is the only form of the key that comes back. */
export interface ConnectResponse {
  protocol_version: number;
  ok: boolean;
  outcome: 'accepted' | 'rejected' | 'unverified' | 'needs_provider' | 'removed' | 'shown' | string;
  detail: string;
  masked_key?: string;
  api_base?: string;
  in_use: boolean;
  env_override?: boolean;
  model?: string;
  model_count?: number;
  model_tested?: boolean;
  candidates?: string[];
  notes?: string[];
  error?: string;
  // The key and address IN FORCE (protocol.ConnectInForce), which a show
  // answers with: not always the stored ones -- a key in the daemon's
  // environment, or one VS Code handed over, outranks a stored key.
  active_api_base?: string;
  key_source?: 'stored' | 'environment' | 'launcher' | 'proxy' | 'none' | string;
  active_masked_key?: string;
  model_slug?: string;
  model_saved?: boolean;
  /** Set when the answer is about the backup key (ConnectRequest.backup). */
  backup?: boolean;
}

/** protocol.SpendMeter: one limit, what has been spent and what may be. */
export interface SpendMeter {
  tokens: number;
  limit_tokens?: number;
  usd?: number;
  limit_usd?: number;
}

/** protocol.SpendStatus, the answer to a budget_action "status". */
export interface SpendStatus {
  session: SpendMeter;
  day: SpendMeter;
  notice?: string;
  reached?: boolean;
}

/** protocol.TaskStatus: a daemon long task's progress (daemon/longtask.go). */
export interface TaskStatus {
  id: string;
  mode: string;
  goal?: string;
  state: string;
  segment: number;
  calls: number;
  max_calls: number;
  usd: number;
  max_usd: number;
  seconds: number;
  max_seconds: number;
  files_changed?: number;
  findings?: number;
  last_check?: string;
  last_check_passed?: boolean;
  last_check_stale?: boolean;
  detail?: string;
  judge?: string;
}

/** The spend limits feature (protocol.FeatureSpendLimits). */
export const FEATURE_SPEND_LIMITS = 'spend_limits';

export interface PromptRequest {
  protocol_version: number;
  session?: string;
  /** This chat (protocol.PromptRequest.Conversation): a server kept running is lent only to its turns. */
  conversation?: string;
  prompt: string;
  workspace?: string;
  history?: Turn[];
  prompt_kind?: string;
  tier?: string;
  mode?: string;
  /**
   * pipeline names the specialist phases for THIS TURN ONLY (protocol.PromptRequest
   * .Pipeline). Absent means the daemon's configured shape, which is what every
   * ordinary prompt sends.
   *
   * Until this field existed the extension could not ask for a pipeline at all:
   * the daemon resolved one, the TUI sent one, and this client had no way to
   * express it -- so an entire subsystem was reachable from one of two clients.
   */
  pipeline?: string[];
  /**
   * spec names the ACTIVE SPEC (protocol.PromptRequest.Spec): a Markdown file
   * under the project's specs/ folder that every turn is anchored to. Required
   * by modes "check" and "build".
   */
  spec?: string;
  /**
   * spec_grants are the commands the user approved "while this spec is
   * active", for `spec` only (protocol.PromptRequest.SpecGrants). Sent with the
   * spec they belong to and never without it.
   */
  spec_grants?: string[];
  /**
   * reasoning_effort asks the model to think before it answers, this turn only:
   * "low" | "medium" | "high". Omitted means the model's own default -- which on
   * some models (qwen3 on Groq, measured) is no reasoning at all.
   */
  reasoning_effort?: string;
  /**
   * The shared chat's revision `history` was built from
   * (protocol.PromptRequest.ChatRevision). When the chat has moved on since, the
   * daemon answers from the stored chat instead of `history`.
   */
  chat_revision?: string;
  /** Command output sent with this one question (protocol.PromptRequest.Attached). */
  attached?: AttachedOutput[];
  /** A daemon long task to act on (protocol.PromptRequest.Task) and what to do with it. */
  task?: string;
  task_action?: string;
  /** The skill the user ran for this question (protocol.PromptExtras.Skill, /skills <name> <request>). */
  skill?: string;
}

// WorkingCopyInfo mirrors protocol.WorkingCopyInfo: the agent's last check of its changes in the turn's
// private working copy, and what it is not offering. by_command and outside_review: "path (the command)".
export interface WorkingCopyInfo {
  checked?: string;
  passed?: boolean;
  stale?: boolean; // the changes went on after that check: the version offered was not run
  output?: string;
  not_offered?: string[];
  by_command?: string[]; // offered files a COMMAND changed: changes the agent did not write
  tests_changed?: string[]; // existing test files whose existing lines the changes alter
  outside_review?: string[]; // files a command changed in the REAL project, unreviewed
}

// SpecCriterionResult / SpecReport mirror protocol's: a /spec check's (or
// /spec build's) verdict on each success criterion. status is met, unmet or
// unknown; the daemon records "met" only with evidence it could verify.
export interface SpecCriterionResult {
  id: string;
  text: string;
  status: string;
  evidence?: string;
  note?: string;
}

export interface SpecReport {
  spec: string;
  // NULL ON THE WIRE when the spec has no "- [ ] C1: ..." lines: protocol.SpecReport
  // has no omitempty and Go encodes a nil slice as null (daemon/spec.go builds the
  // report without a slice). Typed so the compiler makes every reader say what
  // it does with that, rather than finding out from a TypeError mid-stream.
  criteria: SpecCriterionResult[] | null;
}

// TaskItem mirrors protocol.TaskItem: one step of a /spec build's plan. The
// daemon sends the WHOLE list each time it changes.
export interface TaskItem {
  id: string;
  title: string;
  status: string;
}

export interface StatusTier {
  name: string;
  slug: string;
  active: boolean;
  // default marks models.json's default_tier (protocol.StatusTier.Default).
  default?: boolean;
  // quiet: listed by the provider, but it did not answer when the key was
  // connected (protocol.StatusTier.Quiet). Still selectable; offered last.
  quiet?: boolean;
}

export interface StatusResponse {
  protocol_version: number;
  available_tiers?: StatusTier[];
  error?: string;
}

export interface GroundingInfo {
  grounded: boolean;
  workspace?: string;
  reason?: string;
  chunks?: number;
  truncated?: boolean;
  workspace_mismatch?: boolean;
}

// TurnUsage mirrors protocol.TurnUsage: what the turn ACTUALLY cost, as the
// provider billed it, summed over every model call the turn made (an agent
// loop's tool calls, a /team pipeline's phases and any retries included).
// Nothing in it is estimated, which is the whole reason it is worth carrying.
//
// IT RIDES THE FINAL DONE MESSAGE and a turn that never reached the model has
// none -- a local slash command, a refused prompt, a cancelled stream.
//
// context_tokens is the prompt size of the turn's LAST call: how full the
// window actually got. context_window is that model's limit from models.json,
// 0 when the config does not state one. The webview's context meter used to
// invent all of this (`const tools = 2400`, a 1200-token system prompt, a
// hardcoded 128k ceiling) and showed the invention on every turn, including the
// turns where no tools were sent at all. These two fields are what replaced it.
export interface TurnUsage {
  calls: number;
  prompt_tokens: number;
  completion_tokens: number;
  cached_tokens?: number;
  reasoning_tokens?: number;
  cost_usd?: number;
  cost_missing?: boolean;
  context_tokens?: number;
  context_window?: number;
  model?: string;
}

export interface EditBlockWire {
  file_path: string;
  search: string;
  replace: string;
}

// EditRejectionWire mirrors protocol.EditRejectionWire: one edit block the
// daemon's parser could not read, and why. line is 1-indexed into the model's
// response text, not into any file.
export interface EditRejectionWire {
  line: number;
  reason: string;
}

export interface HistoryInfo {
  turns: number;
  truncated?: boolean;
  dropped_invalid?: number;
}

/** TurnError is an Error from a turn, with the daemon's classification when it sent one. */
export type TurnError = Error & { errorClass?: string; keyReplaceable?: boolean };

export interface TokenResponse {
  protocol_version: number;
  token?: string;
  done: boolean;
  error?: string;
  // error_class and key_replaceable mirror protocol.TokenResponse: the KIND of
  // failure ("rate_limited", "auth", "context_too_large", ...) and whether a
  // new key handed over now would be the one used. The panel offers the next
  // step from these (Try again, Change key), never from the message's prose.
  error_class?: string;
  key_replaceable?: boolean;
  // chat_revision and chat_behind ride the final done message of a turn
  // (protocol.TokenResponse.ChatRevision/ChatBehind): where the shared chat
  // stands now that the turn is saved in it, and whether another client wrote
  // to it first -- in which case this panel no longer shows the chat as it is.
  chat_revision?: string;
  chat_behind?: boolean;
  // spend, on the final done of a turn that reached the model: where this
  // session and this day stand against their limits (protocol.SpendStatus).
  spend?: SpendStatus;
  // stopped_usage: the bills of turns the user stopped since the last done,
  // oldest first (protocol.TokenResponse.StoppedUsage).
  stopped_usage?: TurnUsage[];
  // task_status: a daemon long task's progress (/hunt), as each segment starts
  // and once before the done (protocol.TaskStatus).
  task_status?: TaskStatus;
  grounding?: GroundingInfo;
  // history mirrors protocol.TokenResponse.History (HistoryInfo): what the
  // daemon did with the conversation turns this client sent. Rides on the same
  // pre-token message as grounding. truncated means the oldest turns were
  // dropped to fit the model's limit -- a client that silently lost them would
  // answer "what did I first ask?" confidently and wrongly.
  history?: HistoryInfo;
  // reasoning mirrors protocol.TokenResponse.Reasoning: a reasoning-tier model's
  // thinking tokens, streamed on their own messages, interleaved before/among
  // the content tokens. It is SEPARATE from token and must NEVER be appended to
  // the answer text (which is parsed for edit blocks and stored as history) --
  // rendered as a distinct "thinking" area or ignored, never spliced in.
  reasoning?: string;
  edit_proposals?: EditBlockWire[];
  // edit_rejections mirrors protocol.TokenResponse.EditRejections: edit blocks
  // the daemon's parser found and COULD NOT READ. Arrives on the same final
  // (done) message as edit_proposals, and is the other half of it -- a reply
  // with three edits of which one is malformed sends two proposals and one
  // rejection.
  //
  // Before this existed those refusals went to the daemon log only, so a user
  // watched a reply that clearly proposed edits produce two of them, or none,
  // with no way to find out why. line is 1-indexed into the model's response
  // text, not into any file.
  edit_rejections?: EditRejectionWire[];
  // working_copy, spec_report ride the final (done) message; tasks arrives on
  // its own message whenever a /spec build updates its plan.
  working_copy?: WorkingCopyInfo;
  spec_report?: SpecReport;
  tasks?: TaskItem[];
  // redactions mirrors protocol.TokenResponse.Redactions: the kinds of
  // secret-shaped text the daemon's heuristic scrubber (daemon/scrub.go)
  // redacted from the prompt before sending it to the model, e.g.
  // ["openai_key"]. Arrives on its own message before any tokens, exactly
  // like grounding. Never a matched value, only kind labels.
  redactions?: string[];
  // degraded mirrors protocol.TokenResponse.Degraded: the subsystems the
  // daemon is currently running in a REDUCED mode. Arrives on the same
  // pre-token message as grounding. Empty/absent means nothing is degraded.
  //
  // It exists because a daemon serving with hybrid retrieval collapsed to
  // semantic-only, or with conversation memory not persisting, produced a
  // response byte-identical to a healthy one -- the degradation reached the
  // daemon's stderr and stopped there.
  degraded?: Degradation[];
  // provider mirrors protocol.TokenResponse.Provider: the upstream provider
  // OpenRouter reported serving this turn (e.g. "DeepInfra"). Unlike grounding
  // it arrives on its own message mid-stream (at or before the first token),
  // not before tokens, since the value only exists once the response begins.
  // Absent is normal (OpenRouter does not guarantee the field) and must render
  // as nothing, never an error. A plain "served by X" fact — never a fallback
  // claim or a ZDR judgement.
  provider?: string;
  // incomplete mirrors protocol.TokenResponse.Incomplete: set on the final
  // (done) message when the model's answer was CUT OFF rather than finishing on
  // its own (e.g. it hit its output-length ceiling mid-sentence). Absent is the
  // common case (a natural end). A client MUST render its presence as a visibly
  // incomplete state, distinct from a finished answer -- before this, a
  // truncated reply arrived as a done message byte-identical to a complete one.
  incomplete?: IncompleteInfo;
  // tool_approval mirrors protocol.TokenResponse.ToolApproval: the daemon is
  // asking permission to run ONE tool call and will not proceed until this
  // client answers on the same socket. Only ever sent to a client that declared
  // CAP_TOOL_APPROVAL.
  tool_approval?: ToolApprovalRequest;
  // tool_activity mirrors protocol.TokenResponse.ToolActivity: a running
  // account of what an agent turn is doing. Purely observational -- nothing in
  // it needs an answer -- and it exists because an agent turn takes many
  // seconds, during which a client showing only a spinner is indistinguishable
  // from a broken one.
  tool_activity?: ToolActivity;
  // usage mirrors protocol.TokenResponse.Usage (TurnUsage): the turn's measured
  // bill, on the final done message. Absent on a turn that never called a model.
  usage?: TurnUsage;
}

// ToolApprovalRequest mirrors protocol.ToolApprovalRequest.
//
// arguments is the EXACT, COMPLETE JSON argument object the daemon will pass to
// the tool -- not a summary. A consent prompt that shows less than what will run
// is not consent, so a client must render it whole.
//
// arguments_sha256 binds the decision to those bytes. It is echoed back
// UNCHANGED and the daemon re-checks it before dispatching; a client that
// recomputed it from its own copy would be attesting to its own rendering
// rather than to the bytes it was sent, which is the exact gap this closes.
//
// confined states whether this call's effects are constrained by the five-gate
// edit pipeline. FALSE IS THE HONEST ANSWER FOR EVERY THIRD-PARTY SERVER and a
// client must render it plainly rather than softening it: that server is an
// ordinary subprocess with the user's full access, and this approval is the
// only thing in front of it.
//
// reaches_network and launches_subprocess are the OTHER TWO capability
// questions, and this interface declared neither until 2026-09-02 -- which is
// the whole reason media/main.js never rendered them. The daemon has sent
// reaches_network since the flag existed, protocol.go has said all along that
// "clients must render it as plainly as they render Confined: a user deciding
// about a search has to be told a search is leaving", and a VS Code user
// approving web_search was shown the third-party subprocess warning instead.
// A field absent from the type is a fact the client cannot use.
//
// The three answer three different questions and none substitutes for another:
// confined is "what can it change here", reaches_network is "where does it go",
// launches_subprocess is "what does it start on this machine".
//
// read_only_hint and destructive are the SERVER'S OWN claims about its tool.
// They are for styling only and are NEVER a gate -- letting a server's
// self-description lower the bar would make consent optional for any server
// willing to lie about itself. The three capability fields above are not in
// that category: the daemon resolves them.
export interface ToolApprovalRequest {
  call_id: string;
  server: string;
  tool: string;
  arguments: string;
  arguments_sha256: string;
  lane: string;
  confined: boolean;
  reaches_network?: boolean;
  /** The host a remote MCP server's call sends its arguments to (FEATURE_MCP_REMOTE). */
  remote?: string;
  // launches_subprocess describes THIS CALL, not the tool: true only when
  // approving it starts `program`. It used to be the tool's static flag, so
  // every prompt after the first said a language server was being started when
  // it was already running (register item 32).
  launches_subprocess?: boolean;
  // program names what this call starts, or -- with launches_subprocess false --
  // the already-running program it talks to. Absent from an older daemon.
  program?: string;
  // outside_path is the resolved absolute path a built-in read tool asks to
  // read outside the workspace. Absent for every other call.
  outside_path?: string;
  // in_place is true when a command would run in the user's real project and
  // not in the turn's private working copy; what it writes then stays,
  // unreviewed. Absent for every other call, and from an older daemon.
  in_place?: boolean;
  read_only_hint?: boolean;
  destructive?: boolean;
  iteration: number;
  max_iterations: number;
  detail?: string;
  // spec_grant, when present, offers APPROVAL_APPROVE_FOR_SPEC for this call
  // and is the grant to keep and send back with the spec's later turns
  // (PromptRequest.spec_grants). It names this exact command only.
  spec_grant?: string;
  // auto is the daemon's one auto-approve rule applied to this call
  // (daemon/autorule.go): asks empty or absent means Auto may answer yes; a
  // reason means ask the person. Absent from an older daemon: then Auto asks.
  auto?: { asks?: string };
}

// ToolApprovalResponse mirrors protocol.ToolApprovalResponse. It is the only
// message this client ever sends after its initial request, and only ever in
// reply to an ask.
//
// approval is the key the daemon dispatches on, by PRESENCE, so it is always
// written even when false.
export interface ToolApprovalResponse {
  protocol_version: number;
  approval: boolean;
  call_id: string;
  arguments_sha256: string;
  decision: string;
  // The client's Auto mode gave this answer, not a person reading the call:
  // the audit log says auto_approve (protocol.ToolApprovalResponse.Auto).
  auto?: boolean;
}

// ToolActivity mirrors protocol.ToolActivity: result_bytes is what went back to the model, after scrubbing.
export interface ToolActivity {
  call_id: string;
  server: string;
  tool: string;
  phase: string;
  detail?: string;
  duration_ms?: number;
  result_bytes?: number;
  target?: string; // what a built-in tool acted on (daemon/activitytarget.go); not drawn here yet
  creates?: boolean; // the call makes a new file at target: an edit with no search text
}

// IncompleteInfo mirrors protocol.IncompleteInfo: reason is a stable slug
// ("length" | "content_filter" | ...) a client may branch on; detail is
// client-safe prose naming what happened and what it costs the user, carrying
// no path, host, provider name, or raw upstream error text.
export interface IncompleteInfo {
  reason: string;
  detail: string;
}

// Degradation mirrors protocol.Degradation. component is a stable slug
// ("lexical_retrieval" | "memory" | "provider_routing") a client may branch
// on; detail is client-safe prose naming what is reduced and what it costs,
// carrying no path, host, or internal error text.
export interface Degradation {
  component: string;
  detail: string;
  metadata?: Record<string, any>;
}

export interface ApplyEditRequest {
  protocol_version: number;
  workspace?: string;
  edit: EditBlockWire;
  backup_session_dir?: string;
}

export interface ApplyEditResponse {
  protocol_version: number;
  applied: boolean;
  error?: string;
  backup_dir?: string;
  // What the gates LEARNED, as opposed to what they decided. Both are set only
  // when applied is true, and both are optional because an older daemon does
  // not send them.
  //
  // This extension was the ONLY surface that could not see these. The CLI and
  // the TUI call editapply.PrepareEdit in their own process, so they have
  // printed the syntax note since it existed; this client applies over the
  // socket, and the socket dropped it. Not a client that was served worse — the
  // only client actually on that path.
  //
  // syntax_note: which tier ran and what it found ("go/parser OK", a Tier B
  // delimiter advisory, or that nothing checks this language).
  // match_note: what normalisation the match needed. An edit that matched only
  // after reconciling line endings or indentation applied correctly, and is
  // still worth surfacing — it means the model's SEARCH text did not match the
  // file byte for byte.
  syntax_note?: string;
  match_note?: string;
}

export interface UndoRequest {
  protocol_version: number;
  undo: true;
  workspace?: string;
  backup_session_dir?: string;
}

export interface UndoResponse {
  protocol_version: number;
  restored: number;
  guarded?: string[];
  session_dir?: string;
  error?: string;
}

export interface SearchRequest {
  protocol_version: number;
  search: true;
  workspace?: string;
  query: string;
  limit?: number;
}

// SearchResult mirrors protocol.SearchResult exactly (Role/Snippet/CreatedAt,
// deliberately no turn ID -- see its doc comment in protocol/protocol.go).
// Snippet already contains FTS5 snippet()'s literal '[' / ']' match markers
// (see daemon/search.go); rendering them into visible highlighting is the
// webview's job (see main.js's renderSnippet), not this client's.
export interface SearchResult {
  role: string;
  snippet: string;
  created_at: string;
}

// SearchResponse mirrors protocol.SearchResponse: Results is undefined
// (never an empty array) when the search legitimately found nothing -- that
// is NOT an error. Error is set only when the search couldn't run at all.
// A caller must render these as two distinct states, never collapse them.
export interface SearchResponse {
  protocol_version: number;
  results?: SearchResult[];
  error?: string;
}

interface DaemonAddress {
  transport: string;
  address: string;
}

interface LockFile {
  socket_path: string;
  pid: number;
  address?: DaemonAddress;
}

// runtimeDir/lockPath mirror protocol.RuntimeDir/LockPath exactly: the
// daemon and every client must derive the identical path independently.
//
// Both branches read an ENVIRONMENT VARIABLE rather than asking Node for "the
// cache directory", and so does the Go side. os.UserCacheDir() and
// LOCALAPPDATA happen to agree today, but "happen to agree" is precisely the
// drift protocol.go's header exists to prevent -- and the failure mode is a
// client that cannot find a running daemon, with nothing to indicate why.
//
// Windows uses LOCAL AppData, never Roaming: Roaming syncs across machines in a
// domain environment, and a lockfile naming a pipe on a DIFFERENT machine is
// worse than no lockfile at all.
function runtimeDir(): string {
  return process.platform === 'win32'
    ? process.env.LOCALAPPDATA || os.tmpdir()
    : process.env.XDG_RUNTIME_DIR || os.tmpdir();
}

// daemonTarget is what net.createConnection is given.
//
// This is the payoff of putting the transport in the lockfile: Node needs no
// platform branch here at all. On Unix the string is a socket path; on Windows
// it is a \\.\pipe\ name, which libuv's net.connect accepts through the same
// `path` option -- indeed it accepts ONLY named pipes there, which is why the
// Go daemon uses them rather than the AF_UNIX sockets Go itself supports.
//
// socket_path is the fallback for a lockfile written by a daemon built before
// `address` existed.
function daemonTarget(lock: LockFile): string {
  return lock.address?.address || lock.socket_path;
}

// workspaceRoot is the CANONICAL root of the workspace this extension host has
// open -- absolute and resolved through symlinks -- or '' before it is set.
//
// One value for the process, mirroring the daemon, which fixes its workspace at
// startup and never changes it.
let workspaceRoot = '';

// setWorkspaceRoot canonicalises and records the workspace, and MUST be called
// before anything connects. Mirrors editapply.ResolveRealWorkspaceRoot:
// path.resolve is filepath.Abs, fs.realpathSync is filepath.EvalSymlinks, in
// that order.
//
// A failure here is not fatal: falling back to '' yields the old per-user
// lockfile, which is worse but still works for a single workspace.
export function setWorkspaceRoot(root: string): void {
  // A RELATIVE PATH IS NOT A WORKSPACE, and '' is the honest answer for one.
  //
  // path.resolve('.') is not a no-op: it returns the EXTENSION HOST's current
  // directory, which is whatever directory VS Code happened to be launched from
  // -- a terminal's cwd, the user's home, or /. activate() passed exactly that
  // '.' when no folder was open, so this function answered with a real,
  // absolute, wrong directory instead of nothing.
  //
  // What followed from that one character: the daemon was started with that
  // directory as its workspace and INDEXED it, so a VS Code launched from $HOME
  // read the home directory into the retrieval index -- and index content
  // becomes prompt context, which leaves the machine. It also created
  // .mochiii/logs/ there, outside any project.
  //
  // The guard is here rather than only in activate() because every caller wants
  // the same thing: a root the daemon and this client can BOTH derive, and a
  // relative path means two processes with different working directories
  // disagree about which workspace they are talking about.
  if (!root || !path.isAbsolute(root)) {
    workspaceRoot = '';
    return;
  }
  try {
    workspaceRoot = fs.realpathSync(root);
  } catch {
    workspaceRoot = '';
  }
}

// resolvedWorkspaceRoot is the canonical root recorded above, or '' if there
// isn't one. Exported so that ANYTHING keyed to "which daemon serves this
// window" derives from the same string the lockfile name does.
//
// That sharing is the point, not a convenience. The daemon log path was built
// from the extension host's RAW workspace path while the socket was keyed on
// the RESOLVED one, so two windows reaching one directory by different spellings
// -- /tmp on macOS is a symlink to /private/tmp, ~/work -> /mnt/data/work on
// Linux -- shared a daemon but disagreed about where its log was. The adopting
// window's "Show Daemon Log" then opened a file the owner never wrote.
export function resolvedWorkspaceRoot(): string {
  return workspaceRoot;
}

// workspaceTag MUST stay byte-identical to protocol.WorkspaceTag in Go, and
// the normalisation below is what makes that true of the INPUT, not just of
// the hash.
//
// sha256 over the canonical root, hex, first 16 characters. Go hashes
// []byte(realRoot), which is the UTF-8 encoding of the string; Node's update()
// defaults to utf8, so the two hash the same bytes. Pinned on both sides by
// shared golden vectors -- protocol/workspacetag_test.go and the extension's
// own suite assert the SAME hash for the SAME input, so a change to either
// derivation fails a test rather than silently producing a client that can
// never find its daemon.
//
// THAT WAS TRUE OF THE HASHING AND FALSE OF THE INPUT, and the input is what
// broke Windows. Confirmed on a real machine 2026-10-11: VS Code's uri.fsPath
// through fs.realpathSync handed this client c:\Users\shaik\... with a
// LOWER-CASE drive letter, while the daemon's filepath.Abs through
// filepath.EvalSymlinks produced C:\Users\shaik\... for the same folder. Two
// tags for one directory -- 03ea217e0c967379, which the extension waited for,
// and 3b707727f6517a4d, which the daemon wrote and listened on -- so the
// client waited forever for a lockfile that already existed under the other
// name, and the extension was dead on Windows. Neither log said anything,
// because both processes were doing exactly what they were told.
//
// So the spelling is settled HERE, before the hash, by one rule both sides
// apply: a leading ASCII drive letter is upper-cased, and everything else is
// left alone.
//
// UPPER, NOT LOWER, deliberately. The daemon already produces the upper-case
// form, so upper-casing leaves every tag it has ever written UNCHANGED and
// moves only this client onto it; lower-casing would move both sides and
// strand anyone mid-session on a lockfile neither process looks for any more.
// POSIX paths carry no drive letter, so Linux and macOS are untouched and the
// POSIX golden vectors still hold byte for byte.
//
// INSIDE THE TAG FUNCTION, not at the call site. setWorkspaceRoot above still
// does path.resolve then fs.realpathSync and is deliberately left exactly as
// it was: what guarantees the two sides agree is that the normalisation is
// part of the derivation itself, so it cannot matter what any caller passes --
// today's uri.fsPath, a path out of a setting, or whatever the next caller
// hands us. Pure string work for the same reason: no path or os calls, so the
// identical function runs the same on every platform and a Linux CI run
// exercises the Windows vectors.
function workspaceTag(realRoot: string): string {
  // toUpperCase, not toLocaleUpperCase: that one maps 'i' to the dotted
  // capital U+0130 on a Turkish-locale machine, which would hash bytes the Go
  // side never produces for an i: drive. [a-zA-Z] is ASCII-only without the u
  // flag, so a path beginning with some other letter-like character is not a
  // drive letter here and goes in as it came.
  const canonical = /^[a-zA-Z]:/.test(realRoot)
    ? realRoot.charAt(0).toUpperCase() + realRoot.slice(1)
    : realRoot;
  return crypto.createHash('sha256').update(canonical).digest('hex').slice(0, 16);
}

// lockPath mirrors protocol.LockPathFor exactly.
//
// PER WORKSPACE. It was per user, and two VS Code windows on two repositories
// therefore shared one lockfile: the second window's daemon could not start,
// and its client was answered by the first window's daemon about the first
// window's code. See daemon/twoworkspaces_test.go.
function lockPath(): string {
  const dir = path.join(runtimeDir(), 'mochiii');
  return workspaceRoot
    ? path.join(dir, `daemon-${workspaceTag(workspaceRoot)}.lock`)
    : path.join(dir, 'daemon.lock');
}

function readLockFile(): LockFile {
  const p = lockPath();
  let raw: string;
  try {
    raw = fs.readFileSync(p, 'utf8');
  } catch (err) {
    throw new Error(
      `daemon not found (expected a lockfile at ${p}). The bundled daemon may have failed to start: ${(err as Error).message}`
    );
  }
  try {
    return JSON.parse(raw) as LockFile;
  } catch {
    throw new Error(`corrupt lockfile at ${p}`);
  }
}

// LineDecoder buffers raw bytes and emits one parsed JSON object per '\n'-
// terminated line, mirroring encoding/json.Decoder's behavior over a
// bufio-wrapped stream. Buffering as Buffer (not string) until a full line
// is available avoids splitting a multi-byte UTF-8 character across two
// 'data' chunks.
class LineDecoder {
  private buf: Buffer = Buffer.alloc(0);

  constructor(private readonly onLine: (obj: unknown) => void) {}

  feed(chunk: Buffer): void {
    this.buf = Buffer.concat([this.buf, chunk]);
    let idx: number;
    while ((idx = this.buf.indexOf(0x0a)) >= 0) {
      const line = this.buf.subarray(0, idx);
      this.buf = this.buf.subarray(idx + 1);
      if (line.length === 0) {
        continue;
      }
      this.onLine(JSON.parse(line.toString('utf8')));
    }
  }
}

function writeLine(socket: net.Socket, obj: unknown): void {
  socket.write(JSON.stringify(obj) + '\n');
}

export interface DaemonConnection {
  socket: net.Socket;
  handshake: HandshakeResponse;
}

// connectToDaemon finds the daemon via its lockfile, dials its Unix domain
// socket, and performs the version handshake -- the TS equivalent of
// clients/tui/daemonconn.go's connectToDaemon. signal, if given, aborts the
// connection attempt (or the handshake wait) and destroys the socket; it is
// also left attached to the returned socket so a caller streaming a prompt
// over it can reuse the same signal to cut the connection later.
export function connectToDaemon(
  clientName: string,
  signal?: AbortSignal,
  capabilities?: string[]
): Promise<DaemonConnection> {
  return new Promise((resolve, reject) => {
    let lock: LockFile;
    try {
      lock = readLockFile();
    } catch (err) {
      reject(err as Error);
      return;
    }

    if (signal?.aborted) {
      reject(new Error('connection aborted'));
      return;
    }

    // settled guards every way this can end -- abort, socket error, handshake
    // reply, a close with no reply at all, or the handshake clock running out
    // -- so exactly one wins. This is applyEdit's guard (see its comment) one
    // layer up: without the close and timeout arms, a daemon that accepted the
    // connection and then went away without replying (peer-auth refusal in
    // server.go's handleConn, an oversized request, a decode error, shutdown
    // mid-handshake) left this promise unsettled FOREVER -- and since every
    // prompt, apply and undo starts by awaiting connectToDaemon, that wedged
    // the panel permanently and silently swallowed everything sent afterward.
    let settled = false;
    // settle claims the single settle slot and stops the handshake clock.
    // Returns false when someone else already finished this promise.
    const settle = (): boolean => {
      if (settled) {
        return false;
      }
      settled = true;
      clearTimeout(handshakeTimer);
      return true;
    };

    const socket = net.createConnection(daemonTarget(lock));

    // The clock covers the dial AND the handshake round trip: both are
    // sub-millisecond against a healthy local daemon on a Unix socket, so a
    // few seconds is generous while still failing visibly instead of hanging.
    const handshakeTimer = setTimeout(() => {
      if (!settle()) {
        return;
      }
      socket.destroy();
      reject(
        new Error(
          `daemon at ${daemonTarget(lock)} accepted the connection but did not answer the handshake ` +
            `within ${HANDSHAKE_TIMEOUT_MS / 1000}s (it may be wedged or shutting down; ${RESTART_HINT})`
        )
      );
    }, HANDSHAKE_TIMEOUT_MS);

    const onAbort = () => {
      if (settle()) {
        reject(new Error('connection aborted'));
      }
      socket.destroy();
    };
    signal?.addEventListener('abort', onAbort);
    socket.once('close', () => {
      signal?.removeEventListener('abort', onAbort);
      if (!settle()) {
        return;
      }
      reject(
        new Error(
          `daemon at ${daemonTarget(lock)} closed the connection during the handshake without replying ` +
            `(it may have been stopped, or it refused this client; ${RESTART_HINT})`
        )
      );
    });

    socket.once('error', (err) => {
      if (!settle()) {
        return;
      }
      reject(
        new Error(
          `could not connect to daemon at ${daemonTarget(lock)} (it may have crashed or been stopped; ` +
            `restart it and try again): ${err.message}`
        )
      );
    });

    socket.once('connect', () => {
      const decoder = new LineDecoder((obj) => {
        if (!settle()) {
          return;
        }
        socket.removeListener('data', dataListener);
        const handshake = obj as HandshakeResponse;
        if (!handshake.ok) {
          socket.destroy();
          reject(
            new Error(
              `daemon rejected handshake: ${handshake.error} (this client speaks protocol v${PROTOCOL_VERSION}; ` +
                `make sure client and daemon are the same build)`
            )
          );
          return;
        }
        resolve({ socket, handshake });
      });
      const dataListener = (chunk: Buffer) => decoder.feed(chunk);
      socket.on('data', dataListener);

      const req: HandshakeRequest = { protocol_version: PROTOCOL_VERSION, client_name: clientName };
      if (capabilities && capabilities.length > 0) {
        req.capabilities = capabilities;
      }
      writeLine(socket, req);
    });
  });
}

// probeDaemon asks whether a daemon is ALREADY serving this workspace, so the
// extension can adopt it instead of starting a second one that must lose.
//
// WHY A FULL HANDSHAKE, AND NOT THE LOCKFILE'S PID. The lockfile carries a pid,
// and checking it with a zero signal is the obvious cheap probe. It is also
// wrong twice over. PIDs are RECYCLED: an unrelated process that inherited the
// dead daemon's number reports a healthy daemon that does not exist, and the
// extension then adopts nothing and never starts one -- a window with no daemon
// and no error. And a pid says nothing about whether the process is SERVING;
// a wedged daemon has a perfectly live pid.
//
// Dialling and completing the version handshake answers the only question that
// matters -- "is there something at this address that speaks our protocol right
// now" -- and it answers it about the address a client will actually use rather
// than about a number in a file. It is also what refuses a SQUATTER: something
// else holding the address fails the handshake, so this returns false and the
// daemon's own exit is reported rather than silently adopted.
//
// THIS NEVER DELETES A STALE LOCKFILE. That logic exists in exactly one correct
// place -- reclaimStaleSocket in daemon/main.go -- and belongs there. A client
// cannot distinguish "stale" from "a daemon that is mid-startup and has not
// bound yet", and deleting another window's lockfile during its startup is
// precisely the race this whole change exists to remove.
//
// False is the safe answer to every failure: it means "start one", and starting
// one that turns out to be redundant now costs a clean exit 3, not a leak.
export async function probeDaemon(): Promise<boolean> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), PROBE_TIMEOUT_MS);
  try {
    const { socket } = await connectToDaemon('mochiii-vscode-probe', controller.signal);
    socket.destroy();
    return true;
  } catch {
    return false;
  } finally {
    clearTimeout(timer);
  }
}

export interface StreamHandlers {
  // The daemon is too old to take what was attached to this question.
  onAttachedNotSent?: (commands: string) => void;
  onGrounding?: (info: GroundingInfo) => void;
  onHistory?: (info: HistoryInfo) => void;
  onRedactions?: (kinds: string[]) => void;
  onDegraded?: (items: Degradation[]) => void;
  onProvider?: (provider: string) => void;
  onReasoning?: (text: string) => void;
  onToken?: (token: string) => void;
  onEditProposals?: (proposals: EditBlockWire[]) => void;
  // onEditRejections fires on the same done message as onEditProposals, and
  // fires INDEPENDENTLY of it: a reply whose every edit was malformed sends
  // rejections and no proposals, which is the case where the user is most
  // owed an explanation and previously got silence.
  onEditRejections?: (rejections: EditRejectionWire[]) => void;
  onIncomplete?: (info: IncompleteInfo) => void;
  // The spec workflow: the working copy's report and a check's verdicts ride
  // the done message (before the review starts); a build's task list arrives
  // whenever it changes. Observational only.
  onWorkingCopy?: (info: WorkingCopyInfo) => void;
  onSpecReport?: (report: SpecReport) => void;
  onTasks?: (tasks: TaskItem[]) => void;
  // onToolActivity narrates one step of an agent turn. Observational only.
  onToolActivity?: (activity: ToolActivity) => void;
  // onToolApproval is the one handler that OWES AN ANSWER. The daemon has
  // suspended the turn and is holding a tool call open until respond() is
  // called, so a handler that returns without calling it stalls the turn until
  // the connection closes (the daemon waits for as long as the person takes;
  // a closed connection is a no).
  //
  // respond takes only the decision: the call id and the argument digest are
  // echoed from the request by streamPrompt itself, so a client cannot
  // accidentally attest to its own rendering instead of to the daemon's bytes.
  //
  // Declaring onToolApproval is what makes streamPrompt declare
  // CAP_TOOL_APPROVAL at handshake -- the promise and the ability to keep it
  // are the same fact, so they cannot drift apart.
  onToolApproval?: (req: ToolApprovalRequest, respond: (decision: string, auto?: boolean) => void) => void;
  /**
   * This project's MOCHIII.md as the turn's handshake found it. Providing it
   * declares CAP_INSTRUCTIONS: a caller that can say the file changed gets the
   * state, and one that cannot does not ask for it (instructionsCommands.ts).
   */
  onInstructions?: (state: InstructionsState) => void;
  // onChatRevision fires just before onDone with where the shared chat stands
  // after this turn (TokenResponse.chat_revision/chat_behind).
  onChatRevision?: (revision: string, behind: boolean) => void;
  // onUsage fires on the final done message with the turn's MEASURED cost
  // (TokenResponse.usage), before onDone so a client can attach it to the turn
  // it belongs to. Absent on any turn that did not reach a model, so a client
  // must keep showing the previous turn's figure rather than zeroing.
  onUsage?: (usage: TurnUsage) => void;
  // onSpend: where the session and the day stand, on the final done.
  onSpend?: (spend: SpendStatus) => void;
  // onStoppedUsage: the bills of turns stopped since the last done.
  onStoppedUsage?: (stopped: TurnUsage[]) => void;
  // onTaskStatus: a daemon long task's progress (/hunt).
  onTaskStatus?: (status: TaskStatus) => void;
  onDone?: () => void;
  onError?: (err: Error) => void;
}

// A TURN THAT HEARS NOTHING ENDS, whatever the daemon does (2026-10-23).
//
// Observed: "Mochiii is answering" for nearly two hours, with no answer, no
// error and nothing in the daemon log. Nothing on this side would ever have
// ended it: the handshake has a deadline (HANDSHAKE_TIMEOUT_MS) and the turn
// after it had none. The daemon bounds its own turns, but a client that trusts
// that bound inherits every way it can fail to reach the client -- a wedged
// daemon, a lost socket, a turn that never started.
//
// An IDLE limit, not a total one: legitimate turns run long and keep talking.
// Each limit sits above the longest silence the daemon itself allows, so it
// cannot cut a working turn short:
//
//   idleMs         10 min   twice the daemon's per-request ceiling
//                           (daemon/provider.go requestTimeout, 5 min; its
//                           retries are capped at 45 s, retry.go)
//   toolRunningMs  35 min   while a tool reports "running": above run_command's
//                           30-minute cap (daemon/runcommand.go), the longest a
//                           built-in runs without a message
//
// The clock is STOPPED while an approval card waits on the user: that wait is
// theirs, and the daemon does not bound it (daemon/toolapproval.go) -- closing
// the panel aborts the connection, which the daemon takes as a no.
//
// A variable so a test can shorten it; production never changes it.
export const streamSilenceLimits = { idleMs: 10 * 60_000, toolRunningMs: 35 * 60_000 };

// The error class a turn ended by that limit carries. Client-side: the daemon
// never sends it, and the panel offers Try again for it.
export const NO_RESPONSE_CLASS = 'no_response';

function minutesText(ms: number): string {
  const m = Math.max(1, Math.round(ms / 60_000));
  return m === 1 ? '1 minute' : `${m} minutes`;
}

export function noResponseMessage(silentMs: number, sinceSentMs: number): string {
  return (
    `No answer arrived. Mochiii heard nothing from its background service for ${minutesText(silentMs)} ` +
    `(the question was sent ${minutesText(sinceSentMs)} ago), so it stopped waiting. Nothing is running now. ` +
    'Try again, or run "Mochiii: Show Daemon Log" to see what happened.'
  );
}

// streamPrompt opens a fresh connection, sends exactly one PromptRequest,
// and dispatches every grounding/token/done/error onto handlers -- the TS
// equivalent of clients/tui/stream.go's streamPrompt. A deliberate
// cancellation via signal (the panel closing mid-stream) destroys the
// socket and calls neither onDone nor onError, matching stream.go's
// ctx.Err()-guarded quiet return.
export async function streamPrompt(
  clientName: string,
  prompt: string,
  workspace: string,
  history: Turn[],
  signal: AbortSignal,
  handlers: StreamHandlers,
  opts?: {
    promptKind?: string;
    tier?: string;
    mode?: string;
    pipeline?: string[];
    spec?: string;
    specGrants?: string[];
    reasoningEffort?: string;
    chatRevision?: string;
    // Names this run of the client (spendCommands.ts CLIENT_SESSION): the
    // session the daemon counts against its limit (protocol Session).
    session?: string;
    // This chat (spendCommands.ts newConversationId): a server the user keeps
    // running between messages is lent only to its turns (protocol Conversation).
    conversation?: string;
    // Command output sent with this one question (protocol.AttachedOutput):
    // what /issue and /pr showed, once.
    attached?: AttachedOutput[];
    // A daemon long task to resume (/hunt's Resume): its id and the action.
    task?: string;
    taskAction?: string;
    // The skill /skills <name> <request> ran (protocol.PromptExtras.Skill).
    skill?: string;
  }
): Promise<void> {
  // The capability is derived from the handler, not passed in: a caller that
  // can render an approval provides one, and a caller that cannot does not, so
  // there is no way to declare the promise without the means to keep it.
  const capabilities = handlers.onToolApproval ? [CAP_TOOL_APPROVAL] : [];
  if (handlers.onInstructions) {
    capabilities.push(CAP_INSTRUCTIONS);
  }

  let conn: DaemonConnection;
  try {
    conn = await connectToDaemon(clientName, signal, capabilities);
    // A MODEL ON THIS COMPUTER KEEPS ITS OWN RULE: no internet tools, the
    // terminal's default until /web on. The staged models.json turns the web
    // tools on (scripts/webTools.js); before that they were off for every
    // model here, so a local one never had them, and it still must not. Which
    // model is in force is the daemon's to say, at the handshake, so the
    // question is asked again declaring it -- as the terminal's
    // connectWithPolicy does.
    if (handlers.onToolApproval && (conn.handshake.features ?? []).includes(FEATURE_LOCAL_IN_FORCE)) {
      conn.socket.destroy();
      conn = await connectToDaemon(clientName, signal, [...capabilities, CAP_NO_NETWORK_TOOLS]);
    }
  } catch (err) {
    if (!signal.aborted) {
      handlers.onError?.(err as Error);
    }
    return;
  }

  const { socket } = conn;
  if (signal.aborted) {
    socket.destroy();
    return;
  }
  if (conn.handshake.instructions) {
    handlers.onInstructions?.(conn.handshake.instructions);
  }

  let finished = false;

  // The silence clock (streamSilenceLimits). Re-armed after every message;
  // stopped while an approval is open and on every way the stream ends (each
  // destroys the socket, and 'close' below clears it).
  const sentAt = Date.now();
  let lastHeard = sentAt;
  let silence: ReturnType<typeof setTimeout> | undefined;
  let approvalsOpen = 0;
  const toolsRunning = new Set<string>();
  const armSilence = () => {
    if (silence !== undefined) {
      clearTimeout(silence);
      silence = undefined;
    }
    if (finished || signal.aborted || approvalsOpen > 0) {
      return;
    }
    const limit = toolsRunning.size > 0 ? streamSilenceLimits.toolRunningMs : streamSilenceLimits.idleMs;
    silence = setTimeout(() => {
      if (finished || signal.aborted) {
        return;
      }
      finished = true;
      const now = Date.now();
      handlers.onError?.(
        Object.assign(new Error(noResponseMessage(now - lastHeard, now - sentAt)), {
          errorClass: NO_RESPONSE_CLASS,
          keyReplaceable: false,
        }) as TurnError,
      );
      socket.destroy();
    }, limit);
  };

  const decoder = new LineDecoder((obj) => {
    if (finished) {
      return;
    }
    lastHeard = Date.now();
    const tok = obj as TokenResponse;
    if (tok.error) {
      finished = true;
      handlers.onError?.(
        Object.assign(new Error(tok.error), { errorClass: tok.error_class, keyReplaceable: tok.key_replaceable === true }) as TurnError,
      );
      socket.destroy();
      return;
    }
    if (tok.grounding) {
      handlers.onGrounding?.(tok.grounding);
    }
    if (tok.history) {
      handlers.onHistory?.(tok.history);
    }
    if (tok.redactions && tok.redactions.length > 0) {
      handlers.onRedactions?.(tok.redactions);
    }
    if (tok.reasoning) {
      handlers.onReasoning?.(tok.reasoning);
    }
    if (tok.degraded && tok.degraded.length > 0) {
      handlers.onDegraded?.(tok.degraded);
    }
    if (tok.provider) {
      handlers.onProvider?.(tok.provider);
    }
    if (tok.tool_activity) {
      const a = tok.tool_activity;
      if (a.phase === 'running') {
        toolsRunning.add(a.call_id);
      } else if (a.phase === 'succeeded' || a.phase === 'failed' || a.phase === 'denied') {
        toolsRunning.delete(a.call_id);
      }
      handlers.onToolActivity?.(a);
    }
    if (tok.tasks) {
      handlers.onTasks?.(tok.tasks);
    }
    if (tok.task_status) {
      handlers.onTaskStatus?.(tok.task_status);
    }
    if (tok.tool_approval) {
      approvalsOpen++;
      askForApproval(socket, tok.tool_approval, handlers, () => finished, () => {
        approvalsOpen--;
        armSilence();
      });
    }
    if (tok.token) {
      handlers.onToken?.(tok.token);
    }
    if (tok.done) {
      finished = true;
      // Fired before onDone so the "cut off" notice is delivered attached to
      // this answer, ahead of the done that re-enables input (mirrors the
      // edit_proposals ordering just above and stream.go's incompleteMsg).
      if (tok.incomplete) {
        handlers.onIncomplete?.(tok.incomplete);
      }
      // Rejections BEFORE proposals: the review flow that onEditProposals
      // starts is modal and walks one block at a time, so anything delivered
      // after it lands behind the review the user is now doing. "One of these
      // was unreadable" is context for that review, not a footnote to it.
      if (tok.edit_rejections && tok.edit_rejections.length > 0) {
        handlers.onEditRejections?.(tok.edit_rejections);
      }
      // Whether the change was ever built or tested, and a check's verdicts:
      // context for the review that follows, so delivered before it.
      if (tok.working_copy) {
        handlers.onWorkingCopy?.(tok.working_copy);
      }
      if (tok.spec_report) {
        handlers.onSpecReport?.(tok.spec_report);
      }
      if (tok.edit_proposals && tok.edit_proposals.length > 0) {
        handlers.onEditProposals?.(tok.edit_proposals);
      }
      if (tok.chat_revision) {
        handlers.onChatRevision?.(tok.chat_revision, tok.chat_behind === true);
      }
      // The measured bill, before the done that re-enables input: the context
      // meter should already be showing the real figure by the time the user can
      // click it, not update a frame later.
      if (tok.stopped_usage && tok.stopped_usage.length > 0) {
        handlers.onStoppedUsage?.(tok.stopped_usage);
      }
      if (tok.usage) {
        handlers.onUsage?.(tok.usage);
      }
      if (tok.spend) {
        handlers.onSpend?.(tok.spend);
      }
      handlers.onDone?.();
      socket.destroy();
      return;
    }
    armSilence();
  });
  socket.on('data', (chunk: Buffer) => decoder.feed(chunk));

  socket.once('error', (err) => {
    if (finished || signal.aborted) {
      return;
    }
    finished = true;
    handlers.onError?.(err);
  });

  // The daemon always closes the connection right after its final
  // TokenResponse{Done:true} -- a close with no explicit "done" or "error"
  // already seen is treated as a clean end of stream, mirroring stream.go's
  // io.EOF-as-done handling.
  socket.once('close', () => {
    if (silence !== undefined) {
      clearTimeout(silence);
      silence = undefined;
    }
    if (finished || signal.aborted) {
      return;
    }
    finished = true;
    handlers.onDone?.();
  });

  const req: PromptRequest = {
    protocol_version: PROTOCOL_VERSION,
    prompt,
    workspace,
    history,
  };
  if (opts?.promptKind) {
    req.prompt_kind = opts.promptKind;
  }
  if (opts?.tier) {
    req.tier = opts.tier;
  }
  // Sent only when non-empty: an empty array is not "no pipeline", it is a
  // pipeline of nothing, and omitting the field is how a client says "use
  // whatever you are configured to do".
  if (opts?.pipeline && opts.pipeline.length > 0) {
    req.pipeline = opts.pipeline;
  }
  if (opts?.mode) {
    req.mode = opts.mode;
  }
  if (opts?.spec) {
    req.spec = opts.spec;
    if (opts.specGrants && opts.specGrants.length > 0) {
      req.spec_grants = opts.specGrants;
    }
  }
  if (opts?.reasoningEffort) {
    req.reasoning_effort = opts.reasoningEffort;
  }
  if (opts?.chatRevision) {
    req.chat_revision = opts.chatRevision;
  }
  if (opts?.session) {
    req.session = opts.session;
  }
  if (opts?.conversation) {
    req.conversation = opts.conversation;
  }
  if (opts?.attached && opts.attached.length > 0) {
    // A daemon without the feature ignores the field, and the line "sent with
    // this question" would be false: say so instead (the terminal's
    // attachedNotSentMsg).
    if ((conn.handshake.features ?? []).includes(FEATURE_ATTACHED_OUTPUT)) {
      req.attached = opts.attached;
    } else {
      handlers.onAttachedNotSent?.(opts.attached.map((a) => a.command).join(' and '));
    }
  }
  if (opts?.task) {
    req.task = opts.task;
    req.task_action = opts.taskAction || undefined;
  }
  if (opts?.skill) {
    req.skill = opts.skill;
  }
  writeLine(socket, req);
  armSilence();
}

/** fetchAvailableTiers asks the daemon status surface for models.json tiers. */
export async function fetchAvailableTiers(clientName: string): Promise<StatusTier[]> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      const resp = obj as StatusResponse;
      if (resp.error) {
        reject(new Error(resp.error));
        return;
      }
      resolve(resp.available_tiers ?? []);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (settled) {
        return;
      }
      settled = true;
      reject(err);
    });
    socket.once('close', () => {
      if (settled) {
        return;
      }
      settled = true;
      reject(new Error('daemon closed before status reply'));
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, status: true });
  });
}

// askForApproval hands one pending call to the UI and writes the answer back on
// the SAME socket the turn is streaming over.
//
// The answer is written exactly once however many times respond is called: a UI
// that double-fires a button must not put two messages on a wire the daemon
// reads one message from. A second answer would be read as the reply to the
// NEXT question, which is the one way a click on this prompt could authorise a
// call the user never saw.
//
// A missing handler answers "deny" immediately rather than leaving the daemon
// waiting. That state should be unreachable -- the capability is derived from
// the handler's presence -- and it is handled anyway, in the safe direction,
// because "unreachable" is a claim about today's callers.
function askForApproval(
  socket: net.Socket,
  req: ToolApprovalRequest,
  handlers: StreamHandlers,
  isFinished: () => boolean,
  onAnswered: () => void = () => {}
): void {
  let answered = false;
  const respond = (decision: string, auto = false) => {
    if (answered || isFinished()) {
      return;
    }
    answered = true;
    onAnswered();
    const resp: ToolApprovalResponse = {
      protocol_version: PROTOCOL_VERSION,
      approval:
        decision === APPROVAL_APPROVE ||
        decision === APPROVAL_APPROVE_FOR_TURN ||
        decision === APPROVAL_APPROVE_FOR_SPEC,
      // Echoed from the request, never recomputed here -- see
      // ToolApprovalRequest.arguments_sha256.
      call_id: req.call_id,
      arguments_sha256: req.arguments_sha256,
      decision,
      ...(auto ? { auto: true } : {}),
    };
    try {
      writeLine(socket, resp);
    } catch {
      // The socket has gone; the turn is over either way and there is nobody
      // left to tell. An unanswered ask is a denial at the daemon.
    }
  };

  if (!handlers.onToolApproval) {
    respond(APPROVAL_DENY);
    return;
  }
  handlers.onToolApproval(req, respond);
}

// applyEdit opens a fresh connection, sends exactly one ApplyEditRequest
// carrying the edit block content the panel already received via
// TokenResponse.edit_proposals, and resolves with the daemon's single
// ApplyEditResponse. All five safety gates (exact-match, ambiguity-refuse,
// workspace confinement, secret-file refusal, syntax gate) run daemon-side
// via editapply.PrepareEdit before anything is written -- this function
// only renders whatever the daemon reports, it never re-implements or
// bypasses a gate.
//
// backupSessionDir is optional: when the caller is applying more than one
// block from the same response (see ChatPanel's sequential edit review),
// passing back the BackupDir an earlier ApplyEditResponse in the same run
// returned makes the daemon reuse that session directory instead of
// creating a fresh one, so the whole batch shares one backup session (see
// protocol.ApplyEditRequest.BackupSessionDir's doc comment).
export async function applyEdit(
  clientName: string,
  workspace: string,
  edit: EditBlockWire,
  backupSessionDir?: string
): Promise<ApplyEditResponse> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise((resolve, reject) => {
    // settled guards the three ways this can end -- a reply line, a socket
    // error, or a close with neither -- so exactly one wins. Without the close
    // arm, a clean daemon shutdown mid-apply (a graceful FIN with no reply and
    // no 'error') left this promise unsettled FOREVER: in an auto-apply run
    // runAutoApply awaits it, so a hung applyEdit froze autoApplyRunInFlight
    // true and onPrompt then silently dropped every future prompt -- the panel
    // wedged with its input re-enabled but inert (M2).
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as ApplyEditResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (settled) {
        return;
      }
      settled = true;
      reject(err);
    });
    socket.once('close', () => {
      if (settled) {
        return;
      }
      settled = true;
      reject(new Error('daemon closed the connection before replying (it may have been stopped or restarted; try again)'));
    });

    const req: ApplyEditRequest = { protocol_version: PROTOCOL_VERSION, workspace, edit };
    if (backupSessionDir) {
      req.backup_session_dir = backupSessionDir;
    }
    writeLine(socket, req);
  });
}

// undoEdits opens a fresh connection and sends exactly one UndoRequest,
// asking the daemon to revert a backup session via the exact same
// runUndoSession the CLI's `edits undo` already uses -- no restore logic is
// reimplemented here. backupSessionDir should be the dir a prior
// ApplyEditResponse (or UndoResponse.session_dir) already returned to this
// same client; when omitted, the daemon reverts its most recently created
// session instead (see protocol.UndoRequest's doc comment on why a caller
// that already knows its own dir should always pass it explicitly). The
// daemon never force-overwrites a file that changed since the apply run --
// UndoResponse.guarded lists exactly which paths were left alone, and a
// caller must surface that honestly rather than imply a full revert.
export async function undoEdits(clientName: string, workspace: string, backupSessionDir?: string): Promise<UndoResponse> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise((resolve, reject) => {
    // Same close-before-reply guard as applyEdit (see its comment): a clean
    // daemon shutdown mid-undo must reject, not hang.
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as UndoResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (settled) {
        return;
      }
      settled = true;
      reject(err);
    });
    socket.once('close', () => {
      if (settled) {
        return;
      }
      settled = true;
      reject(new Error('daemon closed the connection before replying (it may have been stopped or restarted; try again)'));
    });

    const req: UndoRequest = { protocol_version: PROTOCOL_VERSION, undo: true, workspace };
    if (backupSessionDir) {
      req.backup_session_dir = backupSessionDir;
    }
    writeLine(socket, req);
  });
}

// searchConversations opens a fresh connection and sends exactly one
// SearchRequest, asking the daemon to run a lexical (FTS5) search over its
// cross-session conversation memory -- the TS equivalent of undoEdits above,
// same single-request/response shape. workspace is sent for convention only;
// the daemon always resolves search against its own configured workspace
// root (see protocol.SearchRequest's doc comment), never a client-supplied
// path. limit is omitted when not given, letting the daemon apply its own
// default cap.
export async function searchConversations(
  clientName: string,
  workspace: string,
  query: string,
  limit?: number
): Promise<SearchResponse> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise((resolve, reject) => {
    // Same close-before-reply guard as applyEdit (see its comment): a clean
    // daemon shutdown mid-search must reject, not hang.
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as SearchResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (settled) {
        return;
      }
      settled = true;
      reject(err);
    });
    socket.once('close', () => {
      if (settled) {
        return;
      }
      settled = true;
      reject(new Error('daemon closed the connection before replying (it may have been stopped or restarted; try again)'));
    });

    const req: SearchRequest = { protocol_version: PROTOCOL_VERSION, search: true, workspace, query };
    if (limit) {
      req.limit = limit;
    }
    writeLine(socket, req);
  });
}

// preflightHandshake opens a connection purely to read
// HandshakeResponse.persisted_history, then closes without ever sending a
// PromptRequest -- mirroring clients/tui/main.go's runChat, the ONLY place
// in that client allowed to consume persisted_history. Callers must not
// call this again mid-session and merge the result into an ongoing
// conversation; see the field's doc comment in protocol/protocol.go for why.
/** protocol.HistoryEntry: one chat in history (the current one, or a saved one). */
export interface ChatHistoryEntry {
  id?: string;
  current?: boolean;
  title: string;
  last_prompt?: string;
  started?: string;
  ended?: string;
  turns: number;
  incomplete?: string;
  saved_as?: string;
  unsaved?: boolean;
  bookmarked?: boolean;
}

/** protocol.HistoryResponse. */
export interface ChatHistoryResponse {
  protocol_version: number;
  entries?: ChatHistoryEntry[];
  entry?: ChatHistoryEntry;
  turns?: Turn[];
  pruned?: number;
  compacted?: number;
  error?: string;
  /** The shared chat's revision after resume, compact or current. */
  chat_revision?: string;
  /** current only: turns continue the chat the client shows, rather than replace it. */
  append?: boolean;
}

export type ChatHistoryAction = 'list' | 'save' | 'show' | 'resume' | 'delete' | 'bookmark' | 'unbookmark' | 'compact' | 'current';

// chatHistory sends one protocol.HistoryRequest (discriminated by "chats") and
// returns the reply. The daemon's chat archive is shared with the terminal
// client's /history, so both see the same chats.
export async function chatHistory(
  clientName: string,
  action: ChatHistoryAction,
  // tier: the model the panel has chosen, so compact's summary is written by it.
  // since: current's starting point, the chat_revision the panel already shows.
  opts: { id?: string; query?: string; spec?: string; name?: string; tier?: string; since?: string } = {},
): Promise<ChatHistoryResponse> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (!settled) {
        settled = true;
        socket.destroy();
        resolve(obj as ChatHistoryResponse);
      }
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the history request'));
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, chats: true, action, ...opts });
  });
}

// resetChat starts a new chat on the daemon side -- PromptRequest.reset, the
// server half of the terminal's ctrl+n. VS Code's "+" used to clear only the
// panel, so the daemon kept appending to one endless chat and the next window
// rehydrated all of it. Resolves with the new chat's revision ('' from a daemon
// that keeps none).
export async function resetChat(clientName: string): Promise<string> {
  const { socket } = await connectToDaemon(clientName);
  return new Promise<string>((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      const t = obj as { done?: boolean; error?: string; chat_revision?: string };
      if (!settled && (t.done || t.error)) {
        settled = true;
        socket.destroy();
        if (t.error) {
          reject(new Error(t.error));
        } else {
          resolve(t.chat_revision ?? '');
        }
      }
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        resolve('');
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, prompt: '', reset: true });
  });
}

// sendConnect hands the daemon a key (or a show/forget request) and returns its
// answer. One request, one reply, like fetchAvailableTiers -- but with no
// timeout of its own: proving a key means the daemon asking the provider, and
// for a provider whose models must be tried one by one that takes seconds.
export async function sendConnect(
  clientName: string,
  req: Omit<ConnectRequest, 'protocol_version' | 'connect'>,
): Promise<ConnectResponse> {
  const { socket, handshake } = await connectToDaemon(clientName);
  // A backup key goes only to a daemon that keeps one: an older daemon ignores
  // `backup` and would take the key as the key in use, replacing it.
  if (req.backup && !(handshake.features ?? []).includes(FEATURE_BACKUP_KEY)) {
    socket.destroy();
    throw new Error(DAEMON_PREDATES_BACKUP);
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as ConnectResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the connect request'));
      }
    });
    const wire: ConnectRequest = { protocol_version: PROTOCOL_VERSION, connect: true, ...req };
    writeLine(socket, wire);
  });
}

/** protocol.MCPServerInfo: one configured third-party MCP server. */
export interface MCPServerInfo {
  name: string;
  /** The program and its arguments, as one line. */
  command: string;
  /** MCP_SOURCE_CONFIG (the daemon's models.json) or MCP_SOURCE_USER (added). */
  source: string;
  disabled?: boolean;
  /** The same server in parts (FEATURE_MCP_MANAGE). env is NAMES only. */
  program?: string;
  args?: string[];
  env?: string[];
  cwd?: string;
  /** The names in env the server runs without (a catalog's required: false). */
  env_optional?: string[];
  /** The names in env the daemon has no value for (FEATURE_MCP_ENV), optional ones aside. */
  env_missing?: string[];
  /** The names in env with a value in the daemon's key file (FEATURE_MCP_SECRETS). */
  env_stored?: string[];
  /** The last start: '' not since the daemon began, MCP_STATE_RUNNING or MCP_STATE_FAILED. */
  state?: string;
  /** Why it failed, in the server's own words where it gave any. */
  state_detail?: string;
  /** Tools it offered when last listed (FEATURE_MCP_CHECK). */
  tool_count?: number;
  /** Why a started server's tools could not be listed. */
  tools_error?: string;
  /** The daemon's one-line status: "✔ Connected (5 tools)", "✘ Failed to connect: …". */
  status_line?: string;
  /** Problems that do not stop it, such as a ${VAR} with no value. */
  warnings?: string[];
  /** Whether tool_count is known (a started server not yet listed has none). */
  tools_listed?: boolean;
  /** A remote server (FEATURE_MCP_REMOTE): 'http' or 'sse', its URL (query values hidden), header names. */
  transport?: string;
  url?: string;
  headers?: string[];
  /** Headers kept as keys with no value stored yet. */
  headers_missing?: string[];
  /** A sign-in token is stored for this remote server (FEATURE_MCP_OAUTH). */
  signed_in?: boolean;
  /** A server the project's .mcp.json proposes (FEATURE_MCP_PROJECT): 'pending' | 'approved' | 'rejected'. */
  approval?: string;
  digest?: string;
  project_file?: string;
  /** FEATURE_MCP_KEEP: kept running between a chat's messages; a copy runs now, idle this long. */
  keep_running?: boolean;
  kept?: boolean;
  kept_idle_seconds?: number;
}

/** protocol.FeatureMCPKeep: the keep and keep_off actions (/mcp-server keep). */
export const FEATURE_MCP_KEEP = 'mcp_keep';

export const MCP_STATE_NEEDS_AUTH = 'needs_auth';
/** protocol.FeatureMCPOAuth: sign in to a remote server in the browser. */
export const FEATURE_MCP_OAUTH = 'mcp_oauth';

export const MCP_STATE_RUNNING = 'running';
export const MCP_STATE_FAILED = 'failed';

export const MCP_SOURCE_CONFIG = 'config';
export const MCP_SOURCE_USER = 'user';
/** protocol.MCPCwdWorkspace: start the server inside the project. */
export const MCP_CWD_WORKSPACE = 'workspace';
/** protocol.FeatureMCPAdmin / FeatureMCPManage, from HandshakeResponse.features. */
export const FEATURE_MCP_ADMIN = 'mcp_admin';
export const FEATURE_MCP_MANAGE = 'mcp_manage';
/** protocol.FeatureMCPEnv: the daemon takes a server's key (set_env) and reports env_missing and state. */
export const FEATURE_MCP_ENV = 'mcp_env';
/** protocol.FeatureMCPSecrets: the daemon keeps server keys in ~/.mochiii/mcp-secrets.json itself. */
export const FEATURE_MCP_SECRETS = 'mcp_secrets';
/** protocol.FeatureMCPCheck: check, get and add_json, and status lines with tool counts. */
export const FEATURE_MCP_CHECK = 'mcp_check';
/** protocol.FeatureMCPRemote: servers reached at a URL, with headers. */
export const FEATURE_MCP_REMOTE = 'mcp_remote';

/** servers lists the configured servers WITHOUT starting any; list starts them all to ask for their tools. */
export type MCPAction =
  | 'list'
  | 'servers'
  | 'tools'
  | 'add'
  | 'update'
  | 'remove'
  | 'enable'
  | 'disable'
  | 'set_env'
  | 'check'
  | 'get'
  | 'add_json'
  | 'auth_start'
  | 'auth_wait'
  | 'auth_complete'
  | 'auth_cancel'
  | 'sign_out'
  | 'approve'
  | 'reject'
  | 'keep'
  | 'keep_off';

/** protocol.MCPRequest. */
export interface MCPRequest {
  protocol_version: number;
  mcp: true;
  action: MCPAction;
  name?: string;
  command?: string;
  args?: string[];
  /** Variable NAMES passed through from the daemon's environment; never a value. */
  env?: string[];
  /** add/update: the names in env the server runs without; not reported missing. */
  env_optional?: string[];
  cwd?: string;
  /** The user's typed agreement that the server runs with their full privileges. */
  acknowledged_unconfined?: boolean;
  /** set_env's variable and its value ('' forgets it). The value is a secret. */
  env_name?: string;
  env_value?: string;
  /** add/update: values for names in env, for this server only (FEATURE_MCP_SECRETS). Secrets. */
  env_values?: Record<string, string>;
  /** check: a longer wait for a first start, at most 120 seconds. */
  connect_timeout_seconds?: number;
  /** add_json: one server's entry from another MCP client, as an object. */
  json?: unknown;
  /** A remote server: 'http' or 'sse', its URL, and headers (a plain value is kept as a key). */
  transport?: string;
  url?: string;
  headers?: Record<string, string>;
  /** set_env: a remote server's header to set, instead of a variable. */
  header_name?: string;
  /** auth_wait / auth_complete / auth_cancel: the sign-in; auth_complete's pasted address. */
  auth_id?: string;
  callback_url?: string;
  /** approve: the digest of the definition the warning described. */
  digest?: string;
}

/** protocol.MCPResponse. */
export interface MCPResponse {
  protocol_version: number;
  ok: boolean;
  agent_mode: boolean;
  report?: string;
  servers?: MCPServerInfo[];
  /** add/update were NOT performed: detail says what is being agreed to. */
  needs_acknowledgement?: boolean;
  detail?: string;
  notes?: string[];
  error?: string;
  /** tools answers the 'tools' action: this daemon's own tools (FEATURE_MCP_TOOLS). */
  tools?: MCPToolInfo[];
  /** A sign-in (FEATURE_MCP_OAUTH): its id, the address to open, 'pending' | 'done' | 'failed'. */
  auth_id?: string;
  auth_url?: string;
  auth_state?: string;
  expires_in_seconds?: number;
  /** approve's first answer: the definition the warning describes. */
  digest?: string;
}

/** protocol.MCPToolInfo: one tool and what it takes to run it. */
export interface MCPToolInfo {
  name: string;
  lane: string;
  /** 'yes', 'network' or 'NO', as the report's column. */
  confined: string;
  /** 'allow', 'ask' or 'deny'. */
  policy: string;
  description?: string;
}

/** The daemon lists its own tools without starting servers (protocol.FeatureMCPTools). */
export const FEATURE_MCP_TOOLS = 'mcp_tools';

// sendMCP asks the RUNNING daemon about its MCP servers, or changes the ones the
// user added -- the same request the terminal's /mcp-server sends. Only the
// daemon that answers prompts knows which servers it will start, so the panel
// asks it rather than a second copy of the binary. features is the daemon's
// handshake list, so a caller can tell a daemon that predates the request
// (which would read it as an empty prompt) from one that refused it.
export async function sendMCP(
  clientName: string,
  req: Omit<MCPRequest, 'protocol_version' | 'mcp'>,
): Promise<{ resp: MCPResponse; features: string[] }> {
  const { socket, handshake } = await connectToDaemon(clientName);
  const features = handshake.features ?? [];
  if (!features.includes(FEATURE_MCP_ADMIN)) {
    socket.destroy();
    throw new Error(`this daemon predates MCP server management; ${RESTART_HINT} to start the one this extension ships`);
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve({ resp: obj as MCPResponse, features });
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the MCP request'));
      }
    });
    const wire: MCPRequest = { protocol_version: PROTOCOL_VERSION, mcp: true, ...req };
    writeLine(socket, wire);
  });
}

// daemonInfo is what the handshake says about the daemon itself, for the
// Account and Settings pages: its version, and the features it understands.
export async function daemonInfo(clientName: string): Promise<{ version: string; features: string[] }> {
  const { socket, handshake } = await connectToDaemon(clientName);
  socket.destroy();
  return { version: handshake.daemon_version ?? '', features: handshake.features ?? [] };
}

// spendStatus asks for the spend limits (PromptRequest.budget_action
// "status"); it calls no model. undefined when the daemon has no limits to
// report (it predates them, or spend tracking is off).
export async function spendStatus(clientName: string, session = '', action: 'status' | 'more' = 'status'): Promise<SpendStatus | undefined> {
  const { socket, handshake } = await connectToDaemon(clientName);
  if (!(handshake.features ?? []).includes(FEATURE_SPEND_LIMITS)) {
    socket.destroy();
    return undefined;
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      const tok = obj as TokenResponse & { spend?: SpendStatus };
      if (tok.error) {
        reject(new Error(tok.error));
        return;
      }
      resolve(tok.spend);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the spend request'));
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, prompt: '', budget_action: action, ...(session ? { session } : {}) });
  });
}

// MOCHIII ON GITHUB (protocol/github.go): the token is the daemon's, kept in
// ~/.mochiii/github.json for every client, so one connected in the terminal
// works here and the reverse.
export const FEATURE_GITHUB = 'github';
// protocol.FeatureAttachedOutput: PromptRequest.attached is understood.
export const FEATURE_ATTACHED_OUTPUT = 'attached_output';

export interface AttachedOutput {
  command: string;
  output: string;
}

export interface GitHubRequest {
  action: 'status' | 'connect' | 'use' | 'disconnect' | 'issue' | 'issues' | 'pr' | 'prs' | 'log';
  number?: number;
  label?: string;
  // For connect only. Sent once, never kept by this client.
  token?: string;
}

export interface GitHubResponse {
  text?: string;
  attach?: boolean;
  connected?: boolean;
  login?: string;
  repo?: string;
  error?: string;
}

// The terminal's errDaemonPredatesGitHub, with this client's way to restart.
export const DAEMON_PREDATES_GITHUB =
  'the running daemon is older than this client and cannot reach GitHub -- restart it: run "Mochiii: Restart Daemon"';

// sendGitHub hands the daemon one GitHub request and returns its answer. It
// calls no model.
export async function sendGitHub(clientName: string, req: GitHubRequest): Promise<GitHubResponse> {
  const { socket, handshake } = await connectToDaemon(clientName);
  if (!(handshake.features ?? []).includes(FEATURE_GITHUB)) {
    socket.destroy();
    throw new Error(DAEMON_PREDATES_GITHUB);
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as GitHubResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the GitHub request'));
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, github: true, ...req });
  });
}

// THE RULES THE USER SAVES FOR THIS PROJECT (protocol/rules.go): kept by the
// daemon for every client, so a rule saved here holds in the terminal too.
export const FEATURE_RULES = 'rules';

export interface RulesRequest {
  action: 'list' | 'add' | 'remove';
  text?: string;
  number?: number;
}

export interface RulesResponse {
  rules?: string[];
  removed?: string;
  unused?: number;
  path?: string;
  error?: string;
}

// The terminal's errDaemonPredatesRules, with this client's way to restart.
export const DAEMON_PREDATES_RULES =
  'the running daemon is older than this client and cannot keep rules -- restart it: run "Mochiii: Restart Daemon"';

// sendRules asks the daemon to list, add or remove a rule, and returns its
// answer: the rules as they now stand. It calls no model.
export async function sendRules(clientName: string, req: RulesRequest): Promise<RulesResponse> {
  const { socket, handshake } = await connectToDaemon(clientName);
  if (!(handshake.features ?? []).includes(FEATURE_RULES)) {
    socket.destroy();
    throw new Error(DAEMON_PREDATES_RULES);
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as RulesResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the rules request'));
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, rules: true, ...req });
  });
}

// sendBudget is the terminal's sendBudget (clients/tui/budget.go): where the
// limits stand, or another allotment of one that is near. It calls no model,
// and it names session, so the daemon answers for this run as well as the day.
export async function sendBudget(clientName: string, session: string, action: 'status' | 'more'): Promise<SpendStatus> {
  const { handshake, socket } = await connectToDaemon(clientName);
  socket.destroy();
  if (!(handshake.features ?? []).includes(FEATURE_SPEND_LIMITS)) {
    throw new Error('the running daemon is older than /budget -- restart it: run "Mochiii: Restart Daemon"');
  }
  const st = await spendStatus(clientName, session, action);
  if (!st) {
    throw new Error('the daemon answered without the limits');
  }
  return st;
}

// preflightSession is preflightHandshake plus the daemon's needs_api_key, which
// the panel uses to ask for a key when the first question is sent rather than
// letting that question fail.
export async function preflightSession(
  clientName: string,
): Promise<{ turns: Turn[]; needsApiKey: boolean; chatRevision: string }> {
  const { socket, handshake } = await connectToDaemon(clientName);
  socket.destroy();
  return {
    turns: handshake.persisted_history ?? [],
    needsApiKey: handshake.needs_api_key === true,
    chatRevision: handshake.chat_revision ?? '',
  };
}

export async function preflightHandshake(clientName: string): Promise<Turn[]> {
  const { socket, handshake } = await connectToDaemon(clientName);
  socket.destroy();
  return handshake.persisted_history ?? [];
}

// THIS PROJECT'S INSTRUCTIONS: MOCHIII.md (protocol/instructions.go). The daemon
// reads, bounds, scrubs and fences the file and keeps the answer about it; this
// client only asks and shows (instructionsCommands.ts, instructionsGate.ts).
export const FEATURE_PROJECT_INSTRUCTIONS = 'project_instructions';
export const CAP_INSTRUCTIONS = 'instructions';
export const INSTRUCTIONS_FILE = 'MOCHIII.md';
export const PROJECT_COMMANDS_DIR = '.mochiii/commands';
export const PROJECT_SKILLS_DIR = '.mochiii/skills';
/** protocol.InstructionsDraftMode: the turn that drafts MOCHIII.md from the code. */
export const INSTRUCTIONS_DRAFT_MODE = 'instructions';

/** protocol.InstructionsState. */
export interface InstructionsState {
  file?: string;
  exists?: boolean;
  bytes?: number;
  lines?: number;
  truncated?: boolean;
  decided?: boolean;
  trusted?: boolean;
  changed?: boolean;
  lines_seen?: number;
  unreadable?: string;
  skills?: number;
  skills_changed?: string[];
}

/** protocol.InstructionsRequest's action and text. */
export interface InstructionsRequest {
  action: 'state' | 'trust' | 'distrust' | 'seen' | 'write' | 'append' | 'view' | 'import' | 'skills' | 'skill_fetch';
  text?: string;
}

/** protocol.FeatureSkills: the daemon reads skills, lists and fetches them, and takes a skill with a question. */
export const FEATURE_SKILLS = 'skills';

/** protocol.SkillInfo: one skill as /skills shows it. */
export interface SkillInfo {
  name: string;
  /** "yours" (~/.mochiii/skills) or "project". */
  source: string;
  description?: string;
  allowed_tools?: string[];
  notes?: string[];
  in_use?: boolean;
  truncated?: boolean;
  /** The files run_skill_script can run, as the daemon decides it. */
  scripts?: string[];
  /** Why a folder is not used at all. */
  problem?: string;
}

/** protocol.SkillFile: one fetched file; data is Go's []byte, so base64. */
export interface SkillFile {
  path: string;
  data?: string;
}

/** protocol.SkillFetch: a skill fetched for /skills add, read by the daemon's parser. */
export interface SkillFetch {
  from: string;
  info: SkillInfo;
  files?: SkillFile[];
  skipped?: string[];
  folders?: string[];
}

/** protocol.InstructionsResponse. */
export interface InstructionsResponse extends InstructionsState {
  preview?: string;
  text?: string;
  source?: string;
  importable?: string;
  backup_dir?: string;
  /** Answers 'skills'. */
  skill_list?: SkillInfo[];
  /** Answers 'skill_fetch'. */
  fetched?: SkillFetch;
  error?: string;
}

// daemonHasFeature reports whether the daemon answering here offers feature in
// its handshake (FEATURE_SKILLS, say); false when there is none to ask.
export async function daemonHasFeature(clientName: string, feature: string): Promise<boolean> {
  try {
    const { socket, handshake } = await connectToDaemon(clientName);
    socket.destroy();
    return (handshake.features ?? []).includes(feature);
  } catch {
    return false;
  }
}

// The terminal's errDaemonPredatesInstructions, with this client's way to restart.
export const DAEMON_PREDATES_INSTRUCTIONS =
  'the running daemon is older than this client and cannot use ' + INSTRUCTIONS_FILE +
  ' -- restart it: run "Mochiii: Restart Daemon"';

// sendInstructions asks the daemon about this project's MOCHIII.md, or to change
// the answer about it, and returns its answer. It calls no model.
export async function sendInstructions(clientName: string, req: InstructionsRequest): Promise<InstructionsResponse> {
  const { socket, handshake } = await connectToDaemon(clientName);
  if (!(handshake.features ?? []).includes(FEATURE_PROJECT_INSTRUCTIONS)) {
    socket.destroy();
    throw new Error(DAEMON_PREDATES_INSTRUCTIONS);
  }
  return new Promise((resolve, reject) => {
    let settled = false;
    const decoder = new LineDecoder((obj) => {
      if (settled) {
        return;
      }
      settled = true;
      socket.destroy();
      resolve(obj as InstructionsResponse);
    });
    socket.on('data', (chunk: Buffer) => decoder.feed(chunk));
    socket.once('error', (err) => {
      if (!settled) {
        settled = true;
        reject(err);
      }
    });
    socket.once('close', () => {
      if (!settled) {
        settled = true;
        reject(new Error('daemon closed before answering the instructions request'));
      }
    });
    writeLine(socket, { protocol_version: PROTOCOL_VERSION, instructions: true, ...req });
  });
}
