//go:build blackbox

package blackbox

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/server"
)

func TestDedicatedOperatorLevelsParity(t *testing.T) {
	jar := blackboxJar(t)
	profiles := []string{"RoleVisitor", "RoleOpOne", "RoleOpTwo", "RoleOpThree", "RoleOpFour"}
	var ops []map[string]any
	for level, name := range profiles[1:] {
		ops = append(ops, map[string]any{
			"uuid": server.DashUUID(server.OfflineUUID(name)), "name": name,
			"level": level + 1, "bypassesPlayerLimit": false,
		})
	}
	data, err := json.Marshal(ops)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"ops.json": string(data)}
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, rconPort := rconIPv4FixturePorts(t)
			dir := t.TempDir()
			props := dedicatedConsoleProperties(rconPort, false)
			var addr string
			var wait func() int
			if target == "vanilla" {
				addr, _, wait = vanillaConsole(t, jar, port, props, files, dir)
			} else {
				writeVanillaServerDir(t, dir, port, props, files)
				process := startDedicatedConsole(t, dir, port)
				addr, wait = process.addr, process.wait
			}
			for level, profile := range profiles {
				t.Run(profile, func(t *testing.T) {
					checkDedicatedJoinPermissions(t, addr, profile, level)
				})
			}
			control := dedicatedConsoleRCON(t, rconPort)
			checkRCONIPv4Reply(t, control, 81, "difficulty", "The difficulty is Easy")
			checkRCONIPv4Reply(t, control, 82, "stop", "Stopping the server")
			if code := wait(); code != 0 {
				t.Fatalf("RCON stop exited with code %d", code)
			}
		})
	}
}

func checkDedicatedJoinPermissions(t *testing.T, addr, name string, level int) {
	t.Helper()
	peer := openChatTestPeer(t, addr, name)
	defer peer.Close()
	var permission byte
	var roots map[string]bool
	for _, packet := range peer.InitialPackets() {
		switch packet.ID {
		case server.IDPlayEntityEvent:
			if status, ok := dedicatedPermissionEvent(packet, peer.EntityID); ok {
				permission = status
			}
		case server.IDPlayCommands:
			roots = dedicatedRoleCommandRoots(t, packet.Data)
		}
	}
	checkDedicatedRole(t, level, permission, roots)
}

func dedicatedPermissionEvent(packet conformance.Packet, entityID int32) (byte, bool) {
	if packet.ID == server.IDPlayEntityEvent && len(packet.Data) == 5 &&
		int32(binary.BigEndian.Uint32(packet.Data)) == entityID && packet.Data[4] >= 24 && packet.Data[4] <= 28 {
		return packet.Data[4], true
	}
	return 0, false
}

func dedicatedRoleCommandRoots(t *testing.T, body []byte) map[string]bool {
	t.Helper()
	nodes, root := readBrigadierWireTree(t, body)
	roots := make(map[string]bool, len(nodes[root].children))
	for _, child := range nodes[root].children {
		roots[nodes[child].name] = true
	}
	return roots
}

func checkDedicatedRole(t *testing.T, level int, permission byte, roots map[string]bool) {
	t.Helper()
	if want := byte(24 + level); permission != want {
		t.Errorf("permission event = %d, want %d for level %d", permission, want, level)
	}
	for _, command := range []struct {
		name string
		min  int
	}{{"list", 0}, {"experience", 2}, {"op", 3}, {"stop", 4}} {
		if want := level >= command.min; roots[command.name] != want {
			t.Errorf("command %s visible = %t for level %d, want %t", command.name, roots[command.name], level, want)
		}
	}
	t.Logf("permission event %d, %d command roots", permission, len(roots))
}
