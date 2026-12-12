import * as assert from 'assert';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

import { InstructionsRequest, InstructionsResponse, SkillFetch } from '../../daemonClient';
import {
  DAEMON_PREDATES_SKILLS,
  SKILLS_USAGE,
  SKILL_TEMPLATE,
  SkillsHost,
  humanBytes,
  skillAddReview,
  skillsCommand,
  skillsListing,
  validSkillPath,
} from '../../skillsCommands';

// /skills IN VS CODE, in the terminal's words (clients/tui/skills.go and
// skills_test.go). Pure: the daemon's answers are given, files go to a
// temporary folder.

const canLink = process.platform !== 'win32';

function tempDir(prefix: string): string {
  return fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), prefix)));
}

function write(dir: string, rel: string, body: string): void {
  const file = path.join(dir, ...rel.split('/'));
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, body);
}

const b64 = (s: string): string => Buffer.from(s).toString('base64');

interface Fake extends SkillsHost {
  asked: InstructionsRequest[];
  turns: [string, string, string][];
  reviews: string[];
}

function fake(project: string, home: string, answers: Partial<Record<string, InstructionsResponse>> = {}, opts: { supported?: boolean; yes?: boolean } = {}): Fake {
  const f: Fake = {
    workspace: project,
    homeDir: home,
    asked: [],
    turns: [],
    reviews: [],
    instructions: async (req) => {
      f.asked.push(req);
      return answers[req.action] ?? {};
    },
    skillsSupported: async () => opts.supported !== false,
    startSkillTurn: (skill, request, shown) => void f.turns.push([skill, request, shown]),
    askSkillAdd: async (review) => {
      f.reviews.push(review);
      return opts.yes === true;
    },
  };
  return f;
}

const LIST: InstructionsResponse = {
  skills: 1,
  trusted: false,
  skill_list: [
    { name: 'release-notes', source: 'project', description: 'Write the release notes', allowed_tools: ['read_file', 'grep'], scripts: ['scripts/check.py'] },
    { name: 'standup', source: 'yours', description: 'My standup', in_use: true, notes: ['model is ignored'] },
    { name: 'Broken', source: 'project', problem: 'its SKILL.md has no description' },
  ],
};

