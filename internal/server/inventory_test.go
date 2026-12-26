package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestSlotCodecRoundTrip(t *testing.T) {
	cases := []ItemStack{
		{},
		{ID: 1, Count: 1},
		{ID: 1, Count: 64},
		{ID: 900, Count: 16},
	}
	for _, want := range cases {
		var b protocol.Buffer
		writeSlot(&b, want)
		got, err := readSlot(protocol.NewPacketReader(b.Bytes()))
		if err != nil {
			t.Fatalf("read %+v: %v", want, err)
		}
		if got != want {
			t.Fatalf("round trip = %+v, want %+v", got, want)
		}
	}
}

func clickPacket(t *testing.T, sess *Session, slot int16, button byte, mode int32) protocol.Packet {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(0)                    // window
	b.VarInt(sess.invState.Load()) // state, like a synced client echoes
	b.Short(slot)
	b.Byte(button)
	b.VarInt(mode)
	b.VarInt(0) // changed slots
	b.VarInt(0) // carried item: empty
	return protocol.Packet{ID: IDPlayClickContainerSB, Data: b.Bytes()}
}

func TestClickPickupAndMerge(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Clicker", 8.5, -60, 8.5)
	sess.setStack(slotHotbarStart, ItemStack{ID: 55, Count: 10})
	sess.setStack(slotMainStart, ItemStack{ID: 55, Count: 60})

	// Pick up the hotbar stack into the cursor.
	s.handleClickContainer(sess, clickPacket(t, sess, slotHotbarStart, 0, 0))
	if got := sess.carried; got != (ItemStack{ID: 55, Count: 10}) {
		t.Fatalf("carried = %+v", got)
	}
	if !sess.stackAt(slotHotbarStart).Empty() {
		t.Fatalf("source slot = %+v", sess.stackAt(slotHotbarStart))
	}
	// Place onto a same-item stack: merge up to 64.
	s.handleClickContainer(sess, clickPacket(t, sess, slotMainStart, 0, 0))
	if got := sess.stackAt(slotMainStart); got != (ItemStack{ID: 55, Count: 64}) {
		t.Fatalf("target = %+v", got)
	}
	if got := sess.carried; got != (ItemStack{ID: 55, Count: 6}) {
		t.Fatalf("carried = %+v", got)
	}
}

func TestClickRightSplit(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Clicker", 8.5, -60, 8.5)
	sess.setStack(slotMainStart, ItemStack{ID: 55, Count: 5})

	// Right click picks up half (rounded up), then places one at a time.
	s.handleClickContainer(sess, clickPacket(t, sess, slotMainStart, 1, 0))
	if got := sess.carried; got != (ItemStack{ID: 55, Count: 3}) {
		t.Fatalf("carried = %+v", got)
	}
	if got := sess.stackAt(slotMainStart); got != (ItemStack{ID: 55, Count: 2}) {
		t.Fatalf("slot = %+v", got)
	}
	s.handleClickContainer(sess, clickPacket(t, sess, slotHotbarStart, 1, 0))
	if got := sess.stackAt(slotHotbarStart); got != (ItemStack{ID: 55, Count: 1}) {
		t.Fatalf("placed = %+v", got)
	}
	if got := sess.carried; got != (ItemStack{ID: 55, Count: 2}) {
		t.Fatalf("carried = %+v", got)
	}
}

func TestClickQuickMove(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Clicker", 8.5, -60, 8.5)
	sess.setStack(slotHotbarStart, ItemStack{ID: 1, Count: 64})
	sess.setStack(slotMainStart, ItemStack{ID: 1, Count: 64})
	sess.setStack(slotMainStart+1, ItemStack{ID: 1, Count: 1})

	s.handleClickContainer(sess, clickPacket(t, sess, slotHotbarStart, 0, 1))
	if !sess.stackAt(slotHotbarStart).Empty() {
		t.Fatalf("source = %+v", sess.stackAt(slotHotbarStart))
	}
	if got := sess.stackAt(slotMainStart + 1); got != (ItemStack{ID: 1, Count: 64}) {
		t.Fatalf("merge target = %+v", got)
	}
}

