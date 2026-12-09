package world

// The world's metadata files: level.dat, and the per-world SavedData
// files the real 26.2 server keeps beside it.
//
// The layout and field names here were read from a flat seed-1 world
// saved by the real server after a player-less boot.
//
//   - the day clock is no longer in level.dat. The real server keeps a
//     builtin Overworld and End clocks in data/minecraft/world_clocks.dat, and
//     `/time set 6000` is visible there as the overworld clock's
//     total_ticks. level.dat's Time is the game time, which no /time
//     command moves.
//   - the world generator is no longer in level.dat either: it lives in
//     data/minecraft/world_gen_settings.dat, and the level's own file
//     carries only the spawn, the game type, the difficulty and the
//     enabled data packs.
//
// Chunks live under dimensions/<namespace>/<path>/region/, so a world
// directory holds one subdirectory per dimension rather than the three
// bare region folders older versions used.

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mc-go/internal/nbt"
)

// LevelData is the metadata a world directory carries.
type LevelData struct {
	// Dir is the world directory: level.dat lives directly in it and
	// the other files under data/minecraft.
	Dir string
	// LevelName is what the server list and logging call the world.
	LevelName string
	// DataPacks is the saved selection in load order. Nil uses the default.
	DataPacks *DataPackConfig
	// GameType is the default game type: 0 survival, 1 creative,
	// 2 adventure, 3 spectator.
	GameType int32
	// Difficulty settings carry the name and two independent flags.
	Difficulty       string
	DifficultyLocked bool
	Hardcore         bool
	// Seed is read from the generator settings file.
	Seed int64
	// HasSeed reports a valid long seed read from saved generator settings.
	HasSeed            bool
	GenerateStructures bool
	// HasGenerateStructures reports a value from the saved generator settings,
	// including the native default for an omitted flag.
	HasGenerateStructures bool
	BonusChest            bool
	// Generator is the overworld generator: "" or "flat" for the flat
	// preset, "normal" for the noise generator with the overworld
	// multi-noise biome source.
	Generator string
	// Flat is a flat overworld's preset; nil is mc-go's comparison
	// preset (bedrock, two dirt, grass in the_void).
	Flat *FlatPreset
	// FlatOptions carries the native flat generator's decoration settings.
	// Nil uses the defaults for a new world.
	FlatOptions *FlatGeneratorOptions
	// GameTime is the tick counter that only ever moves forward, and
	// DayTime the overworld's day clock, which /time moves.
	GameTime int64
	DayTime  int64
	// ClockStates optionally supplies the complete native world_clocks payload.
	// Nil keeps the DayTime/GameTime projection; an empty map writes no states.
	ClockStates map[string]any
	// Spawn is the world spawn block position. Its angles are NBT floats.
	// An omitted SpawnDimension is written as minecraft:overworld.
	Spawn                [3]int
	SpawnYaw, SpawnPitch float32
	SpawnDimension       string
	// HasSpawn reports a valid position read from disk, including the origin.
	HasSpawn bool
	// GameRules holds each rule's value as the server states it -
	// "true", "false" or a count - and is converted to and from the
	// types the real file carries (a byte for booleans, an int for
	// counts) on the way through.
	GameRules map[string]string
}

// levelFormatVersion is the level.dat "version" field: the level format
// version, not the game's data version. The real server writes 19133.
const levelFormatVersion = 19133

// DataPackConfig records pack IDs from level.dat.
type DataPackConfig struct {
	Enabled, Disabled []string
}

func DefaultDataPacks() DataPackConfig {
	return DataPackConfig{
		Enabled:  []string{"vanilla"},
		Disabled: []string{"minecart_improvements", "redstone_experiments", "trade_rebalance"},
	}
}

