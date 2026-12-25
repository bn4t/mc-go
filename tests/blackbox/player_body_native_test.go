//go:build blackbox

package blackbox

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mc-go/internal/server"
)

// Each reader sees the other server's native player file. Change both
// slots on Go, then clear them independently on the official readback.
func TestPlayerBodyNativeHandoff(t *testing.T) {
	const name = "GearKeeper"
	jar := blackboxJar(t)
	port := func() int {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Fatal("loopback unavailable")
		}
		return p
	}
	java := func(dir string) (string, func()) {
		t.Helper()
		addr, say, wait := vanillaConsole(t, jar, port(), map[string]string{"view-distance": "3", "simulation-distance": "3", "command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(name)}, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("official exit %d %s", code, vanillaLogTailText(dir))
			}
		}
	}
	join := func(addr string) *combatClock {
		t.Helper()
		c := &combatClock{t: t, peer: openChatTestPeer(t, addr, name)}
		c.freezeAt(3, 8.5, -60, 6.5, map[[2]int32]bool{{0, 0}: true})
		return c
	}
	type gear struct {
		body        string
		count, mark int32
	}
	live := func(c *combatClock, want gear) {
		t.Helper()
		for _, slot := range []string{"body", "saddle"} {
			key := want.body
			if slot == "saddle" {
				key = "saddle"
				if want.mark == 0 {
					key = ""
				}
			}
			path := "data get entity @s equipment." + slot
			if key == "" {
				c.command(path, "arguments.nbtpath.nothing_found")
				continue
			}
			got := c.command(path, "commands.data.entity.query")
			if len(got) != 2 {
				t.Fatalf("%s bad query %v", slot, got)
			}
			text := mobKBComponentTextBB(got[1])
			if !strings.Contains(text, fmt.Sprintf("%q", "minecraft:"+key)) {
				t.Fatalf("%s missing %s in %s", slot, key, text)
			}
			if slot == "saddle" && (!strings.Contains(text, "gear_mark") || !strings.Contains(text, fmt.Sprint(want.mark))) {
				t.Fatalf("lost saddle data %s", text)
			}
			if slot == "body" && want.count > 1 {
				args := c.command(path+".count", "commands.data.entity.query")
				if len(args) != 2 || mobKBComponentTextBB(args[1]) != fmt.Sprint(want.count) {
					t.Fatalf("count got %v want %d", args, want.count)
				}
			}
		}
	}
	saved := func(world string, want gear) {
		t.Helper()
		root := readPlayerSaveNBT(t, world, name)
		eq, _ := root["equipment"].(map[string]any)
		body, hasBody := eq["body"].(map[string]any)
		saddle, hasSaddle := eq["saddle"].(map[string]any)
		if hasBody != (want.body != "") || hasSaddle != (want.mark != 0) {
			t.Fatalf("unexpected equipment %#v want %+v", eq, want)
		}
		if hasBody && (body["id"] != "minecraft:"+want.body || body["count"] != want.count) {
			t.Fatalf("bad body %#v want %+v", body, want)
		}
		if hasSaddle {
			components, _ := saddle["components"].(map[string]any)
			data, _ := components["minecraft:custom_data"].(map[string]any)
			if saddle["id"] != "minecraft:saddle" || saddle["count"] != int32(1) || data["gear_mark"] != want.mark {
				t.Fatalf("bad saddle %#v want %+v", saddle, want)
			}
		}
	}
	set := func(c *combatClock, g gear) {
		t.Helper()
		c.command(fmt.Sprintf("item replace entity @s armor.body with %s %d", g.body, g.count), "commands.item.entity.set.success.single")
		c.command(fmt.Sprintf("item replace entity @s saddle with saddle[custom_data={gear_mark:%d}]", g.mark), "commands.item.entity.set.success.single")
		live(c, g)
	}
	first := gear{"red_carpet", 6, 731}
	second := gear{"diamond_nautilus_armor", 1, 947}
	source := t.TempDir()
	addr, finish := java(source)
	writer := join(addr)
	set(writer, first)
	finish()
	_ = writer.peer.Close()
	original := filepath.Join(source, "world")
	saved(original, first)
	world := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, original, world, "player body into Go")
	var runtime *server.Server
	goAddr := startMcGoCfg(t, port(), func(s *server.Server) {
		s.WorldDir = world
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
		runtime = s
	})
	g := join(goAddr)
	live(g, first)
	set(g, second)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	saved(world, second)
	dest := t.TempDir()
	out := filepath.Join(dest, "world")
	copyVerifiedNormalColdWorld(t, world, out, "player body back to vanilla")
	_ = g.peer.Close()
	runtime.Stop()
	saved(world, second)
	addr, finish = java(dest)
	last := join(addr)
	live(last, second)
	last.command("clear @s saddle", "commands.clear.success.single")
	live(last, gear{body: second.body, count: 1})
	last.command("clear @s diamond_nautilus_armor", "commands.clear.success.single")
	live(last, gear{})
	finish()
	_ = last.peer.Close()
	saved(out, gear{})
}
