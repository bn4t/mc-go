//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

type cartographerReceipt struct {
	bodies [][]byte
	stock  []nbt.List
	files  map[string]any
}

func TestCartographerExplorerMapParity(t *testing.T) {
	const actor = "ExploreTrade"
	goWorld := filepath.Join(t.TempDir(), "world")
	props := map[string]string{"level-type": "minecraft:normal", "generator-settings": "{}", "level-seed": "12345", "generate-structures": "true", "view-distance": "2", "simulation-distance": "2", "command-spam-threshold-seconds": "0"}
	targets := requireBlackboxFiles(t, props, map[string]string{"ops.json": opsJSONFor(actor)}, func(s *server.Server) {
		s.WorldDir = goWorld
		s.LevelType = server.LevelTypeNormal
		s.WorldSeed = 12345
		s.GenerateStructures = true
		s.ViewDistance = 2
		s.SimulationDistance = 2
		s.SetOpLevel(actor, 4)
	})
	defer targets.cleanup()
	want := captureExplorerTrades(t, "vanilla", targets.vanilla, filepath.Join(vanillaDirForDebug, "world"), actor, 9, 14)
	got := captureExplorerTrades(t, "mc-go", targets.mcgo, goWorld, actor, 9, 14)
	compareExplorerTrades(t, want, got)
}

func compareExplorerTrades(t *testing.T, want, got cartographerReceipt) {
	t.Helper()
	if len(want.bodies) == 0 || len(got.bodies) != len(want.bodies) || len(got.stock) != len(want.stock) || len(got.files) != len(want.files) {
		t.Fatal("incomplete explorer stock")
	}
	for i, body := range want.bodies {
		if !bytes.Equal(body, got.bodies[i]) {
			t.Errorf("window %d vanilla %x, mc-go %x", i+1, body, got.bodies[i])
		}
		if !reflect.DeepEqual(want.stock[i], got.stock[i]) {
			t.Errorf("window %d recipes vanilla %#v, mc-go %#v", i+1, want.stock[i], got.stock[i])
		}
	}
	for key, expected := range want.files {
		if !reflect.DeepEqual(got.files[key], expected) {
			t.Errorf("native map %s differs", key)
		}
	}
}

