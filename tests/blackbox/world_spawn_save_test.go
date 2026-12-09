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
	dimension  string
	pos        [3]int32
	yaw, pitch float32
}

func (s savedWorldSpawn) command() string {
	cmd := fmt.Sprintf("setworldspawn %d %d %d %g %g", s.pos[0], s.pos[1], s.pos[2], s.yaw, s.pitch)
	if s.dimension != "minecraft:overworld" {
		return "execute in " + s.dimension + " run " + cmd
	}
	return cmd
}

func checkSavedWorldSpawn(t *testing.T, worldDir string, want savedWorldSpawn) {
	t.Helper()
	checkSavedWorldSpawnFile(t, filepath.Join(worldDir, "level.dat"), want)
}

func checkSavedWorldSpawnFile(t *testing.T, path string, want savedWorldSpawn) {
	t.Helper()
	f, err := os.Open(path)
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
	if !slices.Equal(pos, want.pos[:]) || spawn["yaw"] != want.yaw || spawn["pitch"] != want.pitch || spawn["dimension"] != want.dimension {
		t.Errorf("%s spawn = %#v, want %+v", path, spawn, want)
	}
}

func checkWorldSpawnPacket(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer, want savedWorldSpawn) {
	t.Helper()
	if got := readWorldSpawnPacket(t, c, pr, pw); got != want {
		t.Errorf("default spawn = %+v, want %+v", got, want)
	}
}

func readWorldSpawnPacket(t *testing.T, c net.Conn, pr *protocol.Reader, pw *protocol.Writer) savedWorldSpawn {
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
			return savedWorldSpawn{dimension: dim, pos: [3]int32{x, y, z}, yaw: yaw, pitch: pitch}
		}
	}
}

func checkWorldSpawnJoinDimension(t *testing.T, c net.Conn, pr *protocol.Reader, want string) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	p, err := pr.ReadPacket()
	if err != nil || p.ID != server.IDPlayJoinGame {
		t.Fatalf("first Play packet %#x, error %v, want Join Game", p.ID, err)
	}
	r := protocol.NewPacketReader(p.Data)
	if _, err := r.Read(5); err != nil { // entity ID and hardcore flag
		t.Fatal(err)
	}
	n, err := r.VarInt()
	if err != nil || n < 1 || n > 64 {
		t.Fatalf("Join Game dimension count = %d, error %v", n, err)
	}
	for range n {
		if _, err := r.String(); err != nil {
			t.Fatal(err)
		}
	}
	for range 3 { // max players, view distance and simulation distance
		if _, err := r.VarInt(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Read(3); err != nil { // debug, respawn screen and limited crafting flags
		t.Fatal(err)
	}
	if _, err := r.VarInt(); err != nil { // dimension type
		t.Fatal(err)
	}
	if got, err := r.String(); err != nil || got != want {
		t.Errorf("Join Game dimension = %q, error %v, want %q", got, err, want)
	}
}

func TestWorldSpawnSaveParity(t *testing.T) {
	fromVanilla := savedWorldSpawn{dimension: "minecraft:overworld", yaw: -137.5, pitch: 23.25}
	fromMcGo := savedWorldSpawn{dimension: "minecraft:overworld", pos: [3]int32{-11, -58, 9}, yaw: 71.5, pitch: -18.25}
	worldSpawnSaveHandoff(t, fromVanilla, fromMcGo)
}

func TestWorldSpawnDimensionSaveParity(t *testing.T) {
	fromVanilla := savedWorldSpawn{dimension: "minecraft:the_nether", pos: [3]int32{12, 64, -9}, yaw: -137.5, pitch: 23.25}
	fromMcGo := fromVanilla
	fromMcGo.dimension = "minecraft:the_end"
	worldSpawnSaveHandoff(t, fromVanilla, fromMcGo)
}

func worldSpawnSaveHandoff(t *testing.T, fromVanilla, fromMcGo savedWorldSpawn) {
	t.Helper()
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	vanillaDir := t.TempDir()
	properties := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	vanillaAddr, say, wait := vanillaConsole(t, jar, port, properties, nil, vanillaDir)
	if fromVanilla.dimension != "minecraft:overworld" {
		t.Run("vanilla updates and advertises", func(t *testing.T) {
			c, pr, pw := joinPlayBlackboxView(t, vanillaAddr, "SpawnObserver", 2)
			defer c.Close()
			readWorldSpawnPacket(t, c, pr, pw)
			say(fromVanilla.command())
			checkWorldSpawnPacket(t, c, pr, pw, fromVanilla)
			fresh, fr, fw := joinPlayBlackboxView(t, vanillaAddr, "SpawnFresh", 2)
			defer fresh.Close()
			checkWorldSpawnJoinDimension(t, fresh, fr, fromVanilla.dimension)
			checkWorldSpawnPacket(t, fresh, fr, fw, fromVanilla)
		})
	} else {
		say(fromVanilla.command())
	}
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
	if fromVanilla.dimension != "minecraft:overworld" {
		t.Run("mc-go restores returning player dimension", func(t *testing.T) {
			c, pr, pw := joinPlayBlackboxView(t, addr, "SpawnObserver", 2)
			defer c.Close()
			checkWorldSpawnJoinDimension(t, c, pr, "minecraft:overworld")
			checkWorldSpawnPacket(t, c, pr, pw, fromVanilla)
		})
	}
	c, pr, pw := joinPlayBlackboxView(t, addr, "SpawnCodec", 2)
	t.Cleanup(func() { _ = c.Close() })
	t.Run("mc-go loads", func(t *testing.T) {
		checkWorldSpawnJoinDimension(t, c, pr, fromVanilla.dimension)
		checkWorldSpawnPacket(t, c, pr, pw, fromVanilla)
	})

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
		addr, stop := startVanillaInDir(t, jar, port, properties, nil, readbackDir)
		defer stop()
		c, pr, pw := joinPlayBlackboxView(t, addr, "SpawnReader", 2)
		defer c.Close()
		checkWorldSpawnJoinDimension(t, c, pr, fromMcGo.dimension)
		checkWorldSpawnPacket(t, c, pr, pw, fromMcGo)
	})
}
