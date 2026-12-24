//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// The comparison uses the uncompressed record, including signed zeros
// and Y coordinates that alias on the wire. An empty dimension below
// means only command feedback should arrive.
func TestDefaultSpawnChangeWireParity(t *testing.T) {
	const name = "DirHome"
	const other = "DirFriend"
	negativeZero := math.Float32frombits(1 << 31)
	cases := []struct {
		cmd, dimension string
		x, y, z        int32
		yaw, pitch     float32
	}{
		{"setworldspawn -7 -59 8 0 0", "overworld", -7, -59, 8, 0, 0},
		{"setworldspawn -7 -59 8 -0.0 0", "overworld", -7, -59, 8, negativeZero, 0},
		{"setworldspawn -7 -59 8 -0 -0", "overworld", -7, -59, 8, negativeZero, negativeZero},
		{"setworldspawn -7 -59 8 360 -360", "overworld", -7, -59, 8, 0, -90},
		{"setworldspawn -7 -59 8 720 0", "overworld", -7, -59, 8, 0, 0},
		{"setworldspawn -7 -59 8 -360 360", "overworld", -7, -59, 8, negativeZero, 90},
		{"setworldspawn -7 -59 8 -540 91", "overworld", -7, -59, 8, -180, 90},
		{"setworldspawn -7 -59 8 180 90", "", 0, 0, 0, 0, 0},
		{"setworldspawn -7 -59 8 180 -91", "overworld", -7, -59, 8, -180, -90},
		{"setworldspawn -7 -59 8 180 -90", "", 0, 0, 0, 0, 0},
		{"setworldspawn -7 -59 8 540.125 330", "overworld", -7, -59, 8, -179.875, 90},
		{"setworldspawn -7 2047 -12 63.5 -12.25", "overworld", -7, 2047, -12, 63.5, -12.25},
		{"setworldspawn -7 2048 -12 63.5 -12.25", "overworld", -7, -2048, -12, 63.5, -12.25},
		{"setworldspawn -7 -2049 -12 63.5 -12.25", "overworld", -7, 2047, -12, 63.5, -12.25},
		{"setworldspawn -7 2047 -12 63.5 -12.25", "overworld", -7, 2047, -12, 63.5, -12.25},
		{"setworldspawn -7 -59 -12 63.5 -12.25", "overworld", -7, -59, -12, 63.5, -12.25},
		{"execute in minecraft:the_end run setworldspawn -7 -59 -12 63.5 -12.25", "the_end", -7, -59, -12, 63.5, -12.25},
		{"execute in minecraft:the_nether run setworldspawn -7 -59 -12 63.5 -12.25", "the_nether", -7, -59, -12, 63.5, -12.25},
		{"execute in minecraft:the_nether run setworldspawn -7 -59 -12 63.5 -12.25", "", 0, 0, 0, 0, 0},
		{"execute in minecraft:overworld run setworldspawn -7 -59 -12 63.5 -12.25", "overworld", -7, -59, -12, 63.5, -12.25},
		{"execute positioned -3.01 -57.25 15.99 rotated 100 30 run setworldspawn ~ ~ ~ ~-160 ~-33", "overworld", -4, -58, 15, -60, -3},
		{"execute rotated 350 70 run setworldspawn 2 -60 4 ~15 ~50", "overworld", 2, -60, 4, 5, 90},
		{"setworldspawn ~ ~ ~ 15 -300", "overworld", 8, -60, 0, 15, -90},
		{"setworldspawn -1 0 0 -0.01 0.01", "overworld", -1, 0, 0, -.01, .01},
	}
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{"ops.json": opsJSONFor(name, other)}, func(s *server.Server) { s.ViewDistance = 3 })
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := joinBoatViewer(t, ctx, host.addr, name, 8.5)
			q := joinBoatViewer(t, ctx, host.addr, other, 5.5)
			movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
			p.query(p.client.EntityID, nil)
			q.query(q.client.EntityID, nil)
			for i, tc := range cases {
				var want protocol.Buffer
				if tc.dimension != "" {
					want.String("minecraft:" + tc.dimension)
					want.Position(tc.x, tc.y, tc.z)
					want.Float(tc.yaw)
					want.Float(tc.pitch)
				}
				if err := p.client.Command(tc.cmd); err != nil {
					t.Fatal(err)
				}
				for side, peer := range []*entityReachProbe{p, q} {
					feedback := []string{"commands.setworldspawn.success", "chat.type.admin"}[side]
					var updated, replied bool
					noteUseFence(t, ctx, peer.client, fmt.Sprintf("spawn%d-%d", i, side), func(pkt conformance.Packet) {
						switch pkt.ID {
						case server.IDPlayDefaultSpawn:
							if updated || replied || tc.dimension == "" || !bytes.Equal(pkt.Data, want.Bytes()) {
								t.Fatalf("%s side %d spawn %x want %x, already sent=%t feedback=%t", tc.cmd, side, pkt.Data, want.Bytes(), updated, replied)
							}
							updated = true
						case server.IDPlaySystemChatCB:
							if chatKey(pkt.Data) == feedback {
								replied = true
							}
						}
					})
					if !replied || updated != (tc.dimension != "") {
						t.Fatalf("%s side %d update=%t feedback=%t", tc.cmd, side, updated, replied)
					}
				}
			}
		})
	}
}
