import * as assert from 'assert';

import {
  INSTRUCTIONS_USAGE,
  answeredLine,
  changedInstructionsLine,
  changedSkillsLine,
  formatInstructionsResult,
  instructionsCommandFor,
  instructionsStatus,
  needsAnswer,
  noInstructionsText,
  questionDetail,
  questionTitle,
  sizeAndLines,
  viewedInstructions,
} from '../../instructionsCommands';

// /instructions AND THE QUESTION ABOUT MOCHIII.md, in the terminal's words
// (clients/tui/instructions.go). Pure: no daemon, no VS Code.

suite('instructions: the words', () => {
  test('each /instructions form asks the daemon what the terminal asks', () => {
    assert.deepStrictEqual(instructionsCommandFor(''), { kind: 'request', req: { action: 'state' } });
    assert.deepStrictEqual(instructionsCommandFor('on'), { kind: 'request', req: { action: 'trust' } });
    assert.deepStrictEqual(instructionsCommandFor('OFF'), { kind: 'request', req: { action: 'distrust' } });
    assert.deepStrictEqual(instructionsCommandFor('view'), { kind: 'request', req: { action: 'view' } });
    assert.deepStrictEqual(instructionsCommandFor('add  run make check '), {
      kind: 'request',
      req: { action: 'append', text: 'run make check' },
    });
    assert.deepStrictEqual(instructionsCommandFor('write'), { kind: 'request', req: { action: 'state' }, asked: 'write' });
    assert.deepStrictEqual(instructionsCommandFor('import'), { kind: 'request', req: { action: 'state' }, asked: 'import' });
    assert.deepStrictEqual(instructionsCommandFor('draft'), { kind: 'draft' });
    assert.deepStrictEqual(instructionsCommandFor('add'), {
      kind: 'say',
      text: 'usage: /instructions add <text>   adds one line to MOCHIII.md',
    });
    assert.deepStrictEqual(instructionsCommandFor('nonsense'), { kind: 'say', text: INSTRUCTIONS_USAGE });
  });

  test('a line added carries no control characters', () => {
    const cmd = instructionsCommandFor('add a\u001b[31mred‮thing');
    assert.strictEqual(cmd.kind, 'request');
    const text = (cmd as { req: { text?: string } }).req.text ?? '';
    assert.ok(!/[\u001b‮]/.test(text), `control characters reached the daemon: ${JSON.stringify(text)}`);
  });

  test('sizes read as the terminal reads them', () => {
    assert.strictEqual(sizeAndLines(512, 1), '512 bytes, 1 line');
    assert.strictEqual(sizeAndLines(2150, 54), '2.1 KB, 54 lines');
  });

  test('a change is said with its size', () => {
    assert.strictEqual(
      changedInstructionsLine({ lines: 12, lines_seen: 9 }),
      'MOCHIII.md changed since you last saw it (+3 lines) — /instructions to read it'
    );
    assert.strictEqual(
      changedInstructionsLine({ lines: 9, lines_seen: 9 }),
      'MOCHIII.md changed since you last saw it (edited) — /instructions to read it'
    );
    assert.strictEqual(
      changedSkillsLine(['+deploy', '~migrate', '-old']),
      "This project's skills changed since you last saw them (deploy added, migrate changed, old removed) — /skills to read them"
    );
  });

  test('the status says whether the file is in use, and what to do', () => {
    const resp = { exists: true, bytes: 30, lines: 2, trusted: true, preview: 'line one\nline two' };
    const out = instructionsStatus(resp);
    assert.ok(out.startsWith('MOCHIII.md — 30 bytes, 2 lines · in use in this project'), out);
    assert.ok(out.includes('  line one\n  line two\n'), out);
    assert.ok(instructionsStatus({ exists: true, decided: true }).includes('not used here (/instructions on uses it)'));
    assert.ok(instructionsStatus({ exists: true }).includes('not answered yet: your next question asks whether to use it'));
  });

  test('each answer of the daemon is said; an error is never a success', () => {
    assert.strictEqual(formatInstructionsResult({ action: 'trust' }, { error: 'no file' }), '⚠ no file');
    assert.strictEqual(formatInstructionsResult({ action: 'trust' }, undefined, new Error('down')), '⚠ down');
    assert.strictEqual(
      formatInstructionsResult({ action: 'distrust' }, { exists: true, decided: true }),
      'MOCHIII.md is not used in this project. /instructions on uses it.'
    );
    assert.strictEqual(
      formatInstructionsResult({ action: 'state' }, { exists: false, importable: 'CLAUDE.md' }),
      noInstructionsText('CLAUDE.md')
    );
    assert.ok(noInstructionsText('CLAUDE.md').includes("/instructions import   start from this project's CLAUDE.md"));
    assert.ok(!noInstructionsText(undefined).includes('/instructions import'));
    assert.ok(
      formatInstructionsResult({ action: 'state' }, { exists: true, bytes: 1, lines: 1 }, undefined, 'write').startsWith(
        'MOCHIII.md already exists.'
      )
    );
    assert.strictEqual(
      viewedInstructions({ text: 'one\n\n', truncated: true }),
      '── MOCHIII.md, as the model gets it (only its first 32 KB is used) ──\none\n── end of MOCHIII.md ──'
    );
  });
});

