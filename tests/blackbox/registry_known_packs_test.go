package blackbox

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type registryWireEntry struct {
	name   string
	inline bool
}

type registryWireShape struct {
	key     string
	entries []registryWireEntry
}

func readRegistryWireShape(t *testing.T, body []byte) registryWireShape {
	t.Helper()
	r := bytes.NewReader(body)
	key, err := protocol.ReadString(r)
	if err != nil {
		t.Fatal(err)
	}
	count, err := protocol.ReadVarInt(r)
	if err != nil || count < 0 || count > 10000 {
		t.Fatalf("%s entry count %d: %v", key, count, err)
	}
	registry := registryWireShape{key: key}
	for range count {
		name, err := protocol.ReadString(r)
		if err != nil {
			t.Fatal(err)
		}
		inline, err := protocol.ReadBool(r)
		if err != nil {
			t.Fatal(err)
		}
		if inline {
			if _, err := nbt.ReadUnnamed(r); err != nil {
				t.Fatalf("%s %s: %v", key, name, err)
			}
		}
		registry.entries = append(registry.entries, registryWireEntry{name, inline})
	}
	if r.Len() != 0 {
		t.Fatalf("%s: %d trailing bytes", key, r.Len())
	}
	return registry
}

func collectRegistryWireShapes(t *testing.T, addr string, reply []packStrings) []registryWireShape {
	t.Helper()
	c, pr, pw := loginStart(t, addr, "RegistryPack")
	defer c.Close()
	readLoginSuccess(t, pr, pw, addr)
	if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	advertised, _ := scanConfigForKnownPacks(t, addr, pr)
	core := packStrings{"minecraft", "core", "26.2"}
	if !slices.Equal(advertised, []packStrings{core}) {
		t.Fatalf("%s advertised packs %v", addr, advertised)
	}
	var out protocol.Buffer
	out.VarInt(int32(len(reply)))
	for _, pack := range reply {
		out.String(pack.namespace)
		out.String(pack.id)
		out.String(pack.version)
	}
	if err := pw.WritePacket(server.IDConfigKnownPacks, out.Bytes()); err != nil {
		t.Fatal(err)
	}
	var registries []registryWireShape
	for range 80 {
		packet, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		switch packet.ID {
		case server.IDConfigRegistryData:
			registries = append(registries, readRegistryWireShape(t, packet.Data))
		case server.IDConfigFinish:
			if len(registries) == 0 {
				t.Fatal("no registries before finish")
			}
			return registries
		}
	}
	t.Fatal("no finish configuration")
	return nil
}

func TestRegistryKnownPackPayloadParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()

	core := packStrings{"minecraft", "core", "26.2"}
	unknown := packStrings{"test", "extra", "1"}
	for _, tc := range []struct {
		name   string
		reply  []packStrings
		inline bool
	}{
		{"matching", []packStrings{core}, false},
		{"empty", nil, true},
		{"mismatch", []packStrings{{"minecraft", "core", "0"}}, true},
		{"extra", []packStrings{core, unknown}, true},
		{"duplicate", []packStrings{core, core}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vanilla := collectRegistryWireShapes(t, tg.vanilla, tc.reply)
			mcgo := collectRegistryWireShapes(t, tg.mcgo, tc.reply)
			if len(vanilla) != len(mcgo) {
				t.Fatalf("registry count: vanilla %d, mc-go %d", len(vanilla), len(mcgo))
			}
			for i, registry := range vanilla {
				if mcgo[i].key != registry.key || len(mcgo[i].entries) != len(registry.entries) {
					t.Fatalf("registry %d: vanilla %s (%d rows), mc-go %s (%d rows)", i, registry.key, len(registry.entries), mcgo[i].key, len(mcgo[i].entries))
				}
				for j, entry := range registry.entries {
					if entry.inline != tc.inline {
						t.Fatalf("vanilla %s entry %s NBT present %t, want %t", registry.key, entry.name, entry.inline, tc.inline)
					}
					if mcgo[i].entries[j] != entry {
						t.Fatalf("%s entry %d: vanilla %+v, mc-go %+v", registry.key, j, entry, mcgo[i].entries[j])
					}
				}
			}
		})
	}
}

func TestRegistryKnownPackCustomEntryParity(t *testing.T) {
	const environment = "minecraft:test_environment"
	const packRoot = "datapacks/testpin/"
	pack := map[string]string{
		"pack.mcmeta": `{"pack":{"description":"registry payload checks","min_format":107,"max_format":107}}`,
		"data/minecraft/test_environment/default.json": `{"type":"minecraft:all_of","definitions":[]}`,
		"data/testpin/test_environment/extra.json":     `{"type":"minecraft:all_of","definitions":[]}`,
	}
	directory := t.TempDir()
	files := make(map[string]string, len(pack))
	for name, body := range pack {
		files["world/"+packRoot+name] = body
		local := filepath.Join(directory, packRoot, name)
		if err := os.MkdirAll(filepath.Dir(local), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(local, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	tg := requireBlackboxFiles(t, nil, files, func(s *server.Server) {
		s.WorldDir = directory
	})
	defer tg.cleanup()

	reply := []packStrings{{"minecraft", "core", "26.2"}}
	for _, addr := range []string{tg.vanilla, tg.mcgo} {
		var found bool
		for _, registry := range collectRegistryWireShapes(t, addr, reply) {
			if registry.key == environment {
				found = true
				want := []registryWireEntry{{"minecraft:default", true}, {"testpin:extra", true}}
				if !slices.Equal(registry.entries, want) {
					t.Fatalf("%s %s entries = %+v, want %+v", addr, environment, registry.entries, want)
				}
			}
			if registry.key == "minecraft:test_instance" {
				want := []registryWireEntry{{"minecraft:always_pass", false}}
				if !slices.Equal(registry.entries, want) {
					t.Fatalf("%s %s entries = %+v, want %+v", addr, registry.key, registry.entries, want)
				}
			}
		}
		if !found {
			t.Fatalf("%s did not send %s", addr, environment)
		}
	}
}