suite('/skills', () => {
  test('a daemon without skills is said, and nothing is asked of it', async () => {
    const f = fake(tempDir('sk-'), '', {}, { supported: false });
    assert.strictEqual(await skillsCommand(f, ''), DAEMON_PREDATES_SKILLS);
    assert.deepStrictEqual(f.asked, []);
  });

  test('the list is the daemon\'s, in the terminal\'s words', async () => {
    const said = await skillsCommand(fake(tempDir('sk-'), '', { skills: LIST }), '');
    assert.strictEqual(said, skillsListing(LIST.skill_list!, LIST));
    assert.match(said, /this project's \(\.mochiii\/skills\/\)\n {2}release-notes +Write the release notes \(not in use yet\)\n {21}run with \/skills: only read_file, grep\n {21}scripts: scripts\/check\.py \(each run asked/);
    assert.match(said, /yours \(~\/\.mochiii\/skills\/\)\n {2}standup +My standup\n {21}⚠ model is ignored/);
    assert.match(said, /not skills:\n {2}Broken: its SKILL\.md has no description/);
    assert.match(said, /used once you say yes to this project/);
    assert.ok(said.endsWith(SKILLS_USAGE));
  });

  test('/skills <name> <request> sends the request with the skill named; an unknown name is said', async () => {
    const f = fake(tempDir('sk-'), '', { skills: LIST });
    assert.strictEqual(await skillsCommand(f, 'release-notes for the changes since v1.2'), '');
    assert.deepStrictEqual(f.turns, [['release-notes', 'for the changes since v1.2', '/skills release-notes for the changes since v1.2']]);
    assert.strictEqual(await skillsCommand(f, 'nothing-here do it'), 'There is no skill named nothing-here here. /skills lists them.');
    assert.match(await skillsCommand(f, 'standup'), /^\/skills standup <request>: say what to do with it/);
    assert.strictEqual(await skillsCommand(f, 'Not_A_Name x'), SKILLS_USAGE);
    assert.strictEqual(f.turns.length, 1);
  });

  test('new writes a skill to fill in, never over one; share lets git see the folder', async () => {
    const project = tempDir('skn-');
    const home = tempDir('sknh-');
    const f = fake(project, home);
    const said = await skillsCommand(f, 'new release-notes');
    assert.ok(said.startsWith('Wrote .mochiii/skills/release-notes/SKILL.md. Fill in its description'), said);
    assert.match(said, /\.gitignore now lets git see \.mochiii\/skills\//);
    assert.strictEqual(
      fs.readFileSync(path.join(project, '.mochiii/skills/release-notes/SKILL.md'), 'utf8'),
      SKILL_TEMPLATE.split('%s').join('release-notes'),
    );
    assert.match(await skillsCommand(f, 'new release-notes'), /already exists/);
    assert.match(await skillsCommand(f, 'new Bad'), /^\/skills new <name>: a name of lowercase letters/);
    assert.ok((await skillsCommand(f, 'new --mine mine')).startsWith('Wrote ~/.mochiii/skills/mine/SKILL.md.'));
    assert.ok(fs.existsSync(path.join(home, '.mochiii/skills/mine/SKILL.md')));
    assert.strictEqual(await skillsCommand(f, 'share'), '.gitignore already lets git see .mochiii/skills/.');
  });

  test('import copies .claude/skills folders like for like: never over one, no link, a SKILL.md each', async () => {
    const project = tempDir('ski-');
    write(project, '.claude/skills/review/SKILL.md', '---\nname: review\ndescription: x\n---\nbody');
    write(project, '.claude/skills/review/scripts/check.py', 'print(1)');
    write(project, '.claude/skills/no-skill/README.md', 'x');
    write(project, '.claude/skills/there/SKILL.md', 'x');
    write(project, '.mochiii/skills/there/SKILL.md', 'mine');
    if (canLink) {
      const outside = tempDir('skio-');
      write(outside, 'secret.txt', 'secret');
      fs.symlinkSync(path.join(outside, 'secret.txt'), path.join(project, '.claude/skills/review/linked.txt'));
    }
    const said = await skillsCommand(fake(project, ''), 'import');
    assert.match(said, /^Copied into \.mochiii\/skills\/: review \(2 file\(s\)\)\./);
    assert.match(said, /⚠ not copied: there: \.mochiii\/skills\/there is already there/);
    assert.ok(!said.includes('no-skill'), 'a folder without SKILL.md was named');
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/skills/review/scripts/check.py'), 'utf8'), 'print(1)');
    assert.ok(!fs.existsSync(path.join(project, '.mochiii/skills/review/linked.txt')), 'a link was copied');
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/skills/there/SKILL.md'), 'utf8'), 'mine');
    assert.strictEqual(await skillsCommand(fake(tempDir('skie-'), ''), 'import'), 'This project has no skills in .claude/skills/ to copy.');
  });

  const FETCHED: SkillFetch = {
    from: 'https://github.com/o/r/tree/main/skills/notes',
    info: { name: 'notes', source: 'project', description: 'Write notes', scripts: ['run.sh'] },
    files: [
      { path: 'SKILL.md', data: b64('---\nname: notes\ndescription: Write notes\n---\nSteps‮ here\n') },
      { path: 'run.sh', data: b64('echo hi') },
      { path: 'tool.rb', data: b64('puts 1') },
    ],
    skipped: ['big.bin: over 32 KB'],
  };

  test('add shows the whole fetched skill, and writes it only on a yes', async () => {
    const project = tempDir('ska-');
    const no = fake(project, '', { skill_fetch: { fetched: FETCHED } });
    assert.strictEqual(await skillsCommand(no, 'add https://github.com/o/r/tree/main/skills/notes'), 'Not added: notes.');
    assert.deepStrictEqual(no.asked, [{ action: 'skill_fetch', text: 'https://github.com/o/r/tree/main/skills/notes' }]);
    const review = no.reviews[0];
    assert.strictEqual(review, skillAddReview(FETCHED, false));
    assert.match(review, /^Skill notes, from https:\/\/github\.com\/o\/r\/tree\/main\/skills\/notes\n──── SKILL\.md ────\n---\nname: notes/);
    assert.ok(!review.includes('‮'), 'a bidi override reached the review');
    assert.match(review, /files: SKILL\.md \(\d+ bytes\), run\.sh \(7 bytes\), tool\.rb \(6 bytes\)/);
    assert.match(review, /⚠ left out: big\.bin: over 32 KB/);
    assert.match(review, /⚠ scripts it can run: run\.sh\./);
    assert.match(review, /⚠ scripts that never run: tool\.rb\./);
    assert.ok(!fs.existsSync(path.join(project, '.mochiii')), 'something was written without a yes');

    const yes = fake(project, '', { skill_fetch: { fetched: FETCHED } }, { yes: true });
    const said = await skillsCommand(yes, 'add https://github.com/o/r/tree/main/skills/notes');
    assert.ok(said.startsWith('Added .mochiii/skills/notes (3 file(s)).'), said);
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/skills/notes/run.sh'), 'utf8'), 'echo hi');
    assert.match(await skillsCommand(yes, 'add https://github.com/o/r/tree/main/skills/notes'), /is already there; remove it first/);
  });

  test('add refuses what it must: no SKILL.md (with its folders), a problem, a path out of the skill', async () => {
    const project = tempDir('skr-');
    const folders = fake(project, '', {
      skill_fetch: { fetched: { from: 'l', info: { name: '', source: 'project', problem: 'there is no SKILL.md there' }, folders: ['https://github.com/o/r/tree/main/a'] } },
    });
    assert.strictEqual(
      await skillsCommand(folders, 'add --mine https://github.com/o/r'),
      '⚠ not added: there is no SKILL.md there. Its folders, to add one by:\n  /skills add --mine https://github.com/o/r/tree/main/a',
    );
    const problem = fake(project, '', { skill_fetch: { fetched: { ...FETCHED, info: { ...FETCHED.info, problem: 'its name is not its folder' } } } }, { yes: true });
    assert.match(await skillsCommand(problem, 'add https://github.com/o/r'), /\n\n⚠ not added: its name is not its folder\.$/);
    assert.deepStrictEqual(problem.reviews, [], 'a skill with a problem was offered');
    const escape = fake(project, '', { skill_fetch: { fetched: { ...FETCHED, files: [...FETCHED.files!, { path: '../../evil.md', data: b64('x') }] } } }, { yes: true });
    assert.match(await skillsCommand(escape, 'add https://github.com/o/r'), /⚠ not added: \.\.\/\.\.\/evil\.md is not a path inside the skill/);
    assert.ok(!fs.existsSync(path.join(project, '.mochiii')), 'part of a refused skill was written');
    assert.match(await skillsCommand(fake(project, ''), 'add'), /^\/skills add <github link>/);
    assert.match(await skillsCommand(fake(project, '', { skill_fetch: {} }), 'add https://x'), /cannot fetch skills/);
    assert.strictEqual(await skillsCommand(fake(project, '', { skill_fetch: { error: 'GitHub said 404' } }), 'add https://x'), '⚠ not added: GitHub said 404');
  });

  test('a fetched path stays inside the skill; sizes read as the terminal says them', () => {
    for (const ok of ['SKILL.md', 'scripts/check.py']) assert.ok(validSkillPath(ok), ok);
    for (const bad of ['', '/etc/passwd', '../x', 'a/../../x', 'a//b', './a', 'a\\b', 'a/\0']) assert.ok(!validSkillPath(bad), JSON.stringify(bad));
    assert.deepStrictEqual([humanBytes(7), humanBytes(2048), humanBytes(3 << 20)], ['7 bytes', '2 KB', '3.0 MB']);
  });
});
