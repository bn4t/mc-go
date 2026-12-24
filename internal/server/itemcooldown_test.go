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

func TestThrowInventoryWrap(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "ThrowWrap")
	p.setMode(GameModeSurvival)
	p.invState.Store(32767)
	p.inv[slotOffhand] = ItemStack{ID: world.ItemIDs["wind_charge"], Count: 1}
	s.throwHandItem(p, 1, p.inv[slotOffhand], "wind_charge", 0, -30, 10)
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
