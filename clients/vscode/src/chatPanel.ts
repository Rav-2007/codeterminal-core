import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';
import { ATTACH_LIMITS, AttachmentError, extractAttachmentFile } from './attachmentExtract';
import { resolveConfigPathSetting } from './daemonBinary';

// fs and path used to be imported here solely to build executable paths out of
// the workspace. Both uses were the vulnerability; there are now zero callers,
// and leaving the imports would invite the next one.
//
// child_process is gone for the same reason. Every local command that runs
// something now lives behind runLocalCommand, in a file that does not import
// vscode and can therefore be driven against a hostile workspace by
// src/test/suite/localCommandsHostile.test.ts. A spawn added back here would be
// outside that guard.
import { LocalCommandHost, runLocalCommand } from './localCommands';

import {
  AttachedOutput,
  GitHubRequest,
  GitHubResponse,
  TaskStatus,
  SpendStatus,
  APPROVAL_APPROVE,
  APPROVAL_APPROVE_FOR_SPEC,
  APPROVAL_DENY,
  ChatHistoryResponse,
  Degradation,
  EditBlockWire,
  EditRejectionWire,
  GroundingInfo,
  HistoryInfo,
  IncompleteInfo,
  ToolActivity,
  ToolApprovalRequest,
  Turn,
  TurnUsage,
  applyEdit,
  fetchAvailableTiers,
  preflightSession,
  sendConnect,
  probeDaemon,
  chatHistory,
  resetChat,
  streamPrompt,
  TurnError,
  undoEdits,
  WorkingCopyInfo,
  sendGitHub,
  sendRules,
  sendBudget,
  sendMCP,
  sendInstructions,
  daemonHasFeature,
  FEATURE_SKILLS,
  InstructionsState,
  INSTRUCTIONS_DRAFT_MODE,
  INSTRUCTIONS_FILE,
  PROJECT_COMMANDS_DIR,
  spendStatus,
} from './daemonClient';
import { ChatHost, panelHost, viewHost } from './chatHost';
import { OPEN_CHAT_IN_NEW_WINDOW_COMMAND } from './chatWindow';
import { ONCE_PER_SESSION, freshDegradations } from './degradedOnce';
import { ChatLocation, chatElsewhereHtml, chatElsewhereOptions } from './chatElsewhere';
import { activeWorkingFolder } from './workingFolder';
import { autoAskLine, autoAsks, editAsks } from './autoAccess';
import { askAutoConsent, autoAccepted, autoNeedsConsent } from './autoConsent';
import { askInstructions, askSkillAdd, listProjectCommands } from './instructionsGate';
import { plainText } from './plainText';
import {
  EMPTY_SET,
  UserCommand,
  UserCommandSet,
  expandUserCommand,
  offeredUserCommands,
  projectCommandsShown,
  readCommandFolder,
  readUserCommands,
  SOURCE_PROJECT,
  userCommandLine,
  userCommandSummary,
} from './userCommands';
import {
  INSTRUCTIONS_DRAFT_PROMPT,
  answeredLine,
  changedInstructionsLine,
  changedSkillsLine,
  fileUsable,
  needsAnswer,
  viewedInstructions,
} from './instructionsCommands';
import { PlanItem, TaskProgress, TaskRun, isContinuation, progressText, stopKind } from './taskRun';
import { ConnectOutcome, connectKey, hasConnectKey } from './connectBridge';
import {
  ANY_KEY_CHOICE,
  BACKUP_LOCAL_NOTE,
  formatBackupResult,
  keyMismatch,
  modelChoices,
  providerChoices,
  providerLabel,
} from './connectFlow';
import { ICONS, chatPagesMarkup, chatPagesStyles, headerPageButtons } from './chatPages/markup';
import { ChatPagesHost, currentPagesContext } from './chatPages/pagesHost';
import { McpPopupHost, mcpPopupHost, setMcpPopupHost } from './mcpPopup';
import { answerFontFaces, answerFontPreload, chatLookStyles } from './chatLook';
import { mcpMarketplaceStyles } from './mcpMarketplace';
import { editorContextForPrompt, withoutEditorState } from './editorContext';
import { DAEMON_TASK_MODES, taskEndLine, taskSegmentLine } from './huntTask';
import { isProtectedPath, isSecretName, projectTree } from './projectTree';
import { GITHUB_CONNECT_CANCELLED, GITHUB_NO_TOKEN, GITHUB_TOKEN_PROMPT, attachedNames, formatGitHubResult } from './githubCommands';
import { CLIENT_SESSION, UsageTotals, newConversationId, sessionUsage } from './spendCommands';
import { SLASH_CATALOG, lookupSlash, parseModelCommand, parseSlash, parseTeamCommand, steeredPrompt, unknownCommandNote } from './slashCommands';
import {
  SpecGrants,
  activatedText,
  appliedSpec,
  getActiveSpec,
  parseSpecCommand,
  setActiveSpec,
  specAction,
  specReportText,
  taskListText,
  workingCopyText,
} from './specWorkflow';

export class DiffContentProvider implements vscode.TextDocumentContentProvider {
  static scheme = 'mochiii-diff';
  private static contents = new Map<string, string>();

  static register(context: vscode.ExtensionContext) {
    context.subscriptions.push(
      vscode.workspace.registerTextDocumentContentProvider(this.scheme, new DiffContentProvider())
    );
  }

  static addContent(content: string, filename: string): vscode.Uri {
    const id = Math.random().toString(36).substring(2);
    this.contents.set(id, content);
    // Use filename in the path so the diff editor tab title looks better (e.g. Snippet.go)
    return vscode.Uri.parse(`${this.scheme}:${filename}?id=${id}`);
  }

  provideTextDocumentContent(uri: vscode.Uri): string {
    const id = uri.query.replace('id=', '');
    return DiffContentProvider.contents.get(id) || '';
  }
}

export const CLIENT_NAME = 'mochiii-vscode';

// The name of the file open in the editor, '' when there is none: the ＋
// menu's "Current file" row says which file it would add.
function activeFileName(): string {
  const doc = vscode.window.activeTextEditor?.document;
  return doc && doc.uri.scheme === 'file' ? path.basename(doc.uri.fsPath) : '';
}
// The panel's view type: what VS Code records for a panel left open at exit,
// and what package.json's onWebviewPanel activation event and extension.ts's
// serializer are keyed on. All three must agree.
export const CHAT_VIEW_TYPE = 'mochiiiChat';

// The SIDEBAR VIEW's id, which is a different thing from CHAT_VIEW_TYPE above
// and must not be conflated with it. CHAT_VIEW_TYPE identifies an editor-tab
// webview panel (and its serializer); this identifies the view contributed
// under package.json's `views`, is what registerWebviewViewProvider is keyed
// on, and is what `<id>.focus` -- the command VS Code creates for every
// contributed view -- resolves to. package.json and extension.ts must agree
// with this string.
export const CHAT_VIEW_ID = 'mochiii.chatView';

// The same chat's second sidebar home: a view in Mochiii's own ACTIVITY BAR
// container, so Mochiii has an icon beside Explorer, Search and the other
// agents, as Claude Code and Codex do (2026-10-15). CHAT_VIEW_ID stays in the
// secondary side bar, beside the files. One conversation, one live host at a
// time: see chatElsewhere.ts.
export const CHAT_ACTIVITY_VIEW_ID = 'mochiii.chatViewActivity';

/** Every contributed chat view id; package.json and extension.ts must agree. */
export const CHAT_VIEW_IDS: readonly string[] = [CHAT_VIEW_ID, CHAT_ACTIVITY_VIEW_ID];

// How long the panel waits for the daemon to answer when it opens. Mochiii
// starts only when it is used (package.json activationEvents), so the command
// that opened this panel is usually what started the daemon a moment ago --
// and a panel VS Code restores after a restart always is.
// The error class of a question held back because no key is in use
// (connectThenStart). Client-side: the daemon never sends it.
export const NO_KEY_CLASS = 'no_key';

// The image types a paste may attach, and the file extension each is read as
// (onPastedImage); the same kinds the + Image picker offers.
const PASTED_IMAGE_TYPES: ReadonlyMap<string, string> = new Map([
  ['image/png', 'png'],
  ['image/jpeg', 'jpg'],
  ['image/webp', 'webp'],
  ['image/gif', 'gif'],
  ['image/bmp', 'bmp'],
]);

const PREFLIGHT_WAIT_MS = 15_000;
const PREFLIGHT_RETRY_MS = 300;

// chatWebviewOptions is what the webview may do, for a new panel and for one
// VS Code restores: scripts on, and local files from media/ and nowhere else.
function chatWebviewOptions(extensionUri: vscode.Uri): vscode.WebviewOptions {
  return { enableScripts: true, localResourceRoots: [vscode.Uri.joinPath(extensionUri, 'media')] };
}

// showElsewhere turns a chat view into the "open elsewhere" placeholder. The
// view may already be gone (it was torn down for re-resolution), and then
// there is nothing to show and nothing to do.
function showElsewhere(webview: vscode.Webview, viewId: string, where: ChatLocation, busy: boolean): void {
  try {
    webview.options = chatElsewhereOptions();
    webview.html = chatElsewhereHtml(viewId, where, busy);
  } catch {
    // Disposed webview: the view will be resolved afresh when shown again.
  }
}

// turnsFromWire keeps only "user"/"assistant" roles, mirroring
// clients/tui/chat.go's turnsFromProtocol -- defense in depth even though
// the daemon has already re-validated these roles server-side.
//
// And each user turn as the user TYPED it: the daemon stores the prompt text,
// which carries the editor-state block the turn was sent with, and every turn
// that enters this panel from the daemon comes through here. Without this a
// reopened or compacted chat re-sent every stale copy of the open file as
// history (withoutEditorState).
const CONTINUED = '(Mochiii continued the task by itself)';
// The provider failures worth another try (modelerror.go's classes).
const RETRYABLE_ERRORS = new Set(['rate_limited', 'upstream_unavailable', 'no_response']);
const PROGRESS_MS = 1000;
const SPEND_POLL_MS = 3000;
// Reasoning kept from a part for the next one's handoff.
const MAX_THOUGHTS = 4000;

// revisionEpoch is the process a chat revision came from: "epoch.gen.last"
// (daemon/chatsync.go), the epoch telling one daemon process's revisions from
// another's. '' for a revision not of that shape.
function revisionEpoch(revision: string): string {
  const parts = revision.split('.');
  return parts.length === 3 ? parts[0] : '';
}

function turnsFromWire(turns: Turn[] | undefined): Turn[] {
  if (!turns) {
    return [];
  }
  return turns
    .filter((t) => t.role === 'user' || t.role === 'assistant')
    .map((t) => {
      if (t.role !== 'user') return t;
      const typed = withoutEditorState(t.content);
      // A handoff is stored as a prompt, and was typed by nobody (taskRun.ts).
      return { ...t, content: isContinuation(typed) ? CONTINUED : typed };
    });
}

// ChatPanel owns exactly one webview panel and the extension-host side of
// one conversation: the transcript (source of truth for building the next
// PromptRequest.History, mirroring buildHistory in clients/tui/chat.go) and
// the in-flight connection, if any.
// The connect popup while it is open (ChatPanel.openConnect). outcome is set
// once a key has been connected from it, so leaving the model step after that
// reports the connect rather than a cancel.
interface ConnectPending {
  promise: Promise<ConnectOutcome>;
  resolve: (o: ConnectOutcome) => void;
  base: string;
  currentBase: string;
  keyInForce: boolean;
  inForce: string;
  outcome?: ConnectOutcome;
}

export class ChatPanel {
  private static current: ChatPanel | undefined;

  // The container this chat is rendered in: a sidebar view or an editor tab.
  // See chatHost.ts for the four ways the two differ and why this is an
  // interface rather than two copies of this class.
  private readonly host: ChatHost;
  // Which contributed view hosts it, when a view does: there are two
  // (CHAT_VIEW_IDS), and the one the chat leaves must say where it went.
  private viewId: string | undefined;
  private readonly disposables: vscode.Disposable[] = [];
  // Set while a prompt the webview marked as a retry ("Try again") is being
  // dispatched; startModelTurn reads it. See the retry note there.
  private retryingPrompt = false;
  // Provider-level notices (degradedOnce.ts): shown in the strip the first
  // time, then kept here for the Account page's Privacy section.
  private readonly seenProviderNotes = new Set<string>();
  readonly providerNotes = new Map<string, string>();
  private transcript: Turn[] = [];
  // Ids for attachment chips, so a reply finds the chip it belongs to.
  private attachmentSeq = 0;
  private pastedImageSeq = 0;
  // The composer's effort picker. '' is Auto: no reasoning_effort is sent and the
  // model uses its own default.
  private reasoningEffort: '' | 'low' | 'medium' | 'high' = '';
  private inFlight: AbortController | undefined;

  // preferredTier is the models.json tier name chosen via /model <name>.
  // Empty means default routing. Sent as PromptRequest.tier on every turn.
  private preferredTier = '';
  // The model id preferredTier (or the default tier) resolves to, for /context
  // and the switch confirmation; '' until the daemon has said.
  private currentModel = '';
  // The daemon's handshake said a prompt sent now would carry no key.
  private needsApiKey = false;
  // The connect popup over the composer, while it is open: whoever opened it
  // (a question waiting for a key, /connect, a button, the first run) waits here.
  private connectPending?: ConnectPending;
  // The first-run popup opens once per panel, however often the session is read.
  private firstRunConnectShown = false;

  // THE SHARED CHAT (daemon/chatsync.go). The workspace's chat is ONE
  // conversation, and the terminal client writes to it too; this panel used to
  // read it once, when it opened, so a question asked in the terminal never
  // reached this panel -- nor the history it sent next (FOUND 2026-10-08).
  // chatSync: the daemon keeps one (it gave a revision). chatRev: the revision
  // on screen, '' when not known, which the next catch-up answers by fetching
  // the chat whole. chatQuiet: that whole fetch says nothing, because the
  // change is this panel's own. resetPending: a "+" is on its way to the
  // daemon, and fetching meanwhile could bring the old chat back.
  private chatSync = false;
  private chatRev = '';
  // This chat's id (protocol Conversation), new on "+" and on opening a chat
  // from history: an MCP server kept running is lent only to its turns.
  private conversation = newConversationId();
  private chatQuiet = false;
  private resetPending = false;
  private catchUpInFlight = false;
  // Set once the panel is closed, so work started before (the preflight's
  // wait for a starting daemon) stops instead of posting to a dead webview.
  private disposed = false;
  // True once the webview can take an attachment (its 'ready').
  private webviewReady = false;
  private static addWhenReady: vscode.Uri[] = [];

  // THE GITHUB TOKEN BOX: VS Code's own input, hidden as it is typed. Not the
  // chat page and not a setting: the token goes from here to the daemon and is
  // kept nowhere in this client. A static so a test can answer it.
  static askGitHubToken: () => Thenable<string | undefined> = () =>
    vscode.window.showInputBox({
      title: 'Mochiii: connect to GitHub',
      prompt: GITHUB_TOKEN_PROMPT,
      password: true,
      ignoreFocusOut: true,
    });

  // Where a GitHub request goes: the daemon. A static so a test can answer with
  // recorded responses instead of reaching GitHub.
  static githubSend: (clientName: string, req: GitHubRequest) => Promise<GitHubResponse> = sendGitHub;

  // Command output waiting to go with the next question, once (/issue, /pr):
  // the terminal's attached (clients/tui/attach.go).
  private attached: AttachedOutput[] = [];
  // lastGrounding is the most recent GroundingInfo for /context.
  private lastGrounding: GroundingInfo | undefined;

  // lastUsage is the most recent turn's MEASURED bill, kept so /context and
  // /cost can answer from the daemon's own accounting instead of estimating.
  // Undefined until a turn has actually reached a model.
  private lastUsage: TurnUsage | undefined;

  // The in-flight answer so far. An instance field rather than only the local
  // in startModelTurn, because a user-requested STOP has to commit what has
  // already arrived (streamPrompt's cancellation path calls neither onDone nor
  // onError, so nothing else will). Reset at the start of every turn.
  private streamingAnswer = '';

  // pendingApproval is the tool call the daemon is currently holding open,
  // together with the callback that answers it. Non-undefined ONLY while a turn
  // is suspended on a question, which is also the only time the webview has an
  // approval panel on screen.
  private pendingApproval:
    | {
        callId: string;
        respond: (decision: string, auto?: boolean) => void;
        // What was asked, for a switch to Auto while it waits.
        req: ToolApprovalRequest;
        // The spec grant this call offers, and the spec it would be held
        // under -- '' when it offers none (see onToolApprovalDecision).
        specGrant: string;
        spec: string;
        label: string;
      }
    | undefined;

  // specGrants are the commands approved "while this spec is active": in
  // memory, for one spec, and gone with the panel (specWorkflow.SpecGrants).
  private readonly specGrants = new SpecGrants();

  // Sequential edit-review state: set from the most recent response's
  // edit_proposals (the FULL list -- the daemon already sends all parsed
  // blocks, see onEditProposals below), reviewed one block at a time,
  // mirroring reviewBlocks/reviewIndex/reviewBackupDir in
  // clients/tui/chat.go. currentIndex only ever advances forward; there is
  // no pre-filtering of gate-refused blocks (unlike the TUI) -- a refusal
  // is discovered when the user clicks Apply for that block (see
  // onApplyEdit), not before it's shown. All of this resets on a new
  // prompt, same lifecycle pendingEdit used to follow, so a lagging Apply/
  // Skip click from a stale review can never act on the wrong block.
  private pendingBlocks: EditBlockWire[] = [];
  private currentIndex = 0;
  private runBackupDir: string | undefined;
  private applied = 0;
  private skipped = 0;
  private refused = 0;
  private refusalReasons: string[] = [];
  private applyInFlight = false;
  private undoInFlight = false;

  // turnMode is the latest turn's wire mode, and appliedPaths the files its
  // review applied -- so the spec a /spec turn wrote becomes active once the
  // user accepts it (specWorkflow.appliedSpec).
  private turnMode: string | undefined;
  private appliedPaths: string[] = [];

  // currentRunAutoApply is captured ONCE, from the 'prompt' message's
  // autoApply field, at the moment a prompt is sent -- mirroring the
  // webview's own autoApplyEnabled, which is read at that same instant (see
  // send() in media/main.js). It is never re-read from the webview's live
  // toggle state after that point, so flipping the toggle mid-run cannot
  // retroactively change a run already in flight (Phase 0 C).
  private currentRunAutoApply = false;

  // Set while an auto-apply run holds an edit for the person's Apply or Skip.
  private editAnswered: (() => void) | undefined;
  // Stop was pressed on this run: what would be held is skipped instead.
  private skipHeld = false;

  // FULL ACCESS IS LIVE, unlike currentRunAutoApply: the mode button moved to
  // Auto answers the question already waiting, and moved away from it asks
  // from the next one on. planTurn is what this turn was sent as, so a turn
  // begun in Plan never auto-answers, whatever the button says later.
  private liveAuto = false;
  private planTurn = false;
  private consentOpen = false;
  // THIS PROJECT'S INSTRUCTIONS (instructionsCommands.ts): the daemon's last word
  // on MOCHIII.md for the project at root, and skip when the answer could not be
  // had or kept, so a question is not held for it again in this session.
  private instr: { root: string; state?: InstructionsState; skip?: boolean } | undefined;
  private instrAsking = false;
  // YOUR OWN COMMANDS (userCommands.ts): both folders as last read, when, and
  // the catalog last posted, so the / menu is posted again only on a change.
  private userCmds: UserCommandSet = EMPTY_SET;
  private userCmdsReadAt = 0;
  private postedCatalog = '';

  // THE LONG TASK (taskRun.ts): one per prompt, over as many turns as it takes.
  private task: TaskRun | undefined;
  private taskHistory: Turn[] = [];
  // The run's session tokens when this task began: the live line counts from
  // there (spendCommands.ts CLIENT_SESSION spans every question of the run).
  private meterBase: number | undefined;
  // A paused task's Resume is on screen (afterSegment); see canCatchUp.
  private pauseShown = false;
  // /hunt: the daemon runs it as its own long task (daemon/longtask.go), one
  // request of many segments. Its id, once it has one, for Resume.
  private daemonTask: { id: string; state: string; mode: string; detail: string } | undefined;
  private resumingDaemonTask = '';
  private lastTaskSegment = 0;
  // This chat's bills, and the stops in it whose bills are still to come
  // (the terminal's chatUsage and stopsInChat).
  private chatUsage = new UsageTotals();
  private stopsInChat = 0;
  // The daemon's spending warning from a turn, shown once it has finished.
  private spendNotice = '';
  private taskPlanMode: { kind?: string; mode?: string; autoApply: boolean; skill?: string } = { autoApply: false };
  // THE SKILL /skills <name> <request> RAN (skillsCommands.ts): set just before
  // that question starts, taken by its task (taskPlanMode.skill) so each of its
  // segments carries it, and cleared by the next prompt typed. lastPrompt is
  // that prompt's Auto and mode, which the skill's question goes with.
  private turnSkill: string | undefined;
  private lastPrompt: { autoApply: boolean; mode?: string } = { autoApply: false };
  private segmentSaved: string[] = [];
  private segmentNotSaved: { file: string; why: string }[] = [];
  private segmentRunning = false;
  // For the handoff (taskRun.ts): the part's last reasoning and what it read.
  private segmentThoughts = '';
  private readonly segmentLooked = new Set<string>();
  private autoApplyDone: Promise<void> = Promise.resolve();
  private progressTimer: ReturnType<typeof setInterval> | undefined;
  private meterTokens = 0;
  private segmentSteps = 0;
  private shownSteps = 0;

  // autoApplyRunInFlight is true for exactly the duration of runAutoApply
  // (see below) -- i.e. from right after edit proposals arrive until every
  // block has been applied/refused and the summary posted. onEditProposals
  // fires (and startEditReview kicks off the auto loop) BEFORE onDone clears
  // this.inFlight, so without this separate flag a fast second prompt could
  // slip in while the auto loop is still running and clobber pendingBlocks/
  // currentIndex out from under it (clearPendingReview resets both). This
  // flag closes that window: onPrompt refuses a new turn until the previous
  // run's auto-apply loop has actually finished, not just until the model's
  // response finished streaming.
  private autoApplyRunInFlight = false;

  // THE SIDEBAR IS NOW THE DEFAULT HOME, and this is the entry point for it.
  //
  // resolveWebviewView is called by VS Code whenever the view's container
  // becomes visible, and called AGAIN after the view has been torn down -- so
  // unlike createOrShow this legitimately runs several times in one session.
  // Each call brings a FRESH webview, so an existing ChatPanel is disposed and
  // rebuilt around the new one rather than left posting into a dead view.
  //
  // The conversation survives that: it lives in the daemon, and runPreflight
  // hydrates the transcript from persisted_history exactly as it does for a
  // panel that has just opened.
  static resolveSidebarView(view: vscode.WebviewView, extensionUri: vscode.Uri, viewId: string = CHAT_VIEW_ID): void {
    // One chat at a time, wherever it lives. A sidebar view resolving while an
    // editor tab is open takes over. Released BEFORE this webview's options
    // are set: when the chat was already in this very view, release must not
    // leave its placeholder (and its script-less options) behind in it.
    const where: ChatLocation = viewId === CHAT_ACTIVITY_VIEW_ID ? 'activity' : 'secondary';
    ChatPanel.release(where, view.webview);
    view.webview.options = chatWebviewOptions(extensionUri);
    ChatPanel.current = new ChatPanel(viewHost(view), extensionUri);
    ChatPanel.current.viewId = viewId;
  }

  /**
   * offerSidebarView is what a chat view does when it is resolved or shown
   * and is not already the live host. It takes the chat when nothing else
   * needs it -- no chat yet, or one in a host the user has left, with nothing
   * running. Otherwise it says where the chat is and offers to move it: two
   * side bars can be open at once, and taking the chat just because the
   * other one was CLICKED would cut an answer, an approval or a review short.
   */
  static offerSidebarView(view: vscode.WebviewView, extensionUri: vscode.Uri, viewId: string): void {
    const cur = ChatPanel.current;
    if (cur && cur.host.webview === view.webview) {
      return;
    }
    if (!cur || (!cur.host.visible && !cur.busy)) {
      ChatPanel.resolveSidebarView(view, extensionUri, viewId);
      return;
    }
    showElsewhere(view.webview, viewId, cur.location(), cur.busy);
  }

  /** The contributed view the chat is live in, or undefined (a tab, or none). */
  static hostViewId(): string | undefined {
    return ChatPanel.current?.host.kind === 'view' ? ChatPanel.current.viewId : undefined;
  }

  // release ends the live chat ahead of a new host, and leaves the view it was
  // in saying where it went rather than holding a transcript nothing updates.
  private static release(to: ChatLocation, taking?: vscode.Webview): void {
    const prev = ChatPanel.current;
    if (!prev) {
      return;
    }
    const prevViewId = prev.host.kind === 'view' ? prev.viewId : undefined;
    const prevWebview = prev.host.webview;
    prev.dispose();
    ChatPanel.current = undefined;
    if (prevViewId && prevWebview !== taking) {
      showElsewhere(prevWebview, prevViewId, to, false);
    }
  }

  // location is where this chat is, for another host's placeholder.
  private location(): ChatLocation {
    if (this.host.kind === 'panel') {
      return 'editor';
    }
    return this.viewId === CHAT_ACTIVITY_VIEW_ID ? 'activity' : 'secondary';
  }

  // busy is work a handover would cut: an answer streaming, a tool approval
  // the daemon is holding open, a key being connected, or an edit review or
  // auto-apply part-way through.
  private get busy(): boolean {
    return (
      this.inFlight !== undefined ||
      this.pendingApproval !== undefined ||
      this.connectPending !== undefined ||
      this.autoApplyRunInFlight ||
      this.applyInFlight ||
      this.currentIndex < this.pendingBlocks.length
    );
  }

  /**
   * hostsWebview reports whether the live chat is rendered in this webview.
   *
   * Asked by the sidebar provider's visibility handler: a view that becomes
   * visible after "Open Chat in Editor" took the chat away is showing a webview
   * nothing posts to, and would sit there looking frozen. Comparing the webview
   * rather than the view is what makes this true across a re-resolve, where VS
   * Code hands back the same view object with a new webview.
   */
  static hostsWebview(webview: vscode.Webview): boolean {
    return ChatPanel.current?.host.webview === webview;
  }

  // createOrShow opens the chat as an EDITOR TAB. Now the explicit alternative
  // rather than the only option: some people want the chat in a full-width
  // column beside their code, and moving to a sidebar view would otherwise have
  // taken that away. Reached by the "Open Chat in Editor" command.
  static createOrShow(extensionUri: vscode.Uri): void {
    // ALREADY IN A TAB: reveal that tab.
    if (ChatPanel.current?.host.kind === 'panel') {
      ChatPanel.current.host.reveal();
      return;
    }
    // IN THE SIDEBAR: hand over to a tab. Asking the current host to reveal
    // itself here is what the first version did, and for a view that re-showed
    // the sidebar -- so "Open Chat in Editor" silently did nothing whenever the
    // sidebar was the host, which is the normal case. The sidebar view is NOT
    // closed (an extension must not rearrange the user's layout); it is left
    // in place and re-adopts the chat when it next becomes visible, which
    // extension.ts's visibility handler does.
    ChatPanel.release('editor');

    const panel = vscode.window.createWebviewPanel(CHAT_VIEW_TYPE, 'Mochiii Chat', vscode.ViewColumn.Beside, {
      ...chatWebviewOptions(extensionUri),
      // KEPT ON PURPOSE, against the guideline's default. VS Code's webview
      // guide says this "has high memory overhead and should only be used when
      // other persistence techniques will not work" -- and here they will not.
      // Hidden without it, the webview is destroyed and every message posted
      // meanwhile is lost, and this panel can be in the middle of things that
      // cannot be rebuilt from saved state: a tool approval the daemon is HOLDING
      // OPEN until it is answered (dropping that panel would leave the turn
      // waiting for a click that can never come), an answer still streaming,
      // and an edit review one block in. Reloading from getState would show a
      // panel that looks ready while the daemon waits for a click it can no
      // longer receive. What a restart CAN rebuild -- the chat itself -- is
      // rebuilt from the daemon (revive, below).
      retainContextWhenHidden: true,
    });

    ChatPanel.current = new ChatPanel(panelHost(panel), extensionUri);
  }

