package server

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/world"
)

// Player files in the real server's format: WorldDir mode writes each
// player's state as gzip NBT at players/data/<uuid>.dat, the file
// vanilla writes on every save-all and disconnect. The field layout is
// the one a 26.2 save produces, measured from a live vanilla dump.

type playerRespawnPoint struct {
	Dimension string  `json:"dimension"`
	Pos       [3]int  `json:"pos"`
	Yaw       float32 `json:"yaw"`
	Pitch     float32 `json:"pitch"`
	Forced    bool    `json:"forced"`
}

func (p playerRespawnPoint) saveNBT() map[string]any {
	if p.Dimension == "" {
		return nil
	}
	data := map[string]any{
		"dimension": p.Dimension,
		"pos":       []int32{int32(p.Pos[0]), int32(p.Pos[1]), int32(p.Pos[2])},
		"yaw":       p.Yaw,
		"pitch":     p.Pitch,
	}
	if p.Forced {
		data["forced"] = int8(1)
	}
	return data
}

func playerRespawnFromNBT(value any) playerRespawnPoint {
	m, _ := value.(map[string]any)
	dim, _ := m["dimension"].(string)
	pos, _ := m["pos"].([]int32)
	if dim == "" || len(pos) != 3 {
		return playerRespawnPoint{}
	}
	yaw, _ := m["yaw"].(float32)
	pitch, _ := m["pitch"].(float32)
	if badFloat(float64(yaw)) || badFloat(float64(pitch)) {
		return playerRespawnPoint{}
	}
	forced, _ := m["forced"].(int8)
	return playerRespawnPoint{Dimension: dim, Pos: [3]int{int(pos[0]), int(pos[1]), int(pos[2])}, Yaw: yaw, Pitch: pitch, Forced: forced != 0}
}

type playerDeathLocation struct {
	Dimension string   `json:"dimension"`
	Pos       [3]int32 `json:"pos"`
}

func (loc playerDeathLocation) saveNBT() map[string]any {
	if loc.Dimension == "" {
		return nil
	}
	return map[string]any{"dimension": loc.Dimension, "pos": loc.Pos[:]}
}

func playerDeathLocationFromNBT(value any) playerDeathLocation {
	m, _ := value.(map[string]any)
	dim, _ := m["dimension"].(string)
	pos, _ := m["pos"].([]int32)
	if dim == "" || len(pos) != 3 {
		return playerDeathLocation{}
	}
	return playerDeathLocation{Dimension: dim, Pos: [3]int32(pos)}
}

func playerMotionForSave(sess *Session, ents *Manager) [3]float64 {
	if ents == nil || sess.riding.Load() != 0 {
		return [3]float64{}
	}
	if sess.fallFlying {
		return sess.glideDelta
	}
	motion, _ := ents.playerTravelMotion(sess.entityID.Load())
	return motion
}

// Inventory is a list in native slot order. Its order is observable in
// indexed /data paths as well as entity queries and saved player files.
// Armor and the offhand are written separately under equipment.
func playerInventoryNBT(slots *[slotCount]ItemStack) nbt.List {
	return queryItemOrders(nil).inventory(slots)
}

func (o queryItemOrders) inventory(slots *[slotCount]ItemStack) nbt.List {
	inv := nbt.List{Elem: nbt.TagCompound}
	for index := 0; index < slotHotbarStart; index++ {
		slot := index
		if index < slotMainStart {
			slot += slotHotbarStart
		}
		if it := slots[slot]; !it.Empty() {
			inv.Items = append(inv.Items, o.item(it, itemNBTSlotted(it, int8(index))))
		}
	}
	return inv
}

