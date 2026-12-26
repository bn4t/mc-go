//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A traveler and a resident see different registrations. Keep every
// marker, including identical replacements. Only the two player bodies
// are in scope since the old dimension can also contain generated mobs.
func TestWaypointDimensionParity(t *testing.T) {
	withWaypointPair(t, func(t *testing.T, w *waypointPair) {
		// The official server can spend more than ten seconds preparing a
		// remote Nether column. Keep both clients' packet observations active.
		w.receiptTimeout = time.Minute
		const buddy = "WayBuddy"
		const tp = "commands.teleport.success.location.single"
		const task = "chat.type.advancement.task"
		players := [2]*conformance.PlayClient{w.peer, w.buddy}
		for i, p := range players {
			if err := p.Move(2.5+6*float64(i), -60, 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
		}
		// Eliminate motion through the air above the Nether roof.
		for _, name := range []string{locatorBase, buddy} {
			w.command("attribute "+name+" minecraft:gravity base set 0", "commands.attribute.base_value.set.success")
		}
		w.command("waypoint modify WayBuddy color gold", "commands.waypoint.modify.color")
		w.command("waypoint modify LocatorBase style set cave:exit", "commands.waypoint.modify.style")
		ids := []int32{0x8a, server.IDPlayRespawn, server.IDPlaySyncPos, server.IDPlaySpawnEntity, server.IDPlayRemoveEntity}
		w.extra = ids
		var events [2][]string
		see := func(i int, f conformance.Packet) {
			other := players[1-i].EntityID
			add := func(s string) { events[i] = append(events[i], s) }
			switch f.ID {
			case server.IDPlaySpawnEntity:
				a, ok := fwDecodeSpawn(fwPkt{id: f.ID, data: f.Data})
				if !ok {
					t.Fatal("short spawn")
				}
				if a.typ == server.EntityTypePlayer {
					if a.eid != other {
						t.Fatalf("spawn %d want %d", a.eid, other)
					}
					add("spawn")
				}
			case server.IDPlayRemoveEntity:
				r := protocol.NewPacketReader(f.Data)
				n, err := r.VarInt()
				if err != nil || n <= 0 || int(n) > r.Remaining() {
					t.Fatal("bad removal list")
				}
				for range n {
					id, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if id == other {
						if n != 1 {
							t.Fatal("batched player removal")
						}
						add("remove")
					}
				}
				if r.Remaining() != 0 {
					t.Fatal("trailing removal fields")
				}
			case server.IDPlayRespawn:
				add("respawn")
			case server.IDPlaySyncPos:
				add("sync")
			case 0x8a:
				add(fmt.Sprintf("%x", f.Data))
			case server.IDPlaySystemChatCB:
				if key := chatKey(f.Data); i == 0 && (key == tp || key == task) {
					add(key)
				}
			}
		}
		w.observe = func(f conformance.Packet) { see(0, f) }
		flush := func() {
			w.waitPlayerFrames("locTime", 3)
			for _, f := range capturePlayCommandWithin(t, w.buddy, "help", w.receiptBudget(), ids...) {
				see(1, f)
			}
			w.now()
		}
		flush()
		marker := func(name string, kind int32, fields ...int32) string {
			var b protocol.Buffer
			b.VarInt(0)
			b.Bool(true)
			b.UUID(server.OfflineUUID(name))
			if name == buddy {
				b.String("minecraft:default")
				b.Bool(true)
				b.Byte(0xff)
				b.Byte(0xaa)
				b.Byte(0)
			} else {
				b.String("cave:exit")
				b.Bool(false)
			}
			b.VarInt(kind)
			for _, v := range fields {
				if kind == 3 {
					b.Float(math.Float32frombits(uint32(v)))
				} else {
					b.VarInt(v)
				}
			}
			return fmt.Sprintf("%x", b.Bytes())
		}
		bearing := func(name string, bits uint32) string { return marker(name, 3, int32(bits)) }
		const overworld = "overworld"
		const nether = "the_nether"
		dropBase := rangeMarker(locatorBase, 1, 0, -1)
		dropBuddy := rangeMarker(buddy, 1, 0, -1)
		baseChunk := marker(locatorBase, 2, 0, 0)
		near := marker(buddy, 1, 7, -60, 8)
		roof := marker(buddy, 1, 8, 132, 8)
		far := marker(buddy, 2, 7, 0)
		east := bearing(buddy, 0x3fc90fdb)
		west := bearing(locatorBase, 0xbfc90fdb)
		for _, tc := range []struct {
			actor         int
			dim           string
			x             float64
			issuer, guest []string
			pair          bool
		}{
			{1, nether, 8.5, []string{"remove", dropBuddy, task, tp}, []string{"respawn", "remove", dropBase, "sync"}, false},
			{1, overworld, 7.5, []string{near, "spawn", near, near, tp}, []string{"respawn", baseChunk, "sync", marker(locatorBase, 1, 2, -60, 8)}, true},
			{0, nether, 2.5, []string{"respawn", "remove", dropBuddy, "sync", task, tp}, []string{"remove", dropBase}, false},
			{1, nether, 8.5, []string{roof, "spawn", roof, roof, tp}, []string{"respawn", baseChunk, "sync", marker(locatorBase, 1, 2, 132, 8)}, true},
			{1, overworld, 7.5, []string{"remove", dropBuddy, tp}, []string{"respawn", "remove", dropBase, "sync"}, false},
			{1, nether, 115.5, []string{far, far, far, tp}, []string{"respawn", baseChunk, "sync", baseChunk}, false},
			{1, overworld, 7.5, []string{dropBuddy, tp}, []string{"respawn", dropBase, "sync"}, false},
			{1, nether, -412.5, []string{east, east, east, tp}, []string{"respawn", west, "sync", west}, false},
			{0, overworld, 2.5, []string{"respawn", dropBuddy, "sync", tp}, []string{dropBase}, false},
			{1, overworld, 7.5, []string{near, "spawn", near, near, tp}, []string{"respawn", baseChunk, "sync", marker(locatorBase, 1, 2, -60, 8)}, true},
		} {
			y := -60
			if tc.dim == nether {
				y = 132
			}
			target := buddy
			if tc.actor == 0 {
				target = "@s"
			}
			cmd := fmt.Sprintf("execute in minecraft:%s run tp %s %.1f %d 8.5", tc.dim, target, tc.x, y)
			events = [2][]string{}
			w.command(cmd, tp)
			flush()
			p := players[tc.actor]
			sendChatWirePacket(t, p, server.IDPlayPlayerLoadedSB, nil)
			flush()
			if !slices.Equal(events[0], tc.issuer) || !slices.Equal(events[1], tc.guest) {
				t.Fatalf("%s before move got %v and %v, want %v and %v", cmd, events[0], events[1], tc.issuer, tc.guest)
			}
			events = [2][]string{}
			if err := p.Move(tc.x, float64(y), 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			flush()
			var want []string
			if tc.pair {
				want = []string{"spawn"}
			}
			if !slices.Equal(events[tc.actor], want) || len(events[1-tc.actor]) != 0 {
				t.Fatalf("%s on first move got %v, want traveler %v only", cmd, events, want)
			}
		}
	})
}
