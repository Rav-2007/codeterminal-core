// /skills in VS Code (roadmap C2c): list them, run one, write one, import,
// add one from GitHub, and let git see the project's.
//
// MIRRORED FROM clients/tui/skills.go, with the same words. The daemon reads
// skills (daemon/skills.go): it lists them, decides which scripts could run,
// fetches one from GitHub and reads it with its own parser. This client shows
// what it says, writes the new files the user asked for (never over a skill
// that is there, through no link), and, for /skills add, only after the user
// read the fetched skill and said yes.
//
// RUNNING ONE IS THE ONLY WAY A SKILL NARROWS A TURN: /skills <name> <request>
// sends the request with the skill named (protocol.PromptExtras.Skill), and the
// daemon gives the turn only the tools its allowed-tools names.

import * as fs from 'fs';
import * as path from 'path';

import { InstructionsRequest, InstructionsResponse, PROJECT_SKILLS_DIR, SkillFetch, SkillInfo } from './daemonClient';
import { MOCHIII_SKILLS_LINE, allowInProjectGitignore, writeNewInRoot } from './commandsCommand';
import { plainText } from './plainText';
import { readBounded, realFolder } from './userCommands';

export const SKILLS_USAGE =
  '/skills                     your skills and this project\'s, and any that are not used\n' +
  '/skills <name> <request>    run one for this request: the turn has only the tools its allowed-tools names\n' +
  '/skills new <name>          write a project skill to fill in (/skills new --mine <name>: one of yours)\n' +
  '/skills add <github link>   fetch a skill, show it, and add it to the project if you say yes (--mine: to yours)\n' +
  '/skills import              copy this project\'s .claude/skills/ here (--mine: your ~/.claude/skills/ into yours)\n' +
  '/skills share               let git see .mochiii/skills/, so the project\'s skills can be committed';

/** What /skills new writes; %s is the name, twice. */
export const SKILL_TEMPLATE = `---
name: %s
description: When Mochiii should use this skill, in one sentence: name the files, commands or kind of task it is for.
# allowed-tools: read_file, grep    (optional: when you run it with /skills %s, the turn has only these)
---
Write down what is SPECIFIC to this project, the things the model cannot guess or look up: names, numbers,
conventions, the exact commands, and the order of the steps. Then the checks, and what done looks like.

Put a job's deterministic part in a script beside this file (scripts/check.py, .js or .sh) and say when to
run it: the model runs it with run_skill_script, in a sandbox without network, each run yours to approve.
Other files in this folder are references the model can open as text.
`;

/** A skill's name, as the daemon reads it (daemon/skills.go). */
export const SKILL_NAME_PATTERN = /^[a-z0-9][a-z0-9-]{0,63}$/;

export const CLAUDE_SKILLS_DIR = '.claude/skills';
export const PERSONAL_SKILLS_REL = '.mochiii/skills';
export const MAX_SKILL_IMPORT_FILES = 32;
export const MAX_SKILL_IMPORT_BYTES = 32 << 10;
export const MAX_SKILLS_IMPORTED = 64;
export const MAX_SKILL_FOLDERS_WALKED = 512;
export const SKILL_FILE = 'SKILL.md';

/** The terminal's errors for a daemon that cannot do these. */
export const DAEMON_PREDATES_SKILLS = '⚠ the Mochiii service answering here predates skills: update it, or restart it after updating';
export const DAEMON_CANNOT_FETCH = '⚠ the Mochiii service answering here cannot fetch skills: update it, or restart it after updating';

/** What /skills needs from the panel. */
export interface SkillsHost {
  readonly workspace: string;
  /** The home folder, '' when the system will not say. */
  readonly homeDir: string;
  /** The daemon's answer to an instructions request (skills, skill_fetch). */
  instructions(req: InstructionsRequest): Promise<InstructionsResponse>;
  /** Whether the daemon answering here reads skills (its handshake's "skills"). */
  skillsSupported(): Promise<boolean>;
  /** Sends request as a question with the skill named; shown is what the chat shows. */
  startSkillTurn(skill: string, request: string, shown: string): void;
  /**
   * Shows the fetched skill's review for reading and asks whether to add it:
   * true only for a yes; closing it answers no.
   */
  askSkillAdd(review: string, question: string): Promise<boolean>;
}