// WriteLevel writes level.dat and the world's SavedData files into
// d.Dir, creating the data directory if needed. A previous level.dat
// becomes level.dat_old. The active metadata files are
// independent: vanilla recreates any missing one with its defaults, so
// a caller that only cares about the blocks can write the chunks and
// stop.
func WriteLevel(d LevelData) error {
	// The directory may not exist yet: saving a world for the first
	// time is the ordinary case, and the real server creates the
	// directory then too, so a missing one is not an error to report.
	if err := os.MkdirAll(d.Dir, 0o755); err != nil {
		return err
	}
	// level.dat is gzipped NBT under an unnamed root with a single
	// named child, "Data".
	root := map[string]any{"Data": levelDatCompounds(d)}
	level, err := gzipNBT("", root)
	if err != nil {
		return err
	}
	if err := WriteNativeWithBackup(filepath.Join(d.Dir, "level.dat"), level); err != nil {
		return err
	}
	dataDir := filepath.Join(d.Dir, "data", "minecraft")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if err := writeGzipNBT(filepath.Join(dataDir, "world_gen_settings.dat"), "",
		savedData(worldGenSettings(d))); err != nil {
		return err
	}
	if err := writeGzipNBT(filepath.Join(dataDir, "world_clocks.dat"), "",
		savedData(worldClocks(d))); err != nil {
		return err
	}
	if len(d.GameRules) > 0 {
		if err := writeGzipNBT(filepath.Join(dataDir, "game_rules.dat"), "",
			savedData(gameRuleValues(d.GameRules))); err != nil {
			return err
		}
	}
	return nil
}

// gameRuleValues renders game rules the way the real file holds them:
// a byte for the boolean rules and an int for the counted ones, so
// "true" is 1 and "max_block_modifications" is 32768. A rule the real
// server does not have a type for would be a byte, which is the
// default vanilla parses to.
func gameRuleValues(rules map[string]string) map[string]any {
	out := make(map[string]any, len(rules))
	for name, s := range rules {
		switch s {
		case "true":
			out[name] = int8(1)
		case "false":
			out[name] = int8(0)
		default:
			if n, err := strconv.ParseInt(s, 10, 32); err == nil {
				out[name] = int32(n)
			} else {
				out[name] = s
			}
		}
	}
	return out
}

// gameRuleStrings is gameRuleValues' inverse: the NBT values back as
// the strings the server and the client's Game Rule Values packet use.
func gameRuleStrings(payload map[string]any) map[string]string {
	out := make(map[string]string, len(payload))
	for name, v := range payload {
		switch t := v.(type) {
		case int8:
			if t != 0 {
				out[name] = "true"
			} else {
				out[name] = "false"
			}
		case int32:
			out[name] = strconv.FormatInt(int64(t), 10)
		case int64:
			out[name] = strconv.FormatInt(t, 10)
		case string:
			out[name] = t
		}
	}
	return out
}

// savedData wraps a SavedData file's payload: every one of them is an
// unnamed root carrying DataVersion and the payload under "data".
func savedData(payload map[string]any) map[string]any {
	return map[string]any{
		"DataVersion": int32(DataVersion26_2),
		"data":        payload,
	}
}

// levelDatCompounds builds the Data compound of level.dat.
func levelDatCompounds(d LevelData) map[string]any {
	name := d.LevelName
	if name == "" {
		name = "world"
	}
	difficulty := d.Difficulty
	if difficulty == "" {
		difficulty = "normal"
	}
	packs := DefaultDataPacks()
	if d.DataPacks != nil {
		packs = *d.DataPacks
	}
	spawnDimension := d.SpawnDimension
	if spawnDimension == "" {
		spawnDimension = "minecraft:overworld"
	}
	return map[string]any{
		"DataVersion": int32(DataVersion26_2),
		"Version": map[string]any{
			"Id":       int32(DataVersion26_2),
			"Name":     "26.2",
			"Series":   "main",
			"Snapshot": int8(0),
		},
		"LevelName":  name,
		"LastPlayed": time.Now().UnixMilli(),
		"GameType":   d.GameType,
		// ServerBrands is what the server list shows as the source of
		// the world. mc-go says "vanilla" for the same reason the real
		// server does: the world is an unmodified one.
		"ServerBrands": nbt.List{Elem: nbt.TagString, Items: []any{"vanilla"}},
		"WasModded":    int8(0),
		"DataPacks": map[string]any{
			"Enabled":  packListNBT(packs.Enabled),
			"Disabled": packListNBT(packs.Disabled),
		},
		"allowCommands": int8(0),
		"difficulty_settings": map[string]any{
			"difficulty": difficulty,
			"hardcore":   boolByte(d.Hardcore),
			"locked":     boolByte(d.DifficultyLocked),
		},
		"initialized": int8(1),
		"spawn": map[string]any{
			"dimension": spawnDimension,
			"pitch":     d.SpawnPitch,
			"pos":       []int32{int32(d.Spawn[0]), int32(d.Spawn[1]), int32(d.Spawn[2])},
			"yaw":       d.SpawnYaw,
		},
		"version": int32(levelFormatVersion),
		"Time":    d.GameTime,
	}
}

