//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestAllayNoteDeliveryParity(t *testing.T) {
	const player = "NoteThrowProbe"
	for i, lane := range []struct {
		name string
		note [3]int32
	}{
		{"west", [3]int32{5, 162, 7}},
		{"south", [3]int32{6, 162, 8}},
	} {
		t.Run(lane.name, func(t *testing.T) {
			targets := requireBlackboxFiles(t,
				map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
				map[string]string{"ops.json": opsJSONFor(player)},
				func(s *server.Server) {
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					s.SetOpLevel(player, 4)
				})
			defer targets.cleanup()
			for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(endpoint.name, func(t *testing.T) {
					runAllayNoteDeliveryLane(t, endpoint.addr, player, lane.name, lane.note, int32(650+i))
				})
			}
		})
	}
}

func runAllayNoteDeliveryLane(t *testing.T, addr, player, side string, note [3]int32, sequence int32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	actor := compactSaveOpen(t, ctx, addr, 776, player)
	d := movingBorderDriver{t: t, ctx: ctx, client: actor}
	movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age, tx := d.age(), int32(2400)
	ignore := func(conformance.Packet) {}
	step := func(ticks int64, observe func(conformance.Packet)) {
		t.Helper()
		start := age
		notePowerCommand(d.t, ctx, actor, fmt.Sprintf("tick step %d", ticks), "commands.tick.step.success",
			fmt.Sprintf("allay-delivery-step-%d", age), observe)
		age = waitNotePlaybackAge(d.t, ctx, actor, start+ticks, observe)
		if age != start+ticks {
			d.t.Fatalf("advanced game time from %d to %d, want exactly %d world ticks", start, age, ticks)
		}
		noteUseFence(d.t, ctx, actor, fmt.Sprintf("allay-delivery-age-%d", age), observe)
	}
	const arenaItems = "@e[type=minecraft:item,x=6.5,y=162.25,z=7.5,distance=..7]"
	origin := [3]float64{6.5, 162.25, 7.5}
	placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
	pos := fmt.Sprintf("%d %d %d", note[0], note[1], note[2])
	above := fmt.Sprintf("%d %d %d", note[0], note[1]+1, note[2])
	movingBorderReply(t, d.command("setblock "+pos+" minecraft:note_block[instrument=harp,note=7,powered=false]"), "commands.setblock.success")
	noteUseCondition(t, &d, "if block "+above+" minecraft:air if block 6 161 7 minecraft:dirt if block 6 162 7 minecraft:air if block 6 163 7 minecraft:air")
	noteUseCondition(t, &d, "unless entity "+arenaItems)
	tag := "allay_throw_" + side
	id, uuid := summonAllayNoteListener(t, ctx, actor, tag)
	step(3, ignore)
	movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:emerald"), "commands.item.entity.set.success.single")
	tx++
	wantHands := [2]noteUseStack{{Item: "minecraft:emerald", Count: 1}}
	if got := queryNoteUseHands(t, ctx, actor, tx); got != wantHands {
		t.Fatalf("handoff setup hands=%v, want %v", got, wantHands)
	}
	var interact protocol.Buffer
	interact.VarInt(id)
	interact.VarInt(0)
	interact.Raw(lpVec3(0, .2, 0))
	interact.Bool(false)
	if err := actor.SendPacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
		t.Fatal(err)
	}
	var fed server.ItemStack
	seeHand := func(p conformance.Packet) {
		if got, ok := readAllayPickupMainHandPacket(t, p, id); ok {
			fed = got
		}
	}
	noteUseFence(t, ctx, actor, "allay-delivery-fed-"+side, seeHand)
	step(2, seeHand)
	tx++
	if fed.ID != world.ItemIDs["emerald"] || fed.Count != 1 || queryNoteUseHands(t, ctx, actor, tx) != ([2]noteUseStack{}) {
		t.Fatalf("real Survival Interact did not transfer the sample: equipment=%+v", fed)
	}

	var noteReceipts []notePlaybackReceipt
	seeNote := func(p conformance.Packet) { noteReceipts = appendNotePlaybackReceipt(t, noteReceipts, p, note) }
	sendHeldNoteHeadUse(t, ctx, actor, note, 3, [3]float32{.5, .5, 1}, sequence, seeNote)
	step(9, seeNote)
	checkNotePlayback(t, side, noteReceipts, nil, 1167, 0.7937005, false)
	tx++
	memory := sampleAllayNoteMemory(t, ctx, actor, id, uuid, note, tx, ignore)
	requireAllayNoteMemory(t, memory, note, true)
	noteUseCondition(t, &d, "if block "+pos+" minecraft:note_block[instrument=harp,note=8,powered=false] if block "+above+" minecraft:air")

	movingBorderReply(t, d.command("tp @e[type=minecraft:allay,tag="+tag+",limit=1] 6.5 162.25 7.5"), "commands.teleport.success.location.single")
	placeNoteUsePlayer(t, ctx, actor, [3]float64{10.5, 162, 10.5})
	observe := ignore
	query := func(entity int32, expected [4]int32) map[string]any {
		t.Helper()
		tx++
		return queryAllayPickupEntity(t, ctx, actor, entity, expected, tx, observe)
	}
	allay := query(id, uuid)
	if pose := allayDeliveryVector(t, allay, "Pos"); pose != origin {
		t.Fatalf("Allay launch setup position=%v, want %v", pose, origin)
	}
	if sample := allayPickupMainHand(allay); !heldNoteHeadStackIs(sample, "minecraft:emerald", 1) {
		t.Fatalf("Allay launch setup lost the typed handoff sample: %#v", sample)
	}

	wire := newAllayPickupWire(t)
	observe = wire.observe
	inputTag := "allay_item_" + side
	inputCommand := fmt.Sprintf(`summon minecraft:item 6.5 162.25 7.5 {Tags:[%q],NoGravity:1b,Motion:[0.0d,0.0d,0.0d],PickupDelay:0s,Item:{id:"minecraft:emerald",count:1}}`, inputTag)
	notePowerCommand(t, ctx, actor, inputCommand, "commands.summon.success", "allay-delivery-input-"+side, wire.observe)
	if len(wire.spawns) == 0 {
		waitNoteUsePacket(t, ctx, actor, "independent emerald input", func(p conformance.Packet) bool {
			wire.observe(p)
			return len(wire.spawns) != 0
		})
	}
	if len(wire.spawns) != 1 || wire.spawns[0].position != origin {
		t.Fatalf("missing exact source spawn at %v: %+v", origin, wire.spawns)
	}
	input := wire.spawns[0]
	inputData := query(input.id, input.uuid)
	item := allayPickupGroundStack(inputData)
	tags, _ := inputData["Tags"].(nbt.List)
	if !heldNoteHeadStackIs(item, "minecraft:emerald", 1) || inputData["PickupDelay"] != int16(0) ||
		tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any(inputTag)) {
		t.Fatalf("invalid typed ground input: %#v", inputData)
	}

	start := age
	tx++
	before := sampleAllayNoteMemory(t, ctx, actor, id, uuid, note, tx, wire.observe)
	requireAllayNoteMemory(t, before, note, true)
	for len(wire.spawns) == 1 && age-start < 32 {
		step(1, wire.observe)
	}
	if len(wire.spawns) != 2 {
		tx++
		settled := sampleAllayNoteMemory(t, ctx, actor, id, uuid, note, tx, wire.observe)
		t.Fatalf("want one distinct delivery after %d admitted world ticks: note=%v memory=%#v allay=%d pose=%v duplication=%d→%d source=%+v spawns=%+v receipts=%+v",
			age-start, note, settled.liked, id, settled.position, before.duplication, settled.duplication, input, wire.spawns, wire.receipts)
	}
	thrown := wire.spawns[1]
	if thrown.id == input.id || thrown.uuid == input.uuid {
		t.Fatalf("delivered item reused source identity: input=%+v output=%+v", input, thrown)
	}
	want := []allayPickupReceipt{
		{packet: server.IDPlaySpawnEntity, item: input.id},
		{packet: server.IDPlayTakeItem, item: input.id, collector: id, count: 1},
		{packet: server.IDPlayRemoveEntity, item: input.id},
		{packet: server.IDPlaySpawnEntity, item: thrown.id},
	}
	wire.requireReceipts(input.id, thrown.id, want...)

	target := [3]float64{float64(note[0]) + .5, float64(note[1]) + 1, float64(note[2]) + .5}
	dx, dz := target[0]-thrown.position[0], target[2]-thrown.position[2]
	startDistance := math.Hypot(dx, dz)
	if startDistance < .6 || startDistance > 1.8 {
		t.Fatalf("launch did not give a usable horizontal clearance: pos=%v target=%v distance=%g", thrown.position, target, startDistance)
	}
	projected := (dx*thrown.motion[0] + dz*thrown.motion[2]) / startDistance
	first := query(thrown.id, thrown.uuid)
	initialMotion := allayDeliveryVector(t, first, "Motion")
	liveProjected := (dx*initialMotion[0] + dz*initialMotion[2]) / startDistance
	var trajectory [][3]float64
	best := startDistance
	near := false
	for s := 0; s < 8; s++ {
		if s != 0 {
			step(3, wire.observe)
		}
		data := first
		if s != 0 {
			data = query(thrown.id, thrown.uuid)
		}
		item := allayPickupGroundStack(data)
		if !heldNoteHeadStackIs(item, "minecraft:emerald", 1) {
			t.Fatalf("delivery identity %d lost its emerald: %#v", thrown.id, data)
		}
		at := allayDeliveryVector(t, data, "Pos")
		trajectory = append(trajectory, at)
		distance := math.Hypot(at[0]-target[0], at[2]-target[2])
		best = math.Min(best, distance)
		near = near || (distance <= .75 && math.Abs(at[1]-target[1]) <= 1.25)
	}
	tx++
	memory = sampleAllayNoteMemory(t, ctx, actor, id, uuid, note, tx, wire.observe)
	requireAllayNoteMemory(t, memory, note, true)
	wire.requireReceipts(input.id, thrown.id, want...)
	if elapsed := age - start; before.duplication-memory.duplication != elapsed {
		t.Fatalf("delivery window had %d world ticks and %d Allay ticks", elapsed, before.duplication-memory.duplication)
	}
	t.Logf("target=%v remembered=%v actor=%d allay=%d source=%+v output=%+v live motion=%v horizontal projection=%g live projection=%g start distance=%g closest=%g near=%t samples=%v receipts=%+v",
		target, note, actor.EntityID, id, input, thrown, initialMotion, projected, liveProjected, startDistance, best, near, trajectory, wire.receipts)
	if projected <= .005 || liveProjected <= .005 || thrown.motion[1] <= .05 || best >= startDistance-.2 || !near {
		t.Fatalf("delivery did not launch toward and reach the note neighborhood")
	}
	d.expectAge(age)
}

func allayDeliveryVector(t *testing.T, data map[string]any, key string) [3]float64 {
	t.Helper()
	list, ok := data[key].(nbt.List)
	if !ok || list.Elem != nbt.TagDouble || len(list.Items) != 3 {
		t.Fatalf("invalid typed %s: %#v", key, data[key])
	}
	var out [3]float64
	for i, raw := range list.Items {
		out[i], ok = raw.(float64)
		if !ok || math.IsNaN(out[i]) || math.IsInf(out[i], 0) {
			t.Fatalf("invalid %s component: %#v", key, raw)
		}
	}
	return out
}
