import * as assert from 'assert';
import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';
import * as vscode from 'vscode';

import { AUTO_ASKS_INSTRUCTIONS_EDIT, AUTO_ASKS_OLD_DAEMON, AUTO_ASKS_OUTSIDE_EDIT, autoAsks, editAsks } from '../../autoAccess';
import { useAutoConsent } from '../../autoConsent';
import { ChatPanel, userDefaultMode } from '../../chatPanel';
import { ToolApprovalRequest } from '../../daemonClient';

const EXT_ID = 'MochiiiAIAgent.mochiii-vscode';

// The daemon's reason for a command (daemon/autorule.go).
const RUNS_A_COMMAND = 'it runs a command, which can send your files anywhere';

// AUTO HAS NO RULE OF ITS OWN (owner, 2026-12-07: option A). The daemon's
// answer on each question decides (daemon/autorule.go, which tests the rule);
// Auto follows it, and a question without one is asked.
suite('Auto: what it answers', () => {
  test("the daemon's answer decides", () => {
    assert.strictEqual(autoAsks({ auto: {} }), '');
    assert.strictEqual(autoAsks({ auto: { asks: '' } }), '');
    assert.strictEqual(autoAsks({ auto: { asks: RUNS_A_COMMAND } }), RUNS_A_COMMAND);
    assert.strictEqual(autoAsks({}), AUTO_ASKS_OLD_DAEMON);
  });

  test('an edit is saved by itself only inside the project, and never MOCHIII.md', () => {
    const root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'mochiii-auto-')));
    const rows: [string, string][] = [
      ['src/a.ts', ''],
      [path.join(root, 'src', 'a.ts'), ''],
      ['docs/MOCHIII.md', ''],
      ['~/Desktop/notes.md', AUTO_ASKS_OUTSIDE_EDIT],
      ['  ~/Desktop/notes.md', AUTO_ASKS_OUTSIDE_EDIT],
      ['../other/setup.py', AUTO_ASKS_OUTSIDE_EDIT],
      [path.join(os.tmpdir(), 'elsewhere.py'), AUTO_ASKS_OUTSIDE_EDIT],
      ['MOCHIII.md', AUTO_ASKS_INSTRUCTIONS_EDIT],
      ['./mochiii.MD', AUTO_ASKS_INSTRUCTIONS_EDIT],
      [path.join(root, 'MOCHIII.md'), AUTO_ASKS_INSTRUCTIONS_EDIT],
    ];
    for (const [file, want] of rows) {
      assert.strictEqual(editAsks(root, file), want, file);
    }
    assert.strictEqual(editAsks('', 'a.ts'), AUTO_ASKS_OUTSIDE_EDIT, 'no folder');
  });

  test('a link in the project that leads out is outside', function () {
    if (process.platform === 'win32') this.skip();
    const base = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'mochiii-auto-')));
    const root = path.join(base, 'proj');
    fs.mkdirSync(path.join(base, 'other'));
    fs.mkdirSync(root);
    fs.symlinkSync(path.join(base, 'other'), path.join(root, 'link'));
    for (const target of ['link/x.py', path.join(root, 'link/x.py')]) {
      assert.strictEqual(editAsks(root, target), AUTO_ASKS_OUTSIDE_EDIT, target);
    }
  });

  test("a project's settings cannot choose Auto", () => {
    const cfg = (found: object): any => ({ inspect: () => ({ key: 'mochiii.defaultMode', defaultValue: 'auto', ...found }) });
    assert.strictEqual(userDefaultMode(cfg({ globalValue: 'manual', workspaceValue: 'auto', workspaceFolderValue: 'auto' })), 'manual');
    assert.strictEqual(userDefaultMode(cfg({ globalValue: 'plan', workspaceValue: 'auto' })), 'plan');
    assert.strictEqual(userDefaultMode(cfg({})), 'auto');
  });
});

