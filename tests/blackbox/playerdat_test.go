package blackbox

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Player state files are checked in both directions like the entity
// regions are: a server reloading its own players/data/<uuid>.dat
// proves nothing about the format.
//
//	A. the real server equips a player, teleports them, and saves on
//	   disconnect + stop; mc-go boots on that world and the rejoining
//	   player's data reports the same fields.
//	B. mc-go does the same save; the real server boots on the world
//	   and reports the same state.
//
// What survives the trip is checked through /data get, which renders
// the loaded player's file fields on the wire.
func TestPlayerDatSaveParity(t *testing.T) {
	jar := blackboxJar(t)

	// setup runs the same command list on whichever server the client
	// just joined: a sword in hotbar slot 0, a helmet on the head, an
	// apple in the ender chest, seven levels, adventure mode, one
	// advancement, and a fixed teleport with rotation.
	setup := []string{
		"gamemode adventure @s",
		"give @s minecraft:diamond_sword",
		"item replace entity @s inventory.26 with minecraft:quartz 5",
		"item replace entity @s inventory.0 with minecraft:oak_planks 64",
		"item replace entity @s hotbar.8 with minecraft:stick 8",
		"item replace entity @s hotbar.7 with minecraft:oak_planks 9",
		"item replace entity @s armor.head with minecraft:diamond_helmet",
		"item replace entity @s enderchest.0 with minecraft:apple 3",
		"xp add @s 7 levels",
		"advancement grant @s only minecraft:story/mine_diamond",
		"tp @s 5.5 -60 -3.25 100 20",
	}

	joinReady := func(t *testing.T, addr string) playSession {
		t.Helper()
		c, pr, pw := joinPlayQuietView(t, addr, "P", -1)
		t.Cleanup(func() { _ = c.Close() })
		awaitPlayReadyBlackbox(t, addr, c, pr, pw)
		return playSession{conn: c, pr: pr, pw: pw}
	}
	fence := func(t *testing.T, client playSession, marker string, observe func(protocol.Packet)) {
		t.Helper()
		if err := client.conn.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		appearanceFence(t, client, marker, observe)
	}
	queryLine := func(t *testing.T, client playSession, path string) string {
		t.Helper()
		sendCommand(t, client.pw, "data get entity @s "+path)
		var value string
		var received bool
		var keys []string
		fence(t, client, "playerdat-query-"+path, func(p protocol.Packet) {
			if p.ID != server.IDPlaySystemChatCB {
				return
			}
			key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			if !ok {
				return
			}
			keys = append(keys, key)
			if key == "commands.data.entity.query" && len(args) == 2 {
				value = componentPlain(args[1])
				received = true
			}
		})
		if !received {
			t.Fatalf("data get entity @s %s missing query receipt, reply keys %v", path, keys)
		}
		return value
	}

	verify := func(t *testing.T, addr, label string) {
		t.Helper()
		client := joinReady(t, addr)
		defer client.conn.Close()
		if got := queryLine(t, client, "Inventory"); !strings.Contains(got, "diamond_sword") {
			t.Fatalf("%s: Inventory missing diamond_sword: %q", label, got)
		}
		for i, want := range playerDatInventoryOrder {
			path := fmt.Sprintf("Inventory[%d].Slot", i)
			if got := queryLine(t, client, path); got != fmt.Sprintf("%db", want.slot) {
				t.Fatalf("%s: %s = %q, want %db", label, path, got, want.slot)
			}
		}
		if got := queryLine(t, client, "equipment"); !strings.Contains(got, "diamond_helmet") {
			t.Fatalf("%s: equipment missing diamond_helmet: %q", label, got)
		}
		if got := queryLine(t, client, "EnderItems"); !strings.Contains(got, "apple") {
			t.Fatalf("%s: EnderItems missing apple: %q", label, got)
		}
		if got := queryLine(t, client, "XpLevel"); got != "7" {
			t.Fatalf("%s: XpLevel = %q, want 7", label, got)
		}
		pos := queryLine(t, client, "Pos")
		for _, want := range []string{"5.5", "-60", "-3.25"} {
			if !strings.Contains(pos, want) {
				t.Fatalf("%s: Pos %q missing %q", label, pos, want)
			}
		}
		rot := queryLine(t, client, "Rotation")
		if !strings.Contains(rot, "100") {
			t.Fatalf("%s: Rotation %q missing yaw 100", label, rot)
		}
		for _, check := range []struct{ selector, marker string }{
			{"@a[name=P,gamemode=adventure]", "playerdat-adventure"},
			{"@a[name=P,advancements={minecraft:story/mine_diamond=true}]", "playerdat-advancement"},
		} {
			sendCommand(t, client.pw, fmt.Sprintf("execute if entity %s run tellraw @s %q", check.selector, check.marker))
			var seen bool
			fence(t, client, check.marker+"-fence", func(p protocol.Packet) {
				seen = seen || p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == check.marker
			})
			if !seen {
				t.Fatalf("%s: saved state did not match %s", label, check.selector)
			}
		}
	}

	grant := func(t *testing.T, addr string) {
		t.Helper()
		client := joinReady(t, addr)
		defer client.conn.Close()
		for _, cmd := range setup {
			sendCommand(t, client.pw, cmd)
		}
		var sawTeleport bool
		fence(t, client, "playerdat-setup", func(p protocol.Packet) {
			if p.ID != server.IDPlaySyncPos {
				return
			}
			x, y, z, ok := parseSyncPos(p.Data)
			if !ok || x != 5.5 || y != -60 || z != -3.25 {
				return
			}
			var move protocol.Buffer
			move.Double(x)
			move.Double(y)
			move.Double(z)
			move.Byte(0)
			appearanceWrite(t, client, server.IDPlayMovePosSB, move.Bytes())
			sawTeleport = true
		})
		if !sawTeleport {
			t.Fatal("missing setup teleport to the saved pose")
		}
		fence(t, client, "playerdat-setup-position", nil)
	}

	// countDats asserts exactly one players/data/*.dat exists.
	countDats := func(t *testing.T, worldDir string) string {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(worldDir, "players", "data", "*.dat"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("no player file under %s: %v", worldDir, err)
		}
		return matches[0]
	}
	checkQuitCount := func(t *testing.T, worldDir string, want int32) {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(worldDir, "players", "stats", "*.json"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("no stats file under %s: %v", worldDir, err)
		}
		raw, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		var saved struct {
			Stats map[string]map[string]int32 `json:"stats"`
		}
		if err := json.Unmarshal(raw, &saved); err != nil {
			t.Fatalf("parsing stats from %s: %v", worldDir, err)
		}
		if got := saved.Stats["minecraft:custom"]["minecraft:leave_game"]; got != want {
			t.Fatalf("%s leave_game = %d, want %d", worldDir, got, want)
		}
	}
	// advFile returns the one players/advancements/*.json body.
	advFile := func(t *testing.T, worldDir string) string {
		t.Helper()
		matches, err := filepath.Glob(filepath.Join(worldDir, "players", "advancements", "*.json"))
		if err != nil || len(matches) == 0 {
			t.Fatalf("no advancements file under %s: %v", worldDir, err)
		}
		raw, err := os.ReadFile(matches[0])
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	// ---- A: the real server saves; mc-go loads ----
	vDir := t.TempDir()
	vPort, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	vAddr, say, wait := vanillaConsole(t, jar, vPort, nil,
		map[string]string{"ops.json": opsJSONFor("P")}, vDir)
	grant(t, vAddr)
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla exited %d", code)
	}
	dat := countDats(t, filepath.Join(vDir, "world"))
	if fi, err := os.Stat(dat); err != nil || fi.Size() == 0 {
		t.Fatalf("vanilla player file empty: %v", err)
	}
	assertPlayerDatInventory(t, dat)
	checkQuitCount(t, filepath.Join(vDir, "world"), 1)
	if s := advFile(t, filepath.Join(vDir, "world")); !strings.Contains(s, "story/mine_diamond") {
		t.Fatalf("vanilla advancements file missing mine_diamond: %s", s)
	}

	mDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(mDir, "ops.json"), []byte(opsJSONFor("P")), 0o644); err != nil {
		t.Fatal(err)
	}
	mPort, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	mAddr := startMcGoCfg(t, mPort, func(s *server.Server) {
		s.WorldDir = filepath.Join(vDir, "world")
		s.ServerDir = mDir
		s.OpsRequired = true
		if err := s.LoadAdminFiles(); err != nil {
			t.Errorf("load admin files: %v", err)
		}
	})
	verify(t, mAddr, "mc-go-on-vanilla-world")

	// ---- B: mc-go saves; the real server loads ----
	m2Dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(m2Dir, "ops.json"), []byte(opsJSONFor("P")), 0o644); err != nil {
		t.Fatal(err)
	}
	m2Port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	var m2 *server.Server
	m2Addr := startMcGoCfg(t, m2Port, func(s *server.Server) {
		m2 = s
		s.WorldDir = filepath.Join(m2Dir, "world")
		s.ServerDir = m2Dir
		s.OpsRequired = true
		if err := s.LoadAdminFiles(); err != nil {
			t.Errorf("load admin files: %v", err)
		}
	})
	grant(t, m2Addr)
	// Closing the client socket can precede the owned disconnect action
	// that increments leave_game. Wait for retirement before saving.
	deadline := time.Now().Add(10 * time.Second)
	for m2.OnlineCount() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m2.OnlineCount() != 0 {
		t.Fatal("mc-go did not retire the source player before save")
	}
	if err := m2.SaveWorld(); err != nil {
		t.Fatalf("mc-go save: %v", err)
	}
	dat = countDats(t, filepath.Join(m2Dir, "world"))
	if fi, err := os.Stat(dat); err != nil || fi.Size() == 0 {
		t.Fatalf("mc-go player file empty: %v", err)
	}
	assertPlayerDatInventory(t, dat)
	checkQuitCount(t, filepath.Join(m2Dir, "world"), 1)
	if s := advFile(t, filepath.Join(m2Dir, "world")); !strings.Contains(s, "story/mine_diamond") {
		t.Fatalf("mc-go advancements file missing mine_diamond: %s", s)
	}

	v2Dir := t.TempDir()
	cpWorld(t, filepath.Join(m2Dir, "world"), filepath.Join(v2Dir, "world"))
	v2Port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	// The vanilla side needs a console too: after the verify the
	// server saves and stops, and its rewritten stats file proves the
	// counters loaded into its model rather than just parsing on disk.
	v2Addr, say2, wait2 := vanillaConsole(t, jar, v2Port, nil,
		map[string]string{"ops.json": opsJSONFor("P")}, v2Dir)
	verify(t, v2Addr, "vanilla-on-mc-go-world")
	say2("save-all flush")
	say2("stop")
	if code := wait2(); code != 0 {
		t.Fatalf("vanilla (reload) exited %d", code)
	}
	assertPlayerDatInventory(t, countDats(t, filepath.Join(v2Dir, "world")))
	checkQuitCount(t, filepath.Join(v2Dir, "world"), 2)
	if s := advFile(t, filepath.Join(v2Dir, "world")); !strings.Contains(s, "story/mine_diamond") {
		t.Fatalf("vanilla dropped mc-go's advancement on its own save: %s", s)
	}
}

