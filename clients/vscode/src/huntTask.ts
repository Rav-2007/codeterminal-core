// /hunt: a task the DAEMON runs (daemon/longtask.go, taskmodes.go), as the
// terminal sends it -- one request of many segments, with the daemon's own
// method, budget and finish gate, saved after every segment so it can be
// resumed. Not the extension's own long task (taskRun.ts), which continues by
// sending its next segment itself: the panel never continues one of these.
//
// The lines are clients/tui/task.go's taskSegmentLine and taskEndLine, but for
// two things only the terminal has: Esc (here the stop button stops it), and
// /task resume (here the Resume under the answer carries it on).

import { TaskStatus } from './daemonClient';
import { plainText } from './plainText';

// The modes the daemon runs as long tasks that this client sends.
export const DAEMON_TASK_MODES: ReadonlySet<string> = new Set(['hunt']);

function spent(st: TaskStatus): string {
  const min = (s: number): number => Math.floor(s / 60);
  if (!st.max_calls) {
    return `${st.calls} calls · $${(st.usd ?? 0).toFixed(2)} · ${min(st.seconds ?? 0)} min`;
  }
  return `${st.calls}/${st.max_calls} calls · $${(st.usd ?? 0).toFixed(2)}/$${(st.max_usd ?? 0).toFixed(2)} · ` +
    `${min(st.seconds ?? 0)}/${min(st.max_seconds ?? 0)} min`;
}

export function taskSegmentLine(st: TaskStatus, first: boolean): string {
  const budget = `budget ${Math.floor((st.max_seconds ?? 0) / 60)} min, $${(st.max_usd ?? 0).toFixed(2)}, ${st.max_calls} model calls`;
  if (first && st.segment === 1) {
    return `▶ ${plainText(st.mode)} task ${st.id} started — ${budget} · the stop button stops it (it is saved)`;
  }
  if (first) {
    return `▶ ${plainText(st.mode)} task ${st.id} resumed at segment ${st.segment} — ${budget}`;
  }
  return `— segment ${st.segment} · ${spent(st)} —`;
}

const HEADS: Record<string, string> = {
  finished: '✓ task %s finished',
  blocked: '⚑ task %s needs you',
  stuck: '⚠ task %s stopped: it was going in circles',
  budget: '⏸ task %s paused at its budget',
  failed: '✗ task %s stopped: the provider failed',
  stopped: '⏹ task %s stopped',
};

export function taskEndLine(st: TaskStatus): string {
  const head = HEADS[st.state];
  let out = head ? head.replace('%s', st.id) : `task ${st.id}: ${plainText(st.state)}`;
  out += ` after ${st.segment} segment(s) · ${spent(st)}`;
  if ((st.files_changed ?? 0) > 0) {
    out += ` · ${st.files_changed} file(s) changed`;
  }
  if ((st.findings ?? 0) > 0) {
    out += ` · ${st.findings} finding(s)`;
  }
  const detail = plainText(st.detail ?? '').trim();
  if (detail) {
    out += '\n  ' + detail;
  }
  if (st.state !== 'finished') {
    out += '\n  Resume carries it on';
  }
  return out;
}
