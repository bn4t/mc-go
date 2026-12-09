//go:build blackbox

package blackbox

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestDedicatedPauseSaveOffParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["pause-when-empty-seconds"] = "1"
			var addr string
			var send func(string)
			var wait func() int
			if name == "vanilla" {
				addr, send, wait = vanillaConsole(t, jar, port, props, nil, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, nil)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
				send = func(line string) {
					if _, err := io.WriteString(process.input, line+"\n"); err != nil {
						t.Fatal(err)
					}
				}
			}
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			actor, state := capacityLogin(t, addr, "SaveOffGuest", "keep the world running during setup")
			if state != "Play" {
				t.Fatalf("player reached %s, want Play", state)
			}
			defer actor.conn.Close()
			const block = "0 -54 0"
			const changed = "Changed the block at 0, -54, 0"
			const flush = "Saving the game (this may take a moment!)Saved the game"
			checkRCONIPv4Reply(t, control, 80, "setblock "+block+" minecraft:stone", changed)
			checkRCONIPv4Reply(t, control, 81, "scoreboard objectives add initial dummy", "Created new objective [initial]")
			checkRCONIPv4Reply(t, control, 82, "save-all flush", flush)
			root := filepath.Join(dir, "world")
			checkDedicatedSavedBlock(t, root, "stone")
			level, err := world.ReadLevel(root)
			if err != nil || level.Difficulty != "easy" {
				t.Fatalf("first level save = %+v, error %v", level, err)
			}
			checkRCONIPv4Reply(t, control, 83, "save-off", "Automatic saving is now disabled")
			checkRCONIPv4Reply(t, control, 84, "setblock "+block+" minecraft:diamond_block", changed)
			checkRCONIPv4Reply(t, control, 85, "scoreboard objectives add at_pause dummy", "Created new objective [at_pause]")
			checkRCONIPv4Reply(t, control, 86, "difficulty hard", "The difficulty has been set to Hard")
			gameTime := dedicatedPauseGameTime(t, control)
			before, occupied := gameTime(), int64(0)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if occupied = gameTime(); occupied > before {
					break
				}
				time.Sleep(30 * time.Millisecond)
			}
			if occupied <= before {
				t.Fatal("game time did not advance while the player was admitted")
			}
			if err := actor.conn.Close(); err != nil {
				t.Fatal(err)
			}
			saved := waitDedicatedLevelSave(t, dir, occupied+19, "hard")
			if now := gameTime(); now != saved {
				t.Fatalf("game time at pause = %d, want saved tick %d", now, saved)
			}
			checkDedicatedSavedBlock(t, root, "stone")
			scores := readScoreboardSave(t, root)
			objectives, _ := scores["Objectives"].(nbt.List)
			var found bool
			for _, item := range objectives.Items {
				if row, ok := item.(map[string]any); ok && row["Name"] == "at_pause" {
					found = true
				}
			}
			if !found {
				t.Fatal("pause save did not persist the new scoreboard objective")
			}
			checkRCONIPv4Reply(t, control, 87, "save-all flush", flush)
			checkDedicatedSavedBlock(t, root, "diamond_block")
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
		})
	}
}

func checkDedicatedSavedBlock(t *testing.T, root, want string) {
	t.Helper()
	region := filepath.Join(world.DimensionDir(root, "minecraft:overworld"), "region")
	chunk := readSavedChunk(t, region, 0, 0, -64, 384)
	if got := chunk.blocks[(-54+64)*16*16]; got != want {
		t.Fatalf("saved block at 0,-54,0 = %q, want %q", got, want)
	}
}
