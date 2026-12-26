//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// A replacement enumerates a set. Preserve every byte within each
// display (including unread flags), the count and the replace bit.
func canonicalBookUpdate(t *testing.T, body []byte) []byte {
	t.Helper()
	entries, err := server.SplitStockRecipeBook(body)
	if err != nil {
		t.Fatal(err)
	}
	if body[len(body)-1] == 0 {
		return body
	}
	keys := make([]int32, 0, len(entries))
	for id := range entries {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	var out protocol.Buffer
	out.VarInt(int32(len(keys)))
	for _, id := range keys {
		out.Raw(entries[id])
	}
	out.Bool(true)
	if len(out.Bytes()) != len(body) {
		t.Fatal("noncanonical book count")
	}
	return out.Bytes()
}

func recipeTagRecord(t *testing.T, raw any) string {
	t.Helper()
	tag, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("recipe book tag %T", raw)
	}
	var fields []string
	for k, v := range tag {
		if k == "recipes" || k == "toBeDisplayed" {
			l, ok := v.(nbt.List)
			if !ok {
				t.Fatalf("book %s type %T", k, v)
			}
			names := make([]string, len(l.Items))
			for i, x := range l.Items {
				name, ok := x.(string)
				if !ok || name == "" {
					t.Fatalf("book %s item %#v", k, x)
				}
				names[i] = name
			}
			slices.Sort(names)
			fields = append(fields, fmt.Sprintf("%s/%d/%d/%x", k, l.Elem, len(names), sha256.Sum256([]byte(strings.Join(names, "\n")))))
		} else {
			fields = append(fields, fmt.Sprintf("%s/%T/%v", k, v, v))
		}
	}
	slices.Sort(fields)
	return fmt.Sprint(fields)
}

// Exercise empty, mixed and full grants across live reloads and reconnects.
// The watcher confirms each departure before the same identity rejoins.
func TestRecipeBookReloadParity(t *testing.T) {
	const name, watcher = "PageTurn", "PageWatch"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(name, watcher)}, func(s *server.Server) {
		dir := t.TempDir()
		s.DataPath = filepath.Join(dir, "players.json")
		s.WorldPath = filepath.Join(dir, "world.json")
	})
	defer targets.cleanup()
	var reference []string
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
			defer cancel()
			watch := compactSaveOpen(t, ctx, host.addr, 776, watcher)
			var m *entityReachProbe
			var rows []string
			var phases []string
			phase := "fresh"
			observe := func(p conformance.Packet) {
				var item string
				switch p.ID {
				case server.IDPlayRecipeBookAdd, server.IDPlayRecipeBookRemove:
					n, e := protocol.NewPacketReader(p.Data).VarInt()
					if e != nil {
						t.Fatal(e)
					}
					body := p.Data
					if p.ID == server.IDPlayRecipeBookAdd {
						body = canonicalBookUpdate(t, body)
					}
					item = fmt.Sprintf("%x/%d/%x", p.ID, n, sha256.Sum256(body))
				case server.IDPlayUpdateRecipes:
					item = fmt.Sprintf("recipes/%x", sha256.Sum256(canonRecipes(p.Data)))
				case server.IDPlayRecipeBookSet:
					item = fmt.Sprintf("settings/%x", p.Data)
				case server.IDPlayDisconnect:
					t.Fatalf("disconnect %x", p.Data)
				default:
					return
				}
				rows = append(rows, item)
			}
			report := func() {
				row := fmt.Sprintf("%s %v", phase, rows)
				if reference != nil && reference[len(phases)] != row {
					t.Fatalf("phase %d got %s want %s", len(phases), row, reference[len(phases)])
				}
				phases = append(phases, row)
				rows = nil
			}
			join := func(label string) {
				phase = label
				c := compactSaveOpen(t, ctx, host.addr, 776, name)
				m = &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
				for _, p := range c.InitialPackets() {
					observe(p)
				}
				noteUseFence(t, ctx, c, "admitted-"+phase, observe)
				m.query(c.EntityID, observe)
				report()
			}
			run := func(line string) {
				if err := m.client.Command(line); err != nil {
					t.Fatal(err)
				}
			}
			ask := func(label string) {
				phase = label
				rec := m.query(m.client.EntityID, observe)
				rows = append(rows, recipeTagRecord(t, rec["recipeBook"]))
				report()
			}
			save := func(label string) {
				phase = label
				run("save-all flush")
				if _, err := m.client.WaitPacket(ctx, func(p conformance.Packet) bool {
					observe(p)
					return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.save.success"
				}); err != nil {
					t.Fatal(err)
				}
				m.query(m.client.EntityID, observe)
				report()
				if err := m.client.Close(); err != nil {
					t.Fatal(err)
				}
				var exit protocol.Buffer
				exit.VarInt(1)
				exit.UUID(server.OfflineUUID(name))
				if _, err := watch.WaitPacket(ctx, func(p conformance.Packet) bool {
					return p.ID == server.IDPlayPlayerInfoRemove && bytes.Equal(p.Data, exit.Bytes())
				}); err != nil {
					t.Fatal(err)
				}
				join("after-" + label)
			}
			reload := func(label string) {
				phase = label
				run("reload")
				if _, err := m.client.WaitPacket(ctx, func(p conformance.Packet) bool { observe(p); return p.ID == server.IDPlayRecipeBookSet }); err != nil {
					t.Fatal(err)
				}
				noteUseFence(t, ctx, m.client, "reloaded-"+phase, observe)
				m.query(m.client.EntityID, observe)
				report()
			}
			change := func(id int32) {
				var b protocol.Buffer
				b.VarInt(id)
				sendChatWirePacket(t, m.client, server.IDPlayRecipeBookSeenRecipeSB, b.Bytes())
			}
			join("fresh")
			run("recipe take @s *")
			noteUseFence(t, ctx, m.client, "empty", observe)
			ask("empty")
			reload("reload-empty")
			save("save-empty")
			ask("empty-again")
			run("recipe give @s chest")
			run("recipe give @s stick")
			run("recipe give @s map_cloning")
			run("recipe give @s oak_shelf")
			run("recipe give @s iron_ingot_from_smelting_raw_iron")
			noteUseFence(t, ctx, m.client, "five", observe)
			ask("five")
			settings := func(mask byte) {
				for i := byte(0); i < 4; i++ {
					sendChatWirePacket(t, m.client, server.IDPlayRecipeBookChangeSettingsSB, []byte{i, (mask >> (2 * i)) & 1, (mask >> (2*i + 1)) & 1})
				}
			}
			settings(255)
			ask("settings-all")
			reload("reload-all-settings")
			settings(0x67)
			change(318)
			change(821)
			ask("seen")
			reload("reload-five")
			save("save-five")
			ask("five-again")
			run("recipe take @s *")
			run("recipe give @s *")
			noteUseFence(t, ctx, m.client, "book-full", observe)
			ask("all")
			for i := int32(1); i < 1568; i += 3 {
				change(i)
			}
			settings(0x98)
			ask("all_seen")
			reload("reload-full")
			save("save-full")
			run("recipe take @s *")
			noteUseFence(t, ctx, m.client, "end-empty", observe)
			settings(0)
			ask("end-empty")
			save("save-end")
			ask("again-end")
			checkHiveRows(t, host.name, phases, "c873bc7b701f9ab92246c14b5efa6a53c85d9c1eea89b1f353b66281ec8e7e86")
			reference = phases
		})
	}
}
