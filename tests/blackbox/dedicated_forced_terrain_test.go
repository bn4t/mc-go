//go:build blackbox

package blackbox

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/world"
)

func TestDedicatedForcedTerrainActivationParity(t *testing.T) {
	const loaded = "execute if loaded 1032 300 1032"
	const corner = "execute if block 1064 300 1064 minecraft:air"
	const forceQuery = "forceload query 1032 1032"
	const forced = "Chunk at [64, 64] in minecraft:overworld is marked for force loading"
	const dimension = "minecraft:overworld"
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			source := t.TempDir()
			worldDir := writeForcedTerrainLevel(t, source)
			control, stop := startDedicatedWorldRCON(t, jar, source, target, nil, nil)
			checkRCONIPv4Reply(t, control, 81, "list", "There are 0 of a max of 2 players online: ")
			checkRCONIPv4Reply(t, control, 82, loaded, "Test failed")
			checkRCONIPv4Reply(t, control, 83, "tick freeze", "The game is frozen")
			before := forcedTerrainRCON(t, control, 84, "time query gametime")
			if !strings.HasPrefix(before, "The game time is ") {
				t.Fatalf("game time before terrain generation = %q", before)
			}
			checkRCONIPv4ReplyWithin(t, control, 85, "forceload add 1032 1032",
				"Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			checkRCONIPv4Reply(t, control, 86, forceQuery, forced)
			waitForcedTerrain(t, control, loaded, corner)
			checkRCONIPv4Reply(t, control, 87, "time query gametime", before)
			checkRCONIPv4ReplyWithin(t, control, 88, "save-all flush",
				"Saving the game (this may take a moment!)Saved the game", 40*time.Second)
			stop()

			// Carry over the ticket alone so startup needs to generate its area.
			cold := t.TempDir()
			coldWorld := writeForcedTerrainLevel(t, cold)
			path := dedicatedTicketFile(coldWorld, dimension)
			raw, err := os.ReadFile(dedicatedTicketFile(worldDir, dimension))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			control, stop = startDedicatedWorldRCON(t, jar, cold, target, nil, nil)
			checkRCONIPv4Reply(t, control, 81, forceQuery, forced)
			waitForcedTerrain(t, control, loaded, corner)
			stop()
		})
	}
}

func TestDedicatedEmptyPausedForcedTerrainParity(t *testing.T) {
	const pauseSeconds = 20
	const existing = "execute if loaded 1032 300 1032"
	const fresh = "execute if loaded 2056 300 2056"
	const corner = "execute if block 2088 300 2088 minecraft:air"
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": strconv.Itoa(pauseSeconds)}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4ReplyWithin(t, control, 81, "forceload add 1032 1032",
				"Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			waitForcedTerrain(t, control, existing, "execute if block 1064 300 1064 minecraft:air")
			gameTime := dedicatedPauseGameTime(t, control)
			var paused int64
			deadline := time.Now().Add(2 * time.Minute)
			for {
				paused = gameTime()
				time.Sleep(250 * time.Millisecond)
				if paused >= pauseSeconds*20-1 && gameTime() == paused {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("empty server game time did not pause")
				}
			}
			checkRCONIPv4Reply(t, control, 82, existing, "Test passed")
			checkRCONIPv4Reply(t, control, 83, fresh, "Test failed")
			checkRCONIPv4ReplyWithin(t, control, 84, "forceload add 2056 2056",
				"Marked chunk [128, 128] in minecraft:overworld to be force loaded", 40*time.Second)
			deadline = time.Now().Add(40 * time.Second)
			for forcedTerrainRCON(t, control, 85, corner) != "Test passed" {
				if time.Now().After(deadline) {
					t.Fatal("new forced terrain did not become readable during inactivity pause")
				}
				time.Sleep(100 * time.Millisecond)
			}
			checkRCONIPv4Reply(t, control, 86, fresh, "Test failed")
			checkRCONIPv4Reply(t, control, 87, existing, "Test passed")
			if got := gameTime(); got != paused {
				t.Fatalf("game time after paused terrain preparation = %d, want %d", got, paused)
			}
			checkRCONIPv4Reply(t, control, 91, "forceload remove 1032 1032",
				"Unmarked chunk [64, 64] in minecraft:overworld for force loading")
			waitForcedTerrainReply(t, control, 92, existing, "Test failed")
			waitForcedTerrainReply(t, control, 93, "execute if block 1064 300 1064 minecraft:air", "That position is not loaded")
			checkRCONIPv4Reply(t, control, 94, corner, "Test passed")
			if got := gameTime(); got != paused {
				t.Fatalf("game time after paused terrain retirement = %d, want %d", got, paused)
			}
			checkRCONIPv4Reply(t, control, 88, "tick sprint 10", "The game is sprinting")
			deadline = time.Now().Add(40 * time.Second)
			for gameTime() <= paused || forcedTerrainRCON(t, control, 89, fresh) != "Test passed" {
				if time.Now().After(deadline) {
					t.Fatal("new forced column did not become entity-ready after resuming")
				}
				time.Sleep(100 * time.Millisecond)
			}
			checkRCONIPv4Reply(t, control, 90, existing, "Test failed")
			stop()
		})
	}
}

