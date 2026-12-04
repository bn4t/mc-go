//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestNoteBlockPlaybackParity checks the instrument, obstruction and deferred
// playback receipts for a tuned note block on both client streams.
func TestNoteBlockPlaybackParity(t *testing.T) {
	const actorName, watcherName = "NotePlayActor", "NotePlayWatcher"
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

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			watcher := compactSaveOpen(t, ctx, endpoint.addr, 776, watcherName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, watcher, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("scoreboard objectives add NotePlay minecraft.custom:minecraft.tune_noteblock"), "commands.scoreboard.objectives.add.success")

			for i, lane := range []struct {
				name, support, cover, instrument string
				frozen                           bool
				soundID                          int32
				pitch                            float32
			}{
				{name: "harp", support: "dirt", cover: "air", instrument: "harp", soundID: 1167, pitch: 0.7937005},
				{name: "bass_support_change", support: "oak_planks", cover: "air", instrument: "bass", soundID: 1162, pitch: 0.7937005},
				{name: "glass_above", support: "dirt", cover: "glass", instrument: "harp", soundID: -1},
				{name: "skull_above", support: "dirt", cover: "skeleton_skull", instrument: "skeleton", soundID: 1182, pitch: 1},
				{name: "two_clicks_frozen_then_step", support: "dirt", cover: "air", instrument: "harp", frozen: true, soundID: 1167, pitch: 0.8408964},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					d.t = t
					pos := [3]int32{int32(5 + i), 162, 7}
					coords := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2])
					below := fmt.Sprintf("%d %d %d", pos[0], pos[1]-1, pos[2])
					above := fmt.Sprintf("%d %d %d", pos[0], pos[1]+1, pos[2])
					face := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2]+1)
					const initial = "minecraft:note_block[instrument=harp,note=7,powered=false]"
					movingBorderReply(t, d.command("setblock "+coords+" "+initial), "commands.setblock.success")
					noteUseCondition(t, &d, "if block "+coords+" "+initial)
					if lane.support != "dirt" {
						movingBorderReply(t, d.command("setblock "+below+" minecraft:"+lane.support), "commands.setblock.success")
					}
					if lane.cover != "air" {
						movingBorderReply(t, d.command("setblock "+above+" minecraft:"+lane.cover), "commands.setblock.success")
					}
					noteUseCondition(t, &d, "if block "+below+" minecraft:"+lane.support)
					noteUseCondition(t, &d, "if block "+above+" minecraft:"+lane.cover)
					noteUseCondition(t, &d, "if block "+face+" minecraft:air")
					noteUseCondition(t, &d, "if block "+coords+" minecraft:note_block[instrument="+lane.instrument+",note=7,powered=false]")
					movingBorderReply(t, d.command("scoreboard players set @s NotePlay 0"), "commands.scoreboard.players.set.success.single")

					waitNoteUseTicks(&d)
					noteUseFence(t, ctx, watcher, "playback-setup-"+lane.name, nil)

					var frozenAge int64
					clicks := 1
					if lane.frozen {
						movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
						frozenAge = d.age()
						clicks = 2
					}

					var owner, observed []notePlaybackReceipt
					seeOwner := func(p conformance.Packet) { owner = appendNotePlaybackReceipt(t, owner, p, pos) }
					seeWatcher := func(p conformance.Packet) { observed = appendNotePlaybackReceipt(t, observed, p, pos) }
					wantStates := make([]world.Block, 0, clicks)
					for click := range clicks {
						wantStates = append(wantStates, notePlaybackState(t, lane.instrument, 8+click))
						seq := int32(180 + 2*i + click)
						var use protocol.Buffer
						use.VarInt(0)
						use.Position(pos[0], pos[1], pos[2])
						use.VarInt(3)
						use.Float(0.5)
						use.Float(0.5)
						use.Float(1)
						use.Bool(false)
						use.Bool(false)
						use.VarInt(seq)
						if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
							t.Fatal(err)
						}
						waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("prediction ack %d", seq), func(p conformance.Packet) bool {
							seeOwner(p)
							if p.ID != server.IDPlayBlockChangedAck {
								return false
							}
							r := protocol.NewPacketReader(p.Data)
							got, err := r.VarInt()
							return err == nil && got == seq && r.Remaining() == 0
						})
					}

					if lane.frozen {
						before, after := waitNotePlaybackTicks(t, ctx, actor, 0, seeOwner)
						if before != frozenAge || after != frozenAge {
							t.Fatalf("use during frozen age %d queried world ages %d and %d", frozenAge, before, after)
						}
						noteUseFence(t, ctx, watcher, "playback-frozen-before-step", seeWatcher)
						checkNotePlayback(t, "owner before step", owner, wantStates, -1, 0, false)
						checkNotePlayback(t, "watcher before step", observed, wantStates, -1, 0, false)
						throughOwner, throughWatcher := len(owner), len(observed)
						if err := actor.Command("tick step 1"); err != nil {
							t.Fatal(err)
						}
						var stepReceipt bool
						noteUseFence(t, ctx, actor, "playback-step-accepted", func(p conformance.Packet) {
							seeOwner(p)
							if p.ID == server.IDPlaySystemChatCB {
								key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
								stepReceipt = stepReceipt || (ok && key == "commands.tick.step.success")
							}
						})
						if !stepReceipt {
							t.Fatal("missing tick step acceptance receipt")
						}
						stepAge := waitNotePlaybackAge(t, ctx, actor, frozenAge+1, seeOwner)
						if stepAge != frozenAge+1 {
							t.Fatalf("one frozen step reached %d, want %d", stepAge, frozenAge+1)
						}
						noteUseFence(t, ctx, watcher, "playback-frozen-after-step", seeWatcher)
						checkNotePlayback(t, "owner after step", owner[throughOwner:], nil, lane.soundID, lane.pitch, false)
						checkNotePlayback(t, "watcher after step", observed[throughWatcher:], nil, lane.soundID, lane.pitch, false)
						t.Logf("frozen age %d to %d: both note changes received before the step, one note-9 playback after it", frozenAge, stepAge)
					} else {
						from, to := waitNotePlaybackTicks(t, ctx, actor, 4, seeOwner)
						noteUseFence(t, ctx, watcher, "playback-after-"+lane.name, seeWatcher)
						checkNotePlayback(t, "owner", owner, wantStates, lane.soundID, lane.pitch, false)
						checkNotePlayback(t, "watcher", observed, wantStates, lane.soundID, lane.pitch, true)
						t.Logf("world %d to %d: sound=%d pitch=%g on both streams", from, to, lane.soundID, lane.pitch)
					}

					note := 7 + clicks
					noteUseCondition(t, &d, fmt.Sprintf("if block %s minecraft:note_block[instrument=%s,note=%d,powered=false]", coords, lane.instrument, note))
					noteUseCondition(t, &d, "if block "+above+" minecraft:"+lane.cover)
					stat := readEndReturnInteger(t, &d, "scoreboard players get @s NotePlay", "commands.scoreboard.players.get.success")
					if stat != int32(clicks) {
						t.Fatalf("tuning score = %d, want %d for note %d", stat, clicks, note)
					}

					if lane.frozen {
						d.expectAge(frozenAge + 1)
						movingBorderReply(t, d.command("tick unfreeze"), "commands.tick.status.running")
					}
				}) {
					return
				}
			}
		})
	}
}

