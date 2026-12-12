import * as assert from 'assert';
import * as cp from 'child_process';
import * as fs from 'fs';
import * as http from 'http';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

import { useAutoConsent } from '../../autoConsent';
import { ChatPanel } from '../../chatPanel';
import { probeDaemon, sendBudget, setWorkspaceRoot } from '../../daemonClient';
import { CREDENTIALS_FROM_STDIN_FLAG, credentialsLine, withoutCredentials } from '../../daemonCredentials';
import { CLIENT_SESSION } from '../../spendCommands';
import { CONTINUATION_MARK } from '../../taskRun';
import { Behavior, StubDaemon, writeLine } from '../stubDaemon';

// THE SESSION, /usage, /budget AND /hunt, AS IN THE TERMINAL; AND A PAUSED
// TASK KEEPS ITS RESUME (parity, 2026-11-28).
//
// Until now the panel named a new session for every question, so a session
// was one question long: its limit never held across a chat, /budget did not
// exist to show or raise it, the Account page asked with no session and showed
// "This session 0 tokens", and /usage reported the last turn only. /hunt was
// sent to the model as a plain question.
//
// And a bug found by running (2026-11-23, reproduced 2026-11-28): click Index,
// then let a task pause. Indexing restarts the service, the task's parts come
// back "behind", and at the pause the panel fetched the chat whole -- which
// redrew the transcript, took the Resume away, and said the chat "was changed
// in another Mochiii window" when nothing else had touched it.

const EXT_ID = 'MochiiiAIAgent.mochiii-vscode';
const daemonBin = path.resolve(__dirname, '../../../daemon/mochiii-daemon');
const TASK_ID = '20261128-120000-abcd';
const BUDGET_DETAIL =
  "this task's run reached its budget of 150 model calls. Everything it did is saved: resume it with /task resume, or give it more with /task budget.";

async function waitUntil(done: () => boolean, timeoutMs: number, what: string): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (done()) {
      return;
    }
    await new Promise((r) => setTimeout(r, 25));
  }
  throw new Error(`timed out after ${timeoutMs}ms waiting for ${what}`);
}

const sleep = (ms: number): Promise<void> => new Promise((r) => setTimeout(r, ms));

function status(over: Record<string, unknown>): Record<string, unknown> {
  return { id: TASK_ID, mode: 'hunt', state: 'running', segment: 1, calls: 0, max_calls: 150, usd: 0, max_usd: 0.5, seconds: 0, max_seconds: 1800, ...over };
}

interface Stub {
  stub: StubDaemon;
  prompts: any[];
  budgets: any[];
  catchUps: any[];
}

// answer: what the daemon sends for the n-th prompt (from 0), before closing.
async function startStub(answer: (n: number, req: any, socket: any) => void): Promise<Stub> {
  // Activate first: activation records the window's folder as the workspace,
  // which would replace the stub's (as localReplies.test.ts found).
  const ext = vscode.extensions.getExtension(EXT_ID);
  assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
  await ext.activate();
  const s: Stub = { stub: new StubDaemon(), prompts: [], budgets: [], catchUps: [] };
  s.stub.handshakeExtra = {
    features: ['spend_limits'],
    chat_revision: 'e1.0.3',
    persisted_history: [
      { role: 'user', content: 'asked before' },
      { role: 'assistant', content: 'answered before' },
    ],
  };
  const behavior: Behavior = (req, socket) => {
    if (typeof req.budget_action === 'string') {
      s.budgets.push(req);
      writeLine(socket, { protocol_version: 1, done: true, spend: { session: { tokens: 0, limit_tokens: 15_000_000 }, day: { tokens: 0, limit_tokens: 15_000_000 } } });
    } else if (req.chats === true && req.action === 'current') {
      s.catchUps.push(req);
      writeLine(
        socket,
        req.since
          ? { protocol_version: 1, chat_revision: req.since, append: true }
          : { protocol_version: 1, chat_revision: 'e2.0.9', turns: [{ role: 'user', content: 'the whole chat' }, { role: 'assistant', content: 'as stored' }] },
      );
    } else if (req.chats === true && req.action === 'resume') {
      writeLine(socket, {
        protocol_version: 1, chat_revision: 'e3.0.2', entry: { id: req.id, title: 'an older chat' },
        turns: [{ role: 'user', content: 'asked long ago' }, { role: 'assistant', content: 'answered long ago' }],
      });
    } else if (req.chats === true) {
      writeLine(socket, { protocol_version: 1, entries: [] });
    } else if (typeof req.prompt === 'string' && req.prompt.length > 0) {
      s.prompts.push(req);
      answer(s.prompts.length - 1, req, socket);
    }
    socket.end();
  };
  await s.stub.start(behavior);
  return s;
}

