// THIS PROJECT'S INSTRUCTIONS: MOCHIII.md, and /instructions (roadmap C2).
//
// MIRRORED FROM clients/tui/instructions.go, words and all. The daemon reads,
// bounds, scrubs and fences the file, and keeps OUTSIDE the project whether the
// user said to use it (daemon/projectinstructions.go): one answer per project,
// for every client. Until it is yes, the file is not used. This client only
// asks and shows:
//
//   - THE QUESTION, ONCE PER PROJECT, AT THE MOMENT OF NEED: a question sent in
//     a project with a file, commands or skills nobody has answered for waits
//     for the answer (instructionsGate.ts asks it).
//   - A CHANGE, SAID ONCE: a file changed outside Mochiii after a yes is used,
//     and the question that first uses it says so.
//   - /instructions: the file and the answer; view, add, on, off, draft, write,
//     import.
//
// The pure parts live here, apart from vscode, so they are tested as they are.

import {
  INSTRUCTIONS_FILE,
  InstructionsRequest,
  InstructionsResponse,
  InstructionsState,
  PROJECT_COMMANDS_DIR,
} from './daemonClient';
import { plainText } from './plainText';

export const INSTRUCTIONS_USAGE =
  `/instructions            this project's ${INSTRUCTIONS_FILE}, or a way to write one\n` +
  '/instructions add <text> add a line to it\n' +
  '/instructions draft      Mochiii reads the project and proposes it, as a diff you review\n' +
  '/instructions view       all of it, as the model gets it\n' +
  '/instructions on | off   use it in this project, or not\n' +
  `/instructions write      start ${INSTRUCTIONS_FILE} and open it in the editor\n` +
  "/instructions import     start from another tool's file (CLAUDE.md, AGENTS.md …), to review before saving";

export const INSTRUCTIONS_SHARE_HINT =
  `/remember keeps a rule for you alone, on this machine. ${INSTRUCTIONS_FILE} is for everyone who clones ` +
  'the repository: commit it to share it.';

/** The draft turn's question; its mode's directive says the rest. */
export const INSTRUCTIONS_DRAFT_PROMPT =
  `Draft this project's ${INSTRUCTIONS_FILE} from its code, and propose it as one edit.`;

/** What /instructions write starts the file with. */
export const INSTRUCTIONS_TEMPLATE =
  '# Instructions for Mochiii\n\n' +
  '<!-- Every question in this project is answered with this file. Say how the project is built and tested,\n' +
  '     what to leave alone, and how you like changes made. Commit it to share it. -->\n';

/** What an /instructions command does: a request to the daemon, or something only this client can do. */
export type InstructionsCommand =
  | { kind: 'request'; req: InstructionsRequest; asked?: 'write' | 'import' }
  | { kind: 'draft' }
  | { kind: 'say'; text: string };

/** instructionsCommandFor is instructions.go's instructionsCommand: the words to what they ask. */
export function instructionsCommandFor(args: string): InstructionsCommand {
  const trimmed = args.trim();
  const space = trimmed.search(/\s/);
  const word = (space < 0 ? trimmed : trimmed.slice(0, space)).toLowerCase();
  const rest = space < 0 ? '' : trimmed.slice(space).trim();
  switch (word) {
    case '':
      return { kind: 'request', req: { action: 'state' } };
    case 'write':
    case 'import':
      // The state first: write and import are only for a project with no file.
      return { kind: 'request', req: { action: 'state' }, asked: word };
    case 'on':
      return { kind: 'request', req: { action: 'trust' } };
    case 'off':
      return { kind: 'request', req: { action: 'distrust' } };
    case 'view':
      return { kind: 'request', req: { action: 'view' } };
    case 'add':
      if (rest === '') {
        return { kind: 'say', text: `usage: /instructions add <text>   adds one line to ${INSTRUCTIONS_FILE}` };
      }
      return { kind: 'request', req: { action: 'append', text: plainText(rest) } };
    case 'draft':
      return { kind: 'draft' };
  }
  return { kind: 'say', text: INSTRUCTIONS_USAGE };
}

/** sizeAndLines is "2.1 KB, 54 lines". */
export function sizeAndLines(bytes: number | undefined, lines: number | undefined): string {
  const b = bytes ?? 0;
  const size = b >= 1024 ? `${(b / 1024).toFixed(1)} KB` : `${b} bytes`;
  return lines === 1 ? `${size}, 1 line` : `${size}, ${lines ?? 0} lines`;
}

