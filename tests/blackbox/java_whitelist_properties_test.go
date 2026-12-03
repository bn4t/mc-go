//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mc-go/internal/server"
)

const (
	propertyWhitelistOperator = "WhitePropOp"
	propertyWhitelistListed   = "WhitePropListed"
	propertyWhitelistGuest    = "WhitePropGuest"
)

type propertyWhitelistBoot func(t *testing.T) (addr string, stop func())

func TestJavaWhitelistPropertiesParity(t *testing.T) {
	var whitelist []map[string]string
	for _, name := range []string{propertyWhitelistOperator, propertyWhitelistListed} {
		whitelist = append(whitelist, map[string]string{"uuid": server.DashUUID(offlineUUIDBlackbox(name)), "name": name})
	}
	entries, err := json.Marshal(whitelist)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": opsJSONFor(propertyWhitelistOperator), "whitelist.json": string(entries)}
	t.Run("vanilla", func(t *testing.T) {
		jar := blackboxJar(t)
		for _, row := range []struct{ name, enabled, enforce string }{
			{"restart", "true", "false"},
			{"enforce-only", "false", "true"},
		} {
			t.Run(row.name, func(t *testing.T) {
				port, ok := freePort()
				if !ok {
					t.Skip("loopback binds blocked in this environment")
				}
				dir := t.TempDir()
				path := filepath.Join(dir, "server.properties")
				writeVanillaServerDir(t, dir, port, map[string]string{
					"server-ip": "127.0.0.1", "white-list": row.enabled, "enforce-whitelist": row.enforce,
					"max-players": "4", "view-distance": "2", "simulation-distance": "2", "network-compression-threshold": "-1",
				}, files)
				boot := func(t *testing.T) (string, func()) {
					t.Helper()
					addr, say, wait := vanillaConsoleExisting(t, jar, port, dir)
					return addr, func() {
						say("stop")
						if code := wait(); code != 0 {
							t.Fatalf("Java stop exit = %d", code)
						}
					}
				}
				checkPropertyWhitelist(t, path, row.enforce == "true", boot)
			})
		}
	})
	t.Run("mc-go", func(t *testing.T) {
		for _, row := range []struct{ name, enabled, enforce string }{
			{"restart", "true", "false"},
			{"enforce-only", "false", "true"},
		} {
			t.Run(row.name, func(t *testing.T) {
				dir := t.TempDir()
				configDir := t.TempDir()
				path := filepath.Join(configDir, "instance.properties")
				props := "online-mode=false\nlevel-type=flat\nlevel-seed=1\ngamemode=creative\n" +
					"max-players=4\nview-distance=2\nsimulation-distance=2\nnetwork-compression-threshold=-1\n" +
					"white-list=" + row.enabled + "\nenforce-whitelist=" + row.enforce + "\n"
				if err := os.WriteFile(path, []byte(props), 0o600); err != nil {
					t.Fatal(err)
				}
				for name, contents := range files {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				const decoy = "white-list=false\nenforce-whitelist=false\nmotd=Admin directory decoy\n"
				decoyPath := filepath.Join(dir, "server.properties")
				if err := os.WriteFile(decoyPath, []byte(decoy), 0o600); err != nil {
					t.Fatal(err)
				}
				boot := func(t *testing.T) (string, func()) {
					t.Helper()
					port, ok := freePort()
					if !ok {
						t.Skip("loopback binds blocked in this environment")
					}
					addr := startMcGoCfg(t, port, func(s *server.Server) {
						s.ServerDir, s.OpsRequired = dir, true
						loaded, err := server.LoadServerProperties(path)
						if err != nil {
							t.Fatal(err)
						}
						if err := s.ApplyProperties(loaded, dir, map[string]bool{"server-port": true, "level-name": true}); err != nil {
							t.Fatal(err)
						}
						if err := s.LoadAdminFiles(); err != nil {
							t.Fatal(err)
						}
					})
					return addr, func() {}
				}
				checkPropertyWhitelist(t, path, row.enforce == "true", boot)
				if stored, err := os.ReadFile(decoyPath); err != nil || string(stored) != decoy {
					t.Fatalf("admin directory decoy changed: %q, %v", stored, err)
				}
				t.Log("admin directory decoy kept its startup bytes")
			})
		}
	})
}

func checkPropertyWhitelist(t *testing.T, path string, enforce bool, boot propertyWhitelistBoot) {
	t.Helper()
	type phase struct {
		name    string
		enabled bool
		toggle  string
	}
	phases := []phase{{"initial-enforce-only", false, "on"}}
	if !enforce {
		phases = []phase{
			{"initial-enabled", true, "off"},
			{"restart-after-off", false, "on"},
			{"restart-after-on", true, ""},
		}
	}
	for _, phase := range phases {
		if !t.Run(phase.name, func(t *testing.T) {
			checkWhitelistPropertyFile(t, path, "before boot", phase.enabled, enforce)
			saved := phase.enabled
			t.Cleanup(func() { checkWhitelistPropertyFile(t, path, "after stop", saved, enforce) })
			addr, stop := boot(t)
			checkWhitelistPropertyFile(t, path, "after boot", phase.enabled, enforce)
			op := checkWhitelistIdentityLogin(t, addr, propertyWhitelistOperator, "whitelisted operator", "")
			operator := offlineStatusSample(propertyWhitelistOperator)
			checkPropertyWhitelistLogin(t, addr, propertyWhitelistListed, "listed startup control", operator, false)
			checkPropertyWhitelistLogin(t, addr, propertyWhitelistGuest, "unlisted startup control", operator, phase.enabled)
			if phase.toggle != "" {
				reply := "commands.whitelist.disabled"
				if phase.toggle == "on" {
					reply = "commands.whitelist.enabled"
				}
				checkAdminCommandReply(t, op, "whitelist "+phase.toggle, reply)
				saved = phase.toggle == "on"
				checkWhitelistPropertyFile(t, path, "after whitelist "+phase.toggle, saved, enforce)
				checkPropertyWhitelistLogin(t, addr, propertyWhitelistGuest, "unlisted after whitelist "+phase.toggle, operator, saved)
			}
			visibilityPing(t, op, 8701, nil)
			_ = op.conn.Close()
			status := waitForStatusVisibility(t, addr, func(s statusVisibilityFields) bool { return s.Players.Online == 0 })
			if status.Players.Online != 0 || status.Players.Max != 4 {
				t.Fatalf("terminal Status = %d/%d, want 0/4", status.Players.Online, status.Players.Max)
			}
			stop()
		}) {
			return
		}
	}
}

func checkWhitelistPropertyFile(t *testing.T, path, phase string, enabled, enforce bool) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "white-list=") || strings.HasPrefix(line, "enforce-whitelist=") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 2 || !slices.Contains(lines, "white-list="+strconv.FormatBool(enabled)) ||
		!slices.Contains(lines, "enforce-whitelist="+strconv.FormatBool(enforce)) {
		t.Fatalf("%s %s properties %v, want white-list=%t enforce-whitelist=%t", phase, filepath.Base(path), lines, enabled, enforce)
	}
	t.Logf("%s %s %v SHA-256 %x", phase, filepath.Base(path), lines, sha256.Sum256(body))
}

func checkPropertyWhitelistLogin(t *testing.T, addr, name, phase string, op statusSampleJSON, denied bool) {
	t.Helper()
	var reason string
	if denied {
		reason = "multiplayer.disconnect.not_whitelisted"
	}
	peer := checkWhitelistIdentityLogin(t, addr, name, phase, reason)
	if !denied {
		visibilityPing(t, peer, 8702, nil)
		checkReentryStatus(t, addr, phase+" Pong after Join", op, offlineStatusSample(name))
	}
	_ = peer.conn.Close()
	checkReentryStatus(t, addr, phase+" after close", op)
}
