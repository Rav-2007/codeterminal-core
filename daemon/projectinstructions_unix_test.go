//go:build unix

package main

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mochiii/protocol"
)

// A MOCHIII.md THAT IS NOT A PLAIN FILE IS NOT READ, AND NOTHING WAITS ON IT.
// The repository decides what is at the path, and the file is read at every
// connection: a named pipe there used to hold the open, and with it every
// handshake, for good.
//
// Neuter check: drop the IsRegular case from readProjectTextFile, and the
// handshake below never returns.
func TestAnInstructionsFileThatIsNotAPlainFileIsNotRead(t *testing.T) {
	srv := instructionsServer(t, "")
	if err := syscall.Mkfifo(filepath.Join(srv.workspace, protocol.InstructionsFile), 0o644); err != nil {
		t.Skipf("no named pipes here: %v", err)
	}

	done := make(chan protocol.HandshakeExtras, 1)
	go func() {
		done <- srv.instructionsHandshake(protocol.HandshakeRequest{Capabilities: []string{protocol.CapInstructions}})
	}()
	select {
	case hs := <-done:
		if hs.Instructions == nil || hs.Instructions.Unreadable == "" {
			t.Errorf("a named pipe was not reported as unreadable: %+v", hs.Instructions)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handshake is waiting on a named pipe")
	}
	if srv.trustedInstructions() != nil {
		t.Error("a named pipe was used as the instructions")
	}
}