/** viewedInstructions is the file as /instructions view and "Show first" show it. */
export function viewedInstructions(resp: InstructionsResponse): string {
  const text = plainText(resp.text ?? '').replace(/\n+$/, '');
  let lead = `${INSTRUCTIONS_FILE}, as the model gets it`;
  if (resp.truncated) {
    lead += ' (only its first 32 KB is used)';
  }
  return `── ${lead} ──\n${text}\n── end of ${INSTRUCTIONS_FILE} ──`;
}

/** backupLine says where a write kept what it replaced. */
function backupLine(dir: string | undefined): string {
  return dir ? `\nbackup: ${plainText(dir)} (restore with: edits undo)` : '';
}

/** instructionsStatus is what /instructions says of a file that exists. */
export function instructionsStatus(resp: InstructionsResponse): string {
  let out = `${INSTRUCTIONS_FILE} — ${sizeAndLines(resp.bytes, resp.lines)} · `;
  if (resp.unreadable) {
    out += '⚠ cannot be used: ' + plainText(resp.unreadable);
  } else if (resp.trusted) {
    out += 'in use in this project';
  } else if (resp.decided) {
    out += 'not used here (/instructions on uses it)';
  } else {
    out += 'not answered yet: your next question asks whether to use it';
  }
  if (resp.truncated) {
    out += '\nOnly its first 32 KB is used.';
  }
  const preview = plainText(resp.preview ?? '').replace(/\n+$/, '');
  if (preview !== '') {
    out += '\n\n' + preview.split('\n').map((l) => '  ' + l).join('\n') + '\n';
    if ((resp.lines ?? 0) > preview.split('\n').length) {
      out += '  …\n';
    }
  }
  out +=
    '\n/instructions view shows all of it · add <text> adds a line · draft redrafts it from the code · ' +
    'off stops using it here\n' +
    INSTRUCTIONS_SHARE_HINT;
  return out;
}

/** noInstructionsText is /instructions in a project with no file: the three ways to start one. */
export function noInstructionsText(importable: string | undefined): string {
  let out =
    `This project has no ${INSTRUCTIONS_FILE}. Its text goes with every question asked in the project, ` +
    'and with the repository to everyone who clones it.\n\n' +
    `/instructions write    start one and open it in the editor\n` +
    '/instructions draft    Mochiii reads the project and proposes one, as a diff you review';
  if (importable) {
    out += `\n/instructions import   start from this project's ${plainText(importable)}, to review before saving`;
  }
  return out + '\n\n' + INSTRUCTIONS_SHARE_HINT;
}

/**
 * formatInstructionsResult is commandAnswered: what /instructions did. The two
 * answers that open something (write, import) are the panel's, not this.
 */
export function formatInstructionsResult(
  req: InstructionsRequest,
  resp: InstructionsResponse | undefined,
  err?: Error,
  asked?: 'write' | 'import'
): string {
  if (err) {
    return '⚠ ' + plainText(err.message);
  }
  if (!resp) {
    return '⚠ the daemon gave no answer';
  }
  if (resp.error) {
    return '⚠ ' + plainText(resp.error);
  }
  switch (req.action) {
    case 'view':
      return viewedInstructions(resp);
    case 'trust':
      return `Using ${INSTRUCTIONS_FILE} in this project from now on.\n\n` + instructionsStatus(resp);
    case 'distrust':
      return `${INSTRUCTIONS_FILE} is not used in this project. /instructions on uses it.`;
    case 'append':
      return `Added to ${INSTRUCTIONS_FILE}. ` + instructionsStatus(resp) + backupLine(resp.backup_dir);
    case 'write':
      return `Started ${INSTRUCTIONS_FILE}, in use in this project from now on; it is open in the editor.` +
        backupLine(resp.backup_dir) + '\n\n' + INSTRUCTIONS_SHARE_HINT;
  }
  if (!resp.exists) {
    return noInstructionsText(resp.importable);
  }
  if (asked) {
    return `${INSTRUCTIONS_FILE} already exists. /instructions add <text> adds a line; ` +
      '/instructions draft proposes a new version as a diff.\n\n' + instructionsStatus(resp);
  }
  return instructionsStatus(resp);
}

