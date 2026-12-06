package blackbox

import (
	"bytes"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationKeepAliveTimingParity(t *testing.T) {
	props := map[string]string{"resource-pack": resourcePackProbeURL}
	apply := blackboxProperties(t, "resource-pack="+resourcePackProbeURL+"\n")
	tg := requireBlackboxCfg(t, props, func(s *server.Server) {
		apply(s)
		s.KeepAliveEvery = time.Second
		s.KeepAliveTimeout = 5 * time.Second
	})
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			t.Run("echo before Finish acknowledgment", func(t *testing.T) {
				t.Parallel()
				c, pr, pw, offer := openResourcePackConfiguration(t, target.addr, "KeepAliveProbe")
				if err := c.SetDeadline(time.Now().Add(55 * time.Second)); err != nil {
					t.Fatal(err)
				}
				id, err := protocol.NewPacketReader(offer.Data).UUID()
				if err != nil {
					t.Fatal(err)
				}
				sendPackAction(t, pw, id, resourcePackAccepted)
				first := readConfigKeepAlive(t, pr)
				if err := pw.WritePacket(server.IDConfigKeepAliveSB, first); err != nil {
					t.Fatal(err)
				}
				second := readConfigKeepAlive(t, pr)
				if bytes.Equal(first, second) {
					t.Fatal("Configuration Keep Alive repeated the previous token")
				}
				sendPackAction(t, pw, id, resourcePackLoaded)
				expectFinishConfiguration(t, pr)
				if err := pw.WritePacket(server.IDConfigKeepAliveSB, second); err != nil {
					t.Fatal(err)
				}
				if err := pw.WritePacket(server.IDConfigFinishAck, nil); err != nil {
					t.Fatal(err)
				}
				drainToJoinBlackbox(t, target.addr, pr)
			})
			t.Run("reject unsolicited echo", func(t *testing.T) {
				t.Parallel()
				_, pr, pw, _ := openResourcePackConfiguration(t, target.addr, "UnsolicitedEcho")
				var echo protocol.Buffer
				echo.Long(-127)
				if err := pw.WritePacket(server.IDConfigKeepAliveSB, echo.Bytes()); err != nil {
					t.Fatal(err)
				}
				expectConfigurationDisconnect(t, pr, "disconnect.timeout")
			})
			t.Run("reject missing echo", func(t *testing.T) {
				t.Parallel()
				c, pr, pw, offer := openResourcePackConfiguration(t, target.addr, "MissingEcho")
				if err := c.SetDeadline(time.Now().Add(55 * time.Second)); err != nil {
					t.Fatal(err)
				}
				readConfigKeepAlive(t, pr)
				id, err := protocol.NewPacketReader(offer.Data).UUID()
				if err != nil {
					t.Fatal(err)
				}
				// Pack progress keeps TCP active without answering the challenge.
				sendPackAction(t, pw, id, resourcePackAccepted)
				expectConfigurationDisconnect(t, pr, "disconnect.timeout")
			})
		})
	}
}

func readConfigKeepAlive(t *testing.T, pr *protocol.Reader) []byte {
	t.Helper()
	p, err := pr.ReadPacket()
	if err != nil || p.ID != server.IDConfigKeepAliveCB || len(p.Data) != 8 {
		t.Fatalf("packet %#x with %d bytes, error %v, want Configuration Keep Alive", p.ID, len(p.Data), err)
	}
	return p.Data
}