func TestPlayerQuickMoveEquipment(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "MoveGear", 8.5, -60, 8.5)
	p.setMode(GameModeSurvival)
	pumpkin := ItemStack{ID: world.ItemIDs["carved_pumpkin"], Count: 4, Ench: "binding_curse:1"}
	p.inv[36] = pumpkin
	p.carried = ItemStack{ID: world.ItemIDs["quartz"], Count: 5}
	for i := slotMainStart; i < slotHotbarStart; i++ {
		p.inv[i] = ItemStack{ID: world.ItemIDs["stone"], Count: 64}
	}
	p.invState.Store(32766)
	move := func(slot int16) { s.routeClickContainer(p, clickPacket(t, p, slot, 0, 1)) }
	move(36)
	if p.inv[5] != pumpkin.withCount(1) || p.inv[36] != pumpkin.withCount(3) || p.invState.Load() != 0 {
		t.Fatal("expected one equipped pumpkin and three left in the hotbar")
	}
	move(5)
	if p.inv[5] != pumpkin.withCount(1) || p.invState.Load() != 0 {
		t.Fatal("Survival shift-click removed bound armor or advanced the state")
	}
	p.setMode(GameModeCreative)
	move(5)
	if !p.inv[5].Empty() || p.inv[36] != pumpkin || p.invState.Load() != 2 || p.carried != (ItemStack{ID: world.ItemIDs["quartz"], Count: 5}) {
		t.Fatal("Creative shift-click did not restore the stack with its components and preserve the cursor")
	}
}

func TestClickCreativeClone(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Clicker", 8.5, -60, 8.5)
	sess.setStack(slotMainStart, ItemStack{ID: 1, Count: 7})
	sess.setStack(slotMainStart+1, ItemStack{ID: 55, Count: 5})
	sess.setMode(GameModeCreative)

	s.handleClickContainer(sess, clickPacket(t, sess, slotMainStart, 0, 3))
	want := ItemStack{ID: 1, Count: maxStack}
	if got := sess.carried; got != want {
		t.Fatalf("clone full = %+v, want %+v", got, want)
	}
	s.handleClickContainer(sess, clickPacket(t, sess, slotMainStart+1, 2, 3))
	if got := sess.carried; got != want {
		t.Fatalf("occupied cursor = %+v, want %+v", got, want)
	}
}

func TestSpectatorInventoryRevisionWrap(t *testing.T) {
	s := New("unused")
	defer s.Stop()
	sess := placeSession(t, s, "Viewer", 8.5, -60, 8.5)
	sess.setMode(GameModeSpectator)
	slot := ItemStack{ID: 1, Count: 4}
	cursor := ItemStack{ID: 2, Count: 3}
	sess.setStack(slotHotbarStart, slot)
	sess.carried = cursor
	sess.invState.Store(32767)
	for len(sess.sendCh) > 0 {
		materializeOutboundPacket(t, sess, <-sess.sendCh)
	}
	s.routeClickContainer(sess, clickPacket(t, sess, slotHotbarStart, 0, 0))
	if sess.stackAt(slotHotbarStart) != slot || sess.carried != cursor || sess.invState.Load() != 0 {
		t.Fatalf("slot=%+v cursor=%+v state=%d", sess.stackAt(slotHotbarStart), sess.carried, sess.invState.Load())
	}
	if len(sess.sendCh) != 1 {
		t.Fatalf("got %d packets, want one full inventory", len(sess.sendCh))
	}
	p := materializeOutboundPacket(t, sess, <-sess.sendCh)
	r := protocol.NewPacketReader(p.data)
	window, e1 := r.VarInt()
	state, e2 := r.VarInt()
	if p.id != IDPlayContainerContent || e1 != nil || e2 != nil || window != 0 || state != 0 {
		t.Fatalf("expected wrapped inventory snapshot, got %#x %x", p.id, p.data)
	}
}

