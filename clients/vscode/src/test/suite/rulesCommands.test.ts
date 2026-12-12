import * as assert from 'assert';
import * as cp from 'child_process';
import * as fs from 'fs';
import * as http from 'http';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

import { ChatPanel } from '../../chatPanel';
import { probeDaemon, sendRules, setWorkspaceRoot } from '../../daemonClient';
import { CREDENTIALS_FROM_STDIN_FLAG, credentialsLine, withoutCredentials } from '../../daemonCredentials';
import { FORGET_USAGE, REMEMBER_USAGE } from '../../rulesCommands';

// /remember, /rules AND /forget IN VS CODE, AS IN THE TERMINAL (parity,
// 2026-11-28). Until now a rule could be saved only in the terminal: here
// `/remember …` and `/forget 1` went to the model as questions, and `/rules`
// was an unknown command, although the daemon already applied saved rules to
// this client's turns.
//
// Driven through the real ChatPanel and the REAL daemon, with a fake model that
// logs what it is sent. The expected strings are the terminal's
// (clients/tui/rules.go formatRulesResult), word for word.

const EXT_ID = 'MochiiiAIAgent.mochiii-vscode';
const daemonBin = path.resolve(__dirname, '../../../daemon/mochiii-daemon');
const RULE = 'tests in this project are run with make check';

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
          res.end(JSON.stringify({ object: 'list', data: [{ id: 'fake/rules-model', object: 'model', context_length: 128000 }] }));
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
        send({ ...base, choices: [{ index: 0, delta: { content: 'RULES-REPLY' }, finish_reason: null }] });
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

suite('E2E /remember, /rules, /forget (real daemon, fake model)', function () {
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

  setup(async () => {
    assert.ok(fs.existsSync(daemonBin), `the daemon binary is not at ${daemonBin}. Run \`npm run build:daemon\` first`);
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
    await ext.activate();

    model = new FakeModel();
    await model.start();
    workspace = fs.mkdtempSync(path.join(os.tmpdir(), 'mrc-'));
    runtimeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mrcx-'));
    // The daemon's own home: the rules file and the chat store go here, never
    // into the home of whoever runs the suite.
    daemonHome = fs.mkdtempSync(path.join(os.tmpdir(), 'mrch-'));
    prevRuntime = process.env.XDG_RUNTIME_DIR;
    process.env.XDG_RUNTIME_DIR = runtimeDir;
    setWorkspaceRoot(workspace);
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
    try {
      restoreWebview?.();
      panel?.dispose();
    } catch {
      /* closing */
    }
    daemon?.kill('SIGTERM');
    await model.stop();
    setWorkspaceRoot('');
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

  test('they answer in the terminal\'s words, and only the daemon is asked', async () => {
    assert.strictEqual(await say('/rules'), 'No rules saved for this project.\n\n' + REMEMBER_USAGE);
    assert.strictEqual(
      await say('/remember ' + RULE),
      `Saved. From now on every chat in this project starts with it:\n  1. ${RULE}\n\n/rules lists the rules; /forget 1 removes this one.`,
    );
    const listed = await say('/rules');
    assert.ok(
      listed.startsWith(`Every chat in this project starts with these rules:\n  1. ${RULE}\n\n/remember <text> adds one; /forget <number> removes one.\nKept in ${daemonHome}`),
      `unexpected /rules: ${listed}`,
    );
    assert.strictEqual(await say('/forget two'), FORGET_USAGE);
    assert.strictEqual(await say('/forget 1'), `Removed: ${RULE}\nNo rules left for this project.`);
    assert.strictEqual(model.bodies.length, 0, 'a rules command reached the model');
  });

  test('a rule saved here reaches the model, and is the one the terminal lists', async () => {
    await say('/remember ' + RULE);
    assert.match(await say('how are the tests run?'), /RULES-REPLY/);
    assert.strictEqual(model.bodies.length, 1);
    assert.ok(model.bodies[0].includes(RULE), 'the saved rule was not in front of the model');
    assert.ok(!model.bodies[0].includes('Saved. From now on'), 'what /remember printed reached the model');
    // The terminal asks the same daemon the same question (clients/tui/rules.go
    // sendRules): what it lists is what was saved here.
    const asTerminal = await sendRules('mochiii-tui', { action: 'list' });
    assert.deepStrictEqual(asTerminal.rules, [RULE]);
  });
});