  // revive takes back a panel VS Code restored after a restart -- the one
  // that was open when the window closed -- through the serializer extension.ts
  // registers. Nothing needs carrying over from the old webview: the chat is
  // the daemon's, and the new panel hydrates from it like any panel that opens.
  static revive(panel: vscode.WebviewPanel, extensionUri: vscode.Uri): void {
    if (ChatPanel.current) {
      // One chat panel per window. A restored duplicate is closed, not kept.
      panel.dispose();
      ChatPanel.current.host.reveal();
      return;
    }
    panel.webview.options = chatWebviewOptions(extensionUri);
    ChatPanel.current = new ChatPanel(panelHost(panel), extensionUri);
  }

  // The Customize, Account and Settings pages (src/chatPages): their requests
  // arrive on this webview and are answered there, from rules.ts's tables.
  private readonly pages: ChatPagesHost;
  // The MCP pop-up's host side (mcpPopup.ts); the MCP commands open it.
  private readonly mcpPopup: McpPopupHost;

  private constructor(host: ChatHost, extensionUri: vscode.Uri) {
    this.host = host;
    this.pages = new ChatPagesHost({
      post: (m) => this.postSafe(m),
      currentTier: () => this.preferredTier,
      currentModel: () => this.currentModel,
      selectTier: (tier) => this.onSelectModel(tier),
      providerNotes: () => [...this.providerNotes.values()],
      connect: () => this.openConnect().then((r) => this.afterConnect(r, false)),
    });
    this.disposables.push(this.pages);
    this.mcpPopup = new McpPopupHost({
      post: (m) => this.postSafe(m),
      clientName: () => currentPagesContext()?.clientName ?? 'vscode',
      provider: () => currentPagesContext()?.mcpServers,
      reveal: () => this.host.reveal(),
    });
    setMcpPopupHost(this.mcpPopup);
    this.disposables.push({
      dispose: () => {
        if (mcpPopupHost() === this.mcpPopup) {
          setMcpPopupHost(undefined);
        }
      },
    });
    this.host.webview.html = this.getHtml(extensionUri);

    this.host.webview.onDidReceiveMessage((msg) => this.handleMessage(msg), null, this.disposables);
    this.host.onDidDispose(() => this.dispose(), this.disposables);
    // Coming back to this panel -- from the terminal, another editor tab,
    // another app -- is when the other client may have added to the shared
    // chat. The webview reports its own focus too ('focused'), which covers
    // clicking in from VS Code's integrated terminal: neither event below fires
    // for that.
    this.host.onDidChangeVisible((visible) => {
      if (visible) {
        void this.catchUp();
      }
    }, this.disposables);
    vscode.window.onDidChangeWindowState(
      (state) => {
        if (state.focused && this.host.visible) {
          void this.catchUp();
        }
      },
      null,
      this.disposables,
    );
    // The panel's own display settings follow the Settings UI live.
    vscode.workspace.onDidChangeConfiguration(
      (e) => {
        if (e.affectsConfiguration('mochiii.toolActivity') || e.affectsConfiguration('mochiii.developerDiagnostics')) {
          this.postUiSettings();
        }
      },
      null,
      this.disposables,
    );

    // TELL THE METER WHAT THE OPEN FILE COSTS, and keep telling it.
    //
    // The context meter is the one place the user can see that switching to a
    // 4,000-line file just added 6k tokens to their next question. That is only
    // true if it updates when they switch, so both events are wired: the file
    // changing and the selection inside it changing (a selection is sent in full
    // and is frequently the larger half).
    //
    // onDidChangeTextEditorSelection fires on every cursor move, including every
    // keystroke of a drag-select, so the work behind it must stay cheap --
    // collectEditorContext reads an already-open document and clips, and posts a
    // single number.
    const postEditorContext = (): void => {
      this.postSafe({ type: 'editorContext', chars: editorContextForPrompt(workspacePath()).length, file: activeFileName() });
    };
    vscode.window.onDidChangeActiveTextEditor(() => postEditorContext(), null, this.disposables);
    vscode.window.onDidChangeTextEditorSelection(() => postEditorContext(), null, this.disposables);
    // And once now, for the file that is already open when the panel opens.
    postEditorContext();

    this.runPreflight();
  }

  // runPreflight hydrates persisted cross-session history into the panel
  // before the user ever types -- the ONLY place this ChatPanel reads
  // persisted_history. Subsequent per-prompt connections (streamPrompt)
  // never touch that field.
  //
  // It waits up to PREFLIGHT_WAIT_MS for a daemon that is still starting
  // before saying it could not reach one: opening this panel is usually what
  // started it.
  private async runPreflight(): Promise<void> {
    let session: Awaited<ReturnType<typeof preflightSession>>;
    const deadline = Date.now() + PREFLIGHT_WAIT_MS;
    for (;;) {
      try {
        session = await preflightSession(CLIENT_NAME);
        break;
      } catch (err) {
        if (this.disposed) {
          return;
        }
        if (Date.now() >= deadline) {
          this.host.webview.postMessage({
            type: 'error',
            message: `Could not reach the daemon: ${(err as Error).message}`,
          });
          return;
        }
        await new Promise((r) => setTimeout(r, PREFLIGHT_RETRY_MS));
      }
    }
    if (this.disposed) {
      return;
    }
    this.needsApiKey = session.needsApiKey;
    // No key in use: the empty chat says so, with the one button that fixes it
    // (main.js showConnectionCta). Removed again when a key connects.
    if (session.needsApiKey) {
      this.postSafe({ type: 'connection', state: 'noKey' });
    }
    // FIRST RUN, as the terminal opens on its setup: with no key in force the
    // chat opens on the provider list. Esc leaves it; the "Connect a model"
    // card and the first question still ask again.
    if (session.needsApiKey && !this.firstRunConnectShown) {
      this.firstRunConnectShown = true;
      void this.openConnect(undefined, { firstRun: true }).then((r) => this.afterConnect(r, false));
    }
    this.chatSync = session.chatRevision !== '';
    this.chatRev = session.chatRevision;
    const persisted = turnsFromWire(session.turns);
    this.transcript = persisted;
    this.host.webview.postMessage({ type: 'history', turns: persisted });
    this.postActiveSpec();
    this.postModelTier();
    // The header star shows whether the chat that was just restored is
    // bookmarked, and the empty chat lists the recent ones: both read this.
    void this.onHistoryList('');
  }

  // knownModel: the caller already looked the tier up (applyTier), so there is
  // nothing to fetch. Otherwise the model is resolved from the daemon's list.
  private postModelTier(knownModel?: string): void {
    const tier = this.preferredTier || 'default';
    const post = (m: Record<string, unknown>): void => {
      try {
        void this.host.webview.postMessage(m);
      } catch {
        // panel closed meanwhile
      }
    };
    if (knownModel) {
      this.currentModel = knownModel;
      post({ type: 'modelTier', tier, model: knownModel });
      return;
    }
    post({ type: 'modelTier', tier });
    // Then the model behind the tier, which is what the chip shows: "default"
    // alone told the user nothing about what was answering. Best effort -- with
    // no daemon yet the chip keeps the tier name.
    fetchAvailableTiers(CLIENT_NAME).then(
      (tiers) => {
        const current = this.preferredTier || 'default';
        if (current !== tier) {
          return; // the user picked another tier while this was in flight
        }
        const t = tiers.find((x) => (this.preferredTier ? x.name === this.preferredTier : x.default === true));
        if (t) {
          this.currentModel = t.slug;
          post({ type: 'modelTier', tier, model: t.slug });
        }
      },
      () => undefined,
    );
  }

  private handleMessage(msg: {
    type: string;
    text?: string;
    backupDir?: string;
    autoApply?: boolean;
    mode?: string;
    decision?: string;
    callId?: string;
    index?: number;
    remaining?: number;
    effort?: string;
    tier?: string;
    id?: string;
    on?: boolean;
    retry?: boolean;
    // addContext: which source the ＋ menu named (onAddContext).
    kind?: string;
    // connectSubmit: the provider chosen in the connect popup and its key.
    apiBase?: string;
    key?: string;
    // pasteImage: a picture pasted into the composer, base64.
    mime?: string;
    data?: string;
  }): void {
    if (this.pages.handle(msg as unknown as Record<string, unknown>)) {
      return;
    }
    if (this.mcpPopup.handle(msg as unknown as Record<string, unknown>)) {
      return;
    }
    if (msg.type === 'pickAttachments' && typeof msg.remaining === 'number') {
      void this.onPickAttachments(msg.remaining);
    } else if (msg.type === 'openInNewWindow') {
      void vscode.commands.executeCommand(OPEN_CHAT_IN_NEW_WINDOW_COMMAND);
    } else if (msg.type === 'pasteImage' && typeof msg.mime === 'string' && typeof msg.data === 'string' && typeof msg.remaining === 'number') {
      void this.onPastedImage(msg.mime, msg.data, msg.remaining);
    } else if (msg.type === 'listModels') {
      void this.onListModels();
    } else if (msg.type === 'selectModel' && typeof msg.tier === 'string') {
      void this.onSelectModel(msg.tier);
    } else if (msg.type === 'setEffort' && typeof msg.effort === 'string') {
      const e = msg.effort;
      this.reasoningEffort = e === 'low' || e === 'medium' || e === 'high' ? e : '';
    } else if (msg.type === 'toolApprovalDecision' && typeof msg.decision === 'string') {
      this.onToolApprovalDecision(msg.callId, msg.decision);
    } else if (msg.type === 'modeChanged' && typeof msg.mode === 'string') {
      void this.onModeChanged(msg.mode);
    } else if (msg.type === 'resumeTask') {
      this.onResumeTask();
    } else if (msg.type === 'stopTurn') {
      this.onStopTurn();
    } else if (msg.type === 'ready') {
      // THE WEBVIEW HAS ITS LISTENER UP and is asking for what it needs to
      // render before the first turn. See the 'ready' post at the end of
      // media/main.js for why it asks rather than being told.
      this.userCmds = readUserCommands(workspacePath(), os.homedir(), isBuiltinCommand);
      this.userCmdsReadAt = Date.now();
      this.postSlashCatalog();
      this.postSafe({ type: 'editorContext', chars: editorContextForPrompt(workspacePath()).length, file: activeFileName() });
      this.postUiSettings();
      // The folder this chat works in, for the header ("Mochiii · my-project").
      this.postSafe({ type: 'folder', name: path.basename(workspacePath()), path: workspacePath() });
      this.webviewReady = true;
      const waiting = ChatPanel.addWhenReady;
      ChatPanel.addWhenReady = [];
      if (waiting.length > 0) void this.attachFromExplorer(waiting);
    } else if (msg.type === 'slashMenu') {
      // A / was typed: the command folders are read again, at most every two
      // seconds, so a command saved a moment ago is in the menu
      // (usercommands.go refreshUserCommands).
      if (Date.now() - this.userCmdsReadAt >= 2000) this.loadUserCommands();
    } else if (msg.type === 'addContext' && typeof msg.remaining === 'number') {
      void this.onAddContext(msg.remaining, typeof msg.kind === 'string' ? msg.kind : undefined);
    } else if (msg.type === 'focused') {
      void this.catchUp();
    } else if (msg.type === 'prompt' && typeof msg.text === 'string') {
      this.retryingPrompt = msg.retry === true;
      this.onPrompt(msg.text, msg.autoApply === true, msg.mode);
      this.retryingPrompt = false;
    } else if (msg.type === 'applyEdit') {
      this.onApplyEdit();
    } else if (msg.type === 'skipEdit') {
      this.onSkipEdit();
    } else if (msg.type === 'undoEdit' && typeof msg.backupDir === 'string') {
      this.onUndoEdit(msg.backupDir);
    } else if (msg.type === 'viewDiff' && typeof msg.index === 'number') {
      this.onViewDiff(msg.index);
    } else if (msg.type === 'historyList') {
      void this.onHistoryList(typeof msg.text === 'string' ? msg.text : '');
    } else if (msg.type === 'historyResume' && typeof msg.id === 'string') {
      void this.onHistoryResume(msg.id);
    } else if (msg.type === 'historyBookmark' && typeof msg.id === 'string') {
      void this.onHistoryBookmark(msg.id, msg.on === true);
    } else if (msg.type === 'historyDelete' && typeof msg.id === 'string') {
      void this.onHistoryDelete(msg.id);
    } else if (msg.type === 'closePanel') {
      this.host.close();
    } else if (msg.type === 'newChat') {
      void this.onNewChat();
    } else if (msg.type === 'connect') {
      // "Change key" under a key error: the popup over the composer.
      void this.openConnect().then((r) => this.afterConnect(r, false));
    } else if (msg.type === 'connectSubmit' && typeof msg.apiBase === 'string' && typeof msg.key === 'string') {
      void this.onConnectSubmit(msg.apiBase, msg.key);
    } else if (msg.type === 'connectProvider' && typeof msg.apiBase === 'string') {
      // A provider card in the settings popover: straight to that provider's
      // key step, or the full list for "All providers".
      void this.openConnect(msg.apiBase || undefined).then((r) => this.afterConnect(r, false));
    } else if (msg.type === 'connectKeep') {
      void this.onConnectKeep();
    } else if (msg.type === 'connectModel' && typeof msg.tier === 'string') {
      void this.onConnectModel(msg.tier);
    } else if (msg.type === 'connectCancel') {
      this.onConnectCancel();
    }
  }

  // @ CONTEXT (Stage 8): what to send with the question, chosen from what the
  // editor already has open -- a file through the paperclip's own path, or the
  // selection, a file's problems, or an open file, read here from the editor's
  // own buffers. Each arrives in the composer as an attachment chip the user
  // can still remove; nothing is sent until they send.
  private contextSeq = 0;
  // ADD CONTEXT. The ＋ menu (Stage 9) names one source; the @ typed in the
  // composer, with no source named, still gets the short list of what the
  // editor has right now. A source that has nothing to give says so.
  private async onAddContext(remaining: number, kind?: string): Promise<void> {
    if (remaining <= 0) {
      this.postSafe({ type: 'attachmentNotice', text: 'No more can be attached to this message.' });
      return;
    }
    const editor = vscode.window.activeTextEditor;
    const doc = editor?.document;
    const root = workspacePath();
    const shown = (d: vscode.TextDocument): string => (root ? path.relative(root, d.uri.fsPath) : path.basename(d.uri.fsPath));
    const none = (text: string): void => this.postSafe({ type: 'attachmentNotice', text });

    const currentFile = (): void => {
      if (!doc || doc.uri.scheme !== 'file') {
        none('No file is open in the editor.');
        return;
      }
      this.attachText(path.basename(doc.uri.fsPath), doc.getText(), 'the file open in the editor, unsaved changes included');
    };
    const selection = (): void => {
      if (!editor || !doc || editor.selection.isEmpty) {
        none('Nothing is selected in the editor.');
        return;
      }
      const sel = editor.selection;
      this.attachText(`${path.basename(doc.uri.fsPath)}:${sel.start.line + 1}-${sel.end.line + 1}`, doc.getText(sel), 'the lines selected in the editor');
    };
    const problems = (): void => {
      const list = doc ? vscode.languages.getDiagnostics(doc.uri) : [];
      if (!doc || list.length === 0) {
        none(doc ? `VS Code reports no problems in ${shown(doc)}.` : 'No file is open in the editor.');
        return;
      }
      const sev = ['error', 'warning', 'info', 'hint'];
      this.attachText(
        `problems in ${path.basename(doc.uri.fsPath)}`,
        list
          .map((d) => `${d.range.start.line + 1}:${d.range.start.character + 1} ${sev[d.severity] ?? 'note'}: ${d.message}${d.source ? ` (${d.source})` : ''}`)
          .join('\n'),
        `VS Code's problems for ${shown(doc)}`,
      );
    };
    const openFile = async (): Promise<void> => {
      const open = vscode.workspace.textDocuments.filter((d) => d.uri.scheme === 'file' && !d.isClosed);
      if (open.length === 0) {
        none('No file is open in a tab.');
        return;
      }
      const pick = await vscode.window.showQuickPick(
        open.map((d) => ({ label: path.basename(d.uri.fsPath), description: shown(d), doc: d })),
        { title: 'Add an open file to the question' },
      );
      if (pick) {
        this.attachText(path.basename(pick.doc.uri.fsPath), pick.doc.getText(), 'as it is open in the editor, unsaved changes included');
      }
    };
    // @ A FILE: any file in the working folder, found by name. Read through VS
    // Code, so an open file's unsaved text is what is sent.
    const mention = async (): Promise<void> => {
      if (!root) {
        none('Open a folder to mention its files.');
        return;
      }
      const uris = await vscode.workspace.findFiles(new vscode.RelativePattern(root, '**/*'), '**/{node_modules,.git,out,dist,build}/**', 5000);
      const pick = await vscode.window.showQuickPick(
        uris.map((u) => ({ label: path.basename(u.fsPath), description: path.relative(root, path.dirname(u.fsPath)), uri: u })),
        { title: 'Mention a file', placeHolder: 'Type a file name', matchOnDescription: true },
      );
      if (!pick) {
        return;
      }
      try {
        const d = await vscode.workspace.openTextDocument(pick.uri);
        this.attachText(path.basename(pick.uri.fsPath), d.getText(), `${path.relative(root, pick.uri.fsPath)}, mentioned with @`);
      } catch (err) {
        none(`Could not read ${path.basename(pick.uri.fsPath)}: ${(err as Error).message}`);
      }
    };

    switch (kind) {
      case 'currentFile':
        return currentFile();
      case 'selection':
        return selection();
      case 'problems':
        return problems();
      case 'files':
        return this.onPickAttachments(remaining);
      case 'image':
        return this.onPickAttachments(remaining, true);
      case 'openFile':
        return openFile();
      case 'mention':
        return mention();
    }

    type Pick = vscode.QuickPickItem & { run: () => Promise<void> | void };
    const items: Pick[] = [{ label: '$(file) Files…', description: 'documents, images, code', run: () => this.onPickAttachments(remaining) }];
    if (editor && doc && !editor.selection.isEmpty) {
      const sel = editor.selection;
      items.push({ label: '$(selection) The selection', description: `${shown(doc)}:${sel.start.line + 1}-${sel.end.line + 1}`, run: selection });
    }
    if (doc && vscode.languages.getDiagnostics(doc.uri).length > 0) {
      items.push({ label: '$(warning) Problems in this file', description: `${vscode.languages.getDiagnostics(doc.uri).length} in ${shown(doc)}`, run: problems });
    }
    const openCount = vscode.workspace.textDocuments.filter((d) => d.uri.scheme === 'file' && !d.isClosed).length;
    if (openCount > 0) {
      items.push({ label: '$(files) An open file…', description: `${openCount} open`, run: openFile });
    }
    if (root) {
      items.push({ label: '$(search) Any file in the folder…', description: 'find it by name', run: mention });
    }
    const choice = await vscode.window.showQuickPick(items, { title: 'Add context to the question', placeHolder: 'What should Mochiii see with this question?' });
    if (choice) {
      await choice.run();
    }
  }

  // attachText hands the composer one piece of context the way a file arrives:
  // started, then extracted, so it shows as a chip and is counted on the meter.
  /** Whether a task is running here: the service must not be stopped under it. */
  static busy(): boolean {
    const panel = ChatPanel.current;
    return !!panel && (panel.inFlight !== undefined || panel.autoApplyRunInFlight);
  }

  /** Explorer's "Add to Mochiii", now or once the chat has opened. */
  static addFromExplorer(uris: vscode.Uri[]): void {
    const panel = ChatPanel.current;
    if (panel?.webviewReady) {
      void panel.attachFromExplorer(uris);
    } else {
      ChatPanel.addWhenReady = uris.slice();
    }
  }

  private async attachFromExplorer(uris: vscode.Uri[]): Promise<void> {
    const root = workspacePath();
    const none = (text: string): void => this.postSafe({ type: 'attachmentNotice', text });
    for (const uri of uris.slice(0, 10)) {
      if (uri.scheme !== 'file') continue;
      const name = path.basename(uri.fsPath);
      const rel = path.relative(root, uri.fsPath);
      const inside = !rel.startsWith('..' + path.sep) && rel !== '..' && !path.isAbsolute(rel);
      const shown = inside ? rel.split(path.sep).join('/') || '.' : name;
      if (isSecretName(name) || isProtectedPath(uri.fsPath)) {
        none(`${name} was not added: files that can hold secrets are never sent.`);
        continue;
      }
      try {
        const stat = await vscode.workspace.fs.stat(uri);
        if (stat.type & vscode.FileType.Directory) {
          const where = inside ? `the folder ${shown} in this project` : `the folder ${name}, outside this project`;
          const tree = projectTree(uri.fsPath);
          this.attachText(`${name}/`, [`The user pointed at ${where}. Its top two levels:`, ...tree].join('\n'), `${shown}, added from Explorer`);
        } else {
          const doc = await vscode.workspace.openTextDocument(uri);
          this.attachText(name, doc.getText(), `${shown}, added from Explorer`);
        }
      } catch (err) {
        none(`Could not add ${name}: ${(err as Error).message}`);
      }
    }
    if (uris.length > 10) none('Only the first 10 were added.');
  }

  private attachText(name: string, text: string, desc: string): void {
    const MAX = 200_000;
    const id = `ctx-${++this.contextSeq}`;
    const cut = text.length > MAX;
    this.postSafe({ type: 'attachmentStarted', id, name });
    this.postSafe({
      type: 'attachmentExtracted',
      id,
      name,
      kind: 'text',
      text: cut ? text.slice(0, MAX) : text,
      note: cut ? `only the first ${MAX.toLocaleString()} characters` : '',
      desc,
    });
  }

  // postUiSettings tells the webview how to draw what is not content: today,
  // whether a turn's tool work starts folded (compact) or open (expanded).
  private postUiSettings(): void {
    const cfg = vscode.workspace.getConfiguration('mochiii');
    this.postSafe({
      type: 'uiSettings',
      toolActivity: cfg.get<string>('toolActivity') === 'expanded' ? 'expanded' : 'compact',
      defaultMode: userDefaultMode(cfg),
      developerDiagnostics: cfg.get<boolean>('developerDiagnostics') === true,
    });
  }

  // The paperclip. The file dialog is the editor's, and the files are read here
  // from disk -- not by the webview, which has no Node and could only pass bytes
  // across the message channel as base64. Each file's text goes back to the
  // webview, which holds it until the prompt is sent.
  private async onPickAttachments(remaining: number, imagesOnly = false): Promise<void> {
    const post = (m: Record<string, unknown>): void => {
      try {
        this.host.webview.postMessage(m).then(undefined, () => undefined);
      } catch {
        // The panel was closed while a file was being read; nobody is waiting.
      }
    };
    if (remaining <= 0) {
      post({ type: 'attachmentNotice', text: 'No more files can be attached to this message.' });
      return;
    }
    const uris = await vscode.window.showOpenDialog({
      canSelectMany: true,
      openLabel: 'Attach',
      defaultUri: workspacePath() ? vscode.Uri.file(workspacePath()) : undefined,
      filters: imagesOnly
        ? { Images: ['png', 'jpg', 'jpeg', 'webp', 'gif', 'bmp'] }
        : {
            'Documents, images, text and code': [
              'pdf', 'docx', 'xlsx', 'xlsm', 'pptx', 'png', 'jpg', 'jpeg', 'webp', 'gif', 'bmp',
              'txt', 'md', 'json', 'csv', 'log', 'js', 'ts', 'tsx', 'jsx', 'py', 'go', 'rs', 'java',
              'c', 'h', 'cpp', 'hpp', 'css', 'html', 'xml', 'yaml', 'yml', 'toml', 'sh', 'sql',
            ],
            'All files': ['*'],
          },
    });
    if (!uris || uris.length === 0) {
      return;
    }
    const files = uris.filter((u) => u.scheme === 'file').slice(0, remaining);
    if (uris.length > files.length) {
      post({ type: 'attachmentNotice', text: `Only ${files.length} of the ${uris.length} selected files were attached (at most 8 per message, local files only).` });
    }
    // Every chip appears at once; the files are then read one after another,
    // which is also the order OCR would serialise them in anyway.
    // The display name from the URI (always '/'-separated): this file keeps no
    // `path` import, per the note at its top; the file itself is opened by
    // extractAttachmentFile, which does not take a path from the workspace.
    const jobs = files.map((uri) => ({ fsPath: uri.fsPath, id: `att${++this.attachmentSeq}`, name: uri.path.slice(uri.path.lastIndexOf('/') + 1) }));
    await this.extractAttachments(jobs, post);
  }

  private async extractAttachments(
    jobs: { fsPath: string; id: string; name: string }[],
    post: (m: Record<string, unknown>) => void,
  ): Promise<void> {
    for (const j of jobs) {
      post({ type: 'attachmentStarted', id: j.id, name: j.name });
    }
    for (const j of jobs) {
      try {
        const r = await extractAttachmentFile(j.fsPath, (note) => post({ type: 'attachmentProgress', id: j.id, note }));
        post({ type: 'attachmentExtracted', id: j.id, name: j.name, kind: r.kind, text: r.text, note: r.note, desc: r.desc });
      } catch (err) {
        post({
          type: 'attachmentFailed',
          id: j.id,
          error: err instanceof AttachmentError ? err.message : `${j.name}: could not be read (${err instanceof Error ? err.message : String(err)}).`,
        });
      }
    }
  }

  // A PICTURE PASTED INTO THE COMPOSER (2026-11-24): what + Image does with a
  // file, for an image on the clipboard. The webview hands over the bytes; they
  // are written to a new temporary folder, read the way any attached image is
  // (attachmentExtract.ts, on this machine), and the folder is removed. The
  // type and size are checked here as well, since the webview is not trusted
  // to have done it.
  private async onPastedImage(mime: string, data: string, remaining: number): Promise<void> {
    const post = (m: Record<string, unknown>): void => {
      try {
        this.host.webview.postMessage(m).then(undefined, () => undefined);
      } catch {
        // The panel was closed while the image was being read.
      }
    };
    const ext = PASTED_IMAGE_TYPES.get(mime);
    if (!ext) {
      post({ type: 'attachmentNotice', text: 'A pasted image can be PNG, JPEG, WebP, GIF or BMP.' });
      return;
    }
    if (remaining <= 0) {
      post({ type: 'attachmentNotice', text: 'No more files can be attached to this message.' });
      return;
    }
    const bytes = Buffer.from(data, 'base64');
    if (bytes.length === 0 || bytes.length > ATTACH_LIMITS.maxImageBytes) {
      post({ type: 'attachmentNotice', text: 'The pasted image is empty or larger than 20 MB, the most an attached image can be.' });
      return;
    }
    const name = `pasted-image-${++this.pastedImageSeq}.${ext}`;
    let dir: string | undefined;
    try {
      dir = await fs.promises.mkdtemp(path.join(os.tmpdir(), 'mochiii-paste-'));
      const file = path.join(dir, name);
      await fs.promises.writeFile(file, bytes, { mode: 0o600 });
      await this.extractAttachments([{ fsPath: file, id: `att${++this.attachmentSeq}`, name }], post);
    } catch (err) {
      post({ type: 'attachmentNotice', text: `The pasted image could not be attached (${err instanceof Error ? err.message : String(err)}).` });
    } finally {
      if (dir) {
        await fs.promises.rm(dir, { recursive: true, force: true }).catch(() => undefined);
      }
    }
  }

