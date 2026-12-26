//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Use a controller beside the targets. Both outer columns are already
// in the viewer's completed terrain batches throughout this test.
func TestDefaultEntityViewParity(t *testing.T) {
	const owner, viewer = "RangeGuide", "RangeGuest"
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "3", "simulation-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(owner, viewer)}, func(s *server.Server) { s.ViewDistance = 3; s.SimulationDistance = 3 })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, owner, 29.5)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			// Leave Client Information absent until after the first sample.
			// Require terrain delivery for both columns even for negative cases.
			c := compactSaveOpen(t, ctx, host.addr, 776, viewer)
			p := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
			var batch, resident [4]bool
			terrain := func(q conformance.Packet) {
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlayChunkData:
					x, e := r.Int()
					z, f := r.Int()
					if e != nil || f != nil {
						t.Fatal("short column")
					}
					if (x == 2 || x == 3) && z == 0 {
						batch[x] = true
					}
				case server.IDPlayChunkBatchDone:
					for x, sent := range batch {
						resident[x] = resident[x] || sent
					}
					batch = [4]bool{}
				case server.IDPlayForgetChunk:
					key, err := r.Long()
					if err != nil || r.Remaining() != 0 {
						t.Fatal("malformed forget")
					}
					if key == 2 || key == 3 {
						batch[key] = false
						resident[key] = false
					}
				}
			}
			for _, q := range c.InitialPackets() {
				terrain(q)
			}
			if err := c.Command("tp @s 8.5 -60 0.5"); err != nil {
				t.Fatal(err)
			}
			noteUseFence(t, ctx, c, "arrive-view", terrain)
			if err := c.Move(8.5, -60, .5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			if !resident[2] || !resident[3] {
				waitNoteUsePacket(t, ctx, c, "both view columns", func(q conformance.Packet) bool { terrain(q); return resident[2] && resident[3] })
			}
			if got := entityVectorBB(t, p.query(c.EntityID, terrain), "Pos"); got != [3]float64{8.5, -60, .5} {
				t.Fatalf("viewer entered at %v", got)
			}
			enableInventoryClock(p)
			ids := map[int32]int{}
			positions := []float64{40.5, 40.625, 56.5, 56.625}
			for i, x := range positions {
				ids[d.spawnAt("cow", x, -60, fmt.Sprintf("[\"cap%d\"]", i))] = i + 1
			}
			var seen [5]bool
			watch := func(q conformance.Packet) {
				terrain(q)
				r := protocol.NewPacketReader(q.Data)
				switch q.ID {
				case server.IDPlaySpawnEntity:
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if i, ok := ids[id]; ok {
						if seen[i] {
							t.Fatalf("duplicate add %d", id)
						}
						seen[i] = true
					}
				case server.IDPlayRemoveEntity:
					n, err := r.VarInt()
					if err != nil || n < 0 || int(n) > r.Remaining() {
						t.Fatal("bad removal")
					}
					for range n {
						id, err := r.VarInt()
						if err != nil {
							t.Fatal(err)
						}
						if i, ok := ids[id]; ok {
							if !seen[i] {
								t.Fatalf("unknown removal %d", id)
							}
							seen[i] = false
						}
					}
					if r.Remaining() != 0 {
						t.Fatal("trailing removal")
					}
				}
			}
			for _, view := range []int{-1, 3, 0, 127, 1, 3, 255, 2, 4} {
				if view >= 0 {
					sendChatWirePacket(t, p.client, server.IDPlayClientInfoSB, clientInformationBody(byte(view)))
				}
				if err := p.client.Move(8.5, -60, .5, 0, 0, true); err != nil {
					t.Fatal(err)
				}
				waitInventoryFrames(p, watch)
				wide := view >= 3 && view <= 127
				want := [5]bool{false, true, wide, wide, false}
				if seen != want || !resident[2] || !resident[3] {
					t.Fatalf("view %d targets at 32, 32.125, 48 and 48.125: %v, want %v, resident %v", view, seen[1:], want[1:], resident)
				}
				for id, i := range ids {
					live := d.query(id, nil)
					if pos := entityVectorBB(t, live, "Pos"); pos != [3]float64{positions[i-1], -60, .5} {
						t.Fatalf("target %d moved to %v", id, pos)
					}
				}
			}
			d.expectAge(age)
		})
	}
}
