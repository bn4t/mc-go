//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestNoteBlockTuningParity checks native main-hand tuning, offhand and
// secondary-use controls, and the exact held items on both endpoints.
func TestNoteBlockTuningParity(t *testing.T) {
	const actorName, observerName = "NoteTuneActor", "NoteTuneWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(actorName, observerName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(actorName, 4)
			s.SetOpLevel(observerName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			observer := compactSaveOpen(t, ctx, endpoint.addr, 776, observerName)
			d := movingBorderDriver{t: t, ctx: ctx, client: actor}
			movingBorderReply(t, d.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
			placeNoteUsePlayer(t, ctx, actor, [3]float64{7.5, 162, 9.5})
			placeNoteUsePlayer(t, ctx, observer, [3]float64{8.5, 162, 10.5})
			movingBorderReply(t, d.command("scoreboard objectives add NoteTune minecraft.custom:minecraft.tune_noteblock"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives add NoteSneak minecraft.custom:minecraft.sneak_time"), "commands.scoreboard.objectives.add.success")

			for i, lane := range []struct {
				name, main, off string
				hand            int32
				sneaking, tunes bool
			}{
				{name: "main_empty", main: "air", off: "air", tunes: true},
				{name: "main_stick", main: "stick", off: "air", tunes: true},
				{name: "offhand_stick", main: "air", off: "stick", hand: 1},
				{name: "main_placeable", main: "cobblestone", off: "air", tunes: true},
				{name: "sneak_main_stick", main: "stick", off: "air", sneaking: true},
			} {
				if !t.Run(lane.name, func(t *testing.T) {
					pos := [3]int32{int32(5 + i), 162, 7}
					d.t = t
					coordinate := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2])
					const noteState = "minecraft:note_block[instrument=harp,note=%s,powered=false]"
					initial := fmt.Sprintf(noteState, "24")
					movingBorderReply(t, d.command("setblock "+coordinate+" "+initial), "commands.setblock.success")
					movingBorderReply(t, d.command("scoreboard players set @s NoteTune 0"), "commands.scoreboard.players.set.success.single")
					for j, item := range []string{lane.main, lane.off} {
						slot := []string{"weapon.mainhand", "weapon.offhand"}[j]
						command := "item replace entity @s " + slot + " with minecraft:" + item
						if item != "air" {
							command += " 3"
						}
						movingBorderReply(t, d.command(command), "commands.item.entity.set.success.single")
					}
					noteUseCondition(t, &d, "if block "+coordinate+" "+initial)
					clearAbove := fmt.Sprintf("if block %d %d %d minecraft:air", pos[0], pos[1]+1, pos[2])
					noteUseCondition(t, &d, clearAbove)
					score := func() int32 {
						return readEndReturnInteger(t, &d, "scoreboard players get @s NoteTune", "commands.scoreboard.players.get.success")
					}
					if got := score(); got != 0 {
						t.Fatalf("initial tuning score=%d, want zero", got)
					}
					tx := int32(700 + 2*i)
					before := queryNoteUseHands(t, ctx, actor, tx)
					for j, item := range []string{lane.main, lane.off} {
						want := noteUseStack{}
						if item != "air" {
							want = noteUseStack{"minecraft:" + item, 3}
						}
						if before[j] != want {
							t.Fatalf("setup hand %d=%+v, want %+v", j, before[j], want)
						}
					}

					if lane.sneaking {
						movingBorderReply(t, d.command("scoreboard players set @s NoteSneak 0"), "commands.scoreboard.players.set.success.single")
						if err := actor.SendPacket(server.IDPlayPlayerInputSB, []byte{0x20}); err != nil {
							t.Fatal(err)
						}
					}

					// Drain setup on the same observer stream before the action.
					waitNoteUseTicks(&d)
					if lane.sneaking {
						noteUseCondition(t, &d, "if score @s NoteSneak matches 1..")
					}
					noteUseFence(t, ctx, observer, "note-observer-ready-"+lane.name, nil)

					sequence := int32(120 + i)
					var use protocol.Buffer
					use.VarInt(lane.hand)
					use.Position(pos[0], pos[1], pos[2])
					use.VarInt(1)
					use.Float(0.5)
					use.Float(1)
					use.Float(0.5)
					use.Bool(false)
					use.Bool(false)
					use.VarInt(sequence)
					if err := actor.SendPacket(server.IDPlayUseItemOnSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}

					waitNoteUsePacket(t, ctx, actor, fmt.Sprintf("prediction acknowledgment %d", sequence), func(p conformance.Packet) bool {
						if p.ID != server.IDPlayBlockChangedAck {
							return false
						}
						r := protocol.NewPacketReader(p.Data)
						acked, err := r.VarInt()
						if err != nil || acked != sequence || r.Remaining() != 0 {
							t.Fatalf("prediction acknowledgment = %x, want complete sequence %d", p.Data, sequence)
						}
						return true
					})
					waitNoteUseTicks(&d)
					var watcher []world.Block
					noteUseFence(t, ctx, observer, "note-receipt-"+lane.name, func(p conformance.Packet) {
						watcher = appendNoteUseUpdate(t, watcher, p, pos)
					})

					note, tune := "24", int32(0)
					if lane.tunes {
						note, tune = "0", 1
					}
					noteUseCondition(t, &d, "if block "+coordinate+" "+fmt.Sprintf(noteState, note))
					noteUseCondition(t, &d, clearAbove)
					if got := score(); got != tune {
						t.Errorf("tuning score=%d, want %d", got, tune)
					}
					if after := queryNoteUseHands(t, ctx, actor, tx+1); after != before {
						t.Errorf("hands after use=%+v, want %+v", after, before)
					}
					wantState, ok := world.BlockStateOf("note_block", map[string]string{"instrument": "harp", "note": note, "powered": "false"})
					if !ok {
						t.Fatalf("missing protocol 776 note block state for note %s", note)
					}
					if lane.tunes && len(watcher) == 0 {
						t.Fatalf("observer received no update for the tuned note block %v", pos)
					}
					for _, state := range watcher {
						if state != wantState {
							t.Errorf("observer block state=%v, want %v", world.BlockProperties(state), world.BlockProperties(wantState))
						}
					}
					t.Logf("ack=%d note=24->%s tune=0->%d observer updates=%d", sequence, note, tune, len(watcher))
				}) {
					return
				}
			}
		})
	}
}