// worldGenSettings encodes the generator definitions for the saved dimensions.
func worldGenSettings(d LevelData) map[string]any {
	overworld := map[string]any{
		"type": "minecraft:overworld",
		"generator": map[string]any{
			"type":     "minecraft:flat",
			"settings": flatGeneratorSettings(d.Flat, d.FlatOptions),
		},
	}
	if settings, ok := noiseLevelSettings[d.Generator]; ok {
		// The world presets' overworld (world_preset/normal, amplified,
		// large_biomes): the noise generator over its settings.
		overworld = map[string]any{
			"type": "minecraft:overworld",
			"generator": map[string]any{
				"type":     "minecraft:noise",
				"settings": "minecraft:" + settings,
				"biome_source": map[string]any{
					"type":   "minecraft:multi_noise",
					"preset": "minecraft:overworld",
				},
			},
		}
	}
	return map[string]any{
		"bonus_chest":         boolByte(d.BonusChest),
		"generate_structures": boolByte(d.GenerateStructures),
		"seed":                d.Seed,
		"dimensions": map[string]any{
			"minecraft:overworld": overworld,
			"minecraft:the_nether": map[string]any{
				"type": "minecraft:the_nether",
				"generator": map[string]any{
					"type":     "minecraft:noise",
					"settings": "minecraft:nether",
					"biome_source": map[string]any{
						"type":   "minecraft:multi_noise",
						"preset": "minecraft:nether",
					},
				},
			},
			"minecraft:the_end": map[string]any{
				"type": "minecraft:the_end",
				"generator": map[string]any{
					"type":         "minecraft:noise",
					"settings":     "minecraft:end",
					"biome_source": map[string]any{"type": "minecraft:the_end"},
				},
			},
		},
	}
}

// worldClocks uses an opted-in full snapshot, or retains the legacy writer
// contract of projecting DayTime and GameTime into the two builtin clocks.
func worldClocks(d LevelData) map[string]any {
	if d.ClockStates != nil {
		return d.ClockStates
	}
	return map[string]any{
		"minecraft:overworld": map[string]any{"total_ticks": d.DayTime},
		"minecraft:the_end":   map[string]any{"total_ticks": d.GameTime},
	}
}