  // "+": keep the chat in history (auto-save), then start a new one on the
  // daemon too -- it used to clear only this panel, so the daemon went on
  // appending to one endless chat and the next window rehydrated all of it.
  private async onNewChat(): Promise<void> {
    this.inFlight?.abort();
    this.conversation = newConversationId(); // a kept server stays with the chat it served
    this.inFlight = undefined;
    this.clearPendingApproval();
    this.clearPendingReview();
    const saved = this.autoSave() ? await this.saveCurrentChat() : false;
    this.resetPending = true;
    try {
      // Level with the new, empty chat at once.
      this.chatRev = await resetChat(CLIENT_NAME);
      this.chatQuiet = false;
    } catch {
      // No daemon: the panel is cleared anyway; the next handshake starts fresh.
      // Where the chat stands is then unknown, and finding out is not news.
      this.chatRev = '';
      this.chatQuiet = true;
    } finally {
      this.resetPending = false;
    }
    this.transcript = [];
    this.attached = [];
    this.chatUsage = new UsageTotals();
    this.stopsInChat = 0;
    this.forgetTask();
    this.lastGrounding = undefined;
    this.postSafe({ type: 'clearTranscript' });
    this.postSafe({ type: 'currentBookmark', on: false });
    if (this.needsApiKey) {
      this.postSafe({ type: 'connection', state: 'noKey' });
    }
    // The empty chat lists recent chats, and the one just left is now among them.
    void this.onHistoryList('');
    if (saved) {
      this.postSafe({ type: 'info', text: 'New chat · the previous one is saved in History' });
    }
  }

  private onPrompt(text: string, autoApply: boolean, mode?: string): void {
    if (this.editAnswered) {
      this.replyLocal('First Apply or Skip the edit outside this project, above.');
      if (!this.inFlight) this.postSafe({ type: 'done' }); // a running task stays working
      return;
    }
    if (this.inFlight || this.autoApplyRunInFlight) {
      return; // a turn is already in flight, or a previous run's auto-apply loop hasn't finished yet
    }
    this.turnSkill = undefined;
    this.lastPrompt = { autoApply, mode };

    const model = parseModelCommand(text);
    if (model.ok) {
      void this.handleModelCommand(model.arg);
      return;
    }

    // BEFORE parseSlash, exactly like /model above, because the catalog now
    // contains a 'team' entry and parseSlash would otherwise match it first and
    // route the turn as an ordinary steered command -- text on the wire, no
    // pipeline. parseSlash has a matching exclusion; both are needed, and
    // either alone is a silent regression.
    const team = parseTeamCommand(text);
    if (team.ok) {
      this.startModelTurn(text, team.prompt, undefined, autoApply, mode, team.pipeline);
      return;
    }

    // Also before parseSlash: /spec is local for some subcommands and a turn
    // (in its own mode) for others.
    const spec = parseSpecCommand(text);
    if (spec.ok) {
      void this.handleSpecCommand(spec.args, autoApply);
      return;
    }

    const slash = parseSlash(text);
    if (!slash.rawPassthrough) {
      if (slash.usageOnly && slash.def) {
        this.replyLocal(`usage: /${slash.def.name} <args…>`);
        return;
      }
      if (slash.def?.kind === 'local') {
        void this.handleLocalSlash(slash.def.name, slash.args);
        return;
      }
      if (slash.def?.kind === 'steered') {
        const wirePrompt = steeredPrompt(slash.def, slash.args);
        this.startModelTurn(text, wirePrompt, slash.def.promptKind, autoApply, slash.def.mode ?? mode);
        return;
      }
    }

    // A project's command typed before the question about the project was
    // answered: the question comes first, and the command runs after a yes (a
    // "Not here" leaves it the plain words it then is).
    if (this.projectCommandWaits(text)) {
      if (!this.instrAsking) void this.instructionsThenStart(() => this.onPrompt(text, autoApply, mode));
      return;
    }

    // One of your own commands (userCommands.ts), after every built-in, which
    // keeps its name: the folders are read again first, so a file just saved runs.
    const own = this.userCommandFor(text);
    if (own) {
      this.runUserCommand(own.cmd, text, own.args, autoApply, mode);
      return;
    }

    // A bare "/word" that is no command here is answered, not sent: /save,
    // /resume and /history (the terminal client's) used to become billed model
    // turns. Same rule and words as the terminal client (slashCommands.ts).
    const unknown = unknownCommandNote(text.trim());
    if (unknown) {
      this.replyLocal(unknown);
      return;
    }

    this.startModelTurn(text, text, undefined, autoApply, mode);
  }

  // A LOCAL COMMAND'S ANSWER IS SHOWN, NEVER STORED. The transcript is the
  // conversation: it is what the next question's history is built from, what
  // /copy takes the last reply from, what /export writes and what /search reads.
  // This line used to push the answer into it as an assistant turn, so "mode:
  // plan" was sent to the model as something it had said (the first question of
  // a chat carried seven such turns), /copy copied "mode: plan" instead of the
  // reply the person meant, /export wrote it under "## Mochiii", and /search
  // matched it. Nothing re-draws the screen from the transcript, so leaving it
  // out takes nothing off the screen. localReplies.test.ts holds all four.
  private replyLocal(reply: string): void {
    // plain: command output is aligned text, not markdown. Rendered as markdown,
    // the "* " marking the current model in /model became a bullet point.
    this.host.webview.postMessage({ type: 'token', text: reply, plain: true });
    this.host.webview.postMessage({ type: 'done' });
  }

  // THE MODEL DROPDOWN. The chip used to send "/model" as a chat message, so a
  // click produced a reply in the transcript instead of a menu.
  private async onListModels(): Promise<void> {
    const post = (m: Record<string, unknown>): void => {
      try {
        this.host.webview.postMessage(m).then(undefined, () => undefined);
      } catch {
        // panel closed meanwhile
      }
    };
    // The settings popover (Stage 9) opens on the provider in use as well as
    // its models: asked of the daemon beside the tiers, and left out if it
    // cannot say. Only the masked key ever comes back.
    const providers = sendConnect(CLIENT_NAME, { show: true }).then(
      (shown) => {
        const keyInForce = shown.key_source ? shown.key_source !== 'none' : shown.in_use && !!shown.masked_key;
        const base = keyInForce ? shown.active_api_base || shown.api_base || '' : '';
        return { currentBase: base, providers: providerChoices() };
      },
      () => ({ currentBase: '', providers: providerChoices() }),
    );
    try {
      const tiers = await fetchAvailableTiers(CLIENT_NAME);
      post({
        type: 'modelMenu',
        current: this.preferredTier,
        tiers: tiers.map((t) => ({ name: t.name, slug: t.slug, active: t.active, isDefault: t.default === true, quiet: t.quiet === true })),
        ...(await providers),
      });
    } catch (err) {
      post({ type: 'modelMenu', current: this.preferredTier, tiers: [], error: (err as Error).message, ...(await providers) });
    }
  }

  // Selecting from the dropdown: '' is the default. The same checks as /model.
  private async onSelectModel(tier: string): Promise<void> {
    const err = await this.applyTier(tier);
    // A switch made in the dropdown otherwise leaves no trace in the chat, so a
    // later look back cannot tell which model answered what. UI-only: this line
    // is not added to the transcript the model sees.
    const short = this.currentModel ? this.currentModel.slice(this.currentModel.lastIndexOf('/') + 1) : '';
    const text = err
      ? err
      : this.preferredTier
        ? `Model switched to ${short || this.preferredTier} · used from your next message`
        : `Model switched to Default${short ? ` (${short})` : ''} · used from your next message`;
    try {
      void this.host.webview.postMessage({ type: err ? 'notice' : 'info', text });
    } catch {
      // panel closed meanwhile
    }
  }

  // Sets the tier for later turns, or returns why it cannot.
  private async applyTier(name: string): Promise<string | undefined> {
    const toDefault = name === '' || name === 'clear' || name === 'default';
    let tiers: Awaited<ReturnType<typeof fetchAvailableTiers>>;
    try {
      tiers = await fetchAvailableTiers(CLIENT_NAME);
    } catch (err) {
      if (toDefault) {
        // The default needs no checking; only its model name is unknown.
        this.preferredTier = '';
        this.currentModel = '';
        this.postModelTier();
        return undefined;
      }
      return `could not select model: ${(err as Error).message}`;
    }
    if (toDefault) {
      this.preferredTier = '';
      this.postModelTier(tiers.find((t) => t.default === true)?.slug);
      return undefined;
    }
    const found = tiers.find((t) => t.name === name);
    if (!found) {
      return `unknown model tier "${name}" — try /model for the list`;
    }
    if (!found.active) {
      return `tier "${name}" is currently inactive in models.json`;
    }
    this.preferredTier = found.name;
    this.postModelTier(found.slug);
    return undefined;
  }

  private async handleModelCommand(arg: string): Promise<void> {
    if (arg === '' || arg === 'list') {
      try {
        const tiers = await fetchAvailableTiers(CLIENT_NAME);
        const current = this.preferredTier || '(default)';
        const lines = [
          'models (/model <name> to select; /model clear to reset):',
          `current: ${current}`,
        ];
        for (const t of tiers) {
          const mark =
            t.name === this.preferredTier || (!this.preferredTier && t.default === true)
              ? '* '
              : '  ';
          const status = t.active ? '' : ' [inactive]';
          lines.push(`${mark}${t.name}  ${t.slug}${status}`);
        }
        this.replyLocal(lines.join('\n'));
      } catch (err) {
        this.replyLocal(`could not list models: ${(err as Error).message}`);
      }
      return;
    }
    if (arg === 'clear' || arg === 'default') {
      await this.applyTier('');
      this.replyLocal('model reset to default tier (models.json default_tier)');
      return;
    }
    const err = await this.applyTier(arg);
    this.replyLocal(err ?? `model set to ${this.currentModel || this.preferredTier}`);
  }

  // localHost adapts this panel to LocalCommandHost. The workspace is read here,
  // ONCE, and passed in -- rather than read inside the dispatcher from
  // module-level editor state, which is what used to make the local commands
  // impossible to test against a folder we control.
  private localHost(): LocalCommandHost {
    return {
      workspace: workspacePath(),
      // The machine-scoped config path the daemon was started with, for
      // /status. Read here (this file imports vscode) and resolved, never from
      // the workspace. See localCommands.ts.
      configPath: resolveConfigPathSetting(vscode.workspace.getConfiguration('mochiii').get<string>('configPath')).path ?? '',
      transcript: this.transcript,
      preferredTier: this.preferredTier,
      currentModel: this.currentModel,
      lastGrounding: this.lastGrounding,
      replaceTranscript: (turns) => {
        this.transcript = turns;
        // What was waiting to be asked about belonged to the chat that is gone.
        if (turns.length === 0) this.attached = [];
        // /clear starts the chat's count again; /compact keeps the same chat.
        if (turns.length === 0) {
          this.chatUsage = new UsageTotals();
          this.stopsInChat = 0;
        }
        // /clear and /compact: the paused task's chat is no longer this one.
        if (!this.inFlight) this.forgetTask();
      },
      forgetGrounding: () => {
        this.lastGrounding = undefined;
      },
      clearScreen: () => {
        void this.host.webview.postMessage({ type: 'clearTranscript' });
        // The empty chat is back on screen, with its recent chats.
        void this.onHistoryList('');
      },
      // /exit. A panel closes; a SIDEBAR VIEW CANNOT be closed by an extension
      // -- it is part of the user's layout, and rearranging that on their
      // behalf would be worse than declining. So the command says so instead of
      // appearing to do nothing, and names the gesture that does work.
      close: () => {
        if (this.host.canClose) {
          this.host.close();
          return;
        }
        this.replyLocal(
          'The chat is in a side bar, which an extension cannot close for you. ' +
            'Hide that side bar with View > Appearance > Secondary Side Bar, or right-click ' +
            "Mochiii's tab to hide the view.",
        );
      },
      // Delegates to the command that already owns this: it prompts with a
      // masked input box, stores the key in SecretStorage, and restarts the
      // daemon so the new key is actually in use. Reimplementing any of that
      // here would be a second credential path to keep correct.
      // The provider-aware flow in extension.ts (mochiii.connect): a masked
      // box, the daemon proves and stores the key and uses it at once.
      connectApiKey: async (base?: string) => {
        const r = await this.openConnect(base);
        if (r.inUse) {
          this.needsApiKey = false;
        }
        return r.message;
      },
      connectBackup: (sub, base) => this.connectBackup(sub, base),
      // Both return the sentence to print. The panel never reads or deletes a
      // credential itself -- it asks the extension, which owns SecretStorage.
      compactChat: () => this.compactChat(),
      showApiKey: async () => vscode.commands.executeCommand<string>('mochiii.showApiKey'),
      forgetApiKey: async () => vscode.commands.executeCommand<string>('mochiii.forgetApiKey'),
      github: (req) => ChatPanel.githubSend(CLIENT_NAME, req),
      githubConnect: () => this.githubConnect(),
      attachOutput: (command, output) => {
        this.attached = [...this.attached.filter((a) => a.command !== command), { command, output }];
      },

      // --- Stage 6 ---------------------------------------------------------
      reasoningEffort: this.reasoningEffort,
      // THE PICKER MOVES TOO. /effort and the pill are two routes to one
      // setting, so changing it either way has to update the other -- a command
      // that silently disagreed with the control next to it would be worse than
      // no command.
      setReasoningEffort: (effort: string) => {
        // Narrowed to the field's own union rather than widening the field. The
        // caller has already refused anything outside the set (see /effort), so
        // this is the type system being told what the validation established --
        // and it stays a refusal if a third caller ever appears.
        if (effort !== '' && effort !== 'low' && effort !== 'medium' && effort !== 'high') {
          return;
        }
        this.reasoningEffort = effort;
        void this.host.webview.postMessage({ type: 'setEffortFromHost', effort });
      },
      currentMode: this.turnMode ?? 'auto',
      setMode: (mode: string) => {
        this.turnMode = mode;
        void this.host.webview.postMessage({ type: 'setModeFromHost', mode });
        void this.onModeChanged(mode);
      },
      lastUsage: this.lastUsage,
      writeClipboard: (text: string) => Promise.resolve(vscode.env.clipboard.writeText(text)),
      // THE USER PICKS THE PATH. See LocalCommandHost.saveTextToFile for why a
      // default inside the workspace would be this file's own rule broken
      // backwards.
      saveTextToFile: async (text: string, suggestedName: string) => {
        const uri = await vscode.window.showSaveDialog({
          saveLabel: 'Export conversation',
          filters: { Markdown: ['md'] },
          // The home directory, not the workspace: an export is the user's own
          // document, not a file belonging to the project they are asking
          // about. This is also the one path in this file built from a Node
          // builtin -- see the header on why fs and path were removed. os.homedir()
          // is safe where those were not: it cannot be influenced by the
          // workspace, and nothing is executed from it.
          defaultUri: vscode.Uri.joinPath(vscode.Uri.file(os.homedir()), suggestedName),
        });
        if (!uri) {
          return '';
        }
        await vscode.workspace.fs.writeFile(uri, Buffer.from(text, 'utf8'));
        return uri.fsPath;
      },
      // THE DAEMON OWNS THE KEY VERDICT, not this panel: needsApiKey is what the
      // daemon said at the last handshake, and it accounts for proxy mode and a
      // loopback api_base where no key is wanted at all (see
      // protocol.HandshakeResponse.NeedsAPIKey).
      hasApiKey: async () => !this.needsApiKey,
      daemonReachable: () => probeDaemon(),
      rules: (req) => sendRules(CLIENT_NAME, req),
      instructions: async (req) => {
        const resp = await sendInstructions(CLIENT_NAME, req);
        if (!resp.error) {
          this.instr = { root: workspacePath(), state: resp };
        }
        return resp;
      },
      startInstructionsDraft: () =>
        this.startModelTurn('/instructions draft', INSTRUCTIONS_DRAFT_PROMPT, undefined, false, INSTRUCTIONS_DRAFT_MODE),
      openInstructionsFile: async () => {
        const doc = await vscode.workspace.openTextDocument(vscode.Uri.file(path.join(workspacePath(), INSTRUCTIONS_FILE)));
        await vscode.window.showTextDocument(doc, { preview: false });
      },
      openUntitled: async (text: string) => {
        const doc = await vscode.workspace.openTextDocument({ content: text, language: 'markdown' });
        await vscode.window.showTextDocument(doc, { preview: false });
      },
      homeDir: os.homedir(),
      userCommands: () => {
        this.loadUserCommands();
        return { set: this.userCmds, trusted: this.projectCommandsTrusted() };
      },
      isBuiltin: (name: string) => isBuiltinCommand(name),
      skillsSupported: () => daemonHasFeature(CLIENT_NAME, FEATURE_SKILLS),
      startSkillTurn: (skill: string, request: string, shown: string) => {
        this.turnSkill = skill;
        this.startModelTurn(shown, request, undefined, this.lastPrompt.autoApply, this.lastPrompt.mode);
      },
      askSkillAdd: async (review: string, question: string) => {
        // The review stays open to read while the question waits beside it.
        const doc = await vscode.workspace.openTextDocument({ content: review + '\n', language: 'markdown' });
        await vscode.window.showTextDocument(doc, { preview: true });
        return askSkillAdd(question);
      },
      chatUsage: this.chatUsage,
      sessionUsage,
      budget: (action) => sendBudget(CLIENT_NAME, CLIENT_SESSION, action),
      mcp: async (req) => (await sendMCP(CLIENT_NAME, req)).resp,
      openPage: async (page, search) => {
        this.postSafe({
          type: 'page:open',
          page,
          tab: page === 'customize' ? 'mcp' : undefined,
          sub: page === 'customize' ? (search ? 'market' : 'installed') : undefined,
          search: search || undefined,
        });
        return true;
      },
    };
  }

  // STOP. Until Stage 5 there was NO way for a user to interrupt a turn: the
  // only two things that aborted an in-flight stream were starting a new chat
  // and closing the panel. An agent turn runs for tens of seconds and a long
  // task for minutes, so "I asked the wrong thing" meant watching it finish,
  // paying for it, or throwing the whole conversation away with "+".
  //
  // THE ABORT IS THE SAME ONE dispose and onNewChat already use, so the socket
  // is destroyed the same way and streamPrompt's deliberate-cancellation path
  // calls neither onDone nor onError (see its doc comment). That is why this
  // has to do the bookkeeping onDone would have done: clear inFlight, release
  // any approval the daemon is holding, and re-enable the composer.
  //
  // WHAT WAS RECEIVED IS KEPT. A stopped answer is a partial answer, not a
  // failed one -- it is on screen, the user read it, and dropping it from the
  // transcript would make the next turn's history disagree with the panel.
  // Marked as cut off so the model is not asked to continue a sentence it is
  // told it finished.
  private onStopTurn(): void {
    if (!this.inFlight) {
      return;
    }
    this.inFlight.abort();
    this.inFlight = undefined;
    // Its bill comes on the next done (stopped_usage), and belongs to this chat.
    this.stopsInChat++;
    this.clearPendingApproval();
    // Between segments the last one's edits may still be being saved.
    if (this.autoApplyRunInFlight) {
      this.skipHeld = true;
      if (this.editAnswered) {
        this.skipForStop();
      }
    } else {
      this.clearPendingReview();
    }
    const cutShort = this.segmentRunning;
    this.segmentRunning = false;
    this.endProgress('stopped');
    const partial = this.streamingAnswer;
    this.streamingAnswer = '';
    if (partial !== '') {
      // 'stopped' is the incomplete reason, so the next turn's history says the
      // answer was cut off by the user rather than presenting a half sentence
      // as a finished thought.
      this.keepAnswer({ role: 'assistant', content: partial, incomplete: 'stopped' }, (this.task?.segments ?? 0) > 0);
    }
    this.postSafe({
      type: 'stopped',
      detail: this.task?.continues
        ? 'You stopped this task. What its finished parts saved stays' +
          (cutShort ? '; edits from the part that was running were not applied.' : '.')
        : undefined,
    });
    this.postSafe({ type: 'done' });
  }

  // ONE CATALOG, POSTED. media/main.js used to carry its own transcribed copy
  // of SLASH_CATALOG, which had already drifted by three commands; this is what
  // replaced it. Only the fields the menu renders are sent -- the name, the
  // summary, and whether it needs arguments -- not the preambles, which are the
  // host's business and would be dead weight in the webview.
  //
  // The offered commands of your own follow the built-ins (userCommands.ts),
  // as in the terminal's popup.
  private postSlashCatalog(): void {
    this.postedCatalog = '';
    this.repostCatalogIfChanged();
  }

  // repostCatalogIfChanged posts the / menu when it is not what was posted
  // last: a command file changed, or the answer about the project did.
  private repostCatalogIfChanged(): void {
    const commands = [
      ...SLASH_CATALOG.map((d) => ({
        name: d.name,
        summary: d.summary,
        needsArgs: d.needsArgs === true,
      })),
      ...offeredUserCommands(this.userCmds, this.projectCommandsTrusted()).map((c) => ({
        name: c.name,
        summary: userCommandSummary(c),
        needsArgs: c.argHint !== '',
      })),
    ];
    const posted = JSON.stringify(commands);
    if (posted === this.postedCatalog) {
      return;
    }
    this.postedCatalog = posted;
    this.postSafe({ type: 'slashCatalog', commands });
  }

  // /connect backup (connectFlow.ts; clients/tui/connectbackup.go): a second
  // key, kept by the daemon beside the key in use, which it never replaces.
  // The key is typed into a masked box, never the chat, and goes only to a
  // daemon that keeps backups (sendConnect).
  private async connectBackup(sub: 'key' | 'show' | 'forget' | 'local' | 'server', base?: string): Promise<string> {
    if (sub === 'local') {
      return BACKUP_LOCAL_NOTE;
    }
    try {
      if (sub === 'show' || sub === 'forget') {
        return formatBackupResult(await sendConnect(CLIENT_NAME, { backup: true, show: sub === 'show', forget: sub === 'forget' }));
      }
      if (sub === 'server') {
        return formatBackupResult(await sendConnect(CLIENT_NAME, { backup: true, api_base: base }));
      }
      const where = base ? providerLabel(base) : 'the provider it is from (most keys say so themselves)';
      const key = await vscode.window.showInputBox({
        title: 'Mochiii: a backup key',
        prompt:
          `A BACKUP key, for ${where}. It is checked with that provider and kept beside the key in use, which it ` +
          'never replaces: it is asked only when the provider in use cannot answer, and an answer it gives says so.',
        password: true,
        ignoreFocusOut: true,
      });
      if (!key || key.trim() === '') {
        return 'No backup key was set.';
      }
      const mismatch = base ? keyMismatch(key.trim(), base) : undefined;
      if (mismatch) {
        return mismatch;
      }
      const resp = await vscode.window.withProgress(
        { location: vscode.ProgressLocation.Notification, title: `Mochiii: checking the backup key with ${base ? providerLabel(base) : 'its provider'}…` },
        () => sendConnect(CLIENT_NAME, { backup: true, api_key: key.trim(), api_base: base }),
      );
      return formatBackupResult(resp);
    } catch (err) {
      return `connect backup failed: ${(err as Error).message}`;
    }
  }

  // YOUR OWN COMMANDS (userCommands.ts, mirrored from clients/tui/usercommands.go).

  // loadUserCommands reads both folders again, and posts the / menu again when
  // what it offers changed.
  private loadUserCommands(): void {
    this.userCmds = readUserCommands(workspacePath(), os.homedir(), isBuiltinCommand);
    this.userCmdsReadAt = Date.now();
    this.repostCatalogIfChanged();
  }

  // projectCommandsTrusted reports whether this project's commands are
  // offered: the daemon said yes for this project, and it could say.
  private projectCommandsTrusted(): boolean {
    const known = this.instr;
    return !!known && known.root === workspacePath() && !known.skip && known.state?.trusted === true;
  }

  // userCommandFor is the offered command text names, read from the folders as
  // they are now; undefined for none.
  private userCommandFor(text: string): { cmd: UserCommand; args: string } | undefined {
    const line = userCommandLine(text);
    if (!line) {
      return undefined;
    }
    this.loadUserCommands();
    const cmd = offeredUserCommands(this.userCmds, this.projectCommandsTrusted()).find((c) => c.name === line.name);
    return cmd ? { cmd, args: line.args } : undefined;
  }

  // projectCommandWaits reports whether text names one of this project's
  // commands while the answer about the project is still to be had.
  private projectCommandWaits(text: string): boolean {
    const line = userCommandLine(text);
    if (!line || this.projectCommandsTrusted() || !this.instructionsPending()) {
      return false;
    }
    this.loadUserCommands();
    return this.userCmds.project.some((c) => c.name === line.name);
  }

  // runUserCommand sends the command's prompt as an ordinary question, with its
  // mode and kind; the chat shows what was typed, under the file it came from.
  // A command can ask only for plan (read-only) and reason (parseUserCommand).
  private runUserCommand(c: UserCommand, typed: string, args: string, autoApply: boolean, mode?: string): void {
    this.postSafe({ type: 'info', text: 'from ' + c.file });
    this.startModelTurn(typed.trim(), expandUserCommand(c, args), c.kind || undefined, autoApply, c.mode || mode);
  }

  private async handleSpecCommand(args: string, autoApply: boolean): Promise<void> {
    const root = workspacePath();
    const active = getActiveSpec(root);
    const action = specAction(root, active, args, this.specGrants.labelsFor(active));
    if (action.activate !== undefined) {
      if (action.activate !== active) {
        this.specGrants.clear(); // given under the old spec, not this one
      }
      await setActiveSpec(action.activate);
      this.postActiveSpec();
    }
    if (action.turn) {
      this.startModelTurn(action.turn.shown, action.turn.prompt, undefined, autoApply, action.turn.mode);
      return;
    }
    if (action.reply) {
      this.replyLocal(action.reply);
    }
  }

  // postActiveSpec tells the webview which spec every prompt now carries, for
  // the header chip.
  private postActiveSpec(): void {
    this.host.webview.postMessage({ type: 'activeSpec', spec: getActiveSpec(workspacePath()) });
  }

  private async handleLocalSlash(name: string, args: string): Promise<void> {
    const reply = await runLocalCommand(this.localHost(), name, args);
    if (reply !== '') {
      this.replyLocal(reply);
    } else if (!this.inFlight && !this.instrAsking && !this.consentOpen) {
      // A command that started a turn (/instructions draft, /skills <name>) leaves
      // the composer to it, also while that turn waits for a question's answer.
      // The webview locked the composer when the command was sent; a command
      // that answers with no reply (a successful /compact) must still unlock it.
      this.postSafe({ type: 'done' });
    }
    if (name === 'connect') {
      // A new provider brings its own models: the chip, and a selection that
      // named a model the new provider does not have, must follow.
      void this.refreshModelAfterConnect();
    }
  }

  private async refreshModelAfterConnect(): Promise<void> {
    try {
      const tiers = await fetchAvailableTiers(CLIENT_NAME);
      if (this.preferredTier && !tiers.some((t) => t.name === this.preferredTier)) {
        this.preferredTier = '';
      }
    } catch {
      // keep what is shown; the next turn will say if the daemon is gone
    }
    this.postModelTier();
  }

