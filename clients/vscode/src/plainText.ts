// plainText: text a person or GitHub wrote, or the daemon said, with control
// characters taken out before it is shown (the terminal's sanitizeText does the
// same for its screen). Newlines and tabs stay.
//
// THE BIDI CONTROLS GO TOO, as in the terminal (clients/tui/sanitize.go
// sanBidiControl, 2026-12-12): the embeddings and overrides U+202A-U+202E and
// the isolates U+2066-U+2069. A webview applies them, so "Trojan Source" works
// here as in an editor: text whose right-to-left override turns its tail
// around reads as one thing and is another. The marks (U+200E, U+200F, U+061C)
// stay: they cannot turn a run of text around, and right-to-left writing uses
// them.
export function plainText(s: string): string {
  // eslint-disable-next-line no-control-regex
  return s.replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g, '');
}
