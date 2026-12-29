package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"mc-go/api/frontend"
	"mc-go/api/player"
	"mc-go/internal/event"
	"mc-go/internal/plugin"
	"mc-go/internal/world"
)

// Server owns one gameplay runtime shared by attached protocol listeners.
// Connection goroutines decode input; simulationAction serializes gameplay
// changes, snapshots and persistence. World shards own block storage. Bounded
// session queues isolate socket writers from gameplay actions. Plugins use
// synchronous decision hooks and asynchronous observation events.
//
// Configure fields before Start. Java 775/776 codecs share canonical 776 rules.
type Server struct {
	playersMu       sync.RWMutex
	players         map[player.ID]*playerRecord
	playerRevision  uint64          // simulation-owned replication sequence
	avatarReceivers []*playerRecord // simulation-owned, only admitted avatar mailboxes
	playerDirtyMu   sync.Mutex
	playerDirtyOne  *playerRecord
	playerDirty     map[*playerRecord]struct{}
	worldviewBudget worldviewBudget
	worldviews      map[*worldviewSubscription]struct{} // simulation-owned
	Addr            string
	MOTD            string
	serverIconPNG   []byte
	MaxPlayers      int
	// SimulationWorkers bounds concurrent lanes within a simulation phase,
	// including the owner. Zero uses the current GOMAXPROCS. One keeps
	// phases serial. Configure before starting the server.
	SimulationWorkers int
	// EnableStatus allows the Java Status handshake. New enables it by default.
	EnableStatus bool
	// HideOnlinePlayers omits the player sample from the Java status response.
	HideOnlinePlayers bool
	statusFavicon     statusFavicon // initialized before the runtime accepts connections
	statusPlayers     []*Session    // simulation-owned Java admission order
	statusRefreshAt   time.Time     // simulation-owned, zero after roster changes
	statusListing     atomic.Pointer[statusPlayerSnapshot]
	queryRoster       atomic.Pointer[[]string] // committed Java names in admission order
	// SpawnProtection is server.properties spawn-protection: the
	// Chebyshev radius around the world spawn non-ops may not build in
	// while an ops list exists (0 disables).
	SpawnProtection int
	// BeforeCommandStop runs outside simulation ownership before remote or
	// in-game stop commands initiate shutdown. Set it before Start.
	BeforeCommandStop func()
	// PauseWhenEmptySeconds sets the dedicated empty-server timeout in
	// units of 20 server ticks. Set it before Start. Zero disables it.
	PauseWhenEmptySeconds int32
	emptyTicks            atomic.Int32

	// MinecartImprovements advertises the 26.2 minecart_improvements
	// feature and publishes track steps from the current cart simulation.
	MinecartImprovements bool

	// KeepAliveEvery schedules Java Configuration and Play pings; non-positive
	// values select the 15s default.
	KeepAliveEvery time.Duration
	// KeepAliveTimeout bounds the time between writing a challenge and
	// receiving its matching echo. Non-positive values select the 15s default.
	KeepAliveTimeout time.Duration
	// SelectLoginJavaCookie optionally requests one 26.2 cookie after the
	// Login admission checks. Set it before Serve.
	SelectLoginJavaCookie LoginJavaCookieSelector
	// SelectInitialJavaCookie optionally selects one cookie exchange for a
	// 26.2 connection during initial Configuration. Set it before Serve.
	SelectInitialJavaCookie InitialJavaCookieSelector

	// OutboundPacketLimit and OutboundByteLimit bound each connection's
	// retained outbound work, including its active socket write. Exhaustion
	// disconnects the client rather than dropping ordered state or blocking
	// simulation. Non-positive values select 4096 packets and 8 MiB.
	OutboundPacketLimit int
	OutboundByteLimit   int64
	// WriteTimeout bounds each packet's socket write; non-positive uses 5s.
	WriteTimeout time.Duration
	// TrackingWriteInterval groups short bursts of entity movement and
	// locator updates per recipient, up to 20 ms. Zero disables grouping.
	TrackingWriteInterval time.Duration
	trackingWrites        trackingWriteSchedule
	outboundHold          outboundHold

	// Chunk encoding workers consume immutable owner-captured snapshots.
	// The global job/byte quotas include queued, running and reserved inputs;
	// encoded output separately consumes each session's outbound budget.
	// Saturated initial joins can encode one additional snapshot on the owner
	// at a time, preserving their packet order without waiting for workers.
	// Non-positive values use GOMAXPROCS, 128 jobs and 64 MiB.
	// Worker count never exceeds the job count or GOMAXPROCS.
	ChunkEncodingWorkers int
	ChunkEncodingJobs    int
	ChunkEncodingBytes   int64
	// ChunkTerrainCacheBytes bounds reusable protocol 776 terrain.
	// Negative disables it. Zero uses 1/128 of the Go soft memory
	// limit, or 32 MiB without a limit. Configure before serving.
	ChunkTerrainCacheBytes int64
	chunkTerrain           chunkTerrainCache
	chunkEncoderMu         sync.Mutex
	chunkEncoder           *chunkEncodingPool

	// WorldPath is the save file for block overrides (see world.Save).
	// Empty disables persistence: SaveWorld reports an error and boot
	// skips loading, so tests and ephemeral servers stay file-free.
	WorldPath string

	// WorldDir is a vanilla-format world directory: level.dat, the
	// SavedData files beside it, and dimensions/<namespace>/<path>/
	// region chunks. When set it takes precedence over WorldPath and
	// the world is saved in the format the real server reads, which is
	// what makes a world survive a handoff between the two.
	WorldDir string

	// OnlineMode is server.properties' online-mode: when true the
	// login stage runs the vanilla encryption handshake — a 1024-bit
	// RSA keypair, the encryption_request hello (empty server id,
	// X.509 public key, 4-byte challenge, shouldAuthenticate), the
	// AES/CFB8 stream, and the session-server hasJoined lookup whose
	// verified profile replaces the offline UUID.
	OnlineMode   bool
	loginCookie  atomic.Pointer[loginCookieRequest]
	loginQueries atomic.Pointer[[]LoginCustomQuery]

	// PreventProxyConnections includes the peer's IP in the online session lookup.
	PreventProxyConnections bool

	// EnforceSecureProfile requires a verified chat key for 776 messages
	// when online mode is enabled and player certificate keys are available.
	EnforceSecureProfile bool

	// AcceptsTransfers permits transfer handshakes to enter normal login.
	AcceptsTransfers bool
	resourcePack     *serverResourcePack // initialized by ApplyProperties before startup
	codeOfConduct    *codeOfConductTexts // initialized by ApplyProperties before startup
	serverLinks      *serverLinks        // initialized by ApplyProperties before startup
	biomeProfile     *javaProfile        // world-specific 776 biome registry, immutable after startup
	configTagBodies  map[int32][]byte    // world-specific Configuration bodies, initialized before sessions
	configItemTags   map[string][]string // resolved item names when folder packs replace or add tags
	beaconSpec       containerSpec       // owns this world's startup beacon payment filter

	// NetworkCompressionThreshold is the minimum packet body size for
	// login-negotiated zlib compression. Negative disables compression,
	// and zero compresses every packet after negotiation. New defaults to 256.
	NetworkCompressionThreshold int32

	// HasJoinedURL is the session-server endpoint online-mode logins
	// verify against; empty selects Mojang's. Tests point it at a
	// stub instead of the real service.
	HasJoinedURL string

	// ProfileKeySetURL overrides Mojang's public service key endpoint.
	ProfileKeySetURL string
	profileKeys      certificateKeyCache

	// loadMu guards worldLoaded, which makes LoadWorld idempotent so
	// the world a server was configured with is loaded exactly once
	// however many times loading is asked for.
	loadMu      sync.Mutex
	worldLoaded bool

	// WorldSeed is written into world_gen_settings.dat. It does not
	// change the flat generator's terrain, but the real server keeps it
	// and a mismatched seed is a world the two disagree about.
	WorldSeed int64

	// LevelType selects the overworld generator for a new world. An existing
	// world uses the generator from its saved world generation settings.
	LevelType string
	// WorldgenOverlay replaces worldgen data-pack entries (keys like
	// "biome/plains") for the normal generator, the way a world's data
	// packs override the built-in worldgen registries.
	WorldgenOverlay map[string]json.RawMessage
	// FlatPreset is the flat overworld's preset (server.properties
	// generator-settings); nil keeps the comparison preset (bedrock, two
	// dirt, grass in the_void) the blackbox world uses.
	FlatPreset *world.FlatPreset
	// flatGeneratorOptions is immutable metadata read from an existing save.
	flatGeneratorOptions *world.FlatGeneratorOptions
	// terrain is the normal overworld's chunk source (nil when flat).
	terrain *terrainSource

	// LevelName is what level.dat calls the world; empty uses the
	// world directory's base name, which is how vanilla names it.
	LevelName string

	// EnforceWhitelist reapplies whitelist admission to connected Java
	// players when the active list is enabled, narrowed or reloaded.
	EnforceWhitelist   bool
	whitelistOn        atomic.Bool
	idleTimeoutMinutes atomic.Int32
	// runtimePropertiesMu serializes updates to settings saved by commands.
	runtimePropertiesMu sync.Mutex
	runtimeProperties   *ServerProperties
	// autosaveOff holds the /save-off flag; debugRun and perfRun track
	// /debug and /perf profiling windows; jfrRunning is /jfr's.
	autosaveOff atomic.Bool
	debugRun    profileRun
	perfRun     profileRun
	jfrRunning  atomic.Bool

	// inGameTick is set for the duration of each GameTick — a dirty
	// pack queued from inside the tick flushes on this tick's
	// boundary like vanilla's sendChanges, while one queued off-thread
	// (a command dispatch) waits for the next.
	inGameTick atomic.Bool

	// simulation owns gameplay mutations; network I/O remains on its connections.
	simulation simulationExecutor

	// Owned by the simulation. Only admitted movement actions may reuse
	// the last validated locator snapshot between world frames.
	wpMover      *Session
	wpMotion     *wpMotionIndex
	moveRun      movementRun
	wpStationary map[int32]wpView
	wpDemand     bool
	// Initial Java joins prepare shared column caches in separate owner turns.
	joinPreparationMu sync.Mutex
	joinPreparer      *joinPreparationScheduler

	// GenerateStructures is recorded in the world's generator settings.
	// The zero value is false, so New sets the vanilla default (true);
	// it does not change the flat terrain, which has no structures to
	// generate either way.
	GenerateStructures bool
	// bonusChest carries the world's saved generator flag into native writes.
	bonusChest bool

	// DataPath is the save file for player state and block entities.
	// Empty derives it from WorldPath (".data.json" suffix); an empty
	// WorldPath with an explicit DataPath still persists data.
	DataPath string

	// TimeSyncEvery overrides the world-age broadcast cadence. Zero
	// uses twenty server ticks for 26.2 and one second for older
	// clients. Negative disables periodic sync entirely.
	TimeSyncEvery time.Duration

	// ViewDistance is the server's chunk view distance in columns.
	// The effective radius also honors the client's requested view
	// distance; scripted clients that never send Client Information
	// keep the minimal window. New defaults to 10.
	ViewDistance     int
	liveViewDistance atomic.Pointer[int32]

	// RegionCompression selects the record codec every region file a
	// save writes - chunk and entity regions alike. The zero value is
	// deflate, the native default and the only version before this
	// selection existed.
	RegionCompression world.RegionCodec

	// SimulationDistance controls the initial simulation radius in columns.
	// New defaults to 10.
	SimulationDistance     int
	liveSimulationDistance atomic.Pointer[int32]

	// GameMode is the default game mode for joining players. The
	// zero value is creative to keep library embeddings predictable;
	// the mc-go binary defaults to survival (vanilla's default).
	GameMode      byte
	forceGameMode bool // Apply the default on Java admission and when the default changes.

	// RconAddr/RconPassword configure the RCON listener: an empty
	// password disables it like vanilla's unset rcon.password.
	RconAddr     string
	RconPassword string
	// RCON broadcasts to operators by default, including for embeddings.
	rconBroadcastDisabled    bool
	consoleBroadcastDisabled bool
	// EnableQuery/QueryAddr configure the GameSpy4 UDP listener;
	// an empty QueryAddr binds the main port like vanilla's
	// query.port default.
	EnableQuery        bool
	QueryAddr          string
	queryBracketedHost string // Configured spelling for Query advertisements.
	// StartFrozen starts the game clock frozen, as though /tick freeze
	// had been issued before the first tick. It exists for tests that
	// need a loaded world handed over untouched - a furnace's saved
	// cook and burn counters are exactly the number of ticks since the
	// world was loaded, so a test comparing them against the real
	// server has to be able to say "no ticks yet" and cannot, since
	// the first thing a joining player does is tick the world while
	// the freeze command is still in flight.
	StartFrozen bool

	// runtimeMu serializes startup, attachment and shutdown. Listener lifetime
	// never owns these resources: multiple frontends share one runtime.
	runtimeMu      sync.Mutex
	runtimeStarted bool
	connections    sync.WaitGroup
	runtimeDone    chan struct{}
	runtimeStop    func()
	runtimeCtx     context.Context
	runtimeCancel  context.CancelFunc

	// compactSave is published under simulation ownership before capture. At
	// most one compact world snapshot/write job is admitted at a time; its
	// detached worker completes without taking simulation ownership.
	compactSave *compactWorldSaveJob
	// Nil uses SaveSnapshot.Write. Configure this internal writer before use.
	compactSaveWrite func(path string, snapshot *world.SaveSnapshot) error
	// dataSave follows the same owner-side admission rule for player/block-
	// entity JSON. Its worker never reads live gameplay state or takes owner
	// locks. A separate global fence serializes data-file writes across runtimes.
	dataSave *serverDataSaveJob
	// Nil uses serverDataSnapshot.write. Configure before use.
	dataSaveWrite func(path string, snapshot *serverDataSnapshot) error
	// Native snapshots follow the same single-job owner admission. Disconnect
	// player writes join this receipt before touching the same native files.
	nativeSave             *nativeWorldSaveJob
	nativeEntityRegions    map[string]*nativeEntityRegionState
	nativeEntityGeneration uint64
	// Native region writers share an owner-submitted FIFO, including selective
	// retirement writes. A subset receipt never substitutes for nativeSave.
	nativeWriteTail       <-chan struct{}
	tickRetirement        *scheduledRetirementJob
	tickRetirementWrite   func(*scheduledRetirementSnapshot) error
	tickRetirementRetryAt time.Time
	// Nil uses nativeWorldSaveSnapshot.write. Configure before use.
	nativeSaveWrite func(snapshot *nativeWorldSaveSnapshot) error

	listenersMu  sync.Mutex
	listeners    map[net.Listener]struct{}
	shuttingDown atomic.Bool

	bus      *event.Bus
	world    *world.World // overworld; also dims["minecraft:overworld"].w
	dims     map[string]*dimension
	maps     mapStore
	commands *plugin.Commands
	// activeCommandSource is scoped to neutralCommandActor under simulation
	// ownership. Normal player/network paths never read this frame.
	activeCommandSource *commandSourceFrame
	hooks               *plugin.Hooks
	pluginMu            sync.Mutex
	pluginManager       *plugin.Manager
	// compCommands are the built-in commands that answer with a chat
	// component rather than plain text (see timecmd.go).
	compMu       sync.RWMutex
	compCommands map[string]func(string, []string) reply
	entities     *Manager
	board        scoreboard
	nextWindow   atomic.Int32
	// World rules, guarded by rulesMu. Difficulty and the game-rule
	// table are server-wide in vanilla (every player sees the same
	// values). Native difficulty settings also carry the lock and hardcore flags.
	rulesMu            sync.RWMutex
	difficulty         byte
	propertyDifficulty *byte // configured value before new-world hardcore rules
	difficultyLocked   bool
	hardcore           bool
	gameRules          map[string]string
	// The world spawn, which a loaded level.dat can move; see
	// WorldSpawn. Guarded by spawnMu.
	spawnMu              sync.Mutex
	spawnPos             [3]int
	spawnYaw, spawnPitch float32
	spawnDimension       string
	haveSpawn            bool
	// effectiveSpawn is the runtime Default Spawn record, owned by simulation.
	effectiveSpawn defaultSpawnRecord
	// ServerDir holds the vanilla-format admin files and server-icon.png.
	// An empty directory setting skips those files.
	ServerDir string

	// ops maps player name to permission level (1-4), from ops.json.
	// OpsRequired turns on vanilla's gating: without it every player is
	// level 4, which is what library embeddings and the scripted test
	// clients rely on. The mc-go binary enables it.
	ops     map[string]int
	opsList []adminOpEntry
	// New operator grants use the dedicated server's configured default level.
	operatorPermissionLevel int

	adminProfiles adminProfileCache

	// banMu guards ban and whitelist indexes and their persisted list order.
	banMu                sync.Mutex
	bannedNames          map[string]profileBanReason
	bannedUUIDs          map[string]profileBanReason
	bannedIPs            map[string]*string // nil reason for a ban with no saved reason
	whitelisted          map[string]bool
	whitelistList        []adminWLEntry
	bansList             []adminBanEntry
	ipBansList           []adminIPBanEntry
	nextProfileBanExpiry time.Time
	nextIPBanExpiry      time.Time

	whitelistedUUIDs map[string]struct{} // rebuilt from whitelistList under banMu

	// borders holds one world-border state per dimension, keyed by the
	// dimension's minecraft: name.
	borderMu sync.Mutex
	borders  map[string]*border

	// forcedChunks is /forceload's per-dimension forced-chunk set.
	forcedChunks forcedChunkSet
	// forcedTerrain holds the forced columns awaiting generation.
	forcedTerrain []scheduledChunk
	// retiringForcedTerrain retains FULL reads until the ticket unload pass.
	retiringForcedTerrain map[scheduledChunk]bool
	// commandTerrain retains FULL reads for unticketed columns accessed by block commands.
	commandTerrain map[scheduledChunk]bool
	// pausedForcedEntities holds the forced centers already entity-ready
	// at the start of the current inactivity pause.
	pausedForcedEntities map[scheduledChunk]bool
	// datapacks is the enabled set /datapack mutates (seeded with the
	// vanilla pack); customPacks are packs /datapack create registered.
	datapacks   map[string]bool
	customPacks map[string]bool
	folderPacks *folderPackSelection
	// functions is the datapack function table loadFunctions fills from
	// WorldDir/datapacks: resource id -> command lines.
	functions              map[string][]string
	functionExecution      *functionExecution
	functionTags           map[string][]string
	functionTagLoadPending bool
	randomSequences        randomSequenceState
	functionSchedule       []scheduledFunction
	functionScheduleSerial uint64
	advancementPack        *advancementRegistry
	// Native structure template repository, shared by dimensions.
	structureTemplates map[string]map[string]any
	// patrolNext is PatrolSpawner.nextTick — the countdown to the next
	// natural-patrol roll; starts at 0 so the first decrement rearms it
	// to 12000+rand(1200) exactly like vanilla.
	patrolNext int64

	// stopwatches is the /stopwatch set: resource id -> start time.
	stopwatchMu sync.Mutex
	stopwatches map[string]time.Time

	// bossbars holds the /bossbar bars in creation order.
	bossbarMu          sync.Mutex
	bossbars           map[string]*bossBar
	bossbarOrder       []string
	bossbarSavePresent bool
	OpsRequired        bool
	// savedPlayers holds login-time snapshots restored from DataPath.
	// untrack writes it from each connection goroutine and join reads
	// it, so every access runs under savedPlayersMu.
	savedPlayersMu sync.Mutex
	savedPlayers   map[string]playerPersist
	joinShutdown   joinShutdownState
	dataSaveErr    error
	// seenJoin records the names that reached the play stage this boot,
	// so a reconnect draws the returning-player sync (attribute reset
	// stub) even when nothing was persisted to disk. Guarded by seenMu.
	seenMu   sync.Mutex
	seenJoin map[string]bool

	sessions      sessionDirectory // session ID -> *Session and tracking indexes
	nextID        atomic.Int64
	online        atomic.Int32
	occupiedSlots atomic.Int32 // simulation-owned writes, lock-free Java Login read
	pendingJava   atomic.Int64 // accepted sockets without a reserved player slot
	started       time.Time    // server boot, for world age sync

	// pendingSeatChanges records the riders already notified of a seat
	// change. Other viewers get the current list on the next player frame.
	pendingSeatChanges map[int32][]int32

	// clock is the game clock: 20 TPS, freezable and steppable.
	clock                tickClock
	playerLatencyTicks   int // simulation-owned Player Info broadcast counter
	defaultTimeSyncTicks int // simulation-owned 26.2 world-age sync counter
	// ticks is the scheduled block/fluid tick queue; see scheduler.go
	// and fluid.go.
	ticks *tickScheduler
	// rng drives random block ticks and any other simulated chance;
	// see blocktick.go.
	rng *randState
	// naturalSpawn is NaturalSpawner's bookkeeping (naturalspawn.go).
	naturalSpawn naturalSpawnState
	// randColumns stores section flags in groups of 64 per column.
	// randMu guards the map and its section entries.
	randMu      sync.Mutex
	randColumns map[randColumnKey]sectionRow

	// dirtyBlocks accumulates changed block positions per chunk
	// section across a tick; blockChangesFlushStep emits them the way
	// vanilla's ChunkHolder.broadcastChanges does — a lone change rides
	// block_update, several ride section_blocks_update, with the state
	// read at flush time. dirtyMu guards it.
	dirtyMu     sync.Mutex
	dirtyBlocks map[blockSectionKey]*sectionChanges
	// blockEvents is Level.blockEvent's queue — piston moves fire at
	// the tail of the tick (ServerLevel.tickBlockEvents).
	blockEvents []rsBlockEvent
	// testRun is the active server-owned registered GameTest run.
	testRun *testInstanceRun
	// testPack owns startup test/environment resource overrides.
	testPack *testInstancePack
	// movingPistons are the live moving-piston block entities — each
	// cell a piston move covered sits as a moving_piston for vanilla's
	// 2-tick interlude (progress += 0.5/tick, finalTick at >=1.0)
	// before its carried state lands.
	movingPistons []movingPiston
	// dirtyBEs holds block entities /data dirtied without a block
	// change — the sign re-render vanilla sends out of the same
	// tick-end broadcastChanges pass. dirtyBEOrder keeps it a queue.
	dirtyBEs     map[dirtyBEKey]bool
	dirtyBEOrder []dirtyBEKey
	// ticking is set while runGameLoop is alive — block changes batch
	// for the end-of-tick flush only then; without a ticker (unit tests
	// driving pipes directly) broadcastBlockState writes immediately.
	ticking atomic.Bool

	// Weather flags and timers belong to the server. Native startup
	// restores them before admission and the simulation advances them.
	// Join and gameplay readers use the current float32 intensities.
	weatherTimers  weatherTimers
	weatherRaining atomic.Bool
	weatherThunder atomic.Bool
	weatherRain    atomic.Int32 // float32 rainLevel bits, lerped
	weatherThundLv atomic.Int32 // float32 thunderLevel bits, lerped

	// storage is the /data storage scope — vanilla's CommandStorage:
	// a global map of resource-location id to NBT compound, empty for
	// ids nobody wrote. storageMu guards it.
	storageMu sync.Mutex
	storage   map[string]map[string]any
	// Written namespaces still have a native file after their last entry is removed.
	storageNamespaces map[string]struct{}
	flushHot          flushHotState
}