suite('instructions: when to ask', () => {
  test('a question waits only for an unanswered project with something to answer for', () => {
    assert.strictEqual(needsAnswer(undefined, 0), false, 'nothing in the project');
    assert.strictEqual(needsAnswer({ exists: true }, 0), true, 'a file nobody answered for');
    assert.strictEqual(needsAnswer({ exists: true, decided: true }, 0), false, 'answered');
    assert.strictEqual(needsAnswer({ exists: true, decided: true }, 3), false, 'answered, with commands');
    assert.strictEqual(needsAnswer({ exists: true, unreadable: 'too big' }, 0), false, 'a file that cannot be used');
    assert.strictEqual(needsAnswer({ exists: false }, 2), true, 'commands only');
    assert.strictEqual(needsAnswer({ exists: false, skills: 1 }, 0), true, 'a skill only');
  });

  test('the question names what the project has, and that the question waits', () => {
    const st = { exists: true, bytes: 2150, lines: 54 };
    assert.strictEqual(questionTitle(st, 0), 'This project has instructions for Mochiii in MOCHIII.md (2.1 KB, 54 lines).');
    assert.strictEqual(
      questionTitle({ ...st, skills: 2 }, 1),
      'This project has instructions for Mochiii in MOCHIII.md (2.1 KB, 54 lines), a command in .mochiii/commands and 2 skills in .mochiii/skills.'
    );
    const detail = questionDetail(st, 0);
    assert.ok(detail.includes('whoever can change the repository wrote them'), detail);
    assert.ok(detail.includes('your question waits for your answer'), detail);
    assert.ok(questionDetail({ exists: false }, 1).startsWith('It came with the repository'));
  });

  test('the line after an answer says what it kept and how to change it', () => {
    assert.strictEqual(
      answeredLine({ exists: true }, 0, true),
      'Using MOCHIII.md from now on. /instructions off stops using it.'
    );
    assert.strictEqual(answeredLine({ exists: true }, 0, false), 'MOCHIII.md is not used here. /instructions on uses it.');
    assert.strictEqual(
      answeredLine({ exists: false }, 2, false),
      "This project's commands and skills are not used here. /instructions on uses them."
    );
  });
});

// THE BIDI CONTROLS, AS IN THE TERMINAL (clients/tui/sanitize.go, 2026-12-12):
// plainText is what every shown text passes through here, and a right-to-left
// override reorders what a webview draws.
suite('plainText: the bidi controls', () => {
  test('the embeddings, overrides and isolates go; the marks and the text stay', async () => {
    const { plainText } = await import('../../plainText');
    const controls = ['‪', '‫', '‬', '‭', '‮', '⁦', '⁧', '⁨', '⁩'];
    for (const c of controls) {
      assert.strictEqual(plainText(`rm ${c}gpj.exe`), 'rm gpj.exe', `U+${c.charCodeAt(0).toString(16)} survived`);
    }
    assert.strictEqual(plainText('a‎b‏c؜d'), 'a‎b‏c؜d', 'the marks were taken');
    assert.strictEqual(plainText('שלום world\n\tok'), 'שלום world\n\tok');
  });
});