// TestClickStaleStateResyncs proves a click with a stale state id is
// ignored: the slot and cursor keep their stacks, and the server
// answers with a full window-0 resync carrying the live state.
func TestClickStaleStateResyncs(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Clicker", 8.5, -60, 8.5)
	sess.setStack(slotHotbarStart, ItemStack{ID: 55, Count: 10})
	live := sess.invState.Load()
	for len(sess.sendCh) > 0 {
		materializeOutboundPacket(t, sess, <-sess.sendCh)
	}

	var b protocol.Buffer
	b.VarInt(0)
	b.VarInt(live + 1) // stale
	b.Short(slotHotbarStart)
	b.Byte(0)
	b.VarInt(0)
	b.VarInt(0) // changed slots
	b.VarInt(0) // carried item: empty
	s.handleClickContainer(sess, protocol.Packet{ID: IDPlayClickContainerSB, Data: b.Bytes()})
	if got := sess.stackAt(slotHotbarStart); got != (ItemStack{ID: 55, Count: 10}) {
		t.Fatalf("slot = %+v", got)
	}
	if !sess.carried.Empty() {
		t.Fatalf("carried = %+v", sess.carried)
	}
	for {
		var p sendPkt
		select {
		case p = <-sess.sendCh:
			p = materializeOutboundPacket(t, sess, p)
		default:
			t.Fatal("no resync after stale click")
		}
		if p.id != IDPlayContainerContent {
			continue
		}
		r := protocol.NewPacketReader(p.data)
		wid, _ := r.VarInt()
		st, _ := r.VarInt()
		if wid != 0 || st != live {
			t.Fatalf("resync window=%d state=%d, want 0/%d", wid, st, live)
		}
		return
	}
}

func TestContainerContentCarriesInventory(t *testing.T) {
	s := New("unused")
	c, pr, _ := joinPlay(t, s, "Inv")
	defer c.Close()
	drainJoinBurst(t, pr)
	drainToQuiet(t, pr)

	sess := s.findSessionByName("Inv")
	if sess == nil {
		t.Fatal("session missing")
	}
	sess.setStack(slotHotbarStart, ItemStack{ID: 1, Count: 3})

	var b protocol.Buffer
	b.VarInt(0)
	b.VarInt(sess.invState.Load())
	writeSlot(&b, ItemStack{})
	if err := s.sendContainerContent(sess); err != nil {
		t.Fatal(err)
	}
	_ = b
	// The client reads window 0, state, 46 slots, carried.
	p, err := waitPacket(t, pr, IDPlayContainerContent)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(p.Data)
	if w, err := r.VarInt(); err != nil || w != 0 {
		t.Fatalf("window = %d, err %v", w, err)
	}
	if _, err := r.VarInt(); err != nil {
		t.Fatal(err)
	}
	n, err := r.VarInt()
	if err != nil || n != slotCount {
		t.Fatalf("slots = %d, err %v", n, err)
	}
	for i := int32(0); i < n; i++ {
		it, err := readSlot(r)
		if err != nil {
			t.Fatalf("slot %d: %v", i, err)
		}
		if i == slotHotbarStart && it != (ItemStack{ID: 1, Count: 3}) {
			t.Fatalf("hotbar = %+v", it)
		}
	}
}

