//go:build blackbox

package blackbox

import (
	"bytes"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const dedicatedConsoleOp, dedicatedConsolePeer = "ConsoleEchoOp", "ConsoleEchoPeer"

func TestDedicatedConsoleParity(t *testing.T) {
	files := map[string]string{"ops.json": opsJSONFor(dedicatedConsoleOp)}
	for _, flag := range []bool{true, false} {
		t.Run("vanilla-broadcast="+strconv.FormatBool(flag), func(t *testing.T) {
			gamePort, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			addr, send, wait := vanillaConsole(t, blackboxJar(t), gamePort, dedicatedConsoleProperties(rconPort, flag), files, dir)
			checkDedicatedConsoleCommands(t, addr, rconPort, dir, filepath.Join(dir, "vanilla.log"), send, wait, flag)
		})
		t.Run("go-broadcast="+strconv.FormatBool(flag), func(t *testing.T) {
			gamePort, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			writeVanillaServerDir(t, dir, gamePort, dedicatedConsoleProperties(rconPort, flag), files)
			process := startDedicatedConsole(t, dir, gamePort)
			checkDedicatedConsoleCommands(t, process.addr, rconPort, dir, process.logPath, func(line string) {
				if _, err := io.WriteString(process.input, line+"\n"); err != nil {
					t.Fatal(err)
				}
			}, process.wait, flag)
		})
	}

	t.Run("go-eof-and-sigterm", func(t *testing.T) {
		gamePort, rconPort := rconIPv4FixturePorts(t)
		dir := t.TempDir()
		writeVanillaServerDir(t, dir, gamePort, dedicatedConsoleProperties(rconPort, false), files)
		process := startDedicatedConsole(t, dir, gamePort)
		peers := dedicatedConsoleRecipients(t, process.addr)
		control := dedicatedConsoleRCON(t, rconPort)
		defer control.Close()
		checkRCONIPv4Reply(t, control, 71, "difficulty", "The difficulty is Easy")
		if _, err := io.WriteString(process.input, "difficulty hard"); err != nil {
			t.Fatal(err)
		}
		if err := process.input.Close(); err != nil {
			t.Fatal(err)
		}
		waitDedicatedConsoleLine(t, process.logPath, "The difficulty has been set to Hard")
		checkRCONIPv4Reply(t, control, 72, "difficulty", "The difficulty is Hard")
		checkDedicatedConsolePlay(t, peers[0], "operator after stdin EOF", 71305, 1, 0)
		checkDedicatedConsolePlay(t, peers[1], "non-operator after stdin EOF", 71306, 1, 0)
		checkReentryStatus(t, process.addr, "both recipients still admitted after stdin EOF", offlineStatusSample(dedicatedConsoleOp), offlineStatusSample(dedicatedConsolePeer))
		for _, peer := range peers {
			_ = peer.conn.Close()
		}
		process.terminate()
		if code := process.wait(); code != 0 {
			t.Fatalf("Go SIGTERM exit %d", code)
		}
		waitDedicatedConsoleLine(t, process.logPath, "shutting down, saving world")
		checkDedicatedSavedDifficulty(t, dir)
	})
}

func checkDedicatedConsoleCommands(t *testing.T, addr string, rconPort int, dir, logPath string, send func(string), wait func() int, broadcast bool) {
	t.Helper()
	peers := dedicatedConsoleRecipients(t, addr)
	control := dedicatedConsoleRCON(t, rconPort)
	defer control.Close()
	send("difficulty")
	waitDedicatedConsoleLine(t, logPath, "The difficulty is Easy")
	checkRCONIPv4Reply(t, control, 71, "difficulty", "The difficulty is Easy")
	send("difficulty hard")
	waitDedicatedConsoleLine(t, logPath, "The difficulty has been set to Hard")
	send("difficulty")
	waitDedicatedConsoleLine(t, logPath, "The difficulty is Hard")
	checkRCONIPv4Reply(t, control, 72, "difficulty", "The difficulty is Hard")
	wantOperatorEcho := 0
	if broadcast {
		wantOperatorEcho = 1
	}
	checkDedicatedConsolePlay(t, peers[0], "operator", 71303, 1, wantOperatorEcho)
	checkDedicatedConsolePlay(t, peers[1], "non-operator", 71304, 1, 0)
	checkReentryStatus(t, addr, "both recipients still admitted after console readback", offlineStatusSample(dedicatedConsoleOp), offlineStatusSample(dedicatedConsolePeer))
	for _, peer := range peers {
		_ = peer.conn.Close()
	}
	send("stop")
	if code := wait(); code != 0 {
		t.Fatalf("stdin stop exit %d", code)
	}
	waitDedicatedConsoleLine(t, logPath, "Stopping the server")
	t.Log("stdin stop exited cleanly")
	checkDedicatedSavedDifficulty(t, dir)
}

func dedicatedConsoleProperties(rconPort int, flag bool) map[string]string {
	return map[string]string{
		"server-ip": "127.0.0.1", "max-players": "2", "view-distance": "2", "simulation-distance": "2",
		"network-compression-threshold": "-1", "difficulty": "easy", "enable-rcon": "true",
		"rcon.port": strconv.Itoa(rconPort), "rcon.password": rconIPv4FixturePassword,
		"broadcast-console-to-ops": strconv.FormatBool(flag), "broadcast-rcon-to-ops": "false",
	}
}

func dedicatedConsoleRecipients(t *testing.T, addr string) [2]playSession {
	t.Helper()
	var peers [2]playSession
	for i, name := range []string{dedicatedConsoleOp, dedicatedConsolePeer} {
		peer, result := capacityLogin(t, addr, name, "dedicated console recipient "+name)
		if result != "Play" {
			t.Fatalf("%s entered %s, want Play", name, result)
		}
		visibilityPing(t, peer, int64(71301+i), nil)
		if err := peer.conn.SetDeadline(time.Now().Add(70 * time.Second)); err != nil {
			t.Fatal(err)
		}
		peers[i] = peer
	}
	checkReentryStatus(t, addr, "console operator and ordinary peer admitted", offlineStatusSample(dedicatedConsoleOp), offlineStatusSample(dedicatedConsolePeer))
	return peers
}

func dedicatedConsoleRCON(t *testing.T, port int) net.Conn {
	t.Helper()
	control := rconDial(t, net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), rconIPv4FixturePassword)
	t.Cleanup(func() { _ = control.Close() })
	rconSend(t, control, 70, 3, rconIPv4FixturePassword)
	if id, typ, body := rconPkt(t, control); id != 70 || typ != 2 || body != "" {
		t.Fatalf("RCON authentication reply %d/%d %q", id, typ, body)
	}
	return control
}

