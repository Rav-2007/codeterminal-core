package protocol

// THE NAMES AN @ OFFERS (2026-12-11). Typing "@ret" in the terminal's prompt
// opens a list of the project's files to pick from. The daemon answers it,
// from the walk list_directory and grep follow and through read_file's gate,
// so the list never offers a file that attaching would refuse (attached.go).

// FilesRequest asks for project paths matching what was typed after @.
// Answered by a daemon that names FeatureAttachedFiles.
type FilesRequest struct {
	ProtocolVersion int `json:"protocol_version"`

	// Files is the discriminator, like RulesRequest.Rules.
	Files bool `json:"files"`

	// Query is the text after the @, as typed: "ret", "app/re". "" lists the
	// project's top.
	Query string `json:"query,omitempty"`

	// Limit is how many paths to return; 0 is the daemon's default, and the
	// daemon caps it.
	Limit int `json:"limit,omitempty"`
}

// FilesResponse answers a FilesRequest.
type FilesResponse struct {
	ProtocolVersion int `json:"protocol_version"`

	// Paths are project-relative and slash-separated, best match first. A
	// folder's ends in "/".
	Paths []string `json:"paths,omitempty"`

	// Error is why there is no list, for the log; the popup shows nothing.
	Error string `json:"error,omitempty"`
}
