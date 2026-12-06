package blackbox

import (
	"bytes"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type configRegistryValue struct {
	name string
	data any
}

type configCatalog struct {
	flags      []string
	registries []string
	entries    map[string][]configRegistryValue
	tags       map[string]map[string][]int32
}

func readConfigListCount(t *testing.T, r *bytes.Reader) int {
	t.Helper()
	count, err := protocol.ReadVarInt(r)
	if err != nil || count < 0 || count > 100000 || int(count) > r.Len() {
		t.Fatalf("invalid Configuration count %d with %d bytes left: %v", count, r.Len(), err)
	}
	return int(count)
}

func readConfigIdentifier(t *testing.T, r *bytes.Reader) string {
	t.Helper()
	id, err := protocol.ReadString(r)
	if err != nil || id == "" {
		t.Fatalf("invalid Configuration identifier %q: %v", id, err)
	}
	return id
}

func readRegistryTags(t *testing.T, r *bytes.Reader) map[string]map[string][]int32 {
	t.Helper()
	count := readConfigListCount(t, r)
	registries := make(map[string]map[string][]int32, count)
	for range count {
		registry := readConfigIdentifier(t, r)
		if _, exists := registries[registry]; exists {
			t.Fatalf("duplicate tag registry %s", registry)
		}
		tagCount := readConfigListCount(t, r)
		tags := make(map[string][]int32, tagCount)
		for range tagCount {
			name := readConfigIdentifier(t, r)
			if _, exists := tags[name]; exists {
				t.Fatalf("duplicate tag %s in %s", name, registry)
			}
			ids := make([]int32, readConfigListCount(t, r))
			for i := range ids {
				id, err := protocol.ReadVarInt(r)
				if err != nil || id < 0 {
					t.Fatalf("tag %s %s member %d: %v", registry, name, id, err)
				}
				ids[i] = id
			}
			tags[name] = ids
		}
		registries[registry] = tags
	}
	return registries
}

func collectConfigCatalog(t *testing.T, addr string, knownCore bool) configCatalog {
	t.Helper()
	conn, pr, pw := loginStart(t, addr, "ConfigCatalog")
	defer conn.Close()
	readLoginSuccess(t, pr, pw, addr)
	if err := pw.WritePacket(server.IDLoginAcknowledged, nil); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetDeadline(time.Now().Add(25 * time.Second)); err != nil {
		t.Fatal(err)
	}
	result := configCatalog{entries: map[string][]configRegistryValue{}}
	selectedPacks := false
	for i := 0; i < 160; i++ {
		p, err := pr.ReadPacket()
		if err != nil {
			t.Fatal(err)
		}
		r := bytes.NewReader(p.Data)
		switch p.ID {
		case server.IDConfigFeatureFlags:
			if result.flags != nil {
				t.Fatal("duplicate feature flags")
			}
			result.flags = make([]string, readConfigListCount(t, r))
			for i := range result.flags {
				result.flags[i] = readConfigIdentifier(t, r)
			}
		case server.IDConfigKnownPacksCB:
			if result.flags == nil || selectedPacks {
				t.Fatal("invalid Known Packs ordering")
			}
			selectedPacks = true
			if knownCore {
				sendKnownPacks(t, pw, "26.2")
			} else if err := pw.WritePacket(server.IDConfigKnownPacks, []byte{0}); err != nil {
				t.Fatal(err)
			}
			continue
		case server.IDConfigRegistryData:
			id := readConfigIdentifier(t, r)
			if !selectedPacks || result.tags != nil {
				t.Fatalf("registry %s arrived outside the registry burst", id)
			}
			if _, exists := result.entries[id]; exists {
				t.Fatalf("duplicate registry %s", id)
			}
			values := make([]configRegistryValue, readConfigListCount(t, r))
			for i := range values {
				name := readConfigIdentifier(t, r)
				inline, err := protocol.ReadBool(r)
				if err != nil {
					t.Fatalf("registry %s entry %s flag: %v", id, name, err)
				}
				if inline == knownCore {
					t.Fatalf("registry %s entry %s NBT presence %t with known core %t", id, name, inline, knownCore)
				}
				values[i].name = name
				if inline {
					data, err := nbt.ReadUnnamed(r)
					if err != nil {
						t.Fatalf("registry %s entry %s NBT: %v", id, name, err)
					}
					values[i].data = data
				}
			}
			result.entries[id] = values
			result.registries = append(result.registries, id)
		case server.IDConfigUpdateTags:
			if len(result.registries) == 0 || result.tags != nil {
				t.Fatal("invalid Configuration tags ordering")
			}
			result.tags = readRegistryTags(t, r)
		case server.IDConfigFinish:
			if r.Len() != 0 || len(result.flags) == 0 || len(result.registries) == 0 || len(result.tags) == 0 {
				t.Fatalf("incomplete Configuration catalog, finish=%x, flags=%v, registries=%d, tag domains=%d", p.Data, result.flags, len(result.registries), len(result.tags))
			}
			return result
		case server.IDConfigKeepAliveCB:
			if err := pw.WritePacket(server.IDConfigKeepAliveSB, p.Data); err != nil {
				t.Fatal(err)
			}
			continue
		default:
			continue
		}
		if r.Len() != 0 {
			t.Fatalf("packet %#x had %d trailing bytes", p.ID, r.Len())
		}
	}
	t.Fatal("Configuration did not finish")
	return configCatalog{}
}

func TestConfigurationCatalogWireParity(t *testing.T) {
	tg := requireBlackbox(t)
	defer tg.cleanup()
	for _, tc := range []struct {
		name string
		core bool
	}{{"inline", false}, {"known_core", true}} {
		t.Run(tc.name, func(t *testing.T) {
			vanilla := collectConfigCatalog(t, tg.vanilla, tc.core)
			mcgo := collectConfigCatalog(t, tg.mcgo, tc.core)
			if !slices.Equal(vanilla.flags, []string{"minecraft:vanilla"}) || !slices.Equal(vanilla.flags, mcgo.flags) {
				t.Fatalf("feature flags: vanilla %v, mc-go %v", vanilla.flags, mcgo.flags)
			}
			if !slices.Equal(vanilla.registries, mcgo.registries) {
				t.Fatalf("registry order: vanilla %v, mc-go %v", vanilla.registries, mcgo.registries)
			}
			entryCount := 0
			for _, registry := range vanilla.registries {
				want, got := vanilla.entries[registry], mcgo.entries[registry]
				entryCount += len(want)
				if len(want) != len(got) {
					t.Fatalf("registry %s count: vanilla %d, mc-go %d", registry, len(want), len(got))
				}
				for i, value := range want {
					if !reflect.DeepEqual(value, got[i]) {
						t.Errorf("registry %s row %d (%s) NBT differs, mc-go entry %s", registry, i, value.name, got[i].name)
						break
					}
				}
			}
			if len(vanilla.tags) != len(mcgo.tags) {
				t.Fatalf("tag domains: vanilla %d, mc-go %d", len(vanilla.tags), len(mcgo.tags))
			}
			tagCount := 0
			for domain, want := range vanilla.tags {
				tagCount += len(want)
				got := mcgo.tags[domain]
				if len(want) != len(got) {
					t.Errorf("tag domain %s: vanilla %d tags, mc-go %d", domain, len(want), len(got))
					continue
				}
				for name, ids := range want {
					gotIDs, ok := got[name]
					if !ok || !slices.Equal(ids, gotIDs) {
						t.Errorf("tag %s %s: vanilla %v, mc-go %v", domain, name, ids, gotIDs)
						break
					}
				}
			}
			t.Logf("%d registries, %d entries and %d tags across %d tag registries", len(vanilla.registries), entryCount, tagCount, len(vanilla.tags))
		})
	}
}
