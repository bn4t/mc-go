package blackbox

import (
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestConfigurationBrandPayloadParity(t *testing.T) {
	targets := requireBlackbox(t)
	defer targets.cleanup()
	for _, target := range []struct{ label, addr, brand string }{
		{"vanilla", targets.vanilla, "vanilla"},
		{"mc-go", targets.mcgo, "mc-go"},
	} {
		t.Run(target.label, func(t *testing.T) {
			c, pr, pw := loginStart(t, target.addr, "BrandCodec")
			defer c.Close()
			readLoginSuccess(t, pr, pw, target.addr)
			if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
				t.Fatal(err)
			}
			p, err := pr.ReadPacket()
			if err != nil || p.ID != server.IDConfigPluginMessageCB {
				t.Fatalf("first configuration packet ID = %#x, error %v", p.ID, err)
			}
			r := protocol.NewPacketReader(p.Data)
			channel, channelErr := r.String()
			brand, brandErr := r.String()
			t.Logf("configuration brand packet body %x", p.Data)
			if channelErr != nil || brandErr != nil || channel != "minecraft:brand" || brand != target.brand || r.Remaining() != 0 {
				t.Fatalf("channel %q (error %v), brand %q (error %v), trailing bytes %d", channel, channelErr, brand, brandErr, r.Remaining())
			}
		})
	}
}
