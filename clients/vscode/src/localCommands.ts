// THE LOCAL COMMAND SURFACE, IN ONE PLACE THAT CAN BE DRIVEN WHOLE.
//
// Local slash commands are the part of this client that runs things on the
// user's machine in response to one keystroke, and they are where every
// repository-controlled execution bug in this project has landed:
//
//	d56e425   /mcp-server resolved its daemon against the working directory
//	b7e393d   the VS Code client had that same bug, plus --config <workspace>/models.json
//	4918a0c   the TUI still passed --config ./models.json
//	4918a0c   `git status` ran core.fsmonitor out of the repository's .git/config
//
// Four instances of ONE class, each fixed on its own, each fix leaving the next
// one alive. The TUI eventually grew a guard that drives every entry in its
// catalog through a hostile workspace and asserts nothing ran -- and this client
// could not have one, because the dispatch lived in a private method of
// ChatPanel that read the workspace from module-level vscode state. There was no
// way to point it at a hostile directory, so the vectors here were only ever
// tested one at a time, which is precisely the shape that let the class survive
// four fixes.
//
// So the dispatch moved here. It takes its workspace as an argument instead of
// reading it from the editor, it reaches the panel only through
// LocalCommandHost, and it returns the reply as a string. That makes the whole
// surface callable from a test with a fake host -- see
// src/test/suite/localCommandsHostile.test.ts, which drives EVERY local entry in
// SLASH_CATALOG through one maximally hostile repository.
//
// THE RULE this file exists to keep: an executable path, and any config naming
// one, comes from our own installation directory, an explicit user-set
// environment variable, or PATH. Never from the workspace, and never from the
// working directory.

import { commandsCommand } from './commandsCommand';
import { skillsCommand } from './skillsCommands';
import { parseConnectArgs } from './connectFlow';
import {
  GitHubRequest,
  GitHubResponse,
  GroundingInfo,
  InstructionsRequest,
  InstructionsResponse,
  MCPRequest,
  MCPResponse,
  RulesRequest,
  RulesResponse,
  SpendStatus,
  Turn,
  TurnUsage,
} from './daemonClient';
import { INSTRUCTIONS_TEMPLATE, formatInstructionsResult, instructionsCommandFor } from './instructionsCommands';
import { ATTACH_NOTE, attachedCommand, formatGitHubResult, githubPlan } from './githubCommands';
import { formatRulesResult, rulesRequestFor } from './rulesCommands';
import { mcpKeepCommand } from './mcpKeepCommand';
import { BUDGET_USAGE, UsageTotals, budgetAction, budgetReport, usageReport } from './spendCommands';
import { runGitDiff, runGitStatus } from './safeGit';
import { formatInitChecklist, formatSlashHelp } from './slashCommands';
import { UserCommandSet, formatUserCommandsHelp } from './userCommands';

// LocalCommandHost is everything a local command may touch that lives on the
// panel. It is an interface rather than the panel itself so the guard test can
// supply a fake -- and, more importantly, so the set of things a local command
// CAN reach is written down and reviewable in one place.
//
// workspace is a plain string, deliberately. It used to be read inside the
// dispatcher from vscode.workspace.workspaceFolders, which is what made this
// code untestable against a hostile folder.
export interface LocalCommandHost {
  readonly workspace: string;
  /**
   * The absolute `mochiii.configPath` the daemon was started with, or '' for
   * the bundled config, for /status to name. Read from the machine-scoped
   * setting by the panel; a workspace cannot set it.
   */
  readonly configPath: string;
  readonly transcript: Turn[];
  readonly preferredTier: string;
  /** The model id the selected (or default) tier resolves to; '' while unknown. */
  readonly currentModel: string;
  readonly lastGrounding: GroundingInfo | undefined;

