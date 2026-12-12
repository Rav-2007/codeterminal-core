// /commands in VS Code (roadmap C2b): your commands and this project's, and
// /commands new, share and import.
//
// MIRRORED FROM clients/tui/usercommands.go (commandsCommand, commandsListing,
// newUserCommand, shareProjectCommands, importClaudeCommands) and
// editapply/gitignore.go (allowIn), with the same words. Every file written
// here is new (never over one that is there) and is reached through no link;
// the one file rewritten, .gitignore, is refused when it is a link.

import * as fs from 'fs';
import * as path from 'path';

import { PROJECT_COMMANDS_DIR, INSTRUCTIONS_FILE } from './daemonClient';
import { plainText } from './plainText';
import { runGitCheckIgnore } from './safeGit';
import {
  CLAUDE_COMMANDS_DIR,
  MAX_USER_COMMAND_BYTES,
  MAX_USER_COMMANDS_PER_SOURCE,
  PERSONAL_COMMANDS_DIR,
  PERSONAL_COMMANDS_SHOWN,
  UserCommand,
  UserCommandSet,
  readBounded,
  realFolder,
  userCommandName,
  walkMarkdown,
} from './userCommands';

export const COMMANDS_USAGE =
  '/commands                  your commands and this project\'s, and what was skipped\n' +
  '/commands new <name>       write a project command to fill in (/commands new --mine <name>: one of yours)\n' +
  '/commands share            let git see .mochiii/commands/, so the project\'s commands can be committed\n' +
  '/commands import           copy this project\'s .claude/commands/ here, to read and keep';

/** What /commands new writes. */
export const COMMAND_TEMPLATE = `---
description: what this command does, in a few words
argument-hint: <what to type after the name>
---
Write the prompt here. $ARGUMENTS is everything typed after the command's name,
and $1, $2 ... are its words ("quoted words" count as one).
`;

/** What /commands needs from the panel: the folders' commands, read again, and the answer about the project. */
export interface CommandsHost {
  readonly workspace: string;
  /** The home folder, '' when the system will not say. */
  readonly homeDir: string;
  /** Reads both folders again (and the / menu follows), and says whether the project's are offered. */
  userCommands(): { set: UserCommandSet; trusted: boolean };
  /** Whether a name is a built-in command, which keeps it. */
  isBuiltin(name: string): boolean;
}

/** /commands and its words. */
export async function commandsCommand(host: CommandsHost, args: string): Promise<string> {
  const trimmed = args.trim();
  const space = trimmed.indexOf(' ');
  const word = (space < 0 ? trimmed : trimmed.slice(0, space)).toLowerCase();
  const rest = space < 0 ? '' : trimmed.slice(space + 1).trim();
  switch (word) {
    case '':
      return commandsListing(host);
    case 'new':
      return newUserCommand(host, rest);
    case 'share':
      return shareProjectCommands(host.workspace);
    case 'import':
      return importClaudeCommands(host);
  }
  return COMMANDS_USAGE;
}

/** What /commands says. */
export async function commandsListing(host: CommandsHost): Promise<string> {
  const { set, trusted } = host.userCommands();
  const out: string[] = ['Your commands (/name runs one; a built-in keeps its name):'];
  const list = (title: string, cmds: UserCommand[], offered: boolean): void => {
    out.push('', title);
    if (cmds.length === 0) {
      out.push('  none');
      return;
    }
    for (const c of cmds) {
      let line = c.desc;
      if (c.argHint) line += '  ' + c.argHint;
      if (c.mode) line += `  [mode: ${c.mode}]`;
      if (c.kind) line += `  [kind: ${c.kind}]`;
      out.push(`  /${c.name.padEnd(16)} ${plainText(line)}${offered ? '' : ' (not offered yet)'}`);
      for (const n of c.notes) {
        out.push(`  ${''.padEnd(17)} ⚠ ${plainText(n)}`);
      }
    }
  };
  list(`this project's (${PROJECT_COMMANDS_DIR}/)`, set.project, trusted);
  list(`yours (${PERSONAL_COMMANDS_SHOWN}/)`, set.personal, true);
  if (set.project.length > 0 && !trusted) {
    out.push(
      '',
      `This project's commands are offered once you say yes to this project's ${INSTRUCTIONS_FILE} and commands: you are asked at your next question, or /instructions on.`,
    );
  }
  const notCommands = [...set.skipped, ...set.clashes];
  if (notCommands.length > 0) {
    out.push('', 'not commands:');
    for (const s of notCommands) {
      out.push(`  ${plainText(s.file)}: ${plainText(s.why)}`);
    }
  }
  const hidden = plainText(await runGitCheckIgnore(host.workspace, set.project.map((c) => c.file)));
  if (hidden) {
    out.push('', `⚠ git does not see ${hidden}: /commands share lets it, so the commands can be committed.`);
  }
  out.push('', COMMANDS_USAGE);
  return out.join('\n');
}