// playerDatCompound renders a playerPersist the way vanilla's
// Player.save writes it: inventory slots are menu slots on mc-go's
// side but vanilla numbers the hotbar 0-8 and keeps armour plus the
// offhand under `equipment`, and the recipe book stores recipe names,
// not indices.
func playerDatCompound(p playerPersist) map[string]any {
	m := map[string]any{
		"AbsorptionAmount":              p.Absorb,
		"Air":                           int16(p.savedAirSupply()),
		"Brain":                         map[string]any{"memories": map[string]any{}},
		"DataVersion":                   int32(world.DataVersion26_2),
		"DeathTime":                     p.DeathTime,
		"Dimension":                     p.Dim,
		"FallFlying":                    nbtBool(p.FallFlying),
		"Fire":                          int16(p.savedFireTicks()),
		"Health":                        p.Health,
		"HurtTime":                      p.HurtTime,
		"Invulnerable":                  nbtBool(p.Invulnerable),
		"OnGround":                      nbtBool(p.OnGround),
		"PortalCooldown":                p.PortalCooldown,
		"Rotation":                      nbt.List{Elem: nbt.TagFloat, Items: []any{p.Yaw, p.Pitch}},
		"Score":                         p.Score,
		"SelectedItemSlot":              p.Held,
		"SleepTimer":                    int16(p.SleepTimer),
		"UUID":                          uuidIntArray(p.UUID),
		"XpLevel":                       p.XPLevel,
		"XpP":                           p.XPProgress,
		"XpSeed":                        p.XPSeed,
		"XpTotal":                       p.XPTotal,
		"playerGameType":                p.GameMode,
		"seenCredits":                   boolByte(p.SeenCredits),
		"spawn_extra_particles_on_fall": nbtBool(p.ExtraFallParticles),
		"fall_distance":                 p.FallDistance,
		"current_impulse_context_reset_grace_time": p.ImpulseGraceTicks,
		"foodLevel":            p.Food,
		"foodSaturationLevel":  p.Saturation,
		"foodExhaustionLevel":  p.Exhaustion,
		"foodTickTimer":        p.FoodTick,
		"warden_spawn_tracker": p.WardenWarning.saveNBT(),
		"Motion":               nbt.List{Elem: nbt.TagDouble, Items: []any{p.Motion[0], p.Motion[1], p.Motion[2]}},
	}
	if p.PrevGameMode >= 0 {
		m["previousPlayerGameType"] = p.PrevGameMode
	}
	if p.NoGravity {
		m["NoGravity"] = int8(1)
	}
	if p.TicksFrozen > 0 {
		m["TicksFrozen"] = p.TicksFrozen
	}
	if len(p.Tags) > 0 {
		m["Tags"] = encodeEntityTags(p.Tags)
	}
	if p.hasSavedPosition() {
		m["Pos"] = nbt.List{Elem: nbt.TagDouble, Items: []any{p.X, p.Y, p.Z}}
	}
	if respawn := p.Respawn.saveNBT(); respawn != nil {
		m["respawn"] = respawn
	}
	if p.RootVehicle != nil {
		m["RootVehicle"] = p.RootVehicle
	}
	if loc := p.LastDeath.saveNBT(); loc != nil {
		m["LastDeathLocation"] = loc
	}
	if p.NetherEntry != nil {
		m["entered_nether_pos"] = playerVec3NBT(*p.NetherEntry)
	}
	if p.ImpulseImpact != nil {
		m["current_explosion_impact_pos"] = playerVec3NBT(*p.ImpulseImpact)
	}
	if len(p.SleepingPos) == 3 {
		m["sleeping_pos"] = p.SleepingPos
	}
	m["abilities"] = playerAbilitiesNBT(p.GameMode, p.Flying, p.savedFlyingSpeed(), p.savedWalkingSpeed())
	m["attributes"] = playerAttributeSaveList(p.Attributes)
	p.LocatorIcon.saveTo(m)
	if len(p.Effects) > 0 {
		m["active_effects"] = playerEffectsSaveList(p.Effects)
	}
	inv := playerInventoryNBT(&p.Inv)
	// Vanilla writes an empty list's element tag as 0, not compound.
	if len(inv.Items) == 0 {
		inv.Elem = 0
	}
	m["Inventory"] = inv
	// Armour and the offhand live under equipment, keyed by body slot;
	// mainhand items are already in Inventory.
	equip := map[string]any{}
	for _, slot := range []struct {
		name string
		it   ItemStack
	}{
		{"head", p.Inv[5]}, {"chest", p.Inv[6]}, {"legs", p.Inv[7]},
		{"feet", p.Inv[8]}, {"offhand", p.Inv[45]}, {"body", p.Body}, {"saddle", p.Saddle},
	} {
		if !slot.it.Empty() {
			equip[slot.name] = itemNBT(slot.it)
		}
	}
	// An occupied main hand keeps the compound present even though
	// the stack itself is stored only in Inventory.
	if len(equip) > 0 || p.Held >= 0 && p.Held <= 8 && !p.Inv[invSlotForHotbar(p.Held)].Empty() {
		m["equipment"] = equip
	}
	if !p.Carried.Empty() {
		m["cursor"] = itemNBT(p.Carried)
	}
	ender := nbt.List{Elem: nbt.TagCompound}
	for i, it := range p.Ender {
		if !it.Empty() {
			ender.Items = append(ender.Items, itemNBTSlotted(it, int8(i)))
		}
	}
	if len(ender.Items) == 0 {
		ender.Elem = 0
	}
	m["EnderItems"] = ender
	m["recipeBook"] = p.recipeBookTag()
	return m
}

