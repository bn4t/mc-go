package blackbox

import (
	"bytes"
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestGoCookieTransferHandoff(t *testing.T) {
	const operator, traveler, key = "CookieTransferOp", "CookieTraveler", "mcgo:transfer_cookie"
	value := []byte{0x00, 0x54, 0xff, 0x26}
	wantProfile := player.Profile{Name: traveler, UUID: offlineUUIDBlackbox(traveler)}
	var source *server.Server
	sourceAddr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		source = s
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.OpsRequired = true
		s.SetOpLevel(operator, 4)
	})
	type selection struct {
		profile player.Profile
		id      player.ID
		receipt <-chan server.JavaCookieResult
	}
	selected := make(chan selection, 1)
	destinationAddr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.AcceptsTransfers = true
		s.NetworkCompressionThreshold = 0
		s.SelectLoginJavaCookie = func(profile player.Profile, id player.ID, receipt <-chan server.JavaCookieResult) (string, bool) {
			if profile.Name != traveler {
				return "", false
			}
			selected <- selection{profile: profile, id: id, receipt: receipt}
			return key, true
		}
	})
	watcher, _ := appearanceJoin(t, sourceAddr, operator, appearanceSettings(0, 1), nil, nil)
	subject, _ := appearanceJoin(t, sourceAddr, traveler, appearanceSettings(0, 1), nil, nil)
	var adds []tabListRow
	appearanceFence(t, watcher, "cookie-transfer-source-listed", func(p protocol.Packet) {
		adds = append(adds, fullTabListRows(t, p)...)
	})
	checkTabListMode(t, "source add", traveler, adds, server.GameModeCreative)

	cookies := make(map[string][]byte)
	if err := source.StoreJavaCookie(traveler, key, value); err != nil {
		t.Fatal(err)
	}
	appearanceReadUntil(t, subject, func(p protocol.Packet) bool {
		if p.ID != server.LatestVersion().IDs.PlayStoreCookie {
			return false
		}
		r := protocol.NewPacketReader(p.Data)
		storedKey, err := r.String()
		if err != nil || storedKey != key {
			t.Fatalf("source Play Store Cookie key = %q, error %v, want %q", storedKey, err, key)
		}
		size, err := r.VarInt()
		if err != nil || size != int32(len(value)) || int(size) != r.Remaining() {
			t.Fatalf("source Play Store Cookie length = %d, error %v, remaining %d", size, err, r.Remaining())
		}
		stored, err := r.Read(int(size))
		if err != nil || !bytes.Equal(stored, value) {
			t.Fatalf("source Play Store Cookie bytes = %x, error %v, want %x", stored, err, value)
		}
		cookies[storedKey] = stored
		t.Logf("scripted client received source Play Store Cookie body %x", p.Data)
		return true
	})

	host, portText, err := net.SplitHostPort(destinationAddr)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.ParseInt(portText, 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	sendCommand(t, watcher.pw, fmt.Sprintf("transfer %s %d %s", host, port, traveler))
	witnessTransferCommand(t, watcher, traveler, host, int32(port))
	destination := readTransferDestination(t, subject, host, int32(port))
	if err := subject.conn.Close(); err != nil {
		t.Fatal(err)
	}
	witnessTransferRetirement(t, watcher, wantProfile.UUID)
	if count := source.OnlineCount(); count != 1 {
		t.Fatalf("source online count after transfer = %d, want only the watcher", count)
	}

	conn, pr, pw := loginStartIntent(t, destination, traveler, server.NextTransfer)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	requested := readLoginCookieRequest(t, pr, key)
	stored, present := cookies[requested]
	if !present {
		t.Fatalf("scripted client has no cookie for destination request %q", requested)
	}
	var response protocol.Buffer
	response.String(requested)
	response.Bool(present)
	response.VarInt(int32(len(stored)))
	response.Raw(stored)
	arrival := playSession{conn: conn, pr: pr, pw: pw}
	appearanceWrite(t, arrival, server.IDLoginCookieResponse, response.Bytes())
	t.Logf("scripted client sent destination Login Cookie Response body %x", response.Bytes())
	var request selection
	select {
	case request = <-selected:
	default:
		t.Fatal("destination cookie request had no corresponding Login selection")
	}
	if request.profile != wantProfile || request.id == (player.ID{}) {
		t.Fatalf("destination Login selection = %v with admission %x, want %v", request.profile, request.id, wantProfile)
	}
	if result := awaitJavaCookieResult(t, request.receipt); result.Err != nil || !result.Present || !bytes.Equal(result.Data, value) {
		t.Fatalf("destination Login cookie result = %+v, want present %x", result, value)
	}

	compression, err := pr.ReadPacket()
	if err != nil || compression.ID != server.IDLoginSetCompression {
		t.Fatalf("destination post-cookie Login packet = %#x, error %v, want Set Compression", compression.ID, err)
	}
	r := protocol.NewPacketReader(compression.Data)
	threshold, err := r.VarInt()
	if err != nil || threshold != 0 || r.Remaining() != 0 {
		t.Fatalf("destination compression threshold = %d, error %v, trailing %d", threshold, err, r.Remaining())
	}
	pr.SetThreshold(threshold)
	pw.SetThreshold(threshold)
	uuid, name := readLoginSuccess(t, pr, pw, destination)
	if (player.Profile{Name: name, UUID: uuid}) != wantProfile {
		t.Fatalf("destination Login Success = %s %x, want %v", name, uuid, wantProfile)
	}
	finishPlayLogin(t, destination, pr, pw, 2)
	appearanceReadUntil(t, arrival, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayJoinGame {
			return false
		}
		entity, err := protocol.NewPacketReader(p.Data).Int()
		if err != nil || entity == 0 {
			t.Fatalf("destination Play Join Game entity = %d, error %v", entity, err)
		}
		t.Logf("Transfer-intent Login Success %s %x followed by Play Join Game entity %d", name, uuid, entity)
		return true
	})
	awaitPlayReadyBlackbox(t, "cookie transfer destination", conn, pr, pw)
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	appearanceFence(t, arrival, "cookie-transfer-destination-ready", nil)
}