  // ASK FOR THE KEY WHEN A QUESTION NEEDS IT -- the terminal client's behaviour
  // (beginConnectForPrompt). The daemon said at the handshake that a prompt
  // would go out with no key; sending the question anyway would only turn it
  // into an authentication error. The connect box opens, and the question is
  // sent the moment a key is in use -- or handed back, unsent, if not.
  //
  // SAID AT ONCE, NOT AFTER THE BOX CLOSES (2026-10-23). The webview starts its
  // "Mochiii is answering" state on send, and this used to say nothing until
  // the popup settled -- which a refused key never does: the popup shows the
  // refusal and waits for another. So a question that was never sent showed as
  // being answered for as long as the popup stayed open, nearly two hours in
  // the case that found this, with no prompt in the daemon log because none
  // was ever sent. The error ends that state; the question is still sent if a
  // key connects.
  private async connectThenStart(run: () => void): Promise<void> {
    this.needsApiKey = false; // no second box while this one is open
    this.postSafe({
      type: 'error',
      message:
        'Not sent yet: Mochiii has no model provider key in use, so this question could only fail. ' +
        'Connect one in the box that opened (or run "Mochiii: Set API Key"); the question is sent as soon as a key works.',
      errorClass: NO_KEY_CLASS,
      keyReplaceable: false,
    });
    const r = await this.openConnect();
    if (r.inUse) {
      this.postSafe({ type: 'connection', state: 'ready' });
      void this.refreshModelAfterConnect();
      // The composer was free while the box was open, so another turn may
      // have started; two at once is not something this panel does.
      if (this.inFlight || this.autoApplyRunInFlight) {
        this.postSafe({ type: 'info', text: 'Key connected · your earlier question was not sent; send it again' });
        return;
      }
      this.postSafe({ type: 'info', text: 'Key connected · sending your question' });
      this.postSafe({ type: 'turnStarted' });
      run();
      return;
    }
    this.needsApiKey = true;
    this.postSafe({
      type: 'info',
      text: `Your question was not sent. ${r.message.split('\n')[0]} Run /connect, then send it again.`,
    });
  }

  // THE CONNECT POPUP: the provider, its key, then a model -- the terminal's
  // setup (clients/tui/setup.go) in the chat above the composer, rather than in
  // VS Code's input box at the top of the window. docs/PROVIDER_MODEL_FLOW.md.
  // One popup at a time; a second opener waits on the same answer. base, when
  // given (/connect groq), skips the provider list.
  openConnect(base?: string, opts: { firstRun?: boolean } = {}): Promise<ConnectOutcome> {
    if (!hasConnectKey()) {
      // No daemon behind this window: the command keeps its own path.
      return Promise.resolve(
        vscode.commands.executeCommand<ConnectOutcome>('mochiii.connect', { base }),
      ).then((r) => r ?? { message: 'connect did not run.', inUse: false });
    }
    if (!this.connectPending) {
      let resolve!: (o: ConnectOutcome) => void;
      const promise = new Promise<ConnectOutcome>((r) => (resolve = r));
      this.connectPending = { promise, resolve, base: base ?? '', currentBase: '', keyInForce: false, inForce: '' };
    }
    void this.postConnectOpen(this.connectPending, opts.firstRun === true);
    return this.connectPending.promise;
  }

  // What is in force now, so the list can mark the provider in use and the key
  // step can offer to keep its key. Only the daemon's MASKED key comes back.
  private async postConnectOpen(pending: ConnectPending, firstRun: boolean): Promise<void> {
    let maskedKey = '';
    try {
      const shown = await sendConnect(CLIENT_NAME, { show: true });
      const inForce = shown.key_source ? shown.key_source !== 'none' : shown.in_use && !!shown.masked_key;
      pending.keyInForce = inForce;
      pending.currentBase = inForce ? shown.active_api_base || shown.api_base || '' : '';
      maskedKey = inForce ? shown.active_masked_key || shown.masked_key || '' : '';
    } catch {
      // Nothing marked: the list still works without it.
    }
    if (this.connectPending !== pending) {
      return;
    }
    this.postSafe({
      type: 'connectOpen',
      providers: [ANY_KEY_CHOICE, ...providerChoices()],
      base: pending.base,
      currentBase: pending.currentBase,
      maskedKey,
      keyInForce: pending.keyInForce,
      firstRun,
    });
  }

  // The key arrives from the popup's password field and goes straight to the
  // daemon (connectBridge.ts). It is not kept, logged or echoed back.
  private async onConnectSubmit(apiBase: string, key: string): Promise<void> {
    const pending = this.connectPending;
    if (!pending) {
      return;
    }
    // Only an address the popup offered: "Any key" (''), a known provider's,
    // or the one /connect <address> opened it with.
    const known = apiBase === '' || providerChoices().some((p) => p.apiBase === apiBase) || (pending.base !== '' && apiBase === pending.base);
    if (!known || key.trim() === '') {
      this.postSafe({ type: 'connectError', text: key.trim() === '' ? 'Paste a key first.' : 'Choose a provider from the list.' });
      return;
    }
    const r = await connectKey(key.trim(), apiBase);
    if (this.connectPending !== pending) {
      return; // cancelled while the daemon was checking
    }
    if (r.candidates && r.candidates.length > 0) {
      this.postSafe({ type: 'connectNeedsProvider', candidates: r.candidates, text: r.message });
    } else if (r.inUse) {
      // In use from the next question; the popup moves on to its models.
      pending.outcome = r;
      this.postSafe({ type: 'connection', state: 'ready' });
      void this.refreshModelAfterConnect();
      await this.showModelStep(pending);
    } else {
      this.postSafe({ type: 'connectError', text: r.message });
    }
  }

  // "Keep the current key": the provider in use was picked again, by someone
  // who wants another model. Nothing is sent; the model list follows.
  private async onConnectKeep(): Promise<void> {
    const pending = this.connectPending;
    if (!pending || !pending.keyInForce) {
      return;
    }
    await this.showModelStep(pending);
  }

  // THE MODEL STEP. After a connect, a list with nothing to choose between
  // (fewer than two models) is skipped, as the terminal does: the connect's own
  // answer already names the model. Opened to change the model, it is shown
  // whatever it holds, and a failure is said.
  private async showModelStep(pending: ConnectPending): Promise<void> {
    const after = pending.outcome;
    this.postSafe({ type: 'connectModelsLoading' });
    let tiers: Awaited<ReturnType<typeof fetchAvailableTiers>>;
    try {
      tiers = await fetchAvailableTiers(CLIENT_NAME);
    } catch (err) {
      if (this.connectPending !== pending) {
        return;
      }
      if (after) {
        this.finishConnect(after);
      } else {
        this.postSafe({ type: 'connectError', text: `The model list could not be read: ${(err as Error).message}` });
      }
      return;
    }
    if (this.connectPending !== pending) {
      return;
    }
    const { rows, inForce } = modelChoices(tiers, this.preferredTier);
    if (after && rows.length < 2) {
      this.finishConnect(after);
      return;
    }
    if (rows.length === 0) {
      this.postSafe({ type: 'connectError', text: 'The provider in use offers no model here. Choose another provider.' });
      return;
    }
    pending.inForce = inForce;
    this.postSafe({ type: 'connectModels', rows, inForce });
  }

  // A model chosen in the popup: the daemon remembers it beside the key in
  // force (choose_model, as the Settings page and the terminal's /model do),
  // and this panel sends it from the next question.
  private async onConnectModel(tier: string): Promise<void> {
    const pending = this.connectPending;
    if (!pending) {
      return;
    }
    const done = (line: string): void => {
      const before = pending.outcome?.message ?? '';
      this.finishConnect({ message: [before, line].filter((x) => x !== '').join('\n'), inUse: true });
    };
    if (tier === pending.inForce) {
      done('');
      return;
    }
    let saved = '';
    try {
      const resp = await sendConnect(CLIENT_NAME, { choose_model: tier });
      if (resp.error) {
        this.postSafe({ type: 'connectError', text: resp.error });
        return;
      }
      if (resp.model_saved === false && resp.detail) {
        saved = ` ${resp.detail}`;
      }
    } catch (err) {
      this.postSafe({ type: 'connectError', text: `Could not reach the Mochiii daemon: ${(err as Error).message}` });
      return;
    }
    if (this.connectPending !== pending) {
      return;
    }
    const err = await this.applyTier(tier);
    if (err) {
      this.postSafe({ type: 'connectError', text: err });
      return;
    }
    done(`Model set to ${tier}.${saved}`);
  }

  // Esc, Cancel or "Keep <model>". After a key was connected, leaving the
  // model step is not a cancel: the key is in use, and the answer says so.
  private onConnectCancel(): void {
    const after = this.connectPending?.outcome;
    this.finishConnect(after ?? { message: 'Cancelled: no key was sent.', inUse: false });
  }

  private finishConnect(r: ConnectOutcome): void {
    const pending = this.connectPending;
    this.connectPending = undefined;
    this.postSafe({ type: 'connectClose' });
    pending?.resolve(r);
  }

  private afterConnect(r: ConnectOutcome, quiet: boolean): void {
    if (!r.inUse) {
      return;
    }
    this.needsApiKey = false;
    this.postSafe({ type: 'connection', state: 'ready' });
    if (!quiet && r.message !== '') {
      this.postSafe({ type: 'info', text: r.message.split('\n')[0] });
    }
    void this.refreshModelAfterConnect();
  }

  private startModelTurn(
    displayText: string,
    wirePrompt: string,
    promptKind: string | undefined,
    autoApply: boolean,
    mode?: string,
    pipeline?: string[],
    // A later segment of this task: wirePrompt is then its handoff.
    continuing?: TaskRun
  ): void {
    if (this.needsApiKey) {
      void this.connectThenStart(() => this.startModelTurn(displayText, wirePrompt, promptKind, autoApply, mode, pipeline, continuing));
      return;
    }
    if (!continuing && mode !== INSTRUCTIONS_DRAFT_MODE && this.instructionsPending()) {
      if (!this.instrAsking) {
        void this.instructionsThenStart(() =>
          this.startModelTurn(displayText, wirePrompt, promptKind, autoApply, mode, pipeline, continuing)
        );
      }
      return;
    }
    if (autoApply && mode !== 'plan' && autoNeedsConsent()) {
      if (!this.consentOpen) {
        void this.consentThenStart(displayText, wirePrompt, promptKind, mode, pipeline);
      }
      return;
    }
    // Captured once, for this run only -- see the currentRunAutoApply field
    // doc comment for why this must not be re-read later.
    this.currentRunAutoApply = autoApply;
    this.liveAuto = autoApply;
    this.planTurn = mode === 'plan';

    // A new turn makes any not-yet-finished review from the PREVIOUS answer
    // stale -- clear it so a lagging Apply/Skip click can never target the
    // wrong block. The webview already hid its panel locally on send; this
    // only guards the extension-host state onApplyEdit/onSkipEdit read from.
    this.clearPendingReview();

    // Snapshot BEFORE appending this turn, so the not-yet-answered prompt
    // never ends up in its own History -- same ordering as chat.go's
    // startTurn.
    // A RETRY REPLACES THE UNANSWERED PROMPT instead of sending it twice: the
    // failed turn left the user's message in the transcript with no reply,
    // and the model would otherwise read the same question asked twice.
    const last = this.transcript[this.transcript.length - 1];
    if (!continuing && this.retryingPrompt && last && last.role === 'user' && last.content === displayText) {
      this.transcript.pop();
    }
    // A segment is sent the chat as it stood before the task: its handoff
    // carries the task, and each earlier segment's prose again would only
    // fill the model's window.
    const history = continuing ? [...this.taskHistory] : [...this.transcript];
    // What /issue and /pr attached goes with this question, once: taken, not
    // copied, and said under the question it went with (attach.go).
    const sentAttached = continuing ? [] : this.takeAttached();
    if (!continuing) {
      this.transcript.push({ role: 'user', content: displayText });
      this.beginTask(wirePrompt, history, promptKind, autoApply, mode);
    }
    const task = continuing ?? (this.task as TaskRun);
    this.segmentSaved = [];
    this.segmentNotSaved = [];
    this.segmentSteps = 0;
    this.segmentRunning = true;
    this.segmentThoughts = '';
    this.segmentLooked.clear();
    let usageSeen: TurnUsage | undefined;
    let check: WorkingCopyInfo | undefined;
    let stop: IncompleteInfo | undefined;

    const controller = new AbortController();
    this.inFlight = controller;
    this.turnMode = mode;
    let answer = '';
    this.streamingAnswer = '';
    // The reason slug for a cut-off answer, held here so onDone can attach it
    // to the transcript turn. The webview message onIncomplete posts is for the
    // user's eye and never comes back; this is the model's copy.
    let incompleteReason = '';

    const activeSpec = getActiveSpec(workspacePath());
    // The shared chat's revision this history was built from. Sent so the
    // daemon can answer from the stored chat if the terminal has added to it
    // since; '' when not known, which the daemon reads as "use what was sent".
    const sentRev = this.chatSync ? this.chatRev : '';
    // Resume of a task the daemon runs (/hunt): its id goes on the request.
    const resumeDaemonTask = this.resumingDaemonTask || undefined;
    this.resumingDaemonTask = '';

    // WHAT THE USER IS LOOKING AT, prepended to the WIRE prompt only.
    //
    // On the wire and not in the transcript, which is the same split
    // steeredPrompt and the attachment blocks already use: displayText is what
    // the person typed and is what their own words must stay in the history as.
    // A context block pasted into the bubble would push their question off the
    // screen on every turn, and storing it as their turn would make the next
    // turn's history carry a stale copy of a file they have since edited.
    //
    // BEFORE the question, deliberately. The question is the last thing the
    // model reads, which is where an instruction belongs; a prompt that trails
    // off into 24KB of someone else's file reads as being about the file.
    const editorBlock = editorContextForPrompt(workspacePath());
    const groundedPrompt = editorBlock === '' ? wirePrompt : `${editorBlock}\n\n${wirePrompt}`;

    streamPrompt(
      CLIENT_NAME,
      groundedPrompt,
      workspacePath(),
      history,
      controller.signal,
      {
        onGrounding: (info: GroundingInfo) => {
          this.lastGrounding = info;
          this.host.webview.postMessage({ type: 'grounding', info });
        },
        // 'historyInfo', NOT 'history' -- 'history' is already the persisted-turn
        // hydration message (see runPreflight). This one carries HistoryInfo, whose
        // truncated flag the webview renders as a dropped-turns warning.
        onHistory: (info: HistoryInfo) => {
          this.host.webview.postMessage({ type: 'historyInfo', info });
        },
        onRedactions: (kinds: string[]) => {
          this.host.webview.postMessage({ type: 'redactions', kinds });
        },
        onReasoning: (text: string) => {
          this.segmentThoughts = (this.segmentThoughts + text).slice(-MAX_THOUGHTS);
          this.host.webview.postMessage({ type: 'reasoning', text });
        },
        onDegraded: (items: Degradation[]) => {
          for (const d of items) {
            if (ONCE_PER_SESSION.has(d.component)) {
              this.providerNotes.set(d.component, d.detail);
            }
          }
          const fresh = freshDegradations(items, this.seenProviderNotes);
          if (fresh.length > 0) {
            this.host.webview.postMessage({ type: 'degraded', items: fresh });
          }
        },
        onProvider: (provider: string) => {
          this.host.webview.postMessage({ type: 'provider', provider });
        },
        onInstructions: (state: InstructionsState) => this.noteInstructionsTurn(state),
        onToken: (token: string) => {
          answer += token;
          this.streamingAnswer = answer;
          this.host.webview.postMessage({ type: 'token', text: token });
        },
        onEditProposals: (proposals: EditBlockWire[]) => {
          this.startEditReview(proposals);
        },
        // Fires independently of onEditProposals. A reply whose edits were ALL
        // malformed sends rejections and no proposals -- previously that reached
        // this panel as a completely ordinary answer, and the user watched a
        // reply that plainly contained edits produce nothing at all, with the
        // reason sitting in a daemon log they cannot see.
        onEditRejections: (rejections: EditRejectionWire[]) => {
          this.host.webview.postMessage({
            type: 'editRejections',
            rejections,
          });
        },
        onIncomplete: (info: IncompleteInfo) => {
          incompleteReason = info.reason;
          stop = info;
          // A limit is shown once it is known to be the end (afterSegment), and
          // so is any end of a task the daemon runs, which Resume can carry on.
          if (stopKind(info) === 'final' && !DAEMON_TASK_MODES.has(mode ?? '')) {
            this.host.webview.postMessage({ type: 'incomplete', info });
          }
        },
        onToolActivity: (activity: ToolActivity) => {
          if (activity.tool === 'read_file' && activity.target) {
            this.segmentLooked.add(activity.target);
          }
          this.host.webview.postMessage({ type: 'toolActivity', activity });
        },
        // The spec workflow's reports, rendered as plain text by the webview.
        onWorkingCopy: (info) => {
          check = info;
          this.host.webview.postMessage({ type: 'specNotice', kind: 'working-copy', text: workingCopyText(info) });
        },
        onSpecReport: (report) => {
          this.host.webview.postMessage({ type: 'specNotice', kind: 'spec-report', text: specReportText(report) });
        },
        onTasks: (tasks) => {
          task.setPlan(tasks as PlanItem[]);
          // The text for a screen reader and the old renderer; the items for
          // the checklist (Stage 9).
          this.host.webview.postMessage({ type: 'tasks', text: taskListText(tasks), items: tasks.map((t) => ({ title: t.title, status: t.status })) });
        },
        // Providing this handler is what makes streamPrompt declare
        // CAP_TOOL_APPROVAL, and therefore what turns agent mode on for this
        // client -- see StreamHandlers.onToolApproval. The daemon suspends the
        // turn here, so the respond callback must eventually be called; it is
        // held until the webview reports what the user clicked.
        onToolApproval: (req: ToolApprovalRequest, respond: (decision: string, auto?: boolean) => void) => {
          // THE HOST ANSWERS, never the webview: the webview only draws.
          const autoAsk = this.autoVerdict(req);
          if (autoAsk === '') {
            respond(APPROVAL_APPROVE, true);
            return;
          }
          // The spec answer is offered only where the daemon offered it AND a
          // spec is active to hold it; otherwise the webview never shows it.
          const spec = getActiveSpec(workspacePath());
          const specGrant = req.spec_grant && spec ? req.spec_grant : '';
          const label = `${req.server}__${req.tool} ${clip(req.arguments, 120)}`;
          // The question's wait is the user's time, not the task's.
          task.waiting(true);
          this.postProgress();
          const answered = (decision: string, auto?: boolean): void => {
            task.waiting(false);
            this.postProgress();
            respond(decision, auto);
          };
          this.pendingApproval = { callId: req.call_id, respond: answered, specGrant, spec, label, req };
          this.host.webview.postMessage({
            type: 'toolApproval',
            request: specGrant ? req : { ...req, spec_grant: undefined },
            autoAsk: autoAsk ? autoAskLine(autoAsk) : undefined,
          });
        },
        // Level with the stored chat only if nobody else wrote to it first and
        // this turn was sent knowing where it stood; otherwise the chat is
        // fetched whole once the turn is over (onDone).
        onAttachedNotSent: (commands: string) => {
          this.postSafe({
            type: 'info',
            text: `⚠ NOT sent after all: the running daemon is older and cannot take the output of ${commands}. ` +
              'Restart it (run "Mochiii: Restart Daemon"), or paste what you want asked about.',
          });
        },
        onChatRevision: (revision: string, behind: boolean) => {
          // Behind because the service restarted under this panel (indexing
          // stops it, as do Restart Daemon and a new key): its revisions name
          // the process that gave them (daemon/chatsync.go). The chat is then
          // fetched whole, as when the daemon was away, and that is not news:
          // nobody changed it "in another window".
          if (behind && sentRev && revisionEpoch(revision) !== '' && revisionEpoch(revision) !== revisionEpoch(sentRev)) {
            this.chatQuiet = true;
          }
          this.chatRev = behind || !sentRev ? '' : revision;
        },
        onSpend: (spend: SpendStatus) => {
          if (spend.notice) this.spendNotice = spend.notice;
        },
        // A stopped turn's bill rides on the next done: the newest stopsInChat
        // of them were stopped in this chat (the terminal's recordStoppedUsage).
        onStoppedUsage: (stopped: TurnUsage[]) => {
          const here = Math.min(this.stopsInChat, stopped.length);
          stopped.forEach((u, i) => {
            sessionUsage.addStopped(u);
            if (i >= stopped.length - here) this.chatUsage.addStopped(u);
          });
          this.stopsInChat = 0;
        },
        // /hunt: the daemon's own long task, a line as each segment starts and
        // one when it ends (the terminal's handleTaskStatus).
        onTaskStatus: (st: TaskStatus) => {
          const prev = this.daemonTask;
          this.daemonTask = { id: st.id, state: st.state, mode: st.mode, detail: st.detail ?? '' };
          if (st.state === 'running' && (!prev || prev.state !== 'running' || this.lastTaskSegment !== st.segment)) {
            this.postSafe({ type: 'info', text: taskSegmentLine(st, !prev || prev.state !== 'running') });
          } else if (st.state !== 'running' && prev) {
            this.postSafe({ type: 'info', text: taskEndLine(st) });
          }
          this.lastTaskSegment = st.segment;
        },
        // THE MEASURED CONTEXT SIZE, straight through to the meter. The webview
        // estimates what it is about to send (it is the only side that knows
        // what is in the composer); this is the only number that says what the
        // model was actually given, and the window it was given it against.
        onUsage: (usage: TurnUsage) => {
          usageSeen = usage;
          this.lastUsage = usage;
          this.chatUsage.add(usage);
          sessionUsage.add(usage);
          this.host.webview.postMessage({ type: 'usage', usage });
        },
        onDone: () => {
          this.keepAnswer(
            incompleteReason
              ? { role: 'assistant', content: answer, incomplete: incompleteReason }
              : { role: 'assistant', content: answer },
            !!continuing,
          );
          this.clearPendingApproval();
          void this.afterSegment(task, controller, { answer, stop, usage: usageSeen, check });
        },
        onError: (err: Error) => {
          // A stream that fails PARTWAY has already shown the user real text.
          // Dropping it here (which is what happened before) left the webview
          // displaying an answer the model would never see again, so a
          // follow-up like "expand on your second point" referred to something
          // absent from the conversation. Keeping it unmarked would be worse --
          // the model would read a reply that stops mid-sentence as a finished
          // one. So it is kept, and marked.
          //
          // Mirrors the TUI's streamErrMsg case (clients/tui/chat.go), and
          // 'provider_error' is protocol.IncompleteProviderError. onError and
          // onDone are mutually exclusive (daemonClient's `finished` guard), so
          // this cannot double-push.
          if (answer.trim()) {
            this.keepAnswer(
              { role: 'assistant', content: answer, incomplete: incompleteReason || 'provider_error' },
              !!continuing,
            );
          }
          this.clearPendingApproval();
          const te = err as TurnError;
          if (task.continues && RETRYABLE_ERRORS.has(te.errorClass ?? '')) {
            // Retried, and after that paused with a Resume: what is saved stays.
            void this.afterSegment(task, controller, {
              answer, usage: usageSeen, check, stop: { reason: 'provider_error', detail: err.message },
            });
            return;
          }
          this.inFlight = undefined;
          this.segmentRunning = false;
          this.endProgress('stopped');
          this.host.webview.postMessage({
            type: 'error',
            message: err.message,
            errorClass: te.errorClass ?? '',
            keyReplaceable: te.keyReplaceable === true,
          });
        },
      },
      {
        promptKind,
        tier: this.preferredTier || undefined,
        mode,
        pipeline,
        spec: activeSpec || undefined,
        specGrants: this.specGrants.digestsFor(activeSpec),
        reasoningEffort: this.reasoningEffort || undefined,
        chatRevision: sentRev || undefined,
        attached: sentAttached.length > 0 ? sentAttached : undefined,
        session: CLIENT_SESSION,
        conversation: this.conversation,
        task: resumeDaemonTask,
        taskAction: resumeDaemonTask ? 'resume' : undefined,
        skill: this.taskPlanMode.skill,
      }
    );
  }

  private takeAttached(): AttachedOutput[] {
    const taken = this.attached;
    this.attached = [];
    if (taken.length > 0) {
      this.postSafe({ type: 'info', text: '↳ sent with this question, once: the output of ' + attachedNames(taken.map((a) => a.command)) });
    }
    return taken;
  }

  // /github connect. The token is read from VS Code's own hidden box, sent to
  // the daemon once, and dropped: this method's variable is the only place it
  // ever is in this client.
  private async githubConnect(): Promise<string> {
    const typed = await ChatPanel.askGitHubToken();
    if (typed === undefined) {
      return GITHUB_CONNECT_CANCELLED;
    }
    const token = typed.trim();
    if (token === '') {
      return GITHUB_NO_TOKEN;
    }
    try {
      const resp = await vscode.window.withProgress(
        { location: vscode.ProgressLocation.Notification, title: 'Mochiii: checking the token with GitHub…' },
        () => ChatPanel.githubSend(CLIENT_NAME, { action: 'connect', token }),
      );
      return formatGitHubResult(resp);
    } catch (err) {
      return formatGitHubResult(undefined, err as Error);
    }
  }

  private beginTask(goal: string, history: Turn[], kind: string | undefined, autoApply: boolean, mode?: string): void {
    this.endProgress();
    // Where an edit waits for a person (Manual), nothing continues by itself;
    // nor does a task the daemon runs itself (/hunt), which continues there.
    const continues = (autoApply || mode === 'plan') && !DAEMON_TASK_MODES.has(mode ?? '');
    this.task = new TaskRun(goal, continues);
    this.pauseShown = false;
    this.daemonTask = undefined;
    this.taskHistory = history;
    this.taskPlanMode = { kind, mode, autoApply, skill: this.turnSkill };
    this.turnSkill = undefined;
    // The live line counts this task's tokens: the run's session total, less
    // what it held when the task began. Until that is known the line waits
    // for the segment's own count.
    this.meterBase = undefined;
    const task = this.task;
    spendStatus(CLIENT_NAME, CLIENT_SESSION)
      .then((st) => {
        if (this.task === task && this.meterBase === undefined) this.meterBase = st?.session?.tokens ?? 0;
      })
      .catch(() => undefined);
    this.meterTokens = 0;
    this.shownSteps = 0;
    this.startProgress();
  }

  // keepAnswer stores a task's segments as the one answer they are, marked as
  // the LAST one ended. Each ending builds its own turn, cut-off mark and all,
  // where clients/tui/incompleteparity_test.go looks for it.
  private keepAnswer(turn: Turn, continued: boolean): void {
    let content = turn.content;
    const last = this.transcript[this.transcript.length - 1];
    if (continued && last && last.role === 'assistant') {
      content = [last.content, content].filter((text) => text.trim()).join('\n\n');
      this.transcript.pop();
    }
    this.transcript.push({ ...turn, content });
  }

