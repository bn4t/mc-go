package server

import (
	"testing"

	"mc-go/internal/protocol"
)

func actionPacket(t *testing.T, status int32) protocol.Packet {
	t.Helper()
	var b protocol.Buffer
	b.VarInt(status)
	b.Position(0, 0, 0)
	b.VarInt(1)
	b.VarInt(0)
	return protocol.Packet{ID: IDPlayPlayerActionSB, Data: b.Bytes()}
}

func TestDropHeldItemAndStack(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Dropper", 8.5, -60, 8.5)
	sess.held.Store(2)
	sess.setStack(invSlotForHotbar(2), ItemStack{ID: 1, Count: 5})

	if !s.handlePlayerActionExtras(sess, actionPacket(t, actionDropItem)) {
		t.Fatal("drop item not handled")
	}
	if got := sess.stackAt(invSlotForHotbar(2)); got != (ItemStack{ID: 1, Count: 4}) {
		t.Fatalf("after drop one = %+v", got)
	}
	s.handlePlayerActionExtras(sess, actionPacket(t, actionDropStack))
	if !sess.stackAt(invSlotForHotbar(2)).Empty() {
		t.Fatalf("after drop stack = %+v", sess.stackAt(invSlotForHotbar(2)))
	}
}

func TestPredictedDropHeld(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Predict", 8.5, -60, 8.5)
	sess.setPos(8.5, -60, 8.5, 90, 0, true)
	sess.held.Store(2)
	source := ItemStack{ID: ItemStone, Count: 4, Name: "Keep name"}
	slot := invSlotForHotbar(2)
	sess.setStack(slot, source)
	sess.invState.Store(32767)
	for len(sess.sendCh) > 0 {
		materializeOutboundPacket(t, sess, <-sess.sendCh)
	}
	s.dropHeld(sess, false)
	s.dropHeld(sess, true)
	s.dropHeld(sess, true) // empty hand
	if got := sess.invState.Load(); got != 32767 || !sess.stackAt(slot).Empty() {
		t.Fatalf("predicted drops changed revision to %d or left a remainder", got)
	}
	counts := map[int32]int{}
	for _, e := range s.entities.All() {
		if e.Type != mustEntityType("item") {
			continue
		}
		if e.Thrower != sess.entityID.Load() || !e.HasThrowerUUID || e.ThrowerUUID != sess.getUUID() || e.PickupDelay != 40 || e.Item != source.withCount(e.Item.Count) {
			t.Fatalf("drop lost ownership, delay or components: %v %v %v", e.ThrowerUUID, e.PickupDelay, e.Item)
		}
		if e.X != 8.5 || e.Z != 8.5 || e.Y != -60+float64(float32(1.62))-float64(float32(.3)) || e.MotionX < -.321 || e.MotionX > -.279 {
			t.Fatalf("wrong origin or direction %v %v %v %v", e.X, e.Y, e.Z, e.MotionX)
		}
		counts[e.Item.Count]++
	}
	if len(counts) != 2 || counts[1] != 1 || counts[3] != 1 {
		t.Fatalf("dropped counts %v", counts)
	}
	for len(sess.sendCh) > 0 {
		p := materializeOutboundPacket(t, sess, <-sess.sendCh)
		if p.id == IDPlayContainerSlot || p.id == IDPlaySetPlayerInventory || p.id == IDPlayBlockChangedAck {
			t.Fatalf("unexpected prediction correction %#x", p.id)
		}
	}
}

func TestSwapHands(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Swapper", 8.5, -60, 8.5)
	sess.held.Store(0)
	sess.setStack(invSlotForHotbar(0), ItemStack{ID: 1, Count: 3})
	sess.setStack(slotOffhand, ItemStack{ID: 2, Count: 1})

	s.handlePlayerActionExtras(sess, actionPacket(t, actionSwapHands))
	if got := sess.stackAt(invSlotForHotbar(0)); got != (ItemStack{ID: 2, Count: 1}) {
		t.Fatalf("main hand = %+v", got)
	}
	if got := sess.stackAt(slotOffhand); got != (ItemStack{ID: 1, Count: 3}) {
		t.Fatalf("offhand = %+v", got)
	}
}

func TestDiggingStatusesNotStolen(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Digger", 8.5, -60, 8.5)
	if s.handlePlayerActionExtras(sess, actionPacket(t, digStart)) {
		t.Fatal("dig start must not be treated as an extra action")
	}
	if s.handlePlayerActionExtras(sess, actionPacket(t, digFinish)) {
		t.Fatal("dig finish must not be treated as an extra action")
	}
}

func TestSwingBroadcastReachesOthers(t *testing.T) {
	s := New("unused")
	ca, pra, _ := joinPlay(t, s, "Alice")
	defer ca.Close()
	drainJoinBurst(t, pra)
	cb, prb, pwb := joinPlay(t, s, "Bob")
	defer cb.Close()
	drainJoinBurst(t, prb)
	waitPlayerInfo(t, prb, "Alice")
	drainToQuiet(t, prb)
	waitSystemChat(t, pra, "Bob")

	var b protocol.Buffer
	b.VarInt(0) // main hand
	if err := pwb.WritePacket(IDPlaySwingArmSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	p, err := waitPacket(t, pra, IDPlayEntityAnimation)
	if err != nil {
		t.Fatal(err)
	}
	r := protocol.NewPacketReader(p.Data)
	if _, err := r.VarInt(); err != nil { // entity id
		t.Fatal(err)
	}
	if anim, err := r.Byte(); err != nil || anim != animSwingMainArm {
		t.Fatalf("animation = %d, err %v", anim, err)
	}
}

func TestClientInfoParsed(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Info", 8.5, -60, 8.5)
	var b protocol.Buffer
	b.String("en_US")
	b.Byte(12)
	b.VarInt(0) // chat mode: enabled
	b.Bool(true)
	b.Byte(0x7F)
	b.VarInt(1)
	b.Bool(false) // text filtering
	b.Bool(true)  // allow server listings
	b.VarInt(0)   // particle status: all
	s.handleClientInfo(sess, protocol.Packet{ID: IDPlayClientInfoSB, Data: b.Bytes()})
	sess.infoMu.Lock()
	info := sess.info
	sess.infoMu.Unlock()
	if info.Locale != "en_US" || info.ViewDistance != 12 || !info.ChatColors || info.MainHand != 1 || !info.AllowServerListings {
		t.Fatalf("info = %+v", info)
	}
}

func TestFlightToggleState(t *testing.T) {
	s := New("unused")
	sess := placeSession(t, s, "Flyer", 0, 0, 0)
	sess.setMode(GameModeCreative)
	for _, tc := range []struct {
		flags  byte
		flying bool
	}{{abilityFlagFlying, true}, {0, false}} {
		s.handlePlayerAbilities(sess, protocol.Packet{ID: IDPlayPlayerAbilitiesSB, Data: []byte{tc.flags}})
		if sess.flying != tc.flying {
			t.Fatalf("flying = %t for flags %#x, want %t", sess.flying, tc.flags, tc.flying)
		}
	}
}

func TestSurvivalCannotFly(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	sess := survivalSession(t, s, "Walker")
	var b protocol.Buffer
	b.Byte(abilityFlagFlying)
	s.handlePlayerAbilities(sess, protocol.Packet{ID: IDPlayPlayerAbilitiesSB, Data: b.Bytes()})
	if sess.flying {
		t.Fatal("survival player started flying")
	}
}
