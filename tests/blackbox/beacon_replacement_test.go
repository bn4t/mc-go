//go:build blackbox

package blackbox

import (
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// A held right-click can send several Use Item On requests before the
// first Open Screen is displayed. Do not send Close Container between
// them. The other viewer has a separate paid slot throughout.
func TestBeaconReplacementParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		a, b := p.a, p.b
		b.command("setblock 8 -60 7 chest", "commands.setblock.success")
		p.open(a, 1, 4)
		p.open(b, 1, 4)
		p.gesture(b, 1, 0, 0, "s1=0", "cursor=5")
		p.gesture(b, 0, 0, 0, "s0=1", "cursor=4")
		p.gesture(b, 1, 0, 0, "s1=4")
		p.take()
		p.pay(4)
		av, bv := watchBeaconTossBB(a, 6.5, 4), watchBeaconTossBB(b, 6.5, 4)
		a.initial = map[int]string{1: "0", 28: "4"}
		sendBeaconUseBB(a.combatClock, 8, 0, 2)
		p.expect("paid replacement", []string{"close", "return", "item", "stack", "open", "content", "p0=4", "p1=0", "p2=0", "move", "stack", "ack=2"}, []string{"item", "stack", "move", "stack"})
		if av.item <= 0 || av.item != bv.item {
			a.t.Fatalf("different payment drops %d and %d", av.item, bv.item)
		}
		checkBeaconTossBB(a.combatClock)
		// A frozen item tracker still refreshes its position every 60
		// frames. Check the first refresh, then retire this exact item
		// on both clients before the sequence of unrelated menu changes.
		a.waitPlayerFrames("BeaconTicks", 60)
		p.expect("frozen payment update", []string{"move"}, []string{"move"})
		for _, q := range []*beaconTossBB{av, bv} {
			q.viewer.observe = func(pkt conformance.Packet) {
				if pkt.ID != server.IDPlayRemoveEntity {
					q.record(pkt)
					return
				}
				r := protocol.NewPacketReader(pkt.Data)
				n, e := r.VarInt()
				id, f := r.VarInt()
				if e != nil || f != nil || n != 1 || id != q.item || r.Remaining() != 0 {
					q.viewer.t.Fatalf("unexpected payment removal %x", pkt.Data)
				}
				q.viewer.events = append(q.viewer.events, "remove")
			}
		}
		a.command("kill @e[type=item,limit=1]", "commands.kill.success.single")
		p.expect("remove payment", []string{"remove"}, []string{"remove"})
		a.observe, b.observe = av.record, bv.record
		sendBeaconUseBB(a.combatClock, 8, 0, 3)
		p.expect("empty replacement", []string{"close", "open", "content", "p0=4", "p1=0", "p2=0", "ack=3"}, nil)
		a.observe = func(pkt conformance.Packet) {
			switch pkt.ID {
			case server.IDPlayOpenScreen:
				r := protocol.NewPacketReader(pkt.Data)
				id, e := r.VarInt()
				kind, k := r.VarInt()
				if e != nil || k != nil || id != a.window+1 || kind != 2 {
					a.t.Fatalf("unexpected chest open %x", pkt.Data)
				}
				checkBeaconTagBB(a.t, r, map[string]any{"translate": "container.chest"})
				a.window = id
				a.events = append(a.events, "chest")
			case server.IDPlayContainerContent:
				r := protocol.NewPacketReader(pkt.Data)
				id, e := r.VarInt()
				state, h := r.VarInt()
				n, k := r.VarInt()
				if e != nil || h != nil || k != nil || id != a.window || n != 63 || state != 1 {
					a.t.Fatalf("unexpected chest content %x", pkt.Data)
				}
				for i := int32(0); i <= n; i++ {
					var want server.ItemStack
					if i == 54 {
						want = server.ItemStack{ID: world.ItemIDs["iron_ingot"], Count: 4}
					}
					if got, err := readSlotBB(r); err != nil || got != want {
						a.t.Fatalf("chest slot %d got %+v err %v want %+v", i, got, err, want)
					}
				}
				if r.Remaining() != 0 {
					a.t.Fatalf("trailing chest content %x", pkt.Data)
				}
				a.events = append(a.events, "contents")
			default:
				av.record(pkt)
			}
		}
		sendBeaconUseBB(a.combatClock, 7, 0, 4)
		p.expect("beacon to chest", []string{"close", "sound=350", "chest", "contents", "ack=4"}, []string{"sound=350"})
		// Even an invalid combination is ignored in an unrelated menu.
		a.submit("regeneration", "poison")
		p.expect("selection while viewing chest", nil, nil)
		p.checkBlock(4, "", "")
		a.observe = av.record
		sendBeaconUseBB(a.combatClock, 8, 0, 5)
		p.expect("chest to beacon", []string{"close", "sound=348", "open", "content", "p0=4", "p1=0", "p2=0", "ack=5"}, []string{"sound=348"})
		b.submit("speed", "speed")
		p.expect("other payment intact", []string{"sound=156", "p1=1", "p2=1"}, []string{"sound=156", "s0=0", "p1=1", "p2=1"})
		p.checkBlock(4, "speed", "speed")
		p.close(a)
		p.close(b)
	})
}
