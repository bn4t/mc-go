//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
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

// TestHeldHeadNoteSoundParity checks the chosen head stack, actual
// placement, skull data and stepped playback on both endpoints.
func TestHeldHeadNoteSoundParity(t *testing.T) {
	const actorName, watcherName = "HeldNoteActor", "HeldNoteWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, watcherName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(watcherName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.address, 776, actorName)
			watcher := compactSaveOpen(t, ctx, endpoint.address, 776, watcherName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("scoreboard objectives add HeldHeadTune minecraft.custom:minecraft.tune_noteblock"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives add HeldHeadSneak minecraft.custom:minecraft.sneak_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("item replace entity @s weapon.offhand with minecraft:stone 3"), "commands.item.entity.set.success.single")

			for i, lane := range []struct{ name, sound string }{
				{"component", "minecraft:block.amethyst_block.chime"},
				{"blank", ""},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					x := int32(5 + i)
					note, skull := [3]int32{x, 162, 7}, [3]int32{x, 163, 7}
					noteCoords := fmt.Sprintf("%d 162 7", x)
					skullCoords := fmt.Sprintf("%d 163 7", x)
					d.command(fmt.Sprintf("fill %d 162 7 %d 163 8 minecraft:air", x, x))
					movingBorderReply(t, d.command("setblock "+noteCoords+" minecraft:note_block[instrument=harp,note=7,powered=false]"), "commands.setblock.success")
					noteUseCondition(t, &d, "if block "+skullCoords+" minecraft:air")
					noteUseCondition(t, &d, fmt.Sprintf("if block %d 162 8 minecraft:air", x))
					noteUseCondition(t, &d, "if block "+noteCoords+" minecraft:note_block[instrument=harp,note=7,powered=false]")
					movingBorderReply(t, d.command("scoreboard players set @s HeldHeadTune 0"), "commands.scoreboard.players.set.success.single")
					tx := int32(510 + 10*i)

					item := "minecraft:player_head"
					if lane.sound != "" {
						item += fmt.Sprintf("[minecraft:note_block_sound=%q]", lane.sound)
					}
					if err := actor.Command("item replace entity @s weapon.mainhand with " + item + " 2"); err != nil {
						t.Fatal(err)
					}
					var response []conformance.Packet
					var installed heldNoteHeadSlot
					collectSetup := func(p conformance.Packet) {
						if p.ID == server.IDPlaySystemChatCB {
							response = append(response, p)
						}
						if slot, ok := readHeldNoteHeadSlot(t, p); ok {
							installed = slot
						}
					}
					noteUseFence(t, ctx, actor, "held-head-item-"+lane.name, collectSetup)
					movingBorderReply(t, response, "commands.item.entity.set.success.single")
					if installed.count == 0 {
						waitNoteUsePacket(t, ctx, actor, "selected head slot", func(p conformance.Packet) bool {
							collectSetup(p)
							return installed.count != 0
						})
					}
					if installed.count != 2 || installed.sound != lane.sound {
						t.Fatalf("selected item receipt = %+v, want two heads with sound %q", installed, lane.sound)
					}
					main, off := queryHeldNoteHeadHands(t, ctx, actor, tx)
					if !heldNoteHeadStackIs(main, "minecraft:player_head", 2) || !heldNoteHeadStackIs(off, "minecraft:stone", 3) {
						t.Fatalf("selected inventory main=%#v off=%#v", main, off)
					}
					if sound := heldNoteHeadStackSound(main); sound != installed.sound {
						t.Fatalf("selected slot and live held tag disagree: %+v and %#v", installed, main)
					}
					t.Logf("selected slot wire=%+v player main=%#v off=%#v", installed, main, off)

					movingBorderReply(t, d.command("scoreboard players set @s HeldHeadSneak 0"), "commands.scoreboard.players.set.success.single")
					if err := actor.SendPacket(server.IDPlayPlayerInputSB, []byte{0x20}); err != nil {
						t.Fatal(err)
					}
					waitNoteUseTicks(&d)
					noteUseCondition(t, &d, "if score @s HeldHeadSneak matches 1..")
					noteUseFence(t, ctx, watcher, "held-head-place-ready-"+lane.name, nil)

					var placedOwner, placedWatcher []noteHeadReceipt
					capturePlaceOwner := func(p conformance.Packet) {
						placedOwner = appendNoteHeadReceipt(t, placedOwner, p, note)
					}
					capturePlaceWatcher := func(p conformance.Packet) {
						placedWatcher = appendNoteHeadReceipt(t, placedWatcher, p, note)
					}
					sendHeldNoteHeadUse(t, ctx, actor, note, 1, [3]float32{0.5, 1, 0.5}, int32(300+2*i), capturePlaceOwner)
					from, to := waitNotePlaybackTicks(t, ctx, actor, 4, capturePlaceOwner)
					noteUseFence(t, ctx, watcher, "held-head-placed-"+lane.name, capturePlaceWatcher)
					noteUseCondition(t, &d, "if block "+skullCoords+" minecraft:player_head")
					noteUseCondition(t, &d, "if block "+noteCoords+" minecraft:note_block[instrument=custom_head,note=7,powered=false]")
					tuneScore := func() int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s HeldHeadTune", "commands.scoreboard.players.get.success")
					}
					if score := tuneScore(); score != 0 {
						t.Fatalf("placement changed the note tuning statistic to %d", score)
					}
					main, off = queryHeldNoteHeadHands(t, ctx, actor, tx+1)
					if !heldNoteHeadStackIs(main, "minecraft:player_head", 1) || !heldNoteHeadStackIs(off, "minecraft:stone", 3) ||
						heldNoteHeadStackSound(main) != installed.sound {
						t.Fatalf("survival placement should consume one selected head: main=%#v off=%#v", main, off)
					}
					checkHeldNoteHeadPlacement(t, "owner", placedOwner, note, skull)
					checkHeldNoteHeadPlacement(t, "observer", placedWatcher, note, skull)
					wantTag := map[string]any{"components": map[string]any{}}
					if lane.sound != "" {
						wantTag["note_block_sound"] = lane.sound
					}
					if tag := queryNoteHeadTag(t, ctx, actor, skull, tx+2); !reflect.DeepEqual(tag, wantTag) {
						t.Fatalf("placed skull data = %#v, want %#v", tag, wantTag)
					}
					t.Logf("placement age %d to %d, one head remains with sound %q, skull = %#v", from, to, installed.sound, wantTag)

					if err := actor.SendPacket(server.IDPlayPlayerInputSB, []byte{0}); err != nil {
						t.Fatal(err)
					}
					movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
					age := d.age()
					noteUseFence(t, ctx, watcher, "held-head-tune-ready-"+lane.name, nil)
					var owner, observer []noteHeadReceipt
					seeOwner := func(p conformance.Packet) { owner = appendNoteHeadReceipt(t, owner, p, note) }
					seeObserver := func(p conformance.Packet) { observer = appendNoteHeadReceipt(t, observer, p, note) }
					sendHeldNoteHeadUse(t, ctx, actor, note, 3, [3]float32{0.5, 0.5, 1}, int32(301+2*i), seeOwner)
					if before := readNotePlaybackAge(t, ctx, actor, seeOwner); before != age {
						t.Fatalf("frozen user action advanced age %d to %d", age, before)
					}
					noteUseFence(t, ctx, watcher, "held-head-before-step-"+lane.name, seeObserver)
					state := notePlaybackState(t, "custom_head", 8)
					checkNoteHeadTune(t, "owner", owner, note, state)
					checkNoteHeadTune(t, "observer", observer, note, state)
					beforeOwner, beforeObserver := len(owner), len(observer)
					notePowerCommand(t, ctx, actor, "tick step 1", "commands.tick.step.success", "held-head-step-"+lane.name, seeOwner)
					stepped := waitNotePlaybackAge(t, ctx, actor, age+1, seeOwner)
					if stepped != age+1 {
						t.Fatalf("one step advanced %d to %d", age, stepped)
					}
					noteUseFence(t, ctx, actor, "held-head-owner-done-"+lane.name, seeOwner)
					noteUseFence(t, ctx, watcher, "held-head-observer-done-"+lane.name, seeObserver)
					var want []noteHeadReceipt
					if lane.sound != "" {
						ids := server.LatestVersion().IDs
						want = []noteHeadReceipt{
							{
								position: [3]int32{8*note[0] + 4, 8*note[1] + 4, 8*note[2] + 4},
								packet: notePlaybackReceipt{id: ids.PlaySound, sound: notePlaybackSound{
									id: -1, name: lane.sound, source: 2, volume: 3, pitch: 1,
								}},
							},
							{position: note, packet: notePlaybackReceipt{id: ids.PlayBlockEvent, eventBlock: 109}},
						}
					}
					if got := owner[beforeOwner:]; !slices.Equal(got, want) {
						t.Fatalf("owner playback = %+v, want %+v", got, want)
					}
					if got := observer[beforeObserver:]; !slices.Equal(got, want) {
						t.Fatalf("observer playback = %+v, want %+v", got, want)
					}
					t.Logf("step %d to %d, note sound %q on both streams", age, stepped, lane.sound)
					noteUseCondition(t, &d, "if block "+noteCoords+" minecraft:note_block[instrument=custom_head,note=8,powered=false]")
					if score := tuneScore(); score != 1 {
						t.Errorf("tune statistic %d, want one", score)
					}
					if tag := queryNoteHeadTag(t, ctx, actor, skull, tx+3); !reflect.DeepEqual(tag, wantTag) {
						t.Errorf("skull data after playback = %#v, want %#v", tag, wantTag)
					}
					main, off = queryHeldNoteHeadHands(t, ctx, actor, tx+4)
					if !heldNoteHeadStackIs(main, "minecraft:player_head", 1) || !heldNoteHeadStackIs(off, "minecraft:stone", 3) ||
						heldNoteHeadStackSound(main) != lane.sound {
						t.Errorf("tune changed the held stack: main=%#v off=%#v", main, off)
					}
					d.expectAge(stepped)
					movingBorderReply(t, d.command("tick unfreeze"), "commands.tick.status.running")
				}) {
					return
				}
			}
		})
	}
}

