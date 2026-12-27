package server

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestHopperTransfersChestToChest(t *testing.T) {
	s := New("unused")
	base := world.Pos{X: 4, Y: 4, Z: 4}
	above := world.Pos{X: 4, Y: 5, Z: 4}
	below := world.Pos{X: 4, Y: 3, Z: 4}
	chest, _ := world.BlockState("chest")
	hopper, _ := world.BlockState("hopper")
	s.setBlockAndBroadcast("x", above, chest)
	s.setBlockAndBroadcast("x", base, hopper)
	s.setBlockAndBroadcast("x", below, chest)

	s.chestAt(s.dims[dimOverworld], above).slots[0] = ItemStack{ID: world.ItemIDs["stone"], Count: 3}

	for i := 0; i < 20; i++ {
		s.storageTickStep()
	}
	h := s.hopperAt(s.dims[dimOverworld], base)
	if !h.slots[0].Empty() && h.slots[0].ID == world.ItemIDs["stone"] {
		// It may already have moved on to the lower chest.
	}
	lower := s.chestAt(s.dims[dimOverworld], below)
	total := int32(0)
	s.dims[dimOverworld].chests.mu.Lock()
	for i := range lower.slots {
		if lower.slots[i].ID == world.ItemIDs["stone"] {
			total += lower.slots[i].Count
		}
	}
	s.dims[dimOverworld].chests.mu.Unlock()
	if total == 0 {
		t.Fatalf("stone never reached the lower chest; hopper=%+v", h.slots)
	}
}

func TestHopperTransferDelay(t *testing.T) {
	sender := &hopperData{tickOrder: 2}
	sand := ItemStack{ID: world.ItemIDs["sand"], Count: 1}
	for _, tc := range []struct {
		name         string
		sender       *hopperData
		order        uint64
		before, want int32
		stock        bool
	}{
		{"early", sender, 1, -1, 7, false},
		{"late", sender, 3, 0, 8, false},
		{"short", sender, 1, 4, 7, false},
		{"ordinary", sender, 1, 8, 7, false},
		{"extended", sender, 1, 9, 9, false},
		{"occupied", sender, 3, 2, 2, true},
		{"scheduled", nil, 1, 3, 8, false},
	} {
		h := hopperData{tickOrder: tc.order, cooldown: tc.before}
		if tc.stock {
			h.slots[4] = sand
		}
		moving := sand.withCount(4)
		if !h.acceptTransfer(&moving, tc.sender) || !moving.Empty() || h.slots[0] != sand.withCount(4) || h.cooldown != tc.want {
			t.Errorf("%s received %+v remaining %+v cooldown %d want %d", tc.name, h.slots[0], moving, h.cooldown, tc.want)
		}
	}
	h := hopperData{cooldown: 3}
	for i := range h.slots {
		h.slots[i] = sand.withCount(64)
	}
	moving := sand
	if h.acceptTransfer(&moving, sender) || moving != sand || h.cooldown != 3 {
		t.Fatal("full hopper accepted input or changed delay")
	}
}

func TestHopperPowerControls(t *testing.T) {
	s := New("unused")
	t.Cleanup(s.Stop)
	d := s.dims[dimOverworld]
	p := world.Pos{X: 2, Y: 70, Z: 2}
	below := world.Pos{X: 2, Y: 69, Z: 2}
	west := world.Pos{X: 1, Y: 70, Z: 2}
	east := world.Pos{X: 3, Y: 70, Z: 2}
	power, air := world.BlockStateMust("redstone_block"), world.Air
	set := func(pos world.Pos, b world.Block) { s.setBlockAndBroadcast("T", pos, b) }
	set(below, world.BlockStateMust("barrel"))
	set(east, power)
	set(p, world.BlockStateMust("hopper"))
	h := s.hopperAt(d, p)
	h.cooldown = 2
	h.slots[2] = ItemStack{ID: world.ItemIDs["sand"], Count: 2}
	check := func(enabled bool, count, cooldown int32) {
		t.Helper()
		state := world.BlockProperties(d.w.GetBlock(p))
		if state["enabled"] != boolStr(enabled) || state["facing"] != "down" || h != s.peekHopper(d, p) || h.cooldown != cooldown || h.slots[2].Count != count {
			t.Fatalf("hopper state %v, item count %d, cooldown %d", state, h.slots[2].Count, h.cooldown)
		}
	}
	check(false, 2, 2)
	set(west, power)
	set(east, air)
	for i := 0; i < 3; i++ {
		s.storageTickStep()
	}
	check(false, 2, 0)
	set(west, air)
	check(true, 2, 0)
	s.storageTickStep()
	check(true, 1, 8)
	set(east, power)
	s.storageTickStep()
	check(false, 1, 7)
}

func TestHopperOpenPackets(t *testing.T) {
	s := New("unused")
	c, pr, _ := joinPlay(t, s, "Hopper")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)
	sess := s.findSessionByName("Hopper")
	pos := world.Pos{X: 8, Y: -61, Z: 0}
	hopper, _ := world.BlockState("hopper")
	s.setBlockAndBroadcast("Hopper", pos, hopper)
	drainToQuiet(t, pr)

	s.openHopper(sess, pos)
	os, err := waitPacket(t, pr, IDPlayOpenScreen)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(os.Data)
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	if typ, err := r.VarInt(); err != nil || typ != menuHopper {
		t.Fatalf("menu type = %d, err %v (want %d)", typ, err, menuHopper)
	}
	cc, err := waitPacket(t, pr, IDPlayContainerContent)
	if err != nil {
		t.Fatal(err)
	}
	cr := protocol.NewPacketReader(cc.Data)
	_, _ = cr.VarInt()
	_, _ = cr.VarInt()
	if n, err := cr.VarInt(); err != nil || n != hopperMenuSlots {
		t.Fatalf("hopper slots = %d, err %v (want %d)", n, err, hopperMenuSlots)
	}
}

func TestHopperClickTransfer(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Hopper", 0.5, 0.5, 0.5)
	pos := world.Pos{X: 4, Y: 4, Z: 4}
	hopper, _ := world.BlockState("hopper")
	s.setBlockAndBroadcast("Hopper", pos, hopper)
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: world.ItemIDs["stone"], Count: 2})
	s.openHopper(sess, pos)
	sess.windowMu.Lock()
	w := sess.window
	sess.windowMu.Unlock()

	// Pick hotbar (menu 5) then place into hopper slot 0.
	s.handleHopperClick(sess, w, w.hopper, 32, 0, 0)
	s.handleHopperClick(sess, w, w.hopper, 0, 0, 0)
	h := s.hopperAt(s.dims[dimOverworld], pos)
	if h.slots[0] != (ItemStack{ID: world.ItemIDs["stone"], Count: 2}) {
		t.Fatalf("hopper slot = %+v", h.slots[0])
	}
}
