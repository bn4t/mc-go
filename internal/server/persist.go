package server

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"os"
	"strings"

	"mc-go/internal/data"
	"mc-go/internal/world"
)

// Server data persistence: player state (inventory, XP, survival
// stats) and block entities (sign text, chest contents), saved as
// versioned JSON next to the block overrides. WorldPath keeps its
// meaning for blocks; DataPath defaults to WorldPath with a ".data"
// suffix and empty disables data persistence.

type playerPersist struct {
	LocatorIcon waypointIcon `json:"locator_bar_icon,omitzero"`

	WalkSpeed  *playerAttributeJSONNumber `json:"walk_speed,omitempty"`
	FlySpeed   *playerAttributeJSONNumber `json:"fly_speed,omitempty"`
	Effects    []playerEffectPersist      `json:"effects,omitempty"`
	Attributes []playerAttributePersist   `json:"attributes,omitempty"`
	Inv        [slotCount]ItemStack       `json:"inv"`
	Carried    ItemStack                  `json:"carried"`
	Ender      [27]ItemStack              `json:"ender"`
	Body       ItemStack                  `json:"body"`
	Saddle     ItemStack                  `json:"saddle"`
	XPTotal    int32                      `json:"xp_total"`
	XPLevel    int32                      `json:"xp_level"`
	XPProgress float32                    `json:"xp_progress"`
	Score      int32                      `json:"score,omitempty"`
	Tags       []string                   `json:"tags,omitempty"`
	Health     float32                    `json:"health"`
	DeathTime  int16                      `json:"death_time,omitempty"`
	HurtTime   int16                      `json:"hurt_time,omitempty"`
	Food       int32                      `json:"food"`
	Saturation float32                    `json:"saturation"`
	Dim        string                     `json:"dim,omitempty"`
	X          float64                    `json:"x,omitempty"`
	Y          float64                    `json:"y,omitempty"`
	Z          float64                    `json:"z,omitempty"`
	// PositionSaved distinguishes a recorded zero height from an absent pose.
	PositionSaved bool                `json:"position_saved,omitempty"`
	Respawn       playerRespawnPoint  `json:"respawn,omitzero"`
	LastDeath     playerDeathLocation `json:"last_death_location,omitzero"`
	Motion        [3]float64          `json:"motion,omitzero"`
	NetherEntry   *[3]float64         `json:"nether_entry,omitempty"`
	RootVehicle   map[string]any      `json:"-"`
	// The fields below back the vanilla-format player file
	// (players/data/<uuid>.dat); the JSON store carries them too.
	UUID           [16]byte `json:"uuid,omitempty"`
	Yaw, Pitch     float32  `json:",omitempty"`
	OnGround       bool     `json:"on_ground,omitempty"`
	NoGravity      bool     `json:"no_gravity,omitempty"`
	FallFlying     bool     `json:"fall_flying,omitempty"`
	Flying         bool     `json:"flying,omitempty"`
	Absorb         float32  `json:"absorb,omitempty"`
	Exhaustion     float32  `json:"exhaustion,omitempty"`
	FoodTick       int32    `json:"food_tick,omitempty"`
	XPSeed         int32    `json:"xp_seed,omitempty"`
	Fire           *int32   `json:"fire,omitempty"`
	Air            *int32   `json:"air,omitempty"`
	TicksFrozen    int32    `json:"ticks_frozen,omitempty"`
	SleepTimer     int32    `json:"sleep_timer,omitempty"`
	SleepingPos    []int32  `json:"sleeping_pos,omitempty"`
	PortalCooldown int32    `json:"portal_cooldown,omitempty"`
	FallDistance   float64  `json:"fall_distance,omitempty"`
	SeenCredits    bool     `json:"seen_credits,omitempty"`
	Held           int32    `json:"held,omitempty"`
	GameMode       int32    `json:"game_mode"`

	ExtraFallParticles bool        `json:"extra_fall_particles,omitempty"`
	ImpulseGraceTicks  int32       `json:"impulse_grace_ticks,omitempty"`
	ImpulseImpact      *[3]float64 `json:"impulse_impact,omitempty"`

	// GameModeSaved marks entries that genuinely recorded a mode;
	// JSON files from before game-mode persistence carry a zero here
	// and must not force survival on their players.
	GameModeSaved bool `json:"game_mode_saved,omitempty"`
	// PrevGameMode is vanilla's previousPlayerGameType: the mode held
	// before the last switch, or -1 when the player never switched.
	PrevGameMode int32 `json:"prev_game_mode"`

	Invulnerable  bool                 `json:"invulnerable,omitempty"`
	WardenWarning wardenWarningTracker `json:"warden_warning,omitzero"`

	// Stats carries the player's counters, keyed "category:id". The
	// StatsOrder list preserves the stat table's insertion history —
	// it is what a vanilla stats file's key order reproduces, and the
	// Award Statistics emit order depends on it.
	Stats      map[string]int32 `json:"stats,omitempty"`
	StatsOrder []string         `json:"stats_order,omitempty"`
	// Advancements persists criterion progress keyed by advancement id:
	// done flags and per-criterion obtain times, mirroring vanilla's
	// advancements/<uuid>.json store.
	Advancements map[string]savedAdv `json:"advancements,omitempty"`
	// Native advancement progress is reconciled with loaded definitions at login.
	nativeAdvancementProgress bool
	// RecipeBook mirrors vanilla's recipeBook compound: the known
	// recipe ids, the display ids the client already marked seen, and
	// the per-category open/filtering toggles.
	UnlockedRecipes []string `json:"unlocked_recipes,omitempty"`
	SeenRecipes     []int32  `json:"seen_recipes,omitempty"`
	BookOpen        [4]bool  `json:"book_open"`
	BookFilter      [4]bool  `json:"book_filter"`
}