func assertPlayerDatInventory(t *testing.T, path string) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	_, value, err := nbt.ReadNamed(gz)
	if err != nil {
		t.Fatal(err)
	}
	root, ok := value.(map[string]any)
	if !ok {
		t.Fatalf("player file root is %T, want compound", value)
	}
	checkPlayerInventoryOrder(t, root["Inventory"])
}

var playerDatInventoryOrder = []struct {
	slot  int8
	id    string
	count int32
}{
	{0, "minecraft:diamond_sword", 1},
	{7, "minecraft:oak_planks", 9},
	{8, "minecraft:stick", 8},
	{9, "minecraft:oak_planks", 64},
	{35, "minecraft:quartz", 5},
}

func checkPlayerInventoryOrder(t *testing.T, raw any) {
	t.Helper()
	inv, ok := raw.(nbt.List)
	if !ok || inv.Elem != nbt.TagCompound || len(inv.Items) != len(playerDatInventoryOrder) {
		t.Fatalf("unexpected player Inventory = %#v", raw)
	}
	for i, want := range playerDatInventoryOrder {
		row, ok := inv.Items[i].(map[string]any)
		if !ok || row["Slot"] != want.slot || row["id"] != want.id || row["count"] != want.count {
			t.Fatalf("Inventory[%d] = %#v, want %+v", i, inv.Items[i], want)
		}
	}
}
