//go:build blackbox

package blackbox

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDedicatedPeriodicSaveOffParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		t.Run(name, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			props["pause-when-empty-seconds"] = "0"
			files := map[string]string{"ops.json": opsJSONFor("PeriodicGuest")}
			logPath := filepath.Join(dir, "vanilla.log")
			var addr string
			var send func(string)
			var wait func() int
			if name == "vanilla" {
				addr, send, wait = vanillaConsole(t, jar, port, props, files, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, files)
				process := startDedicatedConsole(t, dir, port, "-save-interval", "500ms")
				addr, wait, logPath = process.addr, process.wait, process.logPath
				send = func(line string) {
					if _, err := io.WriteString(process.input, line+"\n"); err != nil {
						t.Fatal(err)
					}
				}
			}
			control := dedicatedConsoleRCON(t, rconPort)
			defer control.Close()
			actor, state := capacityLogin(t, addr, "PeriodicGuest", "load the fixture chunk")
			if state != "Play" {
				t.Fatalf("player reached %s, want Play", state)
			}
			defer actor.conn.Close()
			if err := actor.conn.SetDeadline(time.Time{}); err != nil {
				t.Fatal(err)
			}
			sink := newChatSinkTP(actor.pr, actor.pw)
			const block = "0 -54 0"
			const changed = "Changed the block at 0, -54, 0"
			const flush = "Saving the game (this may take a moment!)Saved the game"
			checkRCONIPv4Reply(t, control, 80, "forceload add 0 0", "Marked chunk [0, 0] in minecraft:overworld to be force loaded")
			checkRCONIPv4Reply(t, control, 81, "setblock "+block+" minecraft:stone", changed)
			checkRCONIPv4Reply(t, control, 82, "save-all flush", flush)
			root := filepath.Join(dir, "world")
			checkDedicatedSavedBlock(t, root, "stone")
			checkRCONIPv4Reply(t, control, 83, "save-off", "Automatic saving is now disabled")
			checkRCONIPv4Reply(t, control, 84, "setblock "+block+" minecraft:oxidized_copper", changed)
			sendCommand(t, actor.pw, "experience set @s 9 levels")
			waitKey(t, sink, "commands.experience.set.levels.success.single", 5*time.Second)
			checkRCONIPv4Reply(t, control, 86, "difficulty hard", "The difficulty has been set to Hard")
			gameTime := dedicatedPauseGameTime(t, control)
			before := gameTime()
			if name == "vanilla" {
				checkRCONIPv4Reply(t, control, 87, "tick sprint 6500", "The game is sprinting")
				deadline := time.Now().Add(45 * time.Second)
				var now int64
				for time.Now().Before(deadline) {
					if now = gameTime(); now >= before+6500 {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				if now < before+6500 {
					t.Fatalf("vanilla advanced to %d from %d without completing the autosave interval", now, before)
				}
			}
			waitDedicatedLevelSave(t, dir, before, "hard")
			checkRCONIPv4Reply(t, control, 88, "list", "There are 1 of a max of 2 players online: PeriodicGuest")
			deadline := time.Now().Add(5 * time.Second)
			for {
				level := readPlayerSaveNBT(t, root, "PeriodicGuest")["XpLevel"]
				if level == int32(9) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("experience level in periodic player save = %v, want 9", level)
				}
				time.Sleep(30 * time.Millisecond)
			}
			checkDedicatedSavedBlock(t, root, "stone")
			t.Log("periodic save recorded Hard difficulty and the admitted player's level 9")
			checkRCONIPv4Reply(t, control, 89, "save-all flush", flush)
			checkDedicatedSavedBlock(t, root, "oxidized_copper")
			send("stop")
			if code := wait(); code != 0 {
				t.Fatalf("console stop exited with code %d", code)
			}
			// Read after process exit so the periodic and terminal saves
			// are both covered, even if the last log line follows stop.
			log, err := os.ReadFile(logPath)
			if err != nil || !strings.Contains(string(log), "Stopping the server") {
				t.Fatalf("missing dedicated server log: %v", err)
			}
			for _, line := range strings.Split(string(log), "\n") {
				if strings.Contains(line, "data persistence disabled") || strings.Contains(line, "Failed to save") {
					t.Errorf("unexpected native save diagnostic: %s", line)
				}
			}
		})
	}
}
