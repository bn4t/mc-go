package blackbox

// TestRideEntityInLavaParity rides a saddled strider in overworld lava
// and diffs the advancement flush: nether/ride_strider_in_overworld_lava
// grants once the player travels 50 horizontal blocks from the latched
// lava-entry position.
//
// Vanilla fires RIDE_ENTITY_IN_LAVA per ServerPlayer tick while
// getVehicle().isInLava(), latching the entry position
// (enteredLavaOnVehiclePosition) on the first tick; the criterion is a
// DistancePredicate (distance.horizontal.min:50) plus an
// entity_properties player predicate (location.dimension=overworld,
// vehicle.entity_type=strider). The strider is saddled via the
// equipment.saddle summon slot (bareback striders refuse riders), and
// the 50 blocks come from teleporting the vehicle — a ridden entity
// carries its passenger along.

import (
	"slices"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// meetStrider keeps both players in survival. Wait for the destination
// chunk, the summon and an actual passenger update before driving the
// vehicle or using the stick.
func meetStrider(t *testing.T, addr, name string, f *advFlush, lava bool) *throwLane {
	t.Helper()
	var strider, rider int32
	var passengers int
	lane := joinObservedThrowLane(t, addr, name, func(pkt protocol.Packet) {
		switch pkt.ID {
		case server.IDPlayUpdateAdvance:
			decodeUpdateAdv(t, pkt.Data, f)
		case server.IDPlaySystemChatCB:
			f.chats = append(f.chats, chatKey(pkt.Data))
		case server.LatestVersion().IDs.PlaySetPassengers:
			r := protocol.NewPacketReader(pkt.Data)
			id, _ := r.VarInt()
			if strider != 0 && id == strider {
				n, err := r.VarInt()
				who, e := r.VarInt()
				if err != nil || n != 1 || e != nil || who != rider || r.Remaining() != 0 {
					t.Fatalf("strider %d seats %x", id, pkt.Data)
				}
				passengers++
			}
		}
	})
	rider = lane.player
	pw := lane.pw
	sendCommand(t, pw, "tp @s 3.5 -60 9.5 0 0")
	lane.after(12)
	if lane.pos != [3]float64{3.5, -60, 9.5} || !lane.loaded[[2]int32{0, 0}] {
		t.Fatalf("strider lane at %v", lane.pos)
	}
	var events []eggEvent
	if lava {
		for i := 0; i < 12 && !lane.loaded[[2]int32{3, 0}]; i++ {
			lane.after(8)
		}
		if !lane.loaded[[2]int32{3, 0}] {
			t.Fatalf("far lava column not acknowledged, loaded %v", lane.loaded)
		}
		sendCommand(t, pw, "fill 3 -61 8 63 -61 8 minecraft:lava")
		lane.after(5)
		sendCommand(t, pw, `execute if block 3 -61 8 lava if block 63 -61 8 lava run summon strider 3.5 -60.3 8.5 {Tags:["ride_target"],NoAI:1b,Saddle:1b,equipment:{saddle:{id:"minecraft:saddle",count:1}}}`)
		events = lane.after(6)
	} else {
		sendCommand(t, pw, `summon strider 3.5 -60 10.5 {Tags:["ride_target"],NoAI:1b,Saddle:1b,equipment:{saddle:{id:"minecraft:saddle",count:1}}}`)
		sendCommand(t, pw, "item replace entity @s weapon.mainhand with minecraft:warped_fungus_on_a_stick")
		events = lane.await(6, "warped_fungus_on_a_stick", 1)
	}
	for _, ev := range events {
		if ev.kind == "spawn" && ev.etype == mustEType(t, "strider") && ev.sx == 3.5 {
			strider = ev.eid
		}
	}
	if strider == 0 {
		t.Fatalf("no saddled strider (lava=%v)", lava)
	}
	var b protocol.Buffer
	b.VarInt(strider)
	b.VarInt(0)
	b.Byte(0)
	b.Bool(false)
	if err := pw.WritePacket(server.IDPlayInteractSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	lane.after(12)
	if passengers != 1 {
		t.Fatalf("expected strider carrying the player once, got %d seat packets", passengers)
	}
	return lane
}

func TestRideEntityInLavaParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "5", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("RideLav"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 5
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		lane := meetStrider(t, addr, "RideLav", f, true)
		const goal = "minecraft:nether/ride_strider_in_overworld_lava"
		if f.prog[goal]["ride_entity_distance"] {
			t.Fatal("distance unlocked before travel")
		}
		// Start at X=3.5. Require all three moves, including the one
		// just short of the 50-block criterion.
		for _, step := range []struct {
			x       string
			frames  int32
			granted bool
		}{
			{"53.499", 12, false}, {"53.5", 12, true}, {"63.5", 48, true},
		} {
			before := len(f.chats)
			sendCommand(t, lane.pw, "tp @e[type=minecraft:strider,tag=ride_target,limit=1] "+step.x+" -60.3 8.5")
			lane.after(step.frames)
			if !slices.Contains(f.chats[before:], "commands.teleport.success.location.single") {
				t.Fatalf("strider move to %s failed: %v", step.x, f.chats[before:])
			}
			if f.prog[goal]["ride_entity_distance"] != step.granted {
				t.Fatalf("strider at %s, want ride_entity_distance granted=%v", step.x, step.granted)
			}
		}
		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:nether/ride_strider_in_overworld_lava"]["ride_entity_distance"] {
		t.Fatalf("vanilla: ride_entity_distance not obtained: %v", want.prog["minecraft:nether/ride_strider_in_overworld_lava"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("ride_entity_in_lava parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}

// TestItemDurabilityChangedParity uses a warped_fungus_on_a_stick while
// controlling a saddled strider: vanilla's FoodOnAStickItem.use boosts
// the steerable and wears the stick by 1, firing item_durability_changed
// — nether/ride_strider's criterion matches the item and the strider
// vehicle.
func TestItemDurabilityChangedParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"gamemode": "survival", "view-distance": "5", "command-spam-threshold-seconds": "0"}, map[string]string{
		"ops.json": opsJSONFor("FungUs"),
	}, func(s *server.Server) {
		s.GameMode = server.GameModeSurvival
		s.ViewDistance = 5
	})
	defer targets.cleanup()

	run := func(addr string) *advFlush {
		f := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
		lane := meetStrider(t, addr, "FungUs", f, false)
		sendUseItemAim(t, lane.pw, 0, 1, 0, 0)
		assertHasAck(t, "boost", lane.after(32), 1)
		return f
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	if !want.prog["minecraft:nether/ride_strider"]["used_warped_fungus_on_a_stick"] {
		t.Fatalf("vanilla: used_warped_fungus_on_a_stick not obtained: %v", want.prog["minecraft:nether/ride_strider"])
	}
	if diffs := diffAdvFlush(want, got); len(diffs) > 0 {
		t.Fatalf("item_durability_changed parity: %d diffs\n%s", len(diffs), joinLines(diffs))
	}
}
