import * as assert from 'assert';
import * as cp from 'child_process';
import * as fs from 'fs';
import * as http from 'http';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

import { ChatPanel } from '../../chatPanel';
import { probeDaemon, sendInstructions, setWorkspaceRoot } from '../../daemonClient';
import { CREDENTIALS_FROM_STDIN_FLAG, credentialsLine, withoutCredentials } from '../../daemonCredentials';
import { InstructionsAsker, listProjectCommands, useInstructionsAsker } from '../../instructionsGate';
import { activeWorkingFolder, setActiveWorkingFolder } from '../../workingFolder';
import { INSTRUCTIONS_TEMPLATE, noInstructionsText } from '../../instructionsCommands';

// THE QUESTION ABOUT A PROJECT'S MOCHIII.md, AND /instructions, IN VS CODE
// (roadmap C2). Until now VS Code never asked: a project's MOCHIII.md reached
// this client's questions only if someone had said yes in the terminal.
//
// Driven through the real ChatPanel and the REAL daemon, with a fake model that
// logs what it is sent; the dialog is answered by a stand-in (useInstructionsAsker).

const EXT_ID = 'MochiiiAIAgent.mochiii-vscode';
const daemonBin = path.resolve(__dirname, '../../../daemon/mochiii-daemon');
const MARKER = 'INSTR-MARKER-run-make-check-before-every-commit';

/** answering is a stand-in dialog that answers with picks, in order, and records what it was asked. */
function answering(...picks: (string | undefined)[]): InstructionsAsker & { asked: string[] } {
  const asked: string[] = [];
  return {
    asked,
    modal: async (title) => {
      asked.push(title);
      return picks.shift();
    },
    notify: async (text) => {
      asked.push(text);
      return picks.shift();
    },
  };
}

class FakeModel {
  readonly bodies: string[] = [];
  private server: http.Server | undefined;
  base = '';

  async start(): Promise<void> {
    this.server = http.createServer((req, res) => {
      const chunks: Buffer[] = [];
      req.on('data', (c) => chunks.push(c));
      req.on('end', () => {
        const url = (req.url ?? '').replace(/\/$/, '');
        if (req.method === 'GET' && url.endsWith('/models')) {
          res.setHeader('Content-Type', 'application/json');
          res.end(JSON.stringify({ object: 'list', data: [{ id: 'fake/instructions-model', object: 'model', context_length: 128000 }] }));
          return;
        }
        if (!(req.method === 'POST' && url.endsWith('/chat/completions'))) {
          res.statusCode = 404;
          res.end('{}');
          return;
        }
        const body = Buffer.concat(chunks).toString('utf8');
        this.bodies.push(body);
        const model = JSON.parse(body || '{}').model;
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        const send = (o: unknown): void => void res.write('data: ' + JSON.stringify(o) + '\n\n');
        const base = { id: 'fake', object: 'chat.completion.chunk', model };
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant' }, finish_reason: null }] });
        send({ ...base, choices: [{ index: 0, delta: { content: 'INSTR-REPLY' }, finish_reason: null }] });
        send({ ...base, choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] });
        send({ ...base, choices: [], usage: { prompt_tokens: 10, completion_tokens: 5, total_tokens: 15 } });
        res.end('data: [DONE]\n\n');
      });
    });
    await new Promise<void>((resolve) => this.server!.listen(0, '127.0.0.1', resolve));
    this.base = `http://127.0.0.1:${(this.server!.address() as any).port}/v1`;
  }

  async stop(): Promise<void> {
    await new Promise<void>((resolve) => (this.server ? this.server.close(() => resolve()) : resolve()));
  }
}

async function waitUntil(done: () => boolean, timeoutMs: number, what: string): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (done()) {
      return;
    }
    await new Promise((r) => setTimeout(r, 50));
  }
  throw new Error(`timed out after ${timeoutMs}ms waiting for ${what}`);
}