  /** Replace the transcript (used by /clear). */
  replaceTranscript(turns: Turn[]): void;
  /**
   * Summarise the older part of the chat with one model call and keep the
   * recent turns (/compact); the whole chat is saved to history first. Returns
   * the sentence to print, or '' when the panel has already shown the result.
   */
  compactChat(): Promise<string>;
  /**
   * Drop the remembered grounding. Separate from replaceTranscript because
   * /clear forgets it and /compact deliberately does NOT -- shortening the
   * history does not invalidate what the last turn was grounded on.
   */
  forgetGrounding(): void;
  /** Wipe the on-screen transcript in the webview. */
  clearScreen(): void;
  /** Close the panel (/exit). */
  close(): void;
  /**
   * Prompt for the provider API key, store it, and restart the daemon so it is
   * used (/connect).
   *
   * A HOST METHOD RATHER THAN A CALL FROM HERE, for the reason this interface
   * exists: what a local command can reach is written down in one place, and a
   * command that prompts for a credential and restarts a process is exactly the
   * kind of reach that should be visible in that list rather than buried in a
   * switch case.
   */
  connectApiKey(base?: string): Promise<string>;
  /**
   * /connect backup (connectFlow.ts): a second key, asked only when the
   * provider in use cannot answer. 'key' asks for it in a masked box (for base
   * when given); 'show', 'forget' and 'server' (a local address, no key) ask
   * the daemon; 'local' only explains. Returns the sentence to print.
   */
  connectBackup(sub: 'key' | 'show' | 'forget' | 'local' | 'server', base?: string): Promise<string>;
  /**
   * Report which key is in force, MASKED (/connect show), and remove the stored
   * one (/connect forget).
   *
   * Separate host methods rather than one with a flag, so that "read a
   * credential" and "destroy a credential" are two entries in this list. They are
   * different acts and the interface that records what a local command may reach
   * should not blur them into one.
   */
  showApiKey(): Promise<string>;
  forgetApiKey(): Promise<string>;

  /**
   * Ask the daemon one GitHub question (/github, /issue, /issues, /pr). The
   * token is the daemon's, and no request from here carries one.
   */
  github(req: GitHubRequest): Promise<GitHubResponse>;
  /**
   * /github connect: VS Code's own hidden input box for the token, which goes
   * straight to the daemon (~/.mochiii/github.json, the terminal's store) and
   * is kept by no part of this client. Returns the line to show. A host method
   * because it prompts for a credential and sends it out of the panel.
   */
  githubConnect(): Promise<string>;
  /**
   * Keep a command's output to go with the next question, once (the
   * terminal's attachOutput). A second of the same command replaces the first.
   */
  attachOutput(command: string, output: string): void;

  // --- Stage 6 -------------------------------------------------------------
  //
  // Each of these is one more thing a local command may reach, and each is
  // listed here rather than called directly for the reason at the top of this
  // interface: what this surface can touch should be reviewable in one place.

  /** The thinking effort now in force ('' means the tier's own default). */
  readonly reasoningEffort: string;
  /** Set the thinking effort for later turns, and tell the webview's picker. */
  setReasoningEffort(effort: string): void;

  /** The edit mode the picker is on ('auto' | 'manual' | 'plan'). */
  readonly currentMode: string;
  /** Switch the edit mode, and move the picker with it. */
  setMode(mode: string): void;

  /**
   * The last turn's MEASURED bill from the daemon (protocol.TurnUsage), or
   * undefined when no turn has reached a model yet. /cost and /usage read it;
   * nothing in it is estimated.
   */
  readonly lastUsage: TurnUsage | undefined;

  /**
   * What this chat and this run of the client were billed, summed from each
   * turn's TurnUsage (/usage; spendCommands.ts).
   */
  readonly chatUsage: UsageTotals;
  readonly sessionUsage: UsageTotals;

  /**
   * Ask the daemon where this session's and today's limits stand, or for
   * another allotment of one that is near (/budget, /budget more). A host
   * method because it reaches the daemon; it calls no model.
   */
  budget(action: 'status' | 'more'): Promise<SpendStatus>;

  /**
   * Put text on the system clipboard (/copy).
   *
   * A host method because it LEAVES the panel: the clipboard is shared with
   * every other application, so "a slash command can write to it" belongs in
   * this list rather than inside a switch case.
   */
  writeClipboard(text: string): Promise<void>;