func checkHeldNoteHeadPlacement(t *testing.T, stream string, receipts []noteHeadReceipt, note, skull [3]int32) {
	t.Helper()
	wantNote := notePlaybackState(t, "custom_head", 7)
	var sawNote, sawSkull bool
	for _, receipt := range receipts {
		if receipt.packet.id != server.IDPlayBlockUpdateCB {
			continue
		}
		switch receipt.position {
		case note:
			sawNote = sawNote || receipt.packet.state == wantNote
		case skull:
			name, _ := world.StateOwner(receipt.packet.state)
			sawSkull = sawSkull || name == "player_head"
		}
	}
	if !sawNote || !sawSkull {
		t.Fatalf("%s placement receipts omit state (note=%t skull=%t): %+v", stream, sawNote, sawSkull, receipts)
	}
}

func sendHeldNoteHeadUse(t *testing.T, ctx context.Context, client *conformance.PlayClient, pos [3]int32, face int32, cursor [3]float32, sequence int32, observe func(conformance.Packet)) {
	t.Helper()
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(pos[0], pos[1], pos[2])
	use.VarInt(face)
	for _, axis := range cursor {
		use.Float(axis)
	}
	use.Bool(false)
	use.Bool(false)
	use.VarInt(sequence)
	if err := client.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, client, fmt.Sprintf("use acknowledgment %d", sequence), func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlayBlockChangedAck {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		acked, err := r.VarInt()
		return err == nil && acked == sequence && r.Remaining() == 0
	})
}

