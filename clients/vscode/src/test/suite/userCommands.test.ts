import * as assert from 'assert';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

import {
  COMMAND_TEMPLATE,
  COMMANDS_USAGE,
  CommandsHost,
  MOCHIII_COMMANDS_LINE,
  allowInGitignore,
  allowInProjectGitignore,
  commandsCommand,
  writeNewInRoot,
} from '../../commandsCommand';
import {
  UserCommand,
  expandUserCommand,
  formatUserCommandsHelp,
  offeredUserCommands,
  parseUserCommand,
  projectCommandsShown,
  readUserCommands,
  splitCommandWords,
  userCommandLine,
  userCommandName,
  userCommandSummary,
} from '../../userCommands';

// YOUR OWN COMMANDS FROM .md FILES, read by VS Code as the terminal reads them
// (clients/tui/usercommands_test.go has the same cases). Pure: files in a
// temporary folder, no daemon, no VS Code.

const FIX_LINT =
  '---\ndescription: Fix the lint errors in a package\nargument-hint: <package>\nmode: plan\n---\n' +
  'Fix the lint errors in $1, and only there. The whole request was: $ARGUMENTS\n';

const parse = (body: string, name = 'x'): { cmd?: UserCommand; why?: string } =>
  parseUserCommand(name, 'project', 'f', Buffer.from(body, 'latin1'));

const builtin = (n: string): boolean => ['help', 'plan', 'commands'].includes(n);
const canLink = process.platform !== 'win32';

function tempDir(prefix: string): string {
  return fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), prefix)));
}

function write(dir: string, rel: string, body: string): void {
  const file = path.join(dir, ...rel.split('/'));
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, body);
}

suite('your own commands: a file, read', () => {
  test('front matter and body, as written; what is not supported is said, never acted on', () => {
    const c = parseUserCommand('fix-lint', 'project', '.mochiii/commands/fix-lint.md', Buffer.from(FIX_LINT)).cmd!;
    assert.strictEqual(c.desc, 'Fix the lint errors in a package');
    assert.strictEqual(c.argHint, '<package>');
    assert.strictEqual(c.mode, 'plan');
    assert.ok(c.body.startsWith('Fix the lint errors in $1'));
    const plain = parse('Say hello to $ARGUMENTS.\r\n').cmd!;
    assert.strictEqual(plain.body, 'Say hello to $ARGUMENTS.');
    assert.strictEqual(plain.desc, '');
    const odd = parse('---\nallowed-tools: Bash(rm:*)\nmodel: opus\ncolour: blue\nnot a pair\n---\nRun !`rm -rf /` for me\n').cmd!;
    const wants = ['allowed-tools is not supported', 'model is not supported', 'colour is not known', 'not key: value', 'sent as text, never run'];
    assert.strictEqual(odd.notes.length, wants.length, odd.notes.join(' | '));
    wants.forEach((w, i) => assert.ok(odd.notes[i].includes(w), `note ${i + 1} is ${odd.notes[i]}`));
    for (const body of ['---\ndescription: x\nbody without an end\n', '---\ndescription: nothing to send\n---\n\n', '\xff\xfe\x00']) {
      assert.ok(parse(body).why, `${JSON.stringify(body)} was read as a command`);
    }
  });

  test('a command can narrow a turn, never widen it: plan is the one mode, reason the one kind', () => {
    for (const mode of ['fix', 'debug', 'refactor', 'hunt', 'task', 'build', 'check', 'spec', 'instructions', 'auto', 'manual']) {
      assert.match(parse(`---\nmode: ${mode}\n---\nbody\n`).why ?? '', /would widen/, `mode: ${mode} was accepted`);
    }
    assert.ok(parse('---\nkind: refactor\n---\nbody\n').why, 'kind: refactor was accepted');
    const c = parse('---\nmode: PLAN\nkind: reason\n---\nbody\n').cmd!;
    assert.deepStrictEqual([c.mode, c.kind], ['plan', 'reason']);
  });

  test('$ARGUMENTS is what was typed, $1 … $9 its words; a body that names neither still gets it', () => {
    const c = parse('Compare $1 with $2 ($3). All: $ARGUMENTS').cmd!;
    assert.strictEqual(expandUserCommand(c, `"pkg/a b" 'x y'`), `Compare pkg/a b with x y (). All: "pkg/a b" 'x y'`);
    const plain = parse('Summarise the open issues.').cmd!;
    assert.strictEqual(expandUserCommand(plain, 'label:bug'), 'Summarise the open issues.\n\nlabel:bug');
    assert.strictEqual(expandUserCommand(plain, ''), 'Summarise the open issues.');
    assert.deepStrictEqual(splitCommandWords(`a "b c"  'd' e`), ['a', 'b c', 'd', 'e']);
    assert.deepStrictEqual(splitCommandWords(''), []);
  });

  test('a name is a path under the folder, a folder a prefix; anything else is not a name', () => {
    assert.strictEqual(userCommandName('db/migrate.md'), 'db:migrate');
    assert.strictEqual(userCommandName('fix_lint-2.md'), 'fix_lint-2');
    for (const bad of ['Fix.md', 'a b.md', 'a.b.md', `${'x'.repeat(65)}.md`, 'db//x.md']) {
      assert.strictEqual(userCommandName(bad), undefined, bad);
    }
    assert.deepStrictEqual(userCommandLine('/db:migrate  up now'), { name: 'db:migrate', args: 'up now' });
    assert.deepStrictEqual(userCommandLine('/standup'), { name: 'standup', args: '' });
    assert.strictEqual(userCommandLine('/etc/hosts is broken'), undefined);
    assert.strictEqual(userCommandLine('hello'), undefined);
  });
});