// New builds a server with its world, bus, and command registry.
// Call InitPlugins (or rely on main.go) before Serve.
func New(addr string) *Server {
	bus := event.New()
	s := &Server{

		EnforceSecureProfile: true,

		Addr:             addr,
		MOTD:             MOTD,
		MaxPlayers:       MaxPlayers,
		EnableStatus:     true,
		SpawnProtection:  16,
		beaconSpec:       *containerSpecs["beacon"],
		KeepAliveEvery:   defaultKeepAliveInterval,
		KeepAliveTimeout: defaultKeepAliveInterval,
		bus:              bus,
		world:            world.New(bus, 8),
		commands:         plugin.NewCommands(),
		hooks:            plugin.NewHooks(),
		entities:         NewManager(),
		storage:          map[string]map[string]any{},
		started:          time.Now(),

		NetworkCompressionThreshold: CompressionThreshold,
		operatorPermissionLevel:     defaultOperatorPermissionLevel,

		// Creative keeps existing scripted sessions deterministic;
		// the mc-go binary sets survival from -gamemode.
		GameMode:           GameModeCreative,
		GenerateStructures: true,
		WorldSeed:          1,
		difficulty:         DifficultyNormal,
		gameRules:          defaultGameRules(),
		ops:                map[string]int{},
		borders:            map[string]*border{},
		bossbars:           map[string]*bossBar{},
		ticks:              newTickScheduler(),
		rng:                newRandState(0x5DEECE66D),
		randColumns:        map[randColumnKey]sectionRow{},
		dirtyBlocks:        map[blockSectionKey]*sectionChanges{},
		dirtyBEs:           map[dirtyBEKey]bool{},
	}
	if s.ViewDistance == 0 {
		s.ViewDistance = 10
	}
	if s.SimulationDistance == 0 {
		s.SimulationDistance = 10
	}
	s.runtimeCtx, s.runtimeCancel = context.WithCancel(context.Background())
	s.runtimeDone = make(chan struct{})
	s.initDimensions()
	s.bindScheduledBlockTypes()
	s.registerBuiltins()
	s.registerWorldCommands()
	return s
}