func readNotePlaybackAge(t *testing.T, ctx context.Context, c *conformance.PlayClient, observe func(conformance.Packet)) int64 {
	t.Helper()
	if err := c.Command("time query gametime"); err != nil {
		t.Fatal(err)
	}
	var age int64
	waitNoteUsePacket(t, ctx, c, "world tick receipt", func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if !ok || key != "commands.time.query.gametime" {
			return false
		}
		if len(args) != 1 {
			t.Fatalf("malformed game time receipt: %#v", args)
		}
		age, ok = args[0].(int64)
		if !ok {
			t.Fatalf("malformed game time value: %#v", args[0])
		}
		return true
	})
	return age
}

func waitNotePlaybackTicks(t *testing.T, ctx context.Context, c *conformance.PlayClient, count int64, observe func(conformance.Packet)) (int64, int64) {
	t.Helper()
	first := readNotePlaybackAge(t, ctx, c, observe)
	return first, waitNotePlaybackAge(t, ctx, c, first+count, observe)
}

func waitNotePlaybackAge(t *testing.T, ctx context.Context, c *conformance.PlayClient, want int64, observe func(conformance.Packet)) int64 {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		if age := readNotePlaybackAge(t, ctx, c, observe); age >= want {
			return age
		}
	}
}

type notePlaybackSound struct {
	id, source    int32
	name          string
	volume, pitch float32
}

type notePlaybackReceipt struct {
	id           int32
	state        world.Block
	sound        notePlaybackSound
	action, data byte
	eventBlock   int32
}

