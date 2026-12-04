//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestWrittenBookMobSourceParity checks pages from a selected non-owner
// entity and from a valid selector with no matches.
func TestWrittenBookMobSourceParity(t *testing.T) {
	const (
		reader   = "BookMobReader"
		nearest  = "@e[type=minecraft:pig,tag=bk_nbt_source,sort=nearest,limit=1]"
		empty    = "@e[type=minecraft:pig,tag=bk_nbt_source,tag=bk_nbt_absent]"
		literal  = "Literal mob control"
		fallback = "Literal empty control"
	)
	mobs := [2]bookMobSource{
		{uuid: [4]int32{412, 413, 414, 415}, marker: "bk_nbt_far", x: 8.5, health: 6.75},
		{uuid: [4]int32{422, 423, 424, 425}, marker: "bk_nbt_near", x: 3.5, health: 3.25},
	}
	seed := dynamicBookSeed{
		inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Mob NBT sources", generation: 1,
		pages: fmt.Sprintf(`[{raw:{nbt:"Health",entity:%q},filtered:%q},{raw:{nbt:"Health",entity:%q},filtered:%q}]`,
			nearest, literal, empty, fallback),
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

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, reader)
			placeNoteUsePlayer(t, ctx, client, [3]float64{0.5, -60, 0.5})
			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			var ids [2]int32
			// Spawn the farther pig first so insertion order does
			// not already have the requested nearest ordering.
			for i, mob := range mobs {
				ids[i] = spawnWrittenBookMobSource(t, ctx, client, mob, i)
			}
			if ids[0] == ids[1] || ids[0] == client.EntityID || ids[1] == client.EntityID {
				t.Fatalf("ambiguous source entity IDs %v for owner %d", ids, client.EntityID)
			}
			readSources := func(transaction int32) {
				for i, mob := range mobs {
					entity := queryWrittenBookMob(t, ctx, client, ids[i], transaction+int32(i))
					wantPosition := nbt.List{Elem: nbt.TagDouble, Items: []any{mob.x, float64(-60), 0.5}}
					tags, ok := entity["Tags"].(nbt.List)
					if !ok || tags.Elem != nbt.TagString || !slices.Contains(tags.Items, any(mob.marker)) ||
						!slices.Contains(tags.Items, any("bk_nbt_source")) || entity["Health"] != mob.health ||
						!reflect.DeepEqual(entity["Pos"], wantPosition) || !reflect.DeepEqual(entity["UUID"], mob.uuid[:]) {
						t.Fatalf("wrong typed mob source %s: %#v", mob.marker, entity)
					}
					t.Logf("source %s entity=%d health=%T %#v pos=%#v", mob.marker, ids[i], entity["Health"], entity["Health"], entity["Pos"])
				}
			}
			readSources(220)
			checkSelector := func(condition, marker string) {
				t.Helper()
				command := fmt.Sprintf("execute %s run tellraw %s %q", condition, reader, marker)
				if !slices.ContainsFunc(d.command(command), func(p conformance.Packet) bool {
					return compactSaveLiteralToken(p, marker)
				}) {
					t.Fatalf("missing exact selector witness %s", marker)
				}
			}
			checkSelector("as "+nearest+" if entity @s[tag=bk_nbt_near]", "book-mob-nearest")
			checkSelector("unless entity "+empty, "book-mob-empty")

			wire := seedWrittenHotbarBook(t, ctx, client, seed)
			before := queryWrittenHotbarBook(t, ctx, client, 1, seed, wire.read)
			wantInput := nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"raw": map[string]any{"nbt": "Health", "entity": nearest}, "filtered": literal},
				map[string]any{"raw": map[string]any{"nbt": "Health", "entity": empty}, "filtered": fallback},
			}}
			if flag := before["resolved"]; flag != nil && flag != int8(0) || !reflect.DeepEqual(before["pages"], wantInput) {
				t.Fatalf("invalid unresolved book input %#v", before)
			}
			state, after := openWrittenHotbarBook(t, ctx, client, seed, wire)
			want := []map[string]any{
				{
					"raw": map[string]any{
						"text": "",
						"extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
							map[string]any{"color": "gold", "text": "3.25"},
							map[string]any{"color": "red", "text": "f"},
						}},
					},
					"filtered": literal,
				},
				{"raw": "", "filtered": fallback},
			}
			wire.checkOpen("first mob-source page use", 0, seed, state, true, want...)
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{want[0], want[1]}}
			if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
				t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
					after["resolved"], after["pages"], wantPages)
			}
			t.Logf("resolved selected mob and empty-selector pages before Open Book, window 0 state %d to %d", state, wire.state)
			readSources(222)
			d.expectAge(age)
		})
	}
}

type bookMobSource struct {
	uuid   [4]int32
	marker string
	x      float64
	health float32
}

func spawnWrittenBookMobSource(t *testing.T, ctx context.Context, client *conformance.PlayClient, mob bookMobSource, index int) int32 {
	t.Helper()
	var uuid [16]byte
	for i, word := range mob.uuid {
		binary.BigEndian.PutUint32(uuid[i*4:], uint32(word))
	}
	cmd := fmt.Sprintf(`summon minecraft:pig %g -60 0.5 {UUID:[I;%d,%d,%d,%d],NoAI:1b,NoGravity:1b,Silent:1b,Health:%gf,Tags:["bk_nbt_source",%q]}`,
		mob.x, mob.uuid[0], mob.uuid[1], mob.uuid[2], mob.uuid[3], mob.health, mob.marker)
	if err := client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	var id int32
	var replies []conformance.Packet
	observe := func(p conformance.Packet) {
		if p.ID == server.IDPlaySystemChatCB {
			replies = append(replies, p)
		}
		if p.ID != server.LatestVersion().IDs.PlaySpawnEntity {
			return
		}
		r := protocol.NewPacketReader(p.Data)
		entity, a := r.VarInt()
		gotUUID, b := r.UUID()
		entityType, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			t.Fatalf("invalid add entity header %x", p.Data)
		}
		if gotUUID == uuid {
			if entityType != server.LatestVersion().IDs.EntityTypePig || entity <= 0 {
				t.Fatalf("unexpected pig ID or type %d/%d for %s", entity, entityType, mob.marker)
			}
			id = entity
		}
	}
	noteUseFence(t, ctx, client, fmt.Sprintf("book-mob-spawn-%d", index), observe)
	movingBorderReply(t, replies, "commands.summon.success")
	if id == 0 {
		waitNoteUsePacket(t, ctx, client, "typed source spawn "+mob.marker, func(p conformance.Packet) bool {
			observe(p)
			return id != 0
		})
	}
	return id
}

func queryWrittenBookMob(t *testing.T, ctx context.Context, client *conformance.PlayClient, id, transaction int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(id)
	if err := client.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	packet := waitNoteUsePacket(t, ctx, client, fmt.Sprintf("source entity tag %d", transaction), func(p conformance.Packet) bool {
		return p.ID == server.IDPlayTagQueryCB
	})
	r := bytes.NewReader(packet.Data)
	got, a := protocol.ReadVarInt(r)
	value, b := nbt.ReadUnnamed(r)
	tag, ok := value.(map[string]any)
	if a != nil || b != nil || got != transaction || !ok || r.Len() != 0 {
		t.Fatalf("invalid entity tag query %d: got=%d type=%T remaining=%d errors=%v/%v", transaction, got, value, r.Len(), a, b)
	}
	return tag
}
