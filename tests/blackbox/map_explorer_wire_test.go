//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// Begin with identical saved maps. The marker exists only in the
// carried item's patch and is never part of the color data.
func TestExplorerMapInventoryWireParity(t *testing.T) {
	const actor = "ReadTarget"
	colors := make([]byte, 128*128)
	for i := range colors {
		colors[i] = byte(60 + (i*7+i/128)%4)
	}
	root := filepath.Join(t.TempDir(), "world")
	files := map[string]string{"ops.json": opsJSONFor(actor)}
	for key, data := range map[string]map[string]any{
		"last_id": {"map": int32(12)},
		"12":      {"dimension": "minecraft:overworld", "xCenter": int32(192), "zCenter": int32(192), "scale": int8(2), "unlimitedTracking": int8(1), "colors": colors},
	} {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if err := nbt.WriteNamed(gz, "", map[string]any{"DataVersion": int32(world.DataVersion26_2), "data": data}); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		path := nativeMapTestPath(root, key)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		files[nativeMapTestPath("world", key)] = buf.String()
	}
	tg := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, files, func(s *server.Server) {
		s.WorldDir = root
		s.ViewDistance = 2
		s.SimulationDistance = 2
		s.SetOpLevel(actor, 4)
	})
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			c := compactSaveOpen(t, ctx, host.addr, 776, actor)
			placeNoteUsePlayer(t, ctx, c, [3]float64{8.5, -60, .5})
			d := &movingBorderDriver{t: t, ctx: ctx, client: c}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
			age := d.age()
			const item = `filled_map[map_id=12,map_decorations={"+":{type:"minecraft:trial_chambers",x:0.0d,z:224.0d,rotation:180.0f}},map_color=12741452,item_name={translate:"filled_map.trial_chambers"}]`
			for i, tc := range []struct {
				cmd    string
				player [4]byte
			}{
				{"item replace entity @s inventory.0 with " + item, [4]byte{0, 165, 161, 8}},
				{"tp @s -65.5 -60 2.5 45 0", [4]byte{6, 128, 162, 0}},
				{"tp @s 1600.5 -60 -1499.5 90 0", [4]byte{7, 127, 128, 0}},
				{"tp @s 8.5 -60 2.5 90 0", [4]byte{0, 165, 162, 4}},
			} {
				if err := c.Command(tc.cmd); err != nil {
					t.Fatal(err)
				}
				step, stop := context.WithTimeout(ctx, 18*time.Second)
				packet, err := c.WaitPacket(step, func(q conformance.Packet) bool { return q.ID == server.LatestVersion().IDs.PlayMapItemData })
				stop()
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				want := append([]byte{12, 2, 0, 1, 2}, tc.player[:]...)
				want = append(want, 0, 34, 161, 16, 8, 0)
				if i == 0 {
					want = append(want, 128, 128, 0, 0, 128, 128, 1)
					want = append(want, colors...)
				} else {
					want = append(want, 0)
				}
				t.Logf("frame %d bytes %d header %x", i, len(packet.Data), packet.Data[:min(24, len(packet.Data))])
				if !bytes.Equal(packet.Data, want) {
					t.Errorf("frame %d expected %d bytes, header %x", i, len(want), want[:min(24, len(want))])
				}
			}
			p := &entityReachProbe{movingBorderDriver: d}
			requireLockedMapInBag(t, p.query(c.EntityID, nil), 12, true)
			d.expectAge(age)
		})
	}
}