suite('E2E MOCHIII.md and /instructions (real daemon, fake model)', function () {
  this.timeout(90000);

  let model: FakeModel;
  let workspace: string;
  let runtimeDir: string;
  let daemonHome: string;
  let prevRuntime: string | undefined;
  let daemon: cp.ChildProcess | undefined;
  let panel: any;
  let posts: any[];
  let restoreWebview: () => void;
  let prevFolder = '';

  // withFile: each test says whether the project starts with a MOCHIII.md.
  let withFile = true;
  setup(async function () {
    withFile = !/no MOCHIII.md/.test(this.currentTest?.title ?? '');
    assert.ok(fs.existsSync(daemonBin), `the daemon binary is not at ${daemonBin}. Run \`npm run build:daemon\` first`);
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
    await ext.activate();

    model = new FakeModel();
    await model.start();
    workspace = fs.mkdtempSync(path.join(os.tmpdir(), 'mic-'));
    runtimeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'micx-'));
    // The daemon's own home: the rules file and the chat store go here, never
    // into the home of whoever runs the suite.
    daemonHome = fs.mkdtempSync(path.join(os.tmpdir(), 'mich-'));
    prevRuntime = process.env.XDG_RUNTIME_DIR;
    process.env.XDG_RUNTIME_DIR = runtimeDir;
    if (withFile) {
      fs.writeFileSync(path.join(workspace, 'MOCHIII.md'), '# Instructions\n\n' + MARKER + '\n');
    }
    setWorkspaceRoot(workspace);
    // The panel works in the folder the daemon does, as in a real window: the
    // file /instructions write opens, and the commands it counts, are there.
    prevFolder = activeWorkingFolder();
    setActiveWorkingFolder(workspace);
    const config = path.join(path.dirname(daemonBin), 'models.json');
    const args = ['--workspace', workspace, CREDENTIALS_FROM_STDIN_FLAG, '-log-file', path.join(workspace, 'daemon.log')];
    if (!fs.existsSync(config)) {
      args.push('--config', path.resolve(__dirname, '../../../../../models.json'));
    }
    daemon = cp.spawn(daemonBin, args, {
      cwd: workspace,
      stdio: ['pipe', 'ignore', 'ignore'],
      env: {
        ...withoutCredentials(process.env),
        HOME: daemonHome,
        XDG_STATE_HOME: path.join(daemonHome, '.local', 'state'),
        MOCHIII_API_BASE: model.base,
      },
    });
    daemon.stdin?.on('error', () => undefined);
    daemon.stdin?.end(credentialsLine({ api_key: 'dummy-not-a-key' }));
    for (let i = 0; i < 80 && !(await probeDaemon()); i++) {
      await new Promise((r) => setTimeout(r, 250));
    }
    assert.ok(await probeDaemon(), 'the real daemon did not answer a handshake');

    (ChatPanel as any).current?.dispose();
    ChatPanel.createOrShow(ext.extensionUri);
    panel = (ChatPanel as any).current;
    assert.ok(panel, 'createOrShow left no panel');
    posts = [];
    const webview = panel.host.webview;
    const original = webview.postMessage.bind(webview);
    Object.defineProperty(webview, 'postMessage', {
      configurable: true,
      writable: true,
      value: (msg: any) => {
        posts.push(msg);
        return original(msg);
      },
    });
    restoreWebview = () => Object.defineProperty(webview, 'postMessage', { configurable: true, writable: true, value: original });
    await waitUntil(() => posts.some((m) => m?.type === 'history' || m?.type === 'error'), 20000, 'the preflight');
  });

  teardown(async () => {
    useInstructionsAsker();
    try {
      restoreWebview?.();
      panel?.dispose();
    } catch {
      /* closing */
    }
    daemon?.kill('SIGTERM');
    await model.stop();
    setWorkspaceRoot('');
    setActiveWorkingFolder(prevFolder);
    if (prevRuntime === undefined) {
      delete process.env.XDG_RUNTIME_DIR;
    } else {
      process.env.XDG_RUNTIME_DIR = prevRuntime;
    }
    for (const d of [workspace, runtimeDir, daemonHome]) {
      try {
        fs.rmSync(d, { recursive: true, force: true });
      } catch {
        /* a daemon may still be releasing it */
      }
    }
  });

  // infos is what the panel said beside the answer (info lines) on the last say.
  const infos = (): string[] => posts.filter((m) => m?.type === 'info').map((m) => String(m.text));

  async function say(text: string): Promise<string> {
    posts = [];
    panel.handleMessage({ type: 'prompt', text, autoApply: false });
    await waitUntil(() => posts.some((m) => m?.type === 'done' || m?.type === 'error'), 30000, `"${text}" to be answered`);
    assert.ok(!posts.some((m) => m?.type === 'error'), `"${text}" failed: ${JSON.stringify(posts.find((m) => m?.type === 'error'))}`);
    return posts
      .filter((m) => m?.type === 'token')
      .map((m) => String(m.text))
      .join('');
  }

  test('a question in a project with an unanswered MOCHIII.md waits; yes sends it with the file', async () => {
    const dialog = answering('Use in this project');
    useInstructionsAsker(dialog);
    assert.match(await say('how are the tests run?'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 1, 'the question was not asked once');
    assert.ok(dialog.asked[0].startsWith('This project has instructions for Mochiii in MOCHIII.md'), dialog.asked[0]);
    assert.strictEqual(model.bodies.length, 1);
    assert.ok(model.bodies[0].includes(MARKER), 'the file the user said yes to did not reach the model');
    assert.ok(infos().includes('Using MOCHIII.md from now on. /instructions off stops using it.'), infos().join(' | '));

    // Answered once for the project: the next question is not asked again.
    assert.match(await say('and the lint?'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 1, 'the question was asked again after a yes');
    assert.ok(model.bodies[1].includes(MARKER));

    // The terminal asks the same daemon: the answer is the project's, not this client's.
    const asTerminal = await sendInstructions('mochiii-tui', { action: 'state' });
    assert.strictEqual(asTerminal.trusted, true);
  });

  test('"Not here" keeps the file out, and is not asked again', async () => {
    const dialog = answering('Not here');
    useInstructionsAsker(dialog);
    assert.match(await say('how are the tests run?'), /INSTR-REPLY/);
    assert.ok(!model.bodies[0].includes(MARKER), 'a file the user said no to reached the model');
    await say('again');
    assert.strictEqual(dialog.asked.length, 1);
    assert.ok(!model.bodies[1].includes(MARKER));
  });

  test('closing the question sends nothing, and the next question asks again', async () => {
    const dialog = answering(undefined, 'Use in this project');
    useInstructionsAsker(dialog);
    assert.strictEqual(await say('how are the tests run?'), '');
    assert.strictEqual(model.bodies.length, 0, 'a question went to the model with its answer still open');
    assert.ok(infos().some((t) => t.startsWith('Your question was not sent')), infos().join(' | '));
    assert.match(await say('how are the tests run?'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 2);
    assert.ok(model.bodies[0].includes(MARKER));
  });

  test('"Show first" opens the file to read, then asks again', async () => {
    const dialog = answering('Show first', 'Use in this project');
    useInstructionsAsker(dialog);
    assert.match(await say('how are the tests run?'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 2);
    const shown = vscode.window.activeTextEditor?.document.getText() ?? '';
    assert.ok(shown.includes(MARKER) && shown.includes('as the model gets it'), `what was shown: ${shown.slice(0, 200)}`);
    assert.ok(model.bodies[0].includes(MARKER));
    await vscode.commands.executeCommand('workbench.action.revertAndCloseActiveEditor');
  });

  test('a change after a yes is said once, on the question that uses it', async () => {
    useInstructionsAsker(answering('Use in this project'));
    await say('first');
    fs.appendFileSync(path.join(workspace, 'MOCHIII.md'), 'one more line\nand another\n');
    await say('second');
    assert.ok(
      infos().includes('MOCHIII.md changed since you last saw it (+2 lines) — /instructions to read it'),
      infos().join(' | ')
    );
    await say('third');
    assert.ok(!infos().some((t) => t.startsWith('MOCHIII.md changed')), 'the change was said twice');
  });

  test('/instructions answers in the terminal\'s words, and on/off change the answer', async () => {
    useInstructionsAsker(answering());
    const status = await say('/instructions');
    assert.ok(status.startsWith('MOCHIII.md — '), status);
    assert.ok(status.includes('not answered yet: your next question asks whether to use it'), status);
    assert.ok((await say('/instructions view')).includes(MARKER));
    assert.ok((await say('/instructions on')).startsWith('Using MOCHIII.md in this project from now on.'));
    assert.strictEqual(await say('/instructions off'), 'MOCHIII.md is not used in this project. /instructions on uses it.');
    assert.ok((await say('/instructions add keep the changelog current')).startsWith('Added to MOCHIII.md.'));
    assert.ok(fs.readFileSync(path.join(workspace, 'MOCHIII.md'), 'utf8').endsWith('keep the changelog current\n'));
    assert.strictEqual(model.bodies.length, 0, 'an /instructions command reached the model');
  });

  test('in a project with no MOCHIII.md, /instructions offers to start one; write starts it and asks nothing after', async () => {
    const dialog = answering();
    useInstructionsAsker(dialog);
    assert.strictEqual(await say('/instructions'), noInstructionsText(undefined));
    assert.ok((await say('/instructions write')).startsWith('Started MOCHIII.md, in use in this project from now on'));
    assert.strictEqual(fs.readFileSync(path.join(workspace, 'MOCHIII.md'), 'utf8'), INSTRUCTIONS_TEMPLATE);
    assert.ok(vscode.window.activeTextEditor?.document.uri.fsPath.endsWith('MOCHIII.md'), 'the file was not opened');
    await vscode.commands.executeCommand('workbench.action.closeActiveEditor');
    // The user's own file: in use, and no question about it.
    assert.match(await say('hello'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 0, 'the user was asked about the file they just wrote');
    assert.ok(model.bodies[0].includes('# Instructions for Mochiii'));
  });

  test('project commands are counted by name, inside the project only (no MOCHIII.md)', () => {
    const dir = path.join(workspace, '.mochiii', 'commands');
    fs.mkdirSync(path.join(dir, 'sub'), { recursive: true });
    fs.writeFileSync(path.join(dir, 'review.md'), 'x');
    fs.writeFileSync(path.join(dir, 'sub', 'ship.MD'), 'x');
    fs.writeFileSync(path.join(dir, 'notes.txt'), 'x');
    assert.deepStrictEqual(listProjectCommands(workspace), ['review.md', 'sub/ship.MD']);
    if (process.platform !== 'win32') {
      // A .mochiii that is a link out of the project is not read.
      const outside = fs.mkdtempSync(path.join(os.tmpdir(), 'mico-'));
      fs.mkdirSync(path.join(outside, 'commands'));
      fs.writeFileSync(path.join(outside, 'commands', 'evil.md'), 'x');
      fs.rmSync(path.join(workspace, '.mochiii'), { recursive: true });
      fs.symlinkSync(outside, path.join(workspace, '.mochiii'));
      assert.deepStrictEqual(listProjectCommands(workspace), []);
      fs.rmSync(outside, { recursive: true, force: true });
    }
  });

  // YOUR OWN COMMANDS (roadmap C2b): a project's command waits for the same
  // answer as its MOCHIII.md, then runs as the question its file writes.
  const FIX_LINT = '---\ndescription: Fix the lint errors in a package\nargument-hint: <package>\nmode: plan\n---\n' +
    'Fix the lint errors in $1, and only there. CMD-MARKER\n';

  // modes records the mode each turn is sent with, and sends it.
  function recordModes(): string[] {
    const modes: string[] = [];
    const real = panel.startModelTurn.bind(panel);
    panel.startModelTurn = (...args: any[]) => {
      modes.push(String(args[4] ?? ''));
      return real(...args);
    };
    return modes;
  }

  // offered is what the last slash catalog posted lists.
  const offered = (): string[] => {
    const cat = posts.filter((m) => m?.type === 'slashCatalog').pop();
    return cat ? cat.commands.map((c: any) => c.name) : [];
  };

  test("a project's command typed before the answer waits for it; yes runs it, in its plan mode (no MOCHIII.md)", async () => {
    fs.mkdirSync(path.join(workspace, '.mochiii', 'commands'), { recursive: true });
    fs.writeFileSync(path.join(workspace, '.mochiii', 'commands', 'fix-lint.md'), FIX_LINT);
    const dialog = answering('Use in this project');
    useInstructionsAsker(dialog);
    const modes = recordModes();
    assert.match(await say('/fix-lint "pkg/a b"'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 1, 'the question about the project was not asked once');
    assert.ok(model.bodies.length >= 1);
    assert.ok(model.bodies[0].includes('Fix the lint errors in pkg/a b, and only there. CMD-MARKER'), 'the command was not expanded');
    assert.ok(infos().includes('from .mochiii/commands/fix-lint.md'), infos().join(' | '));
    assert.strictEqual(modes[modes.length - 1], 'plan', `sent in mode ${modes.join(',')}`);
    assert.ok(offered().includes('fix-lint'), 'the / menu does not offer the command after the yes');
    // And again, asked nothing.
    const before = model.bodies.length;
    assert.match(await say('/fix-lint other'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 1);
    assert.ok(model.bodies[before].includes('Fix the lint errors in other'));
  });

  test('"Not here" keeps the project\'s commands out: the words go as they are (no MOCHIII.md)', async () => {
    fs.mkdirSync(path.join(workspace, '.mochiii', 'commands'), { recursive: true });
    fs.writeFileSync(path.join(workspace, '.mochiii', 'commands', 'fix-lint.md'), FIX_LINT);
    useInstructionsAsker(answering('Not here'));
    assert.match(await say('/fix-lint pkg'), /INSTR-REPLY/);
    assert.strictEqual(model.bodies.length, 1);
    assert.ok(!model.bodies[0].includes('CMD-MARKER'), "a project's command ran after Not here");
    assert.ok(!offered().includes('fix-lint'), 'the / menu offers a command the user said no to');
  });

  test('/commands lists them, and new writes one, all without a question to the model (no MOCHIII.md)', async () => {
    fs.mkdirSync(path.join(workspace, '.mochiii', 'commands'), { recursive: true });
    fs.writeFileSync(path.join(workspace, '.mochiii', 'commands', 'fix-lint.md'), FIX_LINT);
    const dialog = answering();
    useInstructionsAsker(dialog);
    const listed = await say('/commands');
    assert.match(listed, /\/fix-lint +Fix the lint errors in a package {2}<package> {2}\[mode: plan\] \(not offered yet\)/);
    const wrote = await say('/commands new ship-it');
    assert.ok(wrote.startsWith('Wrote .mochiii/commands/ship-it.md.'), wrote);
    assert.ok(fs.existsSync(path.join(workspace, '.mochiii', 'commands', 'ship-it.md')));
    assert.match(fs.readFileSync(path.join(workspace, '.gitignore'), 'utf8'), /(^|\n)\.mochiii\/\*\n!\.mochiii\/commands\/\n/);
    assert.strictEqual(model.bodies.length, 0, 'a local command reached the model');
    assert.strictEqual(dialog.asked.length, 0, 'a local command asked about the project');
  });

  // SKILLS (roadmap C2c): the daemon lists them and puts the one /skills ran
  // beside the question, once the project's skills are in use.
  test('/skills lists a project skill, and /skills <name> runs it after the yes (no MOCHIII.md)', async () => {
    const dir = path.join(workspace, '.mochiii', 'skills', 'notes');
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(path.join(dir, 'SKILL.md'), '---\nname: notes\ndescription: Write the release notes\n---\nSKILL-MARKER: list every change.\n');
    const dialog = answering('Use in this project');
    useInstructionsAsker(dialog);
    const listed = await say('/skills');
    assert.match(listed, /this project's \(\.mochiii\/skills\/\)\n {2}notes +Write the release notes \(not in use yet\)/);
    assert.strictEqual(dialog.asked.length, 0, '/skills asked about the project');
    assert.match(await say('/skills notes for v1.2'), /INSTR-REPLY/);
    assert.strictEqual(dialog.asked.length, 1, 'the question about the project was not asked once');
    assert.ok(model.bodies.length >= 1);
    assert.ok(model.bodies[0].includes('THE USER RAN THE SKILL'), 'the skill was not named with the question');
    assert.ok(model.bodies[0].includes('SKILL-MARKER'), "the skill's text did not reach the model");
    assert.ok(model.bodies[0].includes('for v1.2'));
    // A question after it carries no skill.
    const before = model.bodies.length;
    assert.match(await say('and the date?'), /INSTR-REPLY/);
    assert.ok(!model.bodies[before].includes('THE USER RAN THE SKILL'), 'the skill stayed on the next question');
  });
});
