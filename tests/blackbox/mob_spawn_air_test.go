//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"testing"
	"time"
)

// Observe both initial metadata packs, the untouched summon value and
// the first tick separately. A subsequent air change may be delivered
// before the tag response or in the next tracker frame.
func TestMobSpawnAirWireParity(t *testing.T) {
	runMobAirProbe(t, "EarlyAir", func(p *mobAirProbe) {
		t := p.t
		for i, tc := range []struct {
			kind   string
			max    int16
			health string
		}{
			{"axolotl", 6000, "41600000"},
			{"dolphin", 4800, "41200000"},
			{"nautilus", 300, "41700000"},
			{"zombie_nautilus", 300, "41700000"},
			{"cow", 300, "41200000"},
		} {
			for j, value := range []int16{tc.max, 300, 4800, 6000, -4, 7000} {
				tag := fmt.Sprintf("spawnAir%dY%d", i, j)
				fields := "NoAI:1b"
				if tc.kind == "axolotl" {
					fields += ",Variant:0"
				}
				if j > 0 {
					fields += fmt.Sprintf(",Air:%ds", value)
				}
				p.spawn(tag, tc.kind, 12.5, -60, fields)
				id := p.ids[tag]
				var meta []string
				watch := func(q conformance.Packet) {
					if q.ID != server.IDPlayEntityMetadata {
						return
					}
					r := protocol.NewPacketReader(q.Data)
					n, err := r.VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if n == id {
						b, _ := r.Read(r.Remaining())
						meta = append(meta, fmt.Sprintf("%x", b))
					}
				}
				// Finish both spawn packets while ticks are frozen. A tag query
				// can run before the tracker has published its pending fields.
				awaitPacks := func(count int) {
					t.Helper()
					if len(meta) >= count {
						return
					}
					ctx, cancel := context.WithTimeout(p.ctx, 10*time.Second)
					defer cancel()
					if _, err := p.client.WaitPacket(ctx, func(q conformance.Packet) bool { watch(q); return len(meta) >= count }); err != nil {
						t.Fatalf("%s %s waiting for %d metadata packets after %v: %v", tc.kind, fields, count, meta, err)
					}
				}
				awaitPacks(2)
				first := p.query(id, watch)
				p.stepWatching(1, watch)
				next := p.query(id, watch)
				want := value
				if tc.kind == "dolphin" {
					want = tc.max
				} else if value < tc.max {
					want = min(tc.max, value+4)
				}
				if first["Air"] != value || next["Air"] != want {
					t.Fatalf("%s %s Air=%#v -> %#v want %d -> %d", tc.kind, fields, first["Air"], next["Air"], value, want)
				}
				pack := "0408010903" + tc.health + "0f0001ff"
				if value != tc.max {
					var air protocol.Buffer
					air.VarInt(int32(value))
					pack = fmt.Sprintf("0101%x", air.Bytes()) + pack
				}
				if len(meta) < 2 || meta[0] != pack || meta[1] != pack {
					t.Fatalf("%s %s metadata %v, want initial pair %s", tc.kind, fields, meta, pack)
				}
				if want != value {
					awaitPacks(3)
					var nextAir protocol.Buffer
					nextAir.VarInt(int32(want))
					dirty := fmt.Sprintf("0101%xff", nextAir.Bytes())
					if len(meta) != 3 || meta[2] != dirty {
						t.Fatalf("%s %s metadata %v, first dirty value %s", tc.kind, fields, meta, dirty)
					}
				} else if len(meta) != 2 {
					t.Fatalf("%s %s unexpected changes %v", tc.kind, fields, meta)
				}
				p.command("tp @e[tag=" + tag + ",limit=1] 30.5 -60 20.5")
			}
		}
	})
}