// savedAdv is one advancement's persisted progress.
type savedAdv struct {
	Done     bool             `json:"done,omitempty"`
	Criteria map[string]int64 `json:"criteria,omitempty"`
}

// signPersist is one sign's state on disk. Its styling travels with it:
// the dye colour and glow of each side and whether the sign is waxed are
// part of the block entity, not of the block, so dropping them here would
// lose them on the next load - and change what a joining client is sent.
// An unstyled side stores nothing and reads back as black, unglowing.
type signPersist struct {
	Dim           string `json:"dim,omitempty"`
	X, Y, Z       int
	Front         [4]string     `json:"front"`
	Back          [4]string     `json:"back"`
	FrontFiltered *[4]string    `json:"frontFiltered,omitempty"`
	BackFiltered  *[4]string    `json:"backFiltered,omitempty"`
	FrontTypes    signLineTypes `json:"frontTypes,omitzero"`
	BackTypes     signLineTypes `json:"backTypes,omitzero"`
	FrontColor    string        `json:"frontColor,omitempty"`
	BackColor     string        `json:"backColor,omitempty"`
	FrontGlowing  bool          `json:"frontGlowing,omitempty"`
	BackGlowing   bool          `json:"backGlowing,omitempty"`
	Waxed         bool          `json:"waxed,omitempty"`
}

type chestPersist struct {
	Dim       string `json:"dim,omitempty"`
	X, Y, Z   int
	Items     [chestSlots]ItemStack `json:"items"`
	LootTable string                `json:"loot_table,omitempty"`
	LootSeed  int64                 `json:"loot_seed,omitempty"`
}

// containerPersist covers the generic container family. The block name
// is stored so a reload can rebuild the menu spec without reading the
// world (the data file may be loaded before any chunk exists).
type containerPersist struct {
	Dim      string `json:"dim,omitempty"`
	X, Y, Z  int
	Block    string      `json:"block"`
	Items    []ItemStack `json:"items"`
	BrewTime int32       `json:"brew_time,omitempty"`
	Fuel     int32       `json:"fuel,omitempty"`
	Disabled uint16      `json:"disabled,omitempty"`
}

type serverDataFile struct {
	Version    int                      `json:"version"`
	Players    map[string]playerPersist `json:"players"`
	Signs      []signPersist            `json:"signs"`
	Chests     []chestPersist           `json:"chests"`
	Containers []containerPersist       `json:"containers,omitempty"`
}

const serverDataVersion = 3

// dataPath returns the effective data file for this server.
func (s *Server) dataPath() string {
	if s.DataPath != "" {
		return s.DataPath
	}
	if s.WorldPath == "" {
		return ""
	}
	return s.WorldPath + ".data.json"
}