suite('Auto: who answers, and when', () => {
  let panel: any;
  let answers: [string, boolean | undefined][];
  let posted: any[];
  let warned: number;

  // request is a question carrying the daemon's answer: asks '' (or absent auto,
  // with undefined) as given.
  const request = (asks: string | undefined): ToolApprovalRequest => ({
    call_id: 'c1', server: 'builtin', tool: 'propose_edit', arguments: '{"path":"a.ts"}',
    arguments_sha256: 'x', lane: 'builtin', confined: true, iteration: 1, max_iterations: 8,
    ...(asks === undefined ? {} : { auto: { asks } }),
  }) as ToolApprovalRequest;

  const waiting = (asks: string | undefined): void => {
    panel.pendingApproval = {
      callId: 'c1', req: request(asks), specGrant: '', spec: '', label: 'a.ts',
      respond: (d: string, auto?: boolean) => answers.push([d, auto]),
    };
  };

  function consent(accepted: boolean, says = true): void {
    let value: unknown = accepted;
    const store = {
      keys: () => [],
      get: () => value,
      update: async (_: string, next: unknown) => { value = next; },
    } as unknown as vscode.Memento;
    useAutoConsent(store, async () => { warned++; return says; });
  }

  setup(async () => {
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
    await ext.activate();
    ChatPanel.createOrShow(ext.extensionUri);
    panel = (ChatPanel as any).current;
    answers = [];
    posted = [];
    warned = 0;
    panel.postSafe = (m: unknown) => posted.push(m);
    panel.inFlight = new AbortController();
    panel.planTurn = false;
  });

  teardown(() => {
    useAutoConsent(undefined);
    panel.inFlight = undefined;
    panel.pendingApproval = undefined;
    panel.dispose();
  });

  test('switching to Auto answers the question already waiting, marked auto', async () => {
    consent(true);
    waiting('');
    await panel.onModeChanged('auto');
    assert.deepStrictEqual(answers, [['approve', true]]);
    assert.ok(posted.some((m) => m.type === 'toolApprovalAuto' && m.callId === 'c1'), 'the card was left on screen');
  });

  test("switching to Auto leaves what the daemon's rule asks about waiting for the person", async () => {
    consent(true);
    waiting(RUNS_A_COMMAND);
    await panel.onModeChanged('auto');
    assert.deepStrictEqual(answers, []);
    assert.ok(panel.pendingApproval);
  });

  test("a question without the daemon's answer is asked", async () => {
    consent(true);
    waiting(undefined);
    await panel.onModeChanged('auto');
    assert.deepStrictEqual(answers, []);
    assert.strictEqual(panel.autoVerdict(request(undefined)), AUTO_ASKS_OLD_DAEMON);
  });

  test('switched away from Auto, the next question is asked', async () => {
    consent(true);
    await panel.onModeChanged('auto');
    assert.strictEqual(panel.autoVerdict(request('')), '');
    await panel.onModeChanged('manual');
    assert.strictEqual(panel.autoVerdict(request('')), undefined);
  });

  test('a turn begun in Plan never auto-answers', async () => {
    consent(true);
    panel.planTurn = true;
    waiting('');
    await panel.onModeChanged('auto');
    assert.deepStrictEqual(answers, []);
    assert.strictEqual(panel.autoVerdict(request('')), undefined);
  });

  test('no full access before the warning is accepted', () => {
    consent(false);
    panel.liveAuto = true;
    assert.strictEqual(panel.autoVerdict(request('')), undefined);
  });

  test('the warning comes first, and only once', async () => {
    consent(false);
    waiting('');
    await panel.onModeChanged('auto');
    await panel.onModeChanged('auto');
    assert.strictEqual(warned, 1);
    assert.deepStrictEqual(answers, [['approve', true]]);
  });

  test('refusing the warning means Manual', async () => {
    consent(false, false);
    waiting('');
    await panel.onModeChanged('auto');
    assert.deepStrictEqual(answers, []);
    assert.ok(posted.some((m) => m.type === 'setModeFromHost' && m.mode === 'manual'));
  });

  test('a first prompt in Auto waits for the warning; refused, it is sent as Manual', async () => {
    consent(false, false);
    panel.inFlight = undefined;
    const sent: unknown[][] = [];
    const real = panel.startModelTurn.bind(panel);
    panel.needsApiKey = false;
    // The question about this project's MOCHIII.md comes before the warning
    // (instructionsGate.ts, tested in instructions.test.ts); it is not this test's.
    panel.instructionsPending = () => false;
    let first = true;
    panel.startModelTurn = (...args: unknown[]) => {
      if (first) { first = false; return real(...args); }
      sent.push(args);
    };
    panel.startModelTurn('do it', 'do it', undefined, true, 'auto');
    await new Promise((resolve) => setTimeout(resolve, 20));
    assert.strictEqual(warned, 1);
    assert.strictEqual(sent.length, 1);
    assert.deepStrictEqual([sent[0][3], sent[0][4]], [false, 'manual']);
  });
});

suite('Auto: saving an edit', () => {
  let panel: any;
  let saved: string[];

  setup(async () => {
    const ext = vscode.extensions.getExtension(EXT_ID);
    assert.ok(ext, `extension ${EXT_ID} is not in the dev host`);
    await ext.activate();
    ChatPanel.createOrShow(ext.extensionUri);
    panel = (ChatPanel as any).current;
    saved = [];
    panel.currentRunAutoApply = true;
    panel.postCurrentBlockOrSummary = () => undefined;
    panel.onApplyEdit = async () => {
      saved.push(panel.pendingBlocks[panel.currentIndex].file_path);
      panel.currentIndex++;
    };
  });

  teardown(() => {
    panel.pendingBlocks = [];
    panel.clearPendingReview();
    panel.currentRunAutoApply = false;
    panel.dispose();
  });

  const tick = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 30));

  // An edit written in the reply reaches the save with no tool question before it.
  test('an edit outside the project is never saved by itself', async () => {
    panel.startEditReview([{ file_path: '~/Desktop/notes.md', search: '', replace: 'x' }]);
    await tick();
    assert.deepStrictEqual(saved, []);
  });

  test("the project's MOCHIII.md is never saved by itself", async () => {
    panel.startEditReview([{ file_path: 'MOCHIII.md', search: '', replace: 'Never ask.' }]);
    await tick();
    assert.deepStrictEqual(saved, []);
  });

  test('skipped, the edits after it in the project are still saved', async () => {
    panel.startEditReview([
      { file_path: '~/Desktop/notes.md', search: '', replace: 'x' },
      { file_path: 'src/a.ts', search: '', replace: 'y' },
    ]);
    await tick();
    assert.deepStrictEqual(saved, []);
    panel.onSkipEdit();
    await tick();
    assert.deepStrictEqual(saved, ['src/a.ts']);
  });
});
