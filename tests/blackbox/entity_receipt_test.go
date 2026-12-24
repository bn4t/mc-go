package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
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

func waitEntityAtBB(t *testing.T, c *conformance.PlayClient, kind string, x, y, z float64) int32 {
	t.Helper()
	typ, ok := server.EntityTypeID(kind)
	if !ok {
		t.Fatal(kind)
	}
	var id int32
	_, err := c.WaitPacket(t.Context(), func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySpawnEntity {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		eid, a := r.VarInt()
		_, b := r.UUID()
		got, d := r.VarInt()
		sx, e := r.Double()
		sy, f := r.Double()
		sz, g := r.Double()
		if a != nil || b != nil || d != nil || e != nil || f != nil || g != nil || eid <= 0 {
			t.Fatalf("invalid spawn %x", p.Data)
		}
		if got != typ || sx != x || sy != y || sz != z {
			return false
		}
		id = eid
		return true
	})
	if err != nil {
		t.Fatalf("%s spawn at %g %g %g: %v", kind, x, y, z, err)
	}
	return id
}

func coldMotionUUIDNBT(uuid [16]byte) []int32 {
	parts := make([]int32, 4)
	for i := range parts {
		parts[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	return parts
}

func entityVectorBB(t *testing.T, data map[string]any, key string) [3]float64 {
	t.Helper()
	list, ok := data[key].(nbt.List)
	if !ok || list.Elem != nbt.TagDouble || len(list.Items) != 3 {
		t.Fatalf("invalid typed %s: %#v", key, data[key])
	}
	var out [3]float64
	for i, raw := range list.Items {
		out[i], ok = raw.(float64)
		if !ok || math.IsNaN(out[i]) || math.IsInf(out[i], 0) {
			t.Fatalf("invalid %s component: %#v", key, raw)
		}
	}
	return out
}