// worldAgeTicks reports the world age vanilla syncs: the number of
// completed game ticks. It is the game clock rather than the wall
// clock, so a frozen or stepped game reports exactly the ticks it has
// simulated - the same thing /time query gametime answers with.
func (s *Server) worldAgeTicks() int64 {
	return s.gameTime()
}

// Bus exposes the event hub to plugins and tests.
func (s *Server) Bus() *event.Bus { return s.bus }

// World exposes the sharded world.
func (s *Server) World() *world.World { return s.world }

// Entities exposes the entity manager.
func (s *Server) Entities() *Manager { return s.entities }

// OnlineCount returns the number of player reservations exposed to embeddings,
// including Java clients completing initial admission.
func (s *Server) OnlineCount() int { return int(s.online.Load()) }

// Online keeps the old status-hook shape working.
func (s *Server) Online() int { return s.OnlineCount() }

// api adapts Server to plugin.API.
type serverAPI struct{ s *Server }

func (a serverAPI) Context() context.Context      { return a.s.runtimeCtx }
func (a serverAPI) Hooks() *plugin.Hooks          { return a.s.hooks }
func (a serverAPI) Bus() *event.Bus               { return a.s.bus }
func (a serverAPI) Commands() *plugin.Commands    { return a.s.commands }
func (a serverAPI) Kick(name, reason string) bool { return a.KickContext(a.s.runtimeCtx, name, reason) }
func (a serverAPI) KickContext(ctx context.Context, name, reason string) bool {
	id, found := a.s.playerIDByName(name)
	if !found {
		return false
	}
	return a.KickIDContext(ctx, id, reason)
}
func (a serverAPI) Teleport(name string, x, y, z float64) bool {
	return a.TeleportContext(a.s.runtimeCtx, name, x, y, z)
}
func (a serverAPI) TeleportContext(ctx context.Context, name string, x, y, z float64) bool {
	id, found := a.s.playerIDByName(name)
	if !found {
		return false
	}
	return a.TeleportIDContext(ctx, id, x, y, z)
}
func (a serverAPI) PlayerState(name string) (plugin.PlayerState, bool) {
	return a.s.PlayerStateOf(name)
}
func (a serverAPI) ReportViolation(v plugin.Violation) { a.s.ReportViolation(v) }
func (a serverAPI) ServerInfo() plugin.Info {
	return plugin.Info{
		VersionName:     VersionName,
		ProtocolVersion: ProtocolVersion,
		MOTD:            a.s.MOTD,
		MaxPlayers:      a.s.MaxPlayers,
	}
}

