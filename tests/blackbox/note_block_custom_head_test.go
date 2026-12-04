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

// TestNoteBlockCustomHeadParity verifies skull data and presentation
// for a named and a blank head across a frozen tune and one world step.
func TestNoteBlockCustomHeadParity(t *testing.T) {
	const actorName, watcherName = "NoteHeadActor", "NoteHeadWatch"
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
			movingBorderReply(t, d.command("scoreboard objectives add NoteHead minecraft.custom:minecraft.tune_noteblock"), "commands.scoreboard.objectives.add.success")

			for i, lane := range []struct{ name, sound string }{
				{"stored", "minecraft:block.amethyst_block.chime"},
				{"blank", ""},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					x := int32(5 + i)
					pos, head := [3]int32{x, 162, 7}, [3]int32{x, 163, 7}
					noteCoords := fmt.Sprintf("%d 162 7", x)
					headCoords := fmt.Sprintf("%d 163 7", x)
					d.command(fmt.Sprintf("fill %d 162 7 %d 163 8 minecraft:air", x, x))
					movingBorderReply(t, d.command("setblock "+noteCoords+" minecraft:note_block[instrument=harp,note=7,powered=false]"), "commands.setblock.success")
					headBlock := "minecraft:player_head"
					if lane.sound != "" {
						headBlock += fmt.Sprintf("{note_block_sound:%q}", lane.sound)
					}
					movingBorderReply(t, d.command("setblock "+headCoords+" "+headBlock), "commands.setblock.success")
					noteUseCondition(t, &d, fmt.Sprintf("if block %d 161 7 minecraft:dirt", x))
					noteUseCondition(t, &d, fmt.Sprintf("if block %d 162 8 minecraft:air", x))
					noteUseCondition(t, &d, "if block "+headCoords+" minecraft:player_head")
					noteUseCondition(t, &d, "if block "+noteCoords+" minecraft:note_block[instrument=custom_head,note=7,powered=false]")
					movingBorderReply(t, d.command("scoreboard players set @s NoteHead 0"), "commands.scoreboard.players.set.success.single")
					tag := queryNoteHeadTag(t, ctx, actor, head, int32(420+2*i))
					wantTag := map[string]any{"components": map[string]any{}}
					if lane.sound != "" {
						wantTag["note_block_sound"] = lane.sound
					}
					if !reflect.DeepEqual(tag, wantTag) {
						t.Fatalf("skull setup query = %#v, want %#v", tag, wantTag)
					}

					waitNoteUseTicks(&d)
					movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
					age := d.age()
					noteUseFence(t, ctx, watcher, "note-head-ready-"+lane.name, nil)

					var owner, observer []noteHeadReceipt
					seeOwner := func(p conformance.Packet) { owner = appendNoteHeadReceipt(t, owner, p, pos) }
					seeObserver := func(p conformance.Packet) { observer = appendNoteHeadReceipt(t, observer, p, pos) }
					sequence := int32(230 + i)
					var use protocol.Buffer
					use.VarInt(0)
					use.Position(pos[0], pos[1], pos[2])
					use.VarInt(3)
					use.Float(0.5)
					use.Float(0.5)
					use.Float(1)
					use.Bool(false)
					use.Bool(false)
					use.VarInt(sequence)
					if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}
					waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("prediction ack %d", sequence), func(p conformance.Packet) bool {
						seeOwner(p)
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						got, err := r.VarInt()
						return err == nil && got == sequence && r.Remaining() == 0
					})
					if before := readNotePlaybackAge(t, ctx, actor, seeOwner); before != age {
						t.Fatalf("frozen age = %d, want %d", before, age)
					}
					noteUseFence(t, ctx, watcher, "note-head-before-step-"+lane.name, seeObserver)
					throughOwner, throughObserver := len(owner), len(observer)
					state := notePlaybackState(t, "custom_head", 8)
					checkNoteHeadTune(t, "owner", owner, pos, state)
					checkNoteHeadTune(t, "observer", observer, pos, state)

					notePowerCommand(t, ctx, actor, "tick step 1", "commands.tick.step.success", "note-head-step-"+lane.name, seeOwner)
					stepped := waitNotePlaybackAge(t, ctx, actor, age+1, seeOwner)
					if stepped != age+1 {
						t.Fatalf("one step advanced %d to %d", age, stepped)
					}
					noteUseFence(t, ctx, actor, "note-head-owner-done-"+lane.name, seeOwner)
					noteUseFence(t, ctx, watcher, "note-head-observer-done-"+lane.name, seeObserver)
					var want []noteHeadReceipt
					if lane.sound != "" {
						ids := server.LatestVersion().IDs
						want = []noteHeadReceipt{
							{
								position: [3]int32{8*pos[0] + 4, 8*pos[1] + 4, 8*pos[2] + 4},
								packet: notePlaybackReceipt{id: ids.PlaySound, sound: notePlaybackSound{
									id: -1, name: lane.sound, source: 2, volume: 3, pitch: 1,
								}},
							},
							{position: pos, packet: notePlaybackReceipt{id: ids.PlayBlockEvent, eventBlock: 109}},
						}
					}
					if got := owner[throughOwner:]; !slices.Equal(got, want) {
						t.Fatalf("owner playback = %+v, want %+v", got, want)
					}
					if got := observer[throughObserver:]; !slices.Equal(got, want) {
						t.Fatalf("observer playback = %+v, want %+v", got, want)
					}
					t.Logf("world %d to %d, skull sound %q, tune state before playback on both streams", age, stepped, lane.sound)

					noteUseCondition(t, &d, "if block "+noteCoords+" minecraft:note_block[instrument=custom_head,note=8,powered=false]")
					noteUseCondition(t, &d, "if block "+headCoords+" minecraft:player_head")
					if score := readEndReturnInteger(t, &d, "scoreboard players get @s NoteHead", "commands.scoreboard.players.get.success"); score != 1 {
						t.Errorf("tune statistic %d, want one", score)
					}
					after := queryNoteHeadTag(t, ctx, actor, head, int32(421+2*i))
					if !reflect.DeepEqual(after, wantTag) {
						t.Errorf("skull data changed during tune: %#v to %#v", tag, after)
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

func queryNoteHeadTag(t *testing.T, ctx context.Context, client *conformance.PlayClient, pos [3]int32, transaction int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.Position(pos[0], pos[1], pos[2])
	if err := client.SendPacket(server.IDPlayBlockEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, client, "skull Tag Query", func(p conformance.Packet) bool {
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	got, err := protocol.ReadVarInt(r)
	if err != nil || got != transaction {
		t.Fatalf("skull query transaction %d, want %d: %v", got, transaction, err)
	}
	rootTag, err := r.ReadByte()
	if err != nil {
		t.Fatal(err)
	}
	if rootTag == nbt.TagEnd && r.Len() == 0 {
		return nil
	}
	if err := r.UnreadByte(); err != nil {
		t.Fatal(err)
	}
	root, err := nbt.ReadUnnamed(r)
	compound, ok := root.(map[string]any)
	if err != nil || !ok || r.Len() != 0 {
		t.Fatalf("skull query root %#v, trailing bytes %d: %v", root, r.Len(), err)
	}
	return compound
}

type noteHeadReceipt struct {
	packet     notePlaybackReceipt
	position   [3]int32 // sound uses eighth-block coordinates
	fixedRange bool
	distance   float32
}

func checkNoteHeadTune(t *testing.T, stream string, receipts []noteHeadReceipt, position [3]int32, state world.Block) {
	t.Helper()
	want := noteHeadReceipt{
		position: position,
		packet:   notePlaybackReceipt{id: server.IDPlayBlockUpdateCB, state: state},
	}
	if len(receipts) == 0 {
		t.Fatalf("%s missed the frozen tune state", stream)
	}
	for _, receipt := range receipts {
		if receipt != want {
			t.Fatalf("%s frozen tune receipt %+v, want %+v", stream, receipt, want)
		}
	}
}

func appendNoteHeadReceipt(t *testing.T, receipts []noteHeadReceipt, packet conformance.Packet, pos [3]int32) []noteHeadReceipt {
	t.Helper()
	ids := server.LatestVersion().IDs
	head := [3]int32{pos[0], pos[1] + 1, pos[2]}
	if packet.ID != ids.PlaySound {
		for _, location := range [][3]int32{pos, head} {
			for _, receipt := range appendNotePlaybackReceipt(t, nil, packet, location) {
				receipts = append(receipts, noteHeadReceipt{position: location, packet: receipt})
			}
		}
		return receipts
	}

	r := protocol.NewPacketReader(packet.Data)
	holder, err := r.VarInt()
	if err != nil || holder < 0 {
		t.Fatalf("sound holder %d: %v", holder, err)
	}
	var name string
	var hasRange bool
	var distance float32
	if holder == 0 {
		var nameErr, rangeErr error
		name, nameErr = r.String()
		hasRange, rangeErr = r.Bool()
		if nameErr != nil || rangeErr != nil {
			t.Fatalf("direct sound holder: %v, %v", nameErr, rangeErr)
		}
		if hasRange {
			distance, err = r.Float()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	source, a := r.VarInt()
	x, b := r.Int()
	y, c := r.Int()
	z, d := r.Int()
	volume, e := r.Float()
	pitch, f := r.Float()
	_, g := r.Long()
	if a != nil || b != nil || c != nil || d != nil || e != nil || f != nil || g != nil || r.Remaining() != 0 {
		t.Fatalf("malformed positioned sound body %x", packet.Data)
	}
	cell := [3]int32{x >> 3, y >> 3, z >> 3}
	if cell == pos || cell == head {
		receipts = append(receipts, noteHeadReceipt{
			position: [3]int32{x, y, z}, fixedRange: hasRange, distance: distance,
			packet: notePlaybackReceipt{id: packet.ID, sound: notePlaybackSound{
				id: holder - 1, name: name, source: source, volume: volume, pitch: pitch,
			}},
		})
	}
	return receipts
}
