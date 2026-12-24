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

// A single tracked animal in the owner's spawn column. Each callback
// leaves the world frozen, so both flush and shutdown can be checked.
type mobHandoff struct {
	name, kind, tag string
	create          func(*entityReachProbe) int32
	resume          func(*entityReachProbe, int32, string)
	check           func(map[string]any)
}

func (h mobHandoff) run(t *testing.T) {
	t.Helper()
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
		addr, say, wait := vanillaConsole(t, jar, port(), map[string]string{"view-distance": "3", "simulation-distance": "3"}, map[string]string{"ops.json": opsJSONFor(h.name)}, dir)
		return addr, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d: %s", code, vanillaLogTailText(dir))
			}
		}
	}
	driver := func(c *conformance.PlayClient) *entityReachProbe {
		return &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}, tx: 1}
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "world")
	addr, stop := java(dir)
	first := driver(equinePlayer(t, addr, h.name, 8.5, 7.5))
	id := h.create(first)
	data := first.query(id, nil)
	h.check(data)
	uuid, ok := data["UUID"].([]int32)
	if !ok || len(uuid) != 4 {
		t.Fatalf("invalid %s UUID %v", h.kind, data["UUID"])
	}
	saved := func(root string) {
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
				if chunk != [2]int32{0, 0} || e["id"] != "minecraft:"+h.kind {
					t.Fatalf("wrong %s record in %v: %v", h.kind, chunk, e["id"])
				}
				h.check(e)
			}
		}
		if matched != 1 {
			t.Fatalf("%d saved records for %s %v in %s", matched, h.kind, uuid, root)
		}
	}
	movingBorderReply(t, first.command("save-all flush"), "commands.save.success")
	saved(source)
	stop()
	_ = first.client.Close()
	saved(source)

	readCold := func(phase, host string) *conformance.PlayClient {
		t.Helper()
		peer := openChatTestPeer(t, host, h.name)
		eid := prepareColdMobJoin(t, ctx, peer, [4]int32(uuid), phase, h.kind, h.tag, [3]float64{8.5, -60, 7.5})
		d := driver(peer)
		h.resume(d, eid, phase)
		live := d.query(eid, nil)
		if words, ok := live["UUID"].([]int32); !ok || !slices.Equal(words, uuid) {
			t.Fatalf("%s live UUID %v, expected %v", phase, live["UUID"], uuid)
		}
		h.check(live)
		return peer
	}

	goWorld := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, source, goWorld, h.kind+" to Go")
	var runtime *server.Server
	goAddr := startMcGoCfg(t, port(), func(s *server.Server) {
		s.WorldDir = goWorld
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(h.name, 4)
		runtime = s
	})
	goPeer := readCold("Go", goAddr)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	saved(goWorld)
	_ = goPeer.Close()
	runtime.Stop()
	saved(goWorld)

	dest := t.TempDir()
	endWorld := filepath.Join(dest, "world")
	copyVerifiedNormalColdWorld(t, goWorld, endWorld, h.kind+" back to vanilla")
	cold, stopCold := java(dest)
	last := readCold("vanilla", cold)
	stopCold()
	_ = last.Close()
	saved(endWorld)
}
