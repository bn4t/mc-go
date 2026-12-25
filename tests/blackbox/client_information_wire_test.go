package blackbox

import (
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type clientInformationWire struct {
	locale                         string
	view, colors, filter, listing  byte
	visibility, hand, particles    int32
	omitParticles, appendExtraByte bool
}

const clientInformationWireClass = "ServerboundClientInformationPacket"

func (info clientInformationWire) encode() []byte {
	var body protocol.Buffer
	body.String(info.locale)
	body.Byte(info.view)
	body.VarInt(info.visibility)
	body.Byte(info.colors)
	body.Byte(0x7f)
	body.VarInt(info.hand)
	body.Byte(info.filter)
	body.Byte(info.listing)
	if !info.omitParticles {
		body.VarInt(info.particles)
	}
	if info.appendExtraByte {
		body.Byte(0)
	}
	return body.Bytes()
}

func TestConfigurationClientInformationParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, scenario := range []struct {
				name   string
				change func(*clientInformationWire)
				accept bool
			}{
				{"ordinary", nil, true},
				{"nonzero booleans", func(p *clientInformationWire) {
					p.colors, p.filter, p.listing = 2, 3, 254
				}, true},
				{"locale at limit", func(p *clientInformationWire) { p.locale = strings.Repeat("🙂", 8) }, true},
				{"locale past limit", func(p *clientInformationWire) { p.locale = strings.Repeat("🙂", 8) + "x" }, false},
				{"encoded locale past limit", func(p *clientInformationWire) { p.locale = strings.Repeat("x", 49) }, false},
				{"view distance 127", func(p *clientInformationWire) { p.view = 127 }, true},
				{"view distance minus one", func(p *clientInformationWire) { p.view = 255 }, true},
				{"invalid visibility", func(p *clientInformationWire) { p.visibility = 3 }, false},
				{"negative visibility", func(p *clientInformationWire) { p.visibility = -1 }, false},
				{"invalid main hand", func(p *clientInformationWire) { p.hand = 2 }, false},
				{"invalid particles", func(p *clientInformationWire) { p.particles = 3 }, false},
				{"missing particles", func(p *clientInformationWire) { p.omitParticles = true }, false},
				{"trailing byte", func(p *clientInformationWire) { p.appendExtraByte = true }, false},
			} {
				t.Run(scenario.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.addr, "ClientInfoProbe")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.name)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					scanConfigForKnownPacks(t, target.name, reader)
					info := clientInformationWire{locale: "en_us", view: 2, colors: 1, hand: 1, listing: 1}
					if scenario.change != nil {
						scenario.change(&info)
					}
					if err := writer.WritePacket(server.IDConfigClientInformation, info.encode()); err != nil {
						t.Fatal(err)
					}
					if scenario.accept {
						sendKnownPacks(t, writer, "26.2")
						waitForWirePacket(t, reader, server.IDConfigRegistryData)
						return
					}
					reply := waitForWirePacket(t, reader, server.IDConfigDisconnect)
					reason := assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
					extra := 0
					if info.appendExtraByte {
						extra = 1
					}
					assertCommonPacketDecodeDetail(t, reason, "configuration", "client_information", clientInformationWireClass, extra)
				})
			}
		})
	}
}

func TestClientInformationPhaseRejectionParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()

	info := clientInformationWire{locale: "en_us", view: 2, colors: 1, hand: 1, listing: 1}
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			for _, probe := range []struct {
				name  string
				body  []byte
				extra int
			}{
				{"incomplete", nil, 0},
				{"locale past limit", clientInformationWire{locale: strings.Repeat("🙂", 8) + "x", view: 2}.encode(), 0},
				{"encoded locale past limit", clientInformationWire{locale: strings.Repeat("x", 49), view: 2}.encode(), 0},
				{"negative visibility", clientInformationWire{view: 2, visibility: -1}.encode(), 0},
				{"invalid visibility", clientInformationWire{view: 2, visibility: 3}.encode(), 0},
				{"negative hand", clientInformationWire{view: 2, hand: -1}.encode(), 0},
				{"invalid hand", clientInformationWire{view: 2, hand: 2}.encode(), 0},
				{"negative particles", clientInformationWire{view: 2, particles: -1}.encode(), 0},
				{"invalid particles", clientInformationWire{view: 2, particles: 3}.encode(), 0},
				{"missing particles", clientInformationWire{view: 2, omitParticles: true}.encode(), 0},
				{"trailing", append(info.encode(), 0, 0), 2},
			} {
				t.Run("after finish/"+probe.name, func(t *testing.T) {
					conn, reader, writer := loginStart(t, target.addr, "LateInfo")
					defer conn.Close()
					readLoginSuccess(t, reader, writer, target.name)
					if err := writer.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					sendKnownPacks(t, writer, "26.2")
					receiveFinishConfiguration(t, reader)
					if err := writer.WritePacket(server.IDConfigClientInformation, probe.body); err != nil {
						t.Fatal(err)
					}
					reply, err := reader.ReadPacket()
					if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
						t.Fatalf("want connection close during transition, got packet %#x, %v", reply.ID, err)
					}
				})
				t.Run("play/"+probe.name, func(t *testing.T) {
					conn, reader, writer := joinPlayBlackboxView(t, target.addr, "PlayInfo", 2)
					defer conn.Close()
					if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
						t.Fatal(err)
					}
					if err := writer.WritePacket(server.IDPlayClientInfoSB, probe.body); err != nil {
						t.Fatal(err)
					}
					reply := waitForWirePacket(t, reader, server.IDPlayDisconnect)
					reason := assertWireDisconnect(t, reader, reply.Data, false, "disconnect.genericReason")
					assertCommonPacketDecodeDetail(t, reason, "play", "client_information", clientInformationWireClass, probe.extra)
				})
			}
		})
	}
}