  // afterSegment runs when a turn ends: saves come first, then what is next.
  private async afterSegment(
    task: TaskRun,
    controller: AbortController,
    end: { answer: string; stop?: IncompleteInfo; usage?: TurnUsage; check?: WorkingCopyInfo }
  ): Promise<void> {
    this.segmentRunning = false;
    this.streamingAnswer = '';
    if (this.autoApplyRunInFlight) {
      await this.autoApplyDone;
    }
    if (controller.signal.aborted || this.disposed || this.task !== task) {
      return; // stopped, or the chat moved on
    }
    const next = task.end({
      answer: end.answer,
      steps: end.usage?.calls ?? this.segmentSteps,
      tokens: end.usage ? end.usage.prompt_tokens + end.usage.completion_tokens : 0,
      stop: end.stop,
      saved: [...this.segmentSaved],
      notSaved: [...this.segmentNotSaved],
      check: end.check,
      thoughts: this.segmentThoughts,
      looked: [...this.segmentLooked],
    });
    this.segmentSteps = 0;

    if (next.kind === 'continue') {
      this.postSafe({
        type: 'segmentEnd',
        text: end.stop ? 'Continuing by itself.' : 'Checking that the task is finished.',
      });
      if (next.waitMs > 0) {
        await new Promise<void>((resolve) => {
          const timer = setTimeout(resolve, next.waitMs);
          controller.signal.addEventListener('abort', () => {
            clearTimeout(timer);
            resolve();
          }, { once: true });
        });
      }
      if (controller.signal.aborted || this.disposed || this.task !== task) {
        return;
      }
      this.startSegment(task, next.prompt);
      return;
    }

    this.inFlight = undefined;
    const daemonTask = this.daemonTask;
    if (daemonTask && daemonTask.state !== 'finished') {
      // A task the daemon runs and saves (/hunt): any ending but finished can
      // be carried on, as the terminal's /task resume does.
      this.pauseShown = true;
      this.postSafe({
        type: 'incomplete',
        info: { reason: end.stop?.reason ?? 'agent_budget', detail: end.stop?.detail || daemonTask.detail || `the task is ${daemonTask.state}`, resume: true },
      });
    } else if (next.kind === 'paused') {
      this.pauseShown = true;
      this.postSafe({ type: 'incomplete', info: { reason: end.stop?.reason ?? 'task_limit', detail: next.why, resume: true } });
    }
    this.endProgress(daemonTask && daemonTask.state !== 'finished' ? 'paused' : next.kind);
    this.host.webview.postMessage({ type: 'done' });
    if (this.spendNotice) {
      this.postSafe({ type: 'info', text: 'budget: ' + this.spendNotice });
      this.spendNotice = '';
    }
    if (this.chatSync && this.chatRev === '') {
      // Not under a review: catchUp waits for one to finish (canCatchUp), and
      // not under a paused task's Resume, which a whole redraw would take away.
      void this.catchUp();
    }
  }

  private startSegment(task: TaskRun, prompt: string): void {
    const { kind, autoApply, mode } = this.taskPlanMode;
    this.postSafe({ type: 'segmentStart' });
    // No pipeline: /team's roles ran in the first segment.
    this.startModelTurn(task.goal, prompt, kind, autoApply, mode, undefined, task);
  }

  private onResumeTask(): void {
    const task = this.task;
    if (this.inFlight || this.autoApplyRunInFlight) {
      return;
    }
    if (!task) {
      this.replyLocal('That task is no longer open. Say what to do next.');
      this.postSafe({ type: 'done' });
      return;
    }
    let prompt = task.resume();
    this.pauseShown = false;
    if (this.daemonTask) {
      // The daemon carries its own task on from its saved ledger: the id and
      // "continue", as the terminal's /task resume sends.
      this.resumingDaemonTask = this.daemonTask.id;
      prompt = 'continue';
    }
    this.startProgress();
    this.startSegment(task, prompt);
  }

  // THE LINE CLAUDE CODE SHOWS: time, steps and the provider's own tokens.
  // Steps and tokens are exact at each segment's end; between, tokens come
  // from the daemon's meter and a step is each time that meter moves.
  private startProgress(): void {
    this.stopProgressTimer();
    let polledAt = 0;
    let polling = false;
    const tick = (): void => {
      this.postProgress();
      const now = Date.now();
      if (polling || !this.segmentRunning || now - polledAt < SPEND_POLL_MS) return;
      polledAt = now;
      polling = true;
      const task = this.task;
      spendStatus(CLIENT_NAME, CLIENT_SESSION)
        .then((status) => {
          if (task !== this.task || this.meterBase === undefined) return;
          const tokens = (status?.session?.tokens ?? 0) - this.meterBase;
          if (tokens > this.meterTokens) {
            this.meterTokens = tokens;
            if (this.segmentRunning) this.segmentSteps++;
          }
        })
        .catch(() => undefined) // the line only loses its freshest number
        .finally(() => (polling = false));
    };
    this.progressTimer = setInterval(tick, PROGRESS_MS);
    this.postProgress();
  }

  private stopProgressTimer(): void {
    if (this.progressTimer) clearInterval(this.progressTimer);
    this.progressTimer = undefined;
  }

  private postProgress(end?: TaskProgress['state']): void {
    const task = this.task;
    if (!task) return;
    const state = end ?? (this.pendingApproval || this.editAnswered ? 'waiting' : 'working');
    this.shownSteps = Math.max(this.shownSteps, task.steps + this.segmentSteps);
    this.postSafe({
      type: 'taskProgress',
      working: state === 'working' || state === 'waiting',
      text: progressText({ state, ms: task.elapsedMs(), steps: this.shownSteps, tokens: Math.max(task.tokens, this.meterTokens) }),
    });
  }

  // endProgress stops the line, leaving the totals when the task has an ending.
  private endProgress(state?: TaskProgress['state']): void {
    this.stopProgressTimer();
    if (state && this.task) {
      this.task.waiting(true);
      this.postProgress(state);
    }
  }

  private forgetTask(): void {
    this.endProgress();
    this.task = undefined;
    this.pauseShown = false;
    this.daemonTask = undefined;
    this.postSafe({ type: 'taskProgress', working: false, text: '' });
  }

  // onToolApprovalDecision relays what the user clicked back to the waiting
  // daemon.
  //
  // The call id is checked, not trusted. A click that arrives after the turn
  // moved on -- a double-click, a lagging renderer, a stale panel -- must not
  // answer whatever question happens to be pending NOW, which is the one way a
  // click on one prompt could authorise a call the user never saw. A mismatch
  // is dropped, and the daemon's own re-check of the id and argument digest is
  // the second lock behind this one.
  private onToolApprovalDecision(callId: string | undefined, decision: string): void {
    const pending = this.pendingApproval;
    if (!pending || (callId !== undefined && callId !== pending.callId)) {
      return;
    }
    if (decision === APPROVAL_APPROVE_FOR_SPEC) {
      // Not offered: a message claiming this answer answers nothing -- the
      // same as a stray key in the TUI -- and the question stays open.
      if (!pending.specGrant) {
        return;
      }
      this.specGrants.remember(pending.spec, pending.specGrant, pending.label);
    }
    this.pendingApproval = undefined;
    pending.respond(decision);
  }

  // autoVerdict is Auto's answer to one question: '' is yes, a reason is "ask,
  // and say why", and undefined is "this is not a full-access turn". The
  // reason is the daemon's: one rule for every client (daemon/autorule.go).
  private autoVerdict(req: ToolApprovalRequest): string | undefined {
    if (!this.liveAuto || this.planTurn || !autoAccepted() || !workspacePath()) {
      return undefined;
    }
    return autoAsks(req);
  }

  private async onModeChanged(mode: string): Promise<void> {
    this.liveAuto = mode === 'auto';
    if (!this.liveAuto || !this.inFlight || this.planTurn) {
      return;
    }
    if (autoNeedsConsent() && !this.consentOpen) {
      this.consentOpen = true;
      const agreed = await askAutoConsent().finally(() => (this.consentOpen = false));
      if (!agreed) {
        this.liveAuto = false;
        this.postSafe({ type: 'setModeFromHost', mode: 'manual' });
        return;
      }
    }
    // The question already waiting, read after the warning: it may have gone.
    const pending = this.pendingApproval;
    if (pending && this.autoVerdict(pending.req) === '') {
      this.pendingApproval = undefined;
      pending.respond(APPROVAL_APPROVE, true);
      this.postSafe({ type: 'toolApprovalAuto', callId: pending.callId });
    }
  }

  // consentThenStart shows the one-time warning, then sends what was typed:
  // in Auto when accepted, in Manual otherwise.
  private async consentThenStart(
    displayText: string,
    wirePrompt: string,
    promptKind: string | undefined,
    mode?: string,
    pipeline?: string[]
  ): Promise<void> {
    const retrying = this.retryingPrompt;
    this.consentOpen = true;
    const agreed = await askAutoConsent().finally(() => (this.consentOpen = false));
    if (this.disposed) {
      return;
    }
    if (!agreed) {
      this.postSafe({ type: 'setModeFromHost', mode: 'manual' });
    }
    this.retryingPrompt = retrying;
    this.startModelTurn(displayText, wirePrompt, promptKind, agreed, !agreed && mode === 'auto' ? 'manual' : mode, pipeline);
    this.retryingPrompt = false;
  }

  // THE QUESTION ABOUT THIS PROJECT'S INSTRUCTIONS (instructionsGate.ts).

  // instructionsPending reports whether a question must first go through
  // instructionsThenStart: the project is not known yet, or it has a file,
  // commands or skills nobody has answered for.
  private instructionsPending(): boolean {
    const root = workspacePath();
    if (!root) {
      return false;
    }
    const known = this.instr;
    if (!known || known.root !== root) {
      return true;
    }
    if (known.skip || known.state?.decided) {
      return false;
    }
    return needsAnswer(known.state, listProjectCommands(root).length);
  }

  // instructionsThenStart learns the project's state if it is not known, asks
  // when it must, keeps the answer, and then sends the question -- or, when the
  // question was closed unanswered, does not, and says so.
  private async instructionsThenStart(run: () => void): Promise<void> {
    const root = workspacePath();
    const retrying = this.retryingPrompt;
    this.instrAsking = true;
    try {
      if (!this.instr || this.instr.root !== root) {
        try {
          const resp = await sendInstructions(CLIENT_NAME, { action: 'state' });
          this.instr = resp.error ? { root, skip: true } : { root, state: resp };
        } catch {
          // An older daemon, or none: the question goes ahead as it always did.
          this.instr = { root, skip: true };
        }
      }
      const commands = listProjectCommands(root);
      const st = this.instr.state;
      if (this.instr.skip || !needsAnswer(st, commands.length)) {
        this.retryingPrompt = retrying;
        run();
        return;
      }
      const answer = await askInstructions(st, commands.length, () => this.showProjectInstructions(st, commands));
      if (this.disposed) {
        return;
      }
      if (answer === 'cancel') {
        this.postSafe({
          type: 'info',
          text: `Your question was not sent: it waits for an answer about this project's ${INSTRUCTIONS_FILE}. Send it again to be asked again.`,
        });
        this.postSafe({ type: 'done' });
        return;
      }
      try {
        const resp = await sendInstructions(CLIENT_NAME, { action: answer });
        if (resp.error) {
          throw new Error(resp.error);
        }
        this.instr = { root, state: resp };
        this.postSafe({ type: 'info', text: answeredLine(st, commands.length, answer === 'trust') });
        this.repostCatalogIfChanged(); // the project's commands, offered or not
      } catch (err) {
        // The answer could not be kept. The question goes ahead without the
        // file, which is what an undecided project gets, and is not held for
        // it again in this session.
        this.instr = { root, state: st, skip: true };
        this.postSafe({
          type: 'info',
          text: `⚠ ${(err as Error).message} Your question goes ahead without ${INSTRUCTIONS_FILE}.`,
        });
      }
      if (this.inFlight || this.autoApplyRunInFlight) {
        this.postSafe({ type: 'info', text: 'Your earlier question was not sent; send it again' });
        return;
      }
      this.retryingPrompt = retrying;
      run();
    } finally {
      this.retryingPrompt = false;
      this.instrAsking = false;
    }
  }

  // showProjectInstructions opens what the project has, for "Show first": the
  // file as the model would get it, and the names of its commands and skills.
  private async showProjectInstructions(st: InstructionsState | undefined, commands: string[]): Promise<void> {
    const parts: string[] = [];
    if (fileUsable(st)) {
      try {
        const resp = await sendInstructions(CLIENT_NAME, { action: 'view' });
        parts.push(resp.error ? `⚠ ${resp.error}` : viewedInstructions(resp));
      } catch (err) {
        parts.push(`⚠ ${(err as Error).message}`);
      }
    }
    if (commands.length > 0) {
      // Each command's prompt, as it would be sent (usercommands.go projectCommandsShown).
      const read = readCommandFolder(workspacePath(), PROJECT_COMMANDS_DIR, SOURCE_PROJECT, PROJECT_COMMANDS_DIR);
      const lines = [projectCommandsShown(read.cmds)];
      for (const s of read.skips) lines.push(`not a command: ${plainText(s.file)}: ${plainText(s.why)}`);
      parts.push(lines.join('\n'));
    }
    if ((st?.skills ?? 0) > 0) {
      parts.push(`${st?.skills} skill(s) in .mochiii/skills: each folder's SKILL.md says what it is for.`);
    }
    const doc = await vscode.workspace.openTextDocument({ content: parts.join('\n\n') + '\n', language: 'markdown' });
    await vscode.window.showTextDocument(doc, { preview: true });
  }

  // noteInstructionsTurn takes the file's state from a question's handshake and
  // says a change once (the terminal's handleInstructionsTurn).
  private noteInstructionsTurn(state: InstructionsState): void {
    const root = workspacePath();
    this.instr = { root, state, skip: this.instr?.root === root ? this.instr.skip : undefined };
    this.repostCatalogIfChanged(); // an answer given in the terminal, say
    const changed = state.changed === true;
    const skills = state.skills_changed ?? [];
    if (!changed && skills.length === 0) {
      return;
    }
    if (changed) {
      this.postSafe({ type: 'info', text: changedInstructionsLine(state) });
    }
    if (skills.length > 0) {
      this.postSafe({ type: 'info', text: changedSkillsLine(skills) });
    }
    void sendInstructions(CLIENT_NAME, { action: 'seen' }).catch(() => undefined);
  }

  // clearPendingApproval denies anything still waiting when a turn ends.
  //
  // Nothing should be: the daemon does not send done while it is waiting for an
  // answer. It exists because the alternative to a stale pending approval is a
  // closure holding a dead socket that a later click would fire into, and
  // denying costs nothing when there is nothing left to deny.
  private clearPendingApproval(): void {
    const pending = this.pendingApproval;
    this.pendingApproval = undefined;
    pending?.respond(APPROVAL_DENY);
  }

  // clearPendingReview resets all sequential edit-review state -- called on
  // a new prompt (a safety net; the webview already hides a stale panel
  // locally on send) and again once a review's final summary has been
  // posted, so a lagging click after the review ended is a no-op.
  private clearPendingReview(): void {
    this.releaseHeldEdit(); // the loop then finds nothing left
    this.pendingBlocks = [];
    this.currentIndex = 0;
    this.runBackupDir = undefined;
    this.applied = 0;
    this.skipped = 0;
    this.refused = 0;
    this.refusalReasons = [];
    this.appliedPaths = [];
  }

  // startEditReview begins reviewing every block the daemon parsed out of
  // the just-completed response, one at a time -- mirroring
  // checkForEditBlocks/advanceReview in clients/tui/chat.go, except there is
  // no local pre-gating here: the daemon already sent the full, ungated
  // parse result (see editProposalsFromBlocks in daemon/server.go), and
  // each block is only ever validated when the user actually clicks Apply
  // for it (see onApplyEdit) -- or, in an auto-apply run, when runAutoApply
  // drives that same validation itself (see below).
  //
  // The initial postCurrentBlockOrSummary() call always posts block 0's
  // editProposal first, whether or not this run is auto -- this keeps the
  // message sequence identical in both modes (one editProposal per block,
  // always immediately before that block's applyResult); auto mode differs
  // only in WHO triggers the apply that follows it (runAutoApply calling
  // onApplyEdit itself, instead of waiting for a webview 'applyEdit'
  // message).
  private startEditReview(blocks: EditBlockWire[]): void {
    this.clearPendingReview();
    this.pendingBlocks = blocks;
    this.skipHeld = false;
    // One backup folder for the whole task, so one Undo.
    this.runBackupDir = this.task?.backupDir || undefined;
    this.postCurrentBlockOrSummary();
    if (this.currentRunAutoApply) {
      this.autoApplyDone = this.runAutoApply();
    }
  }

  // runAutoApply self-drives the SAME per-block apply path a manual click
  // would (onApplyEdit): apply the block at currentIndex, capture
  // runBackupDir on first success, tally applied/refused, post applyResult,
  // advance, post the next block's editProposal (or, once done, the
  // editSummary) -- all of that already lives in onApplyEdit/
  // postCurrentBlockOrSummary, so this loop reuses it completely rather
  // than reimplementing any part of it. Each iteration is awaited before
  // the next begins (no Promise.all/batching), which is what preserves
  // stale-edit safety: block i+1 is only ever applied against whatever is
  // actually on disk after block i's apply (or refusal) has already
  // happened, identical to the manual one-click-at-a-time property. There
  // is no artificial delay between iterations -- it fires as fast as each
  // daemon round trip allows.
  //
  // A gate refusal requires no special handling here: onApplyEdit already
  // records refused/refusalReasons and moves on regardless of who called
  // it, so a refused block is simply skipped over and the loop continues
  // to the next block -- fully auto, no fallback to a manual prompt.
  private async runAutoApply(): Promise<void> {
    this.autoApplyRunInFlight = true;
    try {
      while (this.currentIndex < this.pendingBlocks.length) {
        if (this.asksBeforeSaving(this.pendingBlocks[this.currentIndex])) {
          await new Promise<void>((resolve) => {
            this.editAnswered = resolve;
            if (this.skipHeld) {
              this.skipForStop();
            } else {
              // A question like any other: the user's time, not the task's.
              this.task?.waiting(true);
              this.postProgress();
            }
          });
          if (!this.skipHeld) {
            this.task?.waiting(false);
            this.postProgress();
          }
        } else {
          await this.onApplyEdit();
        }
      }
    } finally {
      this.autoApplyRunInFlight = false;
    }
  }

  // postCurrentBlockOrSummary sends the webview whatever comes next: the
  // not-yet-processed block at currentIndex, or, once every block has been
  // applied/skipped/refused, a one-time end-of-run summary -- mirroring
  // finishReview's system-turn text in clients/tui/chat.go.
  private postCurrentBlockOrSummary(): void {
    if (this.currentIndex < this.pendingBlocks.length) {
      this.host.webview.postMessage({
        type: 'editProposal',
        edit: this.pendingBlocks[this.currentIndex],
        autoAsk: this.asksBeforeSaving(this.pendingBlocks[this.currentIndex])
          ? autoAskLine(editAsks(workspacePath(), this.pendingBlocks[this.currentIndex].file_path))
          : undefined,
        index: this.currentIndex,
        total: this.pendingBlocks.length,
      });
      return;
    }
    this.host.webview.postMessage({
      type: 'editSummary',
      total: this.pendingBlocks.length,
      applied: this.applied,
      skipped: this.skipped,
      refused: this.refused,
      refusalReasons: this.refusalReasons,
      backupDir: this.runBackupDir,
    });
    // A spec the user just accepted becomes the one they are working to.
    const accepted = appliedSpec(this.turnMode, this.appliedPaths);
    if (accepted) {
      void setActiveSpec(accepted).then(() => this.postActiveSpec());
      this.host.webview.postMessage({ type: 'specNotice', kind: 'spec-active', text: activatedText(accepted) });
    }
    this.clearPendingReview();
  }

  // onApplyEdit sends the current block to the daemon exactly as received
  // -- no re-parsing, no re-diffing. All safety gates (exact-match,
  // ambiguity-refuse, workspace confinement, secret-file refusal, syntax
  // gate) run daemon-side in editapply.PrepareEdit; this only relays the
  // verbatim result, success or refusal, back to the webview and advances
  // to the next block either way -- a gate refusal is discovered here, at
  // apply-click time, not pre-filtered before display (see the class-level
  // doc comment on pendingBlocks).
  //
  // runBackupDir is threaded through as ApplyEditRequest.BackupSessionDir
  // once the FIRST block in this run applies successfully, so every
  // subsequent block in the same run reuses that one backup session dir --
  // this is what lets `edits undo` revert the whole batch together.
  private async onApplyEdit(): Promise<void> {
    if (this.applyInFlight || this.currentIndex >= this.pendingBlocks.length) {
      return;
    }
    const edit = this.pendingBlocks[this.currentIndex];
    this.applyInFlight = true;
    try {
      const result = await applyEdit(CLIENT_NAME, workspacePath(), edit, this.runBackupDir);
      if (result.applied) {
        if (!this.runBackupDir) {
          this.runBackupDir = result.backup_dir;
        }
        this.applied++;
        this.appliedPaths.push(edit.file_path);
        this.segmentSaved.push(edit.file_path);
        if (this.task && !this.task.backupDir && result.backup_dir) {
          this.task.backupDir = result.backup_dir;
        }
      } else {
        this.refused++;
        this.refusalReasons.push(`${edit.file_path}: ${result.error ?? 'refused'}`);
        this.segmentNotSaved.push({ file: edit.file_path, why: result.error ?? 'refused' });
      }
      this.host.webview.postMessage({
        type: 'applyResult',
        applied: result.applied,
        error: result.error,
        backupDir: result.backup_dir,
        // What the gates learned, not what they decided. Absent on an older
        // daemon, which is why both are optional all the way down.
        syntaxNote: result.syntax_note,
        matchNote: result.match_note,
      });
    } catch (err) {
      const message = (err as Error).message;
      this.refused++;
      this.refusalReasons.push(`${edit.file_path}: ${message}`);
      this.segmentNotSaved.push({ file: edit.file_path, why: message });
      this.host.webview.postMessage({
        type: 'applyResult',
        applied: false,
        error: message,
      });
    } finally {
      this.applyInFlight = false;
      this.currentIndex++;
      this.releaseHeldEdit();
      this.postCurrentBlockOrSummary();
    }
  }

  private onViewDiff(index: number): void {
    if (index < 0 || index >= this.pendingBlocks.length) {
      return;
    }
    const edit = this.pendingBlocks[index];
    const filename = edit.file_path.split(/[/\\]/).pop() || 'Snippet';
    const originalUri = DiffContentProvider.addContent(edit.search, filename);
    const modifiedUri = DiffContentProvider.addContent(edit.replace, filename);
    vscode.commands.executeCommand('vscode.diff', originalUri, modifiedUri, `Proposed Edit: ${edit.file_path}`);
  }

  // onSkipEdit skips the current block with no daemon call, then advances
  // -- same "no confirm prompt needed, just move on" shape as Apply's
  // advance, but nothing is sent over the wire.
  // asksBeforeSaving is the second gate, and the one that counts: whatever
  // was answered before, Auto saves by itself only inside the project, and
  // never its MOCHIII.md (as the terminal's auto-approve).
  private asksBeforeSaving(edit: EditBlockWire): boolean {
    return this.currentRunAutoApply && editAsks(workspacePath(), edit.file_path) !== '';
  }

  // skipForStop answers a held edit for a person who pressed Stop: not saved.
  private skipForStop(): void {
    this.postSafe({ type: 'applyResult', applied: false, error: 'not saved: you stopped the task' });
    this.onSkipEdit();
  }

  private releaseHeldEdit(): void {
    const answered = this.editAnswered;
    this.editAnswered = undefined;
    answered?.();
  }

  private onSkipEdit(): void {
    if (this.currentIndex >= this.pendingBlocks.length || this.applyInFlight) {
      return;
    }
    this.segmentNotSaved.push({
      file: this.pendingBlocks[this.currentIndex].file_path,
      why: this.skipHeld ? 'the user stopped the task' : 'the user skipped it',
    });
    this.skipped++;
    this.currentIndex++;
    this.releaseHeldEdit();
    this.postCurrentBlockOrSummary();
  }

  // onUndoEdit reverts a completed run's shared backup session by ID
  // (backupDir), triggering the exact same runUndoSession logic the CLI's
  // `edits undo` uses -- no restore logic lives here or anywhere else in
  // the extension. backupDir comes from the WEBVIEW, which already
  // received and rendered it in the run's editSummary message -- not from
  // this.runBackupDir, which postCurrentBlockOrSummary already clears via
  // clearPendingReview() the moment that summary is posted (see Phase 0's
  // finding on this). The webview is therefore the only reliable holder of
  // "which session to undo" by the time a user actually clicks the button.
  //
  // guarded (paths left untouched because they changed since the apply
  // run) is relayed to the webview verbatim -- this method never collapses
  // it into a bare success/failure so the webview can render an honest
  // partial-undo message rather than imply a full revert happened.
  private async onUndoEdit(backupDir: string): Promise<void> {
    if (this.undoInFlight) {
      return;
    }
    // The folder is the whole task's: undone under a running task, the next
    // part would build on edits that are no longer there.
    if (this.inFlight || this.autoApplyRunInFlight) {
      this.postSafe({ type: 'undoResult', restored: 0, error: 'stop the task first' });
      return;
    }
    this.undoInFlight = true;
    try {
      const result = await undoEdits(CLIENT_NAME, workspacePath(), backupDir);
      if (!result.error && this.task?.backupDir === backupDir) {
        this.forgetTask(); // nothing of it is left to resume
      }
      this.host.webview.postMessage({
        type: 'undoResult',
        restored: result.restored,
        guarded: result.guarded,
        error: result.error,
      });
    } catch (err) {
      this.host.webview.postMessage({
        type: 'undoResult',
        restored: 0,
        error: (err as Error).message,
      });
    } finally {
      this.undoInFlight = false;
    }
  }

  // HISTORY, Claude Code style: every chat is kept (mochiii.history.autoSave,
  // on by default) and listed with its title and age; the search box matches
  // what was SAID, not only titles; bookmarked chats are pinned and never
  // pruned. The chats live in the daemon's archive (daemon/chatarchive.go),
  // shared with the terminal's /history.
  //
  // AUTO-SAVE REVERSES A RECORDED RULE, BY THE USER'S CHOICE (2026-10-06):
  // chatarchive.go writes only chats the user saves, "the owner's requirement
  // ... that disk use stays the user's choice". The setting is that choice, and
  // the archive's bounds (50 chats, 20 MB per workspace, bookmarks exempt) hold.
  private autoSave(): boolean {
    return vscode.workspace.getConfiguration('mochiii').get<boolean>('history.autoSave', true) !== false;
  }

  private postSafe(m: Record<string, unknown>): void {
    try {
      void this.host.webview.postMessage(m);
    } catch {
      // panel closed meanwhile
    }
  }

  // Saves the current chat (or updates its saved copy). "Nothing to save" --
  // an empty chat, or one with no answer yet -- is not a failure.
  private async saveCurrentChat(): Promise<boolean> {
    if (this.transcript.length === 0) {
      return false;
    }
    try {
      const r = await chatHistory(CLIENT_NAME, 'save');
      return !r.error && !!r.entry;
    } catch {
      return false;
    }
  }

  private async onHistoryList(query: string): Promise<void> {
    try {
      const r = await chatHistory(CLIENT_NAME, 'list', { query: query.trim() || undefined });
      this.postSafe({ type: 'historyEntries', entries: r.entries ?? [], query, error: r.error });
      const current = (r.entries ?? []).find((e) => e.current);
      if (!query.trim()) {
        this.postSafe({ type: 'currentBookmark', on: current?.bookmarked === true });
      }
    } catch (err) {
      this.postSafe({ type: 'historyEntries', entries: [], query, error: (err as Error).message });
    }
  }

  // Renders turns as the whole chat, replacing what is on screen.
  private showTurns(turns: Turn[], info: string): void {
    this.transcript = turns;
    this.lastGrounding = undefined;
    this.postSafe({ type: 'clearTranscript' });
    this.postSafe({ type: 'history', turns });
    if (info) {
      this.postSafe({ type: 'info', text: info });
    }
  }

  // canCatchUp: the transcript may be changed under the user now -- the daemon
  // keeps a shared chat, no "+" is on its way to it, and nothing on screen holds
  // the turn in progress (a stream, a review, an approval).
  private canCatchUp(): boolean {
    return (
      this.chatSync &&
      // A paused task's Resume is on screen: fetching the chat whole would
      // redraw the transcript and take it away (FOUND 2026-11-23, reproduced
      // 2026-11-28: Index restarts the service, the task's parts come back
      // "behind", and the pause lost its Resume). The chat is fetched once the
      // task is resumed and over, or left for another question.
      !this.pauseShown &&
      !this.resetPending &&
      !this.catchUpInFlight &&
      !this.inFlight &&
      !this.autoApplyRunInFlight &&
      this.pendingBlocks.length === 0 &&
      !this.pendingApproval
    );
  }

