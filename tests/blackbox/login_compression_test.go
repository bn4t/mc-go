package blackbox

import (
	"bytes"
	"errors"
	"io"
	"strconv"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const offlineLoginSuccessBodySize = 51 // packet ID, two UUIDs, 16-byte name and empty properties

func TestLoginCompressionThresholdParity(t *testing.T) {
	for _, scenario := range []struct {
		name      string
		threshold int32
	}{
		{"disabled", -1},
		{"compress all", 0},
		{"equal", offlineLoginSuccessBodySize},
		{"below", offlineLoginSuccessBodySize + 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			const key = "network-compression-threshold"
			value := strconv.Itoa(int(scenario.threshold))
			properties := blackboxProperties(t, key+"="+value+"\n")
			tg := requireBlackboxCfg(t, map[string]string{key: value}, properties)
			defer tg.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					checkLoginCompression(t, target.addr, scenario.threshold)
				})
			}
		})
	}
}

func checkLoginCompression(t *testing.T, addr string, threshold int32) {
	t.Helper()
	const name = "CompressionProbe"
	c, _, pw := loginStart(t, addr, name)
	defer c.Close()
	var frame bytes.Buffer
	pr := protocol.NewReader(io.TeeReader(c, &frame))
	p, err := pr.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	if threshold >= 0 {
		if p.ID != server.IDLoginSetCompression {
			t.Fatalf("first login packet = %#x, want Set Compression", p.ID)
		}
		r := protocol.NewPacketReader(p.Data)
		if got, err := r.VarInt(); err != nil || got != threshold || r.Remaining() != 0 {
			t.Fatalf("Set Compression threshold = %d, trailing bytes %d, error %v, want %d", got, r.Remaining(), err, threshold)
		}
		pr.SetThreshold(threshold)
		pw.SetThreshold(threshold)
		frame.Reset()
		p, err = pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		wire := bytes.NewReader(frame.Bytes())
		if _, err := protocol.ReadVarInt(wire); err != nil {
			t.Fatal(err)
		}
		bodyLen := int32(protocol.VarIntLen(p.ID) + len(p.Data))
		if bodyLen != offlineLoginSuccessBodySize {
			t.Fatalf("Login Success body length = %d, want %d", bodyLen, offlineLoginSuccessBodySize)
		}
		var wantInflated int32
		if bodyLen >= threshold {
			wantInflated = bodyLen
		}
		if n, err := protocol.ReadVarInt(wire); err != nil || n != wantInflated {
			t.Fatalf("Login Success inflated length = %d, error %v, want %d", n, err, wantInflated)
		}
	}
	if p.ID != server.IDLoginSuccess {
		t.Fatalf("login packet = %#x, want Login Success at threshold %d", p.ID, threshold)
	}
	r := protocol.NewPacketReader(p.Data)
	if uuid, err := r.UUID(); err != nil || uuid != server.OfflineUUID(name) {
		t.Fatalf("Login Success UUID = %x, error %v", uuid, err)
	}
	if player, err := r.String(); err != nil || player != name {
		t.Fatalf("Login Success player = %q, error %v", player, err)
	}
	// These exchanges exercise the negotiated framing in both directions.
	pr = protocol.NewReader(c)
	pr.SetThreshold(threshold)
	finishPlayLogin(t, addr, pr, pw, 2)
	drainToJoinBlackbox(t, addr, pr)
}

func TestLoginCompressionInboundThresholdParity(t *testing.T) {
	const key = "network-compression-threshold"
	for _, scenario := range []struct {
		name              string
		threshold         string
		ackThreshold      int32
		wantConfiguration bool
	}{
		{"compressed below threshold", "2", 0, false},
		{"raw below threshold", "2", 2, true},
		{"compressed at threshold", "1", 1, true},
		{"raw at threshold", "1", 2, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			properties := blackboxProperties(t, key+"="+scenario.threshold+"\n")
			tg := requireBlackboxCfg(t, map[string]string{key: scenario.threshold}, properties)
			defer tg.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					c, pr, pw := loginStart(t, target.addr, "ThresholdProbe")
					defer c.Close()
					readLoginSuccess(t, pr, pw, target.addr)
					// The empty Login Acknowledged body contains a single packet ID byte.
					pw.SetThreshold(scenario.ackThreshold)
					if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
						t.Fatal(err)
					}
					p, err := pr.ReadPacket()
					if scenario.wantConfiguration {
						if err != nil || p.ID != server.IDConfigPluginMessageCB {
							t.Fatalf("first configuration packet = %#x, error %v", p.ID, err)
						}
						return
					}
					if !errors.Is(err, io.EOF) {
						t.Fatalf("read after below-threshold compressed acknowledgment = %#x, error %v, want connection closure", p.ID, err)
					}
				})
			}
		})
	}
}
