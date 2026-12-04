//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestTadpoleFeedingParity(t *testing.T) {
	const player = "TadpoleFeedWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(player)},
		func(s *server.Server) {
			s.GameMode, s.OpsRequired = server.GameModeSurvival, true
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.SetOpLevel(player, 4)
		})
	defer targets.cleanup()
	tadpole, ok := server.EntityTypeID("tadpole")
	if !ok {
		t.Fatal("missing Tadpole type")
	}
	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.address, 776, player)
			defer client.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			actorPos := [3]float64{8.5, 162, 9.5}
			movingBorderReply(t, d.command("fill 5 161 5 12 161 12 minecraft:stone"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, client, actorPos)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("setblock 7 162 7 minecraft:water[level=0]"), "commands.setblock.success")
			movingBorderReply(t, d.command("setblock 9 162 7 minecraft:water[level=0]"), "commands.setblock.success")
			noteUseCondition(t, &d, "if block 7 162 7 minecraft:water[level=0] if block 9 162 7 minecraft:water[level=0]")

			const initialAge = int32(121)
			p := tadpoleFeedingProbe{t: t, ctx: ctx, client: client}
			var sources [2]dfSpawn
			for lock, x := range []float64{7.5, 9.5} {
				uuid := [4]int32{0, 0, 0, int32(9180 + lock)}
				observe := func(packet conformance.Packet) {
					if packet.ID != server.IDPlaySpawnEntity {
						return
					}
					spawn, ok := dfDecodeSpawn(packet.Data)
					if !ok {
						t.Fatalf("invalid Add Entity %x", packet.Data)
					}
					if coldAllayHeldUUIDWords(spawn.uuid) != uuid {
						return
					}
					if spawn.typ != tadpole || [3]float64{spawn.x, spawn.y, spawn.z} != ([3]float64{x, 162, 7.5}) || sources[lock].eid != 0 {
						t.Fatalf("unexpected source Add Entity %+v", spawn)
					}
					sources[lock] = spawn
				}
				command := fmt.Sprintf(`summon minecraft:tadpole %g 162 7.5 {UUID:[I;0,0,0,%d],Age:%d,AgeLocked:%db,NoAI:1b,NoGravity:1b,PersistenceRequired:1b}`, x, uuid[3], initialAge, lock)
				notePowerCommand(t, ctx, client, command, "commands.summon.success", fmt.Sprintf("tadpole-feed-source-%d", lock), observe)
				if sources[lock].eid == 0 {
					waitNoteUsePacket(t, ctx, client, "paired Tadpole", func(packet conformance.Packet) bool {
						observe(packet)
						return sources[lock].eid != 0
					})
				}
			}

			frozenAge := readNotePlaybackAge(t, ctx, client, p.observe)
			for _, lane := range []struct {
				name, item         string
				lock               int8
				wantAge, wantCount int32
			}{
				{"locked slime ball", "slime_ball", 1, initialAge, 3},
				{"unrelated item", "stick", 0, initialAge, 3},
				{"unlocked slime ball", "slime_ball", 0, 2501, 2},
			} {
				target := sources[lane.lock]
				itemID, ok := world.ItemID(lane.item)
				if !ok {
					t.Fatalf("missing item %s", lane.item)
				}
				itemName := "minecraft:" + lane.item
				p.slots = nil
				command := fmt.Sprintf("item replace entity @s hotbar.0 with %s 3", itemName)
				notePowerCommand(t, ctx, client, command, "commands.item.entity.set.success.single", "tadpole-feed-stock", p.observe)
				seed, seeded := p.installedSlot(itemID, 3)
				if !seeded {
					waitNoteUsePacket(t, ctx, client, "installed main-hand stack", func(packet conformance.Packet) bool {
						p.observe(packet)
						seed, seeded = p.installedSlot(itemID, 3)
						return seeded
					})
				}
				beforeHeld := p.held(actorPos)
				beforeAge, beforeLock := p.target(target)
				if beforeHeld != (noteUseStack{Item: itemName, Count: 3}) || beforeAge != initialAge || beforeLock != lane.lock {
					t.Fatalf("%s setup: held=%+v Age=%d AgeLocked=%d", lane.name, beforeHeld, beforeAge, beforeLock)
				}
				if age := readNotePlaybackAge(t, ctx, client, p.observe); age != frozenAge {
					t.Fatalf("%s start game time %d, want frozen %d", lane.name, age, frozenAge)
				}
				p.slots = nil

				var click protocol.Buffer
				click.VarInt(target.eid)
				click.VarInt(0)
				click.Raw(lpVec3(0, .1, 0))
				click.Bool(false)
				mixedSend(t, client, server.IDPlayInteractSB, click.Bytes())

				// The two Tag Queries follow Interact on the same Play stream.
				// The time query separately checks that no world frame elapsed.
				afterAge, afterLock := p.target(target)
				afterHeld := p.held(actorPos)
				noteUseFence(t, ctx, client, "tadpole-feed-lane-done", p.observe)
				if age := readNotePlaybackAge(t, ctx, client, p.observe); age != frozenAge {
					t.Fatalf("%s end game time %d, want frozen %d", lane.name, age, frozenAge)
				}
				t.Logf("%s game time=%d Tadpole id=%d Age=%d→%d AgeLocked=%d→%d held=%+v→%+v installed revision=%d live slot updates=%v",
					lane.name, frozenAge, target.eid, beforeAge, afterAge, beforeLock, afterLock, beforeHeld, afterHeld, seed.state, p.slots)
				if afterAge != lane.wantAge || afterLock != lane.lock || afterHeld != (noteUseStack{Item: itemName, Count: lane.wantCount}) {
					t.Fatalf("%s: Age=%d AgeLocked=%d held=%+v, want Age=%d AgeLocked=%d %s×%d",
						lane.name, afterAge, afterLock, afterHeld, lane.wantAge, lane.lock, itemName, lane.wantCount)
				}
				if afterHeld == beforeHeld {
					if len(p.slots) != 0 {
						t.Fatalf("%s: unexpected main-hand slot updates %v", lane.name, p.slots)
					}
					continue
				}
				if len(p.slots) != 1 || p.slots[0].packet != server.IDPlayContainerSlot ||
					p.slots[0].item != itemID || p.slots[0].count != lane.wantCount || (p.slots[0].state-seed.state)&32767 != 1 {
					t.Fatalf("%s: main-hand slot updates %v, want one Container Slot for %s×%d at the revision after %d",
						lane.name, p.slots, itemName, lane.wantCount, seed.state)
				}
			}
		})
	}
}

