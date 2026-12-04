//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type coldHeldHead struct {
	x     int32
	sound string
}

func (h coldHeldHead) note() [3]int32  { return [3]int32{h.x, 162, 7} }
func (h coldHeldHead) skull() [3]int32 { return [3]int32{h.x, 163, 7} }

func (h coldHeldHead) tag() map[string]any {
	tag := map[string]any{"components": map[string]any{}}
	if h.sound != "" {
		tag["note_block_sound"] = h.sound
	}
	return tag
}

const coldHeldHeadActor = "ColdHeldHead"
const coldHeldHeadNote = "note_block[instrument=custom_head,note=7,powered=false]"

// TestColdHeldHeadNativeSaveHandoff places a named and a blank head on
// each server, then checks each finished native copy on a cold peer.
func TestColdHeldHeadNativeSaveHandoff(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	goHeads := []coldHeldHead{{5, ""}, {6, "minecraft:block.amethyst_block.chime"}}
	javaHeads := []coldHeldHead{{8, ""}, {9, "minecraft:entity.pig.ambient"}}
	allHeads := slices.Concat(goHeads, javaHeads)

	startGo := func(root string) (*server.Server, *conformance.PlayClient) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		var runtime *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			runtime = s
			s.WorldDir = root
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(coldHeldHeadActor, 4)
		})
		return runtime, compactSaveOpen(t, ctx, addr, 776, coldHeldHeadActor)
	}
	openArena := func(c *conformance.PlayClient) movingBorderDriver {
		t.Helper()
		placeNoteUsePlayer(t, ctx, c, [3]float64{7.5, 162, 9.5})
		return movingBorderDriver{t: t, ctx: ctx, client: c}
	}

	goSource := filepath.Join(t.TempDir(), "world")
	goRuntime, goClient := startGo(goSource)
	setup := movingBorderDriver{t: t, ctx: ctx, client: goClient}
	movingBorderReply(t, setup.command("fill 4 161 5 11 161 12 minecraft:dirt"), "commands.fill.success")
	goDriver := openArena(goClient)
	placeColdHeldHeads(t, &goDriver, goHeads, "GoHeadSneak", 300)
	checkColdHeldHeadLive(t, &goDriver, "Go placement", goHeads, 320)
	if err := goRuntime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkColdHeldHeadSave(t, "Go completed save", goSource, goHeads)
	javaDir := t.TempDir()
	javaWorld := filepath.Join(javaDir, "world")
	copyVerifiedNormalColdWorld(t, goSource, javaWorld, "Go to Java placed heads")
	checkColdHeldHeadSave(t, "Go copy for Java", javaWorld, goHeads)
	_ = goClient.Close()
	goRuntime.Stop()

	port, ok := freePort()
	if !ok {
		t.Fatal("loopback port unavailable")
	}
	addr, say, wait := vanillaConsole(t, jar, port, map[string]string{
		"gamemode": "survival", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(coldHeldHeadActor)}, javaDir)
	javaClient := compactSaveOpen(t, ctx, addr, 776, coldHeldHeadActor)
	javaDriver := openArena(javaClient)
	checkColdHeldHeadLive(t, &javaDriver, "Java read Go placement", goHeads, 340)
	placeColdHeldHeads(t, &javaDriver, javaHeads, "JavaHeadSneak", 400)
	checkColdHeldHeadLive(t, &javaDriver, "Java placement", allHeads, 420)
	movingBorderReply(t, javaDriver.command("save-all flush"), "commands.save.success")
	checkColdHeldHeadSave(t, "Java completed save", javaWorld, allHeads)
	goReturn := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, javaWorld, goReturn, "Java to Go placed heads")
	checkColdHeldHeadSave(t, "Java copy for Go", goReturn, allHeads)
	_ = javaClient.Close()
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(javaDir))
	}

	_, returnClient := startGo(goReturn)
	returnDriver := openArena(returnClient)
	checkColdHeldHeadLive(t, &returnDriver, "Go read Java placement", allHeads, 440)
}

