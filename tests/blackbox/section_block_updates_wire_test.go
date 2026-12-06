package blackbox

import (
	"context"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSectionBlockUpdatesWireParity(t *testing.T) {
	const name = "SectionWire"
	const sectionUpdate = 0x54
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor(name)}, nil)
	defer targets.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, name)
			const z = 2
			const y = -60
			if err := peer.Command("fill -2 -60 2 -1 -60 2 minecraft:stone"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == sectionUpdate })
			if err != nil {
				t.Fatalf("section block update: %v", err)
			}
			r := protocol.NewPacketReader(p.Data)
			packed, err := r.Long()
			const section = -1<<42 | ((-4) & (1<<20 - 1))
			if err != nil || packed != section {
				t.Fatalf("section position %#x, error %v, want %#x", packed, err, int64(section))
			}
			n, err := r.VarInt()
			if err != nil || n != 2 {
				t.Fatalf("section update count %d, error %v", n, err)
			}
			localPos := func(x int) int64 { return int64((x&15)<<8 | (z&15)<<4 | y&15) }
			want := map[int64]bool{localPos(-2): true, localPos(-1): true}
			for range n {
				entry, err := r.VarLong()
				pos := entry & 0xfff
				if err != nil || entry>>12 != int64(server.StateStone) || !want[pos] {
					t.Fatalf("section update entry %#x, error %v", entry, err)
				}
				delete(want, pos)
			}
			if r.Remaining() != 0 || len(want) != 0 {
				t.Fatalf("section body has %d trailing bytes and missing positions %v", r.Remaining(), want)
			}
		})
	}
}