async function withPanel(s: Stub, fn: (panel: any, posts: any[]) => Promise<void>): Promise<void> {
  const prevRuntime = process.env.XDG_RUNTIME_DIR;
  const ext = vscode.extensions.getExtension(EXT_ID);
  assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
  await ext.activate();
  (ChatPanel as any).current?.dispose();
  ChatPanel.createOrShow(ext.extensionUri);
  const panel: any = (ChatPanel as any).current;
  const posts: any[] = [];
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
  try {
    await waitUntil(() => posts.some((m) => m?.type === 'history' || m?.type === 'error'), 10_000, 'the preflight');
    await fn(panel, posts);
  } finally {
    Object.defineProperty(webview, 'postMessage', { configurable: true, writable: true, value: original });
    panel.dispose();
    await s.stub.stop();
    if (prevRuntime === undefined) {
      delete process.env.XDG_RUNTIME_DIR;
    } else {
      process.env.XDG_RUNTIME_DIR = prevRuntime;
    }
  }
}

const done = (posts: any[]): boolean => posts.some((m) => m?.type === 'done' || m?.type === 'error');

suite('the session, /hunt and a paused task (stub daemon)', function () {
  this.timeout(30_000);

  teardown(() => useAutoConsent(undefined));

  test('every question of a run names the same session, and so does the Account page', async () => {
    const s = await startStub((_n, _req, socket) => {
      writeLine(socket, { protocol_version: 1, token: 'ok' });
      writeLine(socket, { protocol_version: 1, done: true, usage: { calls: 1, prompt_tokens: 10, completion_tokens: 5 } });
    });
    await withPanel(s, async (panel, posts) => {
      for (const text of ['first question', 'second question']) {
        posts.length = 0;
        panel.handleMessage({ type: 'prompt', text, autoApply: false });
        await waitUntil(() => done(posts), 10_000, `"${text}" to be answered`);
      }
      assert.strictEqual(s.prompts.length, 2);
      assert.ok(CLIENT_SESSION.length >= 16, 'no session name');
      assert.deepStrictEqual(s.prompts.map((p) => p.session), [CLIENT_SESSION, CLIENT_SESSION], 'the questions named different sessions');
      s.budgets.length = 0;
      panel.handleMessage({ type: 'prompt', text: '/account', autoApply: false });
      await waitUntil(() => s.budgets.length > 0, 10_000, 'the Account page to ask for the spend');
      assert.ok(s.budgets.every((b) => b.session === CLIENT_SESSION), `the Account page asked for another session: ${JSON.stringify(s.budgets)}`);
    });
  });

  // The chat's id (protocol Conversation): the same for every question of one
  // chat, a new one after "+", and never the session's. A server the user keeps
  // running between messages is lent only to the chat that started it.
  //
  // Neuter checks: drop `conversation: this.conversation` from the prompt's
  // options (no id is sent); drop the renewal in onNewChat (the new chat
  // carries the old id); drop it in onHistoryResume (the opened chat does).
  test('every question names its chat, and "+" or opening a chat starts a new one', async () => {
    const s = await startStub((_n, _req, socket) => {
      writeLine(socket, { protocol_version: 1, token: 'ok' });
      writeLine(socket, { protocol_version: 1, done: true });
    });
    await withPanel(s, async (panel, posts) => {
      const ask = async (text: string): Promise<void> => {
        posts.length = 0;
        panel.handleMessage({ type: 'prompt', text, autoApply: false });
        await waitUntil(() => done(posts), 10_000, `"${text}" to be answered`);
      };
      await ask('first question');
      await ask('second question');
      panel.handleMessage({ type: 'newChat' });
      await sleep(300);
      await ask('in a new chat');
      posts.length = 0;
      panel.handleMessage({ type: 'historyResume', id: '20261201T100000Z-00000001' });
      await waitUntil(() => posts.some((m) => m?.type === 'notice' || (m?.type === 'history' && JSON.stringify(m).includes('asked long ago'))), 10_000, 'the chat to open');
      await ask('in the opened chat');
      const ids = s.prompts.map((p) => p.conversation);
      assert.ok(typeof ids[0] === 'string' && ids[0].length >= 16, `no chat id was sent: ${JSON.stringify(ids)}`);
      assert.strictEqual(ids[1], ids[0], 'two questions of one chat named different chats');
      assert.notStrictEqual(ids[2], ids[0], 'a new chat kept the old chat\'s id');
      assert.ok(ids[3] !== ids[2] && ids[3] !== ids[0], `an opened chat kept an earlier chat's id: ${JSON.stringify(ids)}`);
      assert.ok(ids.every((id) => id !== CLIENT_SESSION), 'the chat id is the session id');
    });
  });

  test('/hunt is the daemon\'s long task: one request, its lines, and Resume carries it on', async () => {
    const s = await startStub((n, _req, socket) => {
      if (n === 0) {
        writeLine(socket, { protocol_version: 1, task_status: status({}) });
        writeLine(socket, { protocol_version: 1, token: 'looking' });
        writeLine(socket, { protocol_version: 1, task_status: status({ state: 'budget', segment: 2, calls: 150, detail: BUDGET_DETAIL }) });
        writeLine(socket, { protocol_version: 1, done: true, incomplete: { reason: 'agent_budget', detail: BUDGET_DETAIL } });
      } else {
        writeLine(socket, { protocol_version: 1, task_status: status({ segment: 3, calls: 150 }) });
        writeLine(socket, { protocol_version: 1, token: 'found one' });
        writeLine(socket, { protocol_version: 1, task_status: status({ state: 'finished', segment: 3, calls: 160 }) });
        writeLine(socket, { protocol_version: 1, done: true });
      }
    });
    await withPanel(s, async (panel, posts) => {
      panel.handleMessage({ type: 'prompt', text: '/hunt look for bugs in js/', autoApply: false });
      await waitUntil(() => done(posts), 10_000, 'the hunt to end');
      await sleep(1500);
      assert.strictEqual(s.prompts.length, 1, 'the panel continued a task the daemon runs');
      assert.strictEqual(s.prompts[0].mode, 'hunt');
      assert.match(s.prompts[0].prompt, /look for bugs in js\/$/);
      const infos = posts.filter((m) => m?.type === 'info').map((m) => m.text);
      assert.ok(infos.includes(`▶ hunt task ${TASK_ID} started — budget 30 min, $0.50, 150 model calls · the stop button stops it (it is saved)`), JSON.stringify(infos));
      assert.ok(
        infos.some((t) => t.startsWith(`⏸ task ${TASK_ID} paused at its budget after 2 segment(s) · 150/150 calls · $0.00/$0.50 · 0/30 min`)),
        JSON.stringify(infos),
      );
      const notices = posts.filter((m) => m?.type === 'incomplete');
      assert.strictEqual(notices.length, 1, `not one notice: ${JSON.stringify(notices)}`);
      assert.strictEqual(notices[0].info.resume, true, 'no Resume for a task the daemon saved');

      posts.length = 0;
      panel.handleMessage({ type: 'resumeTask' });
      await waitUntil(() => s.prompts.length === 2 && done(posts), 10_000, 'Resume to reach the daemon');
      assert.strictEqual(s.prompts[1].task, TASK_ID);
      assert.strictEqual(s.prompts[1].task_action, 'resume');
      assert.strictEqual(s.prompts[1].mode, 'hunt');
      assert.match(s.prompts[1].prompt, /continue$/);
      assert.ok(posts.some((m) => m?.type === 'info' && String(m.text).startsWith(`✓ task ${TASK_ID} finished after 3 segment(s)`)));
    });
  });

  test('a task paused after the service restarted keeps its Resume, and nothing says "another window"', async () => {
    useAutoConsent({ get: () => true, update: async () => undefined } as unknown as vscode.Memento);
    const s = await startStub((n, _req, socket) => {
      writeLine(socket, { protocol_version: 1, token: n === 0 ? 'part one' : 'part two' });
      if (n === 0) {
        // 400 steps in one part: the task pauses at once. The revision is a
        // new process's (indexing restarted the service), so the part is
        // "behind".
        writeLine(socket, {
          protocol_version: 1,
          done: true,
          usage: { calls: 400, prompt_tokens: 1000, completion_tokens: 100 },
          incomplete: { reason: 'agent_budget', detail: 'this task reached its limit of 25 steps for the whole turn before finishing.' },
          chat_revision: 'e2.0.5',
          chat_behind: true,
        });
      } else {
        writeLine(socket, { protocol_version: 1, done: true, usage: { calls: 3, prompt_tokens: 100, completion_tokens: 10 }, chat_revision: 'e2.0.11' });
      }
    });
    await withPanel(s, async (panel, posts) => {
      panel.handleMessage({ type: 'prompt', text: 'work through the long list', autoApply: true });
      await waitUntil(() => done(posts), 10_000, 'the task to pause');
      const notice = posts.find((m) => m?.type === 'incomplete');
      assert.ok(notice?.info?.resume, `the task did not pause with a Resume: ${JSON.stringify(posts.map((m) => m?.type))}`);
      const from = posts.length;
      panel.handleMessage({ type: 'focused' });
      await sleep(1000);
      const since = posts.slice(from - 1);
      assert.ok(!posts.some((m) => m?.type === 'clearTranscript'), 'the paused task was redrawn away, Resume and all');
      assert.ok(!posts.some((m) => m?.type === 'info' && /another Mochiii window/.test(m.text)), 'it said the chat changed in another window');
      assert.ok(since.length >= 1);

      panel.handleMessage({ type: 'resumeTask' });
      await waitUntil(() => s.prompts.length === 2, 10_000, 'Resume to send the next part');
      assert.ok(s.prompts[1].prompt.includes(CONTINUATION_MARK), 'Resume did not start from a handoff');
      // Once the task is over the chat is fetched whole -- quietly: the
      // service restarted, nobody changed it in another window.
      await waitUntil(() => posts.some((m) => m?.type === 'clearTranscript'), 10_000, 'the whole chat once the task is over');
      await sleep(300);
      assert.ok(!posts.some((m) => m?.type === 'info' && /another Mochiii window/.test(m.text)), 'it said the chat changed in another window');
    });
  });
});