func placeColdHeldHeads(t *testing.T, d *movingBorderDriver, heads []coldHeldHead, sneakObjective string, sequence int32) {
	t.Helper()
	movingBorderReply(t, d.command("scoreboard objectives add "+sneakObjective+" minecraft.custom:minecraft.sneak_time"), "commands.scoreboard.objectives.add.success")
	for i, head := range heads {
		note := head.note()
		skull := head.skull()
		noteUseCondition(t, d, fmt.Sprintf("if block %d %d %d minecraft:air", skull[0], skull[1], skull[2]))
		movingBorderReply(t, d.command(fmt.Sprintf("setblock %d %d %d minecraft:note_block[instrument=harp,note=7,powered=false]", note[0], note[1], note[2])), "commands.setblock.success")
		item := "minecraft:player_head"
		if head.sound != "" {
			item += fmt.Sprintf("[minecraft:note_block_sound=%q]", head.sound)
		}
		movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with "+item+" 2"), "commands.item.entity.set.success.single")
		tx := sequence + 2*int32(i)
		selected, _ := queryHeldNoteHeadHands(t, d.ctx, d.client, tx)
		requireColdHeldHeadItem(t, "installed for placement", selected, 2, head.sound)
		movingBorderReply(t, d.command("scoreboard players set @s "+sneakObjective+" 0"), "commands.scoreboard.players.set.success.single")
		if err := d.client.SendPacket(server.IDPlayPlayerInputSB, []byte{0x20}); err != nil {
			t.Fatal(err)
		}
		waitNoteUseTicks(d)
		noteUseCondition(t, d, "if score @s "+sneakObjective+" matches 1..")

		var receipts []noteHeadReceipt
		observe := func(p conformance.Packet) { receipts = appendNoteHeadReceipt(t, receipts, p, note) }
		sendHeldNoteHeadUse(t, d.ctx, d.client, note, 1, [3]float32{0.5, 1, 0.5}, tx, observe)
		waitNotePlaybackTicks(t, d.ctx, d.client, 4, observe)
		checkHeldNoteHeadPlacement(t, "native save placement", receipts, note, skull)
		if err := d.client.SendPacket(server.IDPlayPlayerInputSB, []byte{0}); err != nil {
			t.Fatal(err)
		}
		selected, _ = queryHeldNoteHeadHands(t, d.ctx, d.client, tx+1)
		requireColdHeldHeadItem(t, "after placement", selected, 1, head.sound)
	}
}

func checkColdHeldHeadLive(t *testing.T, d *movingBorderDriver, phase string, heads []coldHeldHead, transaction int32) {
	t.Helper()
	for i, head := range heads {
		x := head.x
		noteUseCondition(t, d, fmt.Sprintf("if block %d 162 7 minecraft:%s if block %d 163 7 minecraft:player_head", x, coldHeldHeadNote, x))
		got := queryNoteHeadTag(t, d.ctx, d.client, head.skull(), transaction+int32(i))
		if want := head.tag(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s skull %v tag = %#v, want %#v", phase, head.skull(), got, want)
		}
		t.Logf("%s skull at %v = %#v", phase, head.skull(), got)
	}
	selected, _ := queryHeldNoteHeadHands(t, d.ctx, d.client, transaction+int32(len(heads)))
	requireColdHeldHeadItem(t, phase, selected, 1, heads[len(heads)-1].sound)
}

func checkColdHeldHeadSave(t *testing.T, phase, root string, heads []coldHeldHead) {
	t.Helper()
	chunk := readSavedChunk(t, filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region"), 0, 0, -64, 384)
	entities, ok := chunk.raw["block_entities"].(nbt.List)
	if !ok || entities.Elem != nbt.TagCompound || len(entities.Items) != len(heads) {
		t.Fatalf("%s native block_entities = %#v, want %d skull compounds", phase, chunk.raw["block_entities"], len(heads))
	}
	rows := make(map[[3]int32]map[string]any, len(heads))
	for _, value := range entities.Items {
		row, ok := value.(map[string]any)
		x, xOk := row["x"].(int32)
		y, yOk := row["y"].(int32)
		z, zOk := row["z"].(int32)
		pos := [3]int32{x, y, z}
		if !ok || !xOk || !yOk || !zOk || row["id"] != "minecraft:skull" || rows[pos] != nil {
			t.Fatalf("%s invalid or duplicate native skull record %#v", phase, value)
		}
		rows[pos] = row
	}
	index := func(p [3]int32) int32 { return (p[1]+64)*256 + p[2]*16 + p[0] }
	for _, head := range heads {
		pos := head.skull()
		row := rows[pos]
		payload := make(map[string]any, len(row))
		for key, value := range row {
			switch key {
			case "id", "x", "y", "z", "keepPacked":
			default:
				payload[key] = value
			}
		}
		note, skull := chunk.blocks[index(head.note())], chunk.blocks[index(pos)]
		if want := head.tag(); !reflect.DeepEqual(payload, want) || note != coldHeldHeadNote || !strings.HasPrefix(skull, "player_head[") {
			t.Fatalf("%s native skull %v = %#v, want %#v; note=%q skull=%q", phase, pos, payload, want, note, skull)
		}
		t.Logf("%s native skull at %v = %#v", phase, pos, row)
	}
	player := readPlayerSaveNBT(t, root, coldHeldHeadActor)
	items, ok := player["Inventory"].(nbt.List)
	if player["SelectedItemSlot"] != int32(0) || !ok || items.Elem != nbt.TagCompound || len(items.Items) != 1 {
		t.Fatalf("%s native selected slot = %#v, inventory = %#v", phase, player["SelectedItemSlot"], player["Inventory"])
	}
	item, _ := items.Items[0].(map[string]any)
	if item["Slot"] != int8(0) {
		t.Fatalf("%s native held stack slot = %#v", phase, item)
	}
	requireColdHeldHeadItem(t, phase+" native item", item, 1, heads[len(heads)-1].sound)
}

func requireColdHeldHeadItem(t *testing.T, phase string, item map[string]any, count int32, sound string) {
	t.Helper()
	if !heldNoteHeadStackIs(item, "minecraft:player_head", count) || heldNoteHeadStackSound(item) != sound {
		t.Fatalf("%s held head = %#v, want count %d and sound %q", phase, item, count, sound)
	}
}
