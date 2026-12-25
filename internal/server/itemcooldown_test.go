package server

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

type cooldownReceipt struct {
	group string
	ticks int32
}

func checkCooldownReceipts(t *testing.T, sess *Session, want ...cooldownReceipt) {
	t.Helper()
	var got []cooldownReceipt
	for _, packet := range entityPackets(t, sess) {
		if packet.id != sess.ids().PlayCooldown {
			continue
		}
		r := protocol.NewPacketReader(packet.data)
		group, a := r.String()
		ticks, b := r.VarInt()
		if a != nil || b != nil || r.Remaining() != 0 {
			t.Fatalf("malformed cooldown %x", packet.data)
		}
		got = append(got, cooldownReceipt{group, ticks})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("cooldowns %v, want %v", got, want)
	}
}

func TestCooldownPlayerFrames(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "ItemClock")
	sess.active.Store(true)
	s.clock.base = 900000
	s.clock.setFrozen(true)
	s.addCooldown(sess, "wind_charge", 10)
	s.addCooldown(sess, "ender_pearl", 20)
	checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:wind_charge", 10}, cooldownReceipt{"minecraft:ender_pearl", 20})
	if sess.cooldownReady("wind_charge") || sess.cooldownReady("ender_pearl") {
		t.Fatal("world base aged a new cooldown")
	}
	// A disconnected or not yet admitted owner cannot consume an item frame.
	sess.active.Store(false)
	s.playerTick()
	sess.active.Store(true)
	s.SprintTicks(7)
	s.playerTick()
	checkCooldownReceipts(t, sess)
	if sess.cooldownReady("wind_charge") {
		t.Fatal("nine frames freed a ten-frame cooldown")
	}
	s.playerTick()
	checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:wind_charge", 0})
	if !sess.cooldownReady("wind_charge") || sess.cooldownReady("ender_pearl") {
		t.Fatal("cooldown groups crossed")
	}
	for range 9 {
		s.playerTick()
	}
	checkCooldownReceipts(t, sess)
	if sess.cooldownReady("ender_pearl") {
		t.Fatal("pearl expired a frame early")
	}
	s.playerTick()
	checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:ender_pearl", 0})
	s.playerTick()
	checkCooldownReceipts(t, sess)
	if len(sess.cooldowns) != 0 || s.TickCount() != 900008 {
		t.Fatalf("groups %v, world age %d", sess.cooldowns, s.TickCount())
	}
}

func TestCooldownExpiryAfterBlockAck(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "ShortClock")
	sess.active.Store(true)
	s.clock.setFrozen(true)
	for _, duration := range []int32{0, 1, 2} {
		s.addCooldown(sess, "egg", duration)
		checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:egg", duration})
		s.sendBlockAck(sess, 10+duration)
		s.sendBlockAck(sess, 7)
		s.playerTick()
		var frames []string
		for _, q := range entityPackets(t, sess) {
			r := protocol.NewPacketReader(q.data)
			switch q.id {
			case sess.ids().PlayBlockChangedAck:
				seq, err := r.VarInt()
				if err != nil || seq != 10+duration || r.Remaining() != 0 {
					t.Fatalf("ack %x", q.data)
				}
				frames = append(frames, "ack")
			case sess.ids().PlayCooldown:
				group, e := r.String()
				left, f := r.VarInt()
				if e != nil || f != nil || group != "minecraft:egg" || left != 0 || r.Remaining() != 0 {
					t.Fatalf("expiry %x", q.data)
				}
				frames = append(frames, "expiry")
			}
		}
		want := []string{"ack"}
		if duration < 2 {
			want = append(want, "expiry")
		}
		if !slices.Equal(frames, want) || sess.cooldownReady("egg") != (duration < 2) {
			t.Fatalf("duration %d frames %v, want %v", duration, frames, want)
		}
		s.playerTick()
		if duration == 2 {
			checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:egg", 0})
		} else {
			checkCooldownReceipts(t, sess)
		}
	}
}

