package blackbox

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func expectReentryQuery(t *testing.T, addr, phase string, sid uint32, tcpPort int, names []string) {
	t.Helper()
	conn := openQuery(t, addr)
	defer conn.Close()
	token, challenge := requestQueryChallenge(t, conn, sid)
	basic := queryReply(t, conn, queryStatPkt(int32(sid), token, false), 0, sid)
	full := queryReply(t, conn, queryStatPkt(int32(sid), token, true), 0, sid)
	basicStats, fullStats := decodeBasicQuery(t, basic[5:]), decodeFullQuery(t, full[5:])
	t.Logf("Query phase=%s Basic=%d/%d TCP=%d Full=%d/%d TCP=%d roster=%q", phase,
		basicStats.online, basicStats.max, basicStats.port, fullStats.online, fullStats.max, fullStats.port, fullStats.names)
	t.Logf("Query phase=%s challenge=%x basic=%x full=%x", phase, challenge, basic, full)
	want := queryStats{online: len(names), max: 3, port: tcpPort}
	if basicStats.online != want.online || basicStats.max != want.max || basicStats.port != want.port ||
		fullStats.online != want.online || fullStats.max != want.max || fullStats.port != want.port ||
		!slices.Equal(fullStats.names, names) {
		t.Fatalf("Query phase=%s want Basic and Full %d/%d TCP=%d, Full roster=%q",
			phase, want.online, want.max, want.port, names)
	}
}

func readQueryReentryHold(peer playSession, ready chan<- struct{}) error {
	for {
		p, err := peer.pr.ReadPacket()
		if err != nil {
			return err
		}
		switch p.ID {
		case server.IDConfigKeepAliveCB:
			if len(p.Data) != 8 {
				return fmt.Errorf("Configuration Keep Alive body %x", p.Data)
			}
			if err := peer.pw.WritePacket(server.IDConfigKeepAliveSB, p.Data); err != nil {
				return err
			}
			select {
			case ready <- struct{}{}:
			default:
			}
		case 0x05: // Configuration Ping.
			if len(p.Data) != 4 {
				return fmt.Errorf("Configuration Ping body %x", p.Data)
			}
			if err := peer.pw.WritePacket(server.IDConfigPongSB, p.Data); err != nil {
				return err
			}
		case server.IDConfigFinish:
			if len(p.Data) != 0 {
				return fmt.Errorf("Finish Configuration body %x", p.Data)
			}
			return nil
		default:
			return fmt.Errorf("unexpected held Configuration packet %#x %x", p.ID, p.Data)
		}
	}
}

func TestConfigurationHoldQueryParity(t *testing.T) {
	const actor, watcher, guest = "QueryHoldActor", "QueryHoldWatch", "QueryHoldGuest"
	jar := blackboxJar(t)
	t.Run("vanilla", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		queryPort := freeQueryPort(t)
		t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
			" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
		addr, console, wait := vanillaConsole(t, jar, port, map[string]string{
			"view-distance": "2", "simulation-distance": "2", "max-players": "3",
			"enable-query": "true", "query.port": strconv.Itoa(queryPort),
		}, map[string]string{"ops.json": opsJSONFor(actor, watcher, guest)}, "")
		defer func() {
			console("stop")
			if code := wait(); code != 0 {
				t.Errorf("vanilla stop exit %d", code)
			}
		}()
		runReentryQueryParity(t, addr, fmt.Sprintf("127.0.0.1:%d", queryPort), actor, watcher, guest, func() {
			console("debugconfig config " + actor)
		}, func(uuid [16]byte) {
			console("debugconfig unconfig " + server.DashUUID(uuid))
		})
	})
	t.Run("mc-go", func(t *testing.T) {
		port, ok := freePort()
		if !ok {
			t.Skip("loopback binds blocked")
		}
		queryAddr := fmt.Sprintf("127.0.0.1:%d", freeQueryPort(t))
		var backend *server.Server
		addr := startMcGoCfg(t, port, func(s *server.Server) {
			backend = s
			s.ViewDistance, s.SimulationDistance, s.MaxPlayers = 2, 2, 3
			s.EnableQuery, s.QueryAddr = true, queryAddr
			s.KeepAliveEvery = 2 * time.Second
		})
		runReentryQueryParity(t, addr, queryAddr, actor, watcher, guest, func() {
			if !backend.BeginJavaReconfiguration(actor) {
				t.Fatal("Go declined the Configuration hold")
			}
		}, func(uuid [16]byte) {
			if !backend.FinishJavaReconfiguration(uuid) {
				t.Fatal("Go declined return from Configuration")
			}
		})
	})
}