  /**
   * Ask the user where to save, then write text there (/export). Returns the
   * path written, or '' if they cancelled.
   *
   * THE USER CHOOSES THE PATH, always. An export that defaulted to writing
   * inside the workspace would be this file's own rule -- never take a path
   * from the workspace -- broken in the other direction, and in a hostile
   * repository it would mean a slash command writing a file into a directory
   * chosen by whoever authored it.
   */
  saveTextToFile(text: string, suggestedName: string): Promise<string>;

  /** Whether a provider key is in use, for /status and /doctor. */
  hasApiKey(): Promise<boolean>;

  /** Whether the daemon answered its last handshake, for /status and /doctor. */
  daemonReachable(): Promise<boolean>;

  /**
   * Ask the daemon to list, add or remove a rule saved for this project
   * (/remember, /rules, /forget). The daemon keeps them and answers with the
   * rules as they now stand; a host method because it reaches the daemon.
   */
  rules(req: RulesRequest): Promise<RulesResponse>;

  /**
   * This project's MOCHIII.md (/instructions; instructionsCommands.ts): the
   * daemon reads and writes it, and keeps the answer about it. The words go to
   * the daemon; no path is taken from them.
   */
  instructions(req: InstructionsRequest): Promise<InstructionsResponse>;
  /** Starts the turn that drafts MOCHIII.md from the code, as an edit to review. */
  startInstructionsDraft(): void;
  /** Opens the project's MOCHIII.md in the editor, after /instructions write made it. */
  openInstructionsFile(): Promise<void>;
  /** Opens text in a new, unsaved editor: what /instructions import read, to review. */
  openUntitled(text: string): Promise<void>;

  /**
   * Your own commands and this project's (/commands; commandsCommand.ts):
   * the home folder, the two folders read again, and which names are built-in.
   * The only paths written are new files under .mochiii/commands (or
   * ~/.mochiii/commands) named from a checked command name, and .gitignore.
   */
  readonly homeDir: string;
  userCommands(): { set: UserCommandSet; trusted: boolean };
  isBuiltin(name: string): boolean;

  /**
   * Skills (/skills; skillsCommands.ts): whether the daemon reads them, the
   * question that runs one, and the yes to a fetched one. The daemon fetches
   * and reads; the only paths written are new files under .mochiii/skills (or
   * ~/.mochiii/skills) named from a checked skill name.
   */
  skillsSupported(): Promise<boolean>;
  startSkillTurn(skill: string, request: string, shown: string): void;
  askSkillAdd(review: string, question: string): Promise<boolean>;

  /**
   * Open one of the chat's pages (Stage 8): Customize (/mcp-server, which
   * goes to its MCP tab, and to the marketplace with `search` when given),
   * Account (/account) or Settings (/config).
   *
   * A host method because it LEAVES the conversation for a page. What it
   * replaced is why it is safe to reach from here: /mcp-server used to run
   * `mochiii-daemon mcp list` itself, the one local command that started a
   * program -- and that started every configured server and printed their
   * stderr. A page asks the RUNNING daemon over its socket, and adds nothing
   * until a server's name is typed.
   */
  openPage(page: 'customize' | 'account' | 'settings', search?: string): Promise<boolean>;

  /** Ask the running daemon about its MCP servers (/mcp-server keep). */
  mcp(req: Omit<MCPRequest, 'protocol_version' | 'mcp'>): Promise<MCPResponse>;
}


// UNKNOWN_LOCAL_COMMAND is returned for a name that is not handled below.
//
// The guard test asserts NO local entry in SLASH_CATALOG produces it. That is
// what stops a command added later from escaping the hostile-workspace check by
// being listed in the catalog and never wired up here: it would be driven,
// answer this, and fail the test.
export const UNKNOWN_LOCAL_COMMAND = 'unknown local command';

