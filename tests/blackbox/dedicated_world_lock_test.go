//go:build blackbox && linux

package blackbox

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedWorldLockParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, pair := range []struct {
		name          string
		vanillaOwner  bool
		vanillaSecond bool
	}{
		{"vanilla-holds-against-vanilla", true, true},
		{"vanilla-holds-against-go", true, false},
		{"go-holds-against-vanilla", false, true},
		{"go-holds-against-go", false, false},
	} {
		t.Run(pair.name, func(t *testing.T) {
			binary := os.Getenv("MCGO_DEDICATED_CONSOLE_BINARY")
			if (!pair.vanillaOwner || !pair.vanillaSecond) && binary == "" {
				t.Skip("set MCGO_DEDICATED_CONSOLE_BINARY to a built mc-go executable")
			}
			ownerPort, contenderPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			goDir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			lockPath, levelPath := filepath.Join(worldDir, "session.lock"), filepath.Join(worldDir, "level.dat")
			properties := map[string]string{
				"view-distance": "2", "simulation-distance": "2", "server-ip": "127.0.0.1",
			}
			writeVanillaServerDir(t, goDir, ownerPort, properties, nil)
			writeVanillaServerDir(t, dir, ownerPort, properties, nil)
			if err := world.WriteLevel(world.LevelData{Dir: worldDir, LevelName: "world", Seed: 1, Difficulty: "hard"}); err != nil {
				t.Fatal(err)
			}
			start := func(vanilla bool) (string, func()) {
				if vanilla {
					addr, send, wait := vanillaConsoleExisting(t, jar, ownerPort, dir)
					return addr, func() {
						send("stop")
						if code := wait(); code != 0 {
							t.Fatalf("vanilla stop exited with code %d", code)
						}
					}
				}
				process := startDedicatedConsole(t, goDir, ownerPort, "-world-dir", worldDir)
				return process.addr, func() {
					if _, err := io.WriteString(process.input, "stop\n"); err != nil {
						t.Fatal(err)
					}
					process.wait()
				}
			}
			ownerAddr, stopOwner := start(pair.vanillaOwner)
			before, err := os.ReadFile(levelPath)
			if err != nil {
				t.Fatal(err)
			}
			contenderAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(contenderPort))
			var command []string
			contenderDir := dir
			if pair.vanillaSecond {
				command = []string{"java", "-jar", jar, "--nogui", "--port", strconv.Itoa(contenderPort)}
			} else {
				binary, err = filepath.Abs(binary)
				if err != nil {
					t.Fatal(err)
				}
				contenderDir = goDir
				command = []string{binary, "-server-dir", goDir, "-world-dir", worldDir, "-addr", contenderAddr, "-save-interval", "0"}
			}
			checkDedicatedWorldLockRejection(t, contenderDir, contenderAddr, command)
			if !probeStatus(ownerAddr) {
				t.Fatal("owner stopped serving Status after the contender exited")
			}
			after, err := os.ReadFile(levelPath)
			if err != nil || !bytes.Equal(after, before) {
				t.Fatalf("contender changed level.dat, read error=%v", err)
			}
			marker, err := os.ReadFile(lockPath)
			if err != nil || string(marker) != "☃" {
				t.Fatalf("live session.lock contains %q, read error=%v", marker, err)
			}
			stopOwner()
			after, err = os.ReadFile(lockPath)
			if err != nil || !bytes.Equal(after, marker) {
				t.Fatalf("session.lock after clean stop contains %q, read error=%v", after, err)
			}
			_, stopSuccessor := start(pair.vanillaSecond)
			stopSuccessor()
			t.Log("successor served Status using the existing lock file after the owner stopped")
		})
	}
}

func checkDedicatedWorldLockRejection(t *testing.T, dir, addr string, command []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir = dir
	var out []byte
	var err error
	done := make(chan struct{})
	go func() {
		out, err = cmd.CombinedOutput()
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			const witness = "/world/session.lock: already locked"
			if ctx.Err() != nil || !strings.Contains(string(out), witness) {
				t.Fatalf("contender did not report the occupied world lock, error=%v:\n%s", err, tail(out, 3000))
			}
			t.Logf("contender exited with %v and reported %q", err, witness)
			return
		case <-ticker.C:
			if probeStatus(addr) {
				t.Fatal("contender served Status while the owner held the world directory")
			}
		}
	}
}
