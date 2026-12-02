package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type configRegistryEntry struct {
	name    string
	present bool
	payload any
}

type configRegistryReceipt struct {
	key     string
	entries []configRegistryEntry
}

type configTags map[string]map[string][]int32

func readSelectedRegistryStream(t *testing.T, addr string, selection []packStrings) ([]configRegistryReceipt, configTags) {
	t.Helper()
	c, pr, pw := loginStart(t, addr, "PackSelection")
	defer c.Close()
	readLoginSuccess(t, pr, pw, addr)
	if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	advertised, _ := scanConfigForKnownPacks(t, addr, pr)
	if !slices.Equal(advertised, []packStrings{{"minecraft", "core", "26.2"}}) {
		t.Fatalf("%s advertised packs = %+v", addr, advertised)
	}
	var reply protocol.Buffer
	reply.VarInt(int32(len(selection)))
	for _, pack := range selection {
		reply.String(pack.namespace)
		reply.String(pack.id)
		reply.String(pack.version)
	}
	if err := pw.WritePacket(server.IDConfigKnownPacks, reply.Bytes()); err != nil {
		t.Fatal(err)
	}

	var registries []configRegistryReceipt
	seen := map[string]bool{}
	var tags configTags
	for {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatalf("%s registry stream: %v", addr, err)
		}
		switch p.ID {
		case server.IDConfigRegistryData:
			registry := decodeSelectedRegistry(t, p.Data)
			if tags != nil || seen[registry.key] {
				t.Fatalf("%s unexpected registry %s", addr, registry.key)
			}
			seen[registry.key] = true
			registries = append(registries, registry)
		case server.IDConfigUpdateTags:
			if tags != nil {
				t.Fatalf("%s duplicate Update Tags", addr)
			}
			tags = decodeConfigurationTags(t, p.Data)
		case server.IDConfigFinish:
			if len(tags) == 0 || len(p.Data) != 0 || !seen["minecraft:dimension_type"] || !seen["minecraft:worldgen/biome"] {
				t.Fatalf("%s incomplete configuration: registries=%d tag groups=%d finish=%x", addr, len(registries), len(tags), p.Data)
			}
			return registries, tags
		}
	}
}

func decodeSelectedRegistry(t *testing.T, body []byte) configRegistryReceipt {
	t.Helper()
	r := bytes.NewReader(body)
	key, err := protocol.ReadString(r)
	if err != nil {
		t.Fatal(err)
	}
	n, err := protocol.ReadVarInt(r)
	if err != nil || n < 0 || int64(n)*2 > int64(r.Len()) {
		t.Fatalf("%s registry count = %d, error %v", key, n, err)
	}
	entries := make([]configRegistryEntry, 0, n)
	seen := map[string]bool{}
	for range n {
		name, err := protocol.ReadString(r)
		if err != nil || seen[name] {
			t.Fatalf("%s invalid or duplicate entry %q: %v", key, name, err)
		}
		seen[name] = true
		present, err := r.ReadByte()
		if err != nil || present > 1 {
			t.Fatalf("%s %s payload flag = %d, error %v", key, name, present, err)
		}
		entry := configRegistryEntry{name: name, present: present == 1}
		if entry.present {
			entry.payload, err = nbt.ReadUnnamed(r)
			if err != nil || entry.payload == nil {
				t.Fatalf("%s %s missing registry payload: %v", key, name, err)
			}
		}
		entries = append(entries, entry)
	}
	if r.Len() != 0 {
		t.Fatalf("%s has %d trailing bytes", key, r.Len())
	}
	return configRegistryReceipt{key, entries}
}

func decodeConfigurationTags(t *testing.T, body []byte) configTags {
	t.Helper()
	r := protocol.NewPacketReader(body)
	count := func(label string, minBytes int) int32 {
		n, err := r.VarInt()
		if err != nil || n < 0 || int64(n)*int64(minBytes) > int64(r.Remaining()) {
			t.Fatalf("Update Tags %s count %d: %v", label, n, err)
		}
		return n
	}

	groups := make(configTags)
	for range count("registry", 2) {
		key, err := r.String()
		if err != nil || key == "" || groups[key] != nil {
			t.Fatalf("Update Tags invalid or duplicate registry %q: %v", key, err)
		}
		tags := make(map[string][]int32)
		for range count(key, 2) {
			name, err := r.String()
			if err != nil || name == "" || tags[name] != nil {
				t.Fatalf("Update Tags %s invalid or duplicate tag %q: %v", key, name, err)
			}
			members := make([]int32, count(name, 1))
			for i := range members {
				id, err := r.VarInt()
				if err != nil || id < 0 {
					t.Fatalf("Update Tags %s %s member %d = %d: %v", key, name, i, id, err)
				}
				members[i] = id
			}
			tags[name] = members
		}
		groups[key] = tags
	}
	if r.Remaining() != 0 {
		t.Fatalf("Update Tags has %d trailing bytes", r.Remaining())
	}
	return groups
}

