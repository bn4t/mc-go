//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestAllayNotePickupParity(t *testing.T) {
	const actorName = "NotePickupProbe"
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
			c := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			checkAllayNotePickup(t, ctx, c)
		})
	}
}

func checkAllayNotePickup(t *testing.T, ctx context.Context, c *conformance.PlayClient) {
	t.Helper()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
	handOff := [3]float64{7.5, 162, 9.5}
	placeNoteUsePlayer(t, ctx, c, handOff)
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age, tx := d.age(), int32(950)
	ignore := func(conformance.Packet) {}
	note := [3]int32{5, 162, 7}
	besideNote := [3]float64{6.5, 162.25, 7.5}
	emeraldID, ok := world.ItemID("emerald")
	if !ok {
		t.Fatal("missing emerald item ID")
	}
	emerald := server.ItemStack{ID: emeraldID, Count: 1}
	for i, lane := range []struct {
		name       string
		giveSample bool
	}{{"empty_hand", false}, {"matching_hand", true}} {
		if !t.Run(lane.name, func(t *testing.T) {
			d.t = t
			placeNoteUsePlayer(t, ctx, c, handOff)
			movingBorderReply(t, d.command("setblock 5 162 7 minecraft:note_block[instrument=harp,note=7,powered=false]"), "commands.setblock.success")
			noteUseCondition(t, &d, "if block 5 163 7 minecraft:air if block 5 162 8 minecraft:air")
			allayTag := "pickup_note_allay_" + lane.name
			allayID, allayUUID := summonAllayNoteListener(t, ctx, c, allayTag)
			step := func(count int64, capture func(conformance.Packet)) {
				t.Helper()
				start := age
				notePowerCommand(t, ctx, c, fmt.Sprintf("tick step %d", count), "commands.tick.step.success", fmt.Sprintf("allay-pickup-step-%d", age), capture)
				age = waitNotePlaybackAge(t, ctx, c, start+count, capture)
				if age != start+count {
					t.Fatalf("step advanced age %d to %d, want %d admitted ticks", start, age, count)
				}
				noteUseFence(t, ctx, c, fmt.Sprintf("allay-pickup-age-%d", age), capture)
			}
			query := func(id int32, uuid [4]int32, capture func(conformance.Packet)) map[string]any {
				t.Helper()
				tx++
				return queryAllayPickupEntity(t, ctx, c, id, uuid, tx, capture)
			}

			if c.EntityID <= 0 || allayID <= 0 || c.EntityID == allayID {
				t.Fatalf("unpaired actor %d or Allay %d", c.EntityID, allayID)
			}
			interact := func(want server.ItemStack) {
				t.Helper()
				var packet protocol.Buffer
				packet.VarInt(allayID)
				packet.VarInt(0)
				packet.Raw(lpVec3(0, 0.2, 0))
				packet.Bool(false)
				if err := c.SendPacket(server.IDPlayInteractSB, packet.Bytes()); err != nil {
					t.Fatal(err)
				}
				var stack server.ItemStack
				var seen bool
				observeEquipment := func(p conformance.Packet) {
					if item, changed := readAllayPickupMainHandPacket(t, p, allayID); changed {
						stack, seen = item, true
					}
				}
				noteUseFence(t, ctx, c, "allay-pickup-interact", observeEquipment)
				step(2, observeEquipment)
				if !seen || stack != want {
					t.Fatalf("actor %d interacting with Allay %d: equipped=%+v (seen %t), want %+v",
						c.EntityID, allayID, stack, seen, want)
				}
			}
			ownerHand := func() map[string]any {
				t.Helper()
				tx++
				main, _ := queryHeldNoteHeadHands(t, ctx, c, tx)
				return main
			}
			step(3, ignore)
			keep := query(allayID, allayUUID, ignore)
			if equipment := allayPickupMainHand(keep); equipment != nil {
				t.Fatalf("fresh Allay main hand has an item: %#v", equipment)
			}
			if lane.giveSample {
				movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with minecraft:emerald 1"), "commands.item.entity.set.success.single")
				if held := ownerHand(); !heldNoteHeadStackIs(held, "minecraft:emerald", 1) {
					t.Fatalf("giving player did not hold exactly one emerald: %#v", held)
				}
				interact(emerald)
				if main := ownerHand(); main != nil {
					t.Fatalf("survival handoff did not consume the player's sample: %#v", main)
				}
			}
			var noteReceipts []notePlaybackReceipt
			captureNote := func(p conformance.Packet) { noteReceipts = appendNotePlaybackReceipt(t, noteReceipts, p, note) }
			sendHeldNoteHeadUse(t, ctx, c, note, 3, [3]float32{0.5, 0.5, 1}, int32(640+i), captureNote)
			step(7, captureNote)
			checkNotePlayback(t, lane.name, noteReceipts, nil, 1167, 0.7937005, false)
			tx++
			before := sampleAllayNoteMemory(t, ctx, c, allayID, allayUUID, note, tx, ignore)
			requireAllayNoteMemory(t, before, note, true)
			movingBorderReply(t, d.command("tp @e[type=minecraft:allay,tag="+allayTag+",limit=1] 6.5 162.25 7.5"), "commands.teleport.success.location.single")
			placeNoteUsePlayer(t, ctx, c, [3]float64{10.5, 162, 10.5})
			keep = query(allayID, allayUUID, ignore)
			if got := allayPickupPos(t, keep); got != besideNote {
				t.Fatalf("Allay live position %v, want %v", got, besideNote)
			}
			if inv := keep["Inventory"]; inv != nil {
				list, ok := inv.(nbt.List)
				if !ok || len(list.Items) != 0 {
					t.Fatalf("Allay started with a nonempty internal inventory: %#v", inv)
				}
			}
			noteUseCondition(t, &d, "if block 5 162 7 minecraft:note_block[instrument=harp,note=8,powered=false]")

			wire := newAllayPickupWire(t)
			itemTag := "pickup_note_item_" + lane.name
			summon := fmt.Sprintf(`summon minecraft:item 6.5 162.25 7.5 {Tags:[%q],NoGravity:1b,Motion:[0.0d,0.0d,0.0d],PickupDelay:0s,Item:{id:"minecraft:emerald",count:1}}`, itemTag)
			notePowerCommand(t, ctx, c, summon, "commands.summon.success", "allay-item-input-"+lane.name, wire.observe)
			if len(wire.spawns) == 0 {
				waitNoteUsePacket(t, ctx, c, "tracked ground input", func(p conformance.Packet) bool {
					wire.observe(p)
					return len(wire.spawns) != 0
				})
			}
			if len(wire.spawns) != 1 || wire.spawns[0].position != besideNote {
				t.Fatalf("unpaired ground input in frozen note arena: %+v", wire.spawns)
			}
			input := wire.spawns[0]
			raw := query(input.id, input.uuid, wire.observe)
			item := allayPickupGroundStack(raw)
			tags, _ := raw["Tags"].(nbt.List)
			if !heldNoteHeadStackIs(item, "minecraft:emerald", 1) || raw["PickupDelay"] != int16(0) ||
				tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any(itemTag)) {
				t.Fatalf("input %d did not hold the tagged pickup-ready emerald: %#v", input.id, raw)
			}
			start := age
			if frozen := readNotePlaybackAge(t, ctx, c, wire.observe); frozen != start {
				t.Fatalf("input setup advanced frozen age %d to %d", start, frozen)
			}
			step(12, wire.observe)
			tx++
			after := sampleAllayNoteMemory(t, ctx, c, allayID, allayUUID, note, tx, wire.observe)
			requireAllayNoteMemory(t, after, note, true)
			if got := before.duplication - after.duplication; got != age-start {
				t.Fatalf("proved world ticks %d disagree with Allay ticks %d", age-start, got)
			}
			if math.Abs(after.position[0]-besideNote[0]) > 1 || math.Abs(after.position[1]-besideNote[1]) > 1 || math.Abs(after.position[2]-besideNote[2]) > 1 {
				t.Fatalf("Allay left the nearby pickup window: end pose=%v item=%v", after.position, besideNote)
			}
			noteUseFence(t, ctx, c, "allay-pickup-delivery-done-"+lane.name, wire.observe)
			sourceSpawn := allayPickupReceipt{packet: server.IDPlaySpawnEntity, item: input.id}
			if lane.giveSample {
				if len(wire.spawns) != 2 || wire.spawns[1].id == input.id || wire.spawns[1].uuid == input.uuid {
					t.Fatalf("expected a separately paired emerald delivery: input=%+v spawns=%+v receipts=%+v", input, wire.spawns, wire.receipts)
				}
				delivery := wire.spawns[1]
				want := []allayPickupReceipt{
					sourceSpawn,
					{packet: server.IDPlayTakeItem, item: input.id, collector: allayID, count: 1},
					{packet: server.IDPlayRemoveEntity, item: input.id},
					{packet: server.IDPlaySpawnEntity, item: delivery.id},
				}
				wire.requireReceipts(input.id, delivery.id, want...)
				if saved := query(delivery.id, delivery.uuid, wire.observe); !heldNoteHeadStackIs(allayPickupGroundStack(saved), "minecraft:emerald", 1) {
					t.Fatalf("delivered entity %d did not contain one emerald: %#v", delivery.id, saved)
				}
				if main := ownerHand(); main != nil {
					t.Fatalf("actor %d acquired the delivery while outside pickup range: %#v", c.EntityID, main)
				}
				wire.requireReceipts(input.id, delivery.id, want...)
				// A real empty-hand take-back proves the original sample
				// survived the independent pickup and delivery.
				placeNoteUsePlayer(t, ctx, c, handOff)
				interact(server.ItemStack{})
				if main := ownerHand(); !heldNoteHeadStackIs(main, "minecraft:emerald", 1) {
					t.Fatalf("take-back did not return the retained sample to actor %d: %#v", c.EntityID, main)
				}
				t.Logf("actor=%d Allay=%d input=%d delivery=%d ordered receipts=%+v", c.EntityID, allayID, input.id, delivery.id, wire.receipts)
			} else {
				wire.requireReceipts(input.id, 0, sourceSpawn)
				if raw := query(input.id, input.uuid, wire.observe); !heldNoteHeadStackIs(allayPickupGroundStack(raw), "minecraft:emerald", 1) {
					t.Fatalf("empty-hand control lost its original stack: %#v", raw)
				}
				if keep := query(allayID, allayUUID, wire.observe); allayPickupMainHand(keep) != nil {
					t.Fatalf("unfed Allay changed its equipped hand: %#v", keep["equipment"])
				}
				wire.requireReceipts(input.id, 0, sourceSpawn)
				movingBorderReply(t, d.command("kill @e[type=minecraft:item,tag="+itemTag+",limit=1]"), "commands.kill.success.single")
				t.Logf("empty-hand actor=%d Allay=%d original item=%d remained through age %d→%d", c.EntityID, allayID, input.id, start, age)
			}
			movingBorderReply(t, d.command("kill @e[type=minecraft:allay,tag="+allayTag+",limit=1]"), "commands.kill.success.single")
			d.expectAge(age)
		}) {
			return
		}
	}
}