func noteUseCondition(t *testing.T, d *movingBorderDriver, condition string) {
	t.Helper()
	marker := fmt.Sprintf("note-use-check-%d", d.serial)
	reply := d.command("execute " + condition + " run tellraw @s " + fmt.Sprintf("%q", marker))
	for _, packet := range reply {
		if compactSaveLiteralToken(packet, marker) {
			return
		}
	}
	t.Fatalf("missing exact witness for %s", condition)
}

func placeNoteUsePlayer(t *testing.T, ctx context.Context, c *conformance.PlayClient, pos [3]float64) {
	t.Helper()
	placePlayerWithColumnTimeout(t, ctx, c, pos, 15*time.Second)
}

func placePlayerWithColumnTimeout(t *testing.T, ctx context.Context, c *conformance.PlayClient, pos [3]float64, columnTimeout time.Duration) {
	t.Helper()
	// The destination can be outside the login window. Follow its
	// column through the initial packets, forgets and completed batches.
	wantX, wantZ := int32(math.Floor(pos[0]/16)), int32(math.Floor(pos[2]/16))
	destination := int64(uint32(wantX)) | int64(wantZ)<<32
	var carriesColumn, resident bool
	observe := func(p conformance.Packet) {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayChunkData:
			x, a := r.Int()
			z, b := r.Int()
			if a != nil || b != nil {
				t.Fatalf("malformed chunk coordinates: %v/%v", a, b)
			}
			carriesColumn = carriesColumn || (x == wantX && z == wantZ)
		case server.IDPlayChunkBatchDone:
			if carriesColumn {
				resident, carriesColumn = true, false
			}
		case server.IDPlayForgetChunk:
			key, err := r.Long()
			if err != nil || r.Remaining() != 0 {
				t.Fatalf("malformed forgotten chunk %x", p.Data)
			}
			if key == destination {
				resident, carriesColumn = false, false
			}
		}
	}
	for _, p := range c.InitialPackets() {
		observe(p)
	}
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g 180 0", pos[0], pos[1], pos[2])); err != nil {
		t.Fatal(err)
	}
	waitNoteUsePacket(t, ctx, c, "arena teleport", func(p conformance.Packet) bool {
		observe(p)
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && [3]float64{x, y, z} == pos
	})
	if err := c.Move(pos[0], pos[1], pos[2], 180, 0, true); err != nil {
		t.Fatal(err)
	}
	noteUseFence(t, ctx, c, "note-arena-position", observe)
	if !resident {
		ready, cancel := context.WithTimeout(ctx, columnTimeout)
		defer cancel()
		if _, err := c.WaitPacket(ready, func(p conformance.Packet) bool {
			observe(p)
			return resident
		}); err != nil {
			t.Fatalf("%s waiting for completed arena column batch (%d,%d): %v", c.Username(), wantX, wantZ, err)
		}
	}
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	noteUseCondition(t, &d, fmt.Sprintf("if entity @s[x=%g,y=%g,z=%g,distance=..0.001]", pos[0], pos[1], pos[2]))
}

