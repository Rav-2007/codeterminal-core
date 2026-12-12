import * as assert from 'assert';

import { ConnectResponse, DAEMON_PREDATES_BACKUP, FEATURE_BACKUP_KEY, sendConnect } from '../../daemonClient';
import { BACKUP_LOCAL_NOTE, formatBackupResult, isLocalBase, parseConnectArgs } from '../../connectFlow';
import { StubDaemon, writeLine } from '../stubDaemon';

// /connect backup IN VS CODE, in the terminal's words (clients/tui/connectbackup.go
// and connectbackup_test.go). Pure: no daemon, no VS Code.

// Built at run time, so no key-shaped literal is in the source (GitHub's push
// protection takes one for a real OpenRouter key and refuses the push).
const KEY = ['sk', 'or', 'v1', 'stand-in'.padEnd(64, 'x')].join('-');

suite('/connect backup', () => {
  test("its forms are taken, and a key after it is refused like a key after /connect", () => {
    assert.deepStrictEqual(parseConnectArgs('backup'), { kind: 'backup', sub: 'key' });
    assert.deepStrictEqual(parseConnectArgs(' backup  show '), { kind: 'backup', sub: 'show' });
    assert.deepStrictEqual(parseConnectArgs('backup forget'), { kind: 'backup', sub: 'forget' });
    assert.deepStrictEqual(parseConnectArgs('backup nvidia'), { kind: 'backup', sub: 'key', base: 'https://integrate.api.nvidia.com/v1' });
    assert.deepStrictEqual(parseConnectArgs('backup http://localhost:11434/v1/'), { kind: 'backup', sub: 'server', base: 'http://localhost:11434/v1' });
    assert.deepStrictEqual(parseConnectArgs('backup http://127.0.0.1:1234/v1'), { kind: 'backup', sub: 'server', base: 'http://127.0.0.1:1234/v1' });
    assert.deepStrictEqual(parseConnectArgs('backup ollama'), { kind: 'backup', sub: 'local' });
    assert.deepStrictEqual(parseConnectArgs('backup https://api.example.com/v1'), { kind: 'backup', sub: 'key', base: 'https://api.example.com/v1' });
    for (const arg of [`backup ${KEY}`, 'backupsk-or-v1-abc', `backup nvidia ${KEY}`, 'backup https://x.example/v1?key=abc', 'backup https://u:p@x.example/v1']) {
      const r = parseConnectArgs(arg);
      assert.strictEqual(r.kind, 'refuse', `${arg} was taken: ${JSON.stringify(r)}`);
      assert.ok(!JSON.stringify(r).includes('stand-in'), 'the refusal repeats the key');
    }
    assert.ok(BACKUP_LOCAL_NOTE.includes('/connect backup http://localhost:11434/v1'));
  });

  test('an address on this computer is told from one that is not', () => {
    for (const b of ['http://localhost:11434/v1', 'http://127.0.0.1:8080', 'http://[::1]:8000/v1']) assert.ok(isLocalBase(b), b);
    for (const b of ['https://api.groq.com/openai/v1', 'http://10.0.0.5:11434', 'not a url', 'http://localhost.evil.com/v1']) assert.ok(!isLocalBase(b), b);
  });

  test('what the daemon says reads as the backup, never as the key in use', () => {
    const base: ConnectResponse = { protocol_version: 1, ok: true, outcome: '', detail: '', in_use: false, backup: true };
    const said = (r: Partial<ConnectResponse>): string => formatBackupResult({ ...base, ...r });
    assert.strictEqual(
      said({ outcome: 'accepted', masked_key: 'sk-…1234', api_base: 'https://api.groq.com/openai/v1', model: 'llama', detail: 'the provider accepted the key' }),
      'Backup set: Groq (https://api.groq.com/openai/v1) with key sk-…1234, answering with llama. The provider accepted the key',
    );
    assert.match(said({ outcome: 'accepted', api_base: 'http://localhost:11434/v1', detail: 'it answered' }), /^Backup set: a model server on this machine \(http:\/\/localhost:11434\/v1\)\. It answered$/);
    assert.match(said({ outcome: 'unverified', masked_key: 'sk-…1', api_base: 'https://api.groq.com/openai/v1', detail: 'no answer' }), /^Backup saved: sk-…1 for Groq .*, but NOT verified: no answer$/);
    assert.match(said({ outcome: 'rejected', api_base: 'https://api.groq.com/openai/v1', detail: '401' }), /refused by Groq .*: 401\nNothing was stored\.$/);
    assert.strictEqual(
      said({ outcome: 'needs_provider', detail: 'several providers use that prefix', candidates: ['openai', 'deepseek'] }),
      'That key was sent nowhere and nothing was stored: several providers use that prefix.\n\nSay which provider it is from, then paste it again:\n  /connect backup openai\n  /connect backup deepseek',
    );
    assert.strictEqual(said({ outcome: 'removed', detail: 'the backup key was removed' }), 'Backup: the backup key was removed.');
    assert.strictEqual(said({ outcome: 'shown', detail: 'no backup key is stored' }), 'Backup: no backup key is stored. Add one with /connect backup <provider>.');
    assert.strictEqual(said({ outcome: 'shown', masked_key: '(none)', api_base: 'http://localhost:1234/v1', detail: 'asked when the provider in use cannot answer' }),
      'Backup: a model server on this machine (http://localhost:1234/v1) — asked when the provider in use cannot answer.');
    assert.match(said({ outcome: 'accepted', masked_key: 'k', detail: 'x', notes: ['a note'] }), /\n\nNOTE: a note$/);
    assert.strictEqual(said({ error: 'boom' }), 'connect backup failed: boom');
    for (const outcome of ['accepted', 'shown', 'removed']) {
      assert.ok(!said({ outcome, masked_key: 'k', detail: 'd' }).includes('in use now'), outcome);
    }
  });

  // An older daemon ignores `backup` and would take the key as the key in use,
  // replacing it: the request must never be written to one.
  async function connectTo(features: string[] | undefined): Promise<{ stub: StubDaemon; result: ConnectResponse | Error }> {
    const prev = process.env.XDG_RUNTIME_DIR;
    const stub = new StubDaemon();
    if (features) stub.handshakeExtra = { features };
    await stub.start((_req, socket) => writeLine(socket, { protocol_version: 1, ok: true, outcome: 'accepted', detail: 'ok', in_use: false, backup: true }));
    try {
      const result = await sendConnect('mochiii-vscode-test', { backup: true, api_key: KEY }).catch((e: Error) => e);
      return { stub, result };
    } finally {
      await stub.stop();
      if (prev === undefined) delete process.env.XDG_RUNTIME_DIR;
      else process.env.XDG_RUNTIME_DIR = prev;
    }
  }

  test('a backup key is never sent to a daemon that does not keep one', async () => {
    for (const features of [undefined, ['fallback']]) {
      const { stub, result } = await connectTo(features);
      assert.ok(result instanceof Error && result.message === DAEMON_PREDATES_BACKUP, `got ${JSON.stringify(result)}`);
      assert.deepStrictEqual(stub.requests.filter((r) => r.connect), [], 'the key was written to a daemon without backups');
    }
  });

  test('a backup key goes to a daemon that keeps one', async () => {
    const { stub, result } = await connectTo([FEATURE_BACKUP_KEY]);
    assert.ok(!(result instanceof Error), String(result));
    const sent = stub.requests.filter((r) => r.connect);
    assert.strictEqual(sent.length, 1);
    assert.strictEqual(sent[0].backup, true);
  });
});
