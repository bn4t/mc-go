package blackbox

import (
	"testing"
	"time"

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