/** /skills and its words. '' when a turn was started. */
export async function skillsCommand(host: SkillsHost, args: string): Promise<string> {
  if (!(await host.skillsSupported())) {
    return DAEMON_PREDATES_SKILLS;
  }
  const trimmed = args.trim();
  const space = trimmed.search(/\s/);
  const word = space < 0 ? trimmed : trimmed.slice(0, space);
  const rest = space < 0 ? '' : trimmed.slice(space + 1).trim();
  switch (word.toLowerCase()) {
    case '':
      return listSkills(host);
    case 'new':
      return newSkill(host, rest);
    case 'import':
      return importClaudeSkills(host, rest);
    case 'add':
      return addSkill(host, rest);
    case 'share':
      return shareProjectSkills(host.workspace);
    case 'help':
      return SKILLS_USAGE;
  }
  if (!SKILL_NAME_PATTERN.test(word)) {
    return SKILLS_USAGE;
  }
  if (rest === '') {
    return `/skills ${word} <request>: say what to do with it, e.g. /skills ${word} for the changes since v1.2`;
  }
  // A name no folder has is said here, rather than sent to be found missing.
  let resp: InstructionsResponse;
  try {
    resp = await host.instructions({ action: 'skills' });
  } catch (err) {
    return '⚠ ' + plainText((err as Error).message);
  }
  if (resp.error) {
    return '⚠ ' + plainText(resp.error);
  }
  const known = (resp.skill_list ?? []).find((s) => s.name === word && !s.problem);
  if (!known) {
    return `There is no skill named ${word} here. /skills lists them.`;
  }
  host.startSkillTurn(word, rest, `/skills ${word} ${rest}`);
  return '';
}

async function listSkills(host: SkillsHost): Promise<string> {
  try {
    const resp = await host.instructions({ action: 'skills' });
    return resp.error ? '⚠ ' + plainText(resp.error) : skillsListing(resp.skill_list ?? [], resp);
  } catch (err) {
    return '⚠ ' + plainText((err as Error).message);
  }
}

/** /skills' text (skills.go skillsListing). */
export function skillsListing(list: SkillInfo[], st: { skills?: number; trusted?: boolean } | undefined): string {
  const out: string[] = ['Skills (the model opens one when a request matches its description; /skills <name> <request> runs one):'];
  const section = (title: string, source: string): void => {
    out.push('', title);
    let n = 0;
    for (const s of list) {
      if (s.source !== source || s.problem) continue;
      n++;
      out.push(`  ${plainText(s.name).padEnd(18)} ${plainText(s.description ?? '')}${s.in_use ? '' : ' (not in use yet)'}`);
      if (s.allowed_tools && s.allowed_tools.length > 0) {
        out.push(`  ${''.padEnd(18)} run with /skills: only ${plainText(s.allowed_tools.join(', '))}`);
      }
      if (s.scripts && s.scripts.length > 0) {
        out.push(`  ${''.padEnd(18)} scripts: ${plainText(s.scripts.join(', '))} (each run asked, in a sandbox without network)`);
      }
      for (const note of s.notes ?? []) {
        out.push(`  ${''.padEnd(18)} ⚠ ${plainText(note)}`);
      }
    }
    if (n === 0) out.push('  none');
  };
  section(`this project's (${PROJECT_SKILLS_DIR}/)`, 'project');
  section('yours (~/.mochiii/skills/)', 'yours');
  const problems = list.filter((s) => s.problem).map((s) => `  ${plainText(s.name)}: ${plainText(s.problem ?? '')}`);
  if (problems.length > 0) {
    out.push('', 'not skills:', ...problems);
  }
  if (st && (st.skills ?? 0) > 0 && !st.trusted) {
    out.push('', "This project's skills are used once you say yes to this project: you are asked at your next question, or /instructions on.");
  }
  out.push('', SKILLS_USAGE);
  return out.join('\n');
}

/** Where /skills new, import and add write: the project's folder, or with --mine your own. */
export function skillsBase(host: SkillsHost, mine: boolean): { base: string; rel: string; shown: string } | { error: string } {
  if (mine) {
    if (!host.homeDir) return { error: 'your home folder is unknown' };
    return { base: host.homeDir, rel: PERSONAL_SKILLS_REL, shown: '~/' + PERSONAL_SKILLS_REL };
  }
  if (!host.workspace) return { error: 'no project is open here; /skills new --mine <name> writes one of yours' };
  return { base: host.workspace, rel: PROJECT_SKILLS_DIR, shown: PROJECT_SKILLS_DIR };
}

function cutMine(args: string): { mine: boolean; rest: string } {
  return args.startsWith('--mine') ? { mine: true, rest: args.slice('--mine'.length).trim() } : { mine: false, rest: args.trim() };
}

