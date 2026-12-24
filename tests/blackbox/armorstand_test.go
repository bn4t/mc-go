package blackbox

import (
	"math"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// lpVec3 encodes a compact LpVec3 for the interact packet's click
// position: the smallest 2-bit scale that keeps every coordinate in
// [-1, 1), three 15-bit fields packed into a 48-bit word (x at bit 3,
// y at bit 18, z at bit 33), low bits of the first byte carrying the
// scale. Values beyond scale 3 (|c| > 3) need a continuation VarInt —
// armor-stand click heights never do.
func lpVec3(x, y, z float64) []byte {
	scale := 1.0
	for scale < 3 && (math.Abs(x) >= scale || math.Abs(y) >= scale || math.Abs(z) >= scale) {
		scale++
	}
	pack := func(d float64) int64 {
		q := int64(math.Round((d/scale + 1) * 0.5 * 32766))
		if q < 0 {
			q = 0
		}
		if q > 32766 {
			q = 32766
		}
		return q
	}
	v := pack(x)<<3 | pack(y)<<18 | pack(z)<<33 | int64(scale)&3
	return []byte{byte(v), byte(v >> 8), byte(v >> 40), byte(v >> 32), byte(v >> 24), byte(v >> 16)}
}

// TestArmorStandInteractParity: ArmorStand.interact_at — a held
// equippable stack targets its own slot regardless of click height;
// an empty hand picks the slot by click height (feet < 0.55, legs
// 0.4-1.2, chest 0.9-1.6, head 1.6+); and swapItem moves the whole
// stack in, and the old piece out to the hand. DisabledSlots and the
// armless-stand hand gate apply in both directions.
func TestArmorStandInteractParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{
		"ops.json": opsJSONFor("StandP"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 3
	})
	defer targets.cleanup()

	type equipEntry struct {
		slot int32
		item int32
		cnt  int32
	}
	type result struct {
		f       *advFlush
		equips  []equipEntry // equipment updates for the stand, in order
		handLog []int32      // hotbar-slot-0 updates (item id or 0/air)
		swings  int          // arm-swing animations on the player
	}

	run := func(addr string) result {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		r := result{f: f}
		asType, _ := server.EntityTypeID("armor_stand")
		const airID = int32(-1)
		var zid, player int32
		var expectedSwing byte
		observe := func(p protocol.Packet) {
			switch p.ID {
			case server.IDPlaySpawnEntity:
				rp := protocol.NewPacketReader(p.Data)
				id, _ := rp.VarInt()
				_, _ = rp.Read(16)
				typ, _ := rp.VarInt()
				if typ == asType && zid == 0 {
					zid = id
				}
			case server.IDPlaySetEquipment:
				rp := protocol.NewPacketReader(p.Data)
				eid, _ := rp.VarInt()
				for rp.Remaining() > 0 {
					slot, err := rp.Byte()
					if err != nil {
						break
					}
					last := slot&0x80 == 0
					slot &= 0x7F
					st, err := readSlotBB(rp)
					if eid == zid && err != nil {
						t.Fatal(err)
					}
					if eid == zid {
						iid := airID
						if !st.Empty() {
							iid = st.ID
						}
						r.equips = append(r.equips, equipEntry{int32(slot), iid, st.Count})
					}
					if last {
						break
					}
				}
			case server.IDPlayContainerSlot:
				rp := protocol.NewPacketReader(p.Data)
				wid, _ := rp.VarInt()
				_, _ = rp.VarInt()
				slot, _ := rp.Short()
				it, err := readSlotBB(rp)
				if err != nil {
					t.Fatal(err)
				}
				if wid == 0 && slot == 36 {
					iid := airID
					if !it.Empty() {
						iid = it.ID
					}
					r.handLog = append(r.handLog, iid)
				}
			case server.IDPlaySetPlayerInventory:
				rp := protocol.NewPacketReader(p.Data)
				slot, _ := rp.VarInt()
				it, err := readSlotBB(rp)
				if err != nil {
					t.Fatal(err)
				}
				if slot == 0 {
					iid := airID
					if !it.Empty() {
						iid = it.ID
					}
					r.handLog = append(r.handLog, iid)
				}
			case server.IDPlayEntityAnimation:
				rp := protocol.NewPacketReader(p.Data)
				eid, _ := rp.VarInt()
				if eid == player {
					anim, err := rp.Byte()
					if err != nil || anim != expectedSwing || rp.Remaining() != 0 {
						t.Fatalf("arm animation %x", p.Data)
					}
					r.swings++
				}
			case server.IDPlayUpdateAdvance:
				decodeUpdateAdv(t, p.Data, f)
			case server.IDPlaySystemChatCB:
				f.chats = append(f.chats, chatKey(p.Data))
			}
		}

		lane := joinObservedThrowLane(t, addr, "StandP", observe)
		player = lane.player
		pw := lane.pw
		sendCommand(t, pw, "tp @s 8.5 -60 12.5 0 0")
		lane.after(8)
		if lane.pos != [3]float64{8.5, -60, 12.5} || !lane.loaded[[2]int32{0, 0}] {
			t.Fatalf("stand lane at %v", lane.pos)
		}
		sendCommand(t, pw, `summon minecraft:armor_stand 8.5 -60 10.5 {NoAI:1b,ShowArms:1b,equipment:{feet:{id:"minecraft:iron_boots",count:1b},head:{id:"minecraft:iron_helmet",count:1b}}}`)
		sendCommand(t, pw, "give @s minecraft:diamond_chestplate")

		lane.await(12, "diamond_chestplate", 1)
		boots, _ := world.ItemID("iron_boots")
		helmet, _ := world.ItemID("iron_helmet")
		chest, _ := world.ItemID("diamond_chestplate")
		if zid == 0 || len(r.handLog) != 1 || r.handLog[0] != chest {
			t.Fatalf("stand %d hand %v", zid, r.handLog)
		}
		// Chestplate on, boots off, boots on, helmet off. Wait through
		// each player update before the next interact can change that hand.
		for i, want := range []struct {
			height float64
			hand   int32
			equip  equipEntry
		}{
			{1.3, airID, equipEntry{4, chest, 1}},
			{0.2, boots, equipEntry{2, airID, 0}},
			{1.7, airID, equipEntry{2, boots, 1}},
			{1.7, helmet, equipEntry{5, airID, 0}},
		} {
			n := len(r.equips)
			var b protocol.Buffer
			b.VarInt(zid)
			b.VarInt(0)
			b.Raw(lpVec3(0.4, want.height, 0.4))
			b.Bool(false)
			if err := pw.WritePacket(server.IDPlayInteractSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			lane.after(9)
			if r.swings != i+1 {
				t.Fatalf("click %d received %d swings", i, r.swings)
			}
			if len(r.handLog) != i+2 || r.handLog[i+1] != want.hand || len(r.equips) != n+1 || r.equips[n] != want.equip {
				t.Fatalf("click %d hand %v equipment %v", i, r.handLog, r.equips)
			}
		}
		// With the helmet gone, an empty offhand has nothing to take there.
		// Then remove the chestplate and return it using that same hand.
		expectedSwing = 3
		offhand := func(height float64) {
			t.Helper()
			var b protocol.Buffer
			b.VarInt(zid)
			b.VarInt(1)
			b.Raw(lpVec3(0.4, height, 0.4))
			b.Bool(false)
			if err := pw.WritePacket(server.IDPlayInteractSB, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			lane.after(9)
		}
		n := len(r.equips)
		offhand(1.7)
		if r.swings != 4 || len(r.equips) != n {
			t.Fatalf("empty slot changed gear or sent a swing: %+v", r)
		}
		offhand(1.3)
		if r.swings != 5 || len(r.equips) != n+1 || r.equips[n] != (equipEntry{4, airID, 0}) {
			t.Fatalf("offhand take: %+v", r)
		}
		offhand(1.3)
		if r.swings != 6 || len(r.handLog) != 5 || len(r.equips) != n+2 || r.equips[n+1] != (equipEntry{4, chest, 1}) {
			t.Fatalf("offhand place: %+v", r)
		}
		return r
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)

	if len(got.equips) != len(want.equips) {
		t.Errorf("mc-go equipment packets %d, vanilla %d\nmc-go=%v\nvanilla=%v", len(got.equips), len(want.equips), got.equips, want.equips)
	}
	for i := 0; i < len(got.equips) && i < len(want.equips); i++ {
		if got.equips[i] != want.equips[i] {
			t.Errorf("equips[%d]: mc-go %+v, vanilla %+v", i, got.equips[i], want.equips[i])
		}
	}
	if len(got.handLog) != len(want.handLog) {
		t.Errorf("mc-go hand updates %d, vanilla %d (%v vs %v)", len(got.handLog), len(want.handLog), got.handLog, want.handLog)
		t.Logf("want.equips=%v\ngot.equips=%v", want.equips, got.equips)
	} else {
		for i := range got.handLog {
			if got.handLog[i] != want.handLog[i] {
				t.Errorf("handLog[%d]: mc-go %d, vanilla %d", i, got.handLog[i], want.handLog[i])
			}
		}
	}
	if want.swings != got.swings {
		t.Errorf("arm swings %d, want %d", got.swings, want.swings)
	}
	if diffs := diffAdvFlush(want.f, got.f); len(diffs) > 0 {
		t.Fatalf("stand advancements: %s", joinLines(diffs))
	}
}
