package blackbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type statusSampleJSON struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

type statusJSON struct {
	Version struct {
		Name     string `json:"name"`
		Protocol int    `json:"protocol"`
	} `json:"version"`
	Players struct {
		Max    int                `json:"max"`
		Online int                `json:"online"`
		Sample []statusSampleJSON `json:"sample"`
	} `json:"players"`
	Description any `json:"description"`
}

func fetchStatus(t *testing.T, addr string) statusJSON {
	t.Helper()
	js := fetchStatusBody(t, addr)
	var v statusJSON
	if err := json.Unmarshal([]byte(js), &v); err != nil {
		t.Fatalf("%s: bad status json %q: %v", addr, js, err)
	}
	return v
}

func fetchStatusBody(t *testing.T, addr string) string {
	t.Helper()
	c, pr, pw := client(t, addr)
	defer c.Close()
	if err := handshake(pw, server.NextStatus); err != nil {
		t.Fatal(err)
	}
	if err := pw.WritePacket(server.IDStatusRequest, nil); err != nil {
		t.Fatal(err)
	}
	return readStatusResponseBody(t, pr, addr)
}

func readStatusResponseBody(t *testing.T, pr *protocol.Reader, addr string) string {
	t.Helper()
	resp, err := pr.ReadPacket()
	if err != nil || resp.ID != server.IDStatusResponse {
		t.Fatalf("%s: status resp = %#x, err %v", addr, resp.ID, err)
	}
	r := protocol.NewPacketReader(resp.Data)
	size, err := r.VarInt()
	if err != nil || size < 0 || int(size) != r.Remaining() {
		t.Fatalf("%s: status string length %d, remaining %d: %v", addr, size, r.Remaining(), err)
	}
	js, err := r.Read(int(size))
	if err != nil || !utf8.Valid(js) {
		t.Fatalf("%s: invalid UTF-8 status string: %v", addr, err)
	}
	return string(js)
}

func TestStatusParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	v := fetchStatus(t, tg.vanilla)
	m := fetchStatus(t, tg.mcgo)
	if v.Version.Protocol != m.Version.Protocol {
		t.Fatalf("protocol: vanilla=%d mc-go=%d", v.Version.Protocol, m.Version.Protocol)
	}
	if v.Version.Name != m.Version.Name {
		t.Fatalf("version name: vanilla=%q mc-go=%q", v.Version.Name, m.Version.Name)
	}
	if v.Players.Max != m.Players.Max {
		t.Fatalf("max players: vanilla=%d mc-go=%d", v.Players.Max, m.Players.Max)
	}
	if m.Description == nil {
		t.Fatal("mc-go status has no description")
	}
}

func TestPingEchoParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	const payload int64 = 0x123456789ABCDEF
	for _, addr := range []string{tg.vanilla, tg.mcgo} {
		c, pr, pw := client(t, addr)
		func() {
			defer c.Close()
			if err := handshake(pw, server.NextStatus); err != nil {
				t.Fatal(err)
			}
			var b protocol.Buffer
			b.Long(payload)
			if err := pw.WritePacket(server.IDPingRequest, b.Bytes()); err != nil {
				t.Fatal(err)
			}
			pong, err := pr.ReadPacket()
			if err != nil || pong.ID != server.IDPongResponse {
				t.Fatalf("%s: pong = %#x, err %v", addr, pong.ID, err)
			}
			got, err := protocol.NewPacketReader(pong.Data).Long()
			if err != nil || got != payload {
				t.Fatalf("%s: pong payload = %d, err %v", addr, got, err)
			}
		}()
	}
}

func TestStatusSessionLifecycleParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	var ping protocol.Buffer
	ping.Long(-0x123456789abcdef)
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name        string
				firstStatus bool
				id          int32
				body        []byte
				expectPong  bool
			}{
				{name: "ping first", id: server.IDPingRequest, body: ping.Bytes(), expectPong: true},
				{name: "status then ping", firstStatus: true, id: server.IDPingRequest, body: ping.Bytes(), expectPong: true},
				{name: "duplicate status", firstStatus: true, id: server.IDStatusRequest},
				{name: "nonempty status body", id: server.IDStatusRequest, body: []byte{0}},
				{name: "short ping body", id: server.IDPingRequest, body: ping.Bytes()[:7]},
				{name: "long ping body", id: server.IDPingRequest, body: append(bytes.Clone(ping.Bytes()), 0)},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					c, pr, _ := client(t, target.addr)
					defer c.Close()
					// Submit consecutive frames together so the first valid
					// reply must survive even if the next request closes the peer.
					var request bytes.Buffer
					pw := protocol.NewWriter(&request)
					if err := handshake(pw, server.NextStatus); err != nil {
						t.Fatal(err)
					}
					if scenario.firstStatus {
						if err := pw.WritePacket(server.IDStatusRequest, nil); err != nil {
							t.Fatal(err)
						}
					}
					if err := pw.WritePacket(scenario.id, scenario.body); err != nil {
						t.Fatal(err)
					}
					if n, err := c.Write(request.Bytes()); n != request.Len() || err != nil {
						t.Fatalf("wrote %d of %d request bytes, error %v", n, request.Len(), err)
					}
					if scenario.firstStatus {
						if p, err := pr.ReadPacket(); err != nil || p.ID != server.IDStatusResponse {
							t.Fatalf("first status response = %#x, error %v", p.ID, err)
						}
					}
					if scenario.expectPong {
						p, err := pr.ReadPacket()
						if err != nil || p.ID != server.IDPongResponse || !bytes.Equal(p.Data, ping.Bytes()) {
							t.Fatalf("pong = %#x %x, error %v", p.ID, p.Data, err)
						}
					}
					p, err := pr.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("expected peer close, received packet %#x with %d bytes, error %v", p.ID, len(p.Data), err)
					}
				})
			}
		})
	}
}

// readLoginSuccess skips an optional Set Compression (0x03) before the
// Login Success (0x02) vanilla sends when compression is enabled.
func readLoginSuccess(t *testing.T, pr *protocol.Reader, pw *protocol.Writer, addr string) (uuid [16]byte, name string) {
	t.Helper()
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s: login read: %v", addr, err)
		}
		if p.ID == 0x03 { // Set Compression: enable framing both ways
			th, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatalf("%s: compression threshold: %v", addr, err)
			}
			pr.SetThreshold(th)
			pw.SetThreshold(th)
			continue
		}
		if p.ID != server.IDLoginSuccess {
			t.Fatalf("%s: login resp = %#x, want success", addr, p.ID)
		}
		r := protocol.NewPacketReader(p.Data)
		uuid, err = r.UUID()
		if err != nil {
			t.Fatalf("%s: success uuid: %v", addr, err)
		}
		name, err = r.String()
		if err != nil {
			t.Fatalf("%s: success name: %v", addr, err)
		}
		props, err := r.VarInt()
		if err != nil {
			t.Fatalf("%s: success props: %v", addr, err)
		}
		for i := int32(0); i < props; i++ {
			if _, err = r.String(); err != nil {
				t.Fatalf("%s: prop name: %v", addr, err)
			}
			if _, err = r.String(); err != nil {
				t.Fatalf("%s: prop value: %v", addr, err)
			}
			signed, err := r.Bool()
			if err != nil {
				t.Fatalf("%s: prop signed: %v", addr, err)
			}
			if signed {
				if _, err = r.String(); err != nil {
					t.Fatalf("%s: prop sig: %v", addr, err)
				}
			}
		}
		// 26.2 trails the properties with a session-id UUID; without
		// it the real client kicks on decode.
		if _, err := r.UUID(); err != nil {
			t.Fatalf("%s: missing trailing session id: %v", addr, err)
		}
		if r.Remaining() != 0 {
			t.Fatalf("%s: success trailing bytes: %d", addr, r.Remaining())
		}
		return uuid, name
	}
}

func loginStart(t *testing.T, addr, name string) (c net.Conn, pr *protocol.Reader, pw *protocol.Writer) {
	t.Helper()
	return loginStartIntent(t, addr, name, server.NextLogin)
}

func loginStartIntent(t *testing.T, addr, name string, intent int32) (net.Conn, *protocol.Reader, *protocol.Writer) {
	t.Helper()
	cc, prr, pww := client(t, addr)
	if err := handshake(pww, intent); err != nil {
		t.Fatal(err)
	}
	var b protocol.Buffer
	b.String(name)
	var zero [16]byte
	b.Raw(zero[:])
	if err := pww.WritePacket(server.IDLoginStart, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	return cc, prr, pww
}

func TestLoginSuccessUUIDParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	const name = "BlackBox"
	c1, pr1, pw1 := loginStart(t, tg.vanilla, name)
	defer c1.Close()
	vUUID, vName := readLoginSuccess(t, pr1, pw1, "vanilla")

	c2, pr2, pw2 := loginStart(t, tg.mcgo, name)
	defer c2.Close()
	mUUID, mName := readLoginSuccess(t, pr2, pw2, "mc-go")

	if vName != name || mName != name {
		t.Fatalf("names: vanilla=%q mc-go=%q", vName, mName)
	}
	if vUUID != mUUID {
		t.Fatalf("offline UUID mismatch:\nvanilla=%x\nmc-go  =%x", vUUID, mUUID)
	}
}

