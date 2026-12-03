package blackbox

import (
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func readTabLatencyWatcherUntil(t *testing.T, watcher playSession, match func(protocol.Packet) bool) {
	t.Helper()
	for {
		p, err := watcher.pr.ReadPacket()
		if err != nil {
			t.Fatalf("watcher latency stream: %v", err)
		}
		switch p.ID {
		case server.IDPlayDisconnect:
			t.Fatalf("watcher disconnected: %s", chatTextBlackbox(t, p.Data))
		case server.IDPlaySyncPos:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatalf("watcher teleport: %v", err)
			}
			appearanceWrite(t, watcher, server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
		}
		// A watcher challenge is visible to the probe and is echoed only by
		// its explicit send. Acknowledge ordinary chunk batches as usual.
		if p.ID != server.IDPlayKeepAliveCB && answerLiveness(t, watcher, p) {
			continue
		}
		if match(p) {
			return
		}
	}
}

func fullTabLatency(t *testing.T, name string, rows []tabListRow) int32 {
	t.Helper()
	uuid := offlineUUIDBlackbox(name)
	var values []int32
	for _, row := range rows {
		if row.uuid != uuid {
			continue
		}
		if row.name != name {
			t.Fatalf("full row for UUID %x has name %q, want %q", uuid, row.name, name)
		}
		values = append(values, row.latency)
	}
	if len(values) != 1 {
		t.Fatalf("full rows for %s %x contain latency values %v, want one row", name, uuid, values)
	}
	return values[0]
}

func measureTabLatencyWatcher(t *testing.T, addr, name string) (playSession, int32) {
	t.Helper()
	conn, pr, pw := joinPlayQuietView(t, addr, name, 2)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	watcher := playSession{conn: conn, pr: pr, pw: pw}
	var challenge []byte
	var rows []tabListRow
	captureStartup := func(p protocol.Packet) {
		rows = append(rows, fullTabListRows(t, p)...)
		if p.ID == server.IDPlayKeepAliveCB {
			if len(p.Data) != 8 {
				t.Fatalf("watcher keepalive challenge has %d bytes, want 8", len(p.Data))
			}
			challenge = p.Data
		}
	}
	var entityID int32
	readTabLatencyWatcherUntil(t, watcher, func(p protocol.Packet) bool {
		captureStartup(p)
		switch p.ID {
		case server.IDPlayJoinGame:
			var err error
			entityID, err = protocol.NewPacketReader(p.Data).Int()
			if err != nil || entityID == 0 {
				t.Fatalf("watcher Join Game entity %d: %v", entityID, err)
			}
		case server.IDPlayUpdateAttributes:
			id, err := protocol.NewPacketReader(p.Data).VarInt()
			return err == nil && entityID != 0 && id == entityID
		}
		return false
	})
	appearanceWrite(t, watcher, server.IDPlayPlayerLoadedSB, nil)
	sendCommand(t, watcher.pw, `tellraw @s "latency-watcher-admitted"`)
	readTabLatencyWatcherUntil(t, watcher, func(p protocol.Packet) bool {
		captureStartup(p)
		return p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == "latency-watcher-admitted"
	})
	unmeasured := fullTabLatency(t, name, rows)
	t.Logf("%s full latency before the probe echo = %d", name, unmeasured)
	if unmeasured > 0 {
		t.Fatal("watcher already had a positive latency before the probe echo")
	}
	if challenge == nil {
		readTabLatencyWatcherUntil(t, watcher, func(p protocol.Packet) bool {
			captureStartup(p)
			return challenge != nil
		})
	}
	// Seed a positive measurement. The comparison uses the server's typed
	// measured value and places no constraint on the actual elapsed delay.
	time.Sleep(350 * time.Millisecond)
	appearanceWrite(t, watcher, server.IDPlayKeepAliveSB, challenge)
	sendCommand(t, watcher.pw, `tellraw @s "latency-watcher-echoed"`)
	uuid := offlineUUIDBlackbox(name)
	var latest int32
	var echoed bool
	readTabLatencyWatcherUntil(t, watcher, func(p protocol.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == "latency-watcher-echoed" {
			echoed = true
		}
		if actions, rows := readTabListRows(t, p); actions == tabListUpdateLatency {
			for _, row := range rows {
				if row.uuid == uuid {
					latest = row.latency
				}
			}
		}
		return echoed && latest > 0
	})
	t.Logf("%s %x live UPDATE_LATENCY = %d after the exact keepalive echo", name, uuid, latest)
	return watcher, latest
}

func TestPlayerInfoLatencyReplayParity(t *testing.T) {
	const watcherName, arrivalName = "LatencyWatcher", "LatencyArrival"
	targets := requireBlackboxFiles(t, map[string]string{
		"view-distance": "2", "simulation-distance": "2",
	}, map[string]string{"ops.json": opsJSONFor(watcherName, arrivalName)}, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			watcher, want := measureTabLatencyWatcher(t, target.addr, watcherName)
			var rows []tabListRow
			observe := func(p protocol.Packet) {
				rows = append(rows, fullTabListRows(t, p)...)
			}
			arrival, _ := appearanceJoin(t, target.addr, arrivalName, appearanceSettings(0, 1), nil, func(_ int32, p protocol.Packet) {
				observe(p)
			})
			appearanceFence(t, arrival, "latency-arrival-admitted", observe)
			t.Logf("arrival own full latency = %d", fullTabLatency(t, arrivalName, rows))
			got := fullTabLatency(t, watcherName, rows)
			t.Logf("arrival replay of watcher full latency = %d, live wire receipt = %d", got, want)
			if got != want {
				t.Errorf("arrival replay of watcher full latency = %d, want live wire receipt %d", got, want)
			}
			// A new watcher echo could change the live measurement and hide a
			// mismatch. Keep the same input through this liveness receipt.
			sendCommand(t, watcher.pw, `tellraw @s "latency-watcher-still-admitted"`)
			readTabLatencyWatcherUntil(t, watcher, func(p protocol.Packet) bool {
				return p.ID == server.IDPlaySystemChatCB && chatTextBlackbox(t, p.Data) == "latency-watcher-still-admitted"
			})
		})
	}
}
