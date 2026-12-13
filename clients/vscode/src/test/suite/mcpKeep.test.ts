import * as assert from 'assert';

import { MCPRequest, MCPResponse } from '../../daemonClient';
import { LocalCommandHost, runLocalCommand } from '../../localCommands';
import { MCP_KEEP_USAGE, formatKeepResult, mcpKeepCommand, parseKeepArgs } from '../../mcpKeepCommand';
import { newConversationId } from '../../spendCommands';

// /mcp-server keep <name> [off] (mcpKeepCommand.ts), the same command as the
// terminal's, and the chat id every question carries (protocol Conversation).

type Req = Omit<MCPRequest, 'protocol_version' | 'mcp'>;

function recordingHost(answer: MCPResponse): { mcp(req: Req): Promise<MCPResponse>; asked: Req[] } {
  const asked: Req[] = [];
  return {
    asked,
    mcp: async (req: Req) => {
      asked.push(req);
      return answer;
    },
  };
}

suite('/mcp-server keep', () => {
  test('keep and keep off are the two requests, and nothing else is sent', () => {
    assert.deepStrictEqual(parseKeepArgs('keep browser'), { action: 'keep', name: 'browser' });
    assert.deepStrictEqual(parseKeepArgs('  keep browser off '), { action: 'keep_off', name: 'browser' });
    for (const bad of ['keep', 'keep browser on', 'keep a b c', 'keeps browser']) {
      assert.strictEqual(parseKeepArgs(bad), MCP_KEEP_USAGE, `"${bad}" was taken as a request`);
    }
  });

  test("the daemon's answer is shown in its words, notes after", async () => {
    const host = recordingHost({
      protocol_version: 1, ok: true, agent_mode: true,
      detail: 'browser now keeps running between the messages of a chat.',
      notes: ['Every call still asks as before.'],
    });
    const shown = await mcpKeepCommand('keep browser', host);
    assert.deepStrictEqual(host.asked, [{ action: 'keep', name: 'browser' }]);
    assert.ok(shown.startsWith('browser now keeps running'), shown);
    assert.ok(shown.includes('NOTE: Every call still asks as before.'), shown);
    assert.strictEqual(
      formatKeepResult({ protocol_version: 1, ok: false, agent_mode: true, error: 'no server named x has been added' }),
      'mcp-server: no server named x has been added',
    );
  });

  test('a usage mistake asks nothing of the daemon', async () => {
    const host = recordingHost({ protocol_version: 1, ok: true, agent_mode: true });
    assert.strictEqual(await mcpKeepCommand('keep', host), MCP_KEEP_USAGE);
    assert.strictEqual(host.asked.length, 0);
  });

  // Neuter check: drop the keep branch from runLocalCommand's mcp-server case --
  // the words become a marketplace search.
  test('the chat routes keep to the daemon, and other words still to the marketplace', async () => {
    const asked: Req[] = [];
    const pages: string[] = [];
    const host = {
      mcp: async (req: Req) => {
        asked.push(req);
        return { protocol_version: 1, ok: true, agent_mode: true, detail: 'kept.' } as MCPResponse;
      },
      openPage: async (page: string, search?: string) => {
        pages.push(page + (search ? ':' + search : ''));
        return true;
      },
    } as unknown as LocalCommandHost;
    assert.strictEqual(await runLocalCommand(host, 'mcp-server', 'keep browser off'), 'kept.');
    assert.deepStrictEqual(asked, [{ action: 'keep_off', name: 'browser' }]);
    assert.deepStrictEqual(pages, []);
    assert.strictEqual(await runLocalCommand(host, 'mcp-server', 'keepass'), '');
    assert.deepStrictEqual(pages, ['customize:keepass']);
  });
});

suite('the chat id', () => {
  test('each chat gets its own, random, and not the session', () => {
    const a = newConversationId();
    const b = newConversationId();
    assert.match(a, /^[0-9a-f]{24}$/);
    assert.notStrictEqual(a, b);
  });
});
