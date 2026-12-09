package blackbox

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const (
	configConductID       = 0x13
	configAcceptConductID = 0x09
)

func TestConfigurationCodeOfConductParity(t *testing.T) {
	const english = "Read the rules.\nRespect other players."
	const german = "Grüße 😀\nSpielt fair."
	props := map[string]string{"enable-code-of-conduct": "true", "resource-pack": resourcePackProbeURL}
	files := map[string]string{
		"codeofconduct/en_us.txt":     english + "\n",
		"codeofconduct/DE_dE.txt":     "§CGrüße 😀\r\nSpielt §rfair.\r\n",
		"codeofconduct/fr_fr.ignored": "Ignored rules",
		"codeofconduct/sub/fr_fr.txt": "Ignored nested rules",
	}
	apply := blackboxPropertiesWithFiles(t, "enable-code-of-conduct=true\nresource-pack="+resourcePackProbeURL+"\n", files)
	tg := requireBlackboxFiles(t, props, files, func(s *server.Server) {
		apply(s)
		s.KeepAliveEvery = 2 * time.Second
	})
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			t.Run("latest locale and acknowledgment gate", func(t *testing.T) {
				probeConfigurationCodeOfConduct(t, target.addr, "ConductGerman", "dE_DE", german, true)
			})
			t.Run("English fallback", func(t *testing.T) {
				probeConfigurationCodeOfConduct(t, target.addr, "ConductFallback", "fr_fr", english, false)
			})
		})
	}
}

func TestConfigurationConductAcceptanceFramingParity(t *testing.T) {
	props := map[string]string{"enable-code-of-conduct": "true", "resource-pack": resourcePackProbeURL}
	files := map[string]string{"codeofconduct/en_us.txt": "Read the rules.\n"}
	apply := blackboxPropertiesWithFiles(t, "enable-code-of-conduct=true\nresource-pack="+resourcePackProbeURL+"\n", files)
	targets := requireBlackboxFiles(t, props, files, apply)
	defer targets.cleanup()
	cases := []struct {
		phase string
		extra int
		task  string
	}{
		{"known_packs", 0, "synchronize_registries"},
		{"known_packs", 1, ""},
		{"conduct", 1, ""},
		{"conduct", 2, ""},
		{"resource_pack", 0, "server_resource_pack"},
		{"resource_pack", 2, ""},
		{"after_finish", 0, ""},
		{"after_finish", 1, ""},
	}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%s/%s/%d", target.name, tc.phase, tc.extra), func(t *testing.T) {
				c, reader, writer := loginStart(t, target.addr, "ConductFraming")
				defer c.Close()
				if err := c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
					t.Fatal(err)
				}
				send := func(id int32, body []byte) {
					t.Helper()
					if err := writer.WritePacket(id, body); err != nil {
						t.Fatal(err)
					}
				}
				readLoginSuccess(t, reader, writer, target.name)
				send(server.IDLoginAcknowledged, nil)
				send(server.IDConfigClientInformation, localizedClientInformationBody("en_us", 2))
				scanConfigForKnownPacks(t, target.addr, reader)
				if tc.phase != "known_packs" {
					sendKnownPacks(t, writer, "26.2")
					waitForWirePacket(t, reader, configConductID)
				}
				if tc.phase == "resource_pack" || tc.phase == "after_finish" {
					send(configAcceptConductID, nil)
					pack := waitForWirePacket(t, reader, packPushID)
					if tc.phase == "after_finish" {
						id, err := protocol.NewPacketReader(pack.Data).UUID()
						if err != nil {
							t.Fatal(err)
						}
						sendPackAction(t, writer, id, resourcePackDeclined)
						receiveFinishConfiguration(t, reader)
					}
				}
				send(configAcceptConductID, make([]byte, tc.extra))
				if tc.phase == "after_finish" {
					p, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want connection close after Finish, got packet %#x, %v", p.ID, err)
					}
					return
				}
				p := waitForWirePacket(t, reader, server.IDConfigDisconnect)
				reason := assertWireDisconnect(t, reader, p.Data, false, "disconnect.genericReason")
				if tc.extra != 0 {
					assertCommonPacketDecodeDetail(t, reason, "configuration", "accept_code_of_conduct", "ServerboundAcceptCodeOfConductPacket", tc.extra)
					return
				}
				want := "Internal Exception: java.lang.IllegalStateException: Unexpected request for task finish, current task: " +
					tc.task + ", requested: server_code_of_conduct"
				args, ok := reason["with"].(nbt.List)
				if len(reason) != 2 || !ok || args.Elem != nbt.TagString || len(args.Items) != 1 || args.Items[0] != want {
					t.Fatalf("Disconnect = %#v, want one detail %q", reason, want)
				}
			})
		}
	}
}

func probeConfigurationCodeOfConduct(t *testing.T, addr, name, locale, wantText string, hold bool) {
	t.Helper()
	c, pr, pw := loginStart(t, addr, name)
	defer c.Close()
	if err := c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	readLoginSuccess(t, pr, pw, addr)
	send := func(id int32, body []byte) {
		t.Helper()
		if err := pw.WritePacket(id, body); err != nil {
			t.Fatal(err)
		}
	}
	read := func() protocol.Packet {
		t.Helper()
		for {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatal(err)
			}
			if p.ID != server.IDConfigKeepAliveCB {
				return p
			}
			if len(p.Data) != 8 {
				t.Fatalf("Configuration Keep Alive has %d bytes", len(p.Data))
			}
			send(server.IDConfigKeepAliveSB, p.Data)
		}
	}
	send(server.IDLoginAcknowledged, nil)
	send(server.IDConfigClientInformation, localizedClientInformationBody("en_us", 2))
	scanConfigForKnownPacks(t, addr, pr)
	send(server.IDConfigClientInformation, localizedClientInformationBody(locale, 2))
	sendKnownPacks(t, pw, "26.2")
	var registry, tags bool
	for {
		p := read()
		if p.ID == configConductID {
			r := protocol.NewPacketReader(p.Data)
			got, err := r.String()
			if err != nil || got != wantText || r.Remaining() != 0 || !registry || !tags {
				t.Fatalf("conduct text %q, want %q, error %v, registry %t, tags %t, trailing %d", got, wantText, err, registry, tags, r.Remaining())
			}
			break
		}
		switch p.ID {
		case server.IDConfigRegistryData:
			registry = true
		case server.IDConfigUpdateTags:
			tags = true
		default:
			t.Fatalf("packet %#x arrived before Code of Conduct", p.ID)
		}
	}
	if hold {
		// A keepalive proves the peer is still in Configuration without
		// having released the next task. Its arrival time is not asserted.
		send(server.IDConfigKeepAliveSB, readConfigKeepAlive(t, pr))
	}
	send(configAcceptConductID, nil)
	p := read()
	if p.ID != packPushID {
		t.Fatalf("after acceptance got %#x, want Resource Pack Push", p.ID)
	}
	id, err := protocol.NewPacketReader(p.Data).UUID()
	if err != nil {
		t.Fatal(err)
	}
	sendPackAction(t, pw, id, resourcePackDeclined)
	if p := read(); p.ID != server.IDConfigFinish || len(p.Data) != 0 {
		t.Fatalf("after pack decline got %#x (%d bytes), want Finish", p.ID, len(p.Data))
	}
	send(server.IDConfigFinishAck, nil)
	drainToJoinBlackbox(t, addr, pr)
}