// The terminal's /usage and /budget words, from the REAL daemon's count.
class FakeModel {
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
          res.end(JSON.stringify({ object: 'list', data: [{ id: 'fake/spend-model', object: 'model', context_length: 128000 }] }));
          return;
        }
        if (!(req.method === 'POST' && url.endsWith('/chat/completions'))) {
          res.statusCode = 404;
          res.end('{}');
          return;
        }
        const model = JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}').model;
        res.writeHead(200, { 'Content-Type': 'text/event-stream' });
        const send = (o: unknown): void => void res.write('data: ' + JSON.stringify(o) + '\n\n');
        const base = { id: 'fake', object: 'chat.completion.chunk', model };
        send({ ...base, choices: [{ index: 0, delta: { role: 'assistant' }, finish_reason: null }] });
        send({ ...base, choices: [{ index: 0, delta: { content: 'SPEND-REPLY' }, finish_reason: null }] });
        send({ ...base, choices: [{ index: 0, delta: {}, finish_reason: 'stop' }] });
        send({ ...base, choices: [], usage: { prompt_tokens: 1000, completion_tokens: 200, total_tokens: 1200 } });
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

suite('E2E /usage and /budget (real daemon, fake model)', function () {
  this.timeout(90000);

  test('they answer in the terminal\'s words, over this chat and this run', async () => {
    assert.ok(fs.existsSync(daemonBin), `the daemon binary is not at ${daemonBin}. Run \`npm run build:daemon\` first`);
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext);
    await ext.activate();
    const model = new FakeModel();
    await model.start();
    const workspace = fs.mkdtempSync(path.join(os.tmpdir(), 'msp-'));
    const runtimeDir = fs.mkdtempSync(path.join(os.tmpdir(), 'mspx-'));
    const daemonHome = fs.mkdtempSync(path.join(os.tmpdir(), 'msph-'));
    const prevRuntime = process.env.XDG_RUNTIME_DIR;
    process.env.XDG_RUNTIME_DIR = runtimeDir;
    setWorkspaceRoot(workspace);
    // The repository's models.json, whatever is staged beside the binary: the
    // limits asserted below are the daemon's defaults.
    const args = ['--workspace', workspace, '--config', path.resolve(__dirname, '../../../../../models.json'),
      CREDENTIALS_FROM_STDIN_FLAG, '-log-file', path.join(workspace, 'daemon.log')];
    const daemon = cp.spawn(daemonBin, args, {
      cwd: workspace,
      stdio: ['pipe', 'ignore', 'ignore'],
      env: { ...withoutCredentials(process.env), HOME: daemonHome, XDG_STATE_HOME: path.join(daemonHome, '.local', 'state'), MOCHIII_API_BASE: model.base },
    });
    daemon.stdin?.on('error', () => undefined);
    daemon.stdin?.end(credentialsLine({ api_key: 'dummy-not-a-key' }));
    let panel: any;
    try {
      for (let i = 0; i < 80 && !(await probeDaemon()); i++) {
        await sleep(250);
      }
      assert.ok(await probeDaemon(), 'the real daemon did not answer a handshake');
      // What the run's session held before this test's questions: earlier
      // suites in this host used the same daemon name for other daemons, but
      // this daemon is new, so it is nothing.
      (ChatPanel as any).current?.dispose();
      ChatPanel.createOrShow(ext.extensionUri);
      panel = (ChatPanel as any).current;
      const posts: any[] = [];
      const webview = panel.host.webview;
      const original = webview.postMessage.bind(webview);
      Object.defineProperty(webview, 'postMessage', { configurable: true, writable: true, value: (m: any) => (posts.push(m), original(m)) });
      await waitUntil(() => posts.some((m) => m?.type === 'history' || m?.type === 'error'), 20000, 'the preflight');
      const say = async (text: string): Promise<string> => {
        posts.length = 0;
        panel.handleMessage({ type: 'prompt', text, autoApply: false });
        await waitUntil(() => done(posts), 30000, `"${text}" to be answered`);
        return posts.filter((m) => m?.type === 'token').map((m) => String(m.text)).join('');
      };
      await say('one');
      await say('two');
      const usage = await say('/usage');
      assert.ok(usage.startsWith("usage (as billed by the provider; context is the last call's)\n  this chat     2 turns · 2 model calls\n                in 2.0K · out 400\n"), usage);
      assert.match(usage, /\n {2}this session  \d+ turns · \d+ model calls\n/);
      const budget = await say('/budget');
      assert.ok(
        budget.startsWith("budget (counted by the daemon from the provider's bill)\n  this session  2.4K of 3.00M tokens (<1%) · $0.00 of $1.00\n  today         2.4K of 15.00M tokens (<1%) · $0.00 of $5.00\n  today counts every project on this machine\n"),
        budget,
      );
      assert.strictEqual(await say('/budget sometimes'), 'usage: /budget shows the limits · /budget more allows another allotment of a limit that is near or reached');
      // The daemon counted both questions in this run's session.
      const st = await sendBudget('mochiii-vscode', CLIENT_SESSION, 'status');
      assert.strictEqual(st.session.tokens, 2400);
    } finally {
      panel?.dispose();
      daemon.kill('SIGTERM');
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
          /* still being released */
        }
      }
    }
  });
});
