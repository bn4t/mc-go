//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

// TestWrittenBookStorageParity checks first-open storage page components
// and retention of the typed storage that supplied them.
func TestWrittenBookStorageParity(t *testing.T) {
	const reader = "BookStorageRead"
	const storage = "bookpages:probe"
	const source = `{typed:-123s,styled:{text:"Stored style",color:"dark_purple"},values:["first","second"]}`
	seed := dynamicBookSeed{
		inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Storage pages", generation: 1,
		pages: fmt.Sprintf(`[
			{raw:{nbt:"typed",storage:%q},filtered:{nbt:"styled",storage:%q,interpret:true}},
			{raw:{nbt:"values[]",storage:%q,separator:{text:" + ",bold:true}},filtered:{nbt:"absent",storage:%q}}
		]`, storage, storage, storage, storage),
	}
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(reader)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(reader, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, address string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.address, 776, reader)
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			movingBorderReply(t, d.command("data merge storage "+storage+" "+source), "commands.data.storage.modified")
			snapshotStorage := func(marker string) any {
				condition := fmt.Sprintf("execute if data storage %s %s unless data storage %s absent run tellraw @s %q",
					storage, source, storage, marker)
				if receipt := d.command(condition); !slices.ContainsFunc(receipt, func(p conformance.Packet) bool {
					return compactSaveLiteralToken(p, marker)
				}) {
					t.Fatalf("typed storage predicate %s failed", marker)
				}
				reply := movingBorderReply(t, d.command("data get storage "+storage), "commands.data.storage.query")
				if len(reply) != 2 || unwrapComponentArgument(reply[0]) != storage {
					t.Fatalf("unexpected command storage snapshot %#v", reply)
				}
				return reply[1]
			}
			initialStorage := snapshotStorage("storage-book-source-before")

			wire := seedWrittenHotbarBook(t, ctx, client, seed)
			before := queryWrittenHotbarBook(t, ctx, client, 1, seed, wire.read)
			wantSeed := nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{
					"raw":      map[string]any{"nbt": "typed", "storage": storage},
					"filtered": map[string]any{"nbt": "styled", "storage": storage, "interpret": int8(1)},
				},
				map[string]any{
					"raw": map[string]any{"nbt": "values[]", "storage": storage,
						"separator": map[string]any{"text": " + ", "bold": int8(1)}},
					"filtered": map[string]any{"nbt": "absent", "storage": storage},
				},
			}}
			if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], wantSeed) {
				t.Fatalf("unexpected unresolved storage book %#v, want pages %#v", before, wantSeed)
			}

			lastState, after := openWrittenHotbarBook(t, ctx, client, seed, wire)
			want := resolvedWrittenStoragePages()
			wire.checkOpen("first storage page use", 0, seed, lastState, true, want...)
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{want[0], want[1]}}
			if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
				t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
					after["resolved"], after["pages"], wantPages)
			}
			if got := snapshotStorage("storage-book-source-after"); !reflect.DeepEqual(initialStorage, got) {
				t.Fatalf("opening changed source storage from %#v to %#v", initialStorage, got)
			}
			d.expectAge(age)
			t.Logf("window 0 state %d to %d: two resolved storage pages delivered before Open Book", lastState, wire.state)
		})
	}
}

func resolvedWrittenStoragePages() []map[string]any {
	root := func(extra ...any) map[string]any {
		return map[string]any{"text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: extra}}
	}
	quoted := func(text string) []any {
		return []any{
			map[string]any{"": `"`},
			map[string]any{"color": "green", "text": text},
			map[string]any{"": `"`},
		}
	}
	joined := append(quoted("first"), map[string]any{"text": " + ", "bold": int8(1)}, root(quoted("second")...))
	return []map[string]any{
		{
			"raw":      root(map[string]any{"color": "gold", "text": "-123"}, map[string]any{"color": "red", "text": "s"}),
			"filtered": map[string]any{"color": "dark_purple", "text": "Stored style"},
		},
		{"raw": root(joined...), "filtered": ""},
	}
}
