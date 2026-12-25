package blackbox

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The owner can receive effects and passenger lists for an ID that it
// has not yet seen in Add Entity. Keep the original order and identify
// the replacement independently on both connections.
type seatConversionTraceBB struct {
	t            *testing.T
	bundled      bool
	old, next    int32
	lastTeleport int32
	events       []string
}

func (v *seatConversionTraceBB) record(p conformance.Packet) {
	v.t.Helper()
	ids := server.LatestVersion().IDs
	switch p.ID {
	case ids.PlayBundleDelimiter:
		v.bundled = !v.bundled
	case server.IDPlaySpawnEntity:
		a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
		if !ok {
			v.t.Fatal("bad spawn")
		}
		name, _ := server.EntityTypeName(a.typ)
		if name != "zombified_piglin" && (name != "piglin" || a.x != 5.5) {
			return
		}
		if !v.bundled || a.x != 5.5 || a.y != -50 || a.z != 8.5 {
			v.t.Fatalf("spawn %s at %v %v %v bundled %v", name, a.x, a.y, a.z, v.bundled)
		}
		if name == "piglin" {
			v.old = a.eid
		} else {
			v.next = a.eid
		}
		v.events = append(v.events, "pair "+name)
	case server.IDPlayRemoveEntity:
		r := protocol.NewPacketReader(p.Data)
		n, err := r.VarInt()
		if err != nil {
			v.t.Fatal(err)
		}
		for range n {
			id, err := r.VarInt()
			if err != nil {
				v.t.Fatal(err)
			}
			if v.old != 0 && id == v.old {
				if v.bundled || n != 1 || r.Remaining() != 0 {
					v.t.Fatalf("bad removal %x", p.Data)
				}
				v.events = append(v.events, "remove piglin")
			}
		}
	case server.IDPlaySyncPos:
		r := protocol.NewPacketReader(p.Data)
		id, err := r.VarInt()
		if err != nil || v.lastTeleport != 0 && id != v.lastTeleport+1 || v.bundled {
			v.t.Fatalf("bad teleport %x", p.Data)
		}
		v.lastTeleport = id
		payload, err := r.Read(r.Remaining())
		if err != nil {
			v.t.Fatal(err)
		}
		v.events = append(v.events, fmt.Sprintf("position %x", payload))
	case ids.PlaySetPassengers, server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect:
		v.events = append(v.events, fmt.Sprintf("%t/%x/%x", v.bundled, p.ID, p.Data))
	}
}

func TestFrozenMountedZombificationParity(t *testing.T) {
	withMountedClockBB(t, "ride SeatClock mount @e[tag=seat,limit=1]", func(c *mountedClockBB) {
		t := c.t
		ids := server.LatestVersion().IDs
		w := &combatClock{t: t, peer: openChatTestPeer(t, c.addr, "SeatWatch")}
		w.freezeAt(4, 8.5, -50, 10.5, map[[2]int32]bool{{0, 0}: true})
		if w.age != c.age {
			t.Fatalf("game time changed on observer join %d to %d", c.age, w.age)
		}
		// Both peers must see the original body before the atomic mount.
		owner, watch := &seatConversionTraceBB{t: t}, &seatConversionTraceBB{t: t}
		c.extra = []int32{ids.PlaySetPassengers, ids.PlayBundleDelimiter, server.IDPlaySyncPos, server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect}
		w.extra = c.extra
		c.observe = owner.record
		w.observe = watch.record
		c.command(`summon piglin 5.5 -50 8.5 {Tags:["seat"],TimeInOverworld:268,NoGravity:1b,PersistenceRequired:1b,active_effects:[{id:"minecraft:speed",duration:500}]}`, "commands.summon.success")
		deadline := time.Now().Add(10 * time.Second)
		for owner.old == 0 || watch.old == 0 {
			if time.Now().After(deadline) {
				t.Fatalf("missing initial pair %v %v", owner.events, watch.events)
			}
			if w.now() != c.age || c.now() != c.age {
				t.Fatal("advanced before mount")
			}
		}
		if owner.old != watch.old {
			t.Fatalf("different mount IDs %d %d", owner.old, watch.old)
		}
		sawInitial, sawConverted := false, false
		c.follow(60, func(n int, m map[string]any) {
			t.Helper()
			effects := map[string]rideEffectBB{"minecraft:speed": {0, 500 - n, 0}}
			if n < 33 {
				if m["counter"] != float64(268+n) || m["health"] != float64(16) {
					t.Fatalf("before conversion at tick %d: %v", n, m)
				}
				sawInitial = sawInitial || n > 0
			} else {
				if m["counter"] != nil || m["health"] != float64(20) {
					t.Fatalf("after conversion at tick %d: %v", n, m)
				}
				effects["minecraft:nausea"] = rideEffectBB{0, 233 - n, 0}
				sawConverted = true
			}
			c.checkEffects(m, effects)
		})
		if w.now() != c.age || c.now() != c.age || !sawInitial || !sawConverted {
			t.Fatal("missing clock sample")
		}
		if owner.next == 0 || owner.next == owner.old || watch.next != owner.next || owner.bundled || watch.bundled {
			t.Fatalf("incomplete pairs %v/%v", owner, watch)
		}
		old, next, player := owner.old, owner.next, c.peer.EntityID
		packet := func(inBundle bool, kind int32, fields ...int32) string {
			var b protocol.Buffer
			for _, v := range fields {
				b.VarInt(v)
			}
			return fmt.Sprintf("%t/%x/%x", inBundle, kind, b.Bytes())
		}
		pos := func(y float64, flags int32) string {
			var b protocol.Buffer
			b.Double(5.5)
			b.Double(y)
			b.Double(8.5)
			for range 3 {
				b.Double(0)
			}
			b.Float(0)
			b.Float(0)
			b.Int(flags)
			return fmt.Sprintf("position %x", b.Bytes())
		}
		const update, clear = server.IDPlayUpdateMobEffect, server.IDPlayRemoveMobEffect
		seats := ids.PlaySetPassengers
		occupied := packet(false, seats, old, 1, player)
		transfer := packet(false, seats, next, 1, player)
		pair := packet(true, seats, next, 1, player)
		empty := packet(false, seats, next, 0)
		exit := pos(-50+float64(float32(1.95)), 0x1f8)
		want := []string{
			"pair piglin", pos(-50+float64(float32(2.0125))-.6, 0x18), packet(false, update, old, 0, 0, 500, 6), occupied,
			packet(false, clear, old, 0), packet(false, seats, old, 0), exit,
			pos(-48.6, 0x18), transfer, packet(false, update, next, 0, 0, 467, 6), packet(false, update, next, 8, 0, 200, 6),
			"pair zombified_piglin", pair, "remove piglin",
			packet(false, clear, next, 0), packet(false, clear, next, 8), empty, exit,
		}
		// Only the simultaneous effect removals on exit have map order.
		if len(owner.events) == len(want) {
			slices.Sort(owner.events[len(want)-4 : len(want)-2])
			slices.Sort(want[len(want)-4 : len(want)-2])
		}
		if !slices.Equal(owner.events, want) {
			t.Fatalf("rider got %v want %v", owner.events, want)
		}
		want = []string{"pair piglin", occupied, "pair zombified_piglin", pair, "remove piglin", transfer, empty}
		if !slices.Equal(watch.events, want) {
			t.Fatalf("observer got %v want %v", watch.events, want)
		}
	})
}
