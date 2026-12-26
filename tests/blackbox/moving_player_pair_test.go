//go:build blackbox

package blackbox

import (
	"bytes"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Moving into range pairs a body at the last tracker position. The
// following movement takes the observer from that base to the new pose.
func TestMovingPlayerPairPositionParity(t *testing.T) {
	withWaypointColumns(t, [][2]int32{{2, 0}, {3, 0}}, func(t *testing.T, w *waypointPair) {
		const buddy = "WayBuddy"
		for i, c := range []*conformance.PlayClient{w.peer, w.buddy} {
			if err := c.Move(2.5+6*float64(i), -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{locatorBase, buddy} {
			w.command("attribute "+name+" minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		}
		ids := server.LatestVersion().IDs
		other := w.buddy.EntityID
		w.extra = []int32{ids.PlayEntityTeleportCB, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead}
		var frames []conformance.Packet
		w.observe = func(p conformance.Packet) {
			switch p.ID {
			case server.IDPlayRemoveEntity:
				r := protocol.NewPacketReader(p.Data)
				n, err := r.VarInt()
				if err != nil || n < 1 || int(n) > r.Remaining() {
					t.Fatalf("removal %x", p.Data)
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == other {
						frames = append(frames, p)
					}
				}
				if r.Remaining() != 0 {
					t.Fatalf("extra removal fields %x", p.Data)
				}
			case server.IDPlaySpawnEntity, ids.PlayEntityTeleportCB, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayRotateHead:
				id, err := protocol.NewPacketReader(p.Data).VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == other {
					frames = append(frames, p)
				}
			}
		}
		// Require the destination in both streams. A command response
		// alone can precede the first observer update in the new column.
		w.flush()
		w.command("tp WayBuddy 48.5 -60 8.5 0 0", "commands.teleport.success.location.single")
		var synced bool
		for _, f := range capturePlayCommandWithin(t, w.buddy, "help", w.receiptBudget(), server.IDPlaySyncPos) {
			if f.ID == server.IDPlaySyncPos {
				got := decodeEndCreditsPose(t, f.Data)
				if synced || got.pos != [3]float64{48.5, -60, 8.5} || got.flags != 0 {
					t.Fatalf("arrival %+v", got)
				}
				synced = true
			}
		}
		if !synced {
			t.Fatal("missing initial position sync")
		}
		if err := w.buddy.Move(48.5, -60, 8.5, 0, 0, true); err != nil {
			t.Fatal(err)
		}
		w.waitPlayerFrames("locTime", 7)
		var visible bool
		for _, f := range frames {
			if f.ID == server.IDPlayRemoveEntity {
				visible = false
				continue
			}
			if f.ID == ids.PlayEntityTeleportCB {
				x, y, z, ok := ftAbsolutePos(f.Data)
				if !ok {
					t.Fatal("short initial position")
				}
				visible = x == 48.5 && y == -60 && z == 8.5
			}
		}
		if !visible {
			t.Fatalf("unconfirmed starting body %v", frames)
		}
		step := func(x float64, yaw float32) {
			t.Helper()
			frames = nil
			if err := w.buddy.Move(x, -60, 8.5, yaw, 0, true); err != nil {
				t.Fatal(err)
			}
			w.waitPlayerFrames("locTime", 6)
			w.command(fmt.Sprintf("execute if entity @a[name=WayBuddy,x=%g,y=-60,z=8.5,distance=..0.00001]", x), "commands.execute.conditional.pass_count")
		}
		take := func(packet int32, body *protocol.Buffer) {
			t.Helper()
			if len(frames) == 0 {
				t.Fatalf("missing %#x %x", packet, body.Bytes())
			}
			if p := frames[0]; p.ID != packet || !bytes.Equal(p.Data, body.Bytes()) {
				t.Fatalf("got %#x %x, want %#x %x", p.ID, p.Data, packet, body.Bytes())
			}
			frames = frames[1:]
		}
		var lost protocol.Buffer
		lost.VarInt(1)
		lost.VarInt(other)
		var periodic protocol.Buffer
		periodic.VarInt(other)
		periodic.Raw(make([]byte, 6))
		periodic.Bool(true)
		for i, tc := range []struct {
			outside, inside float64
			absolute        bool
		}{
			{51.5, 49.5, false}, {53.5, 47.5, false}, {55.5, 45.75, true}, {51.125, 50.5, false},
			{52.5, 50.125, false}, {59.5, 49.75, true}, {56.25, 50, false}, {50.75, 50.25, false},
		} {
			t.Logf("crossing %d from %g to %g", i, tc.outside, tc.inside)
			before, after := float32(24*i+12), float32(24*i+24)
			angle := func(yaw float32) byte { return byte(int(yaw * 256 / 360)) }
			step(tc.outside, before)
			// The independent 60-frame update can coincide with either step.
			if len(frames) > 0 && frames[0].ID == ids.PlayMoveEntityPos {
				take(ids.PlayMoveEntityPos, &periodic)
			}
			take(server.IDPlayRemoveEntity, &lost)
			if len(frames) != 0 {
				t.Fatalf("after removal %v", frames)
			}
			step(tc.inside, after)
			var spawn protocol.Buffer
			spawn.VarInt(other)
			spawn.UUID(server.OfflineUUID(buddy))
			spawn.VarInt(server.EntityTypePlayer)
			spawn.Double(tc.outside)
			spawn.Double(-60)
			spawn.Double(8.5)
			spawn.Byte(0) // zero LpVec3
			spawn.Byte(0)
			spawn.Byte(angle(before))
			spawn.Byte(angle(before))
			spawn.VarInt(0)
			take(server.IDPlaySpawnEntity, &spawn)
			var motion protocol.Buffer
			motion.VarInt(other)
			if tc.absolute {
				for _, v := range []float64{tc.inside, -60, 8.5, 0, 0, 0} {
					motion.Double(v)
				}
				motion.Float(after)
				motion.Float(0)
				motion.Bool(true)
				take(ids.PlayEntityTeleportCB, &motion)
			} else {
				motion.Short(int16((tc.inside - tc.outside) * 4096))
				motion.Short(0)
				motion.Short(0)
				motion.Byte(angle(after))
				motion.Byte(0)
				motion.Bool(true)
				take(ids.PlayMoveEntityPosRot, &motion)
			}
			var head protocol.Buffer
			head.VarInt(other)
			head.Byte(angle(after))
			take(ids.PlayRotateHead, &head)
			if len(frames) > 0 {
				take(ids.PlayMoveEntityPos, &periodic)
			}
			if len(frames) != 0 {
				t.Fatalf("after return %v", frames)
			}
		}
	})
}