func startDedicatedWorldRCON(t *testing.T, jar, dir, target string, settings, files map[string]string) (net.Conn, func()) {
	t.Helper()
	port, rconPort := rconIPv4FixturePorts(t)
	properties := dedicatedConsoleProperties(rconPort, false)
	maps.Copy(properties, settings)
	writeVanillaServerDir(t, dir, port, properties, files)
	var wait func() int
	if target == "vanilla" {
		_, _, wait = vanillaConsoleExisting(t, jar, port, dir)
	} else {
		wait = startDedicatedConsole(t, dir, port).wait
	}
	control := dedicatedConsoleRCON(t, rconPort)
	return control, func() {
		checkRCONIPv4ReplyWithin(t, control, 200, "stop", "Stopping the server", 45*time.Second)
		if code := wait(); code != 0 {
			t.Fatalf("RCON stop exited with code %d", code)
		}
	}
}

func checkDedicatedConsolePlay(t *testing.T, recipient playSession, label string, nonce int64, wantUpdates, wantEchoes int) {
	t.Helper()
	updates, echoes := 0, 0
	visibilityPing(t, recipient, nonce, func(packet protocol.Packet) {
		switch packet.ID {
		case server.IDPlayDifficulty:
			if !bytes.Equal(packet.Data, []byte{server.DifficultyHard, 0}) {
				t.Fatalf("%s Change Difficulty body %x, want Hard and unlocked", label, packet.Data)
			}
			updates++
			t.Logf("%s Change Difficulty %#x body %x", label, packet.ID, packet.Data)
		case server.IDPlaySystemChatCB:
			r := bytes.NewReader(packet.Data)
			body, err := nbt.ReadUnnamed(r)
			overlay, flagErr := r.ReadByte()
			if err != nil || flagErr != nil || overlay > 1 || r.Len() != 0 {
				t.Fatalf("%s invalid System Chat body %x", label, packet.Data)
			}
			root, _ := body.(map[string]any)
			if root["translate"] != "chat.type.admin" {
				return
			}
			args := nbtArgs(root)
			if len(args) != 2 {
				t.Fatalf("%s invalid admin echo %#v", label, body)
			}
			source := componentPlain(unwrapComponentArgument(args[0]))
			inner, _ := unwrapComponentArgument(args[1]).(map[string]any)
			values := nbtArgs(inner)
			if overlay != 0 || root["color"] != "gray" || root["italic"] != int8(1) || source != "Server" ||
				inner["translate"] != "commands.difficulty.success" || len(values) != 1 {
				t.Fatalf("%s unexpected console echo %#v", label, body)
			}
			difficulty, _ := unwrapComponentArgument(values[0]).(map[string]any)
			if difficulty["translate"] != "options.difficulty.hard" {
				t.Fatalf("%s console echo difficulty %#v", label, difficulty)
			}
			echoes++
			t.Logf("%s typed Server echo %#x body %x", label, packet.ID, packet.Data)
		}
	})
	t.Logf("%s Pong %d after readback with %d Difficulty updates and %d Server admin echoes", label, nonce, updates, echoes)
	if updates != wantUpdates || echoes != wantEchoes {
		t.Errorf("%s got %d updates and %d admin echoes, want %d and %d", label, updates, echoes, wantUpdates, wantEchoes)
	}
}