/** /commands new: a command to fill in, in the project or with --mine in your own folder. Never overwrites. */
export function newUserCommand(host: CommandsHost, args: string): string {
  let mine = false;
  let rest = args;
  if (rest.startsWith('--mine')) {
    mine = true;
    rest = rest.slice('--mine'.length).trim();
  }
  const name = rest.trim().toLowerCase().replace(/^\//, '');
  const relFile = name.split(':').join('/') + '.md';
  if (name === '' || !userCommandName(relFile)) {
    return 'usage: /commands new <name>   (a-z, 0-9, - and _; db:migrate makes a db folder)';
  }
  if (host.isBuiltin(name)) {
    return `/${name} is a built-in command, which would keep its name; choose another`;
  }
  let base = host.workspace;
  let dir = PROJECT_COMMANDS_DIR;
  let shown = PROJECT_COMMANDS_DIR;
  if (!base && !mine) {
    return 'No folder is open, so there is no project to write a command in (/commands new --mine <name> writes one of yours).';
  }
  if (mine) {
    if (!host.homeDir) {
      return '⚠ the system does not say where your home folder is';
    }
    base = path.join(host.homeDir, '.mochiii');
    dir = PERSONAL_COMMANDS_DIR;
    shown = PERSONAL_COMMANDS_SHOWN;
    try {
      fs.mkdirSync(base, { recursive: true, mode: 0o700 });
    } catch (err) {
      return '⚠ ' + plainText((err as Error).message);
    }
  }
  const rel = `${dir}/${relFile}`;
  try {
    writeNewInRoot(base, rel, Buffer.from(COMMAND_TEMPLATE));
  } catch (err) {
    return '⚠ ' + plainText((err as Error).message);
  }
  const shownFile = `${shown}/${relFile}`;
  const { trusted } = host.userCommands();
  if (mine) {
    return `Wrote ${shownFile}. Fill it in; then /${name} runs it, in every project.`;
  }
  let msg = `Wrote ${shownFile}. Fill it in; then /${name} runs it in this project.`;
  msg += '\n' + shareProjectCommands(host.workspace);
  if (!trusted) {
    msg += '\nThis project\'s commands are offered once you say yes for the project (asked at your next question, or /instructions on).';
  }
  return msg;
}

/**
 * writeNewInRoot creates rel inside base, folders and all, and fails if it is
 * there. No folder below base may be a link (each is made or looked at, never
 * followed), and the file is opened O_EXCL, which a link in its place fails.
 */
export function writeNewInRoot(base: string, rel: string, data: Buffer): void {
  const parts = rel.split('/');
  if (parts.some((p) => p === '' || p === '.' || p === '..')) {
    throw new Error(`${rel} is not a name inside the folder`);
  }
  if (!fs.statSync(base).isDirectory()) {
    throw new Error(`${base} is not a folder`);
  }
  let at = base;
  for (const part of parts.slice(0, -1)) {
    at = path.join(at, part);
    try {
      fs.mkdirSync(at, { mode: 0o755 });
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== 'EEXIST') throw err;
    }
    const st = fs.lstatSync(at);
    if (st.isSymbolicLink() || !st.isDirectory()) {
      throw new Error(`${path.relative(base, at).split(path.sep).join('/')} is not a folder (a link is not followed)`);
    }
  }
  let fd: number;
  try {
    fd = fs.openSync(
      path.join(at, parts[parts.length - 1]),
      fs.constants.O_WRONLY | fs.constants.O_CREAT | fs.constants.O_EXCL | (fs.constants.O_NOFOLLOW ?? 0),
      0o644,
    );
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === 'EEXIST') {
      throw new Error(`${rel} already exists; edit it instead`);
    }
    throw err;
  }
  try {
    fs.writeSync(fd, data);
  } finally {
    fs.closeSync(fd);
  }
}

// LETTING GIT SEE .mochiii/commands/ AND NOTHING ELSE OF .mochiii/
// (editapply/gitignore.go): git cannot re-include a file under an ignored
// directory, so Mochiii's own `.mochiii/` line becomes `.mochiii/*` and the
// exception. Only a line that is exactly `.mochiii/` is touched.
const MOCHIII_IGNORE_LINE = '.mochiii/';
const MOCHIII_CONTENTS_LINE = '.mochiii/*';
export const MOCHIII_COMMANDS_LINE = '!.mochiii/commands/';
export const MOCHIII_SKILLS_LINE = '!.mochiii/skills/';
/** editapply.MaxEditFileBytes: the most of a .gitignore that is read. */
const MAX_GITIGNORE_BYTES = 16 << 20;

