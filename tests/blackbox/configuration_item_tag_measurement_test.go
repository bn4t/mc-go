package blackbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDatapackItemTagsConfigurationMeasurement(t *testing.T) {
	worldDir := t.TempDir()
	resources := map[string]string{
		"pack.mcmeta":                                        `{"pack":{"description":"item tag interop fixture","min_format":107,"max_format":107}}`,
		"data/interop/tags/item/base.json":                   `{"values":["minecraft:diamond","minecraft:iron_ingot","minecraft:diamond"]}`,
		"data/interop/tags/item/combined.json":               `{"values":["minecraft:stone","#interop:base",{"id":"interop:missing","required":false},"minecraft:diamond"]}`,
		"data/minecraft/tags/item/beacon_payment_items.json": `{"replace":true,"values":["minecraft:stone"]}`,
	}
	files := map[string]string{}
	for name, body := range resources {
		rel := filepath.Join("datapacks", "item_tag_probe", name)
		files[filepath.Join("world", rel)] = body
		path := filepath.Join(worldDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	servers := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = worldDir })
	defer servers.cleanup()
	diamond, iron, stone := world.ItemIDs["diamond"], world.ItemIDs["iron_ingot"], world.ItemIDs["stone"]
	for _, target := range []struct{ label, addr string }{{"vanilla", servers.vanilla}, {"mc-go", servers.mcgo}} {
		t.Run(target.label, func(t *testing.T) {
			_, tags := readSelectedRegistryStream(t, target.addr, []packStrings{{"minecraft", "core", "26.2"}})
			items := tags["minecraft:item"]
			for _, row := range []struct {
				name string
				want []int32
			}{
				{"interop:base", []int32{diamond, iron}},
				{"interop:combined", []int32{stone, diamond, iron}},
				{"minecraft:beacon_payment_items", []int32{stone}},
				{"minecraft:coals", []int32{world.ItemIDs["coal"], world.ItemIDs["charcoal"]}},
			} {
				members, present := items[row.name]
				t.Logf("%s present=%t members=%v", row.name, present, members)
				if !present || !slices.Equal(members, row.want) {
					t.Errorf("item tag %s = %v, present %t, want %v", row.name, members, present, row.want)
				}
			}
		})
	}
}