  // catchUp asks the daemon what the shared chat gained since this panel last
  // looked, and shows it. A failure is not worth interrupting anyone for: the
  // daemon being away is reported by the next thing that needs it.
  private async catchUp(): Promise<void> {
    if (!this.canCatchUp()) {
      return;
    }
    const since = this.chatRev;
    this.catchUpInFlight = true;
    let r: ChatHistoryResponse;
    try {
      r = await chatHistory(CLIENT_NAME, 'current', { since });
    } catch {
      return;
    } finally {
      this.catchUpInFlight = false;
    }
    // Dropped if the panel moved on while it was asked: an answer to an older
    // question would undo what happened since.
    if (r.error || since !== this.chatRev || !this.canCatchUp()) {
      return;
    }
    this.adoptChat(r);
  }

  // adoptChat applies an answer to 'current': what the chat gained is appended
  // below what is here, so this panel's own turns stay as they were shown; a
  // chat that was replaced (a new chat, a resume, a compact in the other
  // window) is shown whole.
  private adoptChat(r: ChatHistoryResponse): void {
    if (!r.chat_revision || r.chat_revision === this.chatRev) {
      return;
    }
    const quiet = this.chatQuiet;
    this.chatRev = r.chat_revision;
    this.chatQuiet = false;
    const turns = turnsFromWire(r.turns);
    if (r.append) {
      if (turns.length === 0) {
        return;
      }
      if (!quiet) {
        const n = turns.length;
        this.postSafe({ type: 'info', text: `${n} message${n === 1 ? '' : 's'} from another Mochiii window on this workspace` });
      }
      this.transcript.push(...turns);
      this.postSafe({ type: 'history', turns });
      return;
    }
    let note = '';
    if (!quiet) {
      note = turns.length === 0 ? 'This chat was cleared in another Mochiii window' : 'This chat was changed in another Mochiii window · showing it as it is now';
    }
    this.showTurns(turns, note);
    // The header star belongs to whichever chat this now is.
    void this.onHistoryList('');
  }

  private async onHistoryResume(id: string): Promise<void> {
    if (this.inFlight || this.autoApplyRunInFlight) {
      this.postSafe({ type: 'notice', text: 'Wait for the current answer to finish before opening another chat.' });
      return;
    }
    if (this.autoSave()) {
      await this.saveCurrentChat();
    }
    try {
      const r = await chatHistory(CLIENT_NAME, 'resume', { id });
      if (r.error || !r.turns) {
        this.postSafe({ type: 'notice', text: r.error || 'That chat could not be opened.' });
        return;
      }
      this.clearPendingApproval();
      this.clearPendingReview();
      this.forgetTask();
      this.showTurns(turnsFromWire(r.turns), `Opened “${r.entry?.title ?? 'chat'}” from history`);
      this.conversation = newConversationId(); // a kept server stays with the chat it served
      // The resumed chat IS the shared chat now, as of this revision.
      this.chatRev = r.chat_revision ?? '';
      this.chatQuiet = false;
      this.postSafe({ type: 'currentBookmark', on: r.entry?.bookmarked === true });
    } catch (err) {
      this.postSafe({ type: 'notice', text: `Could not open that chat: ${(err as Error).message}` });
    }
  }

  // id '' is the current chat, which the daemon saves first.
  private async onHistoryBookmark(id: string, on: boolean): Promise<void> {
    try {
      const r = await chatHistory(CLIENT_NAME, on ? 'bookmark' : 'unbookmark', { id: id || undefined });
      if (r.error) {
        this.postSafe({ type: 'notice', text: r.error });
        return;
      }
      if (!id || r.entry?.current) {
        this.postSafe({ type: 'currentBookmark', on });
      }
      this.postSafe({ type: 'historyChanged' });
    } catch (err) {
      this.postSafe({ type: 'notice', text: `Could not bookmark that chat: ${(err as Error).message}` });
    }
  }

  private async onHistoryDelete(id: string): Promise<void> {
    const DELETE = 'Delete';
    const pick = await vscode.window.showWarningMessage('Delete this chat from history? This cannot be undone.', { modal: true }, DELETE);
    if (pick !== DELETE) {
      return;
    }
    try {
      const r = await chatHistory(CLIENT_NAME, 'delete', { id });
      if (r.error) {
        this.postSafe({ type: 'notice', text: r.error });
      }
      this.postSafe({ type: 'historyChanged' });
      // A deleted chat leaves the empty chat's recent list too.
      void this.onHistoryList('');
    } catch (err) {
      this.postSafe({ type: 'notice', text: `Could not delete that chat: ${(err as Error).message}` });
    }
  }

  // /compact: the daemon summarises the older turns with one model call, keeps
  // the recent ones, and saves the whole chat to history first.
  private async compactChat(): Promise<string> {
    if (this.transcript.length === 0) {
      return 'Nothing to compact: this chat is empty.';
    }
    this.postSafe({ type: 'info', text: 'Compacting: summarising the earlier part of this chat…' });
    try {
      const r = await chatHistory(CLIENT_NAME, 'compact', this.preferredTier ? { tier: this.preferredTier } : {});
      if (r.error || !r.turns) {
        return r.error ? r.error.charAt(0).toUpperCase() + r.error.slice(1) + '.' : 'compact did not return a chat.';
      }
      this.showTurns(
        turnsFromWire(r.turns),
        `Conversation compacted · ${r.compacted ?? 0} earlier messages summarised · the full chat is saved in History`,
      );
      this.chatRev = r.chat_revision ?? '';
      this.chatQuiet = false;
      this.postSafe({ type: 'currentBookmark', on: false });
      return '';
    } catch (err) {
      return `Could not compact: ${(err as Error).message}`;
    }
  }

  private dispose(): void {
    this.stopProgressTimer();
    if (this.editAnswered) this.clearPendingReview(); // nobody is left to answer
    // Aborting the panel aborts the in-flight connection -- no orphaned
    // sockets left reading a dead webview.
    this.disposed = true;
    this.inFlight?.abort();
    this.connectPending?.resolve({ message: 'Cancelled: the chat was closed.', inUse: false });
    this.connectPending = undefined;
    if (ChatPanel.current === this) {
      ChatPanel.current = undefined;
    }
    while (this.disposables.length) {
      this.disposables.pop()?.dispose();
    }
    this.host.close();
  }

  private getHtml(extensionUri: vscode.Uri): string {
    const webview = this.host.webview;
    const scriptUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'main.js'));
    const pagesUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'pages.js'));
    const marketUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'marketplace.js'));
    const connectUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'connect.js'));
    const mcpPopupUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'mcpPopup.js'));
    const credentialGuardUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'credentialGuard.js'));
    const controlsUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'controls.js'));
    const logoUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'logo.png'));
    const fontsUri = webview.asWebviewUri(vscode.Uri.joinPath(extensionUri, 'media', 'fonts'));
    const nonce = getNonce();

    return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src ${webview.cspSource} https: data:; style-src ${webview.cspSource} 'unsafe-inline'; font-src ${webview.cspSource}; script-src 'nonce-${nonce}';">
<title>Mochiii Chat</title>
${answerFontPreload(fontsUri.toString())}
<style>
${answerFontFaces(fontsUri.toString())}
${chatPanelStyles()}
${chatPagesStyles()}
${chatLookStyles()}
${mcpMarketplaceStyles('.market-root')}
</style>
</head>
<body>
${chatPanelBodyMarkup(logoUri.toString())}  <script nonce="${nonce}" src="${credentialGuardUri}"></script>
  <script nonce="${nonce}" src="${marketUri}"></script>
  <script nonce="${nonce}" src="${pagesUri}"></script>
  <script nonce="${nonce}" src="${connectUri}"></script>
  <script nonce="${nonce}" src="${mcpPopupUri}"></script>
  <script nonce="${nonce}" src="${controlsUri}"></script>
  <script nonce="${nonce}" src="${scriptUri}"></script>
