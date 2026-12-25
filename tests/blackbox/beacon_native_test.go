//go:build blackbox

package blackbox

import (
	"os"
	"path/filepath"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestBeaconNativeHandoff(t *testing.T) {
	const name = "LightKeeper"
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
				t.Fatalf("vanilla exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}
	join := func(addr string) *combatClock {
		t.Helper()
		c := &combatClock{t: t, peer: openChatTestPeer(t, addr, name)}
		c.freezeAt(3, 8.5, -60, 6.5, map[[2]int32]bool{{0, 0}: true})
		c.waitForEntityTicks([2]int32{0, 0})
		return c
	}
	checkLock := func(m map[string]any, key string) {
		t.Helper()
		lock, ok := m["lock"].(map[string]any)
		if !ok || len(lock) != 1 || lock["items"] != key {
			t.Fatalf("lock %#v want %s", m["lock"], key)
		}
	}
	saved := func(dir, title, primary, secondary, key string) {
		t.Helper()
		chunk := readChunkAt(t, dir, 0, 0)
		list, ok := chunk["block_entities"].(nbt.List)
		if !ok {
			t.Fatal("no block entities")
		}
		count := 0
		for _, raw := range list.Items {
			m, _ := raw.(map[string]any)
			if m["x"] != int32(8) || m["y"] != int32(-60) || m["z"] != int32(8) {
				continue
			}
			count++
			checkLock(m, key)
			if m["id"] != "minecraft:beacon" || m["Levels"] != int32(4) || m["CustomName"] != title || m["primary_effect"] != "minecraft:"+primary || m["secondary_effect"] != "minecraft:"+secondary || m["Items"] != nil {
				t.Fatalf("unexpected saved beacon %#v", m)
			}
		}
		if count != 1 {
			t.Fatalf("got %d block entities at beacon", count)
		}
	}
	check := func(c *combatClock, title, primary, secondary, key string) {
		t.Helper()
		args := c.command("data get block 8 -60 8", "commands.data.block.query")
		if len(args) != 4 {
			t.Fatalf("missing beacon %v", args)
		}
		r := snbtReader{s: mobKBComponentTextBB(args[3])}
		m, _ := r.value().(map[string]any)
		checkLock(m, key)
		if r.truncated || m["id"] != "minecraft:beacon" || m["Levels"] != float64(4) || m["CustomName"] != title || m["primary_effect"] != "minecraft:"+primary || m["secondary_effect"] != "minecraft:"+secondary || m["Items"] != nil {
			t.Fatalf("unexpected live beacon %v", m)
		}
	}
	src := t.TempDir()
	firstWorld := filepath.Join(src, "world")
	// Resolve the custom tag before restoring the lock on the Go leg.
	// Both subsequent worlds get their pack through the verified copy.
	pack := filepath.Join(firstWorld, "datapacks", "keys")
	tags := filepath.Join(pack, "data", "test", "tags", "item")
	if err := os.MkdirAll(tags, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pack, "pack.mcmeta"), []byte(`{"pack":{"description":"beacon keys","min_format":107,"max_format":107}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tags, "keys.json"), []byte(`{"values":["minecraft:stick"]}`), 0644); err != nil {
		t.Fatal(err)
	}
	addr, stop := java(src)
	a := join(addr)
	a.command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
	a.command("fill 4 -64 4 12 -61 12 iron_block", "commands.fill.success")
	a.command(`setblock 8 -60 8 beacon{CustomName:"Base",lock:{items:"#test:keys"},Levels:1,primary_effect:"haste",secondary_effect:"regeneration",Items:[{Slot:0b,id:"minecraft:diamond",count:1}]}`, "commands.setblock.success")
	a.advance(81)
	check(a, "Base", "haste", "regeneration", "#test:keys")
	// A rescan need not dirty a column already saved at level zero.
	// Give both native writers a fresh post-scan change before the flush.
	a.command(`data merge block 8 -60 8 {CustomName:"Lamp"}`, "commands.data.block.modified")
	check(a, "Lamp", "haste", "regeneration", "#test:keys")
	a.command("save-all flush", "commands.save.success")
	saved(firstWorld, "Lamp", "haste", "regeneration", "#test:keys")
	stop()
	_ = a.peer.Close()
	saved(firstWorld, "Lamp", "haste", "regeneration", "#test:keys")
	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, firstWorld, goWorld, "beacon to Go")
	var runtime *server.Server
	goAddr := startMcGoCfg(t, port(), func(s *server.Server) {
		s.WorldDir = goWorld
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
		runtime = s
	})
	g := join(goAddr)
	g.advance(81)
	check(g, "Lamp", "haste", "regeneration", "#test:keys")
	g.command(`data merge block 8 -60 8 {CustomName:"Torch",lock:{items:"#planks"},Levels:0,primary_effect:"speed",secondary_effect:"speed"}`, "commands.data.block.modified")
	check(g, "Torch", "speed", "speed", "#minecraft:planks")
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	saved(goWorld, "Torch", "speed", "speed", "#minecraft:planks")
	_ = g.peer.Close()
	runtime.Stop()
	saved(goWorld, "Torch", "speed", "speed", "#minecraft:planks")
	dst := t.TempDir()
	finalWorld := filepath.Join(dst, "world")
	copyVerifiedNormalColdWorld(t, goWorld, finalWorld, "beacon back to vanilla")
	final, finish := java(dst)
	last := join(final)
	last.advance(81)
	check(last, "Torch", "speed", "speed", "#minecraft:planks")
	last.command(`data merge block 8 -60 8 {CustomName:"Lantern"}`, "commands.data.block.modified")
	check(last, "Lantern", "speed", "speed", "#minecraft:planks")
	finish()
	_ = last.peer.Close()
	saved(finalWorld, "Lantern", "speed", "speed", "#minecraft:planks")
}
