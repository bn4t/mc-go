//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Feed a real vanilla camel, restart the saved world on Go, then load
// Go's saved copy on vanilla. Follow the animal by UUID across all three.
func TestAnimalLoveNativeHandoff(t *testing.T) {
	const name = "LoveHandoff"
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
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
		addr, say, wait := vanillaConsole(t, jar, port(), map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(name)}, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "world")
	addr, stop := java(dir)
	c := equinePlayer(t, addr, name, 8.5, 7.5)
	holdBreedFood(t, c, "cactus")
	if err := c.Command(`summon camel 8.5 -60 9.5 {Tags:["cold_love_camel"],NoAI:1b,PersistenceRequired:1b}`); err != nil {
		t.Fatal(err)
	}
	id := waitEntityAtBB(t, c, "camel", 8.5, -60, 9.5)
	interactEquine(t, c, id)
	requestEntityDataBB(t, c, 2, id)
	fed := readEntityDataBB(t, ctx, c, 2, nil)
	actor := coldMotionUUIDNBT(server.OfflineUUID(name))
	checkAnimalLove(t, fed, 600, actor)
	uuid, ok := fed["UUID"].([]int32)
	if !ok || len(uuid) != 4 {
		t.Fatalf("invalid camel UUID %v", fed["UUID"])
	}
	saved := func(root string, ticks int32) {
		t.Helper()
		chunks, err := world.LoadEntityRegionChunks(world.DimensionDir(root, "minecraft:overworld"))
		if err != nil {
			t.Fatal(err)
		}
		matched := 0
		for chunk, entities := range chunks {
			for _, e := range entities {
				words, _ := e["UUID"].([]int32)
				if !slices.Equal(words, uuid) {
					continue
				}
				matched++
				if chunk != [2]int32{0, 0} || e["id"] != "minecraft:camel" {
					t.Fatalf("wrong camel record in %v: %v", chunk, e["id"])
				}
				checkAnimalLove(t, e, ticks, actor)
			}
		}
		if matched != 1 {
			t.Fatalf("%d saved records for camel %v in %s", matched, uuid, root)
		}
	}
	d := &movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	saved(source, 600)
	stop()
	_ = c.Close()
	saved(source, 600)

	// An active chunk can tick during admission. Measure from the first
	// frozen query, require a positive remainder and then count exact steps.
	readCold := func(phase, host string, prior int32) (*conformance.PlayClient, int32) {
		t.Helper()
		peer := openChatTestPeer(t, host, name)
		eid := prepareColdMobJoin(t, ctx, peer, [4]int32(uuid), phase, "camel", "cold_love_camel", [3]float64{8.5, -60, 7.5})
		driver := &movingBorderDriver{t: t, ctx: ctx, client: peer}
		start := driver.age()
		requestEntityDataBB(t, peer, 1, eid)
		first := readEntityDataBB(t, ctx, peer, 1, nil)
		remaining, ok := first["InLove"].(int32)
		if !ok || remaining <= 5 || remaining > prior {
			t.Fatalf("%s timer before steps %v, prior %d", phase, first["InLove"], prior)
		}
		checkAnimalLove(t, first, remaining, actor)
		driver.step(start, 5)
		requestEntityDataBB(t, peer, 2, eid)
		checkAnimalLove(t, readEntityDataBB(t, ctx, peer, 2, nil), remaining-5, actor)
		t.Logf("%s camel %v, feeder %v, timer %d to %d in five ticks", phase, uuid, actor, remaining, remaining-5)
		return peer, remaining - 5
	}
	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, source, goWorld, "fed camel to Go")
	var runtime *server.Server
	goAddr := startMcGoCfg(t, port(), func(s *server.Server) {
		s.WorldDir = goWorld
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
		runtime = s
	})
	goPeer, left := readCold("Go", goAddr, 600)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	saved(goWorld, left)
	_ = goPeer.Close()
	runtime.Stop()
	saved(goWorld, left)

	dest := t.TempDir()
	endWorld := filepath.Join(dest, "world")
	copyVerifiedNormalColdWorld(t, goWorld, endWorld, "fed camel back to vanilla")
	cold, stopCold := java(dest)
	last, final := readCold("vanilla", cold, left)
	stopCold()
	_ = last.Close()
	saved(endWorld, final)
}