// InitPlugins runs every compiled-in registered plugin.
func (s *Server) InitPlugins() error {
	s.pluginMu.Lock()
	defer s.pluginMu.Unlock()
	if s.ShuttingDown() {
		return fmt.Errorf("server is shutting down")
	}
	if s.pluginManager != nil {
		return nil
	}
	manager, err := plugin.NewManager(s.runtimeCtx, serverAPI{s}, plugin.All())
	if err != nil {
		return err
	}
	s.pluginManager = manager
	return nil
}

// stopPlugins stops lifecycle resources outside the initialization lock.
func (s *Server) stopPlugins() {
	s.pluginMu.Lock()
	manager := s.pluginManager
	s.pluginManager = nil
	s.pluginMu.Unlock()
	if manager != nil {
		if err := manager.Close(); err != nil {
			log.Printf("plugins: %v", err)
		}
	}
	if s.hooks != nil {
		s.hooks.Close()
	}
	if s.bus != nil {
		s.bus.Close()
	}
}

// Serve accepts Java Edition connections on ln until it closes. It
// delegates to the registered "java" frontend so every protocol enters
// through the same Frontend abstraction. This method blocks.
func (s *Server) Serve(ln net.Listener) error {
	return s.ServeFrontend("java", ln)
}

// ServeFrontend serves a registered entry point over the shared runtime.
// Closing ln detaches this frontend. Stop releases the runtime itself.
func (s *Server) ServeFrontend(name string, ln net.Listener) error {
	if fe, ok := NewFrontend(name, s); ok {
		return fe.Serve(ln)
	}
	if fe, ok := frontend.New(name); ok {
		return s.Attach(fe, ln)
	}
	return fmt.Errorf("%s frontend not registered", name)
}