func playerVec3NBT(pos [3]float64) nbt.List {
	return nbt.List{Elem: nbt.TagDouble, Items: []any{pos[0], pos[1], pos[2]}}
}

func playerImpulseImpactFromNBT(value any) *[3]float64 {
	var pos [3]float64
	for i := range pos {
		item, _ := nbtGet(value, []nbtPathStep{{isIndex: true, index: i}})
		coordinate, ok := nbtDouble(item)
		if !ok || badFloat(coordinate) {
			return nil
		}
		pos[i] = coordinate
	}
	return &pos
}

// playerAbilitiesNBT encodes the abilities shared by the player file and /data.
func playerAbilitiesNBT(mode int32, flying bool, flySpeed, walkSpeed float32) map[string]any {
	creative := mode == GameModeCreative
	canFly := creative || mode == GameModeSpectator
	return map[string]any{
		"flySpeed":     flySpeed,
		"flying":       nbtBool(flying),
		"instabuild":   nbtBool(creative),
		"invulnerable": nbtBool(canFly),
		"mayBuild":     nbtBool(mode == GameModeSurvival || creative),
		"mayfly":       nbtBool(canFly),
		"walkSpeed":    walkSpeed,
	}
}

func (p playerPersist) savedAirSupply() int32 {
	if p.Air == nil {
		return defaultAirSupply
	}
	return *p.Air
}

func (p playerPersist) savedFireTicks() int32 {
	if p.Fire == nil {
		return inactivePlayerFireTicks
	}
	return *p.Fire
}

func playerDatFloat(value any, fallback float32) float32 {
	if number, ok := nbtFloat(value); ok && !badFloat(float64(number)) {
		return number
	}
	return fallback
}

