//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestAdvancementAutomaticAndStartupOverrideParity(t *testing.T) {
	const name = "AdvAutoPin"
	bodies := map[string]string{
		"pack.mcmeta":                                                        `{"pack":{"description":"automatic advancement controls","min_format":107,"max_format":107}}`,
		"data/autopin/advancement/ticking.json":                              `{"criteria":{"clock":{"trigger":"minecraft:tick"}},"rewards":{"experience":5}}`,
		"data/minecraft/advancement/recipes/root.json":                       `{"criteria":{"root_manual":{"trigger":"minecraft:impossible"}},"rewards":{"experience":2}}`,
		"data/autopin/advancement/empty.json":                                `{"criteria":{},"rewards":{"experience":100}}`,
		"data/minecraft/advancement/recipes/decorations/crafting_table.json": `{"parent":"minecraft:recipes/root","criteria":{"manual":{"trigger":"minecraft:impossible"}},"rewards":{"experience":7}}`,
	}
	directory := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(name)}
	for path, body := range bodies {
		rel := "datapacks/autopin/" + path
		files["world/"+rel] = body
		local := filepath.Join(directory, rel)
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = directory })
	defer tg.cleanup()
	for _, leg := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(leg.name, func(t *testing.T) { checkAutomaticAdvancements(t, leg.addr, name) })
	}
}

