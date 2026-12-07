//go:build blackbox

package blackbox

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestScoreboardNativeSaveParity(t *testing.T) {
	const player = "BoardNative"
	worldDir := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(player)}
	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = worldDir
		s.SetOpLevel(player, 4)
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, worldDir},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
			for _, step := range []struct{ command, receipt string }{
				{`scoreboard objectives add Records dummy {text:"Records",color:"gold"}`, "commands.scoreboard.objectives.add.success"},
				{"scoreboard objectives modify Records rendertype hearts", "commands.scoreboard.objectives.modify.rendertype"},
				{"scoreboard objectives modify Records displayautoupdate true", "commands.scoreboard.objectives.modify.displayAutoUpdate.enable"},
				{"scoreboard objectives modify Records numberformat styled {color:\"red\"}", "commands.scoreboard.objectives.modify.objectiveFormat.set"},
				{"scoreboard objectives add Claims trigger", "commands.scoreboard.objectives.add.success"},
				{"scoreboard players set Alpha Records -7", "commands.scoreboard.players.set.success.single"},
				{"scoreboard players set Beta Records 0", "commands.scoreboard.players.set.success.single"},
				{`scoreboard players display name Alpha Records {text:"First",italic:true}`, "commands.scoreboard.players.display.name.set.success.single"},
				{`scoreboard players display numberformat Alpha Records fixed "Points"`, "commands.scoreboard.players.display.numberFormat.set.success.single"},
				{"scoreboard players set Locked Claims 4", "commands.scoreboard.players.set.success.single"},
				{"scoreboard players enable @s Claims", "commands.scoreboard.players.enable.success.single"},
				{"scoreboard objectives setdisplay sidebar Records", "commands.scoreboard.objectives.display.set"},
				{"scoreboard objectives setdisplay list Claims", "commands.scoreboard.objectives.display.set"},
			} {
				movingBorderReply(t, d.command(step.command), step.receipt)
			}
			if target.name == "vanilla" {
				movingBorderReply(t, d.command("team add Orange"), "commands.team.add.success")
				movingBorderReply(t, d.command("team join Orange Alpha"), "commands.team.join.success.single")
			}
			movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
			assertScoreboardSave(t, target.world, target.name == "vanilla", false, false)
			if target.name == "vanilla" {
				cpWorld(t, target.world, toGo)
			} else {
				cpWorld(t, target.world, filepath.Join(toVanilla, "world"))
			}
		})
	}
	if t.Failed() {
		return
	}
	targets.cleanup()

	t.Run("vanilla-to-go", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, toGo)
		defer stop()
		s.SetOpLevel(player, 4)
		reopenScoreboard(t, addr, toGo, player, true)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for official readback")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		reopenScoreboard(t, addr, filepath.Join(toVanilla, "world"), player, false)
	})
}

func reopenScoreboard(t *testing.T, addr, world, player string, carriedTeam bool) {
	t.Helper()
	peer := openChatTestPeer(t, addr, player)
	var opening []string
	for _, p := range peer.InitialPackets() {
		opening = append(opening, fmt.Sprintf("0x%x:%s", p.ID, p.Data))
	}
	got := scoreboardJoinEventsBB(opening)
	want := []string{
		"objective:Claims:0", "objective:Records:0", "display:0:Claims", "display:1:Records",
		"score:Alpha:Records:-7", "score:Beta:Records:0", "score:BoardNative:Claims:0", "score:Locked:Claims:4",
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("cold opening scoreboard = %v, want %v", got, want)
	}
	d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
	movingBorderReply(t, d.command("trigger Claims add 2"), "commands.trigger.add.success")
	movingBorderReply(t, d.command("trigger Claims add 2"), "commands.trigger.failed.unprimed")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	assertScoreboardSave(t, world, carriedTeam, true, false)
	movingBorderReply(t, d.command("scoreboard objectives remove Records"), "commands.scoreboard.objectives.remove.success")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	assertScoreboardSave(t, world, carriedTeam, true, true)
	movingBorderReply(t, d.command("scoreboard objectives remove Claims"), "commands.scoreboard.objectives.remove.success")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	remaining := map[string]any{}
	if carriedTeam {
		remaining["Teams"] = scoreboardFixtureTeams()
	}
	if got := readScoreboardSave(t, world); !reflect.DeepEqual(got, remaining) {
		t.Errorf("scoreboard save after all objectives were removed = %#v, want %#v", got, remaining)
	}
}