</body>
</html>`;
  }
}

// workspacePath is the folder this window's daemon works in (workingFolder.ts),
// sent as PromptRequest.Workspace -- purely advisory (see protocol.go), lets
// the daemon report a mismatch if this doesn't match its own --workspace.
// Falls back to the first folder only before activation has chosen one.
function workspacePath(): string {
  return activeWorkingFolder() || (vscode.workspace.workspaceFolders?.[0]?.uri.fsPath ?? '');
}

// isBuiltinCommand reports whether a name is this client's own command, which
// a command file cannot take (userCommands.ts).
function isBuiltinCommand(name: string): boolean {
  return lookupSlash(name) !== undefined;
}

// userDefaultMode is mochiii.defaultMode as the USER set it. A folder's
// .vscode/settings.json is ignored: a cloned repository must not be able to
// switch full access on.
export function userDefaultMode(cfg: Pick<vscode.WorkspaceConfiguration, 'inspect'>): string {
  const found = cfg.inspect<string>('defaultMode');
  return found?.globalValue ?? found?.defaultValue ?? 'auto';
}

function getNonce(): string {
  let text = '';
  const possible = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789';
  for (let i = 0; i < 32; i++) {
    text += possible.charAt(Math.floor(Math.random() * possible.length));
  }
  return text;
}

export function chatPanelStyles(): string {
  return `  :root {
    /* TWO COLOURS, TWO JOBS. Blue is everything you act on: buttons, focus,
       selection, links, the effort and context indicators, your own messages.
       Rose is the brand: the lotus, the header mark, Mochiii's avatar. Every
       surface comes from the VS Code theme, so a dark theme gets dark controls --
       hard-coded #fff here is what made the pills glare as white blobs.

       THE BLUE IS THE THEME'S OWN (UI audit, 2026-11-21, step 2): a filled
       button is the theme's button, focus is its focus border, accent text is
       its link colour -- so Dark Modern, Light Modern and High Contrast each
       get their own, and the panel looks like part of the editor. The literals
       are only fallbacks for a build that does not define a variable. */
    --ct-bg: var(--vscode-editor-background, #f7f9fc);
    --ct-surface: var(--vscode-sideBar-background, #ffffff);
    --ct-rose: #e8919a;
    --ct-rose-deep: #d4727d;
    --ct-brand-gradient: linear-gradient(145deg, #e8919a, #d4727d);
    --ct-accent: var(--vscode-focusBorder, #2563eb);
    --ct-accent-strong: var(--vscode-textLink-foreground, #1d4ed8);
    --ct-accent-solid: var(--vscode-button-background, #2563eb);
    --ct-accent-solid-hover: var(--vscode-button-hoverBackground, #1d4ed8);
    --ct-on-accent: var(--vscode-button-foreground, #ffffff);
    --ct-accent-soft: color-mix(in srgb, var(--ct-accent) 13%, transparent);
    --ct-warn: #b45309;
    --ct-danger: #c0392b;
    /* "Applied" / "passed". The palette had warn and danger but no OK, so the
       two rules that needed one used #1e7a3a directly and stayed dark green on
       dark backgrounds. */
    --ct-ok: #1e7a3a;
    --ct-ink: var(--vscode-editor-foreground, #1f2937);
    --ct-muted: var(--vscode-descriptionForeground, #5b6474);
    --ct-border: var(--vscode-widget-border, color-mix(in srgb, var(--ct-ink) 14%, transparent));
    --ct-control-bg: var(--vscode-input-background, #ffffff);
    --ct-control-border: color-mix(in srgb, var(--ct-ink) 20%, transparent);
    --ct-popover-bg: var(--vscode-editorWidget-background, #ffffff);
    --ct-shadow: 0 12px 32px color-mix(in srgb, #000 28%, transparent);
    --ct-code-bg: var(--vscode-textCodeBlock-background, var(--vscode-editorWidget-background, rgba(0, 0, 0, 0.04)));
    --ct-code-fg: var(--vscode-editorWidget-foreground, inherit);
    --ct-user-bg: color-mix(in srgb, var(--ct-accent) 9%, transparent);
    --ct-radius: 14px;
    --ct-composer-bg: var(--vscode-input-background, #ffffff);
    --ct-composer-border: color-mix(in srgb, var(--ct-ink) 18%, transparent);
    --ct-composer-glow: color-mix(in srgb, var(--ct-accent) 30%, transparent);
    --ct-composer-text: var(--vscode-input-foreground, inherit);
    --ct-composer-muted: var(--vscode-input-placeholderForeground, #8a93a6);
  }
  /* Dark and high-contrast themes: warn, danger and OK lighter, so they keep
     contrast on a dark background. The blues are the theme's own (above). */
  body.vscode-dark, body.vscode-high-contrast {
    --ct-warn: #f5a524;
    --ct-danger: #f26d6d;
    --ct-ok: #4ec97a;
  }
  /* The hidden attribute must win. A class that sets display (like .pill's
     inline-flex) otherwise overrides it, which is how an EMPTY spec chip showed
     as a blank circle in the composer. Two rules below already patched this one
     element at a time. */
  [hidden] { display: none !important; }
  * { box-sizing: border-box; }
  body {
    font-family: "Segoe UI", "Helvetica Neue", sans-serif;
    color: var(--ct-ink);
    background: var(--ct-bg);
    margin: 0;
    /* VS Code gives every webview's body "padding: 0 20px" (its default
       styles); unset, it took 40px from a side bar a few hundred wide and
       stopped the header's rule short of both edges. The header, transcript
       and composer pad themselves. */
    padding: 0;
    display: flex;
    flex-direction: column;
    height: 100vh;
  }
  #appHeader {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 10px 14px;
    background: var(--ct-surface);
    border-bottom: 1px solid var(--ct-border);
  }
  #appHeader .brand {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 700;
    font-size: 15px;
    letter-spacing: 0.01em;
    color: var(--ct-ink);
  }
  #appHeader .brand-mark {
    width: 26px;
    height: 26px;
    border-radius: 8px;
    background: var(--ct-brand-gradient);
    color: var(--ct-on-accent);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 13px;
    /* Derived from the brand token rather than a fixed rose rgba(), which on a
       dark theme rendered as a glow around the mark instead of a shadow under
       it. */
    box-shadow: 0 4px 10px color-mix(in srgb, var(--ct-rose-deep) 28%, transparent); /* brand */
  }
  #appHeader .brand-logo {
    width: 44px;
    height: 44px;
    object-fit: contain;
    transform: scale(2.5);
    transform-origin: center;
  }
  #appHeader .header-actions { display: flex; gap: 4px; }
  .icon-btn {
    width: 32px;
    height: 32px;
    border: none;
    border-radius: 8px;
    background: transparent;
    color: var(--ct-muted);
    cursor: pointer;
    font-size: 16px;
    line-height: 1;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .icon-btn:hover { background: var(--ct-accent-soft); color: var(--ct-accent-strong); }
  #transcript { flex: 1; overflow-y: auto; padding: 14px 16px; }
  .first-run {
    font-size: 13px;
    color: var(--ct-muted);
    line-height: 1.55;
    max-width: 62ch;
    background: var(--ct-surface);
    border: 1px solid var(--ct-border);
    border-radius: var(--ct-radius);
    padding: 14px 16px;
  }
  .first-run p { margin: 0 0 8px; color: var(--ct-ink); }
  .first-run p:last-child { margin-bottom: 0; }
  /* A TRANSCRIPT. The avatar circle and the per-turn role caption are gone
     (see addBubble in media/main.js); what tells the two speakers apart is the
     shape of the block, which is how a diff or a mail thread does it and which
     survives skim-reading. */
  .msg {
    margin-bottom: 14px;
    min-width: 0;
  }
  /* A one-line, neutral note in the transcript (a model switch). Not a bubble:
     it is about the conversation, not part of it. */
  .msg-info {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 4px 0 12px;
    color: var(--ct-muted);
    font-size: 11.5px;
  }
  .msg-info::before, .msg-info::after { content: ''; flex: 1; border-top: 1px solid var(--ct-border); }
  .msg-info .info-dot { width: 6px; height: 6px; border-radius: 50%; background: var(--ct-accent); flex-shrink: 0; }
  /* THE ASSISTANT'S TURN IS THE PAGE, not a card on it. A card around every
     reply meant a border, a radius and a shadow drawn around the thing the user
     actually came to read, and two of them stacked looked like a form. The
     answer now sits flush, like body text. */
  .msg .card {
    min-width: 0;
    padding: 0;
  }
  /* THE USER'S TURN IS THE QUOTED ONE: tinted, inset, with a rule down the
     leading edge. It reads as "this is what you asked", which is exactly the
     job the 'Y' avatar and the "You" caption were doing between them, done by
     layout instead and without repeating a word on every turn. */
  .msg.user .card {
    background: var(--ct-user-bg);
    border-left: 2px solid color-mix(in srgb, var(--ct-accent) 55%, transparent);
    border-radius: 0 var(--ct-radius) var(--ct-radius) 0;
    padding: 9px 12px;
  }
  /* Errors keep a card AND a visible label: an error and a reply are both "not
     from you", so this is the one distinction layout alone should not carry. */
  .msg.error .card {
    background: color-mix(in srgb, var(--ct-danger) 9%, transparent);
    border-left: 2px solid var(--ct-danger);
    border-radius: 0 var(--ct-radius) var(--ct-radius) 0;
    padding: 9px 12px;
  }
  /* Only errors render a .role now (roleLabel returns '' for everyone else), so
     this styles a marker rather than a caption on every message. */
  .msg .role {
    display: block;
    font-size: 11px;
    font-weight: 600;
    color: var(--ct-danger);
    margin-bottom: 4px;
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .msg .body { white-space: pre-wrap; line-height: 1.5; font-size: 13.5px; }
  .msg .body .md-p { margin: 0 0 8px; white-space: pre-wrap; }
  /* Rendered markdown (renderMarkdown in media/main.js builds these nodes; it
     never sets innerHTML, so model output cannot inject markup). */
  .msg .body .md { white-space: normal; }
  .md > :first-child { margin-top: 0; }
  .md p { margin: 0 0 9px; white-space: pre-wrap; }
  .md h1, .md h2, .md h3, .md h4 { margin: 14px 0 6px; line-height: 1.3; color: var(--ct-ink); }
  .md h1 { font-size: 17px; }
  .md h2 { font-size: 15.5px; }
  .md h3 { font-size: 14.5px; }
  .md h4 { font-size: 13.5px; }
  .md h2, .md h3 { padding-bottom: 3px; border-bottom: 1px solid var(--ct-border); }
  .md ul, .md ol { margin: 4px 0 10px; padding-left: 22px; }
  .md li { margin: 2px 0; }
  .md li::marker { color: var(--ct-accent); }
  .md strong { font-weight: 650; }
  .md em { font-style: italic; }
  .md del { opacity: 0.7; }
  .md a { color: var(--ct-accent); text-decoration: none; border-bottom: 1px solid color-mix(in srgb, var(--ct-accent) 40%, transparent); }
  .md a:hover { border-bottom-color: var(--ct-accent); }
  .md code {
    font-family: var(--vscode-editor-font-family, monospace);
    font-size: 12.5px;
    padding: 1px 5px;
    border-radius: 5px;
    background: var(--ct-code-bg);
    border: 1px solid var(--ct-border);
  }
  .md blockquote {
    margin: 6px 0 10px;
    padding: 4px 10px;
    border-left: 3px solid var(--ct-accent);
    background: var(--ct-accent-soft);
    border-radius: 0 8px 8px 0;
  }
  .md hr { border: none; border-top: 1px solid var(--ct-border); margin: 12px 0; }
  .md .md-table-wrap { overflow-x: auto; margin: 6px 0 10px; }
  .md table { border-collapse: collapse; font-size: 12.5px; }
  .md th, .md td { border: 1px solid var(--ct-border); padding: 4px 8px; text-align: left; vertical-align: top; }
  .md th { background: var(--ct-accent-soft); font-weight: 600; }
  .msg .code-block {
    margin: 8px 0;
    border-radius: 10px;
    overflow: hidden;
    background: var(--ct-code-bg);
    color: var(--ct-code-fg);
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 12px;
  }
  .msg .code-block .code-lang {
    padding: 4px 10px;
    font-size: 10px;
    color: var(--ct-muted);
    background: color-mix(in srgb, var(--ct-ink) 6%, var(--ct-code-bg));
    border-bottom: 1px solid var(--ct-border);
  }
  .msg .code-block .code-row {
    display: flex;
    line-height: 1.45;
  }
  .msg .code-block .ln {
    width: 36px;
    flex-shrink: 0;
    text-align: right;
    padding: 0 8px;
    /* WAS #c4a4ad ON #fffafb, both absolute -- a near-white strip down the
       left of every code block, on every theme. On a dark theme it was the
       brightest thing in the panel. Derived from the code block's own
       background instead, so the gutter is always a shade of whatever the
       block is. */
    color: var(--ct-muted);
    background: color-mix(in srgb, var(--ct-ink) 6%, var(--ct-code-bg));
    border-right: 1px solid var(--ct-border);
    user-select: none;
  }
  .msg .code-block .lc {
    flex: 1;
    padding-right: 10px;
    white-space: pre;
    overflow-x: auto;
  }
  /* Copy and "Used 3 passages ..." are the panel's, not the answer's: a
     selection across two answers copied them between the two. */
  .msg-footer {
    user-select: none;
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 10px;
    padding-top: 8px;
    border-top: 1px solid var(--ct-border);
    font-size: 12px;
    color: var(--ct-muted);
  }
  .msg-footer button {
    background: transparent;
    border: 1px solid var(--ct-border);
    border-radius: 8px;
    color: var(--ct-muted);
    padding: 3px 8px;
    cursor: pointer;
    font-size: 12px;
  }
  .msg-footer button:hover { border-color: var(--ct-accent); color: var(--ct-accent-strong); }
  .turn.reasoning {
    opacity: 0.7;
    font-style: italic;
    font-size: 12px;
    margin: 0 0 8px 38px;
    padding: 8px 12px;
    background: var(--ct-accent-soft);
    border-radius: 10px;
    color: var(--ct-muted);
  }
  .turn.reasoning .role { color: var(--ct-muted); display: block; margin-bottom: 2px; font-style: normal; font-size: 11px; }
  .turn.incomplete-notice {
    /* --ct-warn, not #b8860b: the token has a dark-theme override (#f5a524)
       and the literal did not, so this was dark goldenrod on near-black. */
    color: var(--ct-warn);
    font-size: 12px;
    font-style: italic;
    margin: 4px 0 12px 38px;
  }
  /* A reopened answer's notes (main.js splitTurnNotes), inside its card. */
  .card .turn.incomplete-notice { margin: 6px 0 0; }
  .turn-tools-used { font-size: 11px; color: var(--ct-muted); margin-top: 6px; }
  .turn.error-inline {
    color: var(--ct-danger);
    margin-bottom: 14px;
    white-space: pre-wrap;
  }
  #historyNotice {
    font-size: 11px;
    padding: 0 12px 6px;
    color: var(--ct-warn);
  }
  #historyNotice:empty { padding: 0; }
  #grounding { font-size: 11px; color: var(--ct-muted); padding: 0 12px 6px; min-height: 14px; }
  #redactions, #degraded {
    font-size: 11px;
    padding: 0 12px 6px;
    /* Same bypass as .turn.incomplete-notice above. A degradation notice the
       user cannot read is a degradation notice that does not exist. */
    color: var(--ct-warn);
  }
  #redactions:empty, #degraded:empty { padding: 0; }
  #degraded .item { display: block; }
  #provider { font-size: 11px; color: var(--ct-muted); padding: 0 12px 6px; }
  #provider:empty { padding: 0; }
  #composer {
    padding: 12px 14px 14px;
    background: transparent;
    border-top: none;
    position: relative;
  }
  #composerShell {
    position: relative;
    background: var(--ct-composer-bg);
    border: 1px solid var(--ct-composer-border);
    border-radius: 18px;
    box-shadow:
      0 1px 2px color-mix(in srgb, var(--ct-accent) 8%, transparent),
      0 8px 24px color-mix(in srgb, var(--ct-accent) 12%, transparent);
    overflow: hidden;
    transition: border-color 180ms ease, box-shadow 220ms ease;
  }
  #composerShell.focused {
    border-color: var(--ct-accent);
    box-shadow:
      0 0 0 3px color-mix(in srgb, var(--ct-accent) 18%, transparent),
      0 10px 28px color-mix(in srgb, var(--ct-accent) 20%, transparent);
  }
  #composerShell.sending {
    animation: composerPulse 900ms ease;
  }
  @keyframes composerPulse {
    0% { box-shadow: 0 0 0 2px color-mix(in srgb, var(--ct-accent) 15%, transparent); }
    45% { box-shadow: 0 0 0 4px color-mix(in srgb, var(--ct-accent) 28%, transparent), 0 8px 28px color-mix(in srgb, var(--ct-accent) 25%, transparent); }
    100% { box-shadow: 0 1px 2px color-mix(in srgb, var(--ct-accent) 8%, transparent), 0 8px 24px color-mix(in srgb, var(--ct-accent) 12%, transparent); }
  }
  #slashMenu {
    display: none;
    position: absolute;
    bottom: calc(100% + 8px);
    left: 0;
    right: 0;
    max-height: 220px;
    overflow-y: auto;
    background: var(--ct-popover-bg);
    color: var(--ct-ink);
    border: 1px solid var(--ct-border);
    border-radius: 14px;
    box-shadow: var(--ct-shadow);
    z-index: 8;
  }
  #slashMenu.visible { display: block; }
  #slashMenu button {
    display: flex;
    width: 100%;
    text-align: left;
    background: transparent;
    color: inherit;
    border: 0;
    padding: 9px 12px;
    font: inherit;
    cursor: pointer;
    gap: 8px;
    align-items: baseline;
  }
  #slashMenu button:hover, #slashMenu button.active {
    background: var(--ct-accent-soft);
  }
  #slashMenu .slash-name {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    color: var(--ct-accent-strong);
  }
  #slashMenu .slash-summary { color: var(--ct-muted); font-size: 12px; }

  .composer-top {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 14px 14px 8px;
  }
  #promptInput {
    flex: 1;
    min-height: 52px;
    max-height: 160px;
    resize: none;
    background: transparent;
    color: var(--ct-composer-text);
    border: none;
    border-radius: 0;
    padding: 4px 0;
    font-family: inherit;
    font-size: 14px;
    line-height: 1.45;
    box-shadow: none;
  }
  #promptInput::placeholder { color: var(--ct-composer-muted); }
  #promptInput:focus {
    outline: none;
    border: none;
    box-shadow: none;
  }

  #sendBtn {
    width: 36px;
    height: 36px;
    margin-top: 2px;
    border-radius: 11px;
    background: var(--ct-accent-solid);
    color: var(--ct-on-accent);
    border: none;
    cursor: pointer;
    font-size: 16px;
    font-weight: 600;
    flex-shrink: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 4px 12px color-mix(in srgb, var(--ct-accent) 40%, transparent);
    transition: transform 120ms ease, background 120ms ease, box-shadow 160ms ease;
  }
  #sendBtn:hover:not(:disabled) {
    background: var(--ct-accent-solid-hover);
    box-shadow: 0 6px 16px color-mix(in srgb, var(--ct-accent-strong) 45%, transparent);
    transform: translateY(-1px);
  }
  #sendBtn:disabled { opacity: 0.4; cursor: default; box-shadow: none; transform: none; }
  /* STOP. The same button, mid-turn: a square rather than the paper plane, in
     the danger colour, because its effect is to end something rather than to
     start one. It must NOT look disabled -- the previous composer greyed
     everything out for the duration of the answer, which is the state this
     replaced. A smaller glyph than the plane so the square does not read as
     heavier than the control it shares a box with. */
  #sendBtn.stop {
    background: var(--ct-danger);
    font-size: 12px;
    box-shadow: 0 4px 12px color-mix(in srgb, var(--ct-danger) 35%, transparent);
  }
  #sendBtn.stop:hover:not(:disabled) {
    background: color-mix(in srgb, var(--ct-danger) 85%, var(--ct-ink));
    box-shadow: 0 6px 16px color-mix(in srgb, var(--ct-danger) 45%, transparent);
  }

  .composer-bottom {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 6px 12px 12px;
  }
  .composer-left, .composer-right {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .composer-right { margin-left: auto; gap: 6px; }

  .pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 10px;
    border-radius: 999px;
    border: 1px solid var(--ct-control-border);
    background: var(--ct-control-bg);
    color: var(--ct-ink);
    font: inherit;
    font-size: 12px;
    cursor: pointer;
    white-space: nowrap;
    max-width: 170px;
  }
  .pill:focus-visible, .composer-icon:focus-visible, #sendBtn:focus-visible {
    outline: 2px solid var(--ct-accent);
    outline-offset: 2px;
  }
  #modelChipLabel { overflow: hidden; text-overflow: ellipsis; }
  .pill:hover {
    border-color: var(--ct-accent);
    background: var(--ct-accent-soft);
    color: var(--ct-accent-strong);
  }
  .pill .chev { opacity: 0.5; font-size: 10px; }
  .pill .bolt { color: inherit; display: flex; align-items: center; justify-content: center; margin-right: 2px; }
  .mode-svg { display: block; }
  #autoApplyToggle.on .bolt { color: var(--ct-warn); }
  #autoApplyToggle.off .bolt { color: inherit; }

  #modelChip, #autoApplyToggle {
    /* pills */
  }
  #modelChip {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  #autoApplyToggle.mode-btn,
  #autoApplyToggle.pill {
    display: inline-flex;
    font-weight: 500;
  }
  #autoApplyToggle.off {
    background: var(--ct-control-bg);
    color: var(--ct-ink);
    border-color: var(--ct-border);
  }
  #autoApplyToggle.on {
    background: var(--ct-accent-soft);
    color: var(--ct-accent-strong);
    border-color: var(--ct-accent);
  }

  /* Effort: one labelled pill that says what it is set to. It used to be five
     unlabelled dots that changed nothing -- the value was never sent. */
  .effort-pill { gap: 6px; }
  .effort-pill .effort-bars { display: block; flex-shrink: 0; }
  .effort-pill .effort-bars rect { fill: color-mix(in srgb, var(--ct-ink) 28%, transparent); transition: fill 140ms ease; }
  .effort-pill[data-level="1"] .effort-bars .b1,
  .effort-pill[data-level="2"] .effort-bars .b1, .effort-pill[data-level="2"] .effort-bars .b2,
  .effort-pill[data-level="3"] .effort-bars rect { fill: var(--ct-accent); }
  .effort-pill .effort-name { color: var(--ct-muted); }
  .effort-pill .effort-value { font-weight: 600; }
  /* NOT SUPPORTED BY THIS MODEL. The provider rejects reasoning_effort for the
     model now selected, so the picker's three settings produce one behaviour.
     Styled inert rather than removed: the value is still remembered and still
     sent, and becomes live again the moment the user picks a model that takes
     it. The strikethrough is what distinguishes "has no effect here" from
     "is currently set to Low" -- opacity alone reads as merely unfocused.
     Bars go flat grey so the filled-bar level indicator cannot imply an
     effort is in force. */
  .effort-pill.unsupported { opacity: 0.55; }
  .effort-pill.unsupported .effort-value { text-decoration: line-through; font-weight: 500; }
  .effort-pill.unsupported .effort-bars rect { fill: color-mix(in srgb, var(--ct-ink) 20%, transparent) !important; }
  .effort-pill:not([data-level="0"]) { border-color: color-mix(in srgb, var(--ct-accent) 55%, transparent); }
  .effort-pill:not([data-level="0"]) .effort-value { color: var(--ct-accent-strong); }

  .composer-icon {
    width: 30px;
    height: 30px;
    border-radius: 8px;
    border: none;
    background: transparent;
    color: var(--ct-muted);
    cursor: pointer;
    font: inherit;
    font-size: 15px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .composer-icon:hover { background: var(--ct-accent-soft); color: var(--ct-accent-strong); }
  .composer-icon:disabled { opacity: 0.35; cursor: default; }

  .attach-list {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    padding: 0 12px 12px;
  }
  .attach-list[hidden] { display: none !important; }
  .attach-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    padding: 4px 8px 4px 10px;
    border-radius: 999px;
    border: 1px solid var(--ct-border);
    background: var(--ct-control-bg);
    color: var(--ct-ink);
    font-size: 11px;
  }
  .attach-chip .attach-name {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    max-width: 180px;
  }
  .attach-chip .attach-remove {
    width: 18px;
    height: 18px;
    border: none;
    border-radius: 50%;
    background: var(--ct-accent-soft);
    color: var(--ct-accent-strong);
    cursor: pointer;
    font-size: 12px;
    line-height: 1;
    padding: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .attach-chip .attach-remove:hover { background: var(--ct-accent); color: var(--ct-on-accent); }

  /* Context usage: a ring that reads on any theme, plus the number. At 4% the
     old pale ring on a pale track was not visible at all. */
  .context-btn {
    position: relative;
    width: auto;
    gap: 4px;
    padding: 0 6px;
    color: var(--ct-muted);
    font-size: 11px;
    font-variant-numeric: tabular-nums;
  }
  .context-ring { width: 18px; height: 18px; display: block; }
  .context-ring-track { stroke: color-mix(in srgb, var(--ct-ink) 22%, transparent); }
  .context-ring-fill { stroke: var(--ct-accent); transition: stroke-dashoffset 200ms ease; }
  .context-btn.warn .context-ring-fill { stroke: var(--ct-warn); }
  .context-btn.warn .context-pct { color: var(--ct-warn); }
  .context-btn.hot .context-ring-fill { stroke: var(--ct-danger); }
  .context-btn.hot .context-pct { color: var(--ct-danger); font-weight: 600; }

  .context-popup {
    position: absolute;
    right: 12px;
    bottom: calc(100% + 10px);
    width: min(340px, calc(100% - 24px));
    background: var(--ct-popover-bg);
    border: 1px solid var(--ct-border);
    border-radius: 16px;
    box-shadow: var(--ct-shadow);
    padding: 14px;
    z-index: 20;
    color: var(--ct-ink);
  }
  .context-popup[hidden] { display: none !important; }
  .context-popup-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 6px;
  }
  .context-popup-title {
    font-weight: 700;
    font-size: 14px;
  }
  .context-popup-close {
    width: 26px;
    height: 26px;
    border: none;
    border-radius: 8px;
    background: transparent;
    color: var(--ct-muted);
    cursor: pointer;
    font-size: 14px;
  }
  .context-popup-close:hover { background: var(--ct-accent-soft); color: var(--ct-accent-strong); }
  .context-popup-summary {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 12px;
    color: var(--ct-muted);
    margin-bottom: 10px;
  }
  .context-popup-summary #contextPct {
    color: var(--ct-ink);
    font-weight: 650;
  }
  .context-bar {
    display: flex;
    height: 8px;
    border-radius: 999px;
    overflow: hidden;
    /* The UNUSED part of the context bar. #f3e8ea is a light pink that stayed
       light on every theme, so on a dark one the bar read as mostly full when
       it was mostly empty -- the meter inverted its own meaning. */
    background: color-mix(in srgb, var(--ct-ink) 10%, transparent);
    margin-bottom: 12px;
  }
  /* The unused remainder of the context window. Transparent against the bar's
     own track, so it reads as absence rather than as another series. */
  .context-bar .seg.free { background: transparent; }
  .context-bar .seg {
    height: 100%;
    min-width: 0;
  }
  .context-rows {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .context-row {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 12.5px;
  }
  .context-row .swatch {
    width: 10px;
    height: 10px;
    border-radius: 3px;
    flex-shrink: 0;
  }
  .context-row .label { flex: 1; color: var(--ct-ink); }
  .context-row .count {
    color: var(--ct-muted);
    font-variant-numeric: tabular-nums;
  }
  .context-note {
    margin-top: 12px;
    font-size: 11px;
    color: var(--ct-muted);
    line-height: 1.4;
  }

  .modes-popup {
    position: absolute;
    right: 12px;
    bottom: calc(100% + 10px);
    width: min(340px, calc(100% - 24px));
    background: var(--ct-popover-bg);
    border: 1px solid var(--ct-border);
    border-radius: 16px;
    box-shadow: var(--ct-shadow);
    padding: 8px;
    z-index: 20;
    color: var(--ct-ink);
  }
  .modes-popup[hidden] { display: none !important; }
  /* CONNECT POPUP (media/connect.js): above the composer, full width. */
  .connect-popup {
    position: absolute;
    left: 14px;
    right: 14px;
    bottom: calc(100% + 8px);
    max-height: min(440px, 70vh);
    display: flex;
    flex-direction: column;
    background: var(--ct-popover-bg);
    border: 1px solid var(--ct-border);
    border-radius: 16px;
    box-shadow: var(--ct-shadow);
    z-index: 25;
    color: var(--ct-ink);
    overflow: hidden;
  }
  /* THE MCP POP-UP (media/mcpPopup.js): the connect pop-up's look, fixed over
     the chat and its pages rather than over the composer. ABOVE THE /mcp
     DIALOG (z-index 70), which opens it from "Set key…" and "Edit…": at 60 it
     opened underneath, the dialog covered its fields, and a click on the part
     of the key field that showed hit the dialog's backdrop -- which closed the
     dialog and put the caret in the composer, so the key typed next went into
     the chat (UI audit, 2026-11-08). */
  .mcp-popup { position: fixed; left: 12px; right: 12px; top: 56px; bottom: auto; max-height: calc(100vh - 80px); z-index: 80; overflow-y: auto; }
  .mcp-pop-tabs { display: flex; gap: 4px; background: var(--ct-control-bg); border-radius: 10px; padding: 3px; }
  .mcp-pop-tab { flex: 1; border: 0; border-radius: 8px; padding: 5px 8px; background: transparent; color: var(--ct-muted); font: inherit; font-size: 12.5px; cursor: pointer; }
  .mcp-pop-tab[aria-selected="true"] { background: var(--ct-surface); color: var(--ct-ink); }
  .mcp-pop-pane { display: flex; flex-direction: column; gap: 8px; }
  .mcp-pop-pane[hidden] { display: none !important; }
  .mcp-pop-env { display: flex; flex-direction: column; gap: 6px; }
  .mcp-pop-envrow { display: flex; gap: 6px; align-items: center; }
  .mcp-pop-envrow .connect-input { flex: 1; min-width: 0; }
  .mcp-pop-addvar { align-self: flex-start; padding: 3px 10px; }
  .mcp-pop-json { resize: vertical; min-height: 110px; }
  .connect-input.mono { font-family: var(--vscode-editor-font-family, monospace); font-size: 12px; }
  .mcp-pop-warning { white-space: pre-wrap; font-size: 12px; max-height: 220px; overflow-y: auto; padding: 8px 10px; border-radius: 10px; background: var(--ct-control-bg); }
  .connect-popup[hidden], .connect-body[hidden], .connect-icon[hidden], .connect-notice[hidden], .connect-btn[hidden],
  .connect-loading[hidden], .connect-input[hidden], .connect-list[hidden] { display: none !important; }
  .connect-head { display: flex; align-items: center; gap: 8px; padding: 12px 12px 8px; }
  .connect-titles { flex: 1; min-width: 0; }
  .connect-step { font-size: 10.5px; text-transform: uppercase; letter-spacing: 0.06em; color: var(--ct-muted); }
  .connect-title { font-weight: 600; font-size: 13.5px; margin-top: 2px; }
  .connect-icon {
    width: 26px; height: 26px; border: none; border-radius: 7px; background: transparent;
    color: var(--ct-muted); cursor: pointer; font-size: 15px; display: inline-flex; align-items: center; justify-content: center;
  }
  .connect-icon:hover { background: var(--ct-accent-soft); color: var(--ct-accent-strong); }
  .connect-body { display: flex; flex-direction: column; gap: 8px; padding: 0 12px 12px; min-height: 0; }
  .connect-input {
    width: 100%;
    box-sizing: border-box;
    background: var(--ct-control-bg);
    color: var(--ct-ink);
    border: 1px solid var(--ct-control-border);
    border-radius: 9px;
    padding: 8px 10px;
    font: inherit;
    font-size: 13px;
  }
  .connect-input:focus { outline: 2px solid var(--ct-accent); outline-offset: -1px; border-color: transparent; }
  .connect-list { overflow-y: auto; max-height: min(300px, 50vh); display: flex; flex-direction: column; gap: 2px; }
  .connect-item {
    display: flex; align-items: center; gap: 8px; width: 100%; padding: 8px 10px; border: none; border-radius: 9px;
    background: transparent; color: var(--ct-ink); font: inherit; font-size: 13px; text-align: left; cursor: pointer;
  }
  .connect-item:hover, .connect-item:focus-visible { background: var(--ct-accent-soft); outline: none; }
  .connect-name { flex: 1; min-width: 0; }
  .connect-hint { font-family: var(--vscode-editor-font-family, monospace); font-size: 11px; color: var(--ct-muted); flex-shrink: 0; }
  .connect-empty { padding: 10px; color: var(--ct-muted); font-size: 12px; }
  .connect-label { font-size: 12.5px; }
  .connect-note { font-size: 11.5px; color: var(--ct-muted); }
  .connect-notice {
    font-size: 12px; white-space: pre-wrap; color: var(--ct-danger); padding: 8px 10px; border-radius: 9px; margin: 0 12px 8px;
    background: color-mix(in srgb, var(--ct-danger) 10%, transparent);
  }
  .connect-item.current .connect-name { font-weight: 600; }
  .connect-item.quiet { opacity: 0.55; }
  .connect-dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ct-ok); flex-shrink: 0; }
  .connect-cur { font-size: 11px; color: var(--ct-ok); flex-shrink: 0; }
  .connect-help { font-size: 11px; color: var(--ct-muted); font-style: italic; }
  .connect-loading { font-size: 12.5px; color: var(--ct-muted); padding: 10px 2px; }
  .connect-actions { display: flex; justify-content: flex-end; gap: 8px; margin-top: 2px; }
  .connect-btn { border-radius: 9px; padding: 6px 14px; font: inherit; font-size: 12.5px; cursor: pointer; border: 1px solid var(--ct-control-border); }
  .connect-btn.ghost { background: transparent; color: var(--ct-ink); }
  .connect-btn.primary { background: var(--ct-accent-solid); color: var(--ct-on-accent); border-color: var(--vscode-button-border, transparent); }
  .connect-btn.primary:hover { background: var(--ct-accent-solid-hover); }
  .connect-btn:disabled { opacity: 0.6; cursor: default; }
  /* HISTORY PANEL (Claude Code style): under the header, a search box and the
     chats -- bookmarks first, then newest. */
  #appHeader { position: relative; }
  .history-popup {
    position: absolute;
    top: calc(100% + 4px);
    right: 12px;
    width: min(440px, calc(100% - 24px));
    max-height: min(480px, 70vh);
    display: flex;
    flex-direction: column;
    background: var(--ct-popover-bg);
    border: 1px solid var(--ct-border);
    border-radius: 14px;
    box-shadow: var(--ct-shadow);
    z-index: 30;
    overflow: hidden;
  }
  .history-head { padding: 10px; border-bottom: 1px solid var(--ct-border); }
  #searchInput {
    width: 100%;
    background: var(--ct-control-bg);
    color: var(--ct-ink);
    border: 1px solid var(--ct-control-border);
    border-radius: 9px;
    padding: 8px 10px;
    font: inherit;
    font-size: 13px;
  }
  #searchInput:focus { outline: 2px solid var(--ct-accent); outline-offset: -1px; border-color: transparent; }
  .history-list { overflow-y: auto; padding: 6px; }
  .history-section {
    font-size: 10.5px;
    text-transform: uppercase;
    letter-spacing: 0.06em;
    color: var(--ct-muted);
    padding: 8px 8px 4px;
  }
  .history-row {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    padding: 8px;
    border: none;
    border-radius: 9px;
    background: transparent;
    color: var(--ct-ink);
    font: inherit;
    text-align: left;
    cursor: pointer;
  }
  .history-row:hover, .history-row:focus-visible { background: var(--ct-accent-soft); outline: none; }
  .history-row.current { box-shadow: inset 2px 0 0 var(--ct-accent); }
  .history-row .h-main { flex: 1; min-width: 0; }
  .history-row .h-title { display: block; font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .history-row .h-meta { display: block; font-size: 11px; color: var(--ct-muted); margin-top: 2px; }
  .history-row .h-age { font-size: 11px; color: var(--ct-muted); flex-shrink: 0; font-variant-numeric: tabular-nums; }
  .history-row .h-act {
    width: 26px; height: 26px; border: none; border-radius: 7px; background: transparent;
    color: var(--ct-muted); cursor: pointer; font-size: 14px; flex-shrink: 0; opacity: 0; display: inline-flex;
    align-items: center; justify-content: center;
  }
  .history-row:hover .h-act, .history-row:focus-within .h-act, .history-row .h-act.on { opacity: 1; }
  .history-row .h-act:hover { background: var(--ct-accent-soft); color: var(--ct-accent-strong); }
  .history-row .h-act.on { color: var(--ct-accent); }
  .history-row .h-del:hover { color: var(--ct-danger); }
  .history-empty { padding: 18px 10px; color: var(--ct-muted); font-size: 12.5px; text-align: center; }
  #bookmarkBtn[aria-pressed="true"] { color: var(--ct-accent); }

  /* NOTICES: collapsed, the strips are visually hidden but still announced
     (the sr-only technique, not display:none, which would silence them). */
  .notices.collapsed > div {
    position: absolute !important;
    width: 1px; height: 1px; margin: -1px; padding: 0; border: 0;
    overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap;
  }
  .notices-chip { gap: 4px; color: var(--ct-warn); border-color: color-mix(in srgb, var(--ct-warn) 45%, transparent); }
  .notices-chip[aria-expanded="true"] { background: color-mix(in srgb, var(--ct-warn) 12%, transparent); }

  /* The model dropdown reuses the mode menu's look, anchored under the chip on
     the left, and scrolls when a provider lists many models. */
  .model-popup { left: 12px; right: auto; max-height: min(360px, 60vh); overflow-y: auto; }
  .model-popup .mode-item[aria-disabled="true"] { opacity: 0.5; cursor: not-allowed; }
  .mode-item:focus-visible { outline: 2px solid var(--ct-accent); outline-offset: -2px; }
  .model-popup .model-tag {
    font-size: 10px;
    padding: 1px 6px;
    margin-left: 6px;
    border-radius: 999px;
    background: var(--ct-accent-soft);
    color: var(--ct-accent-strong);
    vertical-align: 1px;
  }
  .model-popup .model-empty { padding: 10px; color: var(--ct-muted); font-size: 12px; }
  .modes-popup-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 12px;
    margin-bottom: 4px;
  }
  .modes-popup-title {
    font-weight: 600;
    font-size: 11px;
    color: var(--ct-muted);
    text-transform: uppercase;
    letter-spacing: 0.04em;
  }
  .modes-list {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .mode-item {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    width: 100%;
    text-align: left;
    background: transparent;
    border: none;
    padding: 10px 12px;
    border-radius: 10px;
    cursor: pointer;
    color: inherit;
  }
  /* Hover derived from the ink, not a fixed near-white (#f9f5f6) that flashed
     the row almost white on a dark theme. */
  .mode-item:hover { background: color-mix(in srgb, var(--ct-ink) 8%, transparent); }
  .mode-item[aria-selected="true"] { background: var(--ct-accent-soft); }
  .mode-icon {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    margin-top: 1px;
    flex-shrink: 0;
  }
  .mode-text { flex: 1; min-width: 0; }
  .mode-name {
    font-weight: 600;
    font-size: 13px;
    margin-bottom: 2px;
    color: var(--ct-ink);
  }
  .mode-desc {
    font-size: 11px;
    color: var(--ct-muted);
    line-height: 1.35;
  }
  .mode-item[aria-selected="true"] .mode-name { color: var(--ct-accent-strong); }
  .mode-check {
    font-size: 14px;
    color: var(--ct-accent-strong);
    opacity: 0;
    font-weight: bold;
    margin-top: 1px;
  }
  .mode-item[aria-selected="true"] .mode-check { opacity: 1; }

  .composer-mic, .composer-divider { display: none; }

  #toolbar { display: none; }
  .chip { display: none; }


  /* A BUTTON IS THE THEME'S SECONDARY BUTTON unless it says otherwise (UI
     audit, step 3). Every button was the filled accent by default, which is
     how an approval came to show No, Yes, Yes for this task and Stop the task
     as four identical blue buttons. One per view is .primary -- Allow, Apply,
     Connect a model -- and a .link is a link. */
  button {
    background: var(--vscode-button-secondaryBackground, var(--ct-control-bg));
    color: var(--vscode-button-secondaryForeground, var(--ct-ink));
    border: 1px solid var(--vscode-button-border, transparent);
    padding: 5px 12px;
    border-radius: 6px;
    cursor: pointer;
  }
  /* :where() keeps these at zero specificity, so every styled button's own
     :hover and :focus-visible still win. */
  :where(button:hover:not(:disabled)) { background: var(--vscode-button-secondaryHoverBackground, var(--ct-accent-soft)); }
  button.primary { background: var(--ct-accent-solid); color: var(--ct-on-accent); }
  button.primary:hover:not(:disabled) { background: var(--ct-accent-solid-hover); }
  button.link { background: transparent; border-color: transparent; color: var(--ct-accent-strong); padding: 5px 4px; }
  button.link:hover:not(:disabled) { background: transparent; text-decoration: underline; }
  :where(button:focus-visible) { outline: 1px solid var(--ct-accent); outline-offset: 2px; }
  button:disabled { opacity: 0.5; cursor: default; }
  .edit-proposal {
    margin: 4px 0 14px 38px;
    padding: 10px 12px;
    border: 1px solid var(--ct-border);
    border-radius: var(--ct-radius);
    background: var(--ct-surface);
    font-size: 12px;
  }
  .edit-proposal .edit-index { font-size: 11px; color: var(--ct-muted); margin-bottom: 2px; }
  .edit-proposal .file-path { font-weight: 600; margin-bottom: 6px; }
  .edit-proposal pre {
    margin: 0 0 8px;
    white-space: pre-wrap;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  }
  .edit-proposal .view-diff-btn {
    display: inline-block;
    margin: 4px 0 10px;
    background: transparent;
    color: var(--ct-ink);
    border: 1px solid var(--ct-border);
    border-radius: 6px;
    padding: 6px 10px;
    font-size: 11px;
  }
  .edit-proposal .view-diff-btn:hover { background: var(--ct-accent-soft); border-color: var(--ct-accent); }
  .edit-proposal .actions { display: flex; gap: 6px; }
  .edit-proposal .result { margin-top: 6px; font-style: italic; }
  .edit-proposal .result.ok { color: var(--ct-ok); }
  .edit-proposal .result.refused { color: var(--ct-danger); }
  .edit-proposal .result.auto-pending { opacity: 0.65; }
  /* What the gates learned, under what they decided. Muted deliberately: a
     Tier B delimiter advisory qualifies an edit that APPLIED, and styling it
     like the refusal above would read as a failure. */
  .edit-proposal .result-notes {
    margin-top: 4px;
    font-size: 0.9em;
    opacity: 0.75;
  }
  /* Blocks the parser could not read. These have no proposal bubble to live
     in -- the case that matters most is when there are no proposals at all. */
  .edit-rejections {
    margin: 4px 0 14px 38px;
    padding: 10px 12px;
    border-left: 3px solid var(--ct-danger);
    background: color-mix(in srgb, var(--ct-danger) 9%, transparent);
    border-radius: 4px;
    font-size: 0.92em;
  }
  .edit-rejections-heading { font-weight: 600; margin-bottom: 4px; }
  /* The spec workflow's reports: plain text, line breaks kept. */
  .spec-notice {
    margin: 4px 0 14px 38px;
    padding: 10px 12px;
    border-left: 3px solid var(--vscode-focusBorder, #3794ff);
    background: var(--vscode-textBlockQuote-background, rgba(127, 127, 127, 0.08));
    border-radius: 4px;
    font-size: 0.92em;
    white-space: pre-wrap;
  }
  .spec-chip { cursor: default; opacity: 0.9; }
  .edit-rejection { opacity: 0.85; font-family: var(--vscode-editor-font-family, monospace); }
  .tool-approval {
    margin: 4px 0 14px 38px;
    padding: 12px;
    /* WAS #d4a017: a dim brown ring on a dark theme, around the one dialog in
       the product that must never be skimmed past. --ct-warn lightens to
       #f5a524 on dark themes. */
    border: 2px solid var(--ct-warn);
    border-radius: var(--ct-radius);
    background: var(--ct-surface);
    font-size: 12px;
  }
  .tool-approval .approval-heading { font-weight: 600; margin-bottom: 6px; }
  .tool-approval .approval-args-label { font-size: 11px; color: var(--ct-muted); }
  .tool-approval .approval-args {
    margin: 2px 0 8px;
    padding: 6px 8px;
    white-space: pre-wrap;
    word-break: break-all;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    background: var(--ct-bg);
    border-radius: 8px;
  }
  .tool-approval .approval-lane { margin-bottom: 8px; }
  .tool-approval .approval-lane.unconfined {
    /* "This server is unconfined" is the sentence the whole approval exists to
       deliver; it has to be readable on a dark theme too. */
    color: var(--ct-danger);
    font-weight: 600;
  }
  .tool-approval .approval-lane.confined { color: var(--ct-muted); }
  .tool-approval .approval-actions { display: flex; gap: 6px; flex-wrap: wrap; }
  .tool-approval .approval-btn:focus-visible {
    outline: 2px solid var(--ct-accent);
    outline-offset: 1px;
  }
  /* THE WORK BLOCK: a turn's tool calls, folded to one line (main.js
     showToolActivity). Muted like the narration it replaced, so the answer
     stays the loudest thing on screen; a failure is the one thing in it that
     takes a colour. */
  .work {
    margin: 4px 0 6px 38px;
    font-size: 11.5px;
    color: var(--ct-muted);
    min-width: 0;
  }
  .work-summary {
    cursor: pointer;
    list-style: none;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 2px 8px 2px 6px;
    border-radius: 999px;
    border: 1px solid var(--ct-border);
    max-width: 100%;
  }
  .work-summary::-webkit-details-marker { display: none; }
  .work-summary::before {
    content: '\\25B8';
    display: inline-block;
    transition: transform 0.12s ease;
  }
  .work[open] > .work-summary::before { transform: rotate(90deg); }
  .work-summary:hover { color: var(--ct-ink); }
  .work-summary:focus-visible { outline: 2px solid var(--ct-accent); outline-offset: 1px; }
  .work.running .work-label { font-style: italic; }
  .work.has-failure .work-summary { border-color: color-mix(in srgb, var(--ct-danger) 45%, transparent); }
  .work-rows {
    list-style: none;
    margin: 4px 0 0;
    padding: 0 0 0 10px;
    border-left: 1px solid var(--ct-border);
  }
  .work-row {
    display: flex;
    gap: 6px;
    align-items: baseline;
    padding: 1px 0;
    min-width: 0;
  }
  .work-glyph { flex: none; width: 1em; text-align: center; }
  .work-name { flex: none; color: var(--ct-ink); }
  .work-why { min-width: 0; overflow-wrap: anywhere; }
  .work-row[data-state="ok"] .work-glyph { color: var(--ct-ok); }
  .work-row[data-state="fail"] .work-glyph,
  .work-row[data-state="fail"] .work-why { color: var(--ct-danger); }
  .work-row[data-state="denied"] .work-glyph { color: var(--ct-warn); }
  .work-row[data-state="run"] .work-name { font-style: italic; color: var(--ct-muted); }
  @media (prefers-reduced-motion: reduce) {
    .work-summary::before { transition: none; }
  }
  /* The one next step under a failed or cut-off turn (main.js addErrorActions,
     showIncomplete). A quiet outlined button: it is an offer, not an alarm. */
  .turn-actions { display: flex; gap: 6px; flex-wrap: wrap; margin-top: 8px; }
  .turn-action {
    font: inherit;
    font-size: 12px;
    font-style: normal;
    padding: 2px 10px;
    border-radius: 999px;
    border: 1px solid var(--ct-border);
    background: transparent;
    color: var(--ct-accent);
    cursor: pointer;
  }
  .turn-action:hover { background: var(--ct-accent-soft); }
  .turn-action:focus-visible { outline: 2px solid var(--ct-accent); outline-offset: 1px; }
  .approval-record {
    margin: 2px 0 8px 38px;
    font-size: 11px;
    color: var(--ct-muted);
  }
  .edit-summary {
    margin: 4px 0 14px 38px;
    padding: 10px 12px;
    border: 1px solid var(--ct-border);
    border-radius: var(--ct-radius);
    background: var(--ct-surface);
    font-size: 12px;
  }
  .edit-summary .summary-line { font-weight: 600; margin-bottom: 4px; }
  .edit-summary .summary-refusal { color: var(--ct-danger); margin-bottom: 2px; }
  .edit-summary .summary-backup { color: var(--ct-muted); font-style: italic; margin-top: 4px; overflow-wrap: anywhere; }
  .edit-summary .undo-btn { margin-top: 6px; }
  .edit-summary .summary-undo-result { margin-top: 6px; font-style: italic; }
  .sr-only {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }`;
}

// chatPanelBodyMarkup is the panel's static body markup, extracted from getHtml
// so it can be asserted directly. getHtml needs a live webview (for cspSource
// and asWebviewUri) and a fresh nonce, neither of which a test can supply, and
// VS Code exposes no webview DOM to the test host -- so without this the
// accessibility structure below would be unassertable and free to rot.
//
// See accessibility.test.ts, which pins the roles and labels this returns.
export function chatPanelBodyMarkup(logoUri: string = ''): string {
  return `  <!-- ACCESSIBILITY. The webview had no aria-*, role= or tabindex anywhere: a
       screen-reader user could not follow a streaming answer (nothing announced
       it), could not read the Auto-apply toggle's state (it lived only in
       textContent), and could not operate the diff-approval flow -- Gate 4 of
       the safety pipeline, where the user authorizes writes to their own files,
       which presumed sight.

       Everything below is ADDITIVE: roles, labels and live regions only. Every
       renderer still writes through textContent and never innerHTML, so the CSP
       + no-dangerous-sinks posture the Phase 3 review verified is untouched. -->
  <header id="appHeader">
    <div class="brand">
      ${logoUri ? `<img src="${logoUri}" alt="" class="brand-logo" />` : `<span class="brand-mark" aria-hidden="true">✦</span>`}
      <div class="brand-text"><span class="brand-name">Mochiii</span><span class="brand-folder" id="brandFolder" hidden></span></div>
    </div>
    <!-- THREE BUTTONS: a new chat, the chats, and everything else. There was a
         fourth, a gear, and it and ⋯ both led to settings; the model is chosen
         from the model chip under the prompt, and the pages are in ⋯. -->
    <div class="header-actions">
      <button type="button" id="newChatBtn" class="icon-btn" title="New chat" aria-label="New chat">${ICONS.plus}</button>
      <button type="button" id="historyBtn" class="icon-btn" title="History" aria-label="Chat history"
        aria-haspopup="dialog" aria-expanded="false" aria-controls="historyPopup">${ICONS.history}</button>
      <button type="button" id="moreBtn" class="icon-btn" title="More" aria-label="More"
        aria-haspopup="true" aria-expanded="false" aria-controls="moreMenu">${ICONS.more}</button>
    </div>
    <!-- ⋯: the pages, then this chat's bookmark. -->
    <div id="moreMenu" class="pop-menu more-menu" hidden>
      ${headerPageButtons()}
      <div class="menu-sep" role="separator"></div>
      <button type="button" id="newWindowBtn" class="menu-item" title="Open this chat in a window of its own" aria-label="Open in new window">${ICONS.window}<span class="mi-text"><span class="mi-name">Open in new window</span><span class="mi-desc">This chat in a window of its own</span></span></button>
      <button type="button" id="bookmarkBtn" class="menu-item" title="Bookmark this chat" aria-label="Bookmark this chat" aria-pressed="false">${ICONS.star}<span class="mi-text"><span class="mi-name" id="bookmarkLabel">Bookmark this chat</span></span></button>
    </div>
    <!-- History, Claude Code style: every chat, newest first, bookmarks pinned
         on top; the search matches what was said, not only titles. -->
    <div id="historyPopup" class="history-popup" hidden role="dialog" aria-label="Chat history">
      <div class="history-head" role="search">
        <label for="searchInput" class="sr-only">Search chats</label>
        <input id="searchInput" type="text" placeholder="Search chats…" autocomplete="off" spellcheck="false" />
      </div>
      <div id="historyList" class="history-list" role="listbox" aria-label="Chats" aria-live="polite"></div>
    </div>
  </header>
  <!-- First-run text, rendered INSIDE the empty transcript: a new user's very
       first sight of this panel was a blank rectangle that never said what it
       does. Static markup, no state and no settings; main.js removes it as soon
       as a real conversation turn is added (restored history included).

       THIS USED TO TELL THE USER TO START THE DAEMON BY HAND, in a <pre> block
       naming ./daemon/mochiii-daemon. That was true when written and is
       now the opposite of the truth: the extension starts and supervises the
       daemon (daemonSupervisor.ts), so following the old instruction started a
       SECOND daemon which could only lose the bind and exit.

       It then said, to everyone, that the first answer can be slow and to run
       Restart Daemon if it never came. That is troubleshooting, and it is shown
       where it is true instead: a turn that hears nothing ends with "No answer
       arrived" and Try again (daemonClient.ts noResponseMessage), and a daemon
       that cannot be reached is named with RESTART_HINT in its error. -->
  <!-- role="log" + aria-live="polite" + aria-atomic="false" is the combination
       that makes a STREAMED answer followable: the reader announces each
       appended token as it arrives instead of re-reading the entire transcript
       on every mutation (which aria-atomic="true" would do, and which is
       unusable at streaming rates). -->
  <div id="transcript" role="log" aria-live="polite" aria-atomic="false" aria-label="Conversation transcript">
    <!-- THE EMPTY CHAT: the lotus, one line -- the terminal app's own first
         screen says the same -- and the last few chats in this folder, to pick
         one up with a click (main.js renderRecent, from the history the ⏱ list
         reads). Nothing else: four starter cards and four more "ideas" were a
         menu of commands the / menu already is. -->
    <div id="firstRun" class="first-run welcome">
      ${logoUri ? `<img src="${logoUri}" alt="" class="welcome-logo" />` : ''}
      <h1 class="welcome-title">What can I do for you?</h1>
      <div id="recentChats" class="recent-chats" hidden>
        <div class="recent-head" id="recentHead">Recent</div>
        <div id="recentList" class="recent-list" role="list" aria-labelledby="recentHead"></div>
      </div>
    </div>
  </div>
  <!-- THE NOTICES, COLLAPSED. Every strip is still a live region, so a screen
       reader still announces each one; visually they fold behind the notices
       chip in the composer, and a notice is shown in full only the first time
       its text appears in a session (main.js: noticesObserver). -->
  <div id="notices" class="notices collapsed">
  <div id="grounding" role="status" aria-live="polite" aria-label="Grounding"></div>
  <div id="historyNotice" role="status" aria-live="polite" aria-label="Conversation history notice"></div>
  <!-- Redaction and degradation strips carry information the user needs to
       decide whether to trust the answer (a secret was scrubbed; a subsystem is
       unavailable), so they are announced rather than merely displayed. -->
  <div id="redactions" role="status" aria-live="polite" aria-label="Redaction notice"></div>
  <div id="degraded" role="status" aria-live="polite" aria-label="Degraded functionality notice"></div>
  <div id="provider" role="status" aria-live="polite" aria-label="Serving provider"></div>
  </div>
  <div id="taskLine" class="task-line" hidden><span id="taskLineText"></span><button type="button" id="taskLineStop" class="task-stop" aria-label="Stop this task" hidden>Stop</button></div>
  <div id="composer">
    <div id="slashMenu" role="listbox" aria-label="Slash commands"></div>
    <!-- Connect a model provider (media/connect.js): the provider, its key, then a
         model -- the terminal's setup, in the chat. docs/PROVIDER_MODEL_FLOW.md -->
    <div id="connectPopup" class="connect-popup" hidden role="dialog" aria-labelledby="connectTitle">
      <div class="connect-head">
        <button type="button" class="connect-icon" id="connectBack" hidden aria-label="Back to providers" title="Back">‹</button>
        <div class="connect-titles">
          <div class="connect-step" id="connectStep">Step 1 of 3</div>
          <div class="connect-title" id="connectTitle">Select Provider</div>
        </div>
        <button type="button" class="connect-icon" id="connectClose" aria-label="Cancel" title="Cancel">✕</button>
      </div>
      <div class="connect-notice" id="connectNotice" role="alert" hidden></div>
      <div class="connect-body" id="connectPick">
        <input id="connectFilter" class="connect-input" type="text" placeholder="Search providers…" aria-label="Search providers" autocomplete="off" spellcheck="false">
        <div class="connect-list" id="connectList" role="listbox" aria-label="Model providers"></div>
        <div class="connect-help">Type to search, ↑/↓ to move, Enter to select, Esc to cancel</div>
      </div>
      <div class="connect-body" id="connectKeyStep" hidden>
        <label for="connectKey" class="connect-label" id="connectKeyLabel">Paste your API key</label>
        <input id="connectKey" class="connect-input" type="password" autocomplete="off" spellcheck="false">
        <div class="connect-note">Checked with the provider, then stored on this machine. It never appears in the chat.</div>
        <div class="connect-actions">
          <button type="button" class="connect-btn ghost" id="connectKeepKey" hidden>Keep current key</button>
          <button type="button" class="connect-btn ghost" id="connectCancelBtn">Cancel</button>
          <button type="button" class="connect-btn primary" id="connectSubmit">Connect</button>
        </div>
      </div>
      <div class="connect-body" id="connectModelStep" hidden>
        <div class="connect-loading" id="connectModelsLoading" role="status">Loading models…</div>
        <input id="connectModelFilter" class="connect-input" type="text" placeholder="Search models…" aria-label="Search models" autocomplete="off" spellcheck="false">
        <div class="connect-list" id="connectModelList" role="listbox" aria-label="Models"></div>
        <div class="connect-actions">
          <button type="button" class="connect-btn ghost" id="connectKeepModel">Keep current model</button>
        </div>
      </div>
    </div>
    <!-- THE COMPOSER: one box -- what goes with the question, the question,
         then one row (below). MCP servers are not here: they live in Customize
         (the ⋯ menu) and /mcp, and a plug button here opened a third copy of the
         same list in a row that had no room for it. -->
    <div id="composerShell">
      <div id="attachList" class="attach-list" hidden></div>
      <label for="promptInput" class="sr-only">Ask a question about your code</label>
      <textarea id="promptInput" rows="2" placeholder="Ask Mochiii… / for commands, @ for files"></textarea>
      <div id="pasteNote" class="paste-note" role="status" hidden></div>
      <!-- ONE ROW. What this message is sent with on the left -- the mode, the
           model, the effort -- and what acts on the right: add context, how full
           the context is, send. The model chip is the one that gives way when
           the side bar is narrow (it ellipsizes; the full name is its tooltip),
           the mode chip drops its word under 340px, and the effort chip is its
           bars alone: nothing overlaps or hides from 280px up. @ is typed (or
           is the first item under ＋), not a button of its own. -->
      <div class="composer-bar">
        <!-- The mode stays in sight: in Auto, edits reach the files without a
             question, and that is not a state to hide behind a menu. -->
        <button id="autoApplyToggle" class="pill mode-btn on" aria-haspopup="listbox" aria-expanded="false"
          aria-label="Select mode"
          title="Select agent mode (Manual, Plan, Auto)">
          <span class="bolt" aria-hidden="true" id="modeBtnIcon"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mode-svg auto-icon"><path d="m21.64 3.64-1.28-1.28a1.21 1.21 0 0 0-1.72 0L2.36 18.64a1.21 1.21 0 0 0 0 1.72l1.28 1.28a1.2 1.2 0 0 0 1.72 0L21.64 5.36a1.2 1.2 0 0 0 0-1.72Z"/><path d="m14 7 3 3"/><path d="M5 6v4"/><path d="M19 14v4"/><path d="M10 2v2"/><path d="M7 8H3"/><path d="M21 16h-4"/><path d="M11 3H9"/></svg></span><span id="modeBtnLabel">Auto</span>
        </button>
        <button type="button" class="pill model-chip" id="modelChip" title="Model and settings" aria-label="Choose model"
          aria-haspopup="dialog" aria-expanded="false" aria-controls="modelPopup">
          <span id="modelChipLabel">Model</span><span class="chev" aria-hidden="true">${ICONS.chevron}</span>
        </button>
        <span class="pill spec-chip" id="specChip" hidden title="Active spec: every prompt works to it (/spec show, /spec off)"></span>
        <button type="button" class="pill effort-pill" id="effortBtn" data-level="0"
          aria-label="Thinking effort: Auto. Click to change."
          title="Thinking effort: how long the model reasons before it answers. Auto uses the model's default. Higher is slower and often more careful. Click to cycle Auto, Low, Medium, High.">
          <svg class="effort-bars" width="14" height="12" viewBox="0 0 14 12" aria-hidden="true">
            <rect class="b1" x="0" y="7" width="3.2" height="5" rx="1"/>
            <rect class="b2" x="5.4" y="4" width="3.2" height="8" rx="1"/>
            <rect class="b3" x="10.8" y="0" width="3.2" height="12" rx="1"/>
          </svg>
          <span class="effort-value" id="effortValue">Auto</span>
        </button>
        <span class="bar-gap"></span>
        <button type="button" class="pill notices-chip" id="noticesChip" hidden aria-expanded="false" aria-controls="notices"
          title="Notices about the last answer">
          ${ICONS.info}<span id="noticesCount">0</span>
        </button>
        <button type="button" class="composer-icon" id="contextAddBtn" title="Add context: a file by name, the current file, the selection, files, images, problems" aria-label="Add context" aria-haspopup="menu" aria-expanded="false" aria-controls="contextMenu">${ICONS.plus}</button>
        <button type="button" class="composer-icon context-btn" id="contextBtn" title="Context usage" aria-label="Context usage" aria-haspopup="dialog" aria-expanded="false" aria-controls="contextPopup">
          <svg class="context-ring" viewBox="0 0 24 24" aria-hidden="true">
            <circle class="context-ring-track" cx="12" cy="12" r="8" fill="none" stroke-width="2.5"/>
            <circle class="context-ring-fill" id="contextRingFill" cx="12" cy="12" r="8" fill="none" stroke-width="2.5"
              stroke-linecap="round" transform="rotate(-90 12 12)"
              stroke-dasharray="50.27" stroke-dashoffset="50.27"/>
          </svg>
          <span class="context-pct" id="contextPctShort" aria-hidden="true">0%</span>
        </button>
        <button type="button" id="sendBtn" class="send-btn" title="Send" aria-label="Send"><span class="i-send">${ICONS.send}</span><span class="i-stop">${ICONS.stop}</span></button>
      </div>
    </div>
    <!-- ADD CONTEXT (＋): what can go in with the question, each a source that
         works today. The host does the reading (chatPanel.ts onAddContext). -->
    <div id="contextMenu" class="pop-menu context-menu" hidden role="menu" aria-label="Add context">
      <div class="pop-title">Add context</div>
      <button type="button" class="menu-item" role="menuitem" data-context="mention">${ICONS.at}<span class="mi-text"><span class="mi-name">A file by name</span><span class="mi-desc">Search this folder (or type @)</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="currentFile">${ICONS.file}<span class="mi-text"><span class="mi-name">Current file</span><span class="mi-desc" id="ctxCurrentFile">The file open in the editor</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="selection">${ICONS.selection}<span class="mi-text"><span class="mi-name">Selection</span><span class="mi-desc">Use the selected code</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="files">${ICONS.paperclip}<span class="mi-text"><span class="mi-name">Files</span><span class="mi-desc">Documents, code, PDFs</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="image">${ICONS.image}<span class="mi-text"><span class="mi-name">Image</span><span class="mi-desc">A screenshot, a diagram, an error</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="openFile">${ICONS.code}<span class="mi-text"><span class="mi-name">An open file</span><span class="mi-desc">Any file open in a tab</span></span></button>
      <button type="button" class="menu-item" role="menuitem" data-context="problems">${ICONS.warning}<span class="mi-text"><span class="mi-name">Diagnostics</span><span class="mi-desc">Errors and warnings in the current file</span></span></button>
    </div>
    <!-- THE MODEL MENU (the model chip, or /model): the models of the provider
         in use, and the way to another provider or key. It used to be a "Model &
         settings" popover behind a gear as well, with provider cards, effort,
         mode, the context meter and links to the pages -- each of which has its
         own home now. id="modelPopup" because the model menu's code opens and
         closes it. -->
    <div id="modelPopup" class="settings-popover model-popover" hidden role="dialog" aria-label="Choose a model">
      <div class="sp-head">
        <div class="sp-title">Model</div>
        <button type="button" class="connect-icon" id="settingsClose" aria-label="Close" title="Close">✕</button>
      </div>
      <div class="sp-scroll">
        <div class="modes-list model-list" id="modelList" role="listbox" aria-label="Models"></div>
        <button type="button" class="menu-item" id="switchProviderBtn">${ICONS.key}<span class="mi-text"><span class="mi-name">Change provider or key…</span><span class="mi-desc" id="currentProvider"></span></span></button>
      </div>
    </div>
    <!-- CONTEXT (the ring beside Send): how full the model's window is, and
         what fills it. -->
    <div id="contextPopup" class="context-popup" hidden role="dialog" aria-label="Context usage">
      <div class="context-popup-head">
        <div class="context-popup-title">Context</div>
        <button type="button" class="context-popup-close" id="contextPopupClose" aria-label="Close context usage" title="Close">✕</button>
      </div>
      <div class="context-popup-summary"><span id="contextPct">0% Full</span> <span id="contextTotals">~0 / 128K Tokens</span></div>
      <div class="context-bar" id="contextBar" aria-hidden="true"></div>
      <div class="context-rows" id="contextRows"></div>
      <div class="context-note" id="contextNote">Estimates from this chat panel (chars÷4). Not exact provider billing.</div>
    </div>
    <div id="modesPopup" class="modes-popup" hidden role="dialog" aria-label="Select mode">
      <div class="modes-popup-head">
        <div class="modes-popup-title">Modes</div>
      </div>
      <div class="modes-list" id="modesList" role="listbox">
        <button type="button" class="mode-item" role="option" aria-selected="false" data-mode="manual">
          <div class="mode-icon" aria-hidden="true"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mode-svg manual-icon"><path d="M12 19l7-7 3 3-7 7-3-3z"/><path d="M18 13l-1.5-7.5L2 2l3.5 14.5L13 18l5-5z"/><path d="M2 2l7.586 7.586"/><circle cx="11" cy="11" r="2"/><path d="M4 22h16"/></svg></div>
          <div class="mode-text">
            <div class="mode-name">Manual</div>
            <div class="mode-desc">Every edit waits for your Apply. Nothing reaches your files until you click it.</div>
          </div>
          <div class="mode-check" aria-hidden="true">✓</div>
        </button>
        <button type="button" class="mode-item" role="option" aria-selected="false" data-mode="plan">
          <div class="mode-icon" aria-hidden="true"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mode-svg plan-icon"><rect width="8" height="4" x="8" y="2" rx="1" ry="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/><path d="m7 11 2 2 3-3"/><path d="M14 11h3"/><path d="m7 16 2 2 3-3"/><path d="M14 16h3"/></svg></div>
          <div class="mode-text">
            <div class="mode-name">Plan</div>
            <div class="mode-desc">Reads your code and writes a plan. Proposes no edits at all &mdash; no commands, no network.</div>
          </div>
          <div class="mode-check" aria-hidden="true">✓</div>
        </button>
        <button type="button" class="mode-item" role="option" aria-selected="true" data-mode="auto">
          <div class="mode-icon" aria-hidden="true"><svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" class="mode-svg auto-icon"><path d="m21.64 3.64-1.28-1.28a1.21 1.21 0 0 0-1.72 0L2.36 18.64a1.21 1.21 0 0 0 0 1.72l1.28 1.28a1.2 1.2 0 0 0 1.72 0L21.64 5.36a1.2 1.2 0 0 0 0-1.72Z"/><path d="m14 7 3 3"/><path d="M5 6v4"/><path d="M19 14v4"/><path d="M10 2v2"/><path d="M7 8H3"/><path d="M21 16h-4"/><path d="M11 3H9"/></svg></div>
          <div class="mode-text">
            <div class="mode-name">Auto</div>
            <div class="mode-desc">Works without asking inside the project. Asks when it recognises going outside it, sending out, or wiping data.</div>
          </div>
          <div class="mode-check" aria-hidden="true">✓</div>
        </button>
      </div>
    </div>
  </div>
  ${chatPagesMarkup()}
  <!-- ADD OR CHANGE AN MCP SERVER (media/mcpPopup.js): a pop-up over the chat
       and its pages, in place of the input boxes at the top of the window. A
       command or another client's JSON, the variables it reads with their
       values hidden, then the daemon's warning and the server's name typed. -->
  <div id="mcpPopup" class="connect-popup mcp-popup" hidden role="dialog" aria-modal="true" aria-labelledby="mcpPopTitle">
    <div class="connect-head">
      <div class="connect-titles">
        <div class="connect-step" id="mcpPopStep">MCP server</div>
        <div class="connect-title" id="mcpPopTitle">Add an MCP server</div>
      </div>
      <button type="button" class="connect-icon" id="mcpPopClose" aria-label="Cancel" title="Cancel">✕</button>
    </div>
    <div class="connect-notice" id="mcpPopNotice" role="alert" hidden></div>
    <div class="connect-body" id="mcpPopForm">
      <div class="mcp-pop-tabs" role="tablist" aria-label="How to describe the server">
        <button type="button" class="mcp-pop-tab" role="tab" id="mcpPopTabCommand" aria-selected="true">Command</button>
        <button type="button" class="mcp-pop-tab" role="tab" id="mcpPopTabUrl" aria-selected="false">URL</button>
        <button type="button" class="mcp-pop-tab" role="tab" id="mcpPopTabJson" aria-selected="false">Paste JSON</button>
      </div>
      <label for="mcpPopName" class="connect-label">Name</label>
      <input id="mcpPopName" class="connect-input" type="text" placeholder="github" autocomplete="off" spellcheck="false">
      <div id="mcpPopCommandPane" class="mcp-pop-pane">
        <label for="mcpPopCommand" class="connect-label">Command</label>
        <input id="mcpPopCommand" class="connect-input mono" type="text" placeholder="npx -y some-mcp-server@1.2.3" autocomplete="off" spellcheck="false">
        <div class="connect-note">The program and its arguments, run directly (no shell). Never put a key here: the command is stored and shown.</div>
        <div class="connect-label">Variables it reads</div>
        <div id="mcpPopEnv" class="mcp-pop-env"></div>
        <button type="button" class="connect-btn ghost mcp-pop-addvar" id="mcpPopAddVar">+ Add a variable</button>
        <div class="connect-note">A value is kept for this server only, in a file only you can read, and never shown to the model. Leave it empty to pass the variable from Mochiii's environment.</div>
        <label for="mcpPopCwd" class="connect-label">Starts in</label>
        <select id="mcpPopCwd" class="connect-input">
          <option value="">A private folder of its own (recommended)</option>
          <option value="workspace">The project, only if it needs the project's files</option>
        </select>
      </div>
      <div id="mcpPopUrlPane" class="mcp-pop-pane" hidden>
        <label for="mcpPopUrl" class="connect-label">Server URL</label>
        <input id="mcpPopUrl" class="connect-input mono" type="text" placeholder="https://mcp.example.com/mcp" autocomplete="off" spellcheck="false">
        <label for="mcpPopTransport" class="connect-label">Transport</label>
        <select id="mcpPopTransport" class="connect-input">
          <option value="http">HTTP (streamable, current servers)</option>
          <option value="sse">SSE (older servers)</option>
        </select>
        <div class="connect-label">Headers it is sent</div>
        <div id="mcpPopHeaders" class="mcp-pop-env"></div>
        <button type="button" class="connect-btn ghost mcp-pop-addvar" id="mcpPopAddHeader">+ Add a header</button>
        <div class="connect-note">For a token: name Authorization, value Bearer &lt;token&gt;. The value is kept for this server only, in a file only you can read. Every call you approve sends its arguments to this server.</div>
      </div>
      <div id="mcpPopJsonPane" class="mcp-pop-pane" hidden>
        <label for="mcpPopJson" class="connect-label">One server's entry from another MCP client</label>
        <textarea id="mcpPopJson" class="connect-input mono mcp-pop-json" rows="7" spellcheck="false"
          placeholder='{"command": "npx", "args": ["-y", "some-mcp-server"], "env": {"API_KEY": "..."}}'></textarea>
        <div class="connect-note">Claude Desktop, Cursor and Claude Code use this shape, and an "mcpServers" block with one server works too. Its env values are kept as keys, not in the server list.</div>
      </div>
      <div class="connect-actions">
        <button type="button" class="connect-btn ghost" id="mcpPopCancel">Cancel</button>
        <button type="button" class="connect-btn primary" id="mcpPopContinue">Continue</button>
      </div>
    </div>
    <div class="connect-body" id="mcpPopConfirm" hidden>
      <div class="mcp-pop-warning" id="mcpPopWarning"></div>
      <label for="mcpPopTyped" class="connect-label" id="mcpPopTypedLabel">Type the server's name to go on</label>
      <input id="mcpPopTyped" class="connect-input" type="text" autocomplete="off" spellcheck="false">
      <div class="connect-actions">
        <button type="button" class="connect-btn ghost" id="mcpPopBack">Back</button>
        <button type="button" class="connect-btn primary" id="mcpPopAgree" disabled>Add</button>
      </div>
    </div>
    <div class="connect-body" id="mcpPopKey" hidden>
      <label for="mcpPopKeyName" class="connect-label">Variable</label>
      <select id="mcpPopKeyName" class="connect-input"></select>
      <label for="mcpPopKeyValue" class="connect-label">Value</label>
      <input id="mcpPopKeyValue" class="connect-input" type="password" autocomplete="off" spellcheck="false">
      <div class="connect-note" id="mcpPopKeyNote">Kept for this server only, in a file only you can read, and never shown to the model.</div>
      <div class="connect-actions">
        <button type="button" class="connect-btn ghost" id="mcpPopKeyForget" hidden>Forget it</button>
        <button type="button" class="connect-btn ghost" id="mcpPopKeyCancel">Cancel</button>
        <button type="button" class="connect-btn primary" id="mcpPopKeySave">Save</button>
      </div>
    </div>
  </div>
`;
}

// clip shortens s to at most n characters for a label, marking the cut.
function clip(s: string, n: number): string {
  return s.length <= n ? s : s.slice(0, n) + '…';
}
