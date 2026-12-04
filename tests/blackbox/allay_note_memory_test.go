//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestAllayNoteMemoryParity(t *testing.T) {
	const actorName = "AllayNoteProbe"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			checkAllayNoteMemoryEndpoint(t, ctx, actor, server.OfflineUUID(actorName))
		})
	}
}

func checkAllayNoteMemoryEndpoint(t *testing.T, ctx context.Context, actor *conformance.PlayClient, actorUUID [16]byte) {
	t.Helper()
	d := movingBorderDriver{t: t, ctx: ctx, client: actor}
	movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age := d.age()
	pos := [3]int32{5, 162, 7}
	nextTransaction := int32(810)
	for i, lane := range []struct {
		name, cover string
		power       bool
	}{
		{"open_manual", "air", false},
		{"glass_manual", "glass", false},
		{"open_redstone_rise", "air", true},
	} {
		if !t.Run(lane.name, func(t *testing.T) {
			d.t = t
			d.command("fill 4 162 6 6 163 8 minecraft:air")
			note, finalNote := 7, 8
			if lane.power {
				note, finalNote = 9, 9
			}
			movingBorderReply(t, d.command(fmt.Sprintf("setblock 5 162 7 minecraft:note_block[instrument=harp,note=%d,powered=false]", note)), "commands.setblock.success")
			if lane.cover != "air" {
				movingBorderReply(t, d.command("setblock 5 163 7 minecraft:"+lane.cover), "commands.setblock.success")
			}
			noteUseCondition(t, &d, fmt.Sprintf("if block 5 162 7 minecraft:note_block[instrument=harp,note=%d,powered=false] if block 5 163 7 minecraft:%s if block 5 162 8 minecraft:air if block 6 162 7 minecraft:air", note, lane.cover))

			tag := "allay_note_" + lane.name
			id, uuid := summonAllayNoteListener(t, ctx, actor, tag)
			step := func(ticks int64, observe func(conformance.Packet)) {
				t.Helper()
				start := age
				notePowerCommand(t, ctx, actor, fmt.Sprintf("tick step %d", ticks),
					"commands.tick.step.success", fmt.Sprintf("allay-step-%d", age), observe)
				age = waitNotePlaybackAge(t, ctx, actor, start+ticks, observe)
				if age != start+ticks {
					t.Fatalf("world stepped %d to %d, want %d ticks", start, age, ticks)
				}
			}
			var receipts []notePlaybackReceipt
			capture := func(p conformance.Packet) { receipts = appendNotePlaybackReceipt(t, receipts, p, pos) }
			query := func(label string) allayNoteMemorySample {
				t.Helper()
				nextTransaction++
				sample := sampleAllayNoteMemory(t, ctx, actor, id, uuid, pos, nextTransaction, capture)
				t.Logf("%s age=%d allay=%d duplication_cooldown=%d pos=%v liked_noteblock=%#v liked_noteblock_cooldown_ticks=%#v listener=%#v",
					label, age, id, sample.duplication, sample.position, sample.liked, sample.cooldown, sample.listener)
				return sample
			}
			step(3, capture)
			before := query("before trigger")
			requireAllayNoteListener(t, before, "idle", -1, pos, nil)
			requireAllayNoteMemory(t, before, pos, false)
			if before.duplication != 397 {
				t.Fatalf("expected an active fresh Allay before trigger: %+v", before)
			}

			receipts = nil
			ageAtTrigger := age
			if lane.power {
				notePowerCommand(t, ctx, actor, "setblock 6 162 7 minecraft:redstone_block",
					"commands.setblock.success", "allay-note-redstone-rise", capture)
			} else {
				sendHeldNoteHeadUse(t, ctx, actor, pos, 3, [3]float32{0.5, 0.5, 1}, int32(550+i), capture)
			}
			if frozen := readNotePlaybackAge(t, ctx, actor, capture); frozen != ageAtTrigger {
				t.Fatalf("note trigger advanced frozen world age %d to %d", ageAtTrigger, frozen)
			}
			frozen := query("triggered, no step")
			t.Logf("frozen trigger note receipts %+v", receipts)
			if frozen.duplication != before.duplication {
				t.Fatalf("Allay cooldown changed without a world step: %d to %d", before.duplication, frozen.duplication)
			}
			plays := lane.cover == "air"
			phase := "idle"
			if plays {
				phase = "selected"
			}
			var source []int32
			if plays && !lane.power {
				source = make([]int32, 4)
				for i := range source {
					source[i] = int32(binary.BigEndian.Uint32(actorUUID[4*i:]))
				}
			}
			requireAllayNoteListener(t, frozen, phase, ageAtTrigger, pos, source)
			requireAllayNoteMemory(t, frozen, pos, false)

			prior, previousMemory := frozen, int32(0)
			for _, count := range []int64{1, 6, 13} {
				step(count, capture)
				elapsed := age - ageAtTrigger
				sample := query(fmt.Sprintf("after %d admitted ticks", elapsed))
				if before, after := prior.duplication, sample.duplication; before-after != count {
					t.Fatalf("Allay cooldown %d to %d across %d admitted world ticks", before, after, count)
				}
				phase = "idle"
				if plays && elapsed == 1 {
					phase = "traveling"
				}
				requireAllayNoteListener(t, sample, phase, ageAtTrigger, pos, source)
				memory := requireAllayNoteMemory(t, sample, pos, plays && elapsed >= 7)
				if previousMemory > 0 && previousMemory-memory != int32(count) {
					t.Fatalf("note memory cooldown %d to %d across %d admitted world ticks", previousMemory, memory, count)
				}
				prior, previousMemory = sample, memory
			}
			noteUseFence(t, ctx, actor, "allay-note-after-"+lane.name, capture)

			sound, pitch := int32(1167), float32(0.7937005)
			if lane.power {
				pitch = 0.8408964
			}
			if lane.cover == "glass" {
				sound = -1
			}
			properties := map[string]string{"instrument": "harp", "note": fmt.Sprint(finalNote), "powered": fmt.Sprint(lane.power)}
			state, ok := world.BlockStateOf("note_block", properties)
			if !ok {
				t.Fatalf("missing note state for %v", properties)
			}
			checkNotePlayback(t, lane.name, receipts, []world.Block{state}, sound, pitch, true)
			input := "air"
			if lane.power {
				input = "redstone_block"
			}
			noteUseCondition(t, &d, fmt.Sprintf("if block 5 162 7 minecraft:note_block[instrument=harp,note=%d,powered=%t] if block 5 163 7 minecraft:%s if block 6 162 7 minecraft:%s", finalNote, lane.power, lane.cover, input))
			t.Logf("note receipts after admitted steps %+v", receipts)
			movingBorderReply(t, d.command("kill @e[type=minecraft:allay,tag="+tag+",limit=1]"), "commands.kill.success.single")
		}) {
			return
		}
	}
}

