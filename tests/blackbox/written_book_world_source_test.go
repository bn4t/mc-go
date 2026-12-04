//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestWrittenBookWorldSourceParity checks entity and block NBT pages on
// first open and independently confirms the original sources are intact.
func TestWrittenBookWorldSourceParity(t *testing.T) {
	const reader = "BookWorldReader"
	const loot = "minecraft:chests/simple_dungeon"
	positions := [2][3]int32{{4, -60, 0}, {7, -60, 0}}
	lootSeeds := [2]int64{-519, 827}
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
			movingBorderReply(t, d.command("tp @s 0.5 -60 0.5 0 0"), "commands.teleport.success.location.single")
			movingBorderReply(t, d.command("experience set @s 7 levels"), "commands.experience.set.levels.success.single")
			for i, pos := range positions {
				coords := fmt.Sprintf("%d %d %d", pos[0], pos[1], pos[2])
				place := fmt.Sprintf(`setblock %s minecraft:chest{LootTable:%q}`, coords, loot)
				movingBorderReply(t, d.command(place), "commands.setblock.success")
				setSeed := fmt.Sprintf(`data merge block %s {LootTableSeed:%dL}`, coords, lootSeeds[i])
				movingBorderReply(t, d.command(setSeed), "commands.data.block.modified")
			}

			readSources := func(t *testing.T, transaction int32) [2]map[string]any {
				t.Helper()
				owner := queryWrittenBookWorldSource(t, ctx, client, transaction, nil)
				wantPosition := nbt.List{Elem: nbt.TagDouble, Items: []any{0.5, float64(-60), 0.5}}
				if owner["XpLevel"] != int32(7) || !reflect.DeepEqual(owner["Pos"], wantPosition) {
					t.Fatalf("owner source XpLevel=%T %#v position=%#v", owner["XpLevel"], owner["XpLevel"], owner["Pos"])
				}
				var chests [2]map[string]any
				for i, position := range positions {
					chest := queryWrittenBookWorldSource(t, ctx, client, transaction+int32(i+1), &position)
					_, unpacked := chest["Items"]
					if chest["LootTable"] != loot || chest["LootTableSeed"] != lootSeeds[i] || unpacked {
						t.Fatalf("block source %v must retain its unopened loot table and TagLong seed: %#v", position, chest)
					}
					chests[i] = chest
				}
				return chests
			}
			for i, trial := range []struct {
				name, title string
				pageSource  string
				input, want map[string]any
			}{
				{
					name:       "Owner entity NBT",
					title:      "Owner entity",
					pageSource: `[{raw:{nbt:"XpLevel",entity:"@s"},filtered:"Literal owner control"}]`,
					input: map[string]any{
						"raw":      map[string]any{"nbt": "XpLevel", "entity": "@s"},
						"filtered": "Literal owner control",
					},
					want: map[string]any{"raw": writtenBookWorldNumber("7", false), "filtered": "Literal owner control"},
				},
				{
					name:       "Absolute and relative block NBT",
					title:      "Block coordinates",
					pageSource: `[{raw:{nbt:"LootTableSeed",block:"4 -60 0"},filtered:{nbt:"LootTableSeed",block:"~7 ~ ~"}}]`,
					input: map[string]any{
						"raw":      map[string]any{"nbt": "LootTableSeed", "block": "4 -60 0"},
						"filtered": map[string]any{"nbt": "LootTableSeed", "block": "~7 ~ ~"},
					},
					want: map[string]any{
						"raw": writtenBookWorldNumber("-519", true), "filtered": writtenBookWorldNumber("827", true),
					},
				},
			} {
				t.Run(trial.name, func(t *testing.T) {
					d := movingBorderDriver{t: t, ctx: ctx, client: client}
					baseTransaction := int32(20 + 10*i)
					beforeSources := readSources(t, baseTransaction)
					seed := dynamicBookSeed{
						inventorySlot: "weapon.mainhand", menuSlot: 36, title: trial.title, generation: 1, pages: trial.pageSource,
					}
					wire := seedWrittenHotbarBook(t, ctx, client, seed)
					before := queryWrittenHotbarBook(t, ctx, client, baseTransaction+3, seed, wire.read)
					wantBefore := nbt.List{Elem: nbt.TagCompound, Items: []any{trial.input}}
					if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], wantBefore) {
						t.Fatalf("unexpected unresolved book %#v, want pages %#v", before, wantBefore)
					}

					lastState := wire.state
					wire.events = nil
					var use protocol.Buffer
					use.VarInt(0)
					use.VarInt(int32(i + 1))
					use.Float(0)
					use.Float(0)
					if err := client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
						t.Fatal(err)
					}
					after := queryWrittenHotbarBook(t, ctx, client, baseTransaction+4, seed, wire.read)
					wire.events = append(wire.events, dynamicBookEvent{id: server.IDPlayTagQueryCB})
					fence, stop := context.WithTimeout(ctx, 15*time.Second)
					err := compactSaveFence(fence, client, fmt.Sprintf("book-world-used-%d", i), wire.read)
					stop()
					if err != nil {
						t.Fatal(err)
					}

					wire.checkOpen("first world-source page use", 0, seed, lastState, true, trial.want)
					wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{trial.want}}
					if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
						t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
							after["resolved"], after["pages"], wantPages)
					}
					if afterSources := readSources(t, baseTransaction+5); !reflect.DeepEqual(beforeSources, afterSources) {
						t.Fatalf("opening changed chest source snapshots from %#v to %#v", beforeSources, afterSources)
					}
					d.expectAge(age)
					t.Logf("window 0 state %d to %d: resolved page delivered before Open Book", lastState, wire.state)
				})
			}
		})
	}
}

func writtenBookWorldNumber(text string, long bool) map[string]any {
	items := []any{map[string]any{"color": "gold", "text": text}}
	if long {
		items = append(items, map[string]any{"color": "red", "text": "L"})
	}
	return map[string]any{"text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: items}}
}

func queryWrittenBookWorldSource(t *testing.T, ctx context.Context, client *conformance.PlayClient, transaction int32, position *[3]int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	packetID := int32(server.IDPlayEntityTagQuerySB)
	if position == nil {
		query.VarInt(client.EntityID)
	} else {
		packetID = server.IDPlayBlockEntityTagQuerySB
		query.Position(position[0], position[1], position[2])
	}
	if err := client.SendPacket(packetID, query.Bytes()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	packet, err := client.WaitPacket(ctx, func(p conformance.Packet) bool { return p.ID == server.IDPlayTagQueryCB })
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(packet.Data)
	got, idErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if got != transaction || idErr != nil || tagErr != nil || !ok || r.Len() != 0 {
		t.Fatalf("source Tag Query transaction=%d want=%d, type=%T remaining=%d errors=%v %v", got, transaction, value, r.Len(), idErr, tagErr)
	}
	return root
}
