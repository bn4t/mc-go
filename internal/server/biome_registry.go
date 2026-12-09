package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"mc-go/internal/nbt"
	"mc-go/internal/worldgen"
)

const biomeRegistryKey = "minecraft:worldgen/biome"
const biomeTagPath = "tags/worldgen/biome/"

// ErrUnboundBiomeTagEntries reports required biome entries missing from the registry.
var ErrUnboundBiomeTagEntries = errors.New("unbound values in registry " + biomeRegistryKey)

func (s *Server) loadBiomeRegistry() error {
	s.biomeProfile = nil
	resources := make(map[string][]byte)
	packTags := make(map[string]resourceTagDefinition)
	for _, source := range s.folderPacks.sources {
		if err := readBiomePack(source, resources, packTags); err != nil {
			return fmt.Errorf("load biome resources from %s: %w", source, err)
		}
	}
	if len(resources) == 0 && len(packTags) == 0 {
		return nil
	}
	definitions := make(map[string]map[string]any, len(resources))
	for _, id := range slices.Sorted(maps.Keys(resources)) {
		value, err := biomeNetworkDefinition(resources[id])
		if err != nil {
			return fmt.Errorf("biome %s: %w", id, err)
		}
		definitions[id] = value
	}

	base, _ := javaProfileFor(ProtocolVersion)
	profile := *base
	config := *base.config
	if len(definitions) > 0 {
		if err := overlayBiomeEntries(&config, definitions); err != nil {
			return err
		}
		config.bindCanonical(base.config)
	}
	ids := config.entries[biomeRegistryKey]
	missing := make(map[string]struct{})
	for _, tag := range packTags {
		for _, entry := range tag.entries {
			if _, exists := ids[entry.id]; !exists && entry.required && !entry.tag {
				missing[entry.id] = struct{}{}
			}
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("%w: [%s]", ErrUnboundBiomeTagEntries, strings.Join(slices.Sorted(maps.Keys(missing)), ", "))
	}
	group, err := readCapturedRegistryTags(config.tags, biomeRegistryKey, base.config.names[biomeRegistryKey])
	if err != nil {
		return err
	}
	if len(packTags) != 0 {
		// Re-expand the bundled definitions so replacing a built-in tag also
		// affects other tags that reference it.
		data := worldgen.Vanilla()
		for name := range group.entries {
			raw, _ := data.Get(biomeTagPath + strings.TrimPrefix(name, "minecraft:"))
			if entries, _, ok := parseResourceTagFile(raw); ok {
				group.entries[name] = entries
			}
		}
	}
	config.tags, config.biomeTags = overlayCapturedRegistryTags(config.tags, biomeRegistryKey, group, ids, packTags)
	profile.config = &config
	s.biomeProfile = &profile
	return nil
}

func overlayBiomeEntries(config *javaConfigData, definitions map[string]map[string]any) error {
	config.registries = slices.Clone(config.registries)
	config.entries = maps.Clone(config.entries)
	config.names = maps.Clone(config.names)
	for i, reg := range config.registries {
		if reg.key != biomeRegistryKey {
			continue
		}
		body, err := overlayRegistry(reg, definitions, compareResourcePaths)
		if err != nil {
			return err
		}
		_, ids, err := parseRegistryBody(body)
		if err != nil {
			return err
		}
		names := make([]string, len(ids))
		for name, id := range ids {
			names[id] = name
		}
		baseCore := configRegistry{key: reg.key, body: reg.knownCoreBody}
		core, err := overlayRegistry(baseCore, definitions, compareResourcePaths)
		if err != nil {
			return err
		}
		config.registries[i] = configRegistry{key: reg.key, body: body, knownCoreBody: core}
		config.entries[reg.key], config.names[reg.key] = ids, names
		return nil
	}
	return fmt.Errorf("missing registry %s", biomeRegistryKey)
}

func compareResourcePaths(a, b string) int {
	aSpace, aPath, _ := strings.Cut(a, ":")
	bSpace, bPath, _ := strings.Cut(b, ":")
	if order := strings.Compare(aPath, bPath); order != 0 {
		return order
	}
	return strings.Compare(aSpace, bSpace)
}

func (s *Server) resolveSavedBiome(raw string) string {
	id, valid := biomeResourceID(raw)
	profile, _ := s.javaProfileFor(ProtocolVersion)
	if valid && profile.registryEntryID(biomeRegistryKey, id) >= 0 {
		return id
	}
	return "minecraft:plains"
}

func biomeResourceID(raw string) (string, bool) {
	id, valid := reslocID(raw)
	if strings.HasPrefix(id, ":") {
		id = "minecraft" + id
	}
	return id, valid
}

func readBiomePack(path string, resources map[string][]byte, tags map[string]resourceTagDefinition) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	var files fs.FS = os.DirFS(path)
	if !info.IsDir() {
		archive, err := zip.OpenReader(path)
		if archive != nil {
			defer archive.Close()
		}
		if err != nil {
			return nil // ZIP discovery also sees archives that are not data packs.
		}
		if metadata, err := fs.Stat(archive, "pack.mcmeta"); err != nil || !metadata.Mode().IsRegular() {
			return nil
		}
		files = archive
	}
	return fs.WalkDir(files, "data", func(name string, entry fs.DirEntry, err error) error {
		if name == "data" && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".json") {
			return nil
		}
		namespace, relative, _ := strings.Cut(strings.TrimPrefix(name, "data/"), "/")
		resource, isTag := strings.CutPrefix(relative, biomeTagPath)
		if !isTag {
			var ok bool
			resource, ok = strings.CutPrefix(relative, "worldgen/biome/")
			if !ok {
				return nil
			}
		}
		id := namespace + ":" + strings.TrimSuffix(resource, ".json")
		if !validJavaIdentifier(id) {
			return nil
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		if isTag {
			mergeResourceTagFile(tags, id, body)
		} else {
			resources[id] = body
		}
		return nil
	})
}

