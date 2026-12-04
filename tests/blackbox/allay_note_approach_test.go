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

func TestAllayNoteApproachParity(t *testing.T) {
	const player = "NoteApproach"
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
			checkAllayNoteApproach(t, endpoint.addr, player)
		})
	}
}

func checkAllayNoteApproach(t *testing.T, addr, player string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, player)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("fill 4 161 5 14 161 14 minecraft:dirt"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, c, [3]float64{7.5, 162, 9.5})
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age, tx := d.age(), int32(2510)
	ignore := func(conformance.Packet) {}
	step := func(n int64, observe func(conformance.Packet)) {
		t.Helper()
		start := age
		notePowerCommand(t, ctx, c, fmt.Sprintf("tick step %d", n), "commands.tick.step.success",
			fmt.Sprintf("allay-approach-step-%d", age), observe)
		age = waitNotePlaybackAge(t, ctx, c, start+n, observe)
		if age != start+n {
			t.Fatalf("world tick step %d advanced age %d to %d", n, start, age)
		}
		noteUseFence(t, ctx, c, fmt.Sprintf("allay-approach-age-%d", age), observe)
	}

	note := [3]int32{5, 162, 7}
	target := [3]float64{5.5, 163, 7.5}
	origin := [3]float64{10.5, 162.25, 7.5}
	movingBorderReply(t, d.command("setblock 5 162 7 minecraft:note_block[instrument=harp,note=7,powered=false]"), "commands.setblock.success")
	condition := "if block 5 163 7 minecraft:air if block 5 162 8 minecraft:air"
	for x := 6; x <= 10; x++ {
		condition += fmt.Sprintf(" if block %d 161 7 minecraft:dirt if block %d 162 7 minecraft:air if block %d 163 7 minecraft:air", x, x, x)
	}
	noteUseCondition(t, &d, condition)
	const arenaItems = "@e[type=minecraft:item,x=8,y=162.25,z=7.5,distance=..9]"
	noteUseCondition(t, &d, "unless entity "+arenaItems)

	allayID, allayUUID := summonAllayNoteListener(t, ctx, c, "note_approach_allay")
	if c.EntityID <= 0 || allayID <= 0 || c.EntityID == allayID {
		t.Fatalf("unpaired actor %d or Allay %d", c.EntityID, allayID)
	}
	step(3, ignore)
	movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:emerald"), "commands.item.entity.set.success.single")
	tx++
	if hands := queryNoteUseHands(t, ctx, c, tx); hands != ([2]noteUseStack{{Item: "minecraft:emerald", Count: 1}}) {
		t.Fatalf("handoff setup did not install exactly one emerald: %v", hands)
	}
	var interact protocol.Buffer
	interact.VarInt(allayID)
	interact.VarInt(0)
	interact.Raw(lpVec3(0, .2, 0))
	interact.Bool(false)
	if err := c.SendPacket(server.IDPlayInteractSB, interact.Bytes()); err != nil {
		t.Fatal(err)
	}
	var fed server.ItemStack
	seeHand := func(p conformance.Packet) {
		if item, ok := readAllayPickupMainHandPacket(t, p, allayID); ok {
			fed = item
		}
	}
	noteUseFence(t, ctx, c, "allay-approach-handoff", seeHand)
	step(2, seeHand)
	tx++
	if fed != (server.ItemStack{ID: world.ItemIDs["emerald"], Count: 1}) || queryNoteUseHands(t, ctx, c, tx) != ([2]noteUseStack{}) {
		t.Fatalf("owner %d did not transfer one emerald to Allay %d: equipment=%+v", c.EntityID, allayID, fed)
	}

	var noteReceipts []notePlaybackReceipt
	seeNote := func(p conformance.Packet) { noteReceipts = appendNotePlaybackReceipt(t, noteReceipts, p, note) }
	sendHeldNoteHeadUse(t, ctx, c, note, 3, [3]float32{.5, .5, 1}, 695, seeNote)
	step(9, seeNote)
	checkNotePlayback(t, "Allay approach setup", noteReceipts, nil, 1167, .7937005, false)
	movingBorderReply(t, d.command("tp @e[type=minecraft:allay,tag=note_approach_allay,limit=1] 10.5 162.25 7.5"), "commands.teleport.success.location.single")
	placeNoteUsePlayer(t, ctx, c, [3]float64{12.5, 162, 12.5})
	noteUseCondition(t, &d, "if block 5 162 7 minecraft:note_block[instrument=harp,note=8,powered=false] if block 5 163 7 minecraft:air")

	wire := newAllayPickupWire(t)
	query := func(id int32, uuid [4]int32) map[string]any {
		t.Helper()
		tx++
		return queryAllayPickupEntity(t, ctx, c, id, uuid, tx, wire.observe)
	}
	type allaySample struct {
		age         int64
		pose        [3]float64
		duplication int64
		rangeXZ     float64
	}
	sample := func() allaySample {
		t.Helper()
		tag := query(allayID, allayUUID)
		pose := allayPickupPos(t, tag)
		brain, _ := tag["Brain"].(map[string]any)
		memories, _ := brain["memories"].(map[string]any)
		requireAllayNoteMemory(t, allayNoteMemorySample{
			liked: memories["minecraft:liked_noteblock"], cooldown: memories["minecraft:liked_noteblock_cooldown_ticks"],
		}, note, true)
		counter, ok := tag["DuplicationCooldown"].(int64)
		if !ok || counter <= 0 || !heldNoteHeadStackIs(allayPickupMainHand(tag), "minecraft:emerald", 1) {
			t.Fatalf("Allay %d lost its typed tick counter or hand sample: %#v", allayID, tag)
		}
		return allaySample{age, pose, counter, math.Hypot(pose[0]-target[0], pose[2]-target[2])}
	}
	before := sample()
	if before.pose != origin || before.rangeXZ != 5 {
		t.Fatalf("Allay must start five horizontal blocks outside the throw gate: %+v", before)
	}
	const input = `summon minecraft:item 10.5 162.25 7.5 {Tags:["note_approach_input"],NoGravity:1b,Motion:[0.0d,0.0d,0.0d],PickupDelay:0s,Item:{id:"minecraft:emerald",count:1}}`
	notePowerCommand(t, ctx, c, input, "commands.summon.success", "allay-approach-input", wire.observe)
	if len(wire.spawns) == 0 {
		waitNoteUsePacket(t, ctx, c, "Allay approach emerald source", func(p conformance.Packet) bool {
			wire.observe(p)
			return len(wire.spawns) != 0
		})
	}
	if len(wire.spawns) != 1 || wire.spawns[0].position != origin {
		t.Fatalf("unpaired source spawn: %+v", wire.spawns)
	}
	source := wire.spawns[0]
	inputTag := query(source.id, source.uuid)
	tags, _ := inputTag["Tags"].(nbt.List)
	if !heldNoteHeadStackIs(allayPickupGroundStack(inputTag), "minecraft:emerald", 1) || inputTag["PickupDelay"] != int16(0) ||
		tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any("note_approach_input")) {
		t.Fatalf("invalid typed ground input %+v: %#v", source, inputTag)
	}
	if frozen := readNotePlaybackAge(t, ctx, c, wire.observe); frozen != age {
		t.Fatalf("ground input advanced the frozen age %d to %d", age, frozen)
	}

	const approachLimit = int64(160)
	const sampleInterval = int64(4)
	path := []allaySample{before}
	closestBeforeThrow := before.rangeXZ
	for age-before.age < approachLimit && len(wire.spawns) == 1 {
		step(sampleInterval, wire.observe)
		s := sample()
		path = append(path, s)
		if len(wire.spawns) == 1 {
			closestBeforeThrow = math.Min(closestBeforeThrow, s.rangeXZ)
		}
	}
	noteUseFence(t, ctx, c, "allay-approach-window-done", wire.observe)
	launch := path[len(path)-1]
	if before.duplication-launch.duplication != launch.age-before.age {
		t.Fatalf("world advanced %d ticks while Allay's tick counter advanced %d", launch.age-before.age, before.duplication-launch.duplication)
	}
	want := []allayPickupReceipt{
		{packet: server.IDPlaySpawnEntity, item: source.id},
		{packet: server.IDPlayTakeItem, item: source.id, collector: allayID, count: 1},
		{packet: server.IDPlayRemoveEntity, item: source.id},
	}
	t.Logf("actor=%d allay=%d UUID=%v note=%v closest pre-delivery distance=%g typed Allay samples=%+v",
		c.EntityID, allayID, allayUUID, note, closestBeforeThrow, path)
	if len(wire.spawns) != 2 {
		t.Fatalf("want one distinct delivery after %d admitted world and Allay ticks: source=%+v spawns=%+v receipts=%+v",
			launch.age-before.age, source, wire.spawns, wire.receipts)
	}
	delivery := wire.spawns[1]
	if delivery.id == source.id || delivery.uuid == source.uuid {
		t.Fatalf("delivery reused the pickup source identity: source=%+v delivery=%+v", source, delivery)
	}
	want = append(want, allayPickupReceipt{packet: server.IDPlaySpawnEntity, item: delivery.id})
	wire.requireReceipts(source.id, delivery.id, want...)
	launchDistance := math.Hypot(delivery.position[0]-target[0], delivery.position[2]-target[2])
	if closestBeforeThrow >= before.rangeXZ-1 || launchDistance >= before.rangeXZ-1 {
		t.Fatalf("Allay delivery lacked approach before launch: start distance=%g closest pre-delivery distance=%g launch distance=%g",
			before.rangeXZ, closestBeforeThrow, launchDistance)
	}
	var flight [][3]float64
	closestItem := math.Inf(1)
	arrived := false
	const flightLimit = int64(48)
	for start := age; ; {
		data := query(delivery.id, delivery.uuid)
		if !heldNoteHeadStackIs(allayPickupGroundStack(data), "minecraft:emerald", 1) {
			t.Fatalf("delivery %d did not retain exactly one emerald: %#v", delivery.id, data)
		}
		pos := allayPickupPos(t, data)
		flight = append(flight, pos)
		distance := math.Hypot(pos[0]-target[0], pos[2]-target[2])
		closestItem = math.Min(closestItem, distance)
		arrived = arrived || (distance <= 1.5 && math.Abs(pos[1]-target[1]) <= 1.5)
		if arrived || age-start >= flightLimit {
			break
		}
		step(sampleInterval, wire.observe)
	}
	last := sample()
	if before.duplication-last.duplication != last.age-before.age {
		t.Fatalf("Allay did not tick throughout the delivery window: age %d→%d duplication %d→%d",
			before.age, last.age, before.duplication, last.duplication)
	}
	wire.requireReceipts(source.id, delivery.id, want...)
	t.Logf("source=%+v distinct delivery=%+v Allay at delivery=%+v launch distance=%g typed emerald positions=%v closest=%g arrived=%t receipts=%+v",
		source, delivery, launch, launchDistance, flight, closestItem, arrived, wire.receipts)
	if !arrived {
		t.Fatalf("distinct delivered emerald did not reach the remembered note neighborhood")
	}
	d.expectAge(age)
}
