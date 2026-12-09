//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedSavedFolderPackSelectionParity(t *testing.T) {
	const profile = "PackOrder"
	const metadata = `{"pack":{"description":"saved pack selection","min_format":107,"max_format":107}}`
	files := map[string]string{"ops.json": opsJSONFor(profile)}
	addPack := func(name string, resources map[string]string) {
		root := "world/datapacks/" + name + "/"
		files[root+"pack.mcmeta"] = metadata
		for path, body := range resources {
			files[root+"data/packsel/"+path] = body
		}
	}
	addPack("z_base", map[string]string{
		"function/writer.mcfunction": "scoreboard players set writer pack_order 9\n",
		"function/base.mcfunction":   "scoreboard players set base pack_order 1\n",
		"tags/function/run.json":     `{"values":["packsel:base"]}`,
	})
	addPack("a_override", map[string]string{
		"function/writer.mcfunction":   "scoreboard players set writer pack_order 7\n",
		"function/override.mcfunction": "scoreboard players set override pack_order 1\n",
		"tags/function/run.json":       `{"replace":true,"values":["packsel:override"]}`,
	})
	files["world/datapacks/a_override/pack.mcmeta"] = `{"pack":{"description":{"text":"priority override","color":"gold"},"min_format":107,"max_format":107}}`
	addPack("m_new", map[string]string{
		"function/new.mcfunction": "scoreboard players set new pack_order 1\n",
	})
	addPack("disabled", map[string]string{
		"function/disabled.mcfunction": "scoreboard players set disabled pack_order 1\n",
		"tags/function/run.json":       `{"values":["packsel:disabled"]}`,
	})
	jar := blackboxJar(t)
	type packListReply struct {
		chat []string
		rcon string
	}
	wantLists := map[string]packListReply{}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Generator: "flat",
				Seed: 1, Spawn: [3]int{8, -60, 8}}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(worldDir, "level.dat")
			root, config := readSavedPackSelectionFixture(t, path)
			config["Enabled"] = nbt.List{Elem: nbt.TagString, Items: []any{"vanilla", "file/z_base", "file/missing", "file/a_override"}}
			disabled := config["Disabled"].(nbt.List)
			disabled.Items = append(disabled.Items, "file/disabled")
			config["Disabled"] = disabled
			var compressed bytes.Buffer
			writer := gzip.NewWriter(&compressed)
			if err := nbt.WriteNamed(writer, "", root); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, compressed.Bytes(), 0644); err != nil {
				t.Fatal(err)
			}
			props := dedicatedConsoleProperties(rconPort, false)
			props["command-spam-threshold-seconds"] = "0"
			writeVanillaServerDir(t, dir, port, props, files)
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsoleExisting(t, jar, port, dir)
			} else {
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			peer := openChatTestPeer(t, addr, profile)
			for _, command := range []string{
				"scoreboard objectives add pack_order dummy",
				"scoreboard players set base pack_order 0",
				"scoreboard players set disabled pack_order 0",
				"function packsel:writer", "function #packsel:run", "function packsel:new", "function packsel:disabled",
			} {
				capturePlayCommand(t, peer, command)
			}
			for _, clause := range []string{"writer 7", "base 0", "disabled 0", "override 1", "new 1"} {
				name, want, _ := strings.Cut(clause, " ")
				command := "execute if score " + name + " pack_order matches " + want
				var reply string
				for _, packet := range capturePlayCommand(t, peer, command) {
					if packet.ID == server.IDPlaySystemChatCB {
						reply = chatKey(packet.Data)
					}
				}
				if reply != "commands.execute.conditional.pass" {
					t.Errorf("%s reply = %q", command, reply)
				}
			}
			control := dedicatedConsoleRCON(t, rconPort)
			late := filepath.Join(worldDir, "datapacks", "late")
			if err := os.Mkdir(late, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(late, "pack.mcmeta"), []byte(metadata), 0644); err != nil {
				t.Fatal(err)
			}
			const enabledText = "There are 4 data pack(s) enabled: [vanilla (built-in)], [file/z_base (world)], [file/a_override (world)], [file/m_new (world)]"
			const availableText = "There are 2 data pack(s) available: [file/disabled (world)], [file/late (world)]"
			for i, tc := range []struct {
				command, expected string
				lines, count      int
			}{
				{"datapack list", enabledText + availableText, 2, 6},
				{"datapack list enabled", enabledText, 1, 4},
				{"datapack list available", availableText, 1, 2},
			} {
				var got packListReply
				store := "execute store result score listed pack_order run " + tc.command
				for _, packet := range capturePlayCommand(t, peer, store) {
					if tree, ok := componentTree(fmt.Sprintf("%#x:%s", packet.ID, packet.Data), true); ok {
						got.chat = append(got.chat, tree)
					}
				}
				request := int32(90 + i)
				rconSend(t, control, request, 2, tc.command)
				id, typ, gotText := rconPkt(t, control)
				if id != request || typ != 0 {
					t.Fatalf("RCON %q reply ID/type = %d/%d", tc.command, id, typ)
				}
				got.rcon = gotText
				t.Logf("%s Play %v RCON %q", tc.command, got.chat, got.rcon)
				if len(got.chat) != tc.lines || got.rcon != tc.expected {
					t.Errorf("%s want %d Play lines and RCON %q", tc.command, tc.lines, tc.expected)
				}
				if target == "vanilla" {
					wantLists[tc.command] = got
				} else if want := wantLists[tc.command]; !slices.Equal(got.chat, want.chat) || got.rcon != want.rcon {
					t.Errorf("%s differs from vanilla Play %v RCON %q", tc.command, want.chat, want.rcon)
				}
				checkRCONIPv4Reply(t, control, request, "execute if score listed pack_order matches "+strconv.Itoa(tc.count), "Test passed")
			}
			checkRCONIPv4Reply(t, control, 81, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
			_, saved := readSavedPackSelectionFixture(t, path)
			enabled := saved["Enabled"].(nbt.List).Items
			gotDisabled := saved["Disabled"].(nbt.List).Items
			t.Logf("saved Enabled=%v Disabled=%v", enabled, gotDisabled)
			if !slices.Equal(enabled, []any{"vanilla", "file/z_base", "file/a_override", "file/m_new"}) {
				t.Errorf("unexpected saved Enabled: %v", enabled)
			}
			if !slices.Equal(gotDisabled, []any{"file/disabled", "minecart_improvements", "redstone_experiments", "trade_rebalance"}) {
				t.Errorf("unexpected saved Disabled: %v", gotDisabled)
			}
		})
	}
}

func readSavedPackSelectionFixture(t *testing.T, path string) (any, map[string]any) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	root, err := readGzipNBTBlackbox(file)
	if err != nil {
		t.Fatal(err)
	}
	data := root.(map[string]any)["Data"].(map[string]any)
	return root, data["DataPacks"].(map[string]any)
}