func TestCommandTreeListsBuiltins(t *testing.T) {
	s := New("unused")
	c, pr, _ := joinPlay(t, s, "Cmds")
	defer c.Close()
	drainJoinBurst(t, pr)
	sess := s.findSessionByName("Cmds")
	if sess == nil {
		t.Fatal("session missing")
	}
	if err := s.sendCommands(sess); err != nil {
		t.Fatal(err)
	}
	p, err := waitPacket(t, pr, IDPlayCommands)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(p.Data)
	nodes, err := r.VarInt()
	if err != nil || nodes < 2 {
		t.Fatalf("nodes = %d, err %v", nodes, err)
	}
	names := s.helpNames()
	if len(names) == 0 {
		t.Fatal("no builtin commands registered")
	}
	// Root: no flags, len(names) children.
	flags, _ := r.Byte()
	if flags != 0 {
		t.Fatalf("root flags = %#x", flags)
	}
	children, _ := r.VarInt()
	if int(children) != len(names) {
		t.Fatalf("root children = %d, want %d", children, len(names))
	}
	for i := int32(0); i < children; i++ {
		if _, err := r.VarInt(); err != nil { // child index
			t.Fatal(err)
		}
	}
	seen := map[string]int32{}
	var privateRoot, teamRoot int32
	firstArgument := children + 1
	for i := int32(0); i < children; i++ {
		f, _ := r.Byte()
		n, _ := r.VarInt()
		var child int32
		for childIndex := int32(0); childIndex < n; childIndex++ {
			index, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if childIndex == 0 {
				child = index
			}
		}
		if f&cmdNodeRedirect != 0 {
			child, err = r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
		}
		name, err := r.String()
		if err != nil {
			t.Fatal(err)
		}
		wantFlags, wantChildren, wantChild := byte(cmdNodeLiteral|cmdNodeExecutable), int32(0), int32(0)
		switch name {
		case "me":
			wantFlags, wantChildren, wantChild = cmdNodeLiteral, 1, firstArgument
		case "msg":
			wantFlags, wantChildren, wantChild = cmdNodeLiteral, 1, firstArgument+1
			privateRoot = i + 1
		case "say":
			wantFlags, wantChildren, wantChild = cmdNodeLiteral|cmdNodeRestricted, 1, firstArgument+3
		case "teammsg":
			wantFlags, wantChildren, wantChild = cmdNodeLiteral, 1, firstArgument+4
			teamRoot = i + 1
		case "tell", "w":
			wantFlags, wantChild = cmdNodeLiteral|cmdNodeRedirect, privateRoot
		case "tm":
			wantFlags, wantChild = cmdNodeLiteral|cmdNodeRedirect, teamRoot
		case "tp":
			wantFlags, wantChild = cmdNodeLiteral|cmdNodeRedirect|cmdNodeRestricted, seen["teleport"]
		case "xp":
			wantFlags, wantChild = cmdNodeLiteral|cmdNodeRedirect|cmdNodeRestricted, seen["experience"]
		}
		if flags, branches := knownCommandBranches(name, sess.opLevel()); flags != 0 {
			wantFlags, wantChildren = flags, int32(len(branches))
			if len(branches) != 0 {
				if child < firstArgument+5 || child >= nodes {
					t.Fatalf("literal %q child index %d lies outside its subtree nodes", name, child)
				}
				wantChild = child
			}
		}
		if f != wantFlags || n != wantChildren || child != wantChild {
			t.Fatalf("literal %q flags=%#x, children=%d, child or redirect=%d", name, f, n, child)
		}
		seen[name] = i + 1
	}
	argFlags, _ := r.Byte()
	argChildren, _ := r.VarInt()
	argument, _ := r.String()
	parser, _ := r.VarInt()
	if nodes <= children+6 || argFlags != cmdNodeArgument|cmdNodeExecutable || argChildren != 0 || argument != "action" || parser != 20 {
		t.Fatalf("emote argument flags=%#x, children=%d, name=%q, parser=%d", argFlags, argChildren, argument, parser)
	}
	var messageNodes protocol.Buffer
	messageNodes.Byte(cmdNodeArgument)
	messageNodes.VarInt(1)
	messageNodes.VarInt(firstArgument + 2)
	messageNodes.String("targets")
	messageNodes.VarInt(6)
	messageNodes.Byte(0x02)
	for range 3 { // /msg, /say, /teammsg
		messageNodes.Byte(cmdNodeArgument | cmdNodeExecutable)
		messageNodes.VarInt(0)
		messageNodes.String("message")
		messageNodes.VarInt(20)
	}
	tail, err := r.Read(messageNodes.Len())
	if err != nil || !bytes.Equal(tail, messageNodes.Bytes()) {
		t.Fatalf("message command nodes = %x, want %x, error %v", tail, messageNodes.Bytes(), err)
	}
	for _, name := range names {
		if seen[name] == 0 {
			t.Fatalf("command %q missing from tree", name)
		}
	}
}