func playerTagsFromNBT(value any) []string {
	list, ok := value.(nbt.List)
	if !ok || list.Elem != nbt.TagString {
		return nil
	}
	tags := make([]string, 0, len(list.Items))
	seen := make(map[string]bool, len(list.Items))
	for _, item := range list.Items {
		if tag, ok := item.(string); ok && !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	return tags
}

// playerFromDat decodes the modeled fields into the persistence record.
func playerFromDat(root map[string]any) playerPersist {
	var p playerPersist
	p.Tags = playerTagsFromNBT(root["Tags"])
	p.Attributes = playerAttributesFromSave(root["attributes"])
	p.LocatorIcon = readWaypointIcon(root["locator_bar_icon"])
	p.Effects = playerEffectsFromSave(root["active_effects"])
	p.Respawn = playerRespawnFromNBT(root["respawn"])
	p.RootVehicle, _ = root["RootVehicle"].(map[string]any)
	p.LastDeath = playerDeathLocationFromNBT(root["LastDeathLocation"])
	if list, ok := root["entered_nether_pos"].(nbt.List); ok && len(list.Items) == 3 {
		if pos, ok := nbtVec3(list); ok && !badFloat(pos[0]) && !badFloat(pos[1]) && !badFloat(pos[2]) {
			p.NetherEntry = &pos
		}
	}
	p.Dim, _ = root["Dimension"].(string)
	p.Health = playerDatFloat(root["Health"], 20)
	if age, ok := nbtInt32(root["DeathTime"]); ok {
		p.DeathTime = int16(age)
	}
	if ticks, ok := nbtInt32(root["HurtTime"]); ok {
		p.HurtTime = int16(ticks)
	}
	flag, _ := numericNBTElement[byte](root["Invulnerable"])
	p.Invulnerable = flag != 0
	p.Absorb = playerDatFloat(root["AbsorptionAmount"], 0)
	p.Food = int32(nbtNumberOr(root["foodLevel"], 20))
	p.Saturation = playerDatFloat(root["foodSaturationLevel"], 5)
	p.Exhaustion = playerDatFloat(root["foodExhaustionLevel"], 0)
	p.FoodTick = int32(nbtNumberOr(root["foodTickTimer"], 0))
	if fire, ok := numericNBTElement[int32](root["Fire"]); ok {
		ticks := int32(int16(fire))
		p.Fire = &ticks
	}
	if air, ok := numericNBTElement[int32](root["Air"]); ok {
		p.Air = &air
	}
	p.TicksFrozen = max(0, nbtNumberOr(root["TicksFrozen"], 0))
	p.SleepTimer = int32(nbtNumberOr(root["SleepTimer"], 0))
	if pos, ok := root["sleeping_pos"].([]int32); ok && len(pos) == 3 {
		p.SleepingPos = pos
	}
	p.PortalCooldown = int32(nbtNumberOr(root["PortalCooldown"], 0))
	p.WardenWarning = wardenWarningFromNBT(root["warden_spawn_tracker"])
	if distance, ok := nbtDouble(root["fall_distance"]); ok && !badFloat(distance) {
		p.FallDistance = distance
	}
	particles, _ := numericNBTElement[byte](root["spawn_extra_particles_on_fall"])
	p.ExtraFallParticles = particles != 0
	p.ImpulseGraceTicks, _ = numericNBTElement[int32](root["current_impulse_context_reset_grace_time"])
	p.ImpulseImpact = playerImpulseImpactFromNBT(root["current_explosion_impact_pos"])
	seenCredits, _ := numericNBTElement[byte](root["seenCredits"])
	p.SeenCredits = seenCredits != 0
	fallFlying, _ := numericNBTElement[byte](root["FallFlying"])
	p.FallFlying = fallFlying != 0
	noGravity, _ := numericNBTElement[byte](root["NoGravity"])
	p.NoGravity = noGravity != 0
	p.OnGround = nbtTruth(root["OnGround"])
	if motion, ok := nbtVec3(root["Motion"]); ok && !badFloat(motion[0]) && !badFloat(motion[1]) && !badFloat(motion[2]) {
		p.Motion = motion
	}
	p.XPLevel = int32(nbtNumberOr(root["XpLevel"], 0))
	p.XPProgress = playerDatFloat(root["XpP"], 0)
	p.XPSeed = int32(nbtNumberOr(root["XpSeed"], 0))
	p.XPTotal = int32(nbtNumberOr(root["XpTotal"], 0))
	p.Score = int32(nbtNumberOr(root["Score"], 0))
	p.Held = int32(nbtNumberOr(root["SelectedItemSlot"], 0))
	p.GameMode = int32(nbtNumberOr(root["playerGameType"], 0))
	p.GameModeSaved = true
	p.PrevGameMode = int32(nbtNumberOr(root["previousPlayerGameType"], -1))
	if list, ok := root["Pos"].(nbt.List); ok && len(list.Items) == 3 {
		if pos, ok := nbtVec3(list); ok && !badFloat(pos[0]) && !badFloat(pos[1]) && !badFloat(pos[2]) {
			p.X, p.Y, p.Z = pos[0], pos[1], pos[2]
			p.PositionSaved = true
		}
	}
	if rot, ok := root["Rotation"].(nbt.List); ok && len(rot.Items) == 2 {
		p.Yaw = playerDatFloat(rot.Items[0], 0)
		p.Pitch = playerDatFloat(rot.Items[1], 0)
	}
	if u, ok := root["UUID"].([]int32); ok && len(u) == 4 {
		binary.BigEndian.PutUint32(p.UUID[0:4], uint32(u[0]))
		binary.BigEndian.PutUint32(p.UUID[4:8], uint32(u[1]))
		binary.BigEndian.PutUint32(p.UUID[8:12], uint32(u[2]))
		binary.BigEndian.PutUint32(p.UUID[12:16], uint32(u[3]))
	}
	if list, ok := root["Inventory"].(nbt.List); ok {
		for _, item := range list.Items {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			slot, ok := nbtNumber(entry["Slot"])
			if !ok {
				continue
			}
			it := itemFromNBT(entry)
			switch {
			case slot >= 0 && slot <= 8:
				p.Inv[slotHotbarStart+int(slot)] = it
			case slot >= 9 && slot <= 35:
				p.Inv[int(slot)] = it
			}
		}
	}
	if equip, ok := root["equipment"].(map[string]any); ok {
		for name, slot := range map[string]int{
			"head": 5, "chest": 6, "legs": 7, "feet": 8, "offhand": 45,
		} {
			if entry, ok := equip[name].(map[string]any); ok {
				p.Inv[slot] = itemFromNBT(entry)
			}
		}
		if entry, ok := equip["body"].(map[string]any); ok {
			p.Body = itemFromNBT(entry)
		}
		if entry, ok := equip["saddle"].(map[string]any); ok {
			p.Saddle = itemFromNBT(entry)
		}
	}
	if cur, ok := root["cursor"].(map[string]any); ok {
		p.Carried = itemFromNBT(cur)
	}
	if list, ok := root["EnderItems"].(nbt.List); ok {
		for _, item := range list.Items {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if slot, ok := nbtNumber(entry["Slot"]); ok && slot >= 0 && slot < 27 {
				p.Ender[int(slot)] = itemFromNBT(entry)
			}
		}
	}
	if ab, ok := root["abilities"].(map[string]any); ok {
		flying, _ := nbtDouble(ab["flying"])
		p.Flying = flying != 0
		if speed, valid := nbtDouble(ab["walkSpeed"]); valid {
			value := playerAttributeJSONNumber(float32(speed))
			p.WalkSpeed = &value
		}
		if speed, valid := nbtDouble(ab["flySpeed"]); valid {
			value := playerAttributeJSONNumber(float32(speed))
			p.FlySpeed = &value
		}
	}
	if p.WalkSpeed == nil {
		value := playerAttributeJSONNumber(float32(.1))
		p.WalkSpeed = &value
	}
	if book, ok := root["recipeBook"].(map[string]any); ok {
		for i, keys := range recipeSettingKeys {
			open, _ := book[keys[0]].(int8)
			filter, _ := book[keys[1]].(int8)
			p.BookOpen[i], p.BookFilter[i] = open != 0, filter != 0
		}
		// recipes minus toBeDisplayed is the set the book already
		// showed; everything else re-notifies on the next book open.
		shown := map[string]bool{}
		if list, ok := book["toBeDisplayed"].(nbt.List); ok {
			for _, item := range list.Items {
				if name, ok := item.(string); ok {
					shown[name] = true
				}
			}
		}
		if list, ok := book["recipes"].(nbt.List); ok {
			for _, item := range list.Items {
				name, ok := item.(string)
				if !ok {
					continue
				}
				p.UnlockedRecipes = append(p.UnlockedRecipes, name)
				if !shown[name] {
					if idx, ok := recipeIndex[strings.TrimPrefix(name, "minecraft:")]; ok {
						p.SeenRecipes = append(p.SeenRecipes, int32(idx))
					}
				}
			}
		}
	}
	return p
}

// False settings are omitted. The two lists are present even when empty.
var recipeSettingKeys = [4][2]string{
	{"isGuiOpen", "isFilteringCraftable"},
	{"isFurnaceGuiOpen", "isFurnaceFilteringCraftable"},
	{"isBlastingFurnaceGuiOpen", "isBlastingFurnaceFilteringCraftable"},
	{"isSmokerGuiOpen", "isSmokerFilteringCraftable"},
}

func (p playerPersist) recipeBookTag() map[string]any {
	recipes, toShow := nbt.List{}, nbt.List{}
	seen := make(map[int32]bool, len(p.SeenRecipes))
	for _, id := range p.SeenRecipes {
		seen[id] = true
	}
	for _, name := range sortedNames(p.UnlockedRecipes) {
		full := name
		if !strings.Contains(full, ":") {
			full = "minecraft:" + full
		}
		recipes.Elem = nbt.TagString
		recipes.Items = append(recipes.Items, full)
		if idx, ok := recipeIndex[strings.TrimPrefix(name, "minecraft:")]; !ok || !seen[int32(idx)] {
			toShow.Elem = nbt.TagString
			toShow.Items = append(toShow.Items, full)
		}
	}
	book := map[string]any{"recipes": recipes, "toBeDisplayed": toShow}
	for i, keys := range recipeSettingKeys {
		if p.BookOpen[i] {
			book[keys[0]] = int8(1)
		}
		if p.BookFilter[i] {
			book[keys[1]] = int8(1)
		}
	}
	return book
}

// Use a stable ordering for the two sets of recipe names.
func sortedNames(names []string) []string {
	out := append([]string(nil), names...)
	sort.Strings(out)
	return out
}

// uuidIntArray renders a UUID the way NBT int arrays hold it: four
// big-endian int32s, most-significant bits first.
func uuidIntArray(u [16]byte) []int32 {
	return []int32{
		int32(binary.BigEndian.Uint32(u[0:4])),
		int32(binary.BigEndian.Uint32(u[4:8])),
		int32(binary.BigEndian.Uint32(u[8:12])),
		int32(binary.BigEndian.Uint32(u[12:16])),
	}
}

// savePlayerFile writes one player's .dat under the world directory,
// the same file vanilla touches on disconnect and save-all.
func (s *Server) savePlayerFile(p playerPersist) error {
	s.waitNativeWorldSaveOwned()
	return writeNativePlayerFile(s.WorldDir, p)
}

func writeNativePlayerFile(worldDir string, p playerPersist) error {
	if worldDir == "" {
		return nil
	}
	u := p.UUID
	if u == ([16]byte{}) {
		return nil
	}
	dir := filepath.Join(worldDir, "players", "data")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := encodePlayerGzipNBT(playerDatCompound(p))
	if err != nil {
		return err
	}
	return world.WriteNativeWithBackup(filepath.Join(dir, DashUUID(u)+".dat"), data)
}

var savedDataGzipWriters = sync.Pool{
	New: func() any { return gzip.NewWriter(io.Discard) },
}

// writePlayerGzipNBT writes native gzipped NBT.
func writePlayerGzipNBT(path string, v any) error {
	data, err := encodePlayerGzipNBT(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func encodePlayerGzipNBT(v any) ([]byte, error) {
	var raw bytes.Buffer
	if err := nbt.WriteNamed(&raw, "", v); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	zw := savedDataGzipWriters.Get().(*gzip.Writer)
	zw.Reset(&out)
	defer func() {
		zw.Reset(io.Discard)
		savedDataGzipWriters.Put(zw)
	}()
	if _, err := zw.Write(raw.Bytes()); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// readPlayerGzipNBT reads a gzipped NBT file, accepting an
// uncompressed one too.
func readPlayerGzipNBT(path string) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodePlayerGzipNBT(path, raw)
}

func decodePlayerGzipNBT(path string, raw []byte) (any, error) {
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

// collectPlayerPersists gathers the persist for every online session
// and every remembered player — the set vanilla's PlayerList.save
// touches on save-all.
func (s *Server) collectPlayerPersists() map[[16]byte]playerPersist {
	persists := map[[16]byte]playerPersist{}
	s.sessions.Range(func(_, v any) bool {
		sess := v.(*Session)
		if sess.getName() != "" && sess.state.Load() == StatePlay {
			p := snapshotPlayer(sess)
			persists[p.UUID] = p
		}
		return true
	})
	s.savedPlayersMu.Lock()
	for name, p := range s.savedPlayers {
		if p.UUID == ([16]byte{}) {
			// Entries restored from the JSON store or written before
			// the uuid field existed key the player by name, so the
			// offline-mode uuid derives from it.
			if strings.Count(name, "-") == 4 {
				continue
			}
			p.UUID = offlineUUID(name)
		}
		persists[p.UUID] = p
	}
	s.savedPlayersMu.Unlock()
	return persists
}

// savePlayerFiles writes all three player stores — data/<uuid>.dat,
// stats/<uuid>.json, advancements/<uuid>.json — for every session and
// remembered player.
func (s *Server) savePlayerFiles() {
	persists := s.collectPlayerPersists()
	for _, p := range persists {
		if err := s.savePlayerFile(p); err != nil {
			if s.dataSaveErr == nil {
				s.dataSaveErr = err
			}
		}
	}
	s.savePlayerMetaFiles(persists)
}

// loadPlayerFiles caches healthy native primaries for saved-player consumers.
// A missing or damaged record is resolved only if that player joins.
func (s *Server) loadPlayerFiles() error {
	dir := filepath.Join(s.WorldDir, "players", "data")
	ents, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	loaded := map[string]playerPersist{}
	for _, e := range ents {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".dat") {
			continue
		}
		key := strings.TrimSuffix(name, ".dat")
		uuid, err := parseProfileUUID(strings.ReplaceAll(key, "-", ""))
		if err != nil || DashUUID(uuid) != key {
			continue
		}
		p, _, err := readNativePlayerFile(filepath.Join(dir, name), uuid)
		if err != nil {
			continue
		}
		loaded[key] = p
	}
	if len(loaded) == 0 {
		return nil
	}
	s.savedPlayersMu.Lock()
	s.rememberPlayersLocked(loaded)
	s.savedPlayersMu.Unlock()
	return nil
}

func readNativePlayerFile(path string, uuid [16]byte) (playerPersist, []byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return playerPersist{}, nil, err
	}
	value, err := decodePlayerGzipNBT(path, raw)
	if err != nil {
		return playerPersist{}, raw, err
	}
	root, ok := value.(map[string]any)
	if !ok {
		return playerPersist{}, raw, fmt.Errorf("%s: player root is %T", path, value)
	}
	p := playerFromDat(root)
	if p.UUID != uuid || uuid == ([16]byte{}) {
		return playerPersist{}, raw, fmt.Errorf("%s: player UUID does not match the filename", path)
	}
	return p, raw, nil
}

// loadNativePlayerForJoin reads uncached files on the connection goroutine
// before Play preparation resolves the destination. A newer remembered state
// still wins when the simulation owner admits this connection.
func (s *Server) loadNativePlayerForJoin(sess *Session) {
	uuid := sess.getUUID()
	if s.WorldDir == "" || uuid == ([16]byte{}) {
		return
	}
	if _, ok := s.savedPlayerForSession(sess); ok {
		return
	}
	dir := filepath.Join(s.WorldDir, "players", "data")
	name := DashUUID(uuid)
	path := filepath.Join(dir, name+".dat")
	p, raw, err := readNativePlayerFile(path, uuid)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Read player save for %s: %v", sess.getName(), err)
		}
		if raw != nil {
			pattern := name + "_corrupted_" + time.Now().Format("2006-01-02_15-04-05") + "-*.dat"
			if _, err := world.StageNativeFile(dir, pattern, raw); err != nil {
				log.Printf("Archive player save for %s: %v", sess.getName(), err)
			}
		}
		p, _, err = readNativePlayerFile(path+"_old", uuid)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				log.Printf("Read player backup for %s: %v", sess.getName(), err)
			}
			p = playerPersist{UUID: uuid, Health: defaultHealth, Food: defaultFood, Saturation: defaultSaturation}
		}
	}
	s.readNativePlayerMetaFiles(&p)
	if err == nil || len(p.Stats) > 0 || len(p.Advancements) > 0 {
		sess.nativeJoinPlayer.Store(&p)
	}
}
