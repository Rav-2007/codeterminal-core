package editapply

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// MaxEditFileBytes is the most the edit pipeline reads of one file: an edit's
// target, the backup of one, a session's manifest, the .gitignore it amends.
//
// BOUNDED SINCE 2026-12-09. Each of those was an os.ReadFile, which reads the
// file whatever its size. A command can make a file of any size in the project
// or in the daemon's working copy, and a sparse one costs no disk, so the next
// edit, undo or checkpoint restore of it read all of it into memory, then
// searched it and, for Go, parsed it. 16 MB is sixteen times the most the index
// or read_file reads of a file (1 MB) and above the large lockfiles people do
// edit, and an edit holds a few copies of a file that size without strain.
const MaxEditFileBytes = 16 << 20

// ErrFileTooLarge is in the chain of every refusal of a file past
// MaxEditFileBytes, so a caller can tell that state apart without the wording.
var ErrFileTooLarge = errors.New("the file is larger than an edit reads")

// readFileBounded is os.ReadFile, refusing a file past MaxEditFileBytes. Its
// errors are os.Open's for a missing or unreadable file, so os.IsNotExist and
// describeFileError read them as they read os.ReadFile's.
func readFileBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only
	return readAllBounded(f)
}

// readAllBounded reads r to its end, refusing more than MaxEditFileBytes. The
// bound is on the read itself, not on a size taken before it, so a file that
// grows in between is read only to one byte past the bound, and refused.
func readAllBounded(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxEditFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxEditFileBytes {
		return nil, fmt.Errorf("%w (%d MB)", ErrFileTooLarge, MaxEditFileBytes>>20)
	}
	return data, nil
}