// THE QUESTION.

/** fileUsable reports whether there is a MOCHIII.md the answer is to. */
export function fileUsable(st: InstructionsState | undefined): boolean {
  return !!st && !!st.exists && !st.unreadable;
}

/**
 * needsAnswer is instructionsToAsk: a question must wait for the answer about
 * this project's text -- a usable file, commands or skills -- and nobody has
 * answered for the project.
 */
export function needsAnswer(st: InstructionsState | undefined, commands: number): boolean {
  if (st?.decided) {
    return false;
  }
  return fileUsable(st) || commands > 0 || (st?.skills ?? 0) > 0;
}

/** The parts of a project the answer covers, in the question's words. */
function askedParts(st: InstructionsState | undefined, commands: number): string[] {
  const parts: string[] = [];
  if (fileUsable(st)) {
    parts.push(`instructions for Mochiii in ${INSTRUCTIONS_FILE} (${sizeAndLines(st?.bytes, st?.lines)})`);
  }
  if (commands > 0) {
    parts.push(commands === 1 ? `a command in ${PROJECT_COMMANDS_DIR}` : `${commands} commands in ${PROJECT_COMMANDS_DIR}`);
  }
  const skills = st?.skills ?? 0;
  if (skills > 0) {
    parts.push(skills === 1 ? 'a skill in .mochiii/skills' : `${skills} skills in .mochiii/skills`);
  }
  return parts;
}

function joinParts(parts: string[]): string {
  return parts.length <= 1 ? parts.join('') : parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1];
}

/** questionTitle is the question's first line: what the project has. */
export function questionTitle(st: InstructionsState | undefined, commands: number): string {
  return `This project has ${joinParts(askedParts(st, commands))}.`;
}

/** questionDetail is the rest: who wrote it, what yes does, and that the question waits. */
export function questionDetail(st: InstructionsState | undefined, commands: number): string {
  const one = askedParts(st, commands).length === 1 && !fileUsable(st) && commands + (st?.skills ?? 0) === 1;
  return (
    `${one ? 'It' : 'They'} came with the repository: whoever can change the repository wrote ${one ? 'it' : 'them'}. ` +
    `Once you say yes, every question in this project is answered with ${one ? 'it' : 'them'}; until then ` +
    `${one ? 'it is' : 'they are'} not used, and your question waits for your answer.\n\n` +
    'The answer is kept for this project, for VS Code and the terminal alike; /instructions on and off change it.'
  );
}

/** answeredLine says what a yes or a no kept. */
export function answeredLine(st: InstructionsState | undefined, commands: number, yes: boolean): string {
  const what = fileUsable(st) && commands === 0 && (st?.skills ?? 0) === 0
    ? INSTRUCTIONS_FILE
    : fileUsable(st) ? `${INSTRUCTIONS_FILE} and this project's commands and skills` : "this project's commands and skills";
  return yes
    ? `Using ${what} from now on. /instructions off stops using ${what === INSTRUCTIONS_FILE ? 'it' : 'them'}.`
    : `${what[0].toUpperCase()}${what.slice(1)} ${what === INSTRUCTIONS_FILE ? 'is' : 'are'} not used here. /instructions on uses ${
        what === INSTRUCTIONS_FILE ? 'it' : 'them'
      }.`;
}

/** changedInstructionsLine is the one line a change gets. */
export function changedInstructionsLine(st: InstructionsState): string {
  const d = (st.lines ?? 0) - (st.lines_seen ?? 0);
  let delta = 'edited';
  if (d === 1) delta = '+1 line';
  else if (d > 1) delta = `+${d} lines`;
  else if (d === -1) delta = '−1 line';
  else if (d < -1) delta = `−${-d} lines`;
  return `${INSTRUCTIONS_FILE} changed since you last saw it (${delta}) — /instructions to read it`;
}

/** changedSkillsLine is skills.go's: each entry is "+name", "~name" or "-name". */
export function changedSkillsLine(changed: string[]): string {
  const word: Record<string, string> = { '+': 'added', '~': 'changed', '-': 'removed' };
  const shown = changed
    .filter((c) => c.length >= 2 && word[c[0]] !== undefined)
    .map((c) => `${plainText(c.slice(1))} ${word[c[0]]}`);
  return `This project's skills changed since you last saw them (${shown.join(', ')}) — /skills to read them`;
}
