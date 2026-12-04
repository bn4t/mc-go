//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

// TestWrittenBookSelectorParity verifies team-decorated selector pages in
// the first-open slot update and in the owner's live book.
func TestWrittenBookSelectorParity(t *testing.T) {
	const (
		reader     = "BookPageReader"
		peer       = "BookPagePeer"
		nearest    = "@a[x=0.5,y=-60,z=0.5,sort=nearest]"
		noMatch    = "@a[name=BookPageMissing]"
		literal    = "Literal anchor"
		readerMark = "[Reader] "
		peerMark   = "[Peer] "
	)
	seed := dynamicBookSeed{
		inventorySlot: "weapon.mainhand", menuSlot: 36, title: "Selector pages", generation: 1,
		pages: fmt.Sprintf(`[
			{raw:{selector:%q,color:"aqua",separator:{text:" / ",color:"green"},extra:[{text:" End"}]},filtered:{selector:%q,color:"red"}},
			{raw:{selector:"@s"},filtered:%q}
		]`, nearest, noMatch, literal),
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
			// Join the farther peer first so connection order differs
			// from the expected nearest-first result.
			watcher := compactSaveOpen(t, ctx, endpoint.address, 776, peer)
			client := compactSaveOpen(t, ctx, endpoint.address, 776, reader)
			go func() {
				for {
					if _, err := watcher.ReadPacket(ctx); err != nil {
						return
					}
				}
			}()

			d := movingBorderDriver{t: t, ctx: ctx, client: client}
			command := func(cmd, key string) { movingBorderReply(t, d.command(cmd), key) }
			command("tick freeze", "commands.tick.status.frozen")
			age := d.age()
			for _, actor := range []struct{ name, team, prefix, x string }{
				{reader, "bk_read", readerMark, "0.5"},
				{peer, "bk_peer", peerMark, "4.5"},
			} {
				command("team add "+actor.team, "commands.team.add.success")
				command(fmt.Sprintf("team modify %s prefix %q", actor.team, actor.prefix), "commands.team.option.prefix.success")
				command("team join "+actor.team+" "+actor.name, "commands.team.join.success.single")
				command("tp "+actor.name+" "+actor.x+" -60 0.5", "commands.teleport.success.location.single")
				token := "nearest-position-" + actor.team
				check := fmt.Sprintf("execute if entity @a[name=%s,x=%s,y=-60,z=0.5,distance=..0.001] run tellraw @s %q",
					actor.name, actor.x, token)
				confirmed := false
				for _, packet := range d.command(check) {
					confirmed = confirmed || compactSaveLiteralToken(packet, token)
				}
				if !confirmed {
					t.Fatalf("missing exact selector position receipt for %s", actor.name)
				}
			}

			wire := seedWrittenHotbarBook(t, ctx, client, seed)
			before := queryWrittenHotbarBook(t, ctx, client, 1, seed, wire.read)
			if flag := before["resolved"]; flag != nil && flag != int8(0) {
				t.Fatalf("initial resolved flag %#v", flag)
			}
			start, ok := before["pages"].(nbt.List)
			if !ok || start.Elem != nbt.TagCompound || len(start.Items) != 2 {
				t.Fatalf("invalid initial pages %#v", before["pages"])
			}
			first, _ := start.Items[0].(map[string]any)
			last, _ := start.Items[1].(map[string]any)
			raw, _ := first["raw"].(map[string]any)
			filtered, _ := first["filtered"].(map[string]any)
			self, _ := last["raw"].(map[string]any)
			if raw["selector"] != nearest || raw["color"] != "aqua" ||
				!reflect.DeepEqual(raw["separator"], map[string]any{"text": " / ", "color": "green"}) ||
				filtered["selector"] != noMatch || filtered["color"] != "red" ||
				self["selector"] != "@s" || last["filtered"] != literal {
				t.Fatalf("invalid initial selector pages %#v", start)
			}

			lastState, after := openWrittenHotbarBook(t, ctx, client, seed, wire)

			want := []map[string]any{
				{
					"raw": map[string]any{"color": "aqua", "text": "", "extra": nbt.List{Elem: nbt.TagCompound, Items: []any{
						writtenSelectorDisplay(reader, readerMark),
						map[string]any{"color": "green", "text": " / "},
						writtenSelectorDisplay(peer, peerMark),
						map[string]any{"": " End"},
					}}},
					"filtered": map[string]any{"color": "red", "text": ""},
				},
				{"raw": writtenSelectorDisplay(reader, readerMark), "filtered": literal},
			}
			wire.checkOpen("first selector page use", 0, seed, lastState, true, want...)
			wantPages := nbt.List{Elem: nbt.TagCompound, Items: []any{want[0], want[1]}}
			if after["resolved"] != int8(1) || !reflect.DeepEqual(after["pages"], wantPages) {
				t.Fatalf("owner resolved=%#v pages=%#v, want resolved pages=%#v",
					after["resolved"], after["pages"], wantPages)
			}
			d.expectAge(age)
			t.Logf("window 0 state %d to %d: two resolved selector pages delivered before Open Book", lastState, wire.state)
		})
	}
}