func waitDedicatedConsoleLine(t *testing.T, path, suffix string) {
	t.Helper()
	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasSuffix(strings.TrimSpace(line), suffix) {
				t.Logf("console stdout %s", line)
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	data, _ := os.ReadFile(path)
	t.Fatalf("console line ending in %q missing from log:\n%s", suffix, tail(data, 2500))
}

func checkDedicatedSavedDifficulty(t *testing.T, dir string) {
	t.Helper()
	level, err := world.ReadLevel(filepath.Join(dir, "world"))
	if err != nil || level.Difficulty != "hard" || level.DifficultyLocked {
		t.Fatalf("saved level difficulty %q locked=%t, error=%v", level.Difficulty, level.DifficultyLocked, err)
	}
	t.Logf("graceful stop saved level difficulty %s locked=%t", level.Difficulty, level.DifficultyLocked)
}

type dedicatedConsoleProcess struct {
	addr, logPath string
	input         io.WriteCloser
	terminate     func()
	wait          func() int
}

func startDedicatedConsole(t *testing.T, dir string, port int, extraArgs ...string) dedicatedConsoleProcess {
	t.Helper()
	binary := os.Getenv("MCGO_DEDICATED_CONSOLE_BINARY")
	if binary == "" {
		t.Skip("set MCGO_DEDICATED_CONSOLE_BINARY to a built mc-go executable")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-server-dir", dir, "-save-interval", "0"}, extraArgs...)
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	logPath := filepath.Join(dir, "go-console.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd.Stdout, cmd.Stderr = log, log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		<-done
	})
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	deadline := time.Now().Add(30 * time.Second)
	for !probeStatus(addr) {
		select {
		case exit := <-done:
			data, _ := os.ReadFile(logPath)
			t.Fatalf("Go dedicated process exited before its Status probe: %v\n%s", exit, tail(data, 2500))
		default:
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(logPath)
			t.Fatalf("Go dedicated process is unavailable: %s", tail(data, 2500))
		}
		time.Sleep(30 * time.Millisecond)
	}
	terminate := func() {
		t.Helper()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}
	wait := func() int {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				data, _ := os.ReadFile(logPath)
				t.Fatalf("Go dedicated process exit: %v\n%s", err, tail(data, 2500))
			}
		case <-time.After(20 * time.Second):
			t.Fatal("Go dedicated process did not exit after its shutdown request")
		}
		return 0
	}
	return dedicatedConsoleProcess{addr, logPath, stdin, terminate, wait}
}
