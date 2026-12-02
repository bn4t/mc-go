//go:build blackbox

package blackbox

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type savedWorldSpawn struct {
	pos        [3]int32
	yaw, pitch float32
}

func (s savedWorldSpawn) command() string {
	return fmt.Sprintf("setworldspawn %d %d %d %g %g", s.pos[0], s.pos[1], s.pos[2], s.yaw, s.pitch)
}

func checkSavedWorldSpawn(t *testing.T, worldDir string, want savedWorldSpawn) {
	t.Helper()
	f, err := os.Open(filepath.Join(worldDir, "level.dat"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	root, err := readGzipNBTBlackbox(f)
	if err != nil {
		t.Fatal(err)
	}
	compound, _ := root.(map[string]any)
	data, _ := compound["Data"].(map[string]any)
	spawn, _ := data["spawn"].(map[string]any)
	pos, _ := spawn["pos"].([]int32)
	if !slices.Equal(pos, want.pos[:]) || spawn["yaw"] != want.yaw || spawn["pitch"] != want.pitch || spawn["dimension"] != "minecraft:overworld" {
		t.Errorf("level.dat spawn = %#v, want overworld %+v", spawn, want)
	}
}

func checkWorldSpawnPacket(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, want savedWorldSpawn) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("waiting for default spawn: %v", err)
		}
		switch p.ID {
		case server.IDPlayKeepAliveCB:
			if err := pw.WritePacket(server.IDPlayKeepAliveSB, p.Data); err != nil {
				t.Fatal(err)
			}
		case server.IDPlayDisconnect:
			t.Fatalf("disconnected waiting for default spawn: %s", chatTextBlackbox(t, p.Data))
		case server.IDPlayDefaultSpawn:
			r := protocol.NewPacketReader(p.Data)
			dim, dimErr := r.String()
			x, y, z, posErr := r.Position()
			yaw, yawErr := r.Float()
			pitch, pitchErr := r.Float()
			if dimErr != nil || posErr != nil || yawErr != nil || pitchErr != nil || r.Remaining() != 0 {
				t.Fatalf("malformed default spawn packet %x", p.Data)
			}
			got := savedWorldSpawn{pos: [3]int32{x, y, z}, yaw: yaw, pitch: pitch}
			if dim != "minecraft:overworld" || got != want {
				t.Errorf("default spawn = %q %+v, want overworld %+v", dim, got, want)
			}
			return
		}
	}
}

func TestWorldSpawnSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	fromVanilla := savedWorldSpawn{yaw: -137.5, pitch: 23.25}
	vanillaDir := t.TempDir()
	_, say, wait := vanillaConsole(t, jar, port, nil, nil, vanillaDir)
	say(fromVanilla.command())
	say("save-all flush")
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("vanilla setup exited %d:\n%s", code, vanillaLogTailText(vanillaDir))
	}
	vanillaWorld := filepath.Join(vanillaDir, "world")
	t.Run("vanilla file", func(t *testing.T) { checkSavedWorldSpawn(t, vanillaWorld, fromVanilla) })

	mcgoWorld := filepath.Join(t.TempDir(), "world")
	cpWorld(t, vanillaWorld, mcgoWorld)
	s, addr, stop := nativeSavePublicServer(t, mcgoWorld)
	c, pr, pw := joinPlayBlackboxView(t, addr, "SpawnCodec", 2)
	t.Cleanup(func() { _ = c.Close() })
	t.Run("mc-go loads", func(t *testing.T) { checkWorldSpawnPacket(t, c, pr, pw, fromVanilla) })

	fromMcGo := savedWorldSpawn{pos: [3]int32{-11, -58, 9}, yaw: 71.5, pitch: -18.25}
	sendCommand(t, pw, fromMcGo.command())
	t.Run("mc-go update", func(t *testing.T) { checkWorldSpawnPacket(t, c, pr, pw, fromMcGo) })
	if err := s.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	readbackDir := t.TempDir()
	readbackWorld := filepath.Join(readbackDir, "world")
	cpWorld(t, mcgoWorld, readbackWorld)
	_ = c.Close()
	stop()
	t.Run("mc-go file", func(t *testing.T) { checkSavedWorldSpawn(t, readbackWorld, fromMcGo) })

	t.Run("vanilla loads", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Fatal("no loopback port for vanilla readback")
		}
		addr, stop := startVanillaInDir(t, jar, port, nil, nil, readbackDir)
		defer stop()
		c, pr, pw := joinPlayBlackboxView(t, addr, "SpawnReader", 2)
		defer c.Close()
		checkWorldSpawnPacket(t, c, pr, pw, fromMcGo)
	})
}