type allayPickupItemSpawn struct {
	id               int32
	uuid             [4]int32
	position, motion [3]float64
}

type allayPickupReceipt struct {
	packet, item, collector, count int32
}

type allayPickupWire struct {
	t        *testing.T
	itemType int32
	spawns   []allayPickupItemSpawn
	receipts []allayPickupReceipt
}

func newAllayPickupWire(t *testing.T) *allayPickupWire {
	t.Helper()
	item, ok := server.EntityTypeID("item")
	if !ok {
		t.Fatal("missing item entity wire type")
	}
	return &allayPickupWire{t: t, itemType: item}
}

func (w *allayPickupWire) observe(p conformance.Packet) {
	w.t.Helper()
	r := protocol.NewPacketReader(p.Data)
	switch p.ID {
	case server.IDPlaySpawnEntity:
		id, a := r.VarInt()
		uuid, b := r.UUID()
		kind, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			w.t.Fatalf("invalid Add Entity %x: %v/%v/%v", p.Data, a, b, c)
		}
		if kind != w.itemType {
			return
		}
		x, a := r.Double()
		y, b := r.Double()
		z, c := r.Double()
		vx, vy, vz, motionErr := r.ReadLpVec3()
		if a != nil || b != nil || c != nil || motionErr != nil {
			w.t.Fatalf("invalid item spawn position or motion %x", p.Data)
		}
		spawn := allayPickupItemSpawn{id: id, position: [3]float64{x, y, z}, motion: [3]float64{vx, vy, vz}}
		for i, coordinate := range spawn.position {
			speed := spawn.motion[i]
			if math.IsNaN(coordinate) || math.IsInf(coordinate, 0) || math.IsNaN(speed) || math.IsInf(speed, 0) {
				w.t.Fatalf("nonfinite item spawn position or motion %x", p.Data)
			}
		}
		for i := range spawn.uuid {
			spawn.uuid[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
		}
		w.spawns = append(w.spawns, spawn)
		w.receipts = append(w.receipts, allayPickupReceipt{packet: p.ID, item: id})
	case server.IDPlayTakeItem:
		source, a := r.VarInt()
		taker, b := r.VarInt()
		count, c := r.VarInt()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			w.t.Fatalf("invalid take-item packet %x", p.Data)
		}
		w.receipts = append(w.receipts, allayPickupReceipt{packet: p.ID, item: source, collector: taker, count: count})
	case server.IDPlayRemoveEntity:
		count, err := r.VarInt()
		if err != nil || count < 0 || int(count) > r.Remaining() {
			w.t.Fatalf("invalid remove-entity packet %x", p.Data)
		}
		for range count {
			id, err := r.VarInt()
			if err != nil {
				w.t.Fatalf("invalid removed entity ID %x", p.Data)
			}
			w.receipts = append(w.receipts, allayPickupReceipt{packet: p.ID, item: id})
		}
		if r.Remaining() != 0 {
			w.t.Fatalf("trailing remove-entity bytes %x", p.Data)
		}
	}
}

