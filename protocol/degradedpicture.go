package protocol

// DegradedPictureReadAsText: the model cannot see pictures, so the text in
// the question's pictures was read by OCR on this machine and sent to it as
// text instead (daemon/ocr.go). The answer is about what the picture SAYS:
// its layout, colours and anything that is not text never reached the model,
// and a character may have been misread. Detail names the pictures, in words
// for the person, and the terminal shows it in the transcript.
//
// In a file of its own, as DegradedReasoningEffort is, so protocol.go keeps
// its lines where they were.
const DegradedPictureReadAsText = "picture_read_as_text"