// boolByte renders a Go bool as the byte NBT holds it.
func boolByte(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

// writeGzipNBT writes one gzipped NBT file, the form everything in a
// world directory except the region files uses.
func writeGzipNBT(path, name string, v any) error {
	data, err := gzipNBT(name, v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func gzipNBT(name string, v any) ([]byte, error) {
	var raw bytes.Buffer
	if err := nbt.WriteNamed(&raw, name, v); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	if _, err := zw.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// readGzipNBT reads one gzipped NBT file, accepting an uncompressed one
// too: the real server always gzips these, but a hand-edited world may
// not.
func readGzipNBT(path string) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r io.Reader = bytes.NewReader(raw)
	if len(raw) > 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: gzip: %w", path, err)
		}
		defer zr.Close()
		r = zr
	}
	_, v, err := nbt.ReadNamed(r)
	return v, err
}

// ReadLevel reads the primary metadata without modifying the world directory.
func ReadLevel(dir string) (LevelData, error) {
	data, err := readLevelDat(filepath.Join(dir, "level.dat"))
	if err != nil {
		return LevelData{Dir: dir}, err
	}
	return decodeLevel(dir, data, false)
}

// LoadLevel opens world metadata at startup, restoring a readable level.dat_old
// if the primary is missing or unreadable. It returns nil for a fresh world.
func LoadLevel(dir string) (*LevelData, error) {
	return loadLevel(dir, false)
}

// LoadDedicatedLevel requires an Overworld generator for current native saves.
func LoadDedicatedLevel(dir string) (*LevelData, error) {
	return loadLevel(dir, true)
}

func loadLevel(dir string, requireGenerator bool) (*LevelData, error) {
	path := filepath.Join(dir, "level.dat")
	data, primaryErr := readLevelDat(path)
	if primaryErr != nil {
		backup := path + "_old"
		previous, err := readLevelDat(backup)
		if err != nil {
			if errors.Is(primaryErr, os.ErrNotExist) && errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			return nil, fmt.Errorf("load world metadata: %w", errors.Join(primaryErr, err))
		}
		if err := restoreLevelDat(path, backup); err != nil {
			return nil, fmt.Errorf("restore world metadata from %s: %w", backup, err)
		}
		log.Printf("Restored world metadata %s from %s", path, backup)
		data = previous
	}
	out, err := decodeLevel(dir, data, requireGenerator && data["DataVersion"] == int32(DataVersion26_2))
	if err != nil {
		return nil, err
	}
	return &out, nil
}

func restoreLevelDat(path, backup string) error {
	var archive string
	raw, err := os.ReadFile(path)
	if err == nil {
		pattern := filepath.Base(path) + "_corrupted_" + time.Now().Format("2006-01-02_15-04-05") + "-*"
		archive, err = StageNativeFile(filepath.Dir(path), pattern, raw)
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(backup, path); err != nil {
		if archive != "" {
			_ = os.Remove(archive)
		}
		return err
	}
	return nil
}

func readLevelDat(path string) (map[string]any, error) {
	root, err := readGzipNBT(path)
	if err != nil {
		return nil, err
	}
	data, ok := root.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s: root is not a compound", path)
	}
	if d, ok := data["Data"].(map[string]any); ok {
		return d, nil
	}
	return data, nil
}

func decodeLevel(dir string, data map[string]any, requireGenerator bool) (LevelData, error) {
	out := LevelData{Dir: dir}
	if v, ok := data["LevelName"].(string); ok {
		out.LevelName = v
	}
	if packs, ok := data["DataPacks"].(map[string]any); ok {
		out.DataPacks = &DataPackConfig{Enabled: readPackList(packs["Enabled"]), Disabled: readPackList(packs["Disabled"])}
	}
	if v, ok := data["GameType"].(int32); ok {
		out.GameType = v
	}
	if v, ok := data["Time"].(int64); ok {
		out.GameTime = v
	}
	if diff, ok := data["difficulty_settings"].(map[string]any); ok {
		if v, ok := diff["difficulty"].(string); ok {
			out.Difficulty = v
		}
		if v, ok := diff["locked"].(int8); ok {
			out.DifficultyLocked = v != 0
		}
		if v, ok := diff["hardcore"].(int8); ok {
			out.Hardcore = v != 0
		}
	}
	if spawn, ok := data["spawn"].(map[string]any); ok {
		if pos, ok := spawn["pos"].([]int32); ok && len(pos) == 3 {
			out.Spawn = [3]int{int(pos[0]), int(pos[1]), int(pos[2])}
			out.SpawnYaw, _ = spawn["yaw"].(float32)
			out.SpawnPitch, _ = spawn["pitch"].(float32)
			out.SpawnDimension, _ = spawn["dimension"].(string)
			out.HasSpawn = true
		}
	}
	dataDir := filepath.Join(dir, "data", "minecraft")
	if root, err := readGzipNBT(filepath.Join(dataDir, "world_clocks.dat")); err == nil {
		if payload, ok := savedDataPayload(root); ok {
			if ow, ok := payload["minecraft:overworld"].(map[string]any); ok {
				if ticks, ok := ow["total_ticks"].(int64); ok {
					out.DayTime = ticks
				}
			}
		}
	}
	generationPath := filepath.Join(dataDir, "world_gen_settings.dat")
	if err := readLevelGenerator(generationPath, &out, requireGenerator); err != nil && requireGenerator {
		return out, fmt.Errorf("Overworld settings missing in %s: %w", generationPath, err)
	}
	if root, err := readGzipNBT(filepath.Join(dataDir, "game_rules.dat")); err == nil {
		if payload, ok := savedDataPayload(root); ok {
			out.GameRules = gameRuleStrings(payload)
		}
	}
	return out, nil
}

func readLevelGenerator(path string, out *LevelData, requireGenerator bool) error {
	root, err := readGzipNBT(path)
	if err != nil {
		return err
	}
	payload, ok := savedDataPayload(root)
	if !ok {
		return errors.New("missing SavedData payload")
	}
	if seed, ok := payload["seed"].(int64); ok {
		out.Seed = seed
		out.HasSeed = true
	}
	if chest, ok := payload["bonus_chest"].(int8); ok {
		out.BonusChest = chest != 0
	}
	dims, _ := payload["dimensions"].(map[string]any)
	var generator map[string]any
	for _, id := range []string{"minecraft:overworld", "overworld", ":overworld"} {
		if overworld, ok := dims[id].(map[string]any); ok {
			generator, _ = overworld["generator"].(map[string]any)
			break
		}
	}
	kind, _ := generator["type"].(string)
	var generatorErr error
	switch kind {
	case "minecraft:noise", "noise", ":noise":
		out.Generator = "normal"
		for gen, settings := range noiseLevelSettings {
			if generator["settings"] == "minecraft:"+settings {
				out.Generator = gen
			}
		}
	case "minecraft:flat", "flat", ":flat":
		out.Generator = "flat"
		out.Flat, out.FlatOptions, generatorErr = readFlatGeneratorSettings(generator["settings"], requireGenerator)
	case "minecraft:debug", "debug", ":debug":
		// The native codec recognizes this generator.
	case "":
		generatorErr = errors.New("missing Overworld generator type")
	default:
		generatorErr = fmt.Errorf("unknown Overworld generator type %q", kind)
	}
	if gen, ok := payload["generate_structures"].(int8); ok {
		out.GenerateStructures = gen != 0
		out.HasGenerateStructures = true
	} else if _, present := payload["generate_structures"]; !present && out.HasSeed && out.Generator != "" {
		out.GenerateStructures = true
		out.HasGenerateStructures = true
	}
	return generatorErr
}

func packListNBT(ids []string) nbt.List {
	if len(ids) == 0 {
		return nbt.List{Elem: nbt.TagEnd}
	}
	items := make([]any, len(ids))
	for i, id := range ids {
		items[i] = id
	}
	return nbt.List{Elem: nbt.TagString, Items: items}
}

func readPackList(value any) []string {
	list, ok := value.(nbt.List)
	if !ok || list.Elem != nbt.TagString {
		return nil
	}
	ids := make([]string, 0, len(list.Items))
	for _, entry := range list.Items {
		if id, ok := entry.(string); ok {
			ids = append(ids, id)
		}
	}
	return ids
}

// savedDataPayload unwraps a SavedData file's "data" compound.
func savedDataPayload(root any) (map[string]any, bool) {
	m, ok := root.(map[string]any)
	if !ok {
		return nil, false
	}
	payload, ok := m["data"].(map[string]any)
	return payload, ok
}

// noiseLevelSettings maps the noise level types to their overworld
// noise settings.
var noiseLevelSettings = map[string]string{
	"normal": "overworld", "amplified": "amplified", "large_biomes": "large_biomes",
}

// FlatPreset is a flat generator's layers (bottom up) and biome.
type FlatPreset struct {
	Layers []FlatLayer
	Biome  string
}

// FlatGeneratorOptions preserves the native decoration settings of a flat world.
type FlatGeneratorOptions struct {
	Features, Lakes bool
	// StructureOverrides preserves the NBT representation, including absence,
	// an empty list, a list of holders, and a reference to a structure-set tag.
	StructureOverrides any
}

// FlatLayer is one flat layer: a block name and its height.
type FlatLayer struct {
	Block  string
	Height int
}

// DefaultFlatPreset is the real server's default flat preset (an empty
// generator-settings): bedrock, two dirt, grass, in plains.
func DefaultFlatPreset() *FlatPreset {
	return &FlatPreset{Biome: "minecraft:plains", Layers: []FlatLayer{
		{"minecraft:bedrock", 1}, {"minecraft:dirt", 2}, {"minecraft:grass_block", 1},
	}}
}

func flatBiome(p *FlatPreset) string {
	if p == nil {
		return "minecraft:the_void"
	}
	return p.Biome
}

func flatLayersNBT(p *FlatPreset) nbt.List {
	if p == nil {
		p = DefaultFlatPreset()
	}
	l := nbt.List{Elem: nbt.TagCompound}
	for _, ly := range p.Layers {
		l.Items = append(l.Items, map[string]any{"block": ly.Block, "height": int32(ly.Height)})
	}
	return l
}

func flatGeneratorSettings(preset *FlatPreset, options *FlatGeneratorOptions) map[string]any {
	if options == nil {
		options = &FlatGeneratorOptions{StructureOverrides: nbt.List{Elem: nbt.TagString, Items: []any{
			"minecraft:strongholds", "minecraft:villages",
		}}}
	}
	settings := map[string]any{
		"biome": flatBiome(preset), "layers": flatLayersNBT(preset),
		"features": boolByte(options.Features), "lakes": boolByte(options.Lakes),
	}
	if options.StructureOverrides != nil {
		settings["structure_overrides"] = options.StructureOverrides
	}
	return settings
}

func readFlatGeneratorSettings(value any, requireLayers bool) (*FlatPreset, *FlatGeneratorOptions, error) {
	m, ok := value.(map[string]any)
	if !ok {
		return nil, nil, errors.New("missing flat generator settings")
	}
	features, _ := m["features"].(int8)
	lakes, _ := m["lakes"].(int8)
	options := &FlatGeneratorOptions{
		Features: features != 0, Lakes: lakes != 0, StructureOverrides: m["structure_overrides"],
	}
	p := &FlatPreset{}
	p.Biome, _ = m["biome"].(string)
	layers, err := readFlatLayers(m["layers"], requireLayers)
	if err != nil {
		return nil, nil, err
	}
	p.Layers = layers
	if p.Biome == "minecraft:the_void" && len(p.Layers) == 3 && p.Layers[0] == (FlatLayer{"minecraft:bedrock", 1}) &&
		p.Layers[1] == (FlatLayer{"minecraft:dirt", 2}) && p.Layers[2] == (FlatLayer{"minecraft:grass_block", 1}) {
		return nil, options, nil // the comparison preset
	}
	return p, options, nil
}

func readFlatLayers(value any, required bool) ([]FlatLayer, error) {
	var items []any
	var listOK bool
	switch value := value.(type) {
	case nbt.List:
		items, listOK = value.Items, true
	case []byte:
		listOK = len(value) == 0
	case []int32:
		listOK = len(value) == 0
	case []int64:
		listOK = len(value) == 0
	}
	if required && !listOK {
		return nil, errors.New("missing or invalid flat generator layers")
	}
	const maxHeight = 4064 // The native dimension height limit covers all flat layers together.
	var layers []FlatLayer
	var totalHeight int32
	for i, item := range items {
		layer, ok := item.(map[string]any)
		if !ok {
			if required {
				return nil, fmt.Errorf("flat generator layer %d is not a compound", i)
			}
			continue
		}
		block, _ := layer["block"].(string)
		height, numeric := nbtCodecInt(layer["height"])
		if required {
			if !numeric || height < 0 || height > maxHeight-totalHeight {
				return nil, fmt.Errorf("invalid flat generator layer %d height", i)
			}
			totalHeight += height
			namespace, name, qualified := strings.Cut(block, ":")
			if !qualified {
				name, namespace = namespace, ""
			}
			if _, known := BlockState(name); !known || (namespace != "" && namespace != "minecraft") {
				return nil, fmt.Errorf("invalid flat generator layer %d block %q", i, block)
			}
			block = "minecraft:" + name
		}
		layers = append(layers, FlatLayer{block, int(height)})
	}
	return layers, nil
}

// FlatGen returns a generator for a flat preset whose bottom layer sits
// at minY, and the y just above its top layer.
func FlatGen(p *FlatPreset, minY int) (func(Pos) Block, int) {
	var col []Block
	for _, ly := range p.Layers {
		b, ok := BlockState(strings.TrimPrefix(ly.Block, "minecraft:"))
		if !ok {
			b = Air
		}
		for i := 0; i < ly.Height; i++ {
			col = append(col, b)
		}
	}
	return func(pos Pos) Block {
		if i := pos.Y - minY; i >= 0 && i < len(col) {
			return col[i]
		}
		return Air
	}, minY + len(col)
}
