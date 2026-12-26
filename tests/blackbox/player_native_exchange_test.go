//go:build blackbox

package blackbox

import (
	"path/filepath"
	"testing"

	"mc-go/internal/server"
)

type playerFilePassBB struct {
	play  func(*combatClock)
	watch func(*combatClock, string)
	saved func(world string)
}

func (p playerFilePassBB) visit(c *combatClock, addr string) {
	p.play(c)
	if p.watch != nil {
		p.watch(c, addr)
	}
}

// Pass the exact saved world between two official processes and one
// Go process. Check the active Go save before copying and after stop.
func exchangePlayerFileBB(t *testing.T, name string, passes [3]playerFilePassBB) {
	t.Helper()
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
	source := t.TempDir()
	addr, finish := java(source)
	writer := join(addr)
	passes[0].visit(writer, addr)
	finish()
	_ = writer.peer.Close()
	original := filepath.Join(source, "world")
	passes[0].saved(original)
	world := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, original, world, "player file into Go")
	var runtime *server.Server
	goAddr := startMcGoCfg(t, port(), func(s *server.Server) {
		s.WorldDir = world
		s.ViewDistance, s.SimulationDistance = 3, 3
		s.OpsRequired = true
		s.SetOpLevel(name, 4)
		runtime = s
	})
	g := join(goAddr)
	passes[1].visit(g, goAddr)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	passes[1].saved(world)
	dest := t.TempDir()
	out := filepath.Join(dest, "world")
	copyVerifiedNormalColdWorld(t, world, out, "player file back to vanilla")
	_ = g.peer.Close()
	runtime.Stop()
	passes[1].saved(world)
	addr, finish = java(dest)
	last := join(addr)
	passes[2].visit(last, addr)
	finish()
	_ = last.peer.Close()
	passes[2].saved(out)
}