func TestCooldownRearm(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "Rearm")
	s.addCooldown(p, "ender_pearl", 2)
	p.tickCooldowns()
	s.addCooldown(p, "ender_pearl", 3)
	checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:ender_pearl", 2}, cooldownReceipt{"minecraft:ender_pearl", 3})
	for range 2 {
		p.tickCooldowns()
	}
	checkCooldownReceipts(t, p)
	if p.cooldownReady("ender_pearl") {
		t.Fatal("old deadline cleared the new one")
	}
	p.tickCooldowns()
	checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:ender_pearl", 0})
}

// Exercise the dispatch path. Calling throwHandItem directly misses the
// case where a cooldown entry mistakenly makes the item edible.
func TestCooldownThrowDispatch(t *testing.T) {
	for _, c := range []struct {
		name        string
		hand, delay int32
	}{{"ender_pearl", 0, 20}, {"wind_charge", 1, 10}} {
		if _, edible := foodTable[c.name]; edible {
			t.Fatalf("%s registered as food", c.name)
		}
		for _, hunger := range []int32{defaultFood, 8} {
			s := simulationTestServer(t)
			p := entityViewer(t, s, 776, "Throws")
			p.setMode(GameModeSurvival)
			p.food = hunger
			_, slot := p.stackForHand(c.hand)
			p.inv[slot] = ItemStack{ID: world.ItemIDs[c.name], Count: 3}
			use := func(seq int32) {
				var b protocol.Buffer
				b.VarInt(c.hand)
				b.VarInt(seq)
				b.Float(0)
				b.Float(-35)
				s.handleUseItemPacket(p, protocol.Packet{ID: IDPlayUseItemSB, Data: b.Bytes()})
			}
			use(1)
			use(2)
			if p.eatingTicks != 0 || p.food != hunger || p.inv[slot].Count != 2 || p.cooldownReady(c.name) {
				t.Fatalf("%s hunger %d use %d food %d stack %d", c.name, hunger, p.eatingTicks, p.food, p.inv[slot].Count)
			}
			shots := 0
			for _, e := range s.entities.All() {
				if e.Type == mustEntityType(c.name) && e.arrowShooter == p.entityID.Load() {
					shots++
				}
			}
			if shots != 1 {
				t.Fatalf("%s launches %d", c.name, shots)
			}
			checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:" + c.name, c.delay})
			for range c.delay {
				p.tickCooldowns()
			}
			use(3)
			if p.inv[slot].Count != 1 {
				t.Fatalf("%s did not resume at %d ticks", c.name, c.delay)
			}
			checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:" + c.name, 0}, cooldownReceipt{"minecraft:" + c.name, c.delay})
		}
	}
	if _, food := foodTable["chorus_fruit"]; !food || defaultUseCooldownTicks["chorus_fruit"] != 20 {
		t.Fatal("chorus fruit must have both components")
	}
}

func TestThrowInventoryWrap(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "ThrowWrap")
	p.setMode(GameModeSurvival)
	p.invState.Store(32767)
	p.inv[slotOffhand] = ItemStack{ID: world.ItemIDs["wind_charge"], Count: 1}
	s.throwHandItem(p, 1, p.inv[slotOffhand], "wind_charge", 0, -30)
	if !p.inv[slotOffhand].Empty() || p.invState.Load() != 0 {
		t.Fatalf("last charge count %d state %d", p.inv[slotOffhand].Count, p.invState.Load())
	}
	var got []int32
	for _, packet := range entityPackets(t, p) {
		switch packet.id {
		case p.ids().PlayCooldown, p.ids().PlayContainerSlot, p.ids().PlayContainerContent:
			got = append(got, packet.id)
		}
	}
	if want := []int32{p.ids().PlayCooldown, p.ids().PlayContainerContent}; !slices.Equal(got, want) {
		t.Fatalf("inventory sequence %#x, want %#x", got, want)
	}
}
