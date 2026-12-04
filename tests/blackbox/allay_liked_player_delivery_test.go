//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestAllayLikedPlayerDeliveryParity(t *testing.T) {
	const player = "LikedAllayTarget"
	for _, lane := range []struct {
		name     string
		x        float64
		approach bool
	}{
		{"five_blocks", 11.5, true},
		{"within_throw_range", 8.75, false},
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
			for _, endpoint := range []struct {
				name, addr string
			}{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
				t.Run(endpoint.name, func(t *testing.T) {
					requireAllayLikedPlayerDelivery(t, endpoint.addr, player, [3]float64{lane.x, 162, 7.5}, lane.approach)
				})
			}
		})
	}
}

func requireAllayLikedPlayerDelivery(t *testing.T, addr, player string, target [3]float64, approach bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c := compactSaveOpen(t, ctx, addr, 776, player)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	origin := [3]float64{6.5, 162.25, 7.5}
	movingBorderReply(t, d.command("fill 4 161 5 14 161 12 minecraft:dirt"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, c, [3]float64{7.5, 162, 9.5})
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age, tx := d.age(), int32(2700)
	ignore := func(conformance.Packet) {}
	step := func(n int64, observe func(conformance.Packet)) {
		t.Helper()
		start := age
		notePowerCommand(t, ctx, c, fmt.Sprintf("tick step %d", n), "commands.tick.step.success",
			fmt.Sprintf("allay-liked-step-%d", start), observe)
		age = waitNotePlaybackAge(t, ctx, c, start+n, observe)
		if age != start+n {
			t.Fatalf("world advanced %d to %d, expected %d admitted ticks", start, age, n)
		}
		noteUseFence(t, ctx, c, fmt.Sprintf("allay-liked-age-%d", age), observe)
	}
	condition := ""
	for x := 6; x <= 12; x++ {
		condition += fmt.Sprintf(" if block %d 161 7 minecraft:dirt if block %d 162 7 minecraft:air if block %d 163 7 minecraft:air", x, x, x)
	}
	noteUseCondition(t, &d, condition[1:])
	const arenaItems = "@e[type=minecraft:item,x=9,y=162.25,z=7.5,distance=..7]"
	noteUseCondition(t, &d, "unless entity "+arenaItems)

	allayID, allayUUID := summonAllayNoteListener(t, ctx, c, "liked_delivery_allay")
	if c.EntityID <= 0 || allayID <= 0 || c.EntityID == allayID {
		t.Fatalf("unpaired actor %d or Allay %d", c.EntityID, allayID)
	}
	step(3, ignore)
	movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:emerald"), "commands.item.entity.set.success.single")
	tx++
	if hands := queryNoteUseHands(t, ctx, c, tx); hands != ([2]noteUseStack{{Item: "minecraft:emerald", Count: 1}}) {
		t.Fatalf("handoff source did not hold one emerald: %v", hands)
	}
	coldAllayHeldInteract(t, c, allayID)
	var equipped server.ItemStack
	seeEquipment := func(p conformance.Packet) {
		if item, ok := readAllayPickupMainHandPacket(t, p, allayID); ok {
			equipped = item
		}
	}
	noteUseFence(t, ctx, c, "allay-liked-handoff", seeEquipment)
	step(2, seeEquipment)
	tx++
	if equipped != (server.ItemStack{ID: world.ItemIDs["emerald"], Count: 1}) || queryNoteUseHands(t, ctx, c, tx) != ([2]noteUseStack{}) {
		t.Fatalf("actor %d did not hand one emerald to Allay %d: equipment=%+v", c.EntityID, allayID, equipped)
	}
	movingBorderReply(t, d.command("tp @e[type=minecraft:allay,tag=liked_delivery_allay,limit=1] 6.5 162.25 7.5"), "commands.teleport.success.location.single")
	placeNoteUsePlayer(t, ctx, c, target)

	wire := newAllayPickupWire(t)
	query := func(id int32, uuid [4]int32) map[string]any {
		t.Helper()
		tx++
		return queryAllayPickupEntity(t, ctx, c, id, uuid, tx, wire.observe)
	}
	ownerUUID := coldAllayHeldUUIDWords(server.OfflineUUID(player))
	wantLiked := map[string]any{"value": ownerUUID[:]}
	horizontal := func(pos [3]float64) float64 {
		return math.Hypot(pos[0]-target[0], pos[2]-target[2])
	}
	type sample struct {
		age, ticksLeft int64
		position       [3]float64
		distance       float64
	}
	allay := func() sample {
		t.Helper()
		tag := query(allayID, allayUUID)
		brain, _ := tag["Brain"].(map[string]any)
		memories, _ := brain["memories"].(map[string]any)
		position := allayPickupPos(t, tag)
		count, ok := tag["DuplicationCooldown"].(int64)
		if !ok || count <= 0 || !reflect.DeepEqual(memories["minecraft:liked_player"], wantLiked) ||
			memories["minecraft:liked_noteblock"] != nil || memories["minecraft:liked_noteblock_cooldown_ticks"] != nil ||
			!heldNoteHeadStackIs(allayPickupMainHand(tag), "minecraft:emerald", 1) {
			t.Fatalf("invalid typed Allay precondition for liked-player delivery: %+v", tag)
		}
		return sample{age, count, position, horizontal(position)}
	}
	before := allay()
	wantDistance := target[0] - origin[0]
	if before.position != origin || before.distance != wantDistance || (before.distance > 3) != approach {
		t.Fatalf("invalid initial Allay pose or target: pose=%+v target=%v outsideGate=%t", before, target, approach)
	}

	const command = `summon minecraft:item 6.5 162.25 7.5 {Tags:["liked_delivery_input"],NoGravity:1b,Motion:[0.0d,0.0d,0.0d],PickupDelay:0s,Item:{id:"minecraft:emerald",count:1}}`
	notePowerCommand(t, ctx, c, command, "commands.summon.success", "allay-liked-ground-input", wire.observe)
	if len(wire.spawns) == 0 {
		waitNoteUsePacket(t, ctx, c, "Allay liked-player emerald input", func(p conformance.Packet) bool {
			wire.observe(p)
			return len(wire.spawns) != 0
		})
	}
	if len(wire.spawns) != 1 || wire.spawns[0].position != origin {
		t.Fatalf("wrong ground input Add Entity: %+v", wire.spawns)
	}
	source := wire.spawns[0]
	tag := query(source.id, source.uuid)
	tags, _ := tag["Tags"].(nbt.List)
	if !heldNoteHeadStackIs(allayPickupGroundStack(tag), "minecraft:emerald", 1) ||
		tag["PickupDelay"] != int16(0) || tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any("liked_delivery_input")) {
		t.Fatalf("wrong typed ground input %d: %#v", source.id, tag)
	}
	if frozen := readNotePlaybackAge(t, ctx, c, wire.observe); frozen != age {
		t.Fatalf("input changed frozen world age from %d to %d", age, frozen)
	}

	const approachLimit = int64(160)
	path := []sample{before}
	closestBeforeThrow := before.distance
	for age-before.age < approachLimit && len(wire.spawns) == 1 {
		// Admit one tick at a time so the first delivery is queried
		// while it is still outside the player's pickup neighborhood.
		step(1, wire.observe)
		if len(wire.spawns) == 1 && (age-before.age)%4 == 0 {
			s := allay()
			path = append(path, s)
			closestBeforeThrow = math.Min(closestBeforeThrow, s.distance)
		}
	}
	launch := allay()
	if before.ticksLeft-launch.ticksLeft != launch.age-before.age {
		t.Fatalf("world advanced %d ticks and Allay advanced %d", launch.age-before.age, before.ticksLeft-launch.ticksLeft)
	}
	want := []allayPickupReceipt{
		{packet: server.IDPlaySpawnEntity, item: source.id},
		{packet: server.IDPlayTakeItem, item: source.id, collector: allayID, count: 1},
		{packet: server.IDPlayRemoveEntity, item: source.id},
	}
	t.Logf("actor=%d liked UUID=%v target=%v Allay=%d UUID=%v closest before output=%g typed approach samples=%+v",
		c.EntityID, ownerUUID, target, allayID, allayUUID, closestBeforeThrow, path)
	if len(wire.spawns) == 1 {
		wire.requireReceipts(source.id, 0, want...)
		noteUseCondition(t, &d, "unless entity "+arenaItems)
		d.expectAge(age)
		t.Logf("after %d admitted world and Allay ticks: pickup=%+v, closest=%g, no tracked replacement or live arena item, final Allay pose=%v",
			age-before.age, wire.receipts, closestBeforeThrow, launch.position)
		t.Fatal("Allay did not deliver to its liked player in the admitted observation window")
	}
	if len(wire.spawns) != 2 || wire.spawns[1].id == source.id || wire.spawns[1].uuid == source.uuid {
		t.Fatalf("expected a distinct delivered emerald: source=%+v spawns=%+v", source, wire.spawns)
	}
	delivery := wire.spawns[1]
	want = append(want, allayPickupReceipt{packet: server.IDPlaySpawnEntity, item: delivery.id})
	wire.requireReceipts(source.id, delivery.id, want...)
	initial := query(delivery.id, delivery.uuid)
	if !heldNoteHeadStackIs(allayPickupGroundStack(initial), "minecraft:emerald", 1) {
		t.Fatalf("delivery %d had the wrong typed stack: %#v", delivery.id, initial)
	}
	startDistance := horizontal(delivery.position)
	launchProjection := (target[0]-delivery.position[0])*delivery.motion[0] + (target[2]-delivery.position[2])*delivery.motion[2]
	firstMotion := allayDeliveryVector(t, initial, "Motion")
	t.Logf("unmodified delivery launch from exact one-tick capture: source=%+v output=%+v Allay=%+v typed pose=%v motion=%v delay=%#v projection toward player=%g",
		source, delivery, launch, allayPickupPos(t, initial), firstMotion, initial["PickupDelay"], launchProjection)

	// Keep the real delivered entity available for flight samples even
	// when a frozen player frame could pick it up. This edit follows
	// the native launch receipt and must preserve its movement and item.
	const protectedDelay = int16(32767)
	words := delivery.uuid
	selector := fmt.Sprintf("@e[type=minecraft:item,nbt={UUID:[I;%d,%d,%d,%d]},limit=1]", words[0], words[1], words[2], words[3])
	notePowerCommand(t, ctx, c, fmt.Sprintf("data merge entity %s {PickupDelay:%ds}", selector, protectedDelay),
		"commands.data.entity.modified", "allay-liked-protect-flight", wire.observe)
	protected := query(delivery.id, delivery.uuid)
	if protected["PickupDelay"] != protectedDelay {
		t.Fatalf("delivery %d pickup shield did not apply: %#v", delivery.id, protected)
	}
	for _, key := range []string{"Pos", "Motion", "Item", "Age", "OnGround", "NoGravity", "Owner"} {
		if !reflect.DeepEqual(protected[key], initial[key]) {
			t.Fatalf("delivery %d pickup-only edit changed %s from %#v to %#v", delivery.id, key, initial[key], protected[key])
		}
	}
	if frozen := readNotePlaybackAge(t, ctx, c, wire.observe); frozen != age {
		t.Fatalf("delivery %d pickup-only edit advanced frozen world age %d to %d", delivery.id, age, frozen)
	}

	var flight [][3]float64
	closestItem := math.Inf(1)
	var nearby bool
	const flightLimit = int64(48)
	begin := age
	for {
		data := protected
		if age != begin {
			data = query(delivery.id, delivery.uuid)
		}
		if !heldNoteHeadStackIs(allayPickupGroundStack(data), "minecraft:emerald", 1) || data["PickupDelay"] != protectedDelay {
			t.Fatalf("tracked delivery %d changed its emerald or pickup shield: %#v", delivery.id, data)
		}
		pos := allayPickupPos(t, data)
		flight = append(flight, pos)
		distance := horizontal(pos)
		closestItem = math.Min(closestItem, distance)
		nearby = age > begin && distance <= 1.6 && math.Abs(pos[1]-target[1]) <= 1.5
		if nearby || age-begin >= flightLimit {
			break
		}
		step(1, wire.observe)
	}
	wire.requireReceipts(source.id, delivery.id, want...)
	t.Logf("source=%+v distinct delivery=%+v launch Allay=%+v initial motion=%v projection toward player=%g spawn distance=%g closest item=%g nearby=%t flight=%v receipts=%+v",
		source, delivery, launch, firstMotion, launchProjection, startDistance, closestItem, nearby, flight, wire.receipts)
	typedStart := allayPickupPos(t, initial)
	typedProjection := (target[0]-typedStart[0])*firstMotion[0] + (target[2]-typedStart[2])*firstMotion[2]
	if launchProjection <= 0 || typedProjection <= 0 || !nearby {
		t.Fatalf("distinct emerald did not launch toward and reach the liked player: packet projection=%g typed projection=%g closest item=%g", launchProjection, typedProjection, closestItem)
	}
	if approach && (closestBeforeThrow >= before.distance-1 || startDistance >= before.distance-1) {
		t.Fatalf("Allay did not approach its liked player before throwing: initial distance=%g closest before throw=%g launch distance=%g", before.distance, closestBeforeThrow, startDistance)
	}
	d.expectAge(age)
}