/**
 * runLocalCommand executes one local slash command and returns the text to show.
 *
 * Every side effect goes through `host`; every path-shaped input comes from
 * `host.workspace` and is passed to code that treats the workspace as
 * untrusted (runGitStatus and runGitDiff neutralise git's executable config).
 */
export async function runLocalCommand(
  host: LocalCommandHost,
  name: string,
  args: string,
): Promise<string> {
  // "/mcp-server keep <name> [off]" is answered in the chat (mcpKeepCommand.ts);
  // every other /mcp-server opens the page, below.
  if (name === 'mcp-server' && /^keep(?:\s|$)/.test(args.trim())) {
    return mcpKeepCommand(args, host);
  }
  switch (name) {
    case 'help': {
      const { set, trusted } = host.userCommands();
      return formatSlashHelp() + formatUserCommandsHelp(set, trusted);
    }

    // TWO LITERAL SUBCOMMANDS, AND NOTHING ELSE -- the same rule as the terminal
    // client. What must never be typed here is a KEY: "/connect sk-..." is
    // already in the transcript, and in the history sent with the next prompt, by
    // the time anyone reads a warning about it. "show" and "forget" are not keys.
    case 'connect': {
      // What may follow /connect is decided by parseConnectArgs, which refuses
      // anything that could be a key so it never stays in the transcript.
      const parsed = parseConnectArgs(args);
      switch (parsed.kind) {
        case 'key':
          return host.connectApiKey();
        case 'to':
          return host.connectApiKey(parsed.base);
        case 'show':
          return host.showApiKey();
        case 'forget':
          return host.forgetApiKey();
        case 'backup':
          return host.connectBackup(parsed.sub, parsed.base);
        default:
          return parsed.message;
      }
    }

    // Mochiii on GitHub (githubCommands.ts, mirrored from clients/tui/github.go).
    case 'github':
    case 'issue':
    case 'issues':
    case 'pr': {
      const plan = githubPlan(name, args);
      if ('say' in plan) {
        return plan.say;
      }
      if ('connect' in plan) {
        return host.githubConnect();
      }
      try {
        const resp = await host.github(plan.ask);
        const text = formatGitHubResult(resp);
        if (!resp.error && resp.attach) {
          host.attachOutput(attachedCommand(plan.ask), text);
          return text + '\n\n' + ATTACH_NOTE;
        }
        return text;
      } catch (err) {
        return formatGitHubResult(undefined, err as Error);
      }
    }

    case 'clear':
      host.replaceTranscript([]);
      host.forgetGrounding();
      host.clearScreen();
      return 'transcript cleared';

    case 'compact':
      // A summary, like Claude Code's /compact -- it used to drop all but the
      // last few turns, and on a short chat say only "already compact".
      return host.compactChat();

    case 'context': {
      // The MODEL, as the chip shows it. This printed only the tier name, so
      // with a provider connected it could read "openai/gpt-oss-safeguard-20b"
      // while the chip read "qwen3.8-27b", and nothing said which was answering.
      let model: string;
      if (host.preferredTier) {
        model = host.currentModel || host.preferredTier;
        if (host.currentModel && host.currentModel !== host.preferredTier) {
          model += ` (tier ${host.preferredTier})`;
        }
        model += ', selected';
      } else {
        model = `${host.currentModel || 'the configured default'}, default`;
      }
      let g = '(none this turn)';
      const info = host.lastGrounding;
      if (info) {
        g = `chunks=${info.chunks ?? 0} truncated=${!!info.truncated} mismatch=${!!info.workspace_mismatch}`;
      }
      return `workspace: ${host.workspace}\nmodel: ${model}\ngrounding: ${g}`;
    }

    case 'git':
      return runGitStatus(host.workspace);

    case 'init':
      return formatInitChecklist(host.workspace);

    // A PAGE, not a table in the transcript. /mcp-server printed what
    // `mochiii-daemon mcp list` said, which started every configured server to
    // ask it and put their stderr on screen (RESIDUAL_RISKS.md R1.5); since
    // 2026-10-13 it opens the MCP servers instead, and words after it search
    // the marketplace. Like /config and /account it answers nothing in the
    // chat: the page is the answer. (The webview opens these itself before
    // sending; this is the same thing for any route that does reach here.)
    case 'mcp':
    case 'mcp-server':
      await host.openPage('customize', args.trim());
      return '';

    case 'account':
      await host.openPage('account');
      return '';

    // The rules saved for this project, kept by the daemon for both clients
    // (rulesCommands.ts, mirrored from clients/tui/rules.go).
    case 'remember':
    case 'rules':
    case 'forget': {
      const req = rulesRequestFor(name, args);
      if (typeof req === 'string') {
        return req;
      }
      try {
        return formatRulesResult(req, await host.rules(req));
      } catch (err) {
        return formatRulesResult(req, undefined, err as Error);
      }
    }

    // This project's MOCHIII.md (instructionsCommands.ts, mirrored from
    // clients/tui/instructions.go). The daemon reads, writes and answers;
    // nothing here takes a path from the words.
    case 'instructions':
      return instructionsCommand(host, args);

    // Your own commands, from .md files (commandsCommand.ts, mirrored from
    // clients/tui/usercommands.go). A command's name is checked against the
    // terminal's pattern before it becomes a path; git runs through safeGitArgs.
    case 'commands':
      return commandsCommand(host, args);

    // Skills (skillsCommands.ts, mirrored from clients/tui/skills.go). The
    // daemon lists, reads and fetches; a name is checked before it is a path.
    case 'skills':
      return skillsCommand(host, args);

    case 'search': {
      const q = args.toLowerCase();
      const hits: string[] = [];
      host.transcript.forEach((t, i) => {
        if (t.content.toLowerCase().includes(q)) {
          const snippet = t.content.length > 120 ? t.content.slice(0, 120) + '…' : t.content;
          hits.push(`${i + 1}. [${t.role}] ${snippet}`);
        }
      });
      return hits.length === 0 ? 'no matching turns' : 'matches:\n' + hits.join('\n');
    }

    case 'exit':
      host.close();
      return '';

    // --- Stage 6 -------------------------------------------------------------

    case 'diff':
      // Hardened exactly as /git is; see runGitDiff for why `diff` in
      // particular needs it (diff.external names a program git runs).
      return runGitDiff(host.workspace, args);

    case 'copy': {
      const last = lastAssistantReply(host.transcript);
      if (last === '') {
        return 'there is no reply to copy yet';
      }
      await host.writeClipboard(last);
      return `copied the last reply (${last.length} characters)`;
    }

    case 'export': {
      if (host.transcript.length === 0) {
        return 'there is nothing to export yet';
      }
      const name = `mochiii-chat-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.md`;
      const written = await host.saveTextToFile(transcriptToMarkdown(host.transcript), name);
      return written === '' ? 'export cancelled' : `saved ${host.transcript.length} turns to ${written}`;
    }

    case 'effort': {
      const want = args.trim().toLowerCase();
      if (want === '') {
        const now = host.reasoningEffort;
        return now === ''
          ? "thinking effort: the model's own default (set one with /effort low|medium|high)"
          : `thinking effort: ${now} (change it with /effort low|medium|high)`;
      }
      // The same closed set the daemon accepts (daemon/config.go's
      // reasoningEfforts). Anything else is refused HERE rather than sent to be
      // dropped silently at the far end.
      if (want !== 'low' && want !== 'medium' && want !== 'high') {
        return `usage: /effort low|medium|high (got ${JSON.stringify(args.trim())})`;
      }
      host.setReasoningEffort(want);
      return `thinking effort: ${want}. Some providers reject it for some models; when that happens the panel greys the control and says so.`;
    }

    case 'mode': {
      const want = args.trim().toLowerCase();
      if (want === '') {
        return `mode: ${host.currentMode}
${MODE_HELP}`;
      }
      if (want !== 'auto' && want !== 'manual' && want !== 'plan') {
        return `usage: /mode auto|manual|plan (got ${JSON.stringify(args.trim())})
${MODE_HELP}`;
      }
      host.setMode(want);
      return `mode: ${want}`;
    }

    case 'cost': {
      const u = host.lastUsage;
      if (!u) {
        return 'no turn has reached a model yet, so there is nothing billed to report';
      }
      const lines = [
        `calls: ${u.calls}`,
        `tokens in / out: ${u.prompt_tokens} / ${u.completion_tokens}`,
      ];
      if (u.cached_tokens) {
        lines.push(`cached: ${u.cached_tokens}`);
      }
      if (u.reasoning_tokens) {
        lines.push(`reasoning: ${u.reasoning_tokens}`);
      }
      // COST_MISSING IS SAID OUT LOUD. A turn where some call reported no cost
      // makes the total a LOWER BOUND, and a lower bound shown as a figure is
      // the kind of number someone budgets against.
      if (u.cost_usd !== undefined) {
        lines.push(`cost: $${u.cost_usd.toFixed(4)}${u.cost_missing ? ' or more (a call reported no cost)' : ''}`);
      } else {
        lines.push('cost: not reported by the provider');
      }
      if (u.model) {
        lines.push(`model: ${u.model}`);
      }
      return 'last turn, as the provider billed it:\n' + lines.join('\n');
    }

    // THE TERMINAL'S /usage (clients/tui/usage.go): this chat and this run of
    // the client, as billed, and how full the context is. It used to report
    // the last turn only, which /cost still does.
    case 'usage':
      return usageReport(host.chatUsage, host.sessionUsage, host.lastUsage);

    // THE TERMINAL'S /budget (clients/tui/budget.go): the daemon's count for
    // this session and today, and the one way to raise a limit from a chat.
    case 'budget': {
      const action = budgetAction(args);
      if (action === '') {
        return BUDGET_USAGE;
      }
      try {
        return budgetReport(await host.budget(action));
      } catch (err) {
        return 'budget: ' + (err as Error).message;
      }
    }

    case 'status': {
      const [key, daemon] = await Promise.all([host.hasApiKey(), host.daemonReachable()]);
      return [
        `workspace: ${host.workspace || '(none open)'}`,
        `model: ${host.currentModel || '(unknown)'}${host.preferredTier ? ` (tier ${host.preferredTier})` : ''}`,
        `mode: ${host.currentMode}`,
        `thinking effort: ${host.reasoningEffort || "the model's default"}`,
        `provider key: ${key ? 'in use' : 'NOT set -- run /connect'}`,
        `daemon: ${daemon ? 'reachable' : 'not reachable'}`,
        `config: ${host.configPath || 'the bundled models.json'}`,
        `last grounding: ${groundingLine(host.lastGrounding)}`,
      ].join('\n');
    }

    case 'doctor': {
      // THE THINGS THAT ACTUALLY STOP THIS WORKING, in the order they bite a
      // new install. Each line is a check with a verdict and, when it fails,
      // the one action that fixes it -- not a diagnostic dump.
      const [key, daemon] = await Promise.all([host.hasApiKey(), host.daemonReachable()]);
      const checks: string[] = [];
      const ok = (label: string) => checks.push(`  ok    ${label}`);
      const bad = (label: string, fix: string) => checks.push(`  FAIL  ${label}\n        -> ${fix}`);

      if (host.workspace) {
        ok(`a folder is open (${host.workspace})`);
      } else {
        bad('no folder is open', 'open a folder or workspace; Mochiii grounds its answers in one');
      }
      if (key) {
        ok('a provider key is in use');
      } else {
        bad('no provider key', 'run /connect, or click Connect a model in the panel');
      }
      if (daemon) {
        ok('the daemon is reachable');
      } else {
        bad('the daemon is not reachable', 'run Mochiii: Restart Daemon, then Mochiii: Show Daemon Log if it persists');
      }
      checks.push(
        host.lastUsage
          ? '  ok    a turn has completed and reported its usage'
          : '  --    no turn has completed yet, so nothing is measured'
      );
      return 'checks:\n' + checks.join('\n');
    }

    case 'config':
      await host.openPage('settings');
      return '';

    default:
      return UNKNOWN_LOCAL_COMMAND;
  }
}

