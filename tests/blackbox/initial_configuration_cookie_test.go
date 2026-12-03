package blackbox

import (
	"bytes"
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"mc-go/api/player"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func openInitialCookieConfiguration(t *testing.T, addr, name string) (net.Conn, playSession, player.Profile) {
	t.Helper()
	conn, pr, pw := loginStart(t, addr, name)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}
	uuid, gotName := readLoginSuccess(t, pr, pw, addr)
	if want := offlineUUIDBlackbox(name); gotName != name || uuid != want {
		t.Fatalf("Login Success = %s %x, want %s %x", gotName, uuid, name, want)
	}
	client := playSession{conn: conn, pr: pr, pw: pw}
	appearanceWrite(t, client, server.IDLoginAcknowledged, nil)
	appearanceWrite(t, client, server.IDConfigClientInformation, localizedClientInformationBody("en_us", 2))
	scanConfigForKnownPacks(t, addr, pr)
	sendKnownPacks(t, pw, "26.2")

	var registry bool
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch p.ID {
		case server.IDConfigKeepAliveCB:
			if len(p.Data) != 8 {
				t.Fatalf("Configuration Keep Alive body %x, want one long", p.Data)
			}
			appearanceWrite(t, client, server.IDConfigKeepAliveSB, p.Data)
		case server.IDConfigRegistryData:
			registry = true
		case server.IDConfigUpdateTags:
			if !registry {
				t.Fatal("Configuration tags preceded registry data")
			}
			return conn, client, player.Profile{Name: gotName, UUID: uuid}
		default:
			t.Fatalf("unexpected Configuration packet %#x before tags", p.ID)
		}
	}
}

func acceptInitialCookieConfigurationTasks(t *testing.T, client playSession, wantConduct string, waitForKeepAlive bool) {
	t.Helper()
	conduct := readCookieConfigPacket(t, client, server.IDConfigCodeOfConduct)
	r := protocol.NewPacketReader(conduct.Data)
	text, err := r.String()
	if err != nil || text != wantConduct || r.Remaining() != 0 {
		t.Fatalf("Configuration Code of Conduct = %q, trailing %d, error %v", text, r.Remaining(), err)
	}
	if waitForKeepAlive {
		readCookieConfigPacket(t, client, server.IDConfigKeepAliveCB)
	}
	appearanceWrite(t, client, server.IDConfigAcceptCodeOfConduct, nil)
	pack := readCookieConfigPacket(t, client, server.IDConfigResourcePackPush)
	r = protocol.NewPacketReader(pack.Data)
	id, idErr := r.UUID()
	url, urlErr := r.String()
	hash, hashErr := r.String()
	required, requiredErr := r.Bool()
	prompt, promptErr := r.Bool()
	if err := errors.Join(idErr, urlErr, hashErr, requiredErr, promptErr); err != nil {
		t.Fatal(err)
	}
	if server.DashUUID(id) != resourcePackDerivedID || url != resourcePackProbeURL ||
		hash != resourcePackProbeSHA1 || !required || prompt || r.Remaining() != 0 {
		t.Fatalf("Configuration Resource Pack Push body = %x", pack.Data)
	}
	sendPackAction(t, client.pw, id, resourcePackAccepted)
	sendPackAction(t, client.pw, id, resourcePackDownloaded)
	if waitForKeepAlive {
		readCookieConfigPacket(t, client, server.IDConfigKeepAliveCB)
	}
	sendPackAction(t, client.pw, id, resourcePackLoaded)
}

func finishInitialCookieJoin(t *testing.T, conn net.Conn, client playSession) {
	t.Helper()
	finish := readCookieConfigPacket(t, client, server.IDConfigFinish)
	if len(finish.Data) != 0 {
		t.Fatalf("Finish Configuration body = %x, want empty", finish.Data)
	}
	appearanceWrite(t, client, server.IDConfigFinishAck, nil)
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayJoinGame {
			return false
		}
		entity, err := protocol.NewPacketReader(p.Data).Int()
		if err != nil || entity == 0 {
			t.Fatalf("Play Join Game entity = %d, error %v", entity, err)
		}
		t.Logf("received same-socket Play Join Game entity %d", entity)
		return true
	})
	awaitPlayReadyBlackbox(t, "initial cookie Play admission", conn, client.pr, client.pw)
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var ping protocol.Buffer
	ping.Long(0x5eedc017)
	appearanceWrite(t, client, server.IDPlayPingRequestSB, ping.Bytes())
	appearanceReadUntil(t, client, func(p protocol.Packet) bool {
		if p.ID != server.IDPlayPongResponseCB {
			return false
		}
		if !bytes.Equal(p.Data, ping.Bytes()) {
			t.Fatalf("same-socket Play Pong = %x, want %x", p.Data, ping.Bytes())
		}
		t.Logf("received same-socket Play Pong body %x", p.Data)
		return true
	})
}

