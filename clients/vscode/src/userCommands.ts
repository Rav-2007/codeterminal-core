// YOUR OWN COMMANDS, FROM .md FILES, in VS Code (roadmap C2b).
//
// MIRRORED FROM clients/tui/usercommands.go, which has the whole design in its
// header. In short: `.mochiii/commands/fix-lint.md` in a project is /fix-lint
// there, `~/.mochiii/commands/standup.md` is /standup everywhere, and a
// sub-folder is a prefix (`db/migrate.md` is /db:migrate). `$ARGUMENTS` in the
// body is what was typed after the name, and `$1` … `$9` its words.
//
// A COMMAND FILE CAN NARROW A TURN, NEVER WIDEN IT. Its front matter may say
// what it is for (description, argument-hint), ask for plan mode (`mode: plan`)
// or for the reasoning tier (`kind: reason`). Any other mode or kind is refused
// when the file is read; Claude Code's allowed-tools and model are reported and
// ignored. The body is sent as text, so a "!`command`" in it is never run.
//
// A PROJECT'S COMMANDS COME WITH A CLONE, so they wait for the one answer about
// the project (instructionsGate.ts): hidden until the user says yes. The user's
// own are always offered. A built-in always keeps its name, and the user's own
// command keeps a name the project's also uses.
//
// THE FILES ARE READ HERE WITHOUT FOLLOWING A LINK: no folder on the way to them
// may be one, a linked file is listed as skipped, and each file is opened with
// O_NOFOLLOW and checked to be a plain file of at most 16 KB. The Go client does
// the same inside an os.Root.

import * as fs from 'fs';
import * as path from 'path';

import { PROJECT_COMMANDS_DIR } from './daemonClient';
import { plainText } from './plainText';

export const MAX_USER_COMMANDS_PER_SOURCE = 64;
export const MAX_USER_COMMAND_BYTES = 16 << 10;
export const MAX_USER_COMMAND_NAME_LEN = 64;
/** How deep, and how many entries, one folder's walk looks at. */
const MAX_WALK_DEPTH = 8;
const MAX_WALK_ENTRIES = 2000;

export const SOURCE_PROJECT = 'project';
export const SOURCE_PERSONAL = 'yours';
/** Under ~/.mochiii. */
export const PERSONAL_COMMANDS_DIR = 'commands';
export const PERSONAL_COMMANDS_SHOWN = '~/.mochiii/commands';
export const CLAUDE_COMMANDS_DIR = '.claude/commands';

const NAME_PATTERN = /^[a-z0-9_-]+(:[a-z0-9_-]+)*$/;

export interface UserCommand {
  /** Without the slash: "fix-lint", "db:migrate". */
  name: string;
  source: typeof SOURCE_PROJECT | typeof SOURCE_PERSONAL;
  /** As shown: ".mochiii/commands/fix-lint.md", "~/.mochiii/commands/standup.md". */
  file: string;
  desc: string;
  argHint: string;
  /** '' or 'plan'. */
  mode: string;
  /** '' or 'reason'. */
  kind: string;
  body: string;
  /** What was ignored in it, in words. */
  notes: string[];
}

export interface UserCommandSkip {
  file: string;
  why: string;
}

export interface UserCommandSet {
  project: UserCommand[];
  personal: UserCommand[];
  skipped: UserCommandSkip[];
  /** A name that was taken: by a built-in, or (for the project's) by one of yours. */
  clashes: UserCommandSkip[];
}

export const EMPTY_SET: UserCommandSet = { project: [], personal: [], skipped: [], clashes: [] };

/** A command's name from its path under the folder: "db/migrate.md" is "db:migrate". */
export function userCommandName(rel: string): string | undefined {
  const name = rel.slice(0, rel.length - path.posix.extname(rel).length).split('/').join(':');
  if (name.length > MAX_USER_COMMAND_NAME_LEN || !NAME_PATTERN.test(name)) {
    return undefined;
  }
  return name;
}

/**
 * parseUserCommand reads a command file's front matter and body. why is the
 * reason it is not a command; absent when it is one.
 */
