package blackbox

import (
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func witnessTransferMarker(t *testing.T, client playSession, block, marker string) {
	t.Helper()
	sendCommand(t, client.pw, fmt.Sprintf("execute if block 3 70 3 %s run tellraw @s %q", block, marker))
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		return p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == marker
	})
}

func unwrapComponentArgument(value any) any {
	if compound, ok := value.(map[string]any); ok && len(compound) == 1 {
		if wrapped, found := compound[""]; found {
			return wrapped
		}
	}
	return value
}

func witnessTransferCommand(t *testing.T, watcher playSession, traveler, hostname string, port int32) {
	t.Helper()
	appearanceReadUntil(t, watcher, func(p protocol.Packet) bool {
		if p.ID == server.LatestVersion().IDs.PlayTransfer {
			t.Fatal("non-target operator received a Transfer packet")
		}
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if !ok || key != "commands.transfer.success.single" {
			return false
		}
		if len(args) != 3 || componentPlain(args[0]) != traveler ||
			unwrapComponentArgument(args[1]) != hostname || unwrapComponentArgument(args[2]) != port {
			t.Fatalf("transfer command result %q %v, want %s to %s:%d", key, args, traveler, hostname, port)
		}
		t.Logf("source operator got %s for %s to %s:%d", key, traveler, hostname, port)
		return true
	})
}

func readTransferDestination(t *testing.T, client playSession, hostname string, port int32) string {
	t.Helper()
	var address string
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.LatestVersion().IDs.PlayTransfer {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		host, hostErr := r.String()
		gotPort, portErr := r.VarInt()
		if hostErr != nil || portErr != nil || r.Remaining() != 0 || host != hostname || gotPort != port {
			t.Fatalf("Transfer = %q:%d, errors %v/%v, trailing %d, want %s:%d",
				host, gotPort, hostErr, portErr, r.Remaining(), hostname, port)
		}
		address = net.JoinHostPort(host, strconv.Itoa(int(gotPort)))
		t.Logf("traveler received Play Transfer to %s, body %x", address, p.Data)
		return true
	})
	return address
}

func joinTransferredPlay(t *testing.T, address, name string) playSession {
	t.Helper()
	conn, pr, pw := loginStartIntent(t, address, name, server.NextTransfer)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	uuid, gotName := readLoginSuccess(t, pr, pw, "transfer destination")
	if want := offlineUUIDBlackbox(name); gotName != name || uuid != want {
		t.Fatalf("transfer destination Login Success = %s %x, want %s %x", gotName, uuid, name, want)
	}
	finishPlayLogin(t, address, pr, pw, 2)
	client := playSession{conn: conn, pr: pr, pw: pw}
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		return p.ID == server.IDPlayJoinGame
	})
	awaitPlayReadyBlackbox(t, "transfer destination", conn, pr, pw)
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	t.Logf("received Transfer-intent Login Success %s %x and completed destination Play admission", gotName, uuid)
	return client
}

func witnessTransferRetirement(t *testing.T, watcher playSession, uuid [16]byte) {
	t.Helper()
	appearanceReadUntil(t, watcher, func(p protocol.Packet) bool {
		if p.ID == server.LatestVersion().IDs.PlayTransfer {
			t.Fatal("non-target operator received a Transfer packet")
		}
		if p.ID != server.IDPlayPlayerInfoRemove {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		count, err := r.VarInt()
		if err != nil || count <= 0 || int64(count)*16 != int64(r.Remaining()) {
			t.Fatalf("source Player Info Remove count = %d, payload size %d, error %v", count, r.Remaining(), err)
		}
		var matched bool
		for range count {
			removed, err := r.UUID()
			if err != nil {
				t.Fatalf("source Player Info Remove UUID: %v", err)
			}
			matched = matched || removed == uuid
		}
		if !matched {
			return false
		}
		if count != 1 {
			t.Fatalf("source Player Info Remove for traveler %x has %d rows, want 1", uuid, count)
		}
		t.Logf("source watcher stream retired traveler %x, body %x", uuid, p.Data)
		return true
	})
}

func TestCommandTransferHandoffParity(t *testing.T) {
	const operator, nativeTraveler, goTraveler = "TransferWitness", "NativeTraveler", "GoTraveler"
	targets := requireBlackboxFiles(t, map[string]string{
		"accepts-transfers": "true", "view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(operator, nativeTraveler, goTraveler)}, func(s *server.Server) {
		s.AcceptsTransfers = true
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		for _, name := range []string{operator, nativeTraveler, goTraveler} {
			s.SetOpLevel(name, 4)
		}
	})
	defer targets.cleanup()
	type endpoint struct {
		addr, block, marker string
	}
	vanilla := endpoint{targets.vanilla, "minecraft:emerald_block", "java-transfer-destination"}
	goServer := endpoint{targets.mcgo, "minecraft:gold_block", "go-transfer-destination"}
	for _, target := range []endpoint{vanilla, goServer} {
		operatorClient, _ := appearanceJoin(t, target.addr, operator, appearanceSettings(0, 1), nil, nil)
		sendCommand(t, operatorClient.pw, "setblock 3 70 3 "+target.block)
		witnessTransferMarker(t, operatorClient, target.block, target.marker+"-seeded")
		if err := operatorClient.conn.Close(); err != nil {
			t.Fatal(err)
		}
	}

	for _, leg := range []struct {
		name, traveler string
		source, target endpoint
	}{
		{"vanilla-to-mc-go", nativeTraveler, vanilla, goServer},
		{"mc-go-to-vanilla", goTraveler, goServer, vanilla},
	} {
		t.Run(leg.name, func(t *testing.T) {
			watcher, _ := appearanceJoin(t, leg.source.addr, operator, appearanceSettings(0, 1), nil, nil)
			witnessTransferMarker(t, watcher, leg.source.block, leg.source.marker+"-source")
			subject, _ := appearanceJoin(t, leg.source.addr, leg.traveler, appearanceSettings(0, 1), nil, nil)
			appearanceFence(t, subject, "transfer-source-admitted", nil)
			var adds []tabListRow
			appearanceFence(t, watcher, "transfer-source-listed", func(p protocol.Packet) {
				adds = append(adds, fullTabListRows(t, p)...)
			})
			checkTabListMode(t, "source add", leg.traveler, adds, server.GameModeCreative)

			host, portText, err := net.SplitHostPort(leg.target.addr)
			if err != nil {
				t.Fatal(err)
			}
			port, err := strconv.ParseInt(portText, 10, 32)
			if err != nil {
				t.Fatal(err)
			}
			sendCommand(t, watcher.pw, fmt.Sprintf("transfer %s %d %s", host, port, leg.traveler))
			witnessTransferCommand(t, watcher, leg.traveler, host, int32(port))
			destination := readTransferDestination(t, subject, host, int32(port))
			if err := subject.conn.Close(); err != nil {
				t.Fatal(err)
			}
			arrival := joinTransferredPlay(t, destination, leg.traveler)
			witnessTransferMarker(t, arrival, leg.target.block, leg.target.marker)
			t.Logf("arrival saw destination-only %s marker", leg.target.block)
			witnessTransferRetirement(t, watcher, offlineUUIDBlackbox(leg.traveler))
		})
	}
}