func noteUseFence(t *testing.T, ctx context.Context, c *conformance.PlayClient, marker string, observe func(conformance.Packet)) {
	t.Helper()
	ready, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := compactSaveFence(ready, c, marker, observe); err != nil {
		t.Fatalf("%s receipt %s: %v", c.Username(), marker, err)
	}
}

func waitNoteUseTicks(d *movingBorderDriver) {
	d.t.Helper()
	before := d.age()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if d.age() >= before+4 {
			return
		}
	}
	d.t.Fatalf("world did not advance four ticks after age %d", before)
}

func waitNoteUsePacket(t *testing.T, ctx context.Context, c *conformance.PlayClient, label string, match func(conformance.Packet) bool) conformance.Packet {
	t.Helper()
	ready, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := c.WaitPacket(ready, match)
	if err != nil {
		t.Fatalf("%s waiting for %s: %v", c.Username(), label, err)
	}
	return p
}

type noteUseStack struct {
	Item  string
	Count int32
}

func queryNoteUseHands(t *testing.T, ctx context.Context, c *conformance.PlayClient, tx int32) [2]noteUseStack {
	t.Helper()
	var request protocol.Buffer
	request.VarInt(tx)
	request.VarInt(c.EntityID)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, request.Bytes()); err != nil {
		t.Fatal(err)
	}
	p := waitNoteUsePacket(t, ctx, c, "typed held inventory", func(p conformance.Packet) bool {
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(p.Data)
	got, txErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if txErr != nil || tagErr != nil || r.Len() != 0 || got != tx || !ok || root["SelectedItemSlot"] != int32(0) {
		t.Fatalf("malformed owner Tag Query %d: reply=%d type=%T rest=%d errors=%v/%v", tx, got, value, r.Len(), txErr, tagErr)
	}
	equipment, _ := root["equipment"].(map[string]any)
	off, _ := equipment["offhand"].(map[string]any)
	var main map[string]any
	if inv, ok := root["Inventory"].(nbt.List); ok {
		for _, e := range inv.Items {
			if stack, ok := e.(map[string]any); ok && stack["Slot"] == int8(0) {
				main = stack
				break
			}
		}
	}
	out := [2]noteUseStack{}
	for i, stack := range []map[string]any{main, off} {
		if stack == nil {
			continue
		}
		item, itemOK := stack["id"].(string)
		count, countOK := stack["count"].(int32)
		if !countOK && stack["count"] == nil {
			count, countOK = 1, true
		}
		if !itemOK || !countOK || count < 1 {
			t.Fatalf("malformed held stack in hand %d: %#v", i, stack)
		}
		out[i] = noteUseStack{item, count}
	}
	return out
}

func appendNoteUseUpdate(t *testing.T, updates []world.Block, p conformance.Packet, pos [3]int32) []world.Block {
	t.Helper()
	switch p.ID {
	case server.IDPlayBlockUpdateCB:
		r := protocol.NewPacketReader(p.Data)
		x, y, z, posErr := r.Position()
		state, stateErr := r.VarInt()
		if posErr != nil || stateErr != nil || r.Remaining() != 0 {
			t.Fatalf("malformed Block Update payload %x: %v/%v", p.Data, posErr, stateErr)
		}
		if [3]int32{x, y, z} == pos {
			updates = append(updates, world.Block(state))
		}
	case server.LatestVersion().IDs.PlaySectionBlocksUpdate:
		for _, change := range decodeSectionBlocksUpdate(t, p.Data) {
			if change.pos == pos {
				updates = append(updates, world.Block(change.state))
			}
		}
	}
	return updates
}