export function parseUserCommand(
  name: string,
  source: UserCommand['source'],
  file: string,
  data: Buffer,
): { cmd?: UserCommand; why?: string } {
  let text: string;
  try {
    text = new TextDecoder('utf-8', { fatal: true }).decode(data);
  } catch {
    return { why: 'not UTF-8 text' };
  }
  text = text.split('\r\n').join('\n');
  const c: UserCommand = { name, source, file, desc: '', argHint: '', mode: '', kind: '', body: '', notes: [] };
  if (text.startsWith('---\n')) {
    const lines = text.slice(4).split('\n');
    const end = lines.findIndex((l) => l.replace(/[ \t]+$/, '') === '---');
    if (end < 0) {
      return { why: 'its front matter (between --- lines) is never closed' };
    }
    text = lines.slice(end + 1).join('\n');
    for (const line of lines.slice(0, end)) {
      const t = line.trim();
      if (t === '' || t.startsWith('#')) {
        continue;
      }
      const colon = line.indexOf(':');
      if (colon < 0) {
        c.notes.push(`front matter line ${JSON.stringify(t)} is not key: value, so it is ignored`);
        continue;
      }
      const key = line.slice(0, colon).trim();
      const value = trimQuotes(line.slice(colon + 1).trim());
      switch (key) {
        case 'description':
          c.desc = value;
          break;
        case 'argument-hint':
          c.argHint = value;
          break;
        case 'mode':
          if (value.toLowerCase() === 'plan') {
            c.mode = 'plan';
          } else if (value !== '') {
            return { why: `mode: ${value} would widen what a turn may do; a command may ask only for plan` };
          }
          break;
        case 'kind':
          if (value.toLowerCase() === 'reason') {
            c.kind = 'reason';
          } else if (value !== '') {
            return { why: `kind: ${value} is not one this client sends; a command may ask only for reason` };
          }
          break;
        case 'allowed-tools':
        case 'model':
          c.notes.push(`${key} is not supported here, so it is ignored: tools and models are yours to choose`);
          break;
        default:
          c.notes.push(`front matter key ${key} is not known, so it is ignored`);
      }
    }
  }
  c.body = text.trim();
  if (c.body === '') {
    return { why: 'its body is empty: there is no prompt to send' };
  }
  if (c.body.includes('!`')) {
    c.notes.push('a !`command` in it is sent as text, never run');
  }
  return { cmd: c };
}

