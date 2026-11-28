import * as assert from 'assert';
import * as cp from 'child_process';
import * as fs from 'fs';
import * as http from 'http';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

import { ChatPanel } from '../../chatPanel';
import { GitHubRequest, GitHubResponse, probeDaemon, setWorkspaceRoot } from '../../daemonClient';
import { CREDENTIALS_FROM_STDIN_FLAG, credentialsLine, withoutCredentials } from '../../daemonCredentials';
import { ATTACH_NOTE, GITHUB_CONNECT_CANCELLED, GITHUB_NO_TOKEN, GITHUB_USAGE } from '../../githubCommands';

// /github, /issue, /issues AND /pr IN VS CODE, AS IN THE TERMINAL (parity,
// 2026-11-28). Before this the extension had none of them: the bare words were
// unknown commands, and "/github connect …", "/issue 7" and "/pr 12 log" went
// to the model as questions -- a token typed after "/github connect" would
// have gone to the provider.
//
// GITHUB ITSELF IS NOT REACHED. The answers come from recorded responses at the
// one seam every request goes through (ChatPanel.githubSend, the daemon's
// GitHubResponse); the real daemon and a fake model check what goes with the
// next question, and the real daemon's own answer with no token stored.
// The expected words are clients/tui/github.go's.

const EXT_ID = 'MochiiiAIAgent.mochiii-vscode';
const daemonBin = path.resolve(__dirname, '../../../daemon/mochiii-daemon');
const TOKEN = 'stand-in-token-not-real-0002';

// Recorded from the real daemon against a GitHub stand-in (parity run,
// 2026-11-28): what it answered for each request.
const ISSUE_7 =
  'Issue #7 · open · "Cart total ignores quantity"\n' +
  'by shopper (no relationship to the repository) · labels: bug · 1 comment(s)\n' +
  'https://github.com/mochiii-test/tiny-shop/issues/7\n\n' +
  'Two teas at $4.50 show a total of $4.50, not $9.00.\n\n' +
  '— comment by owner1 (owner of the repository), 2026-11-20:\nConfirmed on main.';
const RECORDED: Record<string, GitHubResponse> = {
  status: { text: 'Connected to GitHub as mochiii-test-bot.\nRepository for this project: mochiii-test/tiny-shop.', connected: true },
  connect: {
    text: 'Connected to GitHub as mochiii-test-bot.\nRepository for this project: mochiii-test/tiny-shop (public). This account can read it and push branches.',
    connected: true,
  },
  issues: { text: 'Open issues in mochiii-test/tiny-shop:\n#7 Cart total ignores quantity · by shopper · bug' },
  issue: { text: ISSUE_7, attach: true },
  log: {
    text: 'CI on pull request #12 (commit 4f2a9c1): 1 failed (test (node 20)), 1 passed.\n\n✗ test (node 20) — failed at the step "Run npm test"',
    attach: true,
  },
};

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
          res.end(JSON.stringify({ object: 'list', data: [{ id: 'fake/gh-model', object: 'model', context_length: 128000 }] }));
          return;
        }
        if (!(req.method === 'POST' && url.endsWith('/chat/completions'))) {
          res.statusCode = 404;
          res.end('{}');
          return;
        }
        const body = Buffer.concat(chunks).toString('utf8');
        this.bodies.push(body);
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        const send = (o: unknown): void => void res.write('data: ' + JSON.stringify(o) + '\n\n');
        const base = { id: 'fake', object: 'chat.completion.chunk', model: JSON.parse(body || '{}').model };
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant' }, finish_reason: null }] });
        send({ ...base, choices: [{ index: 0, delta: { content: 'GH-REPLY' }, finish_reason: null }] });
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

