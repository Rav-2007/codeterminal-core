// /mcp-server keep <name> [off]: keep a server the user added running between
// the messages of one chat, or go back to starting it for each request. The
// same command, and the same daemon request, as the terminal's
// (clients/tui/mcpserver.go; daemon/mcpkeep.go). The daemon writes the choice
// into the user's servers file and answers in its own words.

import { MCPRequest, MCPResponse } from './daemonClient';

export const MCP_KEEP_USAGE =
  'Usage: /mcp-server keep <name> keeps a server you added running between the messages of this chat; ' +
  '/mcp-server keep <name> off starts it fresh for each request again.';

/** The request for the words after /mcp-server, or why there is none. */
export function parseKeepArgs(args: string): Omit<MCPRequest, 'protocol_version' | 'mcp'> | string {
  const words = args.trim().split(/\s+/);
  if (words[0] !== 'keep') {
    return MCP_KEEP_USAGE;
  }
  if (words.length === 2) {
    return { action: 'keep', name: words[1] };
  }
  if (words.length === 3 && words[2] === 'off') {
    return { action: 'keep_off', name: words[1] };
  }
  return MCP_KEEP_USAGE;
}

/** The daemon's answer, as the chat shows it. */
export function formatKeepResult(resp: MCPResponse): string {
  if (resp.error) {
    return `mcp-server: ${resp.error}`;
  }
  const lines = [resp.detail ?? ''];
  for (const note of resp.notes ?? []) {
    lines.push(`NOTE: ${note}`);
  }
  return lines.filter((l) => l !== '').join('\n\n');
}

export async function mcpKeepCommand(
  args: string,
  host: { mcp(req: Omit<MCPRequest, 'protocol_version' | 'mcp'>): Promise<MCPResponse> },
): Promise<string> {
  const req = parseKeepArgs(args);
  if (typeof req === 'string') {
    return req;
  }
  try {
    return formatKeepResult(await host.mcp(req));
  } catch (err) {
    return `mcp-server failed: ${(err as Error).message}`;
  }
}