func (w *allayPickupWire) requireReceipts(input, output int32, want ...allayPickupReceipt) {
	w.t.Helper()
	var got []allayPickupReceipt
	for _, receipt := range w.receipts {
		if receipt.packet == server.IDPlayRemoveEntity && receipt.item != input && receipt.item != output {
			continue
		}
		got = append(got, receipt)
	}
	if !slices.Equal(got, want) {
		w.t.Fatalf("item pickup and delivery order = %+v, want %+v", got, want)
	}
}

func allayPickupGroundStack(tag map[string]any) map[string]any {
	item, _ := tag["Item"].(map[string]any)
	return item
}

func queryAllayPickupEntity(t *testing.T, ctx context.Context, c *conformance.PlayClient, id int32, uuid [4]int32, transaction int32, observe func(conformance.Packet)) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(id)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, c, fmt.Sprintf("entity %d typed data", id), func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	tx, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	data, ok := value.(map[string]any)
	if a != nil || b != nil || !ok || tx != transaction || r.Len() != 0 || !reflect.DeepEqual(data["UUID"], uuid[:]) {
		t.Fatalf("entity %d Tag Query tx=%d want=%d uuid=%v root=%#v errors=%v/%v", id, tx, transaction, uuid, value, a, b)
	}
	return data
}