func TestInitialConfigurationCookieExchange(t *testing.T) {
	t.Run("nil-selector", func(t *testing.T) {
		addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
			s.ViewDistance, s.SimulationDistance = 2, 2
		})
		conn, client, _ := openInitialCookieConfiguration(t, addr, "InitialCookieNil")
		finishInitialCookieJoin(t, conn, client)
	})

	const key, conduct = "mcgo:initial_cookie", "Read the server rules."
	data := []byte{0x00, 0x49, 0xff, 0x31}
	plans := map[string]*server.InitialJavaCookiePlan{
		"InitCookieAbsent": {Key: key},
		"InitCookieStored": {Key: key, Store: data},
	}
	type selection struct {
		profile player.Profile
		id      player.ID
		receipt <-chan server.JavaCookieResult
	}
	selections := make(chan selection, 3)
	settings := "enable-code-of-conduct=true\nrequire-resource-pack=true\nresource-pack=" + resourcePackProbeURL +
		"\nresource-pack-sha1=" + resourcePackProbeSHA1 + "\n"
	apply := blackboxPropertiesWithFiles(t, settings, map[string]string{"codeofconduct/en_us.txt": conduct + "\n"})
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		apply(s)
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveEvery = 250 * time.Millisecond
		s.SelectInitialJavaCookie = func(profile player.Profile, id player.ID, receipt <-chan server.JavaCookieResult) *server.InitialJavaCookiePlan {
			selections <- selection{profile: profile, id: id, receipt: receipt}
			return plans[profile.Name]
		}
	})
	seen := make(map[player.ID]bool)
	readSelection := func(t *testing.T, want player.Profile) <-chan server.JavaCookieResult {
		t.Helper()
		select {
		case selected := <-selections:
			if selected.profile != want || selected.id == (player.ID{}) || seen[selected.id] {
				t.Fatalf("initial cookie selection = %v with admission %x, want profile %v and a fresh admission",
					selected.profile, selected.id, want)
			}
			seen[selected.id] = true
			return selected.receipt
		case <-time.After(20 * time.Second):
			t.Fatal("timed out waiting for the initial cookie selection")
			return nil
		}
	}
	t.Run("declined-plan", func(t *testing.T) {
		conn, client, profile := openInitialCookieConfiguration(t, addr, "InitCookieSkip")
		acceptInitialCookieConfigurationTasks(t, client, conduct, false)
		finishInitialCookieJoin(t, conn, client)
		receipt := readSelection(t, profile)
		select {
		case result, open := <-receipt:
			if open {
				t.Fatalf("declined plan returned a cookie result %+v", result)
			}
		default:
			t.Fatal("declined plan left its receipt open")
		}
	})

	for _, name := range []string{"InitCookieAbsent", "InitCookieStored"} {
		t.Run(name, func(t *testing.T) {
			plan := plans[name]
			conn, client, profile := openInitialCookieConfiguration(t, addr, name)
			acceptInitialCookieConfigurationTasks(t, client, conduct, plan.Store != nil)
			var stored []byte
			if plan.Store != nil {
				stored = readConfigurationCookieStore(t, client, key, plan.Store)
			}
			requested := readConfigurationCookieRequest(t, client, key)
			receipt := readSelection(t, profile)
			readCookieConfigPacket(t, client, server.IDConfigKeepAliveCB)
			sendConfigurationCookieResponse(t, client, requested, stored, stored != nil)
			result := awaitJavaCookieResult(t, receipt)
			if result.Err != nil || result.Present != (plan.Store != nil) || !bytes.Equal(result.Data, plan.Store) {
				t.Fatalf("initial cookie result = %+v, want present %t with bytes %x", result, plan.Store != nil, plan.Store)
			}
			finishInitialCookieJoin(t, conn, client)
		})
	}
}

func TestInitialConfigurationCookieDeadline(t *testing.T) {
	const key = "mcgo:initial_timeout"
	receipts := make(chan (<-chan server.JavaCookieResult), 1)
	apply := blackboxPropertiesWithFiles(t, "enable-code-of-conduct=true\n",
		map[string]string{"codeofconduct/en_us.txt": "Read the server rules.\n"})
	addr := requireMcGoOnlyCfg(t, func(s *server.Server) {
		apply(s)
		s.ViewDistance, s.SimulationDistance = 2, 2
		s.KeepAliveEvery = 12 * time.Second
		s.KeepAliveTimeout = 4 * time.Second
		s.SelectInitialJavaCookie = func(_ player.Profile, _ player.ID, receipt <-chan server.JavaCookieResult) *server.InitialJavaCookiePlan {
			receipts <- receipt
			return &server.InitialJavaCookiePlan{Key: key}
		}
	})
	conn, client, _ := openInitialCookieConfiguration(t, addr, "InitCookieWait")
	readCookieConfigPacket(t, client, server.IDConfigCodeOfConduct)
	challenge, err := client.pr.ReadPacket()
	if err != nil || challenge.ID != server.IDConfigKeepAliveCB || len(challenge.Data) != 8 {
		t.Fatalf("Configuration Keep Alive before conduct acceptance = %#x %x, error %v", challenge.ID, challenge.Data, err)
	}
	appearanceWrite(t, client, server.IDConfigAcceptCodeOfConduct, nil)
	readConfigurationCookieRequest(t, client, key)
	appearanceWrite(t, client, server.IDConfigKeepAliveSB, challenge.Data)
	t.Logf("echoed Configuration Keep Alive body %x with the cookie request pending", challenge.Data)

	// The cookie deadline must wake the reader before its next keepalive.
	if err := conn.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	expectConfigurationDisconnect(t, client.pr, "disconnect.timeout")
	t.Log("received Configuration Disconnect disconnect.timeout followed by EOF")
	select {
	case receipt := <-receipts:
		result := awaitJavaCookieResult(t, receipt)
		if !errors.Is(result.Err, context.DeadlineExceeded) || result.Present || result.Data != nil {
			t.Fatalf("initial cookie timeout result = %+v, want deadline exceeded", result)
		}
		t.Logf("initial cookie result completed with %v", result.Err)
	default:
		t.Fatal("missing initial cookie exchange receipt")
	}
}
