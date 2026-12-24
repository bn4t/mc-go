package blackbox

import (
	"bytes"
	"context"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Numbered entity queries fence actions on the gameplay packet stream.
// Chat replies alone can arrive before a preceding interaction is applied.
func requestEntityDataBB(t *testing.T, client *conformance.PlayClient, tx, id int32) {
	t.Helper()
	var q protocol.Buffer
	q.VarInt(tx)
	q.VarInt(id)
	sendChatWirePacket(t, client, server.IDPlayEntityTagQuerySB, q.Bytes())
}

func readEntityDataBB(t *testing.T, ctx context.Context, client *conformance.PlayClient, expected int32, observe func(conformance.Packet)) map[string]any {
	t.Helper()
	p, err := client.WaitPacket(ctx, func(p conformance.Packet) bool {
		if observe != nil {
			observe(p)
		}
		return p.ID == server.IDPlayTagQueryCB || p.ID == server.IDPlayDisconnect
	})
	if err != nil || p.ID == server.IDPlayDisconnect {
		t.Fatalf("entity query %d lost its receipt: packet %#x, error %v", expected, p.ID, err)
	}
	r := bytes.NewReader(p.Data)
	tx, a := protocol.ReadVarInt(r)
	raw, b := nbt.ReadUnnamed(r)
	tag, ok := raw.(map[string]any)
	if a != nil || b != nil || tx != expected || r.Len() != 0 || !ok {
		t.Fatalf("entity query %d got %d %T, %d trailing bytes, errors %v/%v", expected, tx, raw, r.Len(), a, b)
	}
	return tag
}