/** Go's strings.Trim(value, `"'`): every quote at either end. */
function trimQuotes(s: string): string {
  return s.replace(/^["']+/, '').replace(/["']+$/, '');
}

/** The prompt the command sends for what was typed after its name. */
export function expandUserCommand(c: UserCommand, typed: string): string {
  const args = typed.trim();
  const words = splitCommandWords(args);
  let placeholders = c.body.includes('$ARGUMENTS');
  let out = c.body.split('$ARGUMENTS').join(args);
  for (let i = 9; i >= 1; i--) {
    // $9 before $1, so "$1" is never read inside "$10".
    const key = `$${i}`;
    if (out.includes(key)) {
      placeholders = true;
      out = out.split(key).join(i <= words.length ? words[i - 1] : '');
    }
  }
  // A body that names no argument still gets what was typed, after it.
  if (!placeholders && args !== '') {
    out += '\n\n' + args;
  }
  return out;
}

/** Typed arguments as words, a quoted stretch being one: `"a b" c` is [a b] [c]. */
export function splitCommandWords(s: string): string[] {
  const words: string[] = [];
  let cur = '';
  let quote = '';
  let inWord = false;
  for (const r of s) {
    if (quote !== '' && r === quote) {
      quote = '';
    } else if (quote !== '') {
      cur += r;
    } else if (r === '"' || r === "'") {
      quote = r;
      inWord = true;
    } else if (r === ' ' || r === '\t') {
      if (inWord) {
        words.push(cur);
        cur = '';
        inWord = false;
      }
    } else {
      cur += r;
      inWord = true;
    }
  }
  if (inWord) {
    words.push(cur);
  }
  return words;
}

/**
 * realFolder reports whether base/rel is a folder reached through no link:
 * every part below base is looked at, not followed. base itself may be one (a
 * project opened through a link, a linked ~/.mochiii), as for Go's os.OpenRoot.
 */
export function realFolder(base: string, rel: string): boolean {
  let at = base;
  try {
    if (!fs.statSync(at).isDirectory()) {
      return false;
    }
    for (const part of rel.split('/')) {
      at = path.join(at, part);
      const st = fs.lstatSync(at);
      if (st.isSymbolicLink() || !st.isDirectory()) {
        return false;
      }
    }
  } catch {
    return false;
  }
  return true;
}

/** readBounded reads a plain file without following a link, refusing one over max. */
export function readBounded(file: string, max: number): { data?: Buffer; why?: string } {
  let fd: number;
  try {
    fd = fs.openSync(file, fs.constants.O_RDONLY | (fs.constants.O_NOFOLLOW ?? 0));
  } catch {
    return { why: 'cannot be read' };
  }
  try {
    const st = fs.fstatSync(fd);
    if (!st.isFile()) {
      return { why: 'not a plain file' };
    }
    if (st.size > max) {
      return { why: `over ${max >> 10} KB` };
    }
    const buf = Buffer.alloc(max + 1);
    let got = 0;
    for (;;) {
      const n = fs.readSync(fd, buf, got, buf.length - got, null);
      if (n === 0) break;
      got += n;
      if (got > max) {
        return { why: 'cannot be read whole' };
      }
    }
    return { data: buf.subarray(0, got) };
  } catch {
    return { why: 'cannot be read' };
  } finally {
    fs.closeSync(fd);
  }
}

/**
 * walkMarkdown lists the .md files under base/dir as paths relative to dir,
 * sorted, with the linked ones (and anything else not a plain file) apart. A
 * link to a folder is not followed either. Bounded.
 */
export function walkMarkdown(base: string, dir: string): { files: string[]; linked: string[] } {
  const files: string[] = [];
  const linked: string[] = [];
  if (!realFolder(base, dir)) {
    return { files, linked };
  }
  let seen = 0;
  const walk = (abs: string, rel: string, depth: number): void => {
    if (depth > MAX_WALK_DEPTH || seen > MAX_WALK_ENTRIES) {
      return;
    }
    let entries: fs.Dirent[];
    try {
      entries = fs.readdirSync(abs, { withFileTypes: true });
    } catch {
      return;
    }
    for (const e of entries) {
      if (++seen > MAX_WALK_ENTRIES) {
        return;
      }
      const relName = rel ? `${rel}/${e.name}` : e.name;
      if (e.isDirectory()) {
        walk(path.join(abs, e.name), relName, depth + 1);
      } else if (path.extname(e.name).toLowerCase() === '.md') {
        (e.isFile() ? files : linked).push(relName);
      }
    }
  };
  walk(path.join(base, ...dir.split('/')), '', 0);
  // Byte order, as Go's sort.Strings: the 65th command is the same one in both clients.
  const byBytes = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);
  return { files: files.sort(byBytes), linked: linked.sort(byBytes) };
}

/** readCommandFolder reads every *.md under base/dir as one source. */
export function readCommandFolder(
  base: string,
  dir: string,
  source: UserCommand['source'],
  display: string,
): { cmds: UserCommand[]; skips: UserCommandSkip[] } {
  const cmds: UserCommand[] = [];
  const skips: UserCommandSkip[] = [];
  const { files, linked } = walkMarkdown(base, dir);
  for (const rel of linked) {
    skips.push({ file: `${display}/${rel}`, why: 'not a plain file (a link is not followed)' });
  }
  for (const rel of files) {
    const shown = `${display}/${rel}`;
    if (cmds.length >= MAX_USER_COMMANDS_PER_SOURCE) {
      skips.push({ file: shown, why: `over ${MAX_USER_COMMANDS_PER_SOURCE} commands in one folder` });
      continue;
    }
    const name = userCommandName(rel);
    if (!name) {
      skips.push({ file: shown, why: 'a name may hold only a-z, 0-9, - and _ (a folder makes a prefix, as db:migrate)' });
      continue;
    }
    const read = readBounded(path.join(base, ...dir.split('/'), ...rel.split('/')), MAX_USER_COMMAND_BYTES);
    if (!read.data) {
      skips.push({ file: shown, why: read.why ?? 'cannot be read' });
      continue;
    }
    const parsed = parseUserCommand(name, source, shown, read.data);
    if (!parsed.cmd) {
      skips.push({ file: shown, why: parsed.why ?? 'not a command' });
      continue;
    }
    cmds.push(parsed.cmd);
  }
  return { cmds, skips };
}

/**
 * readUserCommands reads the project's folder and the user's own. isBuiltin
 * says whether a name is one of this client's commands, which keeps it.
 */
export function readUserCommands(projectRoot: string, home: string, isBuiltin: (name: string) => boolean): UserCommandSet {
  const set: UserCommandSet = { project: [], personal: [], skipped: [], clashes: [] };
  if (projectRoot) {
    const r = readCommandFolder(projectRoot, PROJECT_COMMANDS_DIR, SOURCE_PROJECT, PROJECT_COMMANDS_DIR);
    set.project = r.cmds;
    set.skipped.push(...r.skips);
  }
  if (home) {
    const r = readCommandFolder(path.join(home, '.mochiii'), PERSONAL_COMMANDS_DIR, SOURCE_PERSONAL, PERSONAL_COMMANDS_SHOWN);
    set.personal = r.cmds;
    set.skipped.push(...r.skips);
  }
  // A built-in keeps its name; the file that wanted it is listed instead.
  const keep = (list: UserCommand[]): UserCommand[] =>
    list.filter((c) => {
      if (isBuiltin(c.name)) {
        set.clashes.push({ file: c.file, why: `/${c.name} is a built-in command` });
        return false;
      }
      return true;
    });
  set.project = keep(set.project);
  set.personal = keep(set.personal);
  // The user's own command keeps a name a project's also uses.
  const mine = new Set(set.personal.map((c) => c.name));
  set.project = set.project.filter((c) => {
    if (mine.has(c.name)) {
      set.clashes.push({ file: c.file, why: `/${c.name} is also one of yours, which wins` });
      return false;
    }
    return true;
  });
  return set;
}

/** The commands a / may run now: the user's own, and the project's once trusted. */
export function offeredUserCommands(set: UserCommandSet, projectTrusted: boolean): UserCommand[] {
  const out = [...set.personal, ...(projectTrusted ? set.project : [])];
  return out.sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

/** The command as the / menu and /help list it (usercommands.go slashDef). */
export function userCommandSummary(c: UserCommand): string {
  let summary = c.source + ' · ' + (c.desc !== '' ? c.desc : 'from ' + c.file);
  if (c.argHint !== '') {
    summary += '  ' + c.argHint;
  }
  return plainText(summary);
}

/** How much of each command's prompt "Show first" shows; the file has the rest. */
export const SHOWN_COMMAND_LINES = 40;

/** The project's commands as "Show first" shows them: file, mode and prompt. */
export function projectCommandsShown(cmds: UserCommand[]): string {
  const out = [`── this project's commands (${PROJECT_COMMANDS_DIR}/) ──`];
  for (const c of cmds) {
    out.push(`/${c.name}  from ${plainText(c.file)}${c.mode ? `  [mode: ${c.mode}]` : ''}`);
    const lines = plainText(c.body).split('\n');
    for (const l of lines.slice(0, SHOWN_COMMAND_LINES)) {
      out.push('    ' + l);
    }
    if (lines.length > SHOWN_COMMAND_LINES) {
      out.push(`    … ${lines.length - SHOWN_COMMAND_LINES} more line(s) in the file`);
    }
  }
  out.push('── end of the commands ──');
  return out.join('\n');
}

/** /help's group for the offered commands (usercommands.go formatUserCommandsHelp). */
export function formatUserCommandsHelp(set: UserCommandSet, projectTrusted: boolean): string {
  const cmds = offeredUserCommands(set, projectTrusted);
  const hidden = set.project.length > 0 && !projectTrusted;
  if (cmds.length === 0 && !hidden) {
    return '';
  }
  const out = ['', 'your commands:'];
  for (const c of cmds) {
    out.push(`  /${c.name.padEnd(12)} ${userCommandSummary(c)}`);
  }
  if (hidden) {
    out.push("  (this project's commands are offered once you say yes for the project: /commands)");
  }
  return '\n\n' + out.slice(1).join('\n');
}

/** The name and what follows it in "/name args", when the name could be a command's. */
export function userCommandLine(text: string): { name: string; args: string } | undefined {
  const t = text.trim();
  if (!t.startsWith('/')) {
    return undefined;
  }
  const body = t.slice(1);
  const space = body.search(/[ \t]/);
  const name = space < 0 ? body : body.slice(0, space);
  if (name.length > MAX_USER_COMMAND_NAME_LEN || !NAME_PATTERN.test(name)) {
    return undefined;
  }
  return { name, args: space < 0 ? '' : body.slice(space + 1).trim() };
}