func scoreboardFixtureTeams() nbt.List {
	return nbt.List{Elem: nbt.TagCompound, Items: []any{
		map[string]any{"Name": "Orange", "DisplayName": "Orange", "Players": nbt.List{Elem: nbt.TagString, Items: []any{"Alpha"}}},
	}}
}

func readScoreboardSave(t *testing.T, world string) map[string]any {
	t.Helper()
	path := filepath.Join(world, "data", "minecraft", "scoreboard.dat")
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	root, _ := raw.(map[string]any)
	data, _ := root["data"].(map[string]any)
	if root["DataVersion"] != int32(4903) || data == nil {
		t.Fatalf("invalid scoreboard save root: %#v", root)
	}
	return data
}

func assertScoreboardSave(t *testing.T, world string, carriedTeam, usedTrigger, removed bool) {
	t.Helper()
	data := readScoreboardSave(t, world)
	objectives := map[string]any{
		"Claims": map[string]any{"Name": "Claims", "CriteriaName": "trigger", "DisplayName": "Claims"},
	}
	scores := map[string]any{
		"Locked/Claims":      map[string]any{"Name": "Locked", "Objective": "Claims", "Score": int32(4), "Locked": int8(1)},
		"BoardNative/Claims": map[string]any{"Name": "BoardNative", "Objective": "Claims"},
	}
	if usedTrigger {
		scores["BoardNative/Claims"] = map[string]any{"Name": "BoardNative", "Objective": "Claims", "Score": int32(2), "Locked": int8(1)}
	}
	slots := map[string]any{"list": "Claims"}
	if !removed {
		objectives["Records"] = map[string]any{
			"Name": "Records", "DisplayName": map[string]any{"text": "Records", "color": "gold"},
			"RenderType": "hearts", "display_auto_update": int8(1),
			"format": map[string]any{"type": "minecraft:styled", "color": "red"},
		}
		scores["Alpha/Records"] = map[string]any{
			"Name": "Alpha", "Objective": "Records", "Score": int32(-7), "Locked": int8(1),
			"display": map[string]any{"text": "First", "italic": int8(1)},
			"format":  map[string]any{"type": "minecraft:fixed", "value": "Points"},
		}
		scores["Beta/Records"] = map[string]any{"Name": "Beta", "Objective": "Records", "Locked": int8(1)}
		slots["sidebar"] = "Records"
	}
	want := map[string]any{"Objectives": objectives, "PlayerScores": scores, "DisplaySlots": slots}
	if carriedTeam {
		want["Teams"] = scoreboardFixtureTeams()
	}
	// The SavedData row order can follow the scoreboard's hash iteration.
	for _, field := range []string{"Objectives", "PlayerScores"} {
		list, ok := data[field].(nbt.List)
		if !ok || list.Elem != nbt.TagCompound {
			t.Fatalf("%s = %#v, want a compound list", field, data[field])
		}
		rows := map[string]any{}
		for _, item := range list.Items {
			row, _ := item.(map[string]any)
			name, _ := row["Name"].(string)
			if field == "PlayerScores" {
				objective, _ := row["Objective"].(string)
				name += "/" + objective
			}
			if _, duplicate := rows[name]; name == "" || duplicate {
				t.Fatalf("invalid %s key %q", field, name)
			}
			rows[name] = row
		}
		data[field] = rows
	}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("scoreboard save = %#v, want %#v", data, want)
	}
}