// Save the same recipe names, highlights and settings for native
// player data, compact saves and entity NBT queries.
func (p *playerPersist) captureRecipeBook(sess *Session) {
	p.UnlockedRecipes, p.SeenRecipes = nil, nil
	sess.recipesMu.Lock()
	for idx := range sess.unlockedRecipes {
		if idx >= 0 && idx < len(data.Recipes) {
			p.UnlockedRecipes = append(p.UnlockedRecipes, data.Recipes[idx].ID)
		}
	}
	for id := range sess.seenRecipes {
		p.SeenRecipes = append(p.SeenRecipes, id)
	}
	sess.recipesMu.Unlock()
	sess.bookMu.Lock()
	p.BookOpen, p.BookFilter = sess.bookOpen, sess.bookFilter
	sess.bookMu.Unlock()
}

// snapshotPlayer captures a session's persistent state.
func snapshotPlayer(sess *Session) playerPersist {
	sess.invMu.RLock()
	p := playerPersist{Inv: sess.inv, Carried: sess.carried, Ender: sess.ender, Body: sess.bodyArmor, Saddle: sess.saddle}
	sess.invMu.RUnlock()
	walkSpeed := playerAttributeJSONNumber(sess.playerWalkingSpeed())
	p.WalkSpeed = &walkSpeed
	flySpeed := playerAttributeJSONNumber(sess.playerFlyingSpeed())
	p.FlySpeed = &flySpeed
	p.Attributes = snapshotPlayerAttributes(sess)
	p.LocatorIcon = sess.wpIcon
	p.Effects = snapshotPlayerEffects(sess)
	p.XPTotal = sess.xpTotal
	p.XPLevel = sess.xpLevel
	p.XPProgress = sess.xpProgress
	p.Score = sess.personalScore
	p.Tags = tagList(&dataEntity{sess: sess})
	p.XPSeed = sess.enchantSeed
	p.Health = sess.health
	p.DeathTime = sess.deathTicks
	p.HurtTime = sess.hurtTicks
	p.Invulnerable = sess.invulnerable
	p.Food = sess.food
	p.Saturation = sess.saturation
	p.Exhaustion = sess.exhaustion
	p.FoodTick = int32(sess.foodTickTimer)
	fire := sess.fireTicks
	p.Fire = &fire
	air := sess.airSupply
	p.Air = &air
	p.Absorb = sess.absorb
	p.FallDistance = sess.fallDistance
	p.ExtraFallParticles = sess.extraFallParticles
	p.ImpulseGraceTicks = sess.impulseGraceTicks
	p.ImpulseImpact = sess.impulseImpact
	p.PortalCooldown = int32(sess.portalCooldownTicks)
	p.NetherEntry = sess.netherEntry
	p.WardenWarning = sess.wardenWarning
	p.SeenCredits = sess.seenCredits
	p.SleepTimer = sess.sleepTicks.Load()
	p.SleepingPos = sess.sleepingPositionNBT()
	p.Flying = sess.flying
	p.FallFlying = sess.fallFlying
	p.UUID = sess.getUUID()
	p.Dim = sess.dimName()
	p.X, p.Y, p.Z, p.Yaw, p.Pitch, p.OnGround = sess.Pos()
	p.TicksFrozen = sess.retiredTicksFrozen
	if sess.server != nil {
		p.Motion = playerMotionForSave(sess, sess.server.entities)
		if entity, ok := sess.server.entities.GetPtr(sess.entityID.Load()); ok {
			p.TicksFrozen = entity.TicksFrozen
			p.NoGravity = entity.NoGravity
		}
		p.RootVehicle = sess.server.snapshotPlayerNativeBoat(sess)
	}
	p.PositionSaved = true
	p.Respawn = sess.respawnPoint()
	p.LastDeath = sess.lastDeathLocation()
	p.Held = sess.held.Load()
	sess.modeMu.RLock()
	p.GameMode = int32(sess.gameMode)
	p.GameModeSaved = true
	p.PrevGameMode = sess.prevGameMode
	sess.modeMu.RUnlock()
	sess.statMu.Lock()
	if st := sess.stats; st != nil && len(st.counts) > 0 {
		p.Stats = make(map[string]int32, len(st.counts))
		// Vanilla's stats file iterates its map when writing, so the
		// stored key order is the map's iteration order — the order
		// the entries reload in.
		order := fastutilIterDesc(st.insertOrder)
		for _, k := range order {
			key := statPersistKey(k)
			p.Stats[key] = st.counts[k]
			p.StatsOrder = append(p.StatsOrder, key)
		}
	}
	sess.statMu.Unlock()
	p.captureRecipeBook(sess)
	sess.advMu.Lock()
	if len(sess.advCrits) > 0 || len(sess.advDone) > 0 {
		p.Advancements = map[string]savedAdv{}
		for id, crits := range sess.advCrits {
			e := p.Advancements[id]
			e.Criteria = make(map[string]int64, len(crits))
			for c, t := range crits {
				e.Criteria[c] = t
			}
			p.Advancements[id] = e
		}
		for id := range sess.advDone {
			e := p.Advancements[id]
			e.Done = true
			p.Advancements[id] = e
		}
	}
	sess.advMu.Unlock()
	return p
}

