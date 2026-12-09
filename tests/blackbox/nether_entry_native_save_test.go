//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestNetherEntryNativeSaveParity(t *testing.T) {
	const actor = "NetherEntry"
	const overworld, nether, end = "minecraft:overworld", "minecraft:the_nether", "minecraft:the_end"
	jar := blackboxJar(t)
	commandEntry := [3]float64{3.25, -59.5, 2.75}
	portalEntry := [3]float64{4.25, -59.5, 2.75}
	startOfficial := func(t *testing.T, dir string) (string, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, console, wait := vanillaConsole(t, jar, port,
			map[string]string{"view-distance": "2", "simulation-distance": "2", "generate-structures": "false"},
			map[string]string{"ops.json": opsJSONFor(actor)}, dir)
		return addr, func() {
			console("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	checkEntry := func(d *movingBorderDriver, worldDir, dimension string, entry *[3]float64) {
		d.t.Helper()
		condition := "if dimension " + dimension
		if entry == nil {
			condition += " unless data entity @s entered_nether_pos"
		} else {
			condition += fmt.Sprintf(" if data entity @s {entered_nether_pos:[%gd,%gd,%gd]}", entry[0], entry[1], entry[2])
		}
		requireAnchorHandoffState(d, "nether-entry-state", condition)
		movingBorderReply(d.t, d.command("save-all flush"), "commands.save.success")
		root := readPlayerSaveNBT(d.t, worldDir, actor)
		if got := root["Dimension"]; got != dimension {
			d.t.Fatalf("saved Dimension=%#v, want %s", got, dimension)
		}
		value, present := root["entered_nether_pos"]
		if entry == nil {
			if present {
				d.t.Fatalf("saved entered_nether_pos=%#v, want omitted", value)
			}
			return
		}
		want := nbt.List{Elem: nbt.TagDouble, Items: []any{entry[0], entry[1], entry[2]}}
		if !reflect.DeepEqual(value, want) {
			d.t.Fatalf("saved entered_nether_pos=%#v, want %#v", value, want)
		}
	}
	write := func(t *testing.T, addr, worldDir string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, actor)
		defer client.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: client}
		d.command("gamemode creative @s")
		requireAnchorHandoffState(&d, "nether-entry-creative", "if entity @s[gamemode=creative]")
		movingBorderReply(t, d.command("tp @s 3.25 -59.5 2.75"), "commands.teleport.success.location.single")
		checkEntry(&d, worldDir, overworld, nil)
		const commandNether = "execute in minecraft:the_nether run tp @s 6.25 130 5.75"
		hopNetherEntry(t, client, commandNether, nether)
		checkEntry(&d, worldDir, nether, &commandEntry)
		movingBorderReply(t, d.command("tp @s 6.75 130 5.75"), "commands.teleport.success.location.single")
		checkEntry(&d, worldDir, nether, &commandEntry)

		hopNetherEntry(t, client, "execute in minecraft:the_end run tp @s 10.25 130 5.75", end)
		checkEntry(&d, worldDir, end, nil)
		hopNetherEntry(t, client, commandNether, nether)
		checkEntry(&d, worldDir, nether, nil)
		hopNetherEntry(t, client, "execute in minecraft:overworld run tp @s 3.25 -59.5 2.75", overworld)
		movingBorderReply(t, d.command("setblock 4 -60 2 minecraft:nether_portal[axis=x]"), "commands.setblock.success")
		hopNetherEntry(t, client, "tp @s 4.25 -59.5 2.75", nether)
		checkEntry(&d, worldDir, nether, &portalEntry)
	}
	read := func(t *testing.T, addr, worldDir string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		client := compactSaveOpen(t, ctx, addr, server.ProtocolVersion, actor)
		defer client.Close()
		d := movingBorderDriver{t: t, ctx: ctx, client: client}
		checkEntry(&d, worldDir, nether, &portalEntry)
		award := filepath.Join(worldDir, "players", "advancements", server.DashUUID(server.OfflineUUID(actor))+".json")
		checkNetherEntryTravelCriterion(t, award, false)
		hopNetherEntry(t, client, "execute in minecraft:overworld run tp @s 7300.25 100 2.75", overworld)
		checkEntry(&d, worldDir, overworld, nil)
		checkNetherEntryTravelCriterion(t, award, true)
	}

	vanillaDir := t.TempDir()
	vanillaWorld := filepath.Join(vanillaDir, "world")
	if !t.Run("vanilla-write", func(t *testing.T) {
		addr, stop := startOfficial(t, vanillaDir)
		defer stop()
		write(t, addr, vanillaWorld)
	}) {
		return
	}
	t.Run("mc-go-read", func(t *testing.T) {
		worldDir := filepath.Join(t.TempDir(), "world")
		copyVerifiedNormalColdWorld(t, vanillaWorld, worldDir, "vanilla Nether entry to mc-go")
		s, addr, stop := nativeSavePublicServer(t, worldDir)
		defer stop()
		s.SetOpLevel(actor, 4)
		read(t, addr, worldDir)
	})

	goWorld := filepath.Join(t.TempDir(), "world")
	if !t.Run("mc-go-write", func(t *testing.T) {
		s, addr, stop := nativeSavePublicServer(t, goWorld)
		defer stop()
		s.SetOpLevel(actor, 4)
		write(t, addr, goWorld)
	}) {
		return
	}
	t.Run("vanilla-read", func(t *testing.T) {
		dir := t.TempDir()
		worldDir := filepath.Join(dir, "world")
		copyVerifiedNormalColdWorld(t, goWorld, worldDir, "mc-go Nether entry to vanilla")
		addr, stop := startOfficial(t, dir)
		defer stop()
		read(t, addr, worldDir)
	})
}

func hopNetherEntry(t *testing.T, client *conformance.PlayClient, command, dimension string) {
	t.Helper()
	if err := client.Command(command); err != nil {
		t.Fatal(err)
	}
	respawn := mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlayRespawn })
	if got := decodeRespawnBlackbox(t, command, respawn.Data); got.dim != dimension {
		t.Fatalf("%s reached %s, want %s", command, got.dim, dimension)
	}
	mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlaySyncPos })
	mixedSend(t, client, server.IDPlayPlayerLoadedSB, nil)
	mixedWait(t, client, func(p conformance.Packet) bool { return p.ID == server.IDPlayChunkBatchDone })
}

func checkNetherEntryTravelCriterion(t *testing.T, filename string, want bool) {
	t.Helper()
	content, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(content, &values); err != nil {
		t.Fatal(err)
	}
	var progress struct {
		Criteria map[string]string `json:"criteria"`
		Done     bool              `json:"done"`
	}
	if raw := values["minecraft:nether/fast_travel"]; raw != nil {
		if err := json.Unmarshal(raw, &progress); err != nil {
			t.Fatal(err)
		}
	}
	if progress.Done != want || (progress.Criteria["travelled"] != "") != want {
		t.Fatalf("saved Nether travel criterion=%#v, want completion=%t", progress, want)
	}
}