func captureExplorerTrades(t *testing.T, label, addr, root, actor string, shops, total int) cartographerReceipt {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	c, err := conformance.OpenPlay(ctx, conformance.Config{Endpoint: addr, Protocol: 776, Username: actor, Timeout: 3 * time.Minute})
	if err != nil {
		t.Fatalf("%s join: %v", label, err)
	}
	defer c.Close()
	// Cold normal-world generation can take several batches after
	// the teleport. Still require the exact column and its batch end.
	placePlayerWithColumnTimeout(t, ctx, c, [3]float64{8.5, 240, .5}, 2*time.Minute)
	p := &entityReachProbe{movingBorderDriver: &movingBorderDriver{t: t, ctx: ctx, client: c}}
	movingBorderReply(t, p.command("tick freeze"), "commands.tick.status.frozen")
	p.command("time set midnight")
	p.command("gamemode survival")
	p.command("gamerule minecraft:spawn_mobs false")
	enableInventoryClock(p)
	var got cartographerReceipt
	for i, tc := range []struct {
		level, seed int
		region      string
		next        int32
	}{
		{2, 123, "plains", 92720},
		{3, 123, "plains", 504918},
		{5, 123, "plains", 504918},
		{2, 1, "swamp", 192146},
		{2, 3, "savanna", 340934},
		{2, 7, "taiga", 738908},
		{2, 123, "plains", 92720},
		{3, 123, "plains", 504918},
		{5, 123, "plains", 504918},
	} {
		if i >= shops {
			break
		}
		tag := fmt.Sprintf("shop%d_%d", total, i)
		movingBorderReply(t, p.command(fmt.Sprintf("random reset * %d false false", tc.seed)), "commands.random.reset.all.success")
		cmd := fmt.Sprintf(`summon villager 10.5 240 .5 {Tags:[%q],NoAI:1b,NoGravity:1b,Silent:1b,PersistenceRequired:1b,VillagerData:{profession:"cartographer",level:%d,type:%q}}`, tag, tc.level, tc.region)
		if err := c.Command(cmd); err != nil {
			t.Fatal(err)
		}
		id := waitEntityAtBB(t, c, "villager", 10.5, 240, .5)
		if _, exists := p.query(id, nil)["Offers"]; exists {
			t.Fatalf("%s %s early generation", label, tag)
		}
		for hand := int32(0); hand < 2; hand++ {
			packets := merchantPackets(p, func() { askMerchant(p, id, hand) })
			if len(packets) != 3 || packets[0].ID != server.IDPlayOpenScreen || packets[1].ID != server.IDPlayContainerContent || packets[2].ID != server.IDPlayMerchantOffers {
				t.Fatalf("%s %s hand %d: wrong opening packets (%d)", label, tag, hand, len(packets))
			}
			win := byte(len(got.bodies) + 1)
			body := packets[2].Data
			if len(body) < 2 || body[0] != win || body[1] != 2 {
				t.Fatalf("%s %s expected two trades in window %d, got %x", label, tag, win, body)
			}
			if hand == 1 && !bytes.Equal(body[1:], got.bodies[len(got.bodies)-1][1:]) {
				t.Fatalf("%s %s regenerated after close", label, tag)
			}
			got.bodies = append(got.bodies, bytes.Clone(body))
			sendChatWirePacket(t, c, server.IDPlayCloseContainerSB, []byte{win})
			saved, _ := p.query(id, nil)["Offers"].(map[string]any)
			recipes, ok := saved["Recipes"].(nbt.List)
			if !ok || len(recipes.Items) != 2 {
				t.Fatalf("%s %s incomplete stock %#v", label, tag, saved)
			}
			got.stock = append(got.stock, recipes)
		}
		checkRandomSequenceCommand(t, c, fmt.Sprintf("random value 0..999999 minecraft:trade_set/cartographer/level_%d", tc.level), "commands.random.sample.success", tc.next)
		p.command("tp @e[tag=" + tag + ",limit=1] 70.5 240 30.5")
		t.Logf("%s %s %s level %d seed %d opened twice", label, tag, tc.region, tc.level, tc.seed)
	}
	if total == 3 {
		p.command("scoreboard objectives remove ShopClock")
	}
	if err := c.Command("save-all flush"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.WaitPacket(ctx, func(q conformance.Packet) bool {
		return q.ID == server.IDPlaySystemChatCB && chatKey(q.Data) == "commands.save.success"
	}); err != nil {
		t.Fatalf("%s save: %v", label, err)
	}
	got.files = readExplorerMaps(t, root, total)
	return got
}
func readExplorerMaps(t *testing.T, root string, count int) map[string]any {
	t.Helper()
	dir := filepath.Join(root, "data", "minecraft", "maps")
	paths, err := filepath.Glob(filepath.Join(dir, "*.dat"))
	if err != nil || len(paths) != count+1 {
		t.Fatalf("map index and %d records: %v %v", count, paths, err)
	}
	files := make(map[string]any, len(paths))
	for i := -1; i < count; i++ {
		key := fmt.Sprintf("%d.dat", i)
		if i == -1 {
			key = "last_id.dat"
		}
		f, err := os.Open(filepath.Join(dir, key))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := readGzipNBTBlackbox(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[key] = doc
		root, _ := doc.(map[string]any)
		data, _ := root["data"].(map[string]any)
		if i == -1 {
			if data["map"] != int32(count-1) {
				t.Fatalf("map index %#v", data)
			}
			continue
		}
		colors, _ := data["colors"].([]byte)
		if len(colors) != 128*128 || data["dimension"] != "minecraft:overworld" || data["scale"] != int8(2) || data["unlimitedTracking"] != int8(1) {
			t.Fatalf("invalid explorer map %s", key)
		}
		t.Logf("%s (%v,%v) colors %x", key, data["xCenter"], data["zCenter"], sha256.Sum256(colors))
	}
	return files
}
