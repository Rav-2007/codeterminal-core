package protocol

// COMMAND OUTPUT A CLIENT ATTACHES TO ONE QUESTION.
//
// A client's own commands -- /git, /search -- print text the user may want to
// ask about. That text used to reach the model by being left in the transcript
// as an ASSISTANT turn and re-sent as history with every later question: words
// the model never wrote, in its own voice, every time. And they are not the
// user's words either. `git status` prints file and branch names chosen by
// whoever made the repository; a search over saved chats prints whatever those
// chats held.
//
// So the client sends the output ONCE, with the next question, in this field --
// and the DAEMON puts it in front of the model, marked as what it is. The fence
// is the daemon's and not the client's for the same reason every other fence
// is: the daemon is the one place that neutralises a forged tag, scrubs a
// secret and bounds the size, and a client that did those itself would be a
// second copy that could drift.

// FeatureAttachedOutput: PromptRequest.Attached is understood. A daemon without
// it ignores the field, so a client must check before promising the user that
// the output was sent.
const FeatureAttachedOutput = "attached_output"

// AttachedOutput is the output of one local command, or -- Kind
// AttachedKindFile -- a file of the project the user named in the question.
type AttachedOutput struct {
	// Command is the command as the user typed its name: "/git", "/search".
	// The daemon accepts a short lower-case command name and nothing else.
	Command string `json:"command"`
	// Output is what the command printed, as the client showed it.
	Output string `json:"output"`
	// Kind is "" for a command's output, or AttachedKindFile. Additive.
	Kind string `json:"kind,omitempty"`
	// Path is the file or folder as the user wrote it after @, without the @.
	// Kind AttachedKindFile only. The client sends the name and never the
	// file: the daemon reads it (daemon/attachedfile.go).
	Path string `json:"path,omitempty"`
	// Lines is the range written after the path, "40" or "40-90"; "" is the
	// whole file.
	Lines string `json:"lines,omitempty"`
}

// @FILE MENTIONS (2026-12-11). "why does @app/retry.go:40-90 give up" sends
// that file's lines with the question, once. The client finds the mentions and
// sends their names; the daemon reads each one through the gate read_file
// uses, so a mention reaches exactly what the agent could read in the project
// and nothing else -- not .git, not .mochiii, not a secrets file, not a link
// out, not a file outside. It bounds, scrubs and fences what it read, and says
// what it did with each name on a message of its own ahead of the answer
// (TokenExtras.Attached), so the client's line about it is the daemon's word.

// FeatureAttachedFiles: AttachedOutput's Kind AttachedKindFile is read and
// reported, and FilesRequest is answered. A daemon without it ignores a file
// entry, so the client checks before saying anything was attached.
const FeatureAttachedFiles = "attached_files"

// AttachedKindFile is AttachedOutput.Kind for a file or folder of the project.
const AttachedKindFile = "file"

// AttachedFile is what the daemon did with one mentioned file or folder.
type AttachedFile struct {
	// Path is the project-relative path it read, slash-separated; a folder's
	// ends in "/". For a refusal, the path as the user wrote it.
	Path string `json:"path"`
	// Lines is the range attached, "40-90"; "" for a whole file or a folder.
	Lines string `json:"lines,omitempty"`
	// Bytes is how much went to the model.
	Bytes int `json:"bytes,omitempty"`
	// Cut is how many bytes of the file were left out, past the bound.
	Cut int64 `json:"cut,omitempty"`
	// Names is how many names a folder's listing holds, and More how many it
	// left out.
	Names int `json:"names,omitempty"`
	More  int `json:"more,omitempty"`
	// Refused is why nothing was attached, in words for the user ("it looks
	// like a secrets file"); "" when it was attached.
	Refused string `json:"refused,omitempty"`
	// Kind is AttachedKindImage for a picture, whose Lines is then its size as
	// sent ("1568×882"); "" for a file or folder. Additive.
	Kind string `json:"kind,omitempty"`
}