type heldNoteHeadSlot struct {
	count int32
	sound string
}

func readHeldNoteHeadSlot(t *testing.T, p conformance.Packet) (heldNoteHeadSlot, bool) {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	var item heldNoteHeadSlot
	switch p.ID {
	case server.IDPlayContainerSlot:
		window, a := r.VarInt()
		_, b := r.VarInt()
		slot, c := r.Short()
		if a != nil || b != nil || c != nil {
			t.Fatalf("malformed player slot header %x", p.Data)
		}
		if window != 0 || slot != 36 {
			return item, false
		}
	case server.IDPlaySetPlayerInventory:
		slot, err := r.VarInt()
		if err != nil {
			t.Fatalf("malformed player inventory header %x", p.Data)
		}
		if slot != 0 {
			return item, false
		}
	default:
		return item, false
	}
	count, err := r.VarInt()
	if err != nil {
		t.Fatalf("malformed selected slot count %x", p.Data)
	}
	if count <= 0 {
		return item, false
	}
	id, err := r.VarInt()
	if err != nil {
		t.Fatalf("malformed selected item ID %x", p.Data)
	}
	if id != world.ItemIDs["player_head"] {
		return item, false
	}
	added, a := r.VarInt()
	removed, b := r.VarInt()
	if a != nil || b != nil || added < 0 || added > 1 || removed != 0 {
		t.Fatalf("unexpected player head slot patch added=%d removed=%d body=%x", added, removed, p.Data)
	}
	item.count = count
	if added == 1 {
		component, err := r.VarInt()
		if err != nil || component != 71 {
			t.Fatalf("player head component %d, want note_block_sound (71): %v", component, err)
		}
		item.sound, err = r.String()
		if err != nil {
			t.Fatalf("decode note-block sound identifier: %v", err)
		}
	}
	if r.Remaining() != 0 {
		t.Fatalf("player head slot trailing bytes: %x", p.Data)
	}
	return item, true
}

func queryHeldNoteHeadHands(t *testing.T, ctx context.Context, client *conformance.PlayClient, transaction int32) (map[string]any, map[string]any) {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(client.EntityID)
	if err := client.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, client, "typed player inventory", func(p conformance.Packet) bool {
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	got, txErr := protocol.ReadVarInt(r)
	root, nbtErr := nbt.ReadUnnamed(r)
	player, ok := root.(map[string]any)
	if txErr != nil || got != transaction || nbtErr != nil || !ok || r.Len() != 0 || player["SelectedItemSlot"] != int32(0) {
		t.Fatalf("selected inventory query %d got transaction=%d root=%#v remaining=%d errors=%v/%v", transaction, got, root, r.Len(), txErr, nbtErr)
	}
	var main map[string]any
	list, _ := player["Inventory"].(nbt.List)
	for _, value := range list.Items {
		if stack, ok := value.(map[string]any); ok && stack["Slot"] == int8(0) {
			main = stack
			break
		}
	}
	equipment, _ := player["equipment"].(map[string]any)
	off, _ := equipment["offhand"].(map[string]any)
	return main, off
}

func heldNoteHeadStackIs(stack map[string]any, id string, count int32) bool {
	got, ok := stack["count"].(int32)
	if !ok && stack["count"] == nil {
		got = 1
	}
	return stack["id"] == id && got == count
}

func heldNoteHeadStackSound(stack map[string]any) string {
	components, _ := stack["components"].(map[string]any)
	sound, _ := components["minecraft:note_block_sound"].(string)
	return sound
}
