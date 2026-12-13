// THE QUESTION ABOUT A PROJECT'S INSTRUCTIONS, asked in VS Code (roadmap C2).
//
// clients/tui/instructions.go asks it in the terminal: y, v, n, esc. Here it is
// a modal dialog with the same three answers, because a question that waits for
// an answer must not be missed. "Show first" opens what the project has in an
// editor and asks again in a notification that stays while it is read; closing
// that notification answers nothing and the question is not sent.
//
// The answer is the daemon's to keep (daemon/projectinstructions.go), outside
// the project, where a repository cannot answer it in advance. This file only
// asks.

import * as fs from 'fs';
import * as path from 'path';
import * as vscode from 'vscode';

import { InstructionsState, PROJECT_COMMANDS_DIR } from './daemonClient';
import { fileUsable, questionDetail, questionTitle } from './instructionsCommands';

export type InstructionsAnswer = 'trust' | 'distrust' | 'cancel';

const USE = 'Use in this project';
const SHOW = 'Show first';
const NOT_HERE = 'Not here';

/** The most entries the command count looks at: a folder of thousands is not walked to its end. */
const MAX_ENTRIES = 500;

/**
 * listProjectCommands is the terminal's project command set, by file: the .md
 * files under .mochiii/commands, at any depth, without following links, as
 * paths relative to that folder. Bounded; empty for none or for a folder that
 * cannot be read. It only reads names: nothing is opened.
 */
export function listProjectCommands(root: string): string[] {
  const found: string[] = [];
  if (!root) {
    return found;
  }
  const top = path.join(root, ...PROJECT_COMMANDS_DIR.split('/'));
  try {
    // A real folder in the project, not a link out of it.
    if (fs.lstatSync(path.dirname(top)).isSymbolicLink() || !fs.lstatSync(top).isDirectory()) {
      return found;
    }
  } catch {
    return found;
  }
  let seen = 0;
  const walk = (dir: string, rel: string, depth: number): void => {
    if (depth > 8 || seen > MAX_ENTRIES) {
      return;
    }
    let entries: fs.Dirent[];
    try {
      entries = fs.readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const e of entries.sort((a, b) => a.name.localeCompare(b.name))) {
      if (++seen > MAX_ENTRIES) {
        return;
      }
      const relName = rel ? `${rel}/${e.name}` : e.name;
      if (e.isDirectory()) {
        walk(path.join(dir, e.name), relName, depth + 1);
      } else if (e.isFile() && path.extname(e.name).toLowerCase() === '.md') {
        found.push(relName);
      }
    }
  };
  walk(top, '', 0);
  return found;
}

/** countProjectCommands is the terminal's projectCommandCount. */
export function countProjectCommands(root: string): number {
  return listProjectCommands(root).length;
}

/** How the question is put: a test replaces it. */
export interface InstructionsAsker {
  modal(title: string, detail: string, buttons: string[]): Promise<string | undefined>;
  notify(text: string, buttons: string[]): Promise<string | undefined>;
}

const vscodeAsker: InstructionsAsker = {
  modal: (title, detail, buttons) => Promise.resolve(vscode.window.showWarningMessage(title, { modal: true, detail }, ...buttons)),
  notify: (text, buttons) => Promise.resolve(vscode.window.showInformationMessage(text, ...buttons)),
};

let current: InstructionsAsker = vscodeAsker;

/** useInstructionsAsker puts the question another way, for a test; none puts it back. */
export function useInstructionsAsker(asker?: InstructionsAsker): void {
  current = asker ?? vscodeAsker;
}

/**
 * askInstructions asks whether to use this project's text. show opens what it
 * has for reading; it is offered when there is something to show.
 */
export async function askInstructions(
  st: InstructionsState | undefined,
  commands: number,
  show: () => Promise<void>,
  asker: InstructionsAsker = current
): Promise<InstructionsAnswer> {
  const title = questionTitle(st, commands);
  const picked = await asker.modal(title, questionDetail(st, commands), [USE, SHOW, NOT_HERE]);
  if (picked === USE) return 'trust';
  if (picked === NOT_HERE) return 'distrust';
  if (picked !== SHOW) return 'cancel';
  await show();
  const again = await asker.notify(
    `${title} ${fileUsable(st) ? 'Use it' : 'Use them'} for every question in this project? Your question waits for the answer.`,
    [USE, NOT_HERE]
  );
  if (again === USE) return 'trust';
  if (again === NOT_HERE) return 'distrust';
  return 'cancel';
}

const ADD = 'Add';
const NOT_NOW = 'Not now';

/**
 * askSkillAdd asks whether to add a fetched skill (/skills add), in a
 * notification that stays while its review is read: true only for Add;
 * closing it adds nothing (the terminal's y / n).
 */
export async function askSkillAdd(question: string, asker: InstructionsAsker = current): Promise<boolean> {
  return (await asker.notify(question, [ADD, NOT_NOW])) === ADD;
}