type tadpoleFeedingSlot struct {
	packet, state, item, count int32
}

type tadpoleFeedingProbe struct {
	t      *testing.T
	ctx    context.Context
	client *conformance.PlayClient
	tx     int32
	slots  []tadpoleFeedingSlot
}

func (p *tadpoleFeedingProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	if stack, state, ok := openBookHeldSlot(p.t, packet, 0); ok {
		p.slots = append(p.slots, tadpoleFeedingSlot{packet.ID, state, stack.ID, stack.Count})
	}
}

func (p *tadpoleFeedingProbe) installedSlot(item, count int32) (tadpoleFeedingSlot, bool) {
	for i := len(p.slots) - 1; i >= 0; i-- {
		slot := p.slots[i]
		if slot.packet == server.IDPlayContainerSlot && slot.state >= 0 && slot.item == item && slot.count == count {
			return slot, true
		}
	}
	return tadpoleFeedingSlot{}, false
}

func (p *tadpoleFeedingProbe) tag(id int32, position [3]float64) map[string]any {
	p.t.Helper()
	p.tx++
	var q protocol.Buffer
	q.VarInt(p.tx)
	q.VarInt(id)
	mixedSend(p.t, p.client, server.IDPlayEntityTagQuerySB, q.Bytes())
	packet := waitNoteUsePacket(p.t, p.ctx, p.client, fmt.Sprintf("typed entity %d", id), func(packet conformance.Packet) bool {
		p.observe(packet)
		return packet.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	transaction, txErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	pos, posOK := root["Pos"].(nbt.List)
	wantPos := []any{position[0], position[1], position[2]}
	if txErr != nil || tagErr != nil || !ok || r.Len() != 0 || transaction != p.tx ||
		!posOK || pos.Elem != nbt.TagDouble || !reflect.DeepEqual(pos.Items, wantPos) {
		p.t.Fatalf("entity %d query %d returned transaction %d, errors %v/%v, tag %#v, want position %v",
			id, p.tx, transaction, txErr, tagErr, root, wantPos)
	}
	return root
}

func (p *tadpoleFeedingProbe) held(position [3]float64) noteUseStack {
	p.t.Helper()
	root := p.tag(p.client.EntityID, position)
	list, listOK := root["Inventory"].(nbt.List)
	if root["SelectedItemSlot"] != int32(0) || !listOK || list.Elem != nbt.TagCompound {
		p.t.Fatalf("invalid selected inventory %#v", root)
	}
	for _, entry := range list.Items {
		stack, ok := entry.(map[string]any)
		if !ok || stack["Slot"] != int8(0) {
			continue
		}
		item, itemOK := stack["id"].(string)
		count, countOK := stack["count"].(int32)
		if !itemOK || !countOK || count < 1 {
			p.t.Fatalf("invalid main-hand item %#v", stack)
		}
		return noteUseStack{Item: item, Count: count}
	}
	p.t.Fatal("missing selected hotbar stack")
	return noteUseStack{}
}

func (p *tadpoleFeedingProbe) target(spawn dfSpawn) (age int32, lock int8) {
	p.t.Helper()
	tag := p.tag(spawn.eid, [3]float64{spawn.x, spawn.y, spawn.z})
	uuid := coldAllayHeldUUIDWords(spawn.uuid)
	age, ageOK := tag["Age"].(int32)
	lock, lockOK := tag["AgeLocked"].(int8)
	if !ageOK || !lockOK || !reflect.DeepEqual(tag["UUID"], uuid[:]) || tag["NoAI"] != int8(1) {
		p.t.Fatalf("unexpected paired Tadpole %d tag %#v", spawn.eid, tag)
	}
	return age, lock
}