// SaveServerData captures a coherent player/block-entity snapshot under the
// simulation owner, then serializes and writes detached values outside it. The
// call waits for its own write result. Capture still pauses gameplay.
func (s *Server) SaveServerData() error {
	for {
		var job *serverDataSaveJob
		var admitted bool
		var err error
		s.simulationAction(func() {
			if s.ShuttingDown() {
				err = net.ErrClosed
				return
			}
			if job = s.pendingServerDataSaveOwned(); job != nil {
				return
			}
			job, err = s.startServerDataSaveOwned()
			admitted = err == nil
		})
		if err != nil || job == nil {
			return err
		}
		// Busy callers reserve no snapshot and wait without ownership. They
		// retry admission, including shutdown, before capturing their own cut.
		<-job.done
		if admitted {
			return job.err
		}
	}
}

// saveServerDataOwned preserves the disconnect write fence. Waiting for an
// earlier submitted worker, capture and waiting for this save all remain owned;
// workers must never need the owner to finish. Terminal disconnects also call
// this during shutdown, before Shutdown joins connection cleanup.
func (s *Server) saveServerDataOwned() error {
	if job := s.pendingServerDataSaveOwned(); job != nil {
		<-job.done
	}
	job, err := s.startServerDataSaveOwned()
	if err != nil {
		return err
	}
	<-job.done
	return job.err
}

// LoadServerData restores players and block entities from the data
// file; a missing file is not an error (fresh server).
func (s *Server) LoadServerData() error {
	path := s.dataPath()
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var f serverDataFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return err
	}
	if f.Version != serverDataVersion {
		return fmt.Errorf("server: data version %d, want %d", f.Version, serverDataVersion)
	}
	// Pre-version-2 files carry no Dim; their entries belong to the
	// overworld, matching the flat world they were written against.
	for _, sp := range f.Signs {
		d := s.dims[sp.Dim]
		if d == nil {
			d = s.dims[dimOverworld]
		}
		d.signs.mu.Lock()
		if d.signs.signs == nil {
			d.signs.signs = make(map[world.Pos]*signText)
		}
		st := signText{
			Front: sp.Front, Back: sp.Back,
			frontFiltered: sp.FrontFiltered, backFiltered: sp.BackFiltered,
			frontTypes: sp.FrontTypes, backTypes: sp.BackTypes,
			frontColor: sp.FrontColor, backColor: sp.BackColor,
			frontGlowing: sp.FrontGlowing, backGlowing: sp.BackGlowing,
			waxed: sp.Waxed,
		}
		d.signs.signs[world.Pos{X: sp.X, Y: sp.Y, Z: sp.Z}] = &st
		d.signs.mu.Unlock()
	}
	for _, cp := range f.Chests {
		d := s.dims[cp.Dim]
		if d == nil {
			d = s.dims[dimOverworld]
		}
		d.chests.mu.Lock()
		if d.chests.chests == nil {
			d.chests.chests = make(map[world.Pos]*chestData)
		}
		d.chests.chests[world.Pos{X: cp.X, Y: cp.Y, Z: cp.Z}] = &chestData{slots: cp.Items, lootTable: cp.LootTable, lootSeed: cp.LootSeed}
		d.chests.mu.Unlock()
	}
	// Generic containers rebuild their spec from the stored block name,
	// which also restores the shulker box's color and drop item.
	for _, cp := range f.Containers {
		d := s.dims[cp.Dim]
		if d == nil {
			d = s.dims[dimOverworld]
		}
		blk, ok := world.BlockState(cp.Block)
		if !ok {
			continue
		}
		spec, ok := containerSpecFor(blk)
		if !ok {
			continue
		}
		item, _ := world.ItemIDForBlockState(blk)
		c := &containerData{
			spec: spec, slots: make([]ItemStack, spec.slots), block: cp.Block, item: item,
			brewTime: cp.BrewTime, fuel: cp.Fuel, disabled: cp.Disabled,
		}
		copy(c.slots, cp.Items)
		d.containers.mu.Lock()
		if d.containers.containers == nil {
			d.containers.containers = make(map[world.Pos]*containerData)
		}
		d.containers.containers[world.Pos{X: cp.X, Y: cp.Y, Z: cp.Z}] = c
		d.containers.mu.Unlock()
	}
	s.savedPlayersMu.Lock()
	s.savedPlayers = f.Players
	s.invalidateSavedPlayersIndexLocked()
	s.savedPlayersMu.Unlock()
	return nil
}

