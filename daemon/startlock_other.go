//go:build !unix

package main

import "mochiii/protocol"

// acquireStartupLock has nothing to order where the address is a named pipe:
// it leaves no file to judge stale, and its bind refuses a second instance
// itself (reclaimStaleSocket). See startlock_unix.go.
func acquireStartupLock(protocol.Address) (release func(), err error) {
	return func() {}, nil
}
