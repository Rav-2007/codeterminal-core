package tui

import "sync"

// THE CHAT'S ID (protocol.PromptRequest.Conversation). A server the user keeps
// running between messages (/mcp-server keep) is lent only to the turns of the
// chat that started it, so the daemon has to be told which chat a turn belongs
// to. The id is random, like clientSession, and identifies nothing but itself.
// A new one is made whenever the chat on screen stops being the one the kept
// server saw: a new chat (ctrl+n, /clear -- both go through startReset), a
// /resume, and a /rewind of the conversation.
//
// Behind a lock: the stream goroutine reads it while Update may renew it.
var conversation = struct {
	sync.Mutex
	id string
}{id: newClientSession()}

// conversationID is the chat's id now.
func conversationID() string {
	conversation.Lock()
	defer conversation.Unlock()
	return conversation.id
}

// renewConversation starts a new chat as far as kept servers are concerned.
func renewConversation() {
	id := newClientSession()
	conversation.Lock()
	conversation.id = id
	conversation.Unlock()
}