func TestPlayerGearPickup(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "PickGear", .5, 70, .5)
	p.setMode(GameModeSurvival)
	stack := ItemStack{ID: world.ItemIDs["carved_pumpkin"], Count: 4, Ench: "binding_curse:1"}
	p.carried = stack
	p.invState.Store(32767)
	click := func(slot int16, button byte) { s.routeClickContainer(p, clickPacket(t, p, slot, button, 0)) }
	click(6, 1)
	if !p.inv[6].Empty() || p.carried != stack || p.invState.Load() != 32767 {
		t.Fatal("invalid chest placement changed the menu")
	}
	click(5, 1)
	if p.inv[5] != stack.withCount(1) || p.carried != stack.withCount(3) || p.invState.Load() != 0 {
		t.Fatal("right click did not split one bound pumpkin and wrap the revision")
	}
	click(45, 0)
	click(5, 0)
	if !p.carried.Empty() || p.inv[5] != stack.withCount(1) || p.inv[45] != stack.withCount(3) || p.invState.Load() != 1 {
		t.Fatal("Survival removed bound equipment or lost the offhand stack")
	}
	p.setMode(GameModeCreative)
	click(5, 0)
	click(45, 0)
	if !p.inv[5].Empty() || !p.carried.Empty() || p.inv[45] != stack || p.invState.Load() != 3 {
		t.Fatal("Creative removal and offhand merge did not retain components")
	}
}

func TestPlayerSwapEquipment(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "SwapGear", .5, 70, .5)
	p.setMode(GameModeSurvival)
	hat := ItemStack{ID: world.ItemIDs["iron_helmet"], Count: 1, Damage: 7}
	pumpkin := ItemStack{ID: world.ItemIDs["carved_pumpkin"], Count: 4}
	held := ItemStack{ID: world.ItemIDs["quartz"], Count: 5}
	p.carried = held
	p.inv[slotArmorStart] = hat
	p.inv[slotHotbarStart] = pumpkin
	p.invState.Store(32766)
	swap := func(slot int16, key byte) { s.routeClickContainer(p, clickPacket(t, p, slot, key, 2)) }
	swap(5, 0)
	if p.inv[5] != pumpkin.withCount(1) || p.inv[36] != pumpkin.withCount(3) || p.inv[37] != hat || p.carried != held || p.invState.Load() != 1 {
		t.Fatal("armor swap lost the displaced helmet, cursor or revision")
	}
	swap(5, 0)
	if p.inv[5] != pumpkin.withCount(1) || p.inv[36] != pumpkin.withCount(3) || p.invState.Load() != 1 {
		t.Fatal("repeating the swap changed the inventory")
	}
	swap(5, 40)
	swap(37, 40)
	if !p.inv[5].Empty() || p.inv[45] != hat || p.inv[37] != pumpkin.withCount(1) || p.carried != held || p.invState.Load() != 5 {
		t.Fatal("offhand swaps lost the helmet's damage or changed the cursor")
	}
}

func TestPlayerDragStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "DragWrap", .5, 70, .5)
	p.setMode(GameModeSurvival)
	p.invState.Store(32766)
	stack := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 6}
	p.carried = stack
	drag := func(slot int16, button byte) { s.routeClickContainer(p, clickPacket(t, p, slot, button, 5)) }
	drag(-999, 0)
	drag(3, 1)
	drag(1, 1)
	if p.invState.Load() != 32766 || p.carried != stack || len(p.sendCh) != 3 {
		t.Fatal("drag selection should only correct the cursor")
	}
	drag(-999, 2)
	if p.invState.Load() != 2 || !p.carried.Empty() || p.inv[1] != stack.withCount(3) || p.inv[3] != stack.withCount(3) || len(p.sendCh) != 7 {
		t.Fatal("expected two previews and two corrections across revision wrap")
	}
}

func TestPlayerThrowCraftStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "ThrowWrap", .5, 70, .5)
	p.setMode(GameModeSurvival)
	logs := ItemStack{ID: world.ItemIDs["oak_log"], Count: 4}
	planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}
	p.inv[1], p.inv[0] = logs, planks
	p.invState.Store(32766)
	toss := func(button byte) { s.routeClickContainer(p, clickPacket(t, p, 0, button, 4)) }
	p.carried = logs
	toss(1)
	if p.inv[1] != logs || p.inv[0] != planks || p.carried != logs || p.invState.Load() != 32766 {
		t.Fatal("result throw took effect with a nonempty cursor")
	}
	p.carried = ItemStack{}
	toss(0)
	if p.inv[1] != logs.withCount(3) || p.inv[0] != planks || p.invState.Load() != 0 {
		t.Fatal("single throw must consume one log and wrap after two slot updates")
	}
	toss(1)
	if !p.inv[1].Empty() || !p.inv[0].Empty() || p.invState.Load() != 4 {
		t.Fatal("stack throw must send three previews and one ingredient update")
	}
	dropID, _ := CustomStatID("drop")
	for key, want := range map[statKey]int32{{statCustom, dropID}: 4, {statCrafted, planks.ID}: 13, {statDropped, planks.ID}: 16} {
		if got := p.stats.counts[key]; got != want {
			t.Fatalf("%v = %d, want %d", key, got, want)
		}
	}
}

func TestPlayerStackLimitClicks(t *testing.T) {
	for _, version := range []int32{775, 776} {
		for _, limit := range []int32{2, 5, 65, 99} {
			s := New("unused")
			t.Cleanup(s.Stop)
			p := placeSession(t, s, "PatchClick", .5, 70, .5)
			v, _ := javaProfileFor(version)
			p.ver = v.version
			p.setMode(GameModeCreative)
			stack := ItemStack{ID: world.ItemIDs["stick"], Count: 1, Limits: ItemLimits{MaxStackSize: limit}}
			p.inv[36] = stack
			p.inv[9] = stack.withCount(limit - 1)
			p.inv[10] = ItemStack{ID: stack.ID, Count: 1}
			p.invState.Store(32766)
			click := func(slot int16, button byte, mode int32) {
				s.handleClickContainer(p, clickPacket(t, p, slot, button, mode))
			}
			click(36, 2, 3)
			if p.carried != stack.withCount(limit) || p.inv[36] != stack {
				t.Fatalf("profile %d clone cap %d got %d", version, limit, p.carried.Count)
			}
			click(9, 0, 0)
			click(9, 1, 0)
			if p.inv[9] != stack.withCount(limit) || p.carried != stack.withCount(limit-1) {
				t.Fatalf("profile %d cap %d target %d left %d", version, limit, p.inv[9].Count, p.carried.Count)
			}
			click(36, 0, 0)
			if p.inv[36] != stack.withCount(limit) || !p.carried.Empty() {
				t.Fatalf("profile %d merge cap %d", version, limit)
			}
			click(36, 0, 1)
			if !p.inv[36].Empty() || p.inv[10].Count != 1 || p.inv[11] != stack.withCount(limit) {
				t.Fatalf("profile %d quick move cap %d got %d, %d", version, limit, p.inv[10].Count, p.inv[11].Count)
			}
		}
	}
}

func TestPlayerCollectAndCloneStateWrap(t *testing.T) {
	s := New("unused")
	p := placeSession(t, s, "CloneWrap", .5, 70, .5)
	p.setMode(GameModeCreative)
	logs := ItemStack{ID: world.ItemIDs["oak_log"], Count: 3}
	planks := ItemStack{ID: world.ItemIDs["oak_planks"], Count: 4}
	p.inv[1], p.inv[0] = logs, planks
	p.invState.Store(32767)
	s.routeClickContainer(p, clickPacket(t, p, 0, 2, 3))
	if p.carried != planks.withCount(64) || p.inv[1] != logs || p.inv[0] != planks || p.invState.Load() != 32767 || len(p.sendCh) != 1 {
		t.Fatal("clone must copy the preview to the cursor without advancing the menu")
	}
	p.carried = logs.withCount(62)
	s.routeClickContainer(p, clickPacket(t, p, 36, 0, 6))
	if p.inv[1] != logs.withCount(1) || p.inv[0] != planks || p.carried != logs.withCount(64) || p.invState.Load() != 1 {
		t.Fatal("partial collection must publish one preview and one correction across wrap")
	}
	p.carried = logs
	s.routeClickContainer(p, clickPacket(t, p, 36, 1, 6))
	if !p.inv[0].Empty() || !p.inv[1].Empty() || p.carried != logs.withCount(4) || p.invState.Load() != 4 {
		t.Fatal("collecting the last ingredient must publish two previews and one correction")
	}
}