// ListenAndServe binds Addr and serves.
func (s *Server) ListenAndServe() error {
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	return s.Serve(ln)
}

// sessionByEntityID returns the play session owning an entity id.
func (s *Server) sessionByEntityID(eid int32) *Session {
	if eid == 0 {
		return nil
	}
	if owner := s.sessions.bodyOwner(eid); owner != nil {
		return owner
	}
	// Keep the general lookup for partially registered bodies.
	var out *Session
	s.sessions.Range(func(_, v any) bool {
		other := v.(*Session)
		if other.entityID.Load() == eid {
			out = other
			return false
		}
		return true
	})
	return out
}

// entityByID returns the managed entity with the id, if any.
func (s *Server) entityByID(eid int32) *Entity {
	if eid == 0 {
		return nil
	}
	if e, ok := s.entities.Get(eid); ok {
		return &e
	}
	return nil
}

func (s *Server) track(sess *Session) {
	s.sessions.Store(sess.id, sess)
}

func (s *Server) untrack(sess *Session) {
	if !sess.untracked.CompareAndSwap(false, true) {
		return
	}
	s.sessions.Delete(sess.id)
	s.removeAdmittedSessionOwned(sess)
	if sess.disconnectSnapshot == nil && sess.reconfiguration.Load() == nil {
		s.releaseDisconnectWorldLinksOwned(sess)
	}
	name := sess.getName()
	s.retirePlayerOwned(&sess.playerRecord, "Disconnected")
	if name == "" {
		return
	}
	if !s.joinShutdown.disconnected.Load() {
		s.reparkDim(sess.dimName())
	}
	s.saveDisconnectedPlayerOwned(sess, name)
}