/** /skills new [--mine] <name>. */
export function newSkill(host: SkillsHost, args: string): string {
  const { mine, rest: name } = cutMine(args);
  if (!SKILL_NAME_PATTERN.test(name)) {
    return '/skills new <name>: a name of lowercase letters, digits and -, e.g. /skills new release-notes';
  }
  const where = skillsBase(host, mine);
  if ('error' in where) return '⚠ ' + where.error;
  try {
    writeNewInRoot(where.base, `${where.rel}/${name}/${SKILL_FILE}`, Buffer.from(SKILL_TEMPLATE.split('%s').join(name)));
  } catch (err) {
    return '⚠ ' + plainText((err as Error).message);
  }
  let msg = `Wrote ${where.shown}/${name}/${SKILL_FILE}. Fill in its description (when to use it) and the procedure; the model is told of it from your next question.`;
  if (!mine) msg += '\n' + shareProjectSkills(host.workspace);
  return msg;
}

/** The folders under base/dir that hold a plain SKILL.md, sorted; links are not followed. */
export function skillFolders(base: string, dir: string): string[] {
  if (!realFolder(base, dir)) return [];
  const abs = path.join(base, ...dir.split('/'));
  let entries: fs.Dirent[];
  try {
    entries = fs.readdirSync(abs, { withFileTypes: true });
  } catch {
    return [];
  }
  const names: string[] = [];
  for (const e of entries.slice(0, MAX_SKILL_FOLDERS_WALKED)) {
    if (!e.isDirectory()) continue;
    try {
      if (fs.lstatSync(path.join(abs, e.name, SKILL_FILE)).isFile()) names.push(e.name);
    } catch {
      /* no SKILL.md */
    }
  }
  return names.sort((a, b) => (a < b ? -1 : a > b ? 1 : 0));
}

/**
 * copySkillFolder copies the plain files under from (inside srcBase) to to
 * (inside base), keeping their paths: at most 32 files of 32 KB. why says why
 * none was copied.
 */