// TestStatusSampleParity checks the anonymous and named entries for
// a player who opts out in Configuration and later opts in during Play.
func TestStatusSampleParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	probe := func(tag, addr string) []statusSampleJSON {
		// A real client sends Client Information during configuration;
		// vanilla keeps players anonymous in the sample without it.
		c, pr, pw := loginStart(t, addr, "Sampled")
		defer c.Close()
		readLoginSuccess(t, pr, pw, tag)
		if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
			t.Fatal(err)
		}
		sendInfo := func(id int32, allowListing bool) {
			sendClientInformationPacket(t, pw, id, 8, allowListing)
		}
		sendInfo(server.IDConfigClientInformation, false)
		sendKnownPacks(t, pw, "99.9-test")
		for i := 0; i < 64; i++ {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s config: %v", tag, err)
			}
			if p.ID == server.IDConfigFinish {
				break
			}
		}
		if err := pw.WritePacket(server.IDConfigFinishAck, nil); err != nil {
			t.Fatal(err)
		}
		drainToJoinBlackbox(t, tag, pr)
		var tp protocol.Buffer
		tp.VarInt(1)
		_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, tp.Bytes())
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		// Let the join burst settle so the server counts the player as
		// online for the status sample.
		drainToQuietBlackbox(t, c, pr, 500*time.Millisecond)
		v := fetchStatus(t, addr)
		wantAnonymous := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
		if v.Players.Online != 1 || len(v.Players.Sample) != 1 || v.Players.Sample[0] != wantAnonymous {
			t.Errorf("%s: want one anonymous player, got %+v", tag, v.Players)
		}
		sendInfo(server.IDPlayClientInfoSB, true)
		waitForSample := func(name string) statusJSON {
			// Vanilla can retain the previous entry until the next refresh.
			deadline := time.Now().Add(8 * time.Second)
			for {
				v := fetchStatus(t, addr)
				if len(v.Players.Sample) == 1 && v.Players.Sample[0].Name == name {
					return v
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s: status did not show %q: %+v", tag, name, v.Players)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		named := waitForSample("Sampled")
		sendInfo(server.IDPlayClientInfoSB, false)
		private := waitForSample(wantAnonymous.Name)
		if private.Players.Online != 1 || private.Players.Sample[0] != wantAnonymous {
			t.Errorf("%s: want one anonymous player after opt-out, got %+v", tag, private.Players)
		}
		return named.Players.Sample
	}

	vSample := probe("vanilla", tg.vanilla)
	mSample := probe("mc-go", tg.mcgo)
	t.Logf("vanilla sample = %+v", vSample)
	t.Logf("mc-go sample = %+v", mSample)

	find := func(sample []statusSampleJSON) (string, bool) {
		for _, e := range sample {
			if e.Name == "Sampled" {
				return e.ID, true
			}
		}
		return "", false
	}
	vID, vOK := find(vSample)
	mID, mOK := find(mSample)
	if !vOK || !mOK {
		t.Fatalf("sample missing player: vanilla=%v mc-go=%v", vSample, mSample)
	}
	// Offline-mode UUID is derived from the name, so both agree, and it
	// must be the dashed rendering (36 chars, dashes at 8/13/18/23).
	if vID != mID {
		t.Fatalf("uuid mismatch: vanilla %s mc-go %s", vID, mID)
	}
	if len(mID) != 36 || mID[8] != '-' || mID[13] != '-' || mID[18] != '-' || mID[23] != '-' {
		t.Fatalf("uuid not dashed: %q", mID)
	}
}

func TestLoginAcknowledgedBodyParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := loginStart(t, target.address, "LoginAckWire")
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.address)
			if err := writer.WritePacket(server.IDLoginAcknowledged, []byte{0}); err != nil {
				t.Fatal(err)
			}
			packet, err := reader.ReadPacket()
			if !errors.Is(err, io.EOF) {
				t.Fatalf("want connection close before configuration, got packet %#x, %v", packet.ID, err)
			}
		})
	}
}

func TestLoginStartBodyParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := client(t, target.address)
			defer conn.Close()
			if err := handshake(writer, server.NextLogin); err != nil {
				t.Fatal(err)
			}
			var body protocol.Buffer
			body.String("LoginStartWire")
			body.Raw(make([]byte, 16))
			body.Byte(0)
			if err := writer.WritePacket(server.IDLoginStart, body.Bytes()); err != nil {
				t.Fatal(err)
			}
			packet, err := reader.ReadPacket()
			if err != nil || packet.ID != server.IDLoginDisconnect {
				t.Fatalf("want Login Disconnect, got packet %#x, %v", packet.ID, err)
			}
			payload := protocol.NewPacketReader(packet.Data)
			reason, err := payload.String()
			if err != nil || payload.Remaining() != 0 {
				t.Fatalf("invalid Login Disconnect body: %q, %v", reason, err)
			}
			var component struct {
				Translate string   `json:"translate"`
				With      []string `json:"with"`
			}
			if err := json.Unmarshal([]byte(reason), &component); err != nil ||
				component.Translate != "disconnect.genericReason" ||
				len(component.With) != 1 || component.With[0] == "" {
				t.Fatalf("unexpected disconnect component: %q, %v", reason, err)
			}
			packet, err = reader.ReadPacket()
			if !errors.Is(err, io.EOF) {
				t.Fatalf("want connection close after Login Disconnect, got packet %#x, %v", packet.ID, err)
			}
		})
	}
}

func TestTransferHandshakeParity(t *testing.T) {
	for _, mode := range []struct {
		name, property string
		accepted       bool
	}{
		{name: "disabled", property: "false"},
		{name: "enabled", property: "true", accepted: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var configure func(*server.Server)
			if mode.accepted {
				configure = func(s *server.Server) {
					applyHandshakeFixtureProperties(t, s, "accepts-transfers=true")
				}
			}
			targets := requireBlackboxCfg(t, map[string]string{"accepts-transfers": mode.property}, configure)
			defer targets.cleanup()

			for _, target := range []struct{ name, address string }{
				{"vanilla", targets.vanilla},
				{"mc-go", targets.mcgo},
			} {
				t.Run(target.name, func(t *testing.T) {
					conn, reader, writer := client(t, target.address)
					defer conn.Close()
					if err := handshake(writer, server.NextTransfer); err != nil {
						t.Fatal(err)
					}
					if !mode.accepted {
						packet, err := reader.ReadPacket()
						if err != nil || packet.ID != server.IDLoginDisconnect {
							t.Fatalf("want Login Disconnect before Login Start, got packet %#x, %v", packet.ID, err)
						}
						payload := protocol.NewPacketReader(packet.Data)
						reason, err := payload.String()
						if err != nil || payload.Remaining() != 0 {
							t.Fatalf("invalid Login Disconnect body: %q, %v", reason, err)
						}
						var component struct {
							Translate string `json:"translate"`
						}
						if err := json.Unmarshal([]byte(reason), &component); err != nil ||
							component.Translate != "multiplayer.disconnect.transfers_disabled" {
							t.Fatalf("unexpected disconnect reason: %q, %v", reason, err)
						}
						packet, err = reader.ReadPacket()
						if !errors.Is(err, io.EOF) {
							t.Fatalf("want connection close after Login Disconnect, got packet %#x, %v", packet.ID, err)
						}
						return
					}

					const name = "TransferWire"
					var start protocol.Buffer
					start.String(name)
					start.Raw(make([]byte, 16))
					if err := writer.WritePacket(server.IDLoginStart, start.Bytes()); err != nil {
						t.Fatal(err)
					}
					id, gotName := readLoginSuccess(t, reader, writer, target.address)
					if id != server.OfflineUUID(name) || gotName != name {
						t.Fatalf("transfer identity = %x/%q", id, gotName)
					}
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					sendKnownPacks(t, writer, "99.9-test")
					for {
						packet, err := reader.ReadPacket()
						if err != nil {
							t.Fatalf("waiting for transfer configuration: %v", err)
						}
						if packet.ID == server.IDConfigFinish {
							break
						}
					}
					if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
						t.Fatal(err)
					}
					drainToJoinBlackbox(t, target.name, reader)
				})
			}
		})
	}
}

func applyHandshakeFixtureProperties(t *testing.T, s *server.Server, setting string) {
	t.Helper()
	applyHandshakeFixturePropertiesInDir(t, s, t.TempDir(), setting)
}

