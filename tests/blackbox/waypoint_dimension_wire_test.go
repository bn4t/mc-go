//go:build blackbox

package blackbox

import (
	"context"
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
		dest := waypointArrival{actor: -1}
		see := w.watchBodies(t, &dest)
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
			w.events = [2][]string{}
			dest = waypointArrival{actor: tc.actor, x: int32(math.Floor(tc.x)) >> 4, z: 0}
			w.command(cmd, tp)
			w.flush()
			p := players[tc.actor]
			if !dest.done {
				ctx, cancel := context.WithTimeout(t.Context(), w.receiptBudget())
				_, err := p.WaitPacket(ctx, func(f conformance.Packet) bool {
					see(tc.actor, f)
					return dest.done
				})
				cancel()
				if err != nil || !dest.done {
					t.Fatalf("%s missing destination batch %+v: %v", cmd, dest, err)
				}
			}
			sendChatWirePacket(t, p, server.IDPlayPlayerLoadedSB, nil)
			w.flush()
			// On a Nether arrival the official server can pair the
			// resident just after Sync Position, before refining the marker.
			// Require the same single spawn across the two windows.
			early := tc.pair && tc.dim == nether && slices.Contains(w.events[1], "spawn")
			if early {
				tc.guest = slices.Insert(slices.Clone(tc.guest), 3, "spawn")
				t.Logf("%s paired during arrival", cmd)
			}
			if !slices.Equal(w.events[0], tc.issuer) || !slices.Equal(w.events[1], tc.guest) {
				t.Fatalf("%s before move got %v and %v, want %v and %v", cmd, w.events[0], w.events[1], tc.issuer, tc.guest)
			}
			w.events = [2][]string{}
			if err := p.Move(tc.x, float64(y), 8.5, 0, 0, true); err != nil {
				t.Fatal(err)
			}
			w.flush()
			var want []string
			if tc.pair && !early {
				want = []string{"spawn"}
			}
			if !slices.Equal(w.events[tc.actor], want) || len(w.events[1-tc.actor]) != 0 {
				t.Fatalf("%s on first move got %v, want traveler %v only", cmd, w.events, want)
			}
		}
	})
}

// A column counts only after Respawn, the position sync and completion
// of the chunk batch that actually carried it.
type waypointArrival struct {
	actor                       int
	x, z                        int32
	respawn, sync, column, done bool
}

func (d *waypointArrival) observe(t *testing.T, f conformance.Packet) {
	t.Helper()
	switch f.ID {
	case server.IDPlayRespawn:
		if d.respawn {
			t.Fatal("duplicate Respawn")
		}
		d.respawn = true
	case server.IDPlaySyncPos:
		if !d.respawn || d.sync {
			t.Fatal("unexpected position sync")
		}
		d.sync = true
	case server.IDPlayChunkData:
		if !d.sync {
			return
		}
		r := protocol.NewPacketReader(f.Data)
		x, a := r.Int()
		z, b := r.Int()
		if a != nil || b != nil {
			t.Fatal("short chunk header")
		}
		if x == d.x && z == d.z {
			d.column = true
		}
	case server.IDPlayChunkBatchDone:
		if d.column {
			d.done = true
		}
	}
}

// Keep tracking both players while reading through chunk responses and
// command receipts. Other entities in generated chunks are out of scope.
func (w *waypointPair) watchBodies(t *testing.T, dest *waypointArrival) func(int, conformance.Packet) {
	t.Helper()
	players := [2]*conformance.PlayClient{w.peer, w.buddy}
	ids := []int32{0x8a, server.IDPlayRespawn, server.IDPlaySyncPos, server.IDPlaySpawnEntity, server.IDPlayRemoveEntity}
	if dest != nil {
		ids = append(ids, server.IDPlayChunkData, server.IDPlayChunkBatchDone)
	}
	w.extra = ids

	see := func(i int, f conformance.Packet) {
		other := players[1-i].EntityID
		add := func(s string) { w.events[i] = append(w.events[i], s) }
		if dest != nil && i == dest.actor {
			dest.observe(t, f)
		}
		switch f.ID {
		case server.IDPlayDisconnect:
			t.Fatal("disconnected during tracking")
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
			if key := chatKey(f.Data); i == 0 && (key == "commands.teleport.success.location.single" || key == "chat.type.advancement.task") {
				add(key)
			}
		}
	}
	w.observe = func(f conformance.Packet) { see(0, f) }
	w.flush = func() {
		w.waitPlayerFrames("locTime", 3)
		for _, f := range capturePlayCommandWithin(t, w.buddy, "help", w.receiptBudget(), ids...) {
			see(1, f)
		}
		w.now()
	}
	w.flush()
	return see
}
