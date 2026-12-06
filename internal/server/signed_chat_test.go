package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
)

func TestSignedChatHistoryMatchesSignatureBytes(t *testing.T) {
	first, equivalent := chatSignature{1}, chatSignature{1}
	var state chatDeliveryState
	state.record(&signedPlayerMessage{signature: &first})
	state.record(&signedPlayerMessage{signature: &equivalent})
	if len(state.tracked) != chatLastSeenSize+1 || len(state.cache) != 1 {
		t.Fatalf("equivalent signatures produced %d tracked entries and %d cache entries", len(state.tracked), len(state.cache))
	}
	var body protocol.Buffer
	state.writeLastSeen(&body, []*chatSignature{&first})
	if want := []byte{1, 1}; !bytes.Equal(body.Bytes(), want) {
		t.Fatalf("want one reference to the first cache slot, got %x", body.Bytes())
	}
}