func biomeNetworkDefinition(body []byte) (map[string]any, error) {
	var source struct {
		Precipitation *bool                      `json:"has_precipitation"`
		Temperature   *float32                   `json:"temperature"`
		Downfall      *float32                   `json:"downfall"`
		Modifier      string                     `json:"temperature_modifier"`
		Effects       map[string]json.RawMessage `json:"effects"`
		Attributes    map[string]any             `json:"attributes"`
	}
	if err := json.Unmarshal(body, &source); err != nil {
		return nil, err
	}
	if source.Precipitation == nil || source.Temperature == nil || source.Downfall == nil {
		return nil, fmt.Errorf("incomplete biome climate")
	}
	if _, ok := source.Effects["water_color"]; !ok {
		return nil, fmt.Errorf("missing biome water color")
	}
	effects := make(map[string]any)
	for _, key := range []string{"water_color", "grass_color", "foliage_color", "dry_foliage_color"} {
		if raw, ok := source.Effects[key]; ok {
			color, err := biomeWireColor(raw)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", key, err)
			}
			effects[key] = color
		}
	}
	if raw := source.Effects["grass_color_modifier"]; raw != nil {
		var modifier string
		if err := json.Unmarshal(raw, &modifier); err != nil {
			return nil, err
		}
		if modifier != "none" {
			effects["grass_color_modifier"] = modifier
		}
	}
	value := map[string]any{
		"has_precipitation": boolByte(*source.Precipitation), "temperature": *source.Temperature,
		"downfall": *source.Downfall, "effects": effects,
	}
	if source.Modifier != "" && source.Modifier != "none" {
		value["temperature_modifier"] = source.Modifier
	}
	attributes := make(map[string]any)
	for name, raw := range source.Attributes {
		if strings.HasPrefix(name, "minecraft:visual/") || strings.HasPrefix(name, "minecraft:audio/") {
			attribute, err := biomeAttributeNBT(raw)
			if err != nil {
				return nil, fmt.Errorf("attribute %s: %w", name, err)
			}
			attributes[name] = attribute
		}
	}
	if len(attributes) != 0 {
		value["attributes"] = attributes
	}
	return value, nil
}

func biomeWireColor(raw json.RawMessage) (string, error) {
	var text string
	if err := json.Unmarshal(raw, &text); err == nil && len(text) == 7 && text[0] == '#' {
		if _, err := strconv.ParseUint(text[1:], 16, 24); err == nil {
			return strings.ToLower(text), nil
		}
	}
	var rgb uint32
	if err := json.Unmarshal(raw, &rgb); err == nil && rgb <= 0xffffff && !bytes.Equal(raw, []byte("null")) {
		return fmt.Sprintf("#%06x", rgb), nil
	}
	return "", fmt.Errorf("invalid RGB color %s", raw)
}

func biomeAttributeNBT(value any) (any, error) {
	switch value := value.(type) {
	case string:
		return value, nil
	case bool:
		return boolByte(value), nil
	case float64:
		if value >= -1<<31 && value <= 1<<31-1 && float64(int32(value)) == value {
			return int32(value), nil
		}
		return float32(value), nil
	case map[string]any:
		compound := make(map[string]any, len(value))
		for key, field := range value {
			tag, err := biomeAttributeNBT(field)
			if err != nil {
				return nil, err
			}
			compound[key] = tag
		}
		return compound, nil
	case []any:
		list := nbt.List{}
		for _, field := range value {
			tag, err := biomeAttributeNBT(field)
			if err != nil {
				return nil, err
			}
			kind := nbtTagOfValue(tag)
			if list.Elem == nbt.TagEnd {
				list.Elem = kind
			} else if kind != list.Elem {
				return nil, fmt.Errorf("inconsistent biome attribute list types")
			}
			list.Items = append(list.Items, tag)
		}
		return list, nil
	default:
		return nil, fmt.Errorf("invalid biome attribute value %T", value)
	}
}