func summonAllayNoteListener(t *testing.T, ctx context.Context, c *conformance.PlayClient, tag string) (int32, [4]int32) {
	t.Helper()
	cmd := fmt.Sprintf(`summon minecraft:allay 5.5 162.25 10.5 {Tags:[%q],NoGravity:1b,DuplicationCooldown:400}`, tag)
	if err := c.Command(cmd); err != nil {
		t.Fatal(err)
	}
	typeID, ok := server.EntityTypeID("allay")
	if !ok {
		t.Fatal("missing Allay wire type")
	}
	var id int32
	var uuid [4]int32
	var replies []conformance.Packet
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySystemChatCB:
			replies = append(replies, p)
		case server.IDPlaySpawnEntity:
			r := protocol.NewPacketReader(p.Data)
			eid, a := r.VarInt()
			raw, b := r.Read(16)
			gotType, e := r.VarInt()
			if a != nil || b != nil || e != nil {
				t.Fatalf("malformed Add Entity %x: %v %v %v", p.Data, a, b, e)
			}
			if gotType != typeID {
				return
			}
			x, a := r.Double()
			y, b := r.Double()
			z, e := r.Double()
			if a != nil || b != nil || e != nil || [3]float64{x, y, z} != [3]float64{5.5, 162.25, 10.5} || id != 0 {
				t.Fatalf("unexpected Allay %d at %v (%v %v %v)", eid, [3]float64{x, y, z}, a, b, e)
			}
			id = eid
			for i := range uuid {
				uuid[i] = int32(binary.BigEndian.Uint32(raw[4*i:]))
			}
		}
	}
	noteUseFence(t, ctx, c, "allay-note-summoned", collect)
	movingBorderReply(t, replies, "commands.summon.success")
	if id == 0 {
		waitNoteUsePacket(t, ctx, c, "tracked Allay", func(p conformance.Packet) bool {
			collect(p)
			return id != 0
		})
	}
	return id, uuid
}

type allayNoteMemorySample struct {
	duplication int64
	position    [3]float64
	liked       any
	cooldown    any
	listener    any
}

