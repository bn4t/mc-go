//go:build blackbox

package blackbox

import (
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDedicatedEmptyPauseParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, name := range []string{"vanilla", "mc-go"} {
		for _, seconds := range []int{1, 0} {
			t.Run(fmt.Sprintf("%s-%ds", name, seconds), func(t *testing.T) {
				port, rconPort := rconIPv4FixturePorts(t)
				dir := t.TempDir()
				props := dedicatedConsoleProperties(rconPort, false)
				props["pause-when-empty-seconds"] = strconv.Itoa(seconds)
				var addr string
				var send func(string)
				var wait func() int
				if name == "vanilla" {
					addr, send, wait = vanillaConsole(t, jar, port, props, nil, dir)
				} else {
					writeVanillaServerDir(t, dir, port, props, nil)
					p := startDedicatedConsole(t, dir, port)
					addr, wait = p.addr, p.wait
					send = func(command string) {
						if _, err := io.WriteString(p.input, command+"\n"); err != nil {
							t.Fatal(err)
						}
					}
				}
				control := dedicatedConsoleRCON(t, rconPort)
				defer control.Close()
				gameTime := dedicatedPauseGameTime(t, control)
				if seconds > 0 {
					checkDedicatedEmptyPause(t, dir, addr, control, gameTime)
				} else {
					before := gameTime()
					time.Sleep(1200 * time.Millisecond)
					if after := gameTime(); after < before+20 {
						t.Fatalf("disabled empty pause advanced from %d to %d, want at least 20 ticks", before, after)
					}
				}
				send("stop")
				if code := wait(); code != 0 {
					t.Fatalf("console stop exited with code %d", code)
				}
			})
		}
	}
}

func checkDedicatedEmptyPause(t *testing.T, dir, addr string, control net.Conn, gameTime func() int64) {
	t.Helper()
	const stopped = 19
	waitDedicatedLevelSave(t, dir, stopped, "easy")
	waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
	actor := withholdInitialConfigurationFinish(t, addr, "PauseGuest")
	defer actor.conn.Close()
	time.Sleep(250 * time.Millisecond)
	if now := gameTime(); now != stopped {
		t.Fatalf("game time with the initial Configuration held = %d, want %d", now, stopped)
	}
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	if readCapacityPlay(t, actor, "wake from empty pause") == 0 {
		t.Fatal("player disconnected before joining the paused world")
	}
	checkReentryStatus(t, addr, "admitted player woke the server", offlineStatusSample("PauseGuest"))
	deadline := time.Now().Add(5 * time.Second)
	var occupied int64
	for time.Now().Before(deadline) {
		occupied = gameTime()
		if occupied > stopped+20 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if occupied <= stopped+20 {
		t.Fatalf("game time while a player is admitted = %d, want it to advance past %d", occupied, stopped+20)
	}
	checkRCONIPv4Reply(t, control, 90, "difficulty hard", "The difficulty has been set to Hard")
	if err := actor.conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
	saved := waitDedicatedLevelSave(t, dir, occupied+19, "hard")
	checkRCONIPv4Reply(t, control, 91, "difficulty easy", "The difficulty has been set to Easy")
	time.Sleep(300 * time.Millisecond)
	if now := gameTime(); now != saved {
		t.Fatalf("game time while empty again = %d, want saved time %d", now, saved)
	}
	level, err := world.ReadLevel(filepath.Join(dir, "world"))
	if err != nil || level.Difficulty != "hard" || level.GameTime != saved {
		t.Fatalf("the paused world's last save changed after an RCON command: %+v, error %v", level, err)
	}
	t.Logf("paused at %d, resumed on Play admission, saved and paused again at %d", stopped, saved)
}

func waitDedicatedLevelSave(t *testing.T, dir string, minimum int64, difficulty string) int64 {
	t.Helper()
	path := filepath.Join(dir, "world")
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		level, err := world.ReadLevel(path)
		if err == nil && level.GameTime >= minimum && level.Difficulty == difficulty {
			return level.GameTime
		}
		time.Sleep(40 * time.Millisecond)
	}
	level, err := world.ReadLevel(path)
	t.Fatalf("server did not publish a level save at or after tick %d with difficulty %s: %+v, error %v", minimum, difficulty, level, err)
	return 0
}

func dedicatedPauseGameTime(t *testing.T, control net.Conn) func() int64 {
	t.Helper()
	request := int32(100)
	return func() int64 {
		t.Helper()
		request++
		rconSend(t, control, request, 2, "time query gametime")
		id, kind, reply := rconPkt(t, control)
		const prefix, suffix = "The game time is ", " tick(s)"
		value, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimPrefix(reply, prefix), suffix), 10, 64)
		if id != request || kind != 0 || !strings.HasPrefix(reply, prefix) || !strings.HasSuffix(reply, suffix) || err != nil {
			t.Fatalf("RCON game time reply %d/%d %q", id, kind, reply)
		}
		return value
	}
}

func waitDedicatedGameTime(t *testing.T, gameTime func() int64, want int64) {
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