suite('E2E /github, /issue, /issues, /pr (real daemon, recorded GitHub answers)', function () {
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
  let asked: GitHubRequest[];
  let boxes: number;
  let boxAnswer: string | undefined;
  const realSend = ChatPanel.githubSend;
  const realBox = ChatPanel.askGitHubToken;

  setup(async () => {
    assert.ok(fs.existsSync(daemonBin), `the daemon binary is not at ${daemonBin}. Run \`npm run build:daemon\` first`);
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
    await ext.activate();

    model = new FakeModel();
    await model.start();
    workspace = fs.mkdtempSync(path.join(os.tmpdir(), 'mgh-'));
    runtimeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mghx-'));
    // The daemon's own home: a token, the chat store, never the tester's.
    daemonHome = fs.mkdtempSync(path.join(os.tmpdir(), 'mghh-'));
    prevRuntime = process.env.XDG_RUNTIME_DIR;
    process.env.XDG_RUNTIME_DIR = runtimeDir;
    setWorkspaceRoot(workspace);
    const args = ['--workspace', workspace, CREDENTIALS_FROM_STDIN_FLAG, '-log-file', path.join(workspace, 'daemon.log')];
    if (!fs.existsSync(path.join(path.dirname(daemonBin), 'models.json'))) {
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

    asked = [];
    boxes = 0;
    boxAnswer = undefined;
    ChatPanel.githubSend = async (_client: string, req: GitHubRequest) => {
      asked.push({ ...req });
      const answer = RECORDED[req.action];
      assert.ok(answer, `no recorded answer for ${req.action}`);
      return answer;
    };
    ChatPanel.askGitHubToken = async () => {
      boxes++;
      return boxAnswer;
    };
  });

  teardown(async () => {
    ChatPanel.githubSend = realSend;
    ChatPanel.askGitHubToken = realBox;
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

  test('each answers in the terminal\'s words and asks the daemon what the terminal asks', async () => {
    assert.strictEqual(await say('/github'), RECORDED.status.text);
    assert.strictEqual(await say('/github help'), GITHUB_USAGE);
    assert.strictEqual(await say('/issues bug'), RECORDED.issues.text);
    assert.strictEqual(await say('/issue seven'), '/issue <number>, like /issue 104');
    assert.strictEqual(await say('/pr 12 logs'), '/pr lists the open pull requests; /pr 31 shows one; /pr 31 log says why its CI failed');
    assert.strictEqual(await say('/pr 12 log'), RECORDED.log.text + '\n\n' + ATTACH_NOTE);
    assert.deepStrictEqual(asked, [{ action: 'status' }, { action: 'issues', label: 'bug' }, { action: 'log', number: 12 }]);
    assert.strictEqual(model.bodies.length, 0, 'a GitHub command reached the model');
  });

  test('a token is taken only from the hidden box, and sent once, to the daemon', async () => {
    // Typed on one line it is refused and never shown back.
    const refused = await say(`/github connect ${TOKEN}`);
    assert.ok(refused.startsWith('/github takes connect, use or disconnect.'), refused);
    assert.ok(!refused.includes(TOKEN), 'the token typed on the line was shown back');
    assert.strictEqual(boxes, 0);

    assert.strictEqual(await say('/github connect'), GITHUB_CONNECT_CANCELLED);
    boxAnswer = '   ';
    assert.strictEqual(await say('/github connect'), GITHUB_NO_TOKEN);
    assert.deepStrictEqual(asked, [], 'a cancelled or empty box sent something');

    boxAnswer = TOKEN;
    assert.strictEqual(await say('/github connect'), RECORDED.connect.text);
    assert.strictEqual(boxes, 3);
    assert.deepStrictEqual(asked, [{ action: 'connect', token: TOKEN }]);
    assert.ok(!JSON.stringify(posts).includes(TOKEN), 'the token reached the chat page');
    assert.ok(!JSON.stringify(panel.transcript).includes(TOKEN), 'the token is in the transcript');
    assert.strictEqual(model.bodies.length, 0, 'the connect reached the model');
  });

  test('an issue goes with the next question, once, fenced by the daemon', async () => {
    assert.strictEqual(await say('/issue 7'), ISSUE_7 + '\n\n' + ATTACH_NOTE);
    assert.deepStrictEqual(asked, [{ action: 'issue', number: 7 }]);
    assert.match(await say('why is the total wrong?'), /GH-REPLY/);
    assert.ok(
      posts.some((m) => m?.type === 'info' && m.text === '↳ sent with this question, once: the output of /issue'),
      `no "sent with this question" line: ${JSON.stringify(posts.filter((m) => m?.type === 'info'))}`,
    );
    assert.strictEqual(model.bodies.length, 1);
    const sent = (i: number): string =>
      (JSON.parse(model.bodies[i]).messages ?? []).map((m: any) => (typeof m.content === 'string' ? m.content : JSON.stringify(m.content))).join('\n');
    assert.ok(sent(0).includes('<command_output command="/issue">\nIssue #7'), 'the issue was not fenced as /issue output');
    assert.ok(sent(0).includes('Two teas at $4.50'), 'the issue did not reach the model');
    assert.match(await say('and the discount?'), /GH-REPLY/);
    assert.ok(!sent(1).includes('<command_output command="/issue">'), 'the issue was sent a second time');
  });

  test('with no token stored, /github is the daemon\'s own answer', async () => {
    ChatPanel.githubSend = realSend;
    const status = await say('/github');
    assert.ok(status.startsWith('Mochiii is not connected to GitHub.'), status);
    assert.match(await say('/issues'), /^⚠ Mochiii is not connected to GitHub\. \/github connect/);
  });
});