// MODE_HELP states what each mode actually does, in the same words the picker
// uses (chatPanelBodyMarkup). Two descriptions of one feature drift; these are
// deliberately the same sentences.
const MODE_HELP =
  '  auto    works without asking inside the project; asks before going outside it, sending out, or wiping data\n' +
  '  manual  every edit waits for your Apply\n' +
  '  plan    reads your code and writes a plan; proposes no edits at all, runs no commands, no network';

/** lastAssistantReply is the most recent assistant turn's text, or ''. */
function lastAssistantReply(transcript: Turn[]): string {
  for (let i = transcript.length - 1; i >= 0; i--) {
    if (transcript[i].role === 'assistant') {
      return transcript[i].content ?? '';
    }
  }
  return '';
}

/** groundingLine renders GroundingInfo as one line for /status. */
function groundingLine(info: GroundingInfo | undefined): string {
  if (!info) {
    return 'none yet';
  }
  if (!info.grounded) {
    return `not grounded${info.reason ? ` (${info.reason})` : ''}`;
  }
  return `${info.chunks ?? 0} chunk(s)${info.truncated ? ', truncated' : ''}`;
}

/**
 * transcriptToMarkdown renders the conversation for /export.
 *
 * PLAIN MARKDOWN WITH THE SPEAKERS NAMED, because this file leaves the panel:
 * the visual grouping that tells the two apart on screen (see addBubble) does
 * not survive into a text file, so the export writes the labels the transcript
 * itself no longer needs.
 */