/** allowInGitignore is editapply's allowIn: the rewrite, on a .gitignore's text. */
export function allowInGitignore(text: string, exception: string): { text: string; changed: boolean } {
  const eol = text.includes('\r\n') ? '\r\n' : '\n';
  const lines = text.split('\n').map((l) => (l.endsWith('\r') ? l.slice(0, -1) : l));
  // A file ending in a newline splits into a last empty element: not a line.
  let last = lines.length;
  if (last > 0 && lines[last - 1] === '') {
    last--;
  }
  let out: string[] = [];
  let sawContents = false;
  let sawException = false;
  let changed = false;
  for (const line of lines.slice(0, last)) {
    const t = line.trim();
    if (t === MOCHIII_IGNORE_LINE) {
      out.push(MOCHIII_CONTENTS_LINE, exception);
      sawContents = sawException = changed = true;
      continue;
    }
    if (t === MOCHIII_CONTENTS_LINE) sawContents = true;
    if (t === exception) sawException = true;
    out.push(line);
  }
  if (!sawContents) {
    out.push(MOCHIII_CONTENTS_LINE, exception);
    changed = true;
  } else if (!sawException) {
    // `.mochiii/*` without the exception: add it after the last such line.
    for (let i = out.length - 1; i >= 0; i--) {
      if (out[i].trim() === MOCHIII_CONTENTS_LINE) {
        out = [...out.slice(0, i + 1), exception, ...out.slice(i + 1)];
        break;
      }
    }
    changed = true;
  }
  if (!changed) {
    return { text, changed: false };
  }
  return { text: out.join(eol) + eol, changed: true };
}

/**
 * allowInProjectGitignore rewrites the project's .gitignore with
 * allowInGitignore: refused when it is a link or not a plain file, and
 * replaced by way of a new file renamed over it.
 */
export function allowInProjectGitignore(projectRoot: string, exception: string): boolean {
  if (!projectRoot) {
    throw new Error('no folder is open');
  }
  const file = path.join(projectRoot, '.gitignore');
  let text = '';
  let mode = 0o644;
  let st: fs.Stats | undefined;
  try {
    st = fs.lstatSync(file);
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== 'ENOENT') throw err;
  }
  if (st) {
    if (st.isSymbolicLink()) throw new Error('.gitignore is a symlink; refusing to write through it');
    if (!st.isFile()) throw new Error('.gitignore is not a regular file');
    mode = st.mode & 0o777;
    const read = readBounded(file, MAX_GITIGNORE_BYTES);
    if (!read.data) throw new Error(`.gitignore: ${read.why}`);
    text = read.data.toString('utf8');
  }
  const r = allowInGitignore(text, exception);
  if (!r.changed) {
    return false;
  }
  const tmp = file + '.mochiii-tmp';
  const fd = fs.openSync(tmp, fs.constants.O_WRONLY | fs.constants.O_CREAT | fs.constants.O_EXCL | (fs.constants.O_NOFOLLOW ?? 0), mode);
  try {
    try {
      fs.writeSync(fd, r.text);
    } finally {
      fs.closeSync(fd);
    }
    fs.renameSync(tmp, file);
  } catch (err) {
    fs.rmSync(tmp, { force: true });
    throw err;
  }
  return true;
}

/** /commands share, and what /commands new adds: says what it did. */
export function shareProjectCommands(projectRoot: string): string {
  try {
    if (allowInProjectGitignore(projectRoot, MOCHIII_COMMANDS_LINE)) {
      return '.gitignore now ignores what is in .mochiii/ except .mochiii/commands/, so the project\'s commands can be committed.';
    }
    return '.gitignore already lets git see .mochiii/commands/.';
  } catch (err) {
    return '⚠ .gitignore was not changed: ' + plainText((err as Error).message);
  }
}

/**
 * /commands import copies the project's .claude/commands/*.md into
 * .mochiii/commands/ for the user to read and keep: never over a file that is
 * there, never through a link, and never into a turn.
 */
export function importClaudeCommands(host: CommandsHost): string {
  const root = host.workspace;
  if (!root) {
    return 'No folder is open, so there is no project to copy commands from.';
  }
  const copied: string[] = [];
  const skipped: string[] = [];
  const { files, linked } = realFolder(root, CLAUDE_COMMANDS_DIR) ? walkMarkdown(root, CLAUDE_COMMANDS_DIR) : { files: [], linked: [] };
  for (const rel of linked) {
    skipped.push(`${rel}: not a plain file (a link is not followed)`);
  }
  for (const rel of files) {
    if (copied.length >= MAX_USER_COMMANDS_PER_SOURCE) {
      skipped.push(`${rel}: over the limit of one folder`);
      continue;
    }
    const read = readBounded(path.join(root, ...CLAUDE_COMMANDS_DIR.split('/'), ...rel.split('/')), MAX_USER_COMMAND_BYTES);
    if (!read.data) {
      skipped.push(`${rel}: ${read.why}`);
      continue;
    }
    try {
      writeNewInRoot(root, `${PROJECT_COMMANDS_DIR}/${rel}`, read.data);
    } catch (err) {
      skipped.push(`${rel}: ${(err as Error).message}`);
      continue;
    }
    copied.push(rel);
  }
  if (copied.length + skipped.length === 0) {
    return 'This project has no .claude/commands/*.md to copy.';
  }
  host.userCommands();
  const out = [`Copied ${copied.length} file(s) from .claude/commands/ to ${PROJECT_COMMANDS_DIR}/:`];
  for (const c of copied) out.push('  ' + plainText(c));
  for (const s of skipped) out.push('  not copied: ' + plainText(s));
  out.push('Read them before you use them: /commands lists them, with what in them is not supported here.');
  out.push(shareProjectCommands(root));
  return out.join('\n');
}