func TestDedicatedForcedTerrainRetirementParity(t *testing.T) {
	const left = "execute if loaded 1032 300 1032"
	const right = "execute if loaded 1064 300 1032"
	const flank = "execute if block 1000 300 1032 "
	const overlap = "execute if block 1032 300 1032 minecraft:air"
	const biome = "execute if biome 1000 300 1032 minecraft:ocean"
	const unloaded = "That position is not loaded"
	jar := blackboxJar(t)
	settings := map[string]string{"pause-when-empty-seconds": "0"}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			dir := t.TempDir()
			writeForcedTerrainLevel(t, dir)
			control, stop := startDedicatedWorldRCON(t, jar, dir, target, settings, nil)
			checkRCONIPv4Reply(t, control, 81, "tick freeze", "The game is frozen")
			gameTime := dedicatedPauseGameTime(t, control)
			atFreeze := gameTime()
			checkRCONIPv4Reply(t, control, 82, flank+"minecraft:air", unloaded)
			checkRCONIPv4ReplyWithin(t, control, 83, "forceload add 1032 1032",
				"Marked chunk [64, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			checkRCONIPv4ReplyWithin(t, control, 84, "forceload add 1064 1032",
				"Marked chunk [66, 64] in minecraft:overworld to be force loaded", 40*time.Second)
			waitForcedTerrainReply(t, control, 85, left, "Test passed")
			waitForcedTerrainReply(t, control, 86, right, "Test passed")
			waitForcedTerrainReply(t, control, 87, flank+"minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 88, biome, "Test failed")
			checkRCONIPv4Reply(t, control, 89, "forceload remove 1032 1032",
				"Unmarked chunk [64, 64] in minecraft:overworld for force loading")
			waitForcedTerrainReply(t, control, 90, left, "Test failed")
			checkRCONIPv4Reply(t, control, 91, right, "Test passed")
			checkRCONIPv4Reply(t, control, 92, flank+"minecraft:air", "Test passed")
			checkRCONIPv4Reply(t, control, 93, biome, "Test failed")
			checkRCONIPv4Reply(t, control, 94, "setblock 1000 300 1032 minecraft:glass", "Changed the block at 1000, 300, 1032")
			if got := gameTime(); got != atFreeze {
				t.Fatalf("game time after frozen removal = %d, want %d", got, atFreeze)
			}
			checkRCONIPv4Reply(t, control, 95, "tick step 1", "Stepping 1 tick(s)")
			waitForcedTerrainAge(t, gameTime, atFreeze+1)
			checkRCONIPv4Reply(t, control, 96, flank+"minecraft:glass", "Test passed")
			checkRCONIPv4Reply(t, control, 97, "tick step 2", "Stepping 2 tick(s)")
			waitForcedTerrainAge(t, gameTime, atFreeze+3)
			waitForcedTerrainReply(t, control, 98, flank+"minecraft:glass", unloaded)
			checkRCONIPv4Reply(t, control, 99, overlap, "Test passed")
			checkRCONIPv4Reply(t, control, 100, "forceload remove all", "Unmarked all force loaded chunks in minecraft:overworld")
			waitForcedTerrainReply(t, control, 101, right, "Test failed")
			checkRCONIPv4Reply(t, control, 102, overlap, "Test passed")
			checkRCONIPv4Reply(t, control, 103, "tick unfreeze", "The game is running normally")
			waitForcedTerrainReply(t, control, 104, overlap, unloaded)
			if got := gameTime(); got <= atFreeze+3 {
				t.Fatalf("game time after unfreezing = %d, want progress beyond %d", got, atFreeze+3)
			}
			stop()
		})
	}
}

func waitForcedTerrainAge(t *testing.T, gameTime func() int64, want int64) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		got := gameTime()
		if got == want {
			return
		}
		if got > want || time.Now().After(deadline) {
			t.Fatalf("game time = %d, want %d", got, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func waitForcedTerrainReply(t *testing.T, control net.Conn, request int32, command, want string) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for {
		got := forcedTerrainRCON(t, control, request, command)
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("RCON %q reply = %q, want %q", command, got, want)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func writeForcedTerrainLevel(t *testing.T, dir string) string {
	t.Helper()
	root := filepath.Join(dir, "world")
	if err := world.WriteLevel(world.LevelData{Dir: root, LevelName: "world",
		Generator: "normal", Seed: 12345, Spawn: [3]int{8, 64, 8}}); err != nil {
		t.Fatal(err)
	}
	return root
}

func waitForcedTerrain(t *testing.T, control net.Conn, loaded, corner string) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for {
		centerReply := forcedTerrainRCON(t, control, 91, loaded)
		cornerReply := forcedTerrainRCON(t, control, 92, corner)
		if centerReply == "Test passed" && cornerReply == "Test passed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("forced terrain did not become ready. Center %q, corner %q", centerReply, cornerReply)
		}
		time.Sleep(100 * time.Millisecond)
	}
	checkRCONIPv4Reply(t, control, 93, "execute if loaded 1064 300 1064", "Test failed")
	checkRCONIPv4Reply(t, control, 94, "execute if block 1080 300 1032 minecraft:air", "That position is not loaded")
}

func forcedTerrainRCON(t *testing.T, control net.Conn, request int32, command string) string {
	t.Helper()
	rconSend(t, control, request, 2, command)
	id, typ, text := rconPktWithin(t, control, 40*time.Second)
	if id != request || typ != 0 {
		t.Fatalf("RCON %q reply id=%d type=%d text=%q", command, id, typ, text)
	}
	return text
}
