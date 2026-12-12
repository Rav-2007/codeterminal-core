// AUTO FOLLOWS THE DAEMON'S ONE RULE (owner, 2026-12-07: option A).
//
// Auto answers a tool question itself, as the terminal's auto-approve does
// (clients/tui/autoapprove.go), marked Auto so the audit log says auto_approve.
// WHICH questions it may answer is not decided here: the daemon decides, from
// what it knows about the call, and every question carries the answer
// (ToolApprovalRequest.auto, daemon/autorule.go). One rule for every client, so
// the terminal and VS Code never answer the same call differently -- and the
// daemon refuses an Auto yes its rule did not give.
//
// This file used to read each command's text to decide. That reader could be
// led past its own checks ($(...), a script, a Makefile target) and drifted
// from the terminal's rule; it is gone. What stays is the second gate, where
// an edit is SAVED: Auto saves by itself only a file inside the project, and
// never this project's MOCHIII.md.
//
// No 'vscode' import: the panel hands it plain values.

import * as fs from 'fs';
import * as os from 'os';
import * as path from 'path';

import type { ToolApprovalRequest } from './daemonClient';

// INSTRUCTIONS_FILE is the project's instructions for Mochiii (protocol.InstructionsFile).
const INSTRUCTIONS_FILE = 'MOCHIII.md';

// Why Auto leaves something to the person, in words for them.
export const AUTO_ASKS_OLD_DAEMON =
  'the Mochiii service asking predates the shared auto-approve rule: update it, or restart it after updating';
export const AUTO_ASKS_OUTSIDE_EDIT = 'it changes a file outside this project';
export const AUTO_ASKS_INSTRUCTIONS_EDIT = `it changes this project's instructions (${INSTRUCTIONS_FILE})`;

// autoAskLine is the line an approval card shows when Auto left it to the person.
export function autoAskLine(why: string): string {
  return `Auto asks first: ${why}.`;
}

// autoAsks is why Auto leaves this question to the person, '' when it may
// answer yes: the daemon's answer, or, from a daemon that sent none, a reason.
export function autoAsks(req: Pick<ToolApprovalRequest, 'auto'>): string {
  if (!req.auto) return AUTO_ASKS_OLD_DAEMON;
  return req.auto.asks ?? '';
}

// editAsks is why Auto does not save this edit by itself, '' when it may.
export function editAsks(root: string, file: string): string {
  if (!insideProject(root, file)) return AUTO_ASKS_OUTSIDE_EDIT;
  if (new Where(root, os.homedir(), process.platform).isTopFile(file, INSTRUCTIONS_FILE)) return AUTO_ASKS_INSTRUCTIONS_EDIT;
  return '';
}

// insideProject says whether an edit's path is a file of this project, where
// the daemon's file tools would really write: the path trimmed as they trim it,
// and its links followed (editapply/outside.go, resolveExistingPrefix).
export function insideProject(root: string, file: string): boolean {
  return !!root && new Where(root, os.homedir(), process.platform).inProject(file);
}

class Where {
  private readonly p: path.PlatformPath;
  private readonly windows: boolean;
  private readonly foldsCase: boolean;

  constructor(private readonly root: string, private readonly home: string, platform: NodeJS.Platform) {
    this.windows = platform === 'win32';
    this.p = this.windows ? path.win32 : path.posix;
    this.foldsCase = this.windows || platform === 'darwin';
  }

  private fold(s: string): string {
    return this.foldsCase ? s.toLowerCase() : s;
  }

  private under(abs: string, dir: string): boolean {
    if (!dir) return false;
    const rel = this.p.relative(this.fold(this.p.resolve(dir)), this.fold(abs));
    return rel === '' || (rel !== '..' && !rel.startsWith('..' + this.p.sep) && !this.p.isAbsolute(rel));
  }

  private expand(word: string): string {
    return word.trim().replace(/^file:\/\//i, '').replace(/^(~|\$HOME\b|\$\{HOME\}|%USERPROFILE%)(?=$|[/\\])/i, () => this.home);
  }

  inProject(target: string): boolean {
    const word = this.expand(target);
    if (!word || word.startsWith('~')) return false; // someone else's home, or a ~ left as written
    const abs = this.p.resolve(this.root, word);
    let realRoot = this.root;
    try {
      realRoot = fs.realpathSync(this.root);
    } catch {
      // compared as written
    }
    if (!this.under(abs, this.root) && !this.under(abs, realRoot)) return false;
    return this.under(this.followed(abs), this.followed(this.p.resolve(this.root)));
  }

  // isTopFile says target is the file named rel at the project's top, in any case.
  isTopFile(target: string, rel: string): boolean {
    const abs = this.followed(this.p.resolve(this.root, this.expand(target)));
    const want = this.followed(this.p.join(this.p.resolve(this.root), rel));
    return abs.toLowerCase() === want.toLowerCase();
  }

  // followed resolves the links in the longest part of abs that exists. Only
  // for this computer's own paths.
  private followed(abs: string): string {
    if (this.windows !== (process.platform === 'win32')) return abs;
    let rest = '';
    let cur = abs;
    for (;;) {
      try {
        return this.p.join(fs.realpathSync.native(cur), rest);
      } catch {
        const parent = this.p.dirname(cur);
        if (parent === cur) return abs;
        rest = this.p.join(this.p.basename(cur), rest);
        cur = parent;
      }
    }
  }
}