func applyHandshakeFixturePropertiesInDir(t *testing.T, s *server.Server, dir, setting string) {
	t.Helper()
	path := filepath.Join(dir, "server.properties")
	if err := os.WriteFile(path, []byte("online-mode=false\n"+setting+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	props, err := server.LoadServerProperties(path)
	if err != nil {
		t.Fatal(err)
	}
	skip := map[string]bool{"server-port": true, "level-name": true, "level-type": true}
	if err := s.ApplyProperties(props, dir, skip); err != nil {
		t.Fatal(err)
	}
}

func TestDisabledStatusParity(t *testing.T) {
	targets := requireBlackboxCfg(t, map[string]string{"enable-status": "false"}, func(s *server.Server) {
		applyHandshakeFixtureProperties(t, s, "enable-status=false")
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := client(t, target.address)
			defer conn.Close()
			if err := handshake(writer, server.NextStatus); err != nil {
				t.Fatal(err)
			}
			if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
				t.Fatal(err)
			}
			packet, err := reader.ReadPacket()
			if !errors.Is(err, io.EOF) {
				t.Errorf("want immediate close after status intention, got packet %#x, %v", packet.ID, err)
			}
			const name = "StatusOffWire"
			login, reader, writer := loginStart(t, target.address, name)
			defer login.Close()
			id, gotName := readLoginSuccess(t, reader, writer, target.address)
			if id != server.OfflineUUID(name) || gotName != name {
				t.Fatalf("login identity = %x/%q", id, gotName)
			}
		})
	}
}

func TestHiddenStatusSampleParity(t *testing.T) {
	targets := requireBlackboxCfg(t, map[string]string{"hide-online-players": "true"}, func(s *server.Server) {
		applyHandshakeFixtureProperties(t, s, "hide-online-players=true")
	})
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			player, err := conformance.OpenPlay(context.Background(), conformance.Config{
				Endpoint: target.address, Protocol: server.ProtocolVersion, Username: "HiddenSample",
				Timeout: 20 * time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer player.Close()

			// Vanilla refreshes its cached status periodically after the join.
			deadline := time.Now().Add(8 * time.Second)
			for {
				var status struct {
					Players struct {
						Online int             `json:"online"`
						Max    int             `json:"max"`
						Sample json.RawMessage `json:"sample"`
					} `json:"players"`
				}
				payload := fetchStatusBody(t, target.address)
				if err := json.Unmarshal([]byte(payload), &status); err != nil {
					t.Fatal(err)
				}
				if status.Players.Online == 1 {
					if status.Players.Max <= 0 || len(status.Players.Sample) != 0 {
						t.Fatalf("want counts with no sample field, got %s", payload)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("status never reported one online player: %s", payload)
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

func TestLateConfigurationClientInformationParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			conn, reader, writer := loginStart(t, target.address, "LateConfig")
			defer conn.Close()
			readLoginSuccess(t, reader, writer, target.address)
			if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			sendClientInformationPacket(t, writer, server.IDConfigClientInformation, 2, true)
			sendKnownPacks(t, writer, "99.9-test")
			for {
				packet, err := reader.ReadPacket()
				if err != nil {
					t.Fatalf("waiting for Finish Configuration: %v", err)
				}
				if packet.ID == server.IDConfigFinish {
					break
				}
			}
			sendClientInformationPacket(t, writer, server.IDConfigClientInformation, 2, false)
			if err := writer.WritePacket(server.IDConfigFinishAck, nil); err != nil {
				t.Fatal(err)
			}
			drainToJoinBlackbox(t, target.name, reader)
			deadline := time.Now().Add(8 * time.Second)
			for {
				status := fetchStatus(t, target.address)
				if status.Players.Online == 1 {
					want := statusSampleJSON{Name: "Anonymous Player", ID: "00000000-0000-0000-0000-000000000000"}
					if len(status.Players.Sample) != 1 || status.Players.Sample[0] != want {
						t.Fatalf("want anonymous sample from the last configuration setting, got %+v", status.Players)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("status never showed the joined player: %+v", status.Players)
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

func TestStatusRequestSequenceParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, address string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name    string
				initial bool
				id      int32
				body    []byte
			}{
				{name: "duplicate request", initial: true, id: server.IDStatusRequest},
				{name: "trailing request bytes", id: server.IDStatusRequest, body: []byte{0}},
				{name: "trailing ping bytes", id: server.IDPingRequest, body: make([]byte, 9)},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := client(t, target.address)
					defer conn.Close()
					if err := handshake(writer, server.NextStatus); err != nil {
						t.Fatal(err)
					}
					if scenario.initial {
						if err := writer.WritePacket(server.IDStatusRequest, nil); err != nil {
							t.Fatal(err)
						}
						response, err := reader.ReadPacket()
						if err != nil || response.ID != server.IDStatusResponse {
							t.Fatalf("initial response: %#x, %v", response.ID, err)
						}
					}
					if err := writer.WritePacket(scenario.id, scenario.body); err != nil {
						t.Fatal(err)
					}
					response, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) {
						t.Fatalf("want connection close without a packet, got packet %#x, %v", response.ID, err)
					}
				})
			}
		})
	}
}