func runReentryQueryParity(t *testing.T, addr, queryAddr, actorName, watcherName, guestName string, begin func(), finish func([16]byte)) {
	t.Helper()
	tcpPort := queryTCPPort(t, addr)
	var lastFull time.Time
	var sid uint32 = 0x51485200
	sample := func(phase string, names ...string) {
		// Allow the prior Java Full response cache to expire while the
		// current phase remains stable.
		if wait := time.Until(lastFull.Add(6 * time.Second)); wait > 0 {
			time.Sleep(wait)
		}
		sid++
		expectReentryQuery(t, queryAddr, phase, sid, tcpPort, names)
		lastFull = time.Now()
	}
	info := appearanceSettings(0x7f, 1)
	watcher, _ := appearanceJoin(t, addr, watcherName, info, nil, nil)
	actor, oldEntity := appearanceJoin(t, addr, actorName, info, nil, nil)
	appearanceFence(t, actor, "query-actor-play-before", nil)
	appearanceFence(t, watcher, "query-watcher-play-before", nil)
	sample("before", watcherName, actorName)

	begin()
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayStartConfiguration {
			return false
		}
		if len(p.Data) != 0 {
			t.Fatalf("Start Configuration body %x", p.Data)
		}
		return true
	})
	appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
	ready, done := make(chan struct{}, 1), make(chan error, 1)
	go func() { done <- readQueryReentryHold(actor, ready) }()
	select {
	case <-ready:
		t.Log("actor acknowledged the hold and echoed a Configuration keepalive")
	case err := <-done:
		t.Fatalf("hold ended before its keepalive: %v", err)
	case <-time.After(35 * time.Second):
		t.Fatal("no Configuration keepalive during hold")
	}
	appearanceFence(t, watcher, "query-watcher-held", nil)
	sample("held", watcherName)

	guest, _ := appearanceJoin(t, addr, guestName, info, nil, nil)
	visibilityPing(t, guest, 5501, nil)
	appearanceFence(t, watcher, "query-watcher-guest-play", nil)
	sample("held-guest-play", watcherName, guestName)

	finish(offlineUUIDBlackbox(actorName))
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("return from held Configuration: %v", err)
		}
	case <-time.After(35 * time.Second):
		t.Fatal("no Finish Configuration after return request")
	}
	appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
	var afterEntity int32
	var positioned bool
	appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlayJoinGame:
			entity, err := r.Int()
			if err != nil || entity <= 0 || entity == oldEntity {
				t.Fatalf("resumed Join Game entity %d, original %d, error %v", entity, oldEntity, err)
			}
			afterEntity = entity
		case server.IDPlaySyncPos:
			_, _, _, positioned = resolveSinkTeleport(p.Data, [3]float64{}, [3]bool{})
			if !positioned {
				t.Fatalf("resumed Sync Position body %x", p.Data)
			}
		case server.IDPlayUpdateAttributes:
			entity, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			return positioned && afterEntity != 0 && entity == afterEntity
		}
		return false
	})
	appearanceWrite(t, actor, server.IDPlayPlayerLoadedSB, nil)
	visibilityPing(t, actor, 5502, nil)
	appearanceFence(t, watcher, "query-watcher-actor-returned", nil)
	t.Logf("actor acknowledged Finish Configuration and reached Play as entity %d", afterEntity)
	sample("returned", watcherName, guestName, actorName)
}