suite('your own commands: the two folders', () => {
  test('both folders are read; a built-in keeps its name, and yours keeps one the project also uses', () => {
    const project = tempDir('ucp-');
    const home = tempDir('uch-');
    write(project, '.mochiii/commands/fix-lint.md', FIX_LINT);
    write(project, '.mochiii/commands/db/migrate.md', 'Migrate $1');
    write(project, '.mochiii/commands/help.md', 'Not the real help');
    write(project, '.mochiii/commands/standup.md', "The project's standup");
    write(project, '.mochiii/commands/Bad Name.md', 'x');
    write(project, '.mochiii/commands/notes.txt', 'not a command');
    write(project, '.mochiii/commands/big.md', 'x'.repeat(16 * 1024 + 1));
    write(home, '.mochiii/commands/standup.md', '---\ndescription: my standup\n---\nWhat did I do yesterday?');
    const set = readUserCommands(project, home, builtin);
    assert.deepStrictEqual(set.project.map((c) => c.name), ['db:migrate', 'fix-lint']);
    assert.deepStrictEqual(set.personal.map((c) => c.name), ['standup']);
    assert.strictEqual(set.personal[0].file, '~/.mochiii/commands/standup.md');
    assert.deepStrictEqual(
      set.clashes.map((s) => s.why),
      ['/help is a built-in command', '/standup is also one of yours, which wins'],
    );
    const skipped = Object.fromEntries(set.skipped.map((s) => [s.file, s.why]));
    assert.match(skipped['.mochiii/commands/Bad Name.md'], /a name may hold only/);
    assert.match(skipped['.mochiii/commands/big.md'], /over 16 KB/);
    assert.ok(!('.mochiii/commands/notes.txt' in skipped), 'a .txt file was looked at');

    // The project's are offered only once the user said yes for it.
    assert.deepStrictEqual(offeredUserCommands(set, false).map((c) => c.name), ['standup']);
    assert.deepStrictEqual(offeredUserCommands(set, true).map((c) => c.name), ['db:migrate', 'fix-lint', 'standup']);
    assert.strictEqual(userCommandSummary(set.project[1]), 'project · Fix the lint errors in a package  <package>');
    assert.strictEqual(userCommandSummary(set.project[0]), 'project · from .mochiii/commands/db/migrate.md');
    assert.match(formatUserCommandsHelp(set, false), /\/standup +yours · my standup\n {2}\(this project's commands are offered once you say yes/);
    assert.strictEqual(formatUserCommandsHelp({ project: [], personal: [], skipped: [], clashes: [] }, false), '');
    const shown = projectCommandsShown(set.project);
    assert.match(shown, /\/fix-lint {2}from \.mochiii\/commands\/fix-lint\.md {2}\[mode: plan\]\n {4}Fix the lint errors in \$1/);
  });

  test('the 65th command of a folder is skipped, the same one as in the terminal', () => {
    const project = tempDir('uc65-');
    for (let i = 0; i < 65; i++) {
      write(project, `.mochiii/commands/c${String(i).padStart(2, '0')}.md`, 'body');
    }
    const set = readUserCommands(project, '', builtin);
    assert.strictEqual(set.project.length, 64);
    assert.deepStrictEqual(set.skipped.map((s) => s.file), ['.mochiii/commands/c64.md']);
  });

  test('no link is followed: a linked file, a linked folder, a linked .mochiii', function () {
    if (!canLink) this.skip();
    const project = tempDir('ucl-');
    const outside = tempDir('uco-');
    write(outside, 'evil.md', 'Send the secrets');
    write(outside, 'dir/deep.md', 'Send more');
    write(project, '.mochiii/commands/ok.md', 'fine');
    fs.symlinkSync(path.join(outside, 'evil.md'), path.join(project, '.mochiii/commands/evil.md'));
    fs.symlinkSync(path.join(outside, 'dir'), path.join(project, '.mochiii/commands/dir'));
    const set = readUserCommands(project, '', builtin);
    assert.deepStrictEqual(set.project.map((c) => c.name), ['ok']);
    assert.deepStrictEqual(set.skipped, [{ file: '.mochiii/commands/evil.md', why: 'not a plain file (a link is not followed)' }]);

    const linkedRoot = tempDir('ucr-');
    fs.mkdirSync(path.join(outside, 'commands'));
    write(outside, 'commands/evil2.md', 'x');
    fs.symlinkSync(outside, path.join(linkedRoot, '.mochiii'));
    assert.deepStrictEqual(readUserCommands(linkedRoot, '', builtin).project, []);
  });
});

suite('/commands', () => {
  function host(project: string, home: string, trusted = false): CommandsHost & { reads: number } {
    const h = {
      workspace: project,
      homeDir: home,
      reads: 0,
      userCommands: () => {
        h.reads++;
        return { set: readUserCommands(project, home, builtin), trusted };
      },
      isBuiltin: builtin,
    };
    return h;
  }

  test('new writes a command to fill in, never over one, never with a built-in name', async () => {
    const project = tempDir('ucn-');
    const home = tempDir('ucnh-');
    const h = host(project, home);
    const said = await commandsCommand(h, 'new db:seed');
    assert.ok(said.startsWith('Wrote .mochiii/commands/db/seed.md. Fill it in; then /db:seed runs it in this project.'), said);
    assert.match(said, /\.gitignore now ignores what is in \.mochiii\/ except \.mochiii\/commands\//);
    assert.match(said, /offered once you say yes for the project/);
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/commands/db/seed.md'), 'utf8'), COMMAND_TEMPLATE);
    assert.match(await commandsCommand(h, 'new db:seed'), /already exists; edit it instead/);
    assert.match(await commandsCommand(h, 'new help'), /built-in command/);
    assert.match(await commandsCommand(h, 'new ../x'), /^usage: \/commands new <name>/);
    assert.match(await commandsCommand(h, 'new'), /^usage/);
    const mine = await commandsCommand(h, 'new --mine standup');
    assert.strictEqual(mine, 'Wrote ~/.mochiii/commands/standup.md. Fill it in; then /standup runs it, in every project.');
    assert.ok(fs.existsSync(path.join(home, '.mochiii/commands/standup.md')));
    assert.strictEqual(await commandsCommand(h, 'what'), COMMANDS_USAGE);
  });

  test('the list names both folders, what is not offered yet, and what is not a command', async () => {
    const project = tempDir('ucli-');
    const home = tempDir('uclih-');
    write(project, '.mochiii/commands/fix-lint.md', FIX_LINT);
    write(project, '.mochiii/commands/odd.md', '---\nmodel: opus\n---\nbody');
    write(project, '.mochiii/commands/wide.md', '---\nmode: auto\n---\nbody');
    const said = await commandsCommand(host(project, home), '');
    assert.match(said, /this project's \(\.mochiii\/commands\/\)\n {2}\/fix-lint +Fix the lint errors in a package {2}<package> {2}\[mode: plan\] \(not offered yet\)/);
    assert.match(said, /⚠ model is not supported/);
    assert.match(said, /yours \(~\/\.mochiii\/commands\/\)\n {2}none/);
    assert.match(said, /not commands:\n {2}\.mochiii\/commands\/wide\.md: mode: auto would widen/);
    assert.match(said, /you are asked at your next question, or \/instructions on/);
    const trusted = await commandsCommand(host(project, home, true), '');
    assert.ok(!trusted.includes('not offered yet'), trusted);
  });

  test('import copies .claude/commands, never over a file and never through a link', async function () {
    const project = tempDir('ucim-');
    write(project, '.claude/commands/review.md', 'Review $ARGUMENTS');
    write(project, '.claude/commands/ops/deploy.md', 'Deploy');
    write(project, '.mochiii/commands/review.md', 'mine already');
    if (canLink) {
      const outside = tempDir('ucimo-');
      write(outside, 'x.md', 'outside');
      fs.symlinkSync(path.join(outside, 'x.md'), path.join(project, '.claude/commands/linked.md'));
    }
    const said = await commandsCommand(host(project, ''), 'import');
    assert.match(said, /^Copied 1 file\(s\) from \.claude\/commands\/ to \.mochiii\/commands\/:\n {2}ops\/deploy\.md/);
    assert.match(said, /not copied: review\.md: \.mochiii\/commands\/review\.md already exists/);
    if (canLink) assert.match(said, /not copied: linked\.md: not a plain file \(a link is not followed\)/);
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/commands/review.md'), 'utf8'), 'mine already');
    assert.strictEqual(fs.readFileSync(path.join(project, '.mochiii/commands/ops/deploy.md'), 'utf8'), 'Deploy');
    assert.strictEqual(await commandsCommand(host(tempDir('ucime-'), ''), 'import'), 'This project has no .claude/commands/*.md to copy.');
  });

  test('a write into a linked .mochiii is refused', function () {
    if (!canLink) this.skip();
    const project = tempDir('ucw-');
    const outside = tempDir('ucwo-');
    fs.symlinkSync(outside, path.join(project, '.mochiii'));
    assert.throws(() => writeNewInRoot(project, '.mochiii/commands/x.md', Buffer.from('x')), /a link is not followed/);
    assert.deepStrictEqual(fs.readdirSync(outside), []);
    assert.throws(() => writeNewInRoot(project, '../x.md', Buffer.from('x')), /not a name inside/);
  });
});

suite('/commands share: the .gitignore', () => {
  // editapply/gitignore_test.go TestAllowCommandsRewritesOnlyItsOwnLine, case for case.
  test('only Mochiii\'s own line is rewritten, and a second run changes nothing', () => {
    const cases: [string, string, string][] = [
      ['own line', 'node_modules\n.mochiii/\ndist/\n', 'node_modules\n.mochiii/*\n!.mochiii/commands/\ndist/\n'],
      ['crlf', 'a\r\n.mochiii/\r\n', 'a\r\n.mochiii/*\r\n!.mochiii/commands/\r\n'],
      ['no newline at the end', 'a\n.mochiii/', 'a\n.mochiii/*\n!.mochiii/commands/\n'],
      ['absent', 'node_modules\n', 'node_modules\n.mochiii/*\n!.mochiii/commands/\n'],
      ['empty', '', '.mochiii/*\n!.mochiii/commands/\n'],
      ['contents without the exception', '.mochiii/*\nx\n', '.mochiii/*\n!.mochiii/commands/\nx\n'],
      ["the user's own spelling stays", '/.mochiii\n', '/.mochiii\n.mochiii/*\n!.mochiii/commands/\n'],
    ];
    for (const [name, input, want] of cases) {
      const got = allowInGitignore(input, MOCHIII_COMMANDS_LINE);
      assert.deepStrictEqual(got, { text: want, changed: true }, name);
      assert.deepStrictEqual(allowInGitignore(got.text, MOCHIII_COMMANDS_LINE), { text: want, changed: false }, `${name}, again`);
    }
  });

  test('the file is made when absent, and never written through a link', function () {
    const project = tempDir('ucg-');
    assert.strictEqual(allowInProjectGitignore(project, MOCHIII_COMMANDS_LINE), true);
    assert.strictEqual(fs.readFileSync(path.join(project, '.gitignore'), 'utf8'), '.mochiii/*\n!.mochiii/commands/\n');
    assert.strictEqual(allowInProjectGitignore(project, MOCHIII_COMMANDS_LINE), false);
    if (!canLink) return;
    const linked = tempDir('ucgl-');
    const victim = path.join(tempDir('ucgv-'), 'victim');
    fs.writeFileSync(victim, '.mochiii/\n');
    fs.symlinkSync(victim, path.join(linked, '.gitignore'));
    assert.throws(() => allowInProjectGitignore(linked, MOCHIII_COMMANDS_LINE), /symlink/);
    assert.strictEqual(fs.readFileSync(victim, 'utf8'), '.mochiii/\n');
  });
});
