// plainText: text a person or GitHub wrote, or the daemon said, with control
// characters taken out before it is shown (the terminal's sanitizeText does the
// same for its screen). Newlines and tabs stay.
export function plainText(s: string): string {
  // eslint-disable-next-line no-control-regex
  return s.replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, '');
}
