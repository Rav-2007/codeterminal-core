// /github, /issue, /issues and /pr: Mochiii on the project's GitHub repository.
//
// MIRRORED FROM clients/tui/github.go, words and all (parity, 2026-11-28).
//
// THE CLIENT ONLY ASKS. The token is the daemon's: kept in ~/.mochiii/github.json
// (daemon/githubcred.go), the store the terminal uses, so a token connected in
// either client works in both. This client sends it once, from VS Code's own
// hidden input box, the moment it is entered, and keeps no copy -- not in a
// setting, not in the chat page, not in a field. Everything else is a question
// the daemon answers, and what is shown is its answer.
//
// WHAT IS WORTH ASKING ABOUT GOES WITH THE NEXT QUESTION, ONCE. An issue, a
// pull request and a CI failure are attached (protocol.AttachedOutput): shown
// here, then sent to the model with the next question as command output, which
// the daemon fences. A list or a status line is only shown.

import { GitHubRequest, GitHubResponse } from './daemonClient';
import { plainText } from './plainText';

export const GITHUB_TOKEN_PROMPT = "paste the GitHub token for Mochiii's own account, then enter (hidden; esc cancels)";

export const GITHUB_USAGE =
  "/github             who Mochiii is on GitHub, and this project's repository\n" +
  "/github connect     paste a token for Mochiii's own GitHub account (hidden as you type)\n" +
  "/github use         set this project's repository from its origin remote\n" +
  '/github disconnect  forget the token\n' +
  '/issue 104          an issue and its comments, attached to your next question\n' +
  '/issues [label]     the open issues\n' +
  '/pr                 the open pull requests\n' +
  '/pr 31              one pull request: checks, reviews, whether it can merge (attached)\n' +
  '/pr 31 log          why its CI failed (attached)';

export const GITHUB_CONNECT_CANCELLED = 'GitHub connect cancelled; nothing was sent or stored';
export const GITHUB_NO_TOKEN = 'no token entered; nothing was sent or stored';
export const ATTACH_NOTE = '↳ attached: it goes to the model with your next question, once, marked as command output';

// What a command and its words come to: a line to say, a question for the
// daemon, or the hidden box for a token.
export type GitHubPlan = { say: string } | { ask: GitHubRequest } | { connect: true };

// The terminal's strconv.Atoi: digits, with an optional sign.
function atoi(s: string): number {
  return /^[+-]?\d+$/.test(s) ? Number(s) : NaN;
}

// githubPlan is github.go's handleGitHubSlash, without the drawing.
export function githubPlan(name: string, rawArgs: string): GitHubPlan {
  const args = rawArgs.trim();
  const fields = args.split(/\s+/).filter((f) => f !== '');
  switch (name) {
    case 'github':
      switch (args) {
        case '':
        case 'status':
          return { ask: { action: 'status' } };
        case 'connect':
          return { connect: true };
        case 'use':
          return { ask: { action: 'use' } };
        case 'disconnect':
          return { ask: { action: 'disconnect' } };
        case 'help':
          return { say: GITHUB_USAGE };
      }
      // Never echoed: a token pasted after /github connect on one line would
      // otherwise be shown back.
      return {
        say:
          '/github takes connect, use or disconnect. To connect, type /github connect on its ' +
          'own and paste the token into the hidden box that opens.\n\n' + GITHUB_USAGE,
      };
    case 'issue': {
      const n = atoi(args);
      return Number.isInteger(n) && n >= 1 ? { ask: { action: 'issue', number: n } } : { say: '/issue <number>, like /issue 104' };
    }
    case 'issues':
      return { ask: { action: 'issues', label: args || undefined } };
    default: {
      // pr
      if (fields.length === 0) {
        return { ask: { action: 'prs' } };
      }
      const n = atoi(fields[0]);
      if (!Number.isInteger(n) || n < 1 || fields.length > 2 || (fields.length === 2 && fields[1] !== 'log')) {
        return { say: '/pr lists the open pull requests; /pr 31 shows one; /pr 31 log says why its CI failed' };
      }
      return { ask: { action: fields.length === 2 ? 'log' : 'pr', number: n } };
    }
  }
}

// formatGitHubResult is github.go's: the answer as the user reads it. Most of
// it was written on GitHub, so control characters are taken out.
export function formatGitHubResult(resp: GitHubResponse | undefined, err?: Error): string {
  if (err) {
    return '⚠ ' + plainText(err.message);
  }
  if (!resp) {
    return '⚠ the daemon gave no answer';
  }
  if (resp.error) {
    return '⚠ ' + plainText(resp.error);
  }
  return plainText((resp.text ?? '').trim());
}

// attachedCommand names the command an attached answer goes with, as the
// terminal does: an issue's is /issue, anything else attached is /pr's.
export function attachedCommand(req: GitHubRequest): string {
  return req.action === 'issue' ? '/issue' : '/pr';
}

// attachedNames lists the commands for a sentence: "/issue", "/issue and /pr".
export function attachedNames(commands: string[]): string {
  return commands.join(' and ');
}