func (s *Server) releasePlayerWorldLinksOwned(sess *Session) {
	// The receiver is going away. The body withdrawal handles the
	// other players' connections to this transmitter.
	s.wpDropAll(sess)
	// Retire crafting, cursor, and open-menu inputs exactly once.
	s.removePlayerMenus(sess)
	// A player who leaves is no longer editing anything: measured on 26.2,
	// the sign its editor was open on is free for the next player at once.
	s.releaseSignEdits(sess)
}

func (s *Server) releaseDisconnectWorldLinksOwned(sess *Session) {
	// Disconnect drops are paired after the body leaves the tracker
	// and before retirement removes the profile from the list.
	if sess.active.Load() {
		s.withdrawPlayerBodyOwned(&sess.playerRecord)
	}
	s.releasePlayerWorldLinksOwned(sess)
	if boat := s.playerNativeBoat(sess); boat != nil && !sess.replacement && !sess.persistenceSuperseded {
		// Save the seat and its root together before the logout removes the boat.
		p := s.snapshotDisconnectedPlayerOwned(sess, sess.getName())
		sess.disconnectSnapshot = &p
		sess.riding.Store(0)
		if player, ok := s.entities.GetPtr(sess.entityID.Load()); ok {
			player.Riding = 0
		}
		s.entities.Remove(boat.ID)
		s.broadcastEntityRemoveIn(boat.Dim, sess, []int32{boat.ID})
		return
	}
	s.dismount(sess)
}