function transcriptToMarkdown(transcript: Turn[]): string {
  const out: string[] = ['# Mochiii conversation', '', `Exported ${new Date().toISOString()}`, ''];
  for (const t of transcript) {
    out.push(t.role === 'user' ? '## You' : '## Mochiii');
    out.push('');
    out.push(t.content ?? '');
    out.push('');
  }
  return out.join('\n');
}

// instructionsCommand is /instructions and its words. write and import are only
// for a project with no file, so the state is asked first; write then starts
// the file with a heading and opens it, and import opens what another tool's
// file says in an unsaved editor, to be read before it is saved -- a file that
// came with the repository is not used on this client's say-so.
async function instructionsCommand(host: LocalCommandHost, args: string): Promise<string> {
  const cmd = instructionsCommandFor(args);
  if (cmd.kind === 'say') {
    return cmd.text;
  }
  if (cmd.kind === 'draft') {
    host.startInstructionsDraft();
    return '';
  }
  let resp: InstructionsResponse;
  try {
    resp = await host.instructions(cmd.req);
  } catch (err) {
    return formatInstructionsResult(cmd.req, undefined, err as Error);
  }
  if (!cmd.asked || resp.error || resp.exists) {
    return formatInstructionsResult(cmd.req, resp, undefined, cmd.asked);
  }
  if (cmd.asked === 'write') {
    const req: InstructionsRequest = { action: 'write', text: INSTRUCTIONS_TEMPLATE };
    try {
      const written = await host.instructions(req);
      if (!written.error) {
        await host.openInstructionsFile();
      }
      return formatInstructionsResult(req, written);
    } catch (err) {
      return formatInstructionsResult(req, undefined, err as Error);
    }
  }
  const req: InstructionsRequest = { action: 'import' };
  try {
    const imported = await host.instructions(req);
    if (imported.error) {
      return formatInstructionsResult(req, imported);
    }
    if (!imported.text) {
      return "There is no other tool's instructions file in this project to start from. /instructions write starts an empty one.";
    }
    await host.openUntitled(imported.text);
    return (
      `What ${imported.source || "another tool's file"} says is open in a new editor, as Mochiii would use it. ` +
      'Read it, change what does not fit, then save it at the project root as MOCHIII.md; ' +
      'the next question asks whether to use it.'
    );
  } catch (err) {
    return formatInstructionsResult(req, undefined, err as Error);
  }
}
