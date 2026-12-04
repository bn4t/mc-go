//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestWrittenBookMultiMobSourceParity(t *testing.T) {
	const (
		reader       = "BookPairReader"
		selector     = "@e[type=minecraft:pig,tag=bk_nbt_source,sort=%s,limit=%d]"
		missing      = "BookProbeAbsent"
		separator    = " | "
		separatorNBT = `,separator:{text:" | ",color:"aqua",bold:true}`
	)
	mobs := [2]bookMobSource{
		{uuid: [4]int32{512, 513, 514, 515}, marker: "bk_pair_far", x: 8.5, health: 6.75},
		{uuid: [4]int32{522, 523, 524, 525}, marker: "bk_pair_near", x: 3.5, health: 3.25},
	}
	trials := []struct{ path, order, filtered string }{
		{"Health", "nearest", "Nearest literal"},
		{"Health", "furthest", "Furthest literal"},
		{missing, "nearest", "Missing field literal"},
	}

	styledSeparator := map[string]any{"text": separator, "color": "aqua", "bold": int8(1)}
	var authored []string
	input := nbt.List{Elem: nbt.TagCompound}
	for _, trial := range trials {
		entity := fmt.Sprintf(selector, trial.order, len(mobs))
		authored = append(authored, fmt.Sprintf(`{raw:{nbt:%q,entity:%q%s},filtered:%q}`, trial.path, entity, separatorNBT, trial.filtered))
		input.Items = append(input.Items, map[string]any{
			"raw": map[string]any{
				"nbt": trial.path, "entity": entity,
				"separator": styledSeparator,
			},
			"filtered": trial.filtered,
		})
	}
	seed := dynamicBookSeed{
		inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Two pig sources", generation: 2,
		pages: "[" + strings.Join(authored, ",") + "]",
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
			placeNoteUsePlayer(t, ctx, client, [3]float64{0.5, -60, 0.5})
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			var ids [2]int32
			for i, mob := range mobs {
				ids[i] = spawnWrittenBookMobSource(t, ctx, client, mob, i)
			}
			if ids[0] == ids[1] || ids[0] == client.EntityID || ids[1] == client.EntityID {
				t.Fatalf("ambiguous source entity IDs %v for owner %d", ids, client.EntityID)
			}
			readSources := func(transaction int32) {
				t.Helper()
				for i, mob := range mobs {
					entity := queryWrittenBookMob(t, ctx, client, ids[i], transaction+int32(i))
					position := nbt.List{Elem: nbt.TagDouble, Items: []any{mob.x, float64(-60), 0.5}}
					tags, ok := entity["Tags"].(nbt.List)
					_, hasMissing := entity[missing]
					if !ok || tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any(mob.marker)) ||
						!slices.Contains(tags.Items, any("bk_nbt_source")) || entity["Health"] != mob.health ||
						!reflect.DeepEqual(entity["Pos"], position) || !reflect.DeepEqual(entity["UUID"], mob.uuid[:]) || hasMissing {
						t.Fatalf("invalid source %s: %#v", mob.marker, entity)
					}
					t.Logf("source %s entity=%d health=%T %#v pos=%#v", mob.marker, ids[i], entity["Health"], entity["Health"], entity["Pos"])
				}
			}
			readSources(240)
			for _, witness := range []struct{ order, marker string }{{"nearest", mobs[1].marker}, {"furthest", mobs[0].marker}} {
				top := fmt.Sprintf(selector, witness.order, 1)
				marker := "book-pair-" + witness.order
				command := fmt.Sprintf("execute as %s if entity @s[tag=%s] run tellraw %s %q", top, witness.marker, reader, marker)
				if !slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool {
					return compactSaveLiteralToken(p, marker)
				}) {
					t.Fatalf("missing selector witness %s", marker)
				}
			}

			wire := seedWrittenHotbarBook(t, ctx, client, seed)
			before := queryWrittenHotbarBook(t, ctx, client, 1, seed, wire.read)
			if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], input) {
				t.Fatalf("unexpected unresolved source book %#v, want pages %#v", before, input)
			}

			lastState, after := openWrittenHotbarBook(t, ctx, client, seed, wire)
			want := []map[string]any{
				{"raw": writtenBookJoinedFloatPage("3.25", "6.75", styledSeparator), "filtered": trials[0].filtered},
				{"raw": writtenBookJoinedFloatPage("6.75", "3.25", styledSeparator), "filtered": trials[1].filtered},
				{"raw": "", "filtered": trials[2].filtered},
			}
			wire.checkOpen("first two-source book use", 0, seed, lastState, true, want...)
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{want[0], want[1], want[2]}}
			if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
				t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
					after["resolved"], after["pages"], wantPages)
			}
			t.Logf("two ordered mob sources resolved before Open Book, window 0 state %d to %d", lastState, wire.state)
			readSources(242)
			d.expectAge(age)
		})
	}
}

// The first pretty-printed float supplies the root and its siblings.
// A later float keeps its own empty root and nested siblings.
func writtenBookJoinedFloatPage(first, second string, separator map[string]any) map[string]any {
	parts := func(value string) []any {
		return []any{
			map[string]any{"color": "gold", "text": value},
			map[string]any{"color": "red", "text": "f"},
		}
	}
	root := func(extra []any) map[string]any {
		return map[string]any{"text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: extra}}
	}
	return root(append(parts(first), separator, root(parts(second))))
}
