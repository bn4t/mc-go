//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

func TestNativeBoatForceLoadRangeParity(t *testing.T) {
	const uuidToken = "58f0152f-a314-fe79-9527-fb1302ffb3ea"
	const boatText = "[I; 1492129071, -1558905223, -1792541933, 50312170]"
	const missingEntity = "argument.entity.notfound.entity"
	boats := [2]string{
		"@e[type=minecraft:oak_boat,tag=BatchBoat0,limit=1]",
		"@e[type=minecraft:oak_boat,tag=BatchBoat1,limit=1]",
	}
	boatID := []int32{1492129071, -1558905223, -1792541933, 50312170}
	neighborIDs := [2][]int32{
		{731653592, -146097016, -1894509874, 394297887},
		{122754743, 151674411, -113815776, -264071561},
	}
	neighborText := [2]string{
		"[I; 731653592, -146097016, -1894509874, 394297887]",
		"[I; 122754743, 151674411, -113815776, -264071561]",
	}
	cases := []struct {
		name         string
		columns      [2][2]int32
		reverse      bool
		eitherWinner bool
	}{
		{name: "east", columns: [2][2]int32{{6, 0}, {7, 0}}},
		{name: "south", columns: [2][2]int32{{6, 0}, {6, 1}}, reverse: true},
		{name: "region-border", columns: [2][2]int32{{31, 0}, {32, 0}}},
		{name: "diagonal", columns: [2][2]int32{{6, 1}, {7, 0}}},
		{
			name: "diagonal-region-border", columns: [2][2]int32{{31, 1}, {32, 0}},
			reverse: true, eitherWinner: true,
		},
	}
	for _, endpoint := range nativeBoatSaveEndpoints(t, "BoatRangeRider") {
		for _, tc := range cases {
			t.Run(endpoint.name+"/"+tc.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
				defer cancel()
				dir := t.TempDir()
				worldDir := filepath.Join(dir, "world")
				dimDir := world.DimensionDir(worldDir, "minecraft:overworld")
				rows := make(map[[2]int32][]map[string]any)
				for i, column := range tc.columns {
					x, z := float64(column[0]*16)+1.5, float64(column[1]*16)+7.5
					boat := nativeBoatRegionFixture(boatID, x, fmt.Sprintf("BatchBoat%d", i))
					boat["Pos"] = nbt.List{Elem: nbt.TagDouble, Items: []any{x, -54.0, z}}
					neighbor := nativeBoatRegionFixture(neighborIDs[i], x+3, fmt.Sprintf("BatchNeighbor%d", i))
					neighbor["Pos"] = nbt.List{Elem: nbt.TagDouble, Items: []any{x + 3, -54.0, z}}
					rows[column] = []map[string]any{boat, neighbor}
				}
				if err := world.MergeEntityRegions(dimDir, world.RegionDeflate, rows); err != nil {
					t.Fatal(err)
				}
				for i, column := range tc.columns {
					assertBoatRegionRoots(t, worldDir, column, boatText, neighborText[i])
				}
				addr, stop := endpoint.boot(t, dir)
				defer stop()
				watcher := compactSaveOpen(t, ctx, addr, 776, nativeBoatRiderObserver)
				defer watcher.Close()
				for _, target := range []string{uuidToken, boats[0], boats[1]} {
					expectNativeBoatLookup(t, watcher, "data get entity "+target+" Pos", missingEntity, "")
				}
				from, to := tc.columns[0], tc.columns[1]
				if tc.reverse {
					from, to = to, from
				}
				force := fmt.Sprintf("forceload add %d %d %d %d", from[0]*16, from[1]*16, to[0]*16, to[1]*16)
				movingBorderReply(t, capturePlayCommand(t, watcher, force), "commands.forceload.added.multiple")
				for i, uuid := range neighborIDs {
					selector := fmt.Sprintf("@e[type=minecraft:oak_boat,tag=BatchNeighbor%d,limit=1]", i)
					pollWireFeedback(t, ctx, watcher, "data get entity "+selector+" UUID", "commands.data.entity.query",
						func(text string) bool { return strings.Contains(text, fmt.Sprint(uuid[0])) })
				}
				winner := 0
				if tc.eitherWinner {
					// The official server kept each position in separate runs
					// of this exact cross-region fixture.
					if err := watcher.Command("data get entity " + boats[0] + " Pos"); err != nil {
						t.Fatal(err)
					}
					if waitWireFeedback(t, ctx, watcher, "") == missingEntity {
						winner = 1
					}
				}
				loser := 1 - winner
				column := tc.columns[winner]
				pose := fmt.Sprintf("[%.1fd, -54.0d, %.1fd]", float64(column[0]*16)+1.5, float64(column[1]*16)+7.5)
				t.Logf("winning column %v", column)
				expectNativeBoatLookup(t, watcher, "data get entity "+uuidToken+" Pos", "commands.data.entity.query", pose)
				expectNativeBoatLookup(t, watcher, "data get entity "+boats[winner]+" Pos", "commands.data.entity.query", pose)
				expectNativeBoatLookup(t, watcher, "data get entity "+boats[loser]+" Pos", missingEntity, "")
				movingBorderReply(t, capturePlayCommand(t, watcher, "save-all flush"), "commands.save.success")
				stop()
				assertBoatRegionRoots(t, worldDir, tc.columns[winner], boatText, neighborText[winner])
				assertBoatRegionRoots(t, worldDir, tc.columns[loser], neighborText[loser])
			})
		}
	}
}