func readAllayPickupMainHandPacket(t *testing.T, p conformance.Packet, allayID int32) (server.ItemStack, bool) {
	t.Helper()
	var stack server.ItemStack
	if p.ID != server.IDPlaySetEquipment {
		return stack, false
	}
	r := protocol.NewPacketReader(p.Data)
	entity, err := r.VarInt()
	if err != nil {
		t.Fatalf("malformed equipment entity ID %x: %v", p.Data, err)
	}
	if entity != allayID {
		return stack, false
	}
	found := false
	for {
		slot, a := r.Byte()
		item, b := readSlotBB(r)
		if a != nil || b != nil {
			t.Fatalf("malformed equipment for Allay %d: %x (%v/%v)", allayID, p.Data, a, b)
		}
		if slot&0x7f == 0 {
			stack, found = item, true
		}
		if slot&0x80 == 0 {
			if r.Remaining() != 0 {
				t.Fatalf("trailing equipment bytes for Allay %d: %x", allayID, p.Data)
			}
			return stack, found
		}
	}
}

func allayPickupMainHand(tag map[string]any) map[string]any {
	equipment, _ := tag["equipment"].(map[string]any)
	main, _ := equipment["mainhand"].(map[string]any)
	return main
}

func allayPickupPos(t *testing.T, tag map[string]any) [3]float64 {
	t.Helper()
	pos, ok := tag["Pos"].(nbt.List)
	if !ok || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 {
		t.Fatalf("invalid entity position %#v", tag["Pos"])
	}
	var out [3]float64
	for i, value := range pos.Items {
		axis, ok := value.(float64)
		if !ok || math.IsNaN(axis) || math.IsInf(axis, 0) {
			t.Fatalf("invalid entity position coordinate %#v", value)
		}
		out[i] = axis
	}
	return out
}
