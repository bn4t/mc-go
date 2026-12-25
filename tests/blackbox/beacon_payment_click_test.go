//go:build blackbox

package blackbox

import (
	"fmt"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func (p *beaconPairBB) gesture(v *beaconViewerBB, slot int16, button byte, mode int32, want ...string) {
	t := v.t
	t.Helper()
	var body protocol.Buffer
	body.VarInt(v.window)
	body.VarInt(v.state)
	body.Short(slot)
	body.Byte(button)
	body.VarInt(mode)
	body.VarInt(0)
	body.Bool(false)
	sendChatWirePacket(t, v.peer, server.IDPlayClickContainerSB, body.Bytes())
	label := fmt.Sprintf("slot %d button %d mode %d", slot, button, mode)
	if v == p.a {
		p.expect(label, want, nil)
	} else {
		p.expect(label, nil, want)
	}
}

func (v *beaconViewerBB) prepare(initial map[int]string, items ...string) {
	v.t.Helper()
	v.initial = initial
	v.observe = nil
	for _, item := range items {
		v.command("item replace entity @s "+item, "")
	}
	v.waitPlayerFrames("BeaconTicks", 3)
	v.observe = v.record
}

func TestBeaconPaymentClicksParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		a, b := p.a, p.b
		a.prepare(map[int]string{2: "gold_ingot*3", 3: "gold_ingot*1"}, "inventory.1 with gold_ingot 3", "inventory.2 with gold_ingot 1")
		b.prepare(map[int]string{2: "gold_ingot*3", 30: "gold_ingot*3"}, "inventory.1 with gold_ingot 3", "hotbar.2 with gold_ingot 3")
		p.open(a, 1, 4)
		p.open(b, 2, 4)
		// Shift-click moves a complete stack. A single ingot can pay.
		p.gesture(a, 1, 0, 1, "s1=0", "s28=5")
		p.gesture(a, 0, 0, 1)
		p.gesture(a, 3, 0, 1, "s0=gold_ingot*1", "s3=0")
		p.gesture(a, 2, 0, 1, "s2=0", "s29=gold_ingot*3")
		p.gesture(a, 0, 0, 1, "s0=0", "s29=gold_ingot*4")

		// A mismatched empty cursor prediction is corrected even if the
		// payment did not change. It never advances the window state.
		p.gesture(b, 1, 0, 0, "s1=0", "cursor=5")
		p.gesture(b, 0, 1, 0, "s0=1", "cursor=4")
		p.gesture(b, 0, 1, 0, "cursor=4")
		p.gesture(b, 0, 0, 0, "cursor=4")
		p.gesture(b, 1, 0, 0, "s1=4")
		p.gesture(b, 2, 0, 0, "s2=0", "cursor=gold_ingot*3")
		p.gesture(b, 0, 0, 0, "cursor=gold_ingot*3")
		p.gesture(b, 2, 0, 0, "s2=gold_ingot*3")
		p.gesture(b, 0, 0, 0, "s0=0", "cursor=1")
		p.gesture(b, 1, 0, 0, "s1=5")
		p.gesture(b, 0, 0, 0)
		p.gesture(b, 1, 0, 0, "s1=0", "cursor=5")
		p.gesture(b, 0, 2, 2, "s0=gold_ingot*1", "s30=gold_ingot*2", "cursor=5")
		p.gesture(b, 0, 2, 2, "cursor=5")
		p.gesture(b, 1, 0, 0, "s1=5")
		p.gesture(b, 0, 0, 1, "s0=0", "s30=gold_ingot*3")
		p.close(a)
		p.close(b)
	})
}

func TestBeaconPaymentRoutesParity(t *testing.T) {
	withBeaconPairBB(t, "iron_block", func(p *beaconPairBB) {
		a, b := p.a, p.b
		for _, v := range []*beaconViewerBB{a, b} {
			v.prepare(map[int]string{2: "gold_ingot*1", 3: "diamond*1", 4: "stone*1", 32: "emerald*1", 33: "netherite_ingot*2"},
				"inventory.1 with gold_ingot 1", "inventory.2 with diamond 1", "inventory.3 with stone 1",
				"hotbar.4 with emerald 1", "hotbar.5 with netherite_ingot 2")
		}
		p.open(a, 1, 4)
		p.open(b, 2, 4)
		// Both player sections can pay. If a payment already exists,
		// shift-click walks the opposite section forward instead.
		p.gesture(a, 4, 0, 1, "s4=0", "s28=stone*1")
		p.gesture(a, 32, 0, 1, "s0=emerald*1", "s32=0")
		p.gesture(a, 2, 0, 1, "s2=0", "s29=gold_ingot*1")
		p.gesture(a, 33, 0, 1, "s2=netherite_ingot*2", "s33=0")
		p.gesture(a, 0, 0, 1, "s0=0", "s36=emerald*1")
		p.gesture(a, 3, 0, 1, "s0=diamond*1", "s3=0")
		p.gesture(a, 0, 0, 1, "s0=0", "s35=diamond*1")
		p.gesture(a, 28, 0, 1, "s3=stone*1", "s28=0")
		p.gesture(a, 29, 1, 1, "s0=gold_ingot*1", "s29=0")
		p.gesture(a, 0, 0, 1, "s0=0", "s34=gold_ingot*1")

		p.gesture(b, 2, 0, 0, "s2=0", "cursor=gold_ingot*1")
		p.gesture(b, 0, 0, 0, "s0=gold_ingot*1")
		p.gesture(b, 3, 0, 0, "s3=0", "cursor=diamond*1")
		p.gesture(b, 0, 1, 0, "s0=diamond*1", "cursor=gold_ingot*1")
		p.gesture(b, 0, 0, 0, "s0=gold_ingot*1", "cursor=diamond*1")
		p.gesture(b, 3, 0, 0, "s3=diamond*1")
		p.gesture(b, 4, 0, 0, "s4=0", "cursor=stone*1")
		p.gesture(b, 0, 0, 0, "cursor=stone*1")
		p.gesture(b, 0, 1, 0, "cursor=stone*1")
		p.gesture(b, 4, 0, 0, "s4=stone*1")
		p.gesture(b, 0, 0, 0, "s0=0", "cursor=gold_ingot*1")
		p.gesture(b, 0, 1, 0, "s0=gold_ingot*1")
		p.gesture(b, 0, 1, 0, "s0=0", "cursor=gold_ingot*1")
		p.gesture(b, 2, 0, 0, "s2=gold_ingot*1")
		p.gesture(b, 0, 0, 0)
		p.gesture(b, 0, 5, 2, "s0=netherite_ingot*1", "s33=netherite_ingot*1")
		p.gesture(b, 0, 5, 2)
		p.gesture(b, 0, 4, 2, "s0=emerald*1", "s32=netherite_ingot*1")
		p.gesture(b, 0, 4, 2, "s0=netherite_ingot*1", "s32=emerald*1")
		p.gesture(b, 0, 0, 1, "s0=0", "s33=netherite_ingot*2")
		p.close(a)
		p.close(b)
	})
}