// snapshotDisconnectedPlayerOwned remembers the disconnected player's state
// for the next join and returns it for file persistence.
func (s *Server) snapshotDisconnectedPlayerOwned(sess *Session, name string) playerPersist {
	if reentry := sess.reconfiguration.Load(); reentry != nil {
		// A body that failed to return from Configuration cannot replace
		// the already remembered state of the held player.
		return reentry.saved
	}
	sess.addCustomStat("leave_game", 1)
	p := snapshotPlayer(sess)
	// A replaced connection may tear down after its successor is admitted.
	if !sess.replacement && !sess.persistenceSuperseded {
		s.savedPlayersMu.Lock()
		s.rememberPlayerLocked(name, p)
		s.savedPlayersMu.Unlock()
	}
	return p
}

func (s *Server) saveDisconnectedPlayerOwned(sess *Session, name string) {
	if !sess.playerRecord.admitted {
		return
	}
	p := sess.disconnectSnapshot
	if p == nil {
		snapshot := s.snapshotDisconnectedPlayerOwned(sess, name)
		p = &snapshot
	}
	if s.dataPath() != "" {
		if err := s.saveServerDataOwned(); err != nil && s.dataSaveErr == nil {
			s.dataSaveErr = err
		}
	}
	// A newer admitted Java incarnation owns this UUID's native files.
	// Its authority survives retirement: late transport cleanup must not
	// overwrite its inventory, statistics or advancements after it leaves.
	if !sess.replacement && !sess.persistenceSuperseded {
		err := s.savePlayerFile(*p)
		if err == nil {
			err = s.retireSavedBoatRegionsOwned(*p)
		}
		if err != nil && s.dataSaveErr == nil {
			s.dataSaveErr = err
		}
		if err := s.savePlayerMetaFile(*p); err != nil && s.dataSaveErr == nil {
			s.dataSaveErr = err
		}
	}
}
