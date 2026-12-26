//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/data"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Requests run in bounded batches. Each reply closes one request,
// including a failure with no book delta. A numbered query after the
// batch catches extra updates that arrive after the last reply.
func TestRecipeBookEntriesParity(t *testing.T) {
	reference := map[string][]string{}
	runLoadedBook(t, "BookReader", func(m *entityReachProbe) {
		t := m.t
		prepareBookMenu(m)
		m.command("recipe take @s *")
		if len(data.Recipes) != 1585 {
			t.Fatalf("recipe count %d", len(data.Recipes))
		}
		for _, verb := range []string{"give", "take"} {
			var rows []string
			var seen int
			var next int32
			for base := 0; base < len(data.Recipes); base += 16 {
				end := min(len(data.Recipes), base+16)
				for i := base; i < end; i++ {
					if err := m.client.Command("recipe " + verb + " @s minecraft:" + data.Recipes[i].ID); err != nil {
						t.Fatal(err)
					}
				}
				marker := fmt.Sprintf("%s-%d", verb, base)
				index := base
				var delta string
				var first int32
				var n int32
				observe := func(p conformance.Packet) {
					if compactSaveLiteralToken(p, marker) {
						return
					}
					switch p.ID {
					case server.IDPlayRecipeBookAdd, server.IDPlayRecipeBookRemove:
						if delta != "" || index == end {
							t.Fatalf("%s #%d extra %x", verb, index, p.Data)
						}
						if (verb == "give") != (p.ID == server.IDPlayRecipeBookAdd) {
							t.Fatalf("%s got %x", verb, p.ID)
						}
						r := protocol.NewPacketReader(p.Data)
						var a, b error
						n, a = r.VarInt()
						first, b = r.VarInt()
						if a != nil || b != nil || first != next || n < 1 {
							t.Fatalf("%s #%d expected display %d, got %x", verb, index, next, p.Data)
						}
						if verb == "take" {
							for j := int32(1); j < n; j++ {
								id, e := r.VarInt()
								if e != nil || id != next+j {
									t.Fatalf("removed %x", p.Data)
								}
							}
							if r.Remaining() != 0 {
								t.Fatal("removal tail")
							}
						} else if p.Data[len(p.Data)-1] != 0 {
							t.Fatal("unexpected full book")
						}
						delta = fmt.Sprintf("%d/%d/%x", first, n, sha256.Sum256(p.Data))
					case server.IDPlaySystemChatCB:
						if index >= end {
							t.Fatalf("%s unexpected chat %x", verb, p.Data)
						}
						tc := data.Recipes[index]
						key, _, _ := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
						if delta == "" {
							if key != "commands.recipe."+verb+".failed" {
								t.Fatalf("%s %s missing delta: %s %x", verb, tc.ID, key, p.Data)
							}
						} else {
							if key != "commands.recipe."+verb+".success.single" || n != int32(max(1, tc.MaterialMax)) {
								t.Fatalf("%s %s %s %d", verb, tc.ID, key, n)
							}
							next += n
							seen++
						}
						row := fmt.Sprintf("%s %s %x", tc.ID, delta, sha256.Sum256(p.Data))
						if before := reference[verb]; before != nil && row != before[index] {
							t.Fatalf("%s #%d got %s want %s", verb, index, row, before[index])
						}
						rows = append(rows, row)
						index++
						delta = ""
					}
				}
				noteUseFence(t, m.ctx, m.client, marker, observe)
				m.query(m.client.EntityID, observe)
				if index != end || delta != "" {
					t.Fatalf("%s completed %d of %d", verb, index, end)
				}
			}
			if next != 1568 || seen != 1561 {
				t.Fatalf("%s displayed names %d, display count %d", verb, seen, next)
			}
			digest := "03bc4370afc67592c5836d285d2c043ef6a2201ceea6d9c707a3228638168797"
			if verb == "take" {
				digest = "19cdf8780be34bbda7493702e7901d8e82c03e3f054e26fef43787acb9107460"
			}
			checkHiveRows(t, verb, rows, digest)
			reference[verb] = rows
		}
	})
}
