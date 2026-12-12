// /remember, /rules and /forget: the rules the user saves for this project.
//
// MIRRORED FROM clients/tui/rules.go, words and all (parity, 2026-11-28). A
// rule saved here holds in the terminal too, and the reverse: the DAEMON keeps
// them (daemon/userrules.go) and puts every one in front of the model at the
// start of each turn in this project. This client only asks. It does not read
// the file, count the rules or decide what may be one: the daemon answers each
// request with the rules as they now stand, and what is shown is that answer.
//
// What a command prints is not part of the conversation (replyLocal): the model
// sees a rule because the daemon adds it to the turn, not because "Saved as
// rule 3" was replayed to it.

import { RulesRequest, RulesResponse } from './daemonClient';
import { plainText } from './plainText';

export const REMEMBER_USAGE =
  '/remember <text>   keep a fact or an instruction\n' +
  'Every later chat in this project starts with what you keep.\n\n' +
  'Example: /remember tests in this project are run with make check';
export const FORGET_USAGE = '/forget <number>   remove a saved rule; /rules shows the numbers';

// formatRulesResult is rules.go's formatRulesResult: the answer as a user reads it.
export function formatRulesResult(req: RulesRequest, resp: RulesResponse | undefined, err?: Error): string {
  if (err) {
    return '⚠ ' + plainText(err.message);
  }
  if (!resp) {
    return '⚠ the daemon gave no answer';
  }
  if (resp.error) {
    return '⚠ ' + plainText(resp.error);
  }
  const rules = resp.rules ?? [];
  const n = rules.length;
  let out = '';
  switch (req.action) {
    case 'add':
      if (n === 0) {
        return 'Saved.';
      }
      out += `Saved. From now on every chat in this project starts with it:\n  ${n}. ${plainText(rules[n - 1])}\n\n`;
      out += `/rules lists the rules; /forget ${n} removes this one.`;
      break;
    case 'remove':
      out += `Removed: ${plainText(resp.removed ?? '')}\n`;
      out += n === 0 ? 'No rules left for this project.' : n === 1 ? '1 rule left.' : `${n} rules left.`;
      break;
    default:
      if (n === 0) {
        out += 'No rules saved for this project.\n\n' + REMEMBER_USAGE;
        break;
      }
      out += 'Every chat in this project starts with these rules:\n';
      rules.forEach((rule, i) => {
        out += `  ${i + 1}. ${plainText(rule)}\n`;
      });
      out += '\n/remember <text> adds one; /forget <number> removes one.';
      if (resp.path) {
        out += '\nKept in ' + plainText(resp.path);
      }
  }
  if ((resp.unused ?? 0) > 0) {
    out += `\n\n⚠ ${resp.unused} line(s) of that file are over its limits and are not in use.`;
  }
  return out;
}

// rulesRequestFor turns a command and its words into the request, or the line
// to say instead when the words are not one (forget takes a number only).
export function rulesRequestFor(name: string, args: string): RulesRequest | string {
  const text = args.trim();
  switch (name) {
    case 'remember':
      // Never empty: a command that needs words is answered with its usage
      // before it gets here (parseSlash, needsArgs).
      return { action: 'add', text };
    case 'rules':
      return { action: 'list' };
    default: {
      // The terminal's strconv.Atoi: digits, with an optional sign.
      const n = /^[+-]?\d+$/.test(text) ? Number(text) : NaN;
      return Number.isInteger(n) && n >= 1 ? { action: 'remove', number: n } : FORGET_USAGE;
    }
  }
}