export function copySkillFolder(srcBase: string, from: string, base: string, to: string): { n: number; why?: string } {
  const files: { rel: string; data: Buffer }[] = [];
  let why = '';
  const walk = (abs: string, rel: string): void => {
    let entries: fs.Dirent[];
    try {
      entries = fs.readdirSync(abs, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
    } catch {
      why = 'cannot be read';
      return;
    }
    for (const e of entries) {
      if (why) return;
      const r = rel ? `${rel}/${e.name}` : e.name;
      if (e.isDirectory()) {
        walk(path.join(abs, e.name), r);
        continue;
      }
      if (!e.isFile()) continue; // a link is not followed
      if (files.length === MAX_SKILL_IMPORT_FILES) {
        why = `it has more than ${MAX_SKILL_IMPORT_FILES} files`;
        return;
      }
      const read = readBounded(path.join(abs, e.name), MAX_SKILL_IMPORT_BYTES);
      if (!read.data) {
        why = `${r}: ${read.why}`;
        return;
      }
      files.push({ rel: r, data: read.data });
    }
  };
  if (!realFolder(srcBase, from)) return { n: 0, why: 'cannot be read' };
  walk(path.join(srcBase, ...from.split('/')), '');
  if (why) return { n: 0, why };
  if (!files.some((f) => f.rel === SKILL_FILE)) return { n: 0, why: `it has no ${SKILL_FILE}` };
  for (const f of files) {
    try {
      writeNewInRoot(base, `${to}/${f.rel}`, f.data);
    } catch (err) {
      return { n: 0, why: (err as Error).message };
    }
  }
  return { n: files.length };
}

/** exists reports whether rel names anything inside base, a link included. */
function exists(base: string, rel: string): boolean {
  try {
    fs.lstatSync(path.join(base, ...rel.split('/')));
    return true;
  } catch {
    return false;
  }
}

/** /skills import [--mine]: Claude Code's skill folders, copied like for like. */
export function importClaudeSkills(host: SkillsHost, args: string): string {
  const mine = args.trim() === '--mine';
  let from = host.workspace;
  let fromShown = 'This project';
  if (mine) {
    if (!host.homeDir) return '⚠ your home folder is unknown';
    from = host.homeDir;
    fromShown = 'Your home folder';
  } else if (!host.workspace) {
    return '⚠ no project is open here, so there is no .claude/skills/ to copy (--mine copies your ~/.claude/skills/)';
  }
  const where = skillsBase(host, mine);
  if ('error' in where) return '⚠ ' + where.error;
  const names = skillFolders(from, CLAUDE_SKILLS_DIR);
  if (names.length === 0) return `${fromShown} has no skills in ${CLAUDE_SKILLS_DIR}/ to copy.`;
  const copied: string[] = [];
  const skipped: string[] = [];
  names.forEach((name, i) => {
    if (i >= MAX_SKILLS_IMPORTED) {
      skipped.push(`${name}: over the limit of one folder`);
      return;
    }
    if (!SKILL_NAME_PATTERN.test(name)) {
      skipped.push(`${name}: not a skill name (lowercase letters, digits and -)`);
      return;
    }
    if (exists(where.base, `${where.rel}/${name}`)) {
      skipped.push(`${name}: ${where.shown}/${name} is already there`);
      return;
    }
    const r = copySkillFolder(from, `${CLAUDE_SKILLS_DIR}/${name}`, where.base, `${where.rel}/${name}`);
    if (r.why) {
      skipped.push(`${name}: ${r.why}`);
      return;
    }
    copied.push(`${name} (${r.n} file(s))`);
  });
  const out: string[] = [];
  if (copied.length > 0) {
    out.push(`Copied into ${where.shown}/: ${copied.join(', ')}. Read them with /skills; a skill's script runs only when the model asks and you say yes.`);
    if (!mine) out.push(shareProjectSkills(host.workspace));
  }
  for (const s of skipped) out.push('⚠ not copied: ' + plainText(s));
  return out.join('\n').trim();
}

/** /skills share: git sees .mochiii/skills/, and the rest of .mochiii/ stays ignored. */
export function shareProjectSkills(projectRoot: string): string {
  if (!projectRoot) return '⚠ no project is open here';
  try {
    return allowInProjectGitignore(projectRoot, MOCHIII_SKILLS_LINE)
      ? `.gitignore now lets git see ${PROJECT_SKILLS_DIR}/, so the project's skills can be committed.`
      : `.gitignore already lets git see ${PROJECT_SKILLS_DIR}/.`;
  } catch (err) {
    return '⚠ .gitignore was not changed: ' + plainText((err as Error).message);
  }
}

// /skills add. THE DAEMON FETCHES AND READS IT; THIS SHOWS IT AND WRITES IT ON
// A YES (daemon/skillsadd.go).

/** Files a skill may tell the model to run; said when Mochiii would NOT run one. */
const SCRIPT_EXTENSIONS = new Set(['.py', '.sh', '.bash', '.js', '.mjs', '.ts', '.rb', '.pl', '.ps1', '.bat', '.cmd', '.go', '.php', '.lua']);

/** Go's humanBytes (transcriptbound.go). */
export function humanBytes(n: number): string {
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
  if (n >= 1 << 10) return `${Math.round(n / (1 << 10))} KB`;
  return `${n} bytes`;
}

/** A fetched file's bytes: JSON carries Go's []byte as base64. */
export function fileBytes(data: string | undefined): Buffer {
  return Buffer.from(data ?? '', 'base64');
}

/** /skills add [--mine] <link>. */
async function addSkill(host: SkillsHost, args: string): Promise<string> {
  const { mine, rest: link } = cutMine(args);
  if (link === '' || /\s/.test(link)) {
    return (
      '/skills add <github link>: the link of a folder that holds a SKILL.md, e.g.\n' +
      '/skills add https://github.com/owner/repo/tree/main/skills/name   (--mine: add it to yours, for every project)'
    );
  }
  if (!mine && !host.workspace) {
    return '⚠ no project is open here; /skills add --mine <link> adds it to yours';
  }
  let resp: InstructionsResponse;
  try {
    resp = await host.instructions({ action: 'skill_fetch', text: link });
  } catch (err) {
    return '⚠ not added: ' + plainText((err as Error).message);
  }
  if (resp.error) return '⚠ not added: ' + plainText(resp.error);
  const f = resp.fetched;
  if (!f) return DAEMON_CANNOT_FETCH;
  if ((f.folders ?? []).length > 0 || ((f.files ?? []).length === 0 && f.info.problem)) {
    let text = `⚠ not added: ${plainText(f.info.problem ?? '')}.`;
    if ((f.folders ?? []).length > 0) {
      text += ' Its folders, to add one by:';
      for (const l of f.folders ?? []) text += `\n  /skills add ${mine ? '--mine ' : ''}${plainText(l)}`;
    }
    return text;
  }
  const review = skillAddReview(f, mine);
  if (f.info.problem) return `${review}\n\n⚠ not added: ${plainText(f.info.problem)}.`;
  const where = mine ? '~/' + PERSONAL_SKILLS_REL : PROJECT_SKILLS_DIR;
  const yes = await host.askSkillAdd(review, `Add the skill ${plainText(f.info.name)} to ${where}?`);
  if (!yes) return `Not added: ${plainText(f.info.name)}.`;
  return installFetchedSkill(host, f, mine);
}

/** What the user reads before the yes (skills.go skillAddReview). */
export function skillAddReview(f: SkillFetch, mine: boolean): string {
  const info = f.info;
  const out: string[] = [`Skill ${plainText(info.name)}, from ${plainText(f.from)}`, '──── SKILL.md ────'];
  out.push(plainText(fileBytes(f.files?.[0]?.data).toString('utf8')).replace(/\n+$/, ''));
  out.push('──────────────────');
  out.push(`  when it is used: ${plainText(info.description ?? '')}`);
  if ((info.allowed_tools ?? []).length > 0) out.push(`  run with /skills: only ${plainText((info.allowed_tools ?? []).join(', '))}`);
  for (const n of info.notes ?? []) out.push(`  ⚠ ${plainText(n)}`);
  const files: string[] = [];
  const scripts: string[] = [];
  const runnable: string[] = [];
  let total = 0;
  for (const file of f.files ?? []) {
    const size = fileBytes(file.data).length;
    total += size;
    files.push(`${plainText(file.path)} (${humanBytes(size)})`);
    if ((info.scripts ?? []).includes(file.path)) runnable.push(plainText(file.path));
    else if (SCRIPT_EXTENSIONS.has(path.posix.extname(file.path).toLowerCase())) scripts.push(plainText(file.path));
  }
  out.push(`  files: ${files.join(', ')}, ${humanBytes(total)} in all`);
  for (const sk of f.skipped ?? []) out.push(`  ⚠ left out: ${plainText(sk)}`);
  if (runnable.length > 0) {
    out.push(
      `  ⚠ scripts it can run: ${runnable.join(', ')}. The model runs one only when you say yes to that run, in a ` +
        'sandbox without network (where Mochiii has one: Linux with bubblewrap), with this machine\'s python3, ' +
        'node or bash and none of your own packages. Read them before you say yes.',
    );
  }
  if (scripts.length > 0) {
    out.push(
      `  ⚠ scripts that never run: ${scripts.join(', ')}. Mochiii runs only a skill's .py, .js, .mjs and .sh files ` +
        'of at most 32 KB; a step that says to run one of these is left to the model\'s own tools, under your ' +
        'approval settings.',
    );
  }
  out.push(
    '',
    mine
      ? 'Read it before you say yes: a skill of yours is used in every project, without a question.'
      : 'Read it before you say yes: it joins this project\'s skills, used once you say yes to the project.',
  );
  return out.join('\n');
}

/** A fetched file's path, checked to stay inside the skill (Go's fs.ValidPath). */
export function validSkillPath(p: string): boolean {
  if (p === '' || p.startsWith('/') || p.includes('\\') || p.includes('\0')) return false;
  return p.split('/').every((part) => part !== '' && part !== '.' && part !== '..');
}

/** Writes a fetched skill where the user chose, never over one that is there. */
export function installFetchedSkill(host: SkillsHost, f: SkillFetch, mine: boolean): string {
  const name = f.info.name;
  if (!SKILL_NAME_PATTERN.test(name)) return `⚠ not added: ${plainText(name)} is not a skill name`;
  const where = skillsBase(host, mine);
  if ('error' in where) return '⚠ not added: ' + plainText(where.error);
  if (exists(where.base, `${where.rel}/${name}`)) {
    return `⚠ not added: ${where.shown}/${name} is already there; remove it first to replace it`;
  }
  for (const file of f.files ?? []) {
    if (!validSkillPath(file.path)) return `⚠ not added: ${plainText(file.path)} is not a path inside the skill`;
  }
  for (const file of f.files ?? []) {
    try {
      writeNewInRoot(where.base, `${where.rel}/${name}/${file.path}`, fileBytes(file.data));
    } catch (err) {
      return `⚠ ${plainText(`${where.shown}/${name}`)} is only partly written: ${plainText((err as Error).message)}`;
    }
  }
  let said =
    `Added ${where.shown}/${name} (${(f.files ?? []).length} file(s)). The model is told of it from your next question; ` +
    `/skills shows it, and /skills ${name} <request> runs it.`;
  if (!mine) said += '\n' + shareProjectSkills(host.workspace);
  return said;
}