func sampleAllayNoteMemory(t *testing.T, ctx context.Context, c *conformance.PlayClient, id int32, uuid [4]int32, note [3]int32, transaction int32, observe func(conformance.Packet)) allayNoteMemorySample {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(id)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	p := waitNoteUsePacket(t, ctx, c, "Allay Brain query", func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	tx, txErr := protocol.ReadVarInt(r)
	value, err := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if txErr != nil || tx != transaction || err != nil || !ok || r.Len() != 0 || !reflect.DeepEqual(root["UUID"], uuid[:]) {
		t.Fatalf("Allay Tag Query %d id=%d UUID=%v: transaction=%d root=%#v remaining=%d errors=%v/%v", transaction, id, uuid, tx, value, r.Len(), txErr, err)
	}
	brain, _ := root["Brain"].(map[string]any)
	memories, memoriesOK := brain["memories"].(map[string]any)
	duplication, duplicationOK := root["DuplicationCooldown"].(int64)
	pose, poseOK := root["Pos"].(nbt.List)
	if !memoriesOK || !duplicationOK || duplication <= 0 || !poseOK || pose.Elem != nbt.TagDouble || len(pose.Items) != 3 {
		t.Fatalf("fresh Allay query is missing typed Brain, cooldown or position: %#v", root)
	}
	var position [3]float64
	var distanceSquared float64
	for i, value := range pose.Items {
		axis, ok := value.(float64)
		if !ok || math.IsNaN(axis) || math.IsInf(axis, 0) {
			t.Fatalf("Allay position axis %d = %#v", i, value)
		}
		position[i] = axis
		delta := axis - (float64(note[i]) + 0.5)
		distanceSquared += delta * delta
	}
	if distanceSquared > 64 {
		t.Fatalf("Allay left the near note geometry: %v vs %v", position, note)
	}
	return allayNoteMemorySample{
		duplication: duplication,
		position:    position,
		liked:       memories["minecraft:liked_noteblock"],
		cooldown:    memories["minecraft:liked_noteblock_cooldown_ticks"],
		listener:    root["listener"],
	}
}

func requireAllayNoteMemory(t *testing.T, sample allayNoteMemorySample, note [3]int32, present bool) int32 {
	t.Helper()
	if !present {
		if sample.liked != nil || sample.cooldown != nil {
			t.Fatalf("unexpected note memory: liked=%#v cooldown=%#v", sample.liked, sample.cooldown)
		}
		return 0
	}
	want := map[string]any{"value": map[string]any{"dimension": "minecraft:overworld", "pos": note[:]}}
	if !reflect.DeepEqual(sample.liked, want) {
		t.Fatalf("liked note memory = %#v, want %#v", sample.liked, want)
	}
	wrapper, ok := sample.cooldown.(map[string]any)
	remaining, valid := wrapper["value"].(int32)
	if !ok || !valid || len(wrapper) != 1 || remaining < 1 || remaining > 600 {
		t.Fatalf("note memory cooldown = %#v, want a typed positive int up to 600", sample.cooldown)
	}
	return remaining
}

func requireAllayNoteListener(t *testing.T, sample allayNoteMemorySample, phase string, at int64, note [3]int32, source []int32) {
	t.Helper()
	listener, ok := sample.listener.(map[string]any)
	selector, selectorOK := listener["selector"].(map[string]any)
	tick, tickOK := selector["tick"].(int64)
	delay, delayOK := listener["event_delay"].(int32)
	if !ok || !selectorOK || !tickOK || !delayOK {
		t.Fatalf("%s listener missing typed selector, tick, or delay: %#v", phase, sample.listener)
	}
	inFlight, flightExists := listener["event"]
	selected, selectionExists := selector["event"]
	var event any
	switch phase {
	case "idle":
		if tick != -1 || delay != 0 || flightExists || selectionExists {
			t.Fatalf("idle listener = %#v", listener)
		}
		return
	case "selected":
		if tick != at || delay != 0 || flightExists || !selectionExists {
			t.Fatalf("frozen selector did not hold a note at age %d: %#v", at, listener)
		}
		event = selected
	case "traveling":
		if tick != -1 || delay <= 0 || selectionExists || !flightExists {
			t.Fatalf("listener did not hold an in-flight note: %#v", listener)
		}
		event = inFlight
	}
	tag, eventOK := event.(map[string]any)
	distance, distOK := tag["distance"].(float32)
	wantPosition := nbt.List{Elem: nbt.TagDouble, Items: []any{float64(note[0]) + 0.5, float64(note[1]) + 0.5, float64(note[2]) + 0.5}}
	if !eventOK || !distOK || math.IsNaN(float64(distance)) || distance < 2.5 || distance > 4 ||
		tag["game_event"] != "minecraft:note_block_play" || !reflect.DeepEqual(tag["pos"], wantPosition) {
		t.Fatalf("%s event has incorrect position, event type or distance: %#v", phase, tag)
	}
	rawSource, present := tag["source"]
	if (source != nil) != present || present && !reflect.DeepEqual(rawSource, source) {
		t.Fatalf("%s event source = %#v (present %t), want %#v", phase, rawSource, present, source)
	}
}
