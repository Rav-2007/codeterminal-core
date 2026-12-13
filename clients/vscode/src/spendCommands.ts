// /usage AND /budget, AND THE SESSION THEY COUNT (parity, 2026-11-28).
//
// MIRRORED FROM clients/tui/usage.go and clients/tui/budget.go, words and all.
//
// THE SESSION IS ONE RUN OF THIS CLIENT: one VS Code window's extension host,
// as the terminal's is one run of its process. It is named on every request
// (protocol.PromptRequest.Session), so the daemon holds this client to the
// session's limit as well as the day's, /budget can show and raise it, and
// /usage can sum it. Until now the panel named a new session for every
// question, so a session was one question long and its limit never held across
// a chat; the Account page asked with none and showed "This session 0 tokens".
//
// The limits themselves are the daemon's (daemon/spend.go), set in the staged
// models.json (scripts/segmentBudget.js).

import { randomBytes } from 'crypto';

import { SpendMeter, SpendStatus, TurnUsage } from './daemonClient';

// CLIENT_SESSION names this run. Random, so it identifies nothing but itself.
export const CLIENT_SESSION = randomBytes(12).toString('hex');

// newConversationId names one chat of this run (protocol Conversation): made
// anew for a new chat and an opened one, so a server kept running between
// messages (/mcp-server keep) stays with the chat that started it.
export function newConversationId(): string {
  return randomBytes(12).toString('hex');
}

// UsageTotals adds up turns' bills, as the provider sent them.
export class UsageTotals {
  turns = 0;
  calls = 0;
  stopped = 0;
  prompt = 0;
  completion = 0;
  cached = 0;
  reasons = 0;
  cost = 0;
  costMissing = false;

  add(u: TurnUsage): void {
    this.turns++;
    this.calls += u.calls ?? 0;
    this.prompt += u.prompt_tokens ?? 0;
    this.completion += u.completion_tokens ?? 0;
    this.cached += u.cached_tokens ?? 0;
    this.reasons += u.reasoning_tokens ?? 0;
    this.cost += u.cost_usd ?? 0;
    this.costMissing = this.costMissing || u.cost_missing === true;
  }

  addStopped(u: TurnUsage): void {
    this.add(u);
    this.stopped++;
  }
}

// sessionUsage is this run's: every chat panel in the window adds to it.
export const sessionUsage = new UsageTotals();

// compactTokens renders 812, 41.2K, 1.02M.
export function compactTokens(n: number): string {
  if (n >= 1_000_000) {
    return (n / 1e6).toFixed(2) + 'M';
  }
  if (n >= 1_000) {
    return (n / 1e3).toFixed(1) + 'K';
  }
  return String(n);
}

// percent shows a small share as "<1%" rather than a misleading "0%".
export function percent(p: number): string {
  return p > 0 && p < 1 ? '<1%' : `${p.toFixed(0)}%`;
}

const plural = (n: number): string => (n === 1 ? '' : 's');
const pad = (s: string): string => s.padEnd(13);

function dollars(t: UsageTotals): string {
  if (t.costMissing && t.cost === 0) {
    return 'not reported';
  }
  if (t.costMissing) {
    return `at least $${t.cost.toFixed(4)}`;
  }
  return `$${t.cost.toFixed(4)}`;
}

function usageRows(label: string, t: UsageTotals): string {
  const stopped = t.stopped > 0 ? ` (${t.stopped} stopped)` : '';
  let out = `\n  ${pad(label)} ${t.turns} turn${plural(t.turns)}${stopped} · ${t.calls} model call${plural(t.calls)}`;
  let inText = 'in ' + compactTokens(t.prompt);
  if (t.cached > 0) {
    inText += ` (${compactTokens(t.cached)} cached)`;
  }
  let outText = 'out ' + compactTokens(t.completion);
  if (t.reasons > 0) {
    outText += ` (${compactTokens(t.reasons)} reasoning)`;
  }
  out += `\n  ${pad('')} ${inText} · ${outText}`;
  out += `\n  ${pad('')} cost ${dollars(t)}`;
  return out;
}

// usageReport is usage.go's usageReport: this chat, this session, the context.
export function usageReport(chat: UsageTotals, session: UsageTotals, last: TurnUsage | undefined): string {
  if (session.turns === 0) {
    return 'usage: no model calls yet in this session -- /usage counts from the first answer';
  }
  let out = "usage (as billed by the provider; context is the last call's)";
  out += chat.turns === 0 ? `\n  ${pad('this chat')} nothing yet` : usageRows('this chat', chat);
  out += usageRows('this session', session);
  const ctx = last?.context_tokens ?? 0;
  if (last && ctx > 0) {
    const model = last.model || 'the model';
    const win = last.context_window ?? 0;
    if (win > 0) {
      out += `\n  ${pad('context')} ${compactTokens(ctx)} of ${compactTokens(win)} tokens (${percent((100 * ctx) / win)}) · ${model}`;
    } else {
      out += `\n  ${pad('context')} ${compactTokens(ctx)} tokens · ${model} (window unknown)`;
    }
  }
  return out;
}

export const BUDGET_USAGE =
  'usage: /budget shows the limits · /budget more allows another allotment of a limit that is near or reached';

// The terminal's errDaemonPredatesBudget, with this client's way to restart.
export const DAEMON_PREDATES_BUDGET = 'the running daemon is older than /budget -- restart it: run "Mochiii: Restart Daemon"';

function budgetRow(label: string, m: SpendMeter): string {
  const limit = m.limit_tokens ?? 0;
  let out = `\n  ${pad(label)} ${compactTokens(m.tokens ?? 0)} of ${compactTokens(limit)} tokens`;
  if (limit > 0) {
    out += ` (${percent((100 * (m.tokens ?? 0)) / limit)})`;
  }
  if ((m.limit_usd ?? 0) > 0) {
    out += ` · $${(m.usd ?? 0).toFixed(2)} of $${(m.limit_usd ?? 0).toFixed(2)}`;
  }
  return out;
}

const emptyMeter = (m: SpendMeter | undefined): boolean =>
  !m || (!m.tokens && !m.limit_tokens && !m.usd && !m.limit_usd);

// budgetReport is budget.go's: the two limits, counted by the daemon.
export function budgetReport(st: SpendStatus): string {
  let out = "budget (counted by the daemon from the provider's bill)";
  out += emptyMeter(st.session) ? `\n  ${pad('this session')} not counted: this client sent no session name` : budgetRow('this session', st.session);
  out += budgetRow('today', st.day);
  out += '\n  today counts every project on this machine';
  if (st.notice) {
    out += '\n  ' + st.notice;
  } else if (st.reached) {
    out += '\n  a limit is reached: questions are refused until you type /budget more';
  } else {
    out += '\n  at a limit Mochiii stops and asks; /budget more allows another allotment once one is near';
  }
  return out;
}

// budgetAction reads /budget's words: status, more, or not one of them.
export function budgetAction(args: string): 'status' | 'more' | '' {
  switch (args.trim()) {
    case '':
    case 'show':
    case 'status':
      return 'status';
    case 'more':
      return 'more';
  }
  return '';
}