// rememberPlayerLocked records an authoritative disconnect or native-file
// value. All known aliases of its UUID must agree: native snapshots collect
// by UUID, while login and JSON stores also retain historical name keys.
// Callers hold savedPlayersMu. Raw JSON imports intentionally retain their
// existing semantics; this helper does not infer recency among imported values.
func (s *Server) rememberPlayerLocked(key string, p playerPersist) {
	s.rememberPlayerIndexedLocked(key, p)
}

// rememberPlayersLocked batches native-file ingestion so boot scans existing
// aliases once, rather than once for each imported player. Incoming native files
// are expected to carry distinct UUIDs; conflicting malformed files have no
// recency information and gain no ordering guarantee here.
func (s *Server) rememberPlayersLocked(updates map[string]playerPersist) {
	s.savedPlayers = normalizeRememberedPlayers(s.savedPlayers, updates)
	s.invalidateSavedPlayersIndexLocked()
}

// normalizeRememberedPlayers mutates only caller-owned maps: either the locked
// remembered store or a private persistence snapshot. Active snapshot overlays
// use the same identity rules without changing the live remembered generation.
func normalizeRememberedPlayers(players, updates map[string]playerPersist) map[string]playerPersist {
	if players == nil {
		players = make(map[string]playerPersist)
	}
	byUUID := make(map[[16]byte]playerPersist, len(updates))
	for _, p := range updates {
		if p.UUID != ([16]byte{}) {
			byUUID[p.UUID] = p
		}
	}
	for alias, previous := range players {
		uuid := previous.UUID
		// Legacy name-keyed records predate the UUID field. Match the
		// same effective identity used by native snapshot collection.
		if uuid == ([16]byte{}) && strings.Count(alias, "-") != 4 {
			uuid = offlineUUID(alias)
		}
		if p, ok := byUUID[uuid]; ok {
			players[alias] = p
		}
	}
	for key, p := range updates {
		if p.UUID != ([16]byte{}) {
			p = byUUID[p.UUID]
		}
		players[key] = p
	}
	return players
}

// savedPlayerForSession reads the same in-memory login record for preparation
// and final restoration. Callers must not mutate its referenced maps or slices.
func (s *Server) savedPlayerForSession(sess *Session) (playerPersist, bool) {
	s.savedPlayersMu.Lock()
	defer s.savedPlayersMu.Unlock()
	p, ok := s.savedPlayers[sess.getName()]
	if !ok {
		p, ok = s.savedPlayers[DashUUID(sess.getUUID())]
	}
	if !ok {
		if recovered := sess.nativeJoinPlayer.Load(); recovered != nil {
			return *recovered, true
		}
	}
	return p, ok
}

func (p playerPersist) hasSavedPosition() bool {
	// Compact saves written before PositionSaved used nonzero Y as the marker.
	return p.PositionSaved || p.Y != 0
}

