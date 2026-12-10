package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// THE OFFER IS AN ORDINARY KEY OF THE HANDSHAKE, and absent when there is none:
// a client from before it reads the same handshake it always did.
func TestTheTaskOfferRidesTheHandshakeAsOneKey(t *testing.T) {
	at := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	hs := HandshakeResponse{ProtocolVersion: ProtocolVersion, Ok: true, HandshakeExtras: HandshakeExtras{
		TaskOffer: &TaskOffer{ID: "20261210-093000-abcd", Mode: "fix", Interrupted: true, Updated: at, Segments: 2}}}
	data, err := json.Marshal(hs)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatal(err)
	}
	if _, ok := top["task_offer"]; !ok {
		t.Fatalf("no top-level task_offer key in %s", data)
	}
	var back HandshakeResponse
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.TaskOffer == nil || *back.TaskOffer != *hs.TaskOffer {
		t.Errorf("round trip = %+v, want %+v", back.TaskOffer, hs.TaskOffer)
	}

	none, err := json.Marshal(HandshakeResponse{ProtocolVersion: ProtocolVersion, Ok: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(none), "task_offer") {
		t.Errorf("a handshake with no offer carries the key: %s", none)
	}
}