func checkAutomaticAdvancements(t *testing.T, addr, name string) {
	t.Helper()
	const (
		frameObjective = "auto_frames"
		crafting       = "minecraft:recipes/decorations/crafting_table"
		recipeRoot     = "minecraft:recipes/root"
	)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	client := compactSaveOpen(t, ctx, addr, 776, name)
	defer client.Close()
	progress := &advFlush{defs: map[string][]byte{}, prog: map[string]map[string]bool{}, removed: map[string]bool{}}
	overrides := map[string]bool{crafting: true, recipeRoot: true}
	var resets int
	var frame int32
	observe := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayUpdateAdvance:
			reset, err := protocol.NewPacketReader(p.Data).Bool()
			if err != nil {
				t.Fatal(err)
			}
			if reset {
				resets++
			}
			decodePackRewardAdvancementWithOverrides(t, p.Data, progress, overrides)
		case server.IDPlayUpdateScore:
			r := protocol.NewPacketReader(p.Data)
			holder, holderErr := r.String()
			objective, objectiveErr := r.String()
			score, scoreErr := r.VarInt()
			if holderErr != nil || objectiveErr != nil || scoreErr != nil {
				t.Fatalf("malformed Update Score packet %x", p.Data)
			}
			if holder == name && objective == frameObjective {
				frame = score
			}
		}
	}
	for _, p := range client.InitialPackets() {
		observe(p)
	}
	wait := func(reason string, match func(conformance.Packet) bool) {
		t.Helper()
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		if _, err := client.WaitPacket(deadline, func(p conformance.Packet) bool {
			observe(p)
			return match(p)
		}); err != nil {
			t.Fatalf("%s at player frame %d: %v", reason, frame, err)
		}
	}
	serial := 0
	command := func(text string) []conformance.Packet {
		t.Helper()
		if err := client.Command(text); err != nil {
			t.Fatal(err)
		}
		serial++
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		var replies []conformance.Packet
		if err := compactSaveFence(deadline, client, fmt.Sprintf("automatic-advancement-%d", serial), func(p conformance.Packet) {
			observe(p)
			if p.ID == server.IDPlaySystemChatCB {
				replies = append(replies, p)
			}
		}); err != nil {
			t.Fatalf("%q command receipt: %v", text, err)
		}
		return replies
	}
	nextPlayerFrame := func(reason string) {
		t.Helper()
		before := frame
		wait(reason, func(conformance.Packet) bool { return frame > before })
	}
	tx := int32(0)
	checkXP := func(reason string, want int32) {
		t.Helper()
		tx++
		var query protocol.Buffer
		query.VarInt(tx)
		query.VarInt(client.EntityID)
		if err := client.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
			t.Fatal(err)
		}
		wait(reason+" XpTotal query", func(p conformance.Packet) bool {
			if p.ID != server.IDPlayTagQueryCB {
				return false
			}
			r := bytes.NewReader(p.Data)
			gotTx, err := protocol.ReadVarInt(r)
			if err != nil || gotTx != tx {
				t.Fatalf("%s Tag Query transaction = %d, want %d: %v", reason, gotTx, tx, err)
			}
			raw, err := nbt.ReadUnnamed(r)
			tag, _ := raw.(map[string]any)
			if err != nil || r.Len() != 0 {
				t.Fatalf("%s malformed XpTotal query result: %v (%d bytes remain)", reason, err, r.Len())
			}
			if xp, ok := tag["XpTotal"].(int32); !ok || xp != want {
				t.Errorf("%s XpTotal = %v (%T), want TAG_Int %d", reason, tag["XpTotal"], tag["XpTotal"], want)
			}
			return true
		})
	}

	movingBorderReply(t, command("scoreboard objectives add "+frameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, command("scoreboard objectives setdisplay sidebar "+frameObjective), "commands.scoreboard.objectives.display.set")
	nextPlayerFrame("admitted player tick before startup assertions")
	const clockMarker = "automatic-clock-earned"
	clockEarned := false
	for _, reply := range command(`execute if entity @s[advancements={autopin:ticking={clock=true}}] run tellraw @s "` + clockMarker + `"`) {
		clockEarned = clockEarned || compactSaveLiteralToken(reply, clockMarker)
	}
	if !clockEarned {
		t.Errorf("startup player frame %d did not award autopin:ticking.clock", frame)
	}
	checkXP("startup before freeze", 5)
	if resets != 1 {
		t.Errorf("startup advancement reset packets = %d, want 1", resets)
	}

	movingBorderReply(t, command("tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, command("scoreboard objectives add auto_recipe dummy"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, command("scoreboard players set @s auto_recipe 99"), "commands.scoreboard.players.set.success.single")
	command("execute store result score @s auto_recipe run recipe give @s minecraft:crafting_table")
	args := movingBorderReply(t, command("scoreboard players get @s auto_recipe"), "commands.scoreboard.players.get.success")
	if len(args) != 3 {
		t.Fatalf("startup recipe result arguments = %#v", args)
	}
	result, _ := args[1].(map[string]any)
	if count, ok := result[""].(int32); len(result) != 1 || !ok || count != 1 {
		t.Errorf("startup crafting_table recipe grant result = %#v, want TAG_Int 1", args[1])
	}
	checkXP("startup after freeze and recipe grant", 5)

	mustSeeProgress := func(id, criterion string) {
		t.Helper()
		if !progress.prog[id][criterion] {
			wait("progress for "+id+"."+criterion, func(conformance.Packet) bool {
				return progress.prog[id][criterion]
			})
		}
	}
	for _, control := range []struct {
		command        string
		xp             int32
		adv, criterion string
		nextFrame      bool
	}{
		{"advancement grant @s only " + crafting, 12, crafting, "manual", false},
		{"advancement grant @s only " + crafting, 12, "", "", false},
		{"advancement revoke @s only autopin:ticking", 17, "", "", true},
		{"advancement grant @s only autopin:empty", 17, "", "", false},
		{"advancement grant @s only autopin:ticking", 17, "", "", false},
		{"advancement grant @s only " + recipeRoot, 19, recipeRoot, "root_manual", false},
		{"advancement grant @s only " + recipeRoot, 19, "", "", false},
	} {
		command(control.command)
		if control.nextFrame {
			nextPlayerFrame("automatic reacquisition after revoke")
		}
		if control.adv != "" {
			mustSeeProgress(control.adv, control.criterion)
		}
		checkXP(control.command, control.xp)
	}
	if _, exists := progress.prog[crafting]["unlock_right_away"]; exists {
		t.Error("overridden crafting_table advancement leaked captured unlock_right_away progress")
	}
	if _, exists := progress.prog[recipeRoot]["impossible"]; exists {
		t.Error("overridden recipe root leaked captured impossible progress")
	}
	if resets != 1 {
		t.Errorf("total advancement reset packets = %d, want 1", resets)
	}
}
