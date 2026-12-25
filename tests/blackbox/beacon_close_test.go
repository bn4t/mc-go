//go:build blackbox

package blackbox

import (
	"fmt"
	"math"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Both players should see a single anonymous forward toss with the
// stack sent once in pairing and again after its first tracker move.
type beaconTossBB struct {
	viewer *beaconViewerBB
	x      float64
	left   int32
	amount int32
	item   int32
}

func watchBeaconTossBB(v *beaconViewerBB, x float64, left int32) *beaconTossBB {
	q := &beaconTossBB{viewer: v, x: x, left: left, amount: 1}
	v.extra = append(v.extra, server.IDPlaySetPlayerInventory, server.LatestVersion().IDs.PlayMoveEntityPos)
	v.observe = q.record
	return q
}

func (q *beaconTossBB) record(p conformance.Packet) {
	v := q.viewer
	t := v.t
	r := protocol.NewPacketReader(p.Data)
	number := func() int32 {
		n, e := r.VarInt()
		if e != nil {
			t.Fatal(e)
		}
		return n
	}
	emit := func(event string) { v.events = append(v.events, event) }
	ingot, _ := world.ItemID("iron_ingot")
	expectIron := func(n int32) {
		stack, err := readSlotBB(r)
		if err != nil || stack != (server.ItemStack{ID: ingot, Count: n}) {
			t.Fatalf("expected %d ingots in %x", n, p.Data)
		}
	}
	switch p.ID {
	case server.IDPlayContainerClose:
		if number() != v.window {
			t.Fatalf("wrong window %x", p.Data)
		}
		emit("close")
	case server.IDPlayContainerSlot:
		if number() != 0 {
			v.record(p)
			return
		}
		state := number()
		id, err := r.Short()
		if err != nil || id != 36 {
			t.Fatalf("unexpected restored slot %x", p.Data)
		}
		expectIron(q.left)
		emit(fmt.Sprintf("inventory=%d", state))
	case server.IDPlaySetPlayerInventory:
		if number() != 0 {
			t.Fatalf("unexpected cursor destination %x", p.Data)
		}
		expectIron(q.left)
		emit("return")
	case server.IDPlaySpawnEntity:
		item, _ := server.EntityTypeID("item")
		a, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
		if !ok {
			t.Fatalf("bad spawn %x", p.Data)
		}
		if a.typ != item {
			return
		}
		if q.item != 0 || a.eid <= 0 || a.x != q.x || a.y != -60+float64(float32(1.62))-float64(float32(.3)) || a.z != 8.5 || a.data != 0 || !(math.Hypot(a.vx, a.vz-.3) <= .0202 && math.Abs(a.vy-.1) <= .1002) {
			t.Fatalf("bad payment drop %+v after %d", a, q.item)
		}
		q.item = a.eid
		emit("item")
		return
	case server.LatestVersion().IDs.PlayMoveEntityPos:
		if number() != q.item || q.item == 0 {
			return
		}
		dx, a := r.Short()
		dy, b := r.Short()
		dz, c := r.Short()
		ground, d := r.Byte()
		if a != nil || b != nil || c != nil || d != nil || dx != 0 || dy != 0 || dz != 0 || ground != 0 {
			t.Fatalf("bad frozen move %x", p.Data)
		}
		emit("move")
	case server.IDPlayEntityMetadata:
		if number() != q.item || q.item == 0 {
			return
		}
		index, e := r.Byte()
		if e != nil || index != 8 || number() != 7 {
			t.Fatalf("unexpected item metadata %x", p.Data)
		}
		expectIron(q.amount)
		if end, e := r.Byte(); e != nil || end != 255 {
			t.Fatalf("more metadata %x", p.Data)
		}
		emit("stack")
	default:
		v.record(p)
		return
	}
	if r.Remaining() != 0 {
		t.Fatalf("trailing packet bytes %x", p.Data)
	}
}

func checkBeaconTossBB(c *combatClock) {
	c.t.Helper()
	args := c.command("data get entity @e[type=item,sort=nearest,limit=1]", "commands.data.entity.query")
	if len(args) != 2 {
		c.t.Fatalf("no payment drop %v", args)
	}
	r := snbtReader{s: mobKBComponentTextBB(args[1])}
	m, _ := r.value().(map[string]any)
	stack, _ := m["Item"].(map[string]any)
	if r.truncated || stack["id"] != "minecraft:iron_ingot" || stack["count"] != float64(1) || m["PickupDelay"] != float64(40) || m["Age"] != float64(0) || m["Thrower"] != nil || m["Owner"] != nil {
		c.t.Fatalf("unexpected payment drop %v", m)
	}
}

func TestBeaconCloseParity(t *testing.T) {
	withBeaconPairBB(t, "stone", func(p *beaconPairBB) {
		p.open(p.a, 1, 0)
		p.open(p.b, 2, 0)
		p.take()
		p.pay(4)
		a, b := watchBeaconTossBB(p.a, 6.5, 4), watchBeaconTossBB(p.b, 6.5, 4)
		var close protocol.Buffer
		close.VarInt(p.a.window)
		sendChatWirePacket(p.a.t, p.a.peer, server.IDPlayCloseContainerSB, close.Bytes())
		p.expect("client paid close", []string{"return", "item", "stack", "move", "stack", "inventory=3"}, []string{"item", "stack", "move", "stack"})
		if a.item != b.item {
			p.a.t.Fatalf("different payment drops %d and %d", a.item, b.item)
		}
		checkBeaconTossBB(p.a.combatClock)
		p.b.command("setblock 8 -60 8 air", "commands.setblock.success")
		p.expect("unlit removal", []string{"sound=155"}, []string{"sound=155", "close"})
	})
}

func TestBeaconReachParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		p.open(p.a, 1, 4)
		p.open(p.b, 2, 4)
		p.take()
		p.pay(4)
		const inside, outside = 17.975, 17.99
		move := func(x float64) {
			p.a.command(fmt.Sprintf("tp @s %.4f -60 8.5 0 0", x), "commands.teleport.success.location.single")
			if err := p.a.peer.Move(x, -60, 8.5, 0, 0, true); err != nil {
				p.a.t.Fatal(err)
			}
		}
		// Horizontal distance to the closest face combines with the
		// viewer's eye height. Both feet positions are outside the old radius.
		move(inside)
		p.expect("inside", nil, nil)
		p.choose(4, "speed", "", "p1=1")
		p.pay(3)
		a, b := watchBeaconTossBB(p.a, outside, 3), watchBeaconTossBB(p.b, outside, 3)
		move(outside)
		p.expect("out of range", []string{"close", "return", "item", "stack", "move", "stack", "inventory=3"}, []string{"item", "stack", "move", "stack"})
		if a.item != b.item {
			p.a.t.Fatalf("different payment drops %d and %d", a.item, b.item)
		}
		checkBeaconTossBB(p.a.combatClock)
		p.a.submit("haste", "regeneration")
		p.expect("selection after range close", nil, nil)
		p.checkBlock(4, "speed", "")
		p.b.command("setblock 8 -60 8 stone", "commands.setblock.success")
		p.expect("active replacement", []string{"sound=155"}, []string{"sound=155", "close"})
	})
}