// applySavedPlayer loads a player's stored state into a joining
// session, if any. Entries keyed by player name come from the JSON
// store; entries a vanilla-format world loaded come keyed by uuid.
// The results report whether it restored a usable position and the frozen
// tick count and gravity flag for the joining entity.
func (s *Server) applySavedPlayer(sess *Session) (restoredPosition bool, ticksFrozen int32, noGravity bool) {
	p, ok := s.savedPlayerForSession(sess)
	if !ok {
		return false, 0, false
	}
	sess.invMu.Lock()
	sess.inv = p.Inv
	sess.carried = p.Carried
	sess.ender = p.Ender
	sess.bodyArmor = p.Body
	sess.saddle = p.Saddle
	sess.invMu.Unlock()
	if p.WalkSpeed != nil {
		sess.walkingSpeed, sess.walkingSpeedSet = p.savedWalkingSpeed(), true
	}
	if p.FlySpeed != nil {
		sess.flyingSpeed, sess.flyingSpeedSet = p.savedFlyingSpeed(), true
	}
	s.restoreSavedPlayerEffects(sess, p.Effects)
	sess.wpIcon = p.LocatorIcon
	sess.seenCredits = p.SeenCredits
	sess.xpTotal = p.XPTotal
	sess.xpLevel = p.XPLevel
	sess.xpProgress = p.XPProgress
	sess.personalScore = p.Score
	sess.tagMu.Lock()
	sess.tags = cloneDataSaveSlice(p.Tags)
	sess.tagMu.Unlock()
	sess.enchantSeed = p.XPSeed
	if sess.enchantSeed == 0 {
		// Player.readAdditionalSaveData rerolls a zero XpSeed.
		sess.enchantSeed = int32(rand.Uint32())
	}
	sess.health = p.Health
	sess.dead = sess.health <= 0
	sess.deathTicks = p.DeathTime
	sess.hurtTicks = p.HurtTime
	sess.invulnerable = p.Invulnerable
	// A saved sleeping position wakes the player during admission. An
	// awake body's counter resumes from its saved signed value.
	if len(p.SleepingPos) != 3 {
		sess.sleepTicks.Store(p.SleepTimer)
	}
	sess.food = p.Food
	sess.saturation = p.Saturation
	sess.exhaustion = p.Exhaustion
	sess.foodTickTimer = int(p.FoodTick)
	sess.fireTicks = p.savedFireTicks()
	sess.airSupply = p.savedAirSupply()
	sess.absorb = p.Absorb
	sess.fallDistance = p.FallDistance
	sess.extraFallParticles = p.ExtraFallParticles
	sess.impulseGraceTicks = p.ImpulseGraceTicks
	sess.impulseImpact = p.ImpulseImpact
	sess.portalCooldownTicks = int(p.PortalCooldown)
	sess.netherEntry = p.NetherEntry
	sess.wardenWarning = p.WardenWarning
	sess.flying = p.Flying
	sess.fallFlying = p.FallFlying
	if p.Held >= 0 && p.Held <= 8 {
		sess.held.Store(p.Held)
	}
	if p.GameModeSaved && p.GameMode >= GameModeSurvival && p.GameMode <= GameModeSpectator {
		sess.modeMu.Lock()
		sess.gameMode = byte(p.GameMode)
		sess.prevGameMode = p.PrevGameMode
		sess.modeMu.Unlock()
	}
	if p.nativeAdvancementProgress {
		sess.pendingAdv = sess.reconcileNativeAdvancements(p.Advancements)
	} else if len(p.Advancements) > 0 {
		sess.pendingAdv = p.Advancements
	}
	if len(p.UnlockedRecipes) > 0 || len(p.SeenRecipes) > 0 ||
		p.BookOpen != [4]bool{} || p.BookFilter != [4]bool{} {
		sess.recipesMu.Lock()
		if sess.unlockedRecipes == nil {
			sess.unlockedRecipes = map[int]bool{}
		}
		for _, id := range p.UnlockedRecipes {
			if idx, ok := recipeIndex[strings.TrimPrefix(id, "minecraft:")]; ok {
				sess.unlockedRecipes[idx] = true
			}
		}
		if sess.seenRecipes == nil {
			sess.seenRecipes = map[int32]bool{}
		}
		for _, id := range p.SeenRecipes {
			if sess.ver.Protocol != ProtocolVersion || sess.unlockedRecipes[int(id)] {
				sess.seenRecipes[id] = true
			}
		}
		sess.recipesMu.Unlock()
		sess.bookMu.Lock()
		sess.bookOpen, sess.bookFilter = p.BookOpen, p.BookFilter
		sess.bookMu.Unlock()
	}
	if len(p.Stats) > 0 {
		sess.statMu.Lock()
		sess.ensureStats().restoreSavedStats(p)
		sess.statMu.Unlock()
	}
	sess.setRespawnPoint(p.Respawn)
	sess.setLastDeathLocation(p.LastDeath)
	// Vanilla resumes the player where they logged out: dimension and
	// position both restore.
	if d := s.dimensionByName(p.Dim); d != nil && p.hasSavedPosition() {
		sess.setDimension(d)
		sess.setPos(p.X, p.Y, p.Z, p.Yaw, p.Pitch, p.OnGround)
		if pos := p.SleepingPos; len(pos) == 3 {
			s.setBedOccupied(d, world.Pos{X: int(pos[0]), Y: int(pos[1]), Z: int(pos[2])}, false)
		}
		return true, p.TicksFrozen, p.NoGravity
	}
	return false, p.TicksFrozen, p.NoGravity
}