func checkConfigurationTags(t *testing.T, got, want configTags) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("Update Tags registry count = %d, want %d", len(got), len(want))
	}
	var tagCount, memberCount int
	for key, tags := range want {
		gotTags, present := got[key]
		if !present || len(gotTags) != len(tags) {
			t.Fatalf("Update Tags %s tag count = %d, present %t, want %d", key, len(gotTags), present, len(tags))
		}
		tagCount += len(tags)
		for name, members := range tags {
			gotMembers, ok := gotTags[name]
			if !ok || !slices.Equal(gotMembers, members) {
				t.Fatalf("Update Tags %s %s = %v, present %t, want %v", key, name, gotMembers, ok, members)
			}
			memberCount += len(members)
		}
	}
	t.Logf("Update Tags: %d registry groups, %d tags, %d members", len(want), tagCount, memberCount)
	if len(want) != 15 || tagCount != 697 || memberCount != 8644 {
		t.Fatal("want 15 default tag groups, 697 tags and 8644 members")
	}
}

func TestKnownPackRegistryPayloadParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	core := packStrings{"minecraft", "core", "26.2"}
	for _, tc := range []struct {
		name      string
		selection []packStrings
		omitted   int
	}{
		{"empty", nil, 0},
		{"matching", []packStrings{core}, 397},
		{"different version", []packStrings{{"minecraft", "core", "26.1"}}, 0},
		{"extra pack", []packStrings{core, {"interop", "extra", "1"}}, 0},
		{"duplicate", []packStrings{core, core}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want, wantTags := readSelectedRegistryStream(t, tg.vanilla, tc.selection)
			count, omitted := 0, 0
			for _, reg := range want {
				count += len(reg.entries)
				for _, entry := range reg.entries {
					if !entry.present {
						omitted++
					}
				}
			}
			t.Logf("vanilla: %d registries, %d entries, %d omitted payloads", len(want), count, omitted)
			if len(want) != 29 || count != 397 || omitted != tc.omitted {
				t.Fatalf("vanilla registry coverage changed, want 29 registries, 397 entries and %d omitted payloads", tc.omitted)
			}
			got, gotTags := readSelectedRegistryStream(t, tg.mcgo, tc.selection)
			if len(got) != len(want) {
				t.Fatalf("registry count = %d, want %d", len(got), len(want))
			}
			for i, reg := range want {
				if got[i].key != reg.key || len(got[i].entries) != len(reg.entries) {
					t.Fatalf("registry %d = %s (%d entries), want %s (%d entries)", i, got[i].key, len(got[i].entries), reg.key, len(reg.entries))
				}
				for j, entry := range reg.entries {
					if !reflect.DeepEqual(got[i].entries[j], entry) {
						t.Fatalf("%s entry %d = %+v, want %+v", reg.key, j, got[i].entries[j], entry)
					}
				}
			}
			checkConfigurationTags(t, gotTags, wantTags)
		})
	}
}

func TestKnownPackRegistryOverlayParity(t *testing.T) {
	worldDir := t.TempDir()
	resources := map[string]string{
		"pack.mcmeta": `{"pack":{"description":"configuration interoperability fixture","min_format":107,"max_format":107}}`,
		"data/minecraft/test_environment/default.json": `{"type":"minecraft:all_of","definitions":[{"type":"minecraft:difficulty","difficulty":"easy"}]}`,
		"data/interop/test_environment/added.json":     `{"type":"minecraft:all_of","definitions":[]}`,
	}
	wantPayloads := map[string]any{
		"interop:added": map[string]any{
			"type":        "minecraft:all_of",
			"definitions": nbt.List{Elem: nbt.TagEnd, Items: []any{}},
		},
		"minecraft:default": map[string]any{
			"type": "minecraft:all_of",
			"definitions": nbt.List{Elem: nbt.TagCompound, Items: []any{
				map[string]any{"type": "minecraft:difficulty", "difficulty": "easy"},
			}},
		},
	}
	files := map[string]string{}
	for name, data := range resources {
		rel := filepath.Join("datapacks", "interop_fixture", name)
		files[filepath.Join("world", rel)] = data
		path := filepath.Join(worldDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) { s.WorldDir = worldDir })
	defer tg.cleanup()
	for _, target := range []struct{ label, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.label, func(t *testing.T) {
			registries, _ := readSelectedRegistryStream(t, target.addr, []packStrings{{"minecraft", "core", "26.2"}})
			var present, environments []string
			for _, registry := range registries {
				for _, entry := range registry.entries {
					if registry.key == "minecraft:test_environment" {
						environments = append(environments, entry.name)
						if want := wantPayloads[entry.name]; !reflect.DeepEqual(entry.payload, want) {
							t.Fatalf("%s payload = %#v, want %#v", entry.name, entry.payload, want)
						}
					}
					if entry.present {
						present = append(present, registry.key+"/"+entry.name)
					}
				}
			}
			slices.Sort(environments)
			slices.Sort(present)
			if !slices.Equal(environments, []string{"interop:added", "minecraft:default"}) {
				t.Fatalf("test environments = %v", environments)
			}
			want := []string{"minecraft:test_environment/interop:added", "minecraft:test_environment/minecraft:default"}
			if !slices.Equal(present, want) {
				if len(present) > 5 {
					t.Fatalf("%d registry entries carried payloads, want %v, first five %v", len(present), want, present[:5])
				}
				t.Fatalf("registry entries with payloads = %v, want %v", present, want)
			}
		})
	}
}