func writtenSelectorDisplay(name, prefix string) map[string]any {
	uuid := offlineUUIDBlackbox(name)
	parts := make([]int32, 4)
	for i := range parts {
		parts[i] = int32(binary.BigEndian.Uint32(uuid[4*i:]))
	}
	return map[string]any{
		"text": "", "insertion": name,
		"extra":       nbt.List{Elem: nbt.TagString, Items: []any{prefix, name, ""}},
		"click_event": map[string]any{"action": "suggest_command", "command": "/tell " + name + " "},
		"hover_event": map[string]any{"action": "show_entity", "id": "minecraft:player", "name": name, "uuid": parts},
	}
}

func seedWrittenHotbarBook(t *testing.T, ctx context.Context, client *conformance.PlayClient, seed dynamicBookSeed) *dynamicBookWire {
	t.Helper()
	wire := dynamicBookWire{t: t, stacks: make(map[int16]server.ItemStack)}
	pages := strings.NewReplacer("\n", "", "\t", "").Replace(seed.pages)
	cmd := fmt.Sprintf(`item replace entity @s %s with minecraft:written_book[written_book_content={title:{raw:%q,filtered:%q},author:"Fixture",generation:%d,pages:%s}]`,
		seed.inventorySlot, seed.title, seed.title+" filtered", seed.generation, pages)
	if err := client.Command(cmd); err != nil {
		t.Fatal(err)
	}
	var replies []conformance.Packet
	fence, done := context.WithTimeout(ctx, 15*time.Second)
	err := compactSaveFence(fence, client, "written-book-ready", func(p conformance.Packet) {
		wire.read(p)
		if p.ID == server.IDPlaySystemChatCB {
			replies = append(replies, p)
		}
	})
	done()
	if err != nil {
		t.Fatal(err)
	}
	movingBorderReply(t, replies, "commands.item.entity.set.success.single")
	slotReady := func() bool {
		stack := wire.stacks[seed.menuSlot]
		return stack.ID == world.ItemIDs["written_book"] && stack.Count == 1 && wire.stateSeen &&
			strings.HasPrefix(stack.BookWritten, fmt.Sprintf("%q/", seed.title)) && strings.HasSuffix(stack.BookWritten, "|false")
	}
	if !slotReady() {
		receipt, stop := context.WithTimeout(ctx, 15*time.Second)
		_, err := client.WaitPacket(receipt, func(p conformance.Packet) bool {
			wire.read(p)
			return slotReady()
		})
		stop()
		if err != nil {
			t.Fatalf("unresolved held book receipt: %v", err)
		}
	}
	return &wire
}

func openWrittenHotbarBook(t *testing.T, ctx context.Context, client *conformance.PlayClient, seed dynamicBookSeed, wire *dynamicBookWire) (int32, map[string]any) {
	t.Helper()
	lastState := wire.state
	wire.events = nil
	var use protocol.Buffer
	use.VarInt(0)
	use.VarInt(1)
	use.Float(0)
	use.Float(0)
	if err := client.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	after := queryWrittenHotbarBook(t, ctx, client, 2, seed, wire.read)
	wire.events = append(wire.events, dynamicBookEvent{id: server.IDPlayTagQueryCB})
	fence, done := context.WithTimeout(ctx, 15*time.Second)
	err := compactSaveFence(fence, client, "written-book-used", wire.read)
	done()
	if err != nil {
		t.Fatal(err)
	}
	return lastState, after
}

func queryWrittenHotbarBook(t *testing.T, ctx context.Context, c *conformance.PlayClient, tx int32, seed dynamicBookSeed, observe func(conformance.Packet)) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(c.EntityID)
	if err := c.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	p, err := c.WaitPacket(ctx, func(p conformance.Packet) bool {
		observe(p)
		return p.ID == server.IDPlayTagQueryCB
	})
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(p.Data)
	id, idErr := protocol.ReadVarInt(r)
	value, tagErr := nbt.ReadUnnamed(r)
	root, ok := value.(map[string]any)
	if idErr != nil || tagErr != nil || id != tx || !ok || r.Len() != 0 {
		t.Fatalf("invalid owner Tag Query id=%d want=%d tag=%T remaining=%d errors=%v %v", id, tx, value, r.Len(), idErr, tagErr)
	}
	if slot := root["SelectedItemSlot"]; slot != int32(0) {
		t.Fatalf("selected slot = %#v, want hotbar.0", slot)
	}
	inventory, _ := root["Inventory"].(nbt.List)
	for _, entry := range inventory.Items {
		item, _ := entry.(map[string]any)
		if item["Slot"] != int8(0) {
			continue
		}
		components, _ := item["components"].(map[string]any)
		book, _ := components["minecraft:written_book_content"].(map[string]any)
		title, _ := book["title"].(map[string]any)
		if item["id"] != "minecraft:written_book" || item["count"] != nil && item["count"] != int32(1) ||
			title["raw"] != seed.title || title["filtered"] != seed.title+" filtered" ||
			book["author"] != "Fixture" || book["generation"] != seed.generation {
			t.Fatalf("unexpected written book in hotbar.0: %#v", item)
		}
		return book
	}
	t.Fatal("owner has no stack in hotbar.0")
	return nil
}
