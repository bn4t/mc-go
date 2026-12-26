//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestMixedSectionChangesParity(t *testing.T) {
	const actor, near, far = "MudPilot", "MudMate", "MudBase"
	// Function calls keep the entire write sequence in one server action.
	batches := []struct {
		name           string
		commands, want []string
	}{
		{"seed", []string{"setblock 2 70 2 stone"}, []string{"08/000000800000204601"}},
		{"arrival", []string{"setblock 2 70 2 air", "setblock 3 70 2 stone"}, []string{"54/000000000000000402a626a604"}},
		{"project", []string{"setblock 2 70 3 stone", "setblock 3 70 3 dirt"}, []string{"54/000000000000000402b6c602b624"}},
		{"write", []string{"fill -3 -33 -2 -2 -16 -2 stone", "setblock -3 -17 -2 diamond_block", "setblock -2 -30 -2 blue_stained_glass", "setblock -2 -30 -2 gold_block", "setblock -3 -32 -2 air", "setblock -1 0 -3 obsidian"}, []string{"54/fffffffffffffffd02ef3bef3d", "54/fffffffffffffffe20ee3bea3be13de2ddc804e23be53de53be63be13bec3be83be73de01be03de33be33de43de43be73bed3befbbaf0ae93bef3ded3dea3de63deb3beb3de83dee3de93dec3d", "54/ffffffffffffffff02e03be03d", "08/ffffffffffffd000a91a"}},
		{"clear", []string{"fill -3 -33 -2 -2 -16 -2 air", "setblock -1 0 -3 air"}, []string{"54/fffffffffffffffd02ef1bef1d", "54/fffffffffffffffe1fee1bea1be11de21de21be51de51be61be11bec1be81be71de01de31be31de41de41be71bed1bef1be91bef1ded1dea1de61deb1beb1de81dee1de91dec1d", "54/ffffffffffffffff02e01be01d", "08/ffffffffffffd00000"}},
		{"restore", []string{"setblock -15 -47 -13 stone", "setblock -15 -47 -13 gold_block", "setblock -15 -47 -13 air", "setblock -16 -48 -16 diamond_block"}, []string{"54/fffffffffffffffd0280a0af0ab102"}},
		{"replace", []string{"setblock -16 -48 -16 air", "setblock -16 -48 -16 stone"}, []string{"08/fffffc3fffff0fd001"}},
	}
	dir := t.TempDir()
	files := map[string]string{"ops.json": opsJSONFor(actor, near, far)}
	pack := map[string]string{"pack.mcmeta": `{"pack":{"description":"section changes","min_format":107,"max_format":107}}`}
	for _, b := range batches {
		pack["data/section/function/"+b.name+".mcfunction"] = strings.Join(b.commands, "\n") + "\n"
	}
	for path, body := range pack {
		rel := "datapacks/section/" + path
		files["world/"+rel] = body
		file := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3", "simulation-distance": "3"}, files, func(s *server.Server) { s.ViewDistance = 3; s.WorldDir = dir })
	defer tg.cleanup()
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
			defer cancel()
			a := joinBoatViewer(t, ctx, target.addr, actor, 8.5)
			movingBorderReply(t, a.command("tick freeze"), "commands.tick.status.frozen")
			w := joinBoatViewer(t, ctx, target.addr, near, 10.5)
			x := joinBoatViewer(t, ctx, target.addr, far, 148.5)
			enableInventoryClock(a)
			movingBorderReply(t, a.command("scoreboard objectives setdisplay sidebar ShopClock"), "commands.scoreboard.objectives.display.set")
			peers := []*entityReachProbe{a, w, x}
			var frame [3]int32
			var events [3][]string
			observe := func(i int) func(conformance.Packet) {
				return func(q conformance.Packet) {
					r := protocol.NewPacketReader(q.Data)
					switch q.ID {
					case server.IDPlayUpdateScore:
						n, _ := r.String()
						k, _ := r.String()
						v, _ := r.VarInt()
						if n == actor && k == "ShopClock" {
							frame[i] = v
						}
					case 0x54, 0x08:
						events[i] = append(events[i], fmt.Sprintf("%d:%02x/%x", frame[i], q.ID, q.Data))
					}
				}
			}
			settle := func() {
				waitInventoryFrames(a, observe(0))
				waitInventoryFrames(a, observe(0))
				for i, p := range peers {
					p.query(p.client.EntityID, observe(i))
				}
			}
			settle()
			events = [3][]string{}

			c := a.client

			for _, b := range batches {
				events = [3][]string{}
				first := a.requestQuery(c.EntityID)
				if err := c.Command("function section:" + b.name); err != nil {
					t.Fatal(err)
				}
				last := a.requestQuery(c.EntityID)
				a.queryReply(first, observe(0))
				left := frame[0]
				a.queryReply(last, observe(0))
				right := frame[0]
				settle()
				var at string
				for i, stream := range events {
					var got []string
					for _, pkt := range stream {
						score, body, ok := strings.Cut(pkt, ":")
						if at == "" {
							at = score
						}
						if !ok || score != at {
							t.Fatalf("%s split update %v", b.name, events)
						}
						got = append(got, body)
					}
					want := b.want
					if i == 2 {
						want = nil
					}
					if !slices.Equal(got, want) {
						t.Fatalf("%s viewer %d got %v want %v", b.name, i, got, want)
					}
				}
				var sent int32
				if _, err := fmt.Sscan(at, &sent); err != nil || left <= 0 || sent < left || sent > right+1 {
					t.Fatalf("%s emitted on %s for frames %d..%d", b.name, at, left, right)
				}
			}
		})
	}
}
