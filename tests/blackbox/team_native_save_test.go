//go:build blackbox

package blackbox

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestTeamNativeSaveParity(t *testing.T) {
	const player = "TeamNative"
	worldDir := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(player)}
	targets := requireBlackboxFiles(t, props, ops, func(s *server.Server) {
		s.WorldDir = worldDir
		s.SetOpLevel(player, 4)
	})
	defer targets.cleanup()

	toGo, toVanilla := filepath.Join(t.TempDir(), "world"), t.TempDir()
	for _, target := range []struct{ name, addr, world string }{
		{"vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world")},
		{"mc-go", targets.mcgo, worldDir},
	} {
		t.Run(target.name, func(t *testing.T) {
			peer := openChatTestPeer(t, target.addr, player)
			d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
			for _, step := range []struct{ command, receipt string }{
				{`team add Explorers "Field Team"`, "commands.team.add.success"},
				{`team modify Explorers prefix "[Exp] "`, "commands.team.option.prefix.success"},
				{`team modify Explorers suffix " *"`, "commands.team.option.suffix.success"},
				{"team modify Explorers color gold", "commands.team.option.color.success"},
				{"team modify Explorers friendlyFire false", "commands.team.option.friendlyfire.disabled"},
				{"team modify Explorers seeFriendlyInvisibles false", "commands.team.option.seeFriendlyInvisibles.disabled"},
				{"team modify Explorers collisionRule pushOtherTeams", "commands.team.option.collisionRule.success"},
				{"team modify Explorers nametagVisibility hideForOwnTeam", "commands.team.option.nametagVisibility.success"},
				{"team modify Explorers deathMessageVisibility never", "commands.team.option.deathMessageVisibility.success"},
				{"team join Explorers @s", "commands.team.join.success.single"},
				{"team join Explorers OfflineMate", "commands.team.join.success.single"},
				{"save-all flush", "commands.save.success"},
			} {
				movingBorderReply(t, d.command(step.command), step.receipt)
			}
			checkTeamSave(t, target.world, false, false)
			if target.name == "vanilla" {
				movingBorderReply(t, d.command(`team modify Explorers prefix {text:"[Exp] ",bold:true}`), "commands.team.option.prefix.success")
				movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
				checkTeamSave(t, target.world, true, false)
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
		checkColdTeam(t, addr, toGo, player, true)
	})
	t.Run("go-to-vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port")
		}
		addr, stop := startVanillaInDir(t, blackboxJar(t), port, props, ops, toVanilla)
		defer stop()
		checkColdTeam(t, addr, filepath.Join(toVanilla, "world"), player, false)
	})
}

func checkTeamSave(t *testing.T, world string, styled, edited bool) {
	t.Helper()
	members := []any{"OfflineMate", "TeamNative"}
	if edited {
		members = []any{"TeamNative"}
	}
	row := map[string]any{
		"Name": "Explorers", "DisplayName": "Field Team", "TeamColor": "gold",
		"AllowFriendlyFire": int8(0), "SeeFriendlyInvisibles": int8(0),
		"CollisionRule": "pushOtherTeams", "NameTagVisibility": "hideForOwnTeam", "DeathMessageVisibility": "never",
		"MemberNamePrefix": fixtureTeamPrefix(styled), "MemberNameSuffix": " *",
		"Players": nbt.List{Elem: nbt.TagString, Items: members},
	}
	if edited {
		delete(row, "TeamColor")
	}
	want := map[string]any{"Teams": nbt.List{Elem: nbt.TagCompound, Items: []any{row}}}
	if got := readScoreboardSave(t, world); !reflect.DeepEqual(got, want) {
		t.Errorf("team save = %#v, want %#v", got, want)
	}
}

func fixtureTeamPrefix(styled bool) any {
	if styled {
		return map[string]any{"text": "[Exp] ", "bold": int8(1)}
	}
	return "[Exp] "
}

func checkColdTeam(t *testing.T, addr, world, player string, styled bool) {
	t.Helper()
	peer := openChatTestPeer(t, addr, player)
	var body protocol.Buffer
	body.String("Explorers")
	body.Byte(0)
	for _, component := range []any{"Field Team", fixtureTeamPrefix(styled), " *"} {
		var raw bytes.Buffer
		if err := nbt.WriteUnnamed(&raw, component); err != nil {
			t.Fatal(err)
		}
		body.Raw(raw.Bytes())
	}
	body.VarInt(3) // Hide nametags from own team.
	body.VarInt(2) // Push other teams.
	body.Bool(true)
	body.VarInt(6) // Gold.
	body.Byte(0)   // Friendly-fire and invisible teammate flags clear.
	body.VarInt(2)
	body.String("OfflineMate")
	body.String(player)
	var seen int
	for _, p := range peer.InitialPackets() {
		if p.ID != 0x6d { // Protocol 776 Set Player Team.
			continue
		}
		seen++
		if !bytes.Equal(p.Data, body.Bytes()) {
			t.Fatalf("opening team = %x, want %x", p.Data, body.Bytes())
		}
	}
	if seen != 1 {
		t.Fatalf("received %d opening team packets, want one", seen)
	}
	d := movingBorderDriver{t: t, ctx: t.Context(), client: peer}
	movingBorderReply(t, d.command("team list Explorers"), "commands.team.list.members.success")
	movingBorderReply(t, d.command("team leave OfflineMate"), "commands.team.leave.success.single")
	movingBorderReply(t, d.command("team modify Explorers color reset"), "commands.team.option.color.clear.success")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	checkTeamSave(t, world, styled, true)
	movingBorderReply(t, d.command("team remove Explorers"), "commands.team.remove.success")
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	if data := readScoreboardSave(t, world); len(data) != 0 {
		t.Errorf("scoreboard after deleting its last team = %#v", data)
	}
}