func notePlaybackState(t *testing.T, instrument string, note int) world.Block {
	t.Helper()
	state, ok := world.BlockStateOf("note_block", map[string]string{
		"instrument": instrument, "note": fmt.Sprint(note), "powered": "false",
	})
	if !ok {
		t.Fatalf("missing note block state for instrument %s note %d", instrument, note)
	}
	return state
}

func checkNotePlayback(t *testing.T, stream string, receipts []notePlaybackReceipt, states []world.Block, soundID int32, pitch float32, stateBeforeSound bool) {
	t.Helper()
	ids := server.LatestVersion().IDs
	var actualStates []world.Block
	var presentation []notePlaybackReceipt
	for _, receipt := range receipts {
		switch receipt.id {
		case server.IDPlayBlockUpdateCB:
			if len(actualStates) == 0 || actualStates[len(actualStates)-1] != receipt.state {
				actualStates = append(actualStates, receipt.state)
			}
		case ids.PlaySound, ids.PlayBlockEvent:
			if stateBeforeSound && !slices.Equal(actualStates, states) {
				t.Fatalf("%s received presentation before the tuned state: %+v", stream, receipts)
			}
			presentation = append(presentation, receipt)
		}
	}
	if states != nil && !slices.Equal(actualStates, states) {
		t.Fatalf("%s note states %v, want %v. Receipts: %+v", stream, actualStates, states, receipts)
	}
	var want []notePlaybackReceipt
	if soundID >= 0 {
		want = []notePlaybackReceipt{
			{id: ids.PlaySound, sound: notePlaybackSound{id: soundID, source: 2, volume: 3, pitch: pitch}},
			{id: ids.PlayBlockEvent, eventBlock: 109},
		}
	}
	if !slices.Equal(presentation, want) {
		t.Fatalf("%s playback %+v, want %+v", stream, presentation, want)
	}
}

func appendNotePlaybackReceipt(t *testing.T, receipts []notePlaybackReceipt, p conformance.Packet, pos [3]int32) []notePlaybackReceipt {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	ids := server.LatestVersion().IDs
	switch p.ID {
	case server.IDPlayBlockUpdateCB, ids.PlaySectionBlocksUpdate:
		for _, state := range appendNoteUseUpdate(t, nil, p, pos) {
			receipts = append(receipts, notePlaybackReceipt{id: server.IDPlayBlockUpdateCB, state: state})
		}
	case ids.PlayBlockEvent:
		x, y, z, err := r.Position()
		if err != nil {
			t.Fatalf("malformed block event position %x", p.Data)
		}
		if [3]int32{x, y, z} != pos {
			break
		}
		action, a := r.Byte()
		data, b := r.Byte()
		block, c := r.VarInt()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			t.Fatalf("malformed note block event %x", p.Data)
		}
		receipts = append(receipts, notePlaybackReceipt{id: p.ID, action: action, data: data, eventBlock: block})
	case ids.PlaySound:
		holder, err := r.VarInt()
		if err != nil || holder < 0 {
			t.Fatalf("malformed sound holder %x", p.Data)
		}
		sound := notePlaybackSound{id: holder - 1}
		if holder == 0 {
			var nameErr error
			sound.name, nameErr = r.String()
			hasRange, rangeErr := r.Bool()
			if nameErr != nil || rangeErr != nil {
				t.Fatalf("malformed direct sound holder %x", p.Data)
			}
			if hasRange {
				if _, err := r.Float(); err != nil {
					t.Fatalf("malformed direct sound range %x", p.Data)
				}
			}
		}
		source, a := r.VarInt()
		x, b := r.Int()
		y, c := r.Int()
		z, d := r.Int()
		if a != nil || b != nil || c != nil || d != nil {
			t.Fatalf("malformed positioned sound header %x", p.Data)
		}
		if [3]int32{x >> 3, y >> 3, z >> 3} != pos {
			break
		}
		if [3]int32{x, y, z} != [3]int32{8*pos[0] + 4, 8*pos[1] + 4, 8*pos[2] + 4} {
			t.Fatalf("note sound position %d,%d,%d misses the center of %v", x, y, z, pos)
		}
		volume, a := r.Float()
		pitch, b := r.Float()
		_, c = r.Long()
		if a != nil || b != nil || c != nil || r.Remaining() != 0 {
			t.Fatalf("malformed positioned note sound %x", p.Data)
		}
		sound.source, sound.volume, sound.pitch = source, volume, pitch
		receipts = append(receipts, notePlaybackReceipt{id: p.ID, sound: sound})
	}
	return receipts
}
