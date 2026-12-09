//go:build blackbox

package blackbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestDedicatedOperatorGrantParity(t *testing.T) {
	jar := blackboxJar(t)
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			for _, fixture := range []struct {
				property string
				level    int
			}{{"+٠٢", 2}, {"-1", 0}, {"invalid", 4}} {
				t.Run(fixture.property, func(t *testing.T) {
					port, rconPort := rconIPv4FixturePorts(t)
					dir := t.TempDir()
					props := dedicatedConsoleProperties(rconPort, false)
					props["op-permission-level"] = fixture.property
					var addr string
					var wait func() int
					if target == "vanilla" {
						addr, _, wait = vanillaConsole(t, jar, port, props, nil, dir)
					} else {
						writeVanillaServerDir(t, dir, port, props, nil)
						process := startDedicatedConsole(t, dir, port)
						addr, wait = process.addr, process.wait
					}
					data, err := os.ReadFile(filepath.Join(dir, "server.properties"))
					if err != nil {
						t.Fatal(err)
					}
					want := "op-permission-level=" + strconv.Itoa(fixture.level)
					if !strings.Contains("\n"+strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"+want+"\n") {
						t.Errorf("startup properties did not write %s", want)
					}
					checkDedicatedOperatorGrant(t, addr, dir, rconPort, fixture.level)
					if code := wait(); code != 0 {
						t.Fatalf("RCON stop exited with code %d", code)
					}
				})
			}
		})
	}
}

func checkDedicatedOperatorGrant(t *testing.T, addr, dir string, rconPort, level int) {
	t.Helper()
	const profile = "GrantTarget"
	peer := openChatTestPeer(t, addr, profile)
	defer peer.Close()
	control := dedicatedConsoleRCON(t, rconPort)
	checkRCONIPv4Reply(t, control, 81, "op "+profile, "Made "+profile+" a server operator")
	checkDedicatedRoleUpdate(t, peer, level)
	var ops []struct {
		UUID, Name          string
		Level               int
		BypassesPlayerLimit bool
	}
	opsFile := func() []byte {
		data, err := os.ReadFile(filepath.Join(dir, "ops.json"))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := json.Unmarshal(opsFile(), &ops); err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].Name != profile || ops[0].UUID != server.DashUUID(server.OfflineUUID(profile)) ||
		ops[0].Level != level || ops[0].BypassesPlayerLimit {
		t.Errorf("saved operator rows = %+v, want %s at level %d", ops, profile, level)
	}
	checkRCONIPv4Reply(t, control, 82, "deop "+profile, "Made "+profile+" no longer a server operator")
	checkDedicatedRoleUpdate(t, peer, 0)
	if data := opsFile(); strings.TrimSpace(string(data)) != "[]" {
		t.Errorf("ops.json after deop = %s, want []", data)
	}
	checkRCONIPv4Reply(t, control, 83, "stop", "Stopping the server")
}

func checkDedicatedRoleUpdate(t *testing.T, peer *conformance.PlayClient, level int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	var status byte
	packet, err := peer.WaitPacket(ctx, func(packet conformance.Packet) bool {
		if permission, ok := dedicatedPermissionEvent(packet, peer.EntityID); ok {
			status = permission
		}
		return packet.ID == server.IDPlayCommands
	})
	if err != nil {
		t.Fatal(err)
	}
	checkDedicatedRole(t, level, status, dedicatedRoleCommandRoots(t, packet.Data))
}
