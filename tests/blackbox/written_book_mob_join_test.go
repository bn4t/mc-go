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

func TestWrittenBookMobJoinParity(t *testing.T) {
	const (
		reader       = "BookJoinReader"
		selector     = "@e[type=minecraft:pig,tag=bk_nbt_source,sort=%s,limit=%d]"
		separator    = " | "
		separatorNBT = `,separator:{text:" | ",color:"aqua",bold:true}`
	)
	mobs := [2]bookMobSource{
		{uuid: [4]int32{612, 613, 614, 615}, marker: "bk_join_far", x: 8.5, health: 6.75},
		{uuid: [4]int32{622, 623, 624, 625}, marker: "bk_join_near", x: 3.5, health: 3.25},
	}
	trials := []struct {
		order, filtered      string
		limit                int
		separated, interpret bool
	}{
		{"nearest", "Nearest default separator", 2, false, false},
		{"furthest", "Furthest default separator", 2, false, false},
		{"arbitrary", "Arbitrary with separator", 2, true, false},
		{"nearest", "Interpret one float", 1, false, true},
		{"nearest", "Interpret both floats", 2, true, true},
	}

	var authored []string
	input := nbt.List{Elem: nbt.TagCompound}
	for _, trial := range trials {
		entity := fmt.Sprintf(selector, trial.order, trial.limit)
		raw := map[string]any{"nbt": "Health", "entity": entity}
		var options string
		if trial.separated {
			options += separatorNBT
			raw["separator"] = map[string]any{"text": separator, "color": "aqua", "bold": int8(1)}
		}
		if trial.interpret {
			options += ",interpret:true"
			raw["interpret"] = int8(1)
		}
		authored = append(authored, fmt.Sprintf(`{raw:{nbt:"Health",entity:%q%s},filtered:%q}`, entity, options, trial.filtered))
		input.Items = append(input.Items, map[string]any{"raw": raw, "filtered": trial.filtered})
	}
	seed := dynamicBookSeed{
		inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Animal field join", generation: 2,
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
					if !ok || tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any(mob.marker)) ||
						!slices.Contains(tags.Items, any("bk_nbt_source")) || entity["Health"] != mob.health ||
						!reflect.DeepEqual(entity["Pos"], position) || !reflect.DeepEqual(entity["UUID"], mob.uuid[:]) {
						t.Fatalf("invalid source %s: %#v", mob.marker, entity)
					}
					t.Logf("source %s entity=%d health=%T %#v pos=%#v", mob.marker, ids[i], entity["Health"], entity["Health"], entity["Pos"])
				}
			}
			readSources(240)
			for _, witness := range []struct{ order, wantFirst string }{
				{"nearest", mobs[1].marker}, {"furthest", mobs[0].marker},
				// The separate selector command proved this order for
				// the two spawn UUIDs in the same chunk.
				{"arbitrary", mobs[0].marker},
			} {
				all := fmt.Sprintf(selector, witness.order, len(mobs))
				args := movingBorderReply(t, d.command("execute if entity "+all), "commands.execute.conditional.pass_count")
				if len(args) != 1 || unwrapComponentArgument(args[0]) != int32(len(mobs)) {
					t.Fatalf("selector %s source count = %#v", all, args)
				}
				top := fmt.Sprintf(selector, witness.order, 1)
				var first []string
				for _, mob := range mobs {
					marker := "book-join-" + witness.order + "-" + mob.marker
					command := fmt.Sprintf("execute as %s if entity @s[tag=%s] run tellraw %s %q", top, mob.marker, reader, marker)
					if slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool {
						return compactSaveLiteralToken(p, marker)
					}) {
						first = append(first, mob.marker)
					}
				}
				if len(first) != 1 || first[0] != witness.wantFirst {
					t.Fatalf("selector %s first source = %v, wanted %q", all, first, witness.wantFirst)
				}
				t.Logf("selector %s first=%s count=%d", all, first[0], len(mobs))
			}

			wire := seedWrittenHotbarBook(t, ctx, client, seed)
			before := queryWrittenHotbarBook(t, ctx, client, 1, seed, wire.read)
			if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], input) {
				t.Fatalf("unexpected unresolved source book %#v, want pages %#v", before, input)
			}

			lastState, after := openWrittenHotbarBook(t, ctx, client, seed, wire)
			plainSeparator := map[string]any{"": ", "}
			styledSeparator := map[string]any{"text": separator, "color": "aqua", "bold": int8(1)}
			want := []map[string]any{
				{"raw": writtenBookJoinedFloatPage("3.25", "6.75", plainSeparator), "filtered": trials[0].filtered},
				{"raw": writtenBookJoinedFloatPage("6.75", "3.25", plainSeparator), "filtered": trials[1].filtered},
				{"raw": writtenBookJoinedFloatPage("6.75", "3.25", styledSeparator), "filtered": trials[2].filtered},
				{"raw": "", "filtered": trials[3].filtered},
				{"raw": "", "filtered": trials[4].filtered},
			}
			wire.checkOpen("first entity join book use", 0, seed, lastState, true, want...)
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: make([]any, len(want))}
			for i, page := range want {
				wantPages.Items[i] = page
			}
			if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
				t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
					after["resolved"], after["pages"], wantPages)
			}
			t.Logf("mob join variants resolved before Open Book, window 0 state %d to %d", lastState, wire.state)
			readSources(242)
			d.expectAge(age)
		})
	}
}
