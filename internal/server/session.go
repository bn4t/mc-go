package server

import (
	"crypto/md5"
	"crypto/rand"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

// The inventory revision is protected by the same lock as the slots.
// Every exclusive holder may change any slot, even without sending a
// menu update. Advance once per write lock, including no-op writes.
type inventoryMutex struct {
	sync.RWMutex
	revision uint64
}

func (m *inventoryMutex) Lock() {
	m.RWMutex.Lock()
	m.revision++
}

// Session is one connection's state. Each session runs on its own
// read goroutine; one writer goroutine drains the outbound queue.
// World shards and the tick coordinator run on theirs. The queue
// decouples slow readers from tick/broadcast paths: sess.write
// enqueues and never blocks on the socket, so a stalled client cannot
// stall the world or other sessions. Per-session FIFO preserves packet
// order; drops only happen after disconnect.
type Session struct {
	playerRecord
	id     int64
	server *Server
	// Detached state captured before the entity is retired.
	retiredAttributes  []playerAttributePersist
	retiredEffects     []playerEffectPersist
	retiredTicksFrozen int32
	walkingSpeed       float32
	walkingSpeedSet    bool
	flyingSpeed        float32
	flyingSpeedSet     bool
	listPresentation   *playerListPresentation
	acceptedSocket     bool // holds a pending Java permit whenever !hasSlot
	conn               net.Conn
	pr                 *protocol.Reader
	pw                 *protocol.Writer
	wmu                sync.Mutex
	state              atomic.Int32
	reconfiguration    atomic.Pointer[playReconfiguration]
	cookieRequest      *javaCookieRequest // simulation-owned
	// Configuration broadcasts and Finish Configuration share this gate so
	// the outbound queue cannot carry a configuration broadcast after Finish.
	configBroadcastMu   sync.Mutex
	configBroadcastOpen bool
	cookieMu            sync.Mutex
	cookieRequests      map[string]chan cookieRequestResult
	// profileProps is the session-server GameProfile properties
	// attached to Login Success in online mode; empty offline.
	profileProps []profileProperty
	// Negotiated client version: set to LatestVersion at accept, then
	// to the handshake's protocol at login. Handlers dispatch packet
	// IDs through ids() so one core serves multiple versions.
	ver Version
	// profile is selected once at login and owns codec/projection choices.
	// Legacy in-tree fixtures that set only ver resolve the same immutable profile.
	profile *javaProfile
	// lastPlayerAction is the idle clock for an admitted Java player. The
	// simulation owns it independently of the connection keepalive clock.
	lastPlayerAction time.Time
	// clientProto is the raw handshake protocol number.
	clientProto atomic.Int32
	// Keep-alive bookkeeping for configuration and play.
	kaNext       atomic.Int64
	keepAlive    atomic.Pointer[keepAliveProbe]
	rtt          atomic.Int64 // last measured round-trip, nanos
	tabLatencyMS atomic.Int32
	// busy counts packets currently being handled by the read loop. A
	// slow handler (a big /tick step runs hundreds of ticks inline, as
	// vanilla's does) leaves the client's queued replies unread, so the
	// keep-alive watchdog must not read that silence as a dead client.
	busy atomic.Int32

	queuedInput queuedInput
	inputEpoch  atomic.Uint32 // advances when the Play stage is entered
	// teleportNext issues Synchronize Player Position ids; the spawn
	// teleport is 1, server-initiated teleports count up from there.
	teleportNext atomic.Int32
	// A late movement frame retries the outstanding absolute destination.
	// These fields are owned by the simulation, like locTicks.
	teleportFrame  int32
	teleportTarget [3]float64
	// The per-player respawn and death records are guarded by posMu.
	respawn   playerRespawnPoint
	lastDeath playerDeathLocation
	// Player position (play stage). Guarded by posMu; the read loop
	// writes, tick/broadcast paths read.
	teleportAck atomic.Int32 // last confirmed teleport id, -1 none
	// Known and seen recipe-book keys are indexed by data.Recipes and
	// guarded by recipesMu.
	recipesMu       sync.Mutex
	unlockedRecipes map[int]bool
	seenRecipes     map[int32]bool
	// trackedEnts is the session's seenBy set — entity ids currently
	// paired, guarded by trackMu. lastTrackSect is the session's own
	// last-evaluated 16-block section (vanilla's movedPlayers branch).
	trackMu sync.Mutex
	// Attaching or detaching acquires posMu then trackMu. Readers
	// hold either lock. A cell changes under both posMu and directory.mu.
	directory     *sessionDirectory
	trackingCell  [2]int
	trackingSlot  int                    // guarded by directory.mu
	trackingPos   [3]float64             // position in the same snapshot as the cell, under directory.mu
	trackedBodyID int32                  // current owner index key, guarded by directory.mu
	boundBody     atomic.Pointer[Entity] // live registered *Entity owned by this session
	trackedEnts   map[int32]struct{}
	trackedBars   map[int32][16]byte
	lastTrackSect [3]int
	// Simulation-owned entity ID and exact last position sent by the body tracker.
	// An entity ID of zero disables relative player movement.
	trackedBodyEntityID int32
	trackedBodyPosition [3]float64
	// Play logins and late death returns can receive columns before
	// movement or a section change makes stationary entities visible.
	deferChunkPairing bool
	// One-based place in the current movement run, and the pairings that the
	// run decides for this receiver. Only used by the simulation owner and its
	// workers.
	moveStep   int32
	moveVisits []movementVisit
	drainPass  uint32 // last pass of the packet drain that stopped at this player
	stepPass   uint32 // last pass that took a step
	// Delivered columns right before the first pending frozen teleport.
	// Only used by the simulation owner until the next player frame.
	beforeTeleportColumns map[[2]int]bool
	// wpConns is the session's waypoint connection table — one conn per
	// tracked locator-bar transmitter entity id, ticked by
	// waypointTickStep (vanilla's ServerWaypointManager row for this
	// receiver).
	wpMu    sync.Mutex
	wpConns map[int32]*wpConn
	wpIcon  waypointIcon
	// The player frame restores the accepted position after the stat updates.
	wpRestoreSource bool // simulation owner
	// Range edits are applied once on the affected player's frame.
	wpReceiveDirty, wpTransmitDirty bool
	wpSourceWithdrawn               bool
	// tags holds the player's scoreboard labels for selectors and saves.
	tagMu sync.Mutex
	tags  []string
	// execEnt/execPos are the session-scoped frame an execute chain
	// applies around its leaf: `as`/`summon` bind execEnt so @s reads
	// the forked executor, `positioned`/`at`/`align` bind execPos so
	// ~ reads the forked origin. Commands run on their own goroutine,
	// so a plain field suffices.
	execEnt *dataEntity
	execPos *[3]float64
	// advSent/advCrits/advDirty track advancement sync state: defs sent,
	// criteria earned (adv id -> criterion -> millis), and advancements
	// awaiting the next UpdateAdvancements flush. Guarded by advMu.
	advMu         sync.Mutex
	advSent       map[string]bool
	advCrits      map[string]map[string]int64
	advDirty      map[string]bool
	advDirtyOrder []string
	advDone       map[string]bool
	advReset      bool
	// advMu protects this positive witness for the built-in tick
	// criterion. Rejoining and revoking it both reset the witness.
	advCraftAcquired bool
	// pendingAdv carries a returning player's saved advancement state
	// from applySavedPlayer to initAdvancements at join.
	pendingAdv map[string]savedAdv
	// A cold lookup belongs to this connection until its first admission.
	nativeJoinPlayer atomic.Pointer[playerPersist]
	// invSnap is the last-tick inventory snapshot that decides whether
	// the inventory_changed advancement trigger needs evaluating.
	invSnap         [slotCount]ItemStack
	invSnapOK       bool
	invSnapRevision uint64
	invMapSlots     uint64 // filled maps in invSnap, independent of the selected hand
	// The simulation owner tracks locked and marked maps by carried ID.
	carriedMaps map[int32]*carriedMapView
	// Player inventory window (46 slots), guarded by invMu. Slots are
	// populated from Set Creative Mode Slot and container clicks; the
	// selected hotbar slot (0-8) picks what Use Item On places.
	invMu      inventoryMutex
	inv        [slotCount]ItemStack
	carried    ItemStack
	quickCraft quickCraft // simulation-owner drag gesture
	// ender is the player's ender chest (27 slots), which /item addresses
	// as enderchest.N and which persists with the player.
	ender [27]ItemStack
	// Commands address both of these equipment slots, even though
	// neither has a corresponding slot in the inventory screen.
	bodyArmor ItemStack
	saddle    ItemStack
	// effects is the active mob-effect map (totem pops apply the
	// death_protection component's death effects).
	effMu   sync.Mutex
	effects map[int32]mobEffectInst
	// A new visible instance can resend the same particle color.
	refreshEffectParticles bool                // protected by effMu
	effectDisplay          playerEffectDisplay // simulation owner
	trackedEffects         playerEffectDisplay
	// effectSharedFlags is the effect-owned part of Entity metadata index zero.
	effectSharedFlags byte
	// sharedFlags holds the current metadata byte for entity pairing.
	sharedFlags      atomic.Uint32
	sharedFlagsDirty bool // simulation owner, pending shared flags for current trackers
	// Health in entity metadata has a separate baseline from Set Health.
	// The latter also includes food and reaches only this player.
	trackedHealth       float32
	hasTrackedHealth    bool
	embedded            embeddedArrows
	trackedArrows       int32
	respawnHealthDirty  bool // first tracker pass of a new body
	respawnReachPending bool // creative modifiers follow the bare bases
	// effectFrozenTicks separates player effect age from frozen world steps.
	effectFrozenTicks int64
	// Last actual/projected entity age consumed by infinite effects.
	infiniteEffectAge    int64
	infiniteEffectAgeSet bool
	// raidOmenPos is the village position Bad Omen converted at — the
	// raid_omen instance consumes it to anchor the raid on expiry.
	raidOmenPos *world.Pos
	invState    atomic.Int32
	// Slot and cursor changes waiting for the next menu broadcast.
	pendingInventoryChanges atomic.Uint64
	// Player recipe slots as last seen by the client, protected by invMu.
	pendingRecipeSlots map[int16]ItemStack
	// Book edits and delayed page resolution are published on the player pass.
	pendingBookSlots map[int16]bookSlotChange
	held             atomic.Int32
	// lastEquip is the player's equipment baseline — the stack
	// detectEquipmentUpdates last sent per wire slot (0-7). Count-only
	// changes also produce equipment updates.
	lastEquip        [playerEquipmentCount]ItemStack
	equipInit        bool
	equipSettledOK   bool
	equipSettledRev  uint64
	equipSettledHeld int32
	equipSettledBody int32
	// riding is the entity id of the vehicle this player mounted
	// (boat etc.) — zero when on foot.
	riding   atomic.Int32
	seatExit int32 // send this vehicle's list after the rider's next tracking pass
	// lavaRidePos latches the player's position the first tick their
	// vehicle is in lava (vanilla's enteredLavaOnVehiclePosition);
	// ride_entity_in_lava's distance predicate measures from it.
	// Touched only on the player tick.
	lavaRidePos [3]float64
	lavaRideSet bool
	// chatIndex counts this player's relayed chat messages; chatGlobal
	// counts messages delivered to this client (Player Chat Message
	// ordering counters).
	chatIndex  atomic.Int32
	chatGlobal atomic.Int32
	// Client settings from Client Information.
	infoMu sync.Mutex
	info   clientInfo
	// appearanceDirty belongs to the simulation owner.
	appearanceDirty byte
	// The pending prediction acknowledgement is flushed on the Play tick.
	blockAckSequence int32
	blockAckPending  bool
	// Survival digging state (see digTickStep): the latched dig, plus
	// vanilla's hasDelayedDestroy arm — a stop that arrived before the
	// progress completed still breaks the block once the tick count
	// crosses the requirement.
	digMu           sync.Mutex
	digPos          world.Pos
	digTicks        int
	digStage        int32
	digActive       bool
	digDelayed      bool
	digDelayedPos   world.Pos
	digDelayedTicks int
	// Survival player state owned by the simulation.
	health     float32
	food       int32
	saturation float32
	dead       bool
	deathTicks int16
	hurtTicks  int16
	// The dead body's tracking ends while its session remains respawnable.
	deathTrackingRetired bool
	invulnerable         bool
	// wonGame is set while the end credits run (the player has left
	// the level); seenCredits records that they were shown.
	wonGame, seenCredits bool
	fallDistance         float64
	extraFallParticles   bool
	impulseGraceTicks    int32
	impulseImpact        *[3]float64
	// fallStartY is where the current drop began — vanilla's
	// fall_from_height start_position reads this point.
	fallStartY float64
	fallStart  bool
	// explodeImpact/explodeCause are vanilla's
	// currentExplosionImpactPos + currentExplosionCause: the wind
	// charge burst latches the player's position and the cause entity
	// type; the first falling tick fires fall_after_explosion and
	// clears them.
	explodeImpact *[3]float64
	explodeCause  int32
	sneaking      bool
	flying        bool
	// swimming is Entity's shared-flag-4 swim state, updated by
	// awardMoveStats' updateSwimming port (enter only while
	// submerged; stay while feet touch water).
	swimming bool
	// poseEmit is a deferred DATA_POSE emit: updatePlayerPose stores
	// pose+1 and poseFlush writes the packet a playerTick later, the
	// way vanilla's sendChanges rides the pass after the tick that
	// dirtied the data (keeps a command's reply ahead of the emit).
	poseEmit atomic.Int32
	terrain  playerTerrain // simulation owner, one worker per player during preparation
	// lastMoveAt stamps the last accepted move packet — vanilla's
	// entity tick resolves the onGround flag from collision once a
	// tick has passed, so the jump check reads the support state,
	// not the previous packet's claim.
	lastMoveAt time.Time
	// Experience tracked from orbs (vanilla /xp levels ride later).
	xpTotal       int32
	xpLevel       int32
	xpProgress    float32
	personalScore int32
	// criteriaLast snapshots the last live-criteria value each read-only
	// scoreboard criterion was observed at — objectives read the delta:
	// vanilla writes a live criterion only when its value changed since
	// the objective's baseline (creation or the last write), not on
	// every event.
	criteriaLast map[string]int32
	// enchantSeed is the player's enchantment seed, rerolled on every
	// table enchant; it starts at 0 for a fresh player like vanilla's.
	enchantSeed int32
	// Hunger simulation: exhaustion accumulates toward food loss.
	exhaustion    float32
	foodTickTimer int
	starveTimer   int
	// takeXpDelay is Player.takeXpDelay — an xp-orb touch grants value
	// xp and sets it to 2, so orb pickups land every other tick.
	takeXpDelay int
	sprinting   bool
	jumping     bool
	// Last seven key states, including opposing keys and the sprint key.
	lastPlayerInput byte
	// moveInputX/Z are the lastClientInput WASD axes: x is +1 left,
	// -1 right; z is +1 forward, -1 backward; both-or-neither keys
	// leave 0. Feeds ServerPlayer.getLastClientMoveIntent.
	moveInputX int8
	moveInputZ int8
	// Combat timestamps use the player entity's age.
	inCombat                      bool
	combatStart, combatLastDamage int64
	// eatingTicks counts down an in-progress food use.
	eatingTicks int32

	// Independent use_cooldown groups count admitted player frames.
	cdMu      sync.Mutex
	cooldowns []itemCooldown
	// bowStartTick is the server tick a bow draw began on; zero means
	// not drawing.
	bowStartTick int64
	// tridentStartTick is the server tick a trident wind-up began on;
	// zero means not charging. Vanilla's releaseUsing needs >= 10
	// ticks of hold before the trident leaves the hand.
	tridentStartTick int64
	// crossbowStartTick is the server tick a crossbow charge began;
	// crossbowCharged is set once 25 ticks pass — the second use after
	// that fires instead of drawing again. Early release cancels.
	crossbowStartTick int64
	crossbowCharged   bool
	// fishingBobber is the entity id of the player's live bobber, or
	// 0; vanilla keeps the same link as Player.fishing.
	fishingBobber int32
	// usingItemID is the item id currently in continuous use
	// (including spyglass and spear); 0 when idle. Vanilla fires
	// using_item every tick while set.
	usingItemID      int32
	usingItemOffhand bool
	shieldOffhand    bool
	// Hand metadata for spears, Ender Eyes, horns and bundles.
	useFlags           byte
	useDirty           bool
	hornUseRemaining   int32
	bundleUseRemaining int32
	bundleUseSlot      int16
	bundleUseItem      ItemStack
	// levitationStart / levitationStartTick anchor the levitation
	// trigger — vanilla stamps them when the effect lands and clears
	// on removal.
	levitationStart     []float64
	levitationStartTick int64
	// netherEntry is the last Overworld position before entering the Nether.
	// Each transition replaces the pointer so save snapshots can retain it.
	netherEntry *[3]float64
	// invulnTicks is the damage grace vanilla grants after a hit: twenty
	// ticks counted down on the player tick, during which only damage
	// exceeding lastHurt lands, and only for the excess.
	invulnTicks int32
	// fireTicks is vanilla's remainingFireTicks on the player: each
	// tick decrements it and multiples of twenty deal a point of
	// on_fire damage; the shared-flags byte's on-fire bit tracks it.
	fireTicks int32
	// airSupply is vanilla's entityData air supply (NBT "Air",
	// metadata index 1): 300 full, drains one per tick with the eyes
	// in a water cell, refills by four anywhere else; reaching -20
	// resets it to zero with the drown-particle event and 2 damage.
	airSupply int32
	// frostActive/frostSent track the last update_attributes the
	// session was sent for the powder_snow MOVEMENT_SPEED modifier:
	// the packet emits only when the modifier appears, changes
	// amount, or disappears.
	frostActive bool
	frostSent   float64
	// inWater is the last body-volume water contact used by fall checks.
	inWater bool
	// inLava tracks fluid overlap on the living frame.
	inLava bool
	// attackTicker is vanilla's attackStrengthTicker: the ticks since
	// the last attack() call; it paces the damage cooldown scale and
	// resets on every attack that reaches the damage code.
	attackTicker int32
	// Swing packet timing belongs to the player entity and its living ticks.
	wireSwingActive bool
	wireSwingAge    int32
	wireSwingHand   int32
	// locTicks paces the location advancement trigger, which vanilla
	// fires for a player every twenty ticks (tickCount % 20).
	locTicks int32
	// entityTicks is the player entity's tickCount: it advances once
	// per entity game tick (playerFluidTickStep — sprint/step ticks
	// included, wall ticks while frozen since players are exempt),
	// NOT on the wall-clock connection tick like locTicks. Vanilla
	// paces LivingEntity.baseTick's freeze damage on tickCount % 40.
	entityTicks int64
	// lastHorizSq is the squared horizontal delta of the last move
	// packet — vanilla's knownMovement, which gates the sweep attack
	// (it must stay under (movement speed * 2.5)²).
	lastHorizSq float64
	// lastDelta is the full per-packet move vector — the spear jab
	// reads the holder's forward speed from it.
	lastDelta                [3]float64
	receivedMovementThisTick bool
	// Creative-menu drops recover allowance on admitted player frames.
	creativeDropThrottle int
	// spearUseTicks advances on admitted active player-use passes; stabbed
	// retains the distinct level-game-time contact cooldown timestamps.
	spearUseTicks int64
	stabbed       map[int32]int64
	lastHurt      float32
	// lastHurtBy is the entity id of the most recent damage source's
	// attacker, for killed_by/kill-score stat attribution.
	lastHurtBy int32
	// lastHurtPlayerBy/lastHurtPlayerTicks are LivingEntity's
	// lastHurtByPlayer + lastHurtByPlayerMemoryTime: the last PLAYER to
	// hurt this player, ticking down from 100 — getKillCredit resolves
	// it on death for scoreboard kill criteria. Mob/unattributed hurts
	// leave it untouched; respawn clears it with the rest of the
	// per-entity state.
	lastHurtPlayerBy    [16]byte
	lastHurtPlayerTicks int32
	// fallFlying is shared flag 7 — elytra glide. Vanilla owns it
	// server-side via LivingEntity.updateFallFlying: START_FALL_FLYING
	// sets it through tryToStartFallFlying, and the per-tick canGlide
	// check clears it the moment the glide conditions lapse.
	// fallFlyTicks is vanilla's fallFlyTicks counter — every twentieth
	// glide tick wears the glider one damage point.
	fallFlying   bool
	fallFlyTicks int32
	// travelMotion owns the scoped motion on this player's entity. Its
	// entity manager guards it alongside the motion components.
	travelMotion playerTravelMotion
	// Support and descent resolve on player frames. A later sync supersedes
	// deferred teleport motion even when the same player entity is retained.
	supportMotionPending  playerSupportMotion
	teleportTravelPending playerTeleportTravel
	// glideDelta is the resolved velocity used by glide travel, wall
	// damage, rocket boosts and native Motion while the flag is set.
	glideDelta [3]float64
	// healthDirty marks health/food/saturation changes to sync. Vanilla
	// sends at most one Set Health per player per tick, carrying the
	// end-of-tick values, so tick-side writers set this instead of
	// sending immediately; the player tick drains it.
	healthDirty atomic.Bool
	lastHealth  healthDisplay // last successful Set Health, simulation-owned
	// absorb is the absorption heart pool (half-hearts). Vanilla
	// sets it to 4*(amplifier+1) when the Absorption effect lands and
	// clears it on removal; damage soaks it before touching health.
	absorb float32
	// Open container and the window and state counters sent to the client.
	windowMu      sync.Mutex
	window        *openWindow
	windowState   int32
	windowCounter int32
	// Stale container clicks publish a full menu snapshot after applying
	// the click. Suppress intermediate slot and cursor updates to the actor.
	suppressContainerUpdates atomic.Bool
	// dim is the player's current dimension; set on play entry and by
	// dimension changes. nil means the overworld.
	// dimSwapPrev is the dimension the session really stands in while
	// an execute `in` fork has dim swapped to the forked level —
	// chunk-ticketing checks (dimHasLiveSession) read the real one.
	dimSwapPrev  atomic.Pointer[dimension]
	dimSwapDepth atomic.Int32
	// Portal contact and charge are local to a body and dimension.
	portalCharge        portalCharge
	portalCooldownTicks int
	wardenWarning       wardenWarningTracker
	// changingDimension holds the cooldown until the transfer is confirmed.
	// Owned by the simulation alongside the portal cooldown.
	changingDimension bool
	// entityID is this player's entity id in the shared Manager,
	// allocated on entering play so remote clients can track them.
	// spawned is set once the join burst (including spawn fan-out)
	// completes; leave fan-out only fires for spawned sessions.
	spawned atomic.Bool
	// Chunk streaming, guarded by sentMu. queued holds every column the
	// session has taken on - already streamed or still waiting - sent
	// only the ones the client has actually been given, which is what
	// hasChunk and the forget pass work on, and pending is the queue of
	// columns in the order they will go out. rate is how many columns a
	// batch holds under the client's last acknowledgement, zero until the
	// first acknowledgement; opened records whether the opening batch has
	// gone out; burst is how many of the ten batches that acknowledgement
	// bought are still owed; interval is the ticks between those batches
	// and cool the ticks still to wait before the next one.
	//
	// The queue is what the streaming throttle works on: the real server
	// sends one batch of columns per interval and nothing at all until the
	// client acknowledges a batch (see pumpChunks).
	// Live preparation targets/generations are owner-only. The pointer is also
	// read under sentMu by the chunk pump, which pauses the old pending queue.
	livePreparation  *joinPreparationJob
	liveGeneration   uint64
	liveTarget       joinPreparationTarget
	liveTargetSet    bool
	sentMu           sync.Mutex
	audience         *columnAudience // guarded by sentMu
	queued           map[[2]int]bool
	sent             map[[2]int]bool
	delivered        [4]deliveredTile // positive delivery hints, guarded by sentMu
	deliveredSnap    atomic.Pointer[[4]deliveredTile]
	pending          [][2]int
	arrivalBatch     int // resident prefix of a freshly reset Nether window, under sentMu
	rate             int
	opened           bool
	burst            int
	interval         int
	cool             int
	desiredChunkRate float32
	chunkQuota       float32
	// chunkPumpMu serializes whole batches: a window change on the
	// connection goroutine and the tick loop can pump at the same time.
	chunkPumpMu sync.Mutex
	// Chunk-cache center last sent to the client, guarded by sentMu.
	centerSet        bool
	centerX, centerZ int
	// Per-player game mode. Vanilla keeps the mode on the player, not
	// the server, so /gamemode and the Change Game Mode packet only
	// affect one session. Seeded from Server.GameMode at play entry;
	// guarded by modeMu because the tick and fan-out paths read it.
	// prevGameMode is vanilla's previousPlayerGameType: the mode held
	// before the last change, or -1 until the first switch.
	prevGameMode int32
	// Recipe book UI toggles per vanilla RecipeBookType (crafting,
	// furnace, blast furnace, smoker: open then filtering).
	bookMu     sync.Mutex
	bookOpen   [4]bool
	bookFilter [4]bool
	// Pages and title written into book-and-quill stacks, keyed by
	// inventory slot. The item model carries no components yet, so the
	// book's contents live here until components land.
	bookPages map[int16][]string
	bookTitle map[int16]string
	// Player Loaded opens the interaction gate immediately. Otherwise the
	// grace expires after the admitted player frames counted by the owner.
	loaded             atomic.Bool
	terrainGraceFrames int
	terrainLoadTick    atomic.Int64
	cameraTarget       int32
	// Player ticks advance the bed timer even when the level is frozen.
	// The level sleep check can skip the night once enough players are rested.
	sleeping   atomic.Bool
	sleepTicks atomic.Int32
	// sleepingPos is the bed's head-half position while asleep —
	// LivingEntity's sleeping_pos entity data + NBT key.
	sleepingPos atomic.Value
	pendingBed  *bedUpdate // simulation owner, cleared after the tracker pass
	// blocking is the raised-shield state: set by a use-item start on a
	// shield (either hand), cleared by the release_use_item action.
	blocking atomic.Bool
	// debugSubs is the client's debug subscription set — registry ids
	// from debug_subscription_request (0 = dedicated_server_tick_time),
	// like ServerPlayer.debugSubscriptions. The map is immutable: a new
	// request stores a fresh map, so the tick loop reads it lock-free.
	debugSubs       atomic.Pointer[map[int32]struct{}]
	debugHiveValues debugHiveValues
	debugBeeValues  map[int32]debugBeeValue // simulation owner
	debugRaidValues debugRaidValues
	// Player statistics counters and the last-sent baseline.
	statMu sync.Mutex
	stats  *statStore
	// seenAdvTabs holds advancement tabs the client reported as seen.
	seenAdvTabs map[string]bool
	// lastAdvTab mirrors PlayerAdvancements.lastSelectedTab: the root
	// tab the client last opened (empty = none selected).
	lastAdvTab string
	// Chat verification and delivery state are owned by the simulation.
	chatSession  *chatSessionKey
	signedChat   signedChatChain
	chatDelivery chatDeliveryState
	// lastChatAck records the legacy profile's last reported acknowledgement offset.
	lastChatAck atomic.Int32
	// customBrand is the client's reported brand, from the
	// minecraft:brand plugin channel.
	brandMu     sync.Mutex
	customBrand string
	// Outbound queue: write() enqueues, writeLoop drains to the socket.
	// Buffered so broadcasts never block the tick/IO path on a slow
	// reader; FIFO preserves per-session packet order.
	sendCh chan sendPkt
	// outMu serializes admission and retirement. Limits include the packet
	// currently being written, so dequeuing cannot hide retained bytes.
	outMu             sync.Mutex
	outPackets        int
	outFirst, outLast *outboundPage
	trackingPending   []sendPkt
	trackingListed    bool
	holdListed        bool // outMu, awaiting the end of an owned frame
	outBytes          int64
	outTerminal       bool
	outPacketLimit    int
	outByteLimit      int64
	writeTimeout      time.Duration
	done              chan struct{}
	closeOnce         sync.Once
	wg                sync.WaitGroup
	// closing marks a session whose disconnect was issued — kicked or
	// answered-closed — so name lookups stop resolving it before the
	// socket finishes tearing down.
	closing atomic.Bool
	// untracked guards the deferred transport cleanup.
	untracked atomic.Bool
	// disconnectSnapshot is simulation-owned and captures Play state
	// when retirement precedes the end of the TCP drain.
	disconnectSnapshot *playerPersist
	// persistenceSuperseded is simulation-owned and sticky: a later admitted
	// Java session owns this UUID's remembered/native state, even after leaving.
	persistenceSuperseded bool

	// Protected by directory.mu while attached.
	pairHints trackingHints
}

// sendPkt is one queued outbound action: either a packet or a
// compression-threshold switch. Threshold switches ride the same FIFO
// so the Set Compression packet itself goes out raw and everything
// after it is framed, exactly like the synchronous vanilla handshake.
type sendPkt struct {
	id        int32
	data      []byte
	terminal  bool
	probe     *keepAliveProbe
	delivered chan struct{} // closed by the writer after a successful write
	// setThreshold, when non-nil, switches the writer's compression
	// threshold instead of sending a packet.
	setThreshold *int32
	// charge is the retained uncompressed payload size, including its id.
	charge int64
	// future is resolved by a detached chunk encoder at this FIFO position.
	future *chunkFuture
	// writtenAt, when set, has capacity for one successful write receipt.
	writtenAt chan<- time.Time
	// playOnly guards asynchronous producers at the outbound phase boundary.
	playOnly bool
	// closeAfter ends the connection when the terminal packet is written.
	closeAfter bool
	// chunkStart marks the pump's opening frame. Packet IDs overlap phases.
	chunkStart bool
}

type keepAliveProbe struct {
	id        int64
	queued    time.Time
	writing   atomic.Bool // an echo can arrive before the write returns
	buffered  atomic.Bool // the Play reader has seen the full echo behind earlier packets
	delivered chan struct{}
	answered  chan struct{}
}

// The terrain-load grace follows admitted player frames during world freeze.
const loadedGraceFrames = 60

func (sess *Session) beginTerrainLoad(now int64) {
	sess.terrainLoadTick.Store(now)
	sess.terrainGraceFrames = 0
	sess.loaded.Store(false)
}

// recordPlayerAction advances the protocol 776 idle clock only after
// the packet's own admission checks. Transport traffic does not call it.
func (sess *Session) recordPlayerAction() {
	if sess.ver.Protocol == ProtocolVersion {
		sess.lastPlayerAction = time.Now()
	}
}

// interactionsOpen reports whether this session's world interactions -
// a use, a dig - are acted on yet. Until the client reports its terrain
// loaded, or the grace runs out, the real server drops them: no editor,
// no damage, no acknowledgement.
func (sess *Session) interactionsOpen(now int64) bool {
	if sess.ver.Protocol == ProtocolVersion {
		return !sess.dead && sess.clientTerrainReady()
	}
	if sess.loaded.Load() {
		return true
	}
	return now-sess.terrainLoadTick.Load() >= loadedGraceFrames
}

// A second open request can arrive before the client closes its
// previous screen. Settle the old menu before building the new
// inventory snapshot, even when both requests target the same block.
func (sess *Session) beginContainer(merchant bool) int32 {
	sess.windowMu.Lock()
	prev := sess.window
	sess.windowMu.Unlock()
	if prev != nil && (sess.ver.Protocol == ProtocolVersion || merchant || prev.merchant != nil) {
		sess.server.replaceMenu(sess, prev)
	}
	sess.quickCraft = quickCraft{}

	if sess.ver.Protocol != ProtocolVersion {
		return sess.server.nextWindow.Add(1)
	}
	sess.windowMu.Lock()
	// Zero is the player's inventory. Menu IDs repeat after 100 opens.
	sess.windowCounter = sess.windowCounter%100 + 1
	id := sess.windowCounter
	sess.windowMu.Unlock()
	return id
}

// initializeWindowLocked publishes a menu while windowMu is held. The
// protocol 776 initial content snapshot consumes the first state ID.
func (sess *Session) initializeWindowLocked(window *openWindow, legacyState int32) {
	sess.window = window
	sess.windowState = legacyState
	if sess.ver.Protocol == ProtocolVersion {
		sess.windowState = 1
		window.playerView = sess.playerSlotSnapshot()
	}
}

// Pos returns the last known player position.
func (sess *Session) Pos() (x, y, z float64, yaw, pitch float32, onGround bool) {
	sess.posMu.RLock()
	defer sess.posMu.RUnlock()
	return sess.px, sess.py, sess.pz, sess.yaw, sess.pitch, sess.onGround
}

func (sess *Session) respawnPoint() playerRespawnPoint {
	sess.posMu.RLock()
	defer sess.posMu.RUnlock()
	return sess.respawn
}

func (sess *Session) setRespawnPoint(point playerRespawnPoint) {
	sess.posMu.Lock()
	defer sess.posMu.Unlock()
	sess.respawn = point
}

func (sess *Session) lastDeathLocation() playerDeathLocation {
	sess.posMu.RLock()
	defer sess.posMu.RUnlock()
	return sess.lastDeath
}

func (sess *Session) setLastDeathLocation(location playerDeathLocation) {
	sess.posMu.Lock()
	defer sess.posMu.Unlock()
	sess.lastDeath = location
}

// getName returns the login name ("" before login), safe for concurrent use.
func (sess *Session) getName() string {
	sess.nameMu.RLock()
	defer sess.nameMu.RUnlock()
	return sess.name
}

func (sess *Session) setName(n string) {
	sess.nameMu.Lock()
	defer sess.nameMu.Unlock()
	sess.name = n
}

// setIdentity publishes name+uuid together so concurrent tab-list
// readers never observe a name with a zero UUID.
func (sess *Session) setIdentity(n string, u [16]byte) {
	sess.nameMu.Lock()
	defer sess.nameMu.Unlock()
	sess.name, sess.uuid = n, u
}

// getUUID returns the profile UUID, safe for concurrent use (the
// tab-list fan-out reads other sessions' rows).
func (sess *Session) getUUID() [16]byte {
	sess.nameMu.RLock()
	defer sess.nameMu.RUnlock()
	return sess.uuid
}

// ids returns this session's negotiated packet-ID table.
func (sess *Session) ids() ProtoIDs { return sess.ver.IDs }

// latency reports the last keep-alive round-trip, 0 if unmeasured.
// Anticheat plugins use it to excuse laggy clients.
func (sess *Session) latency() time.Duration {
	return time.Duration(sess.rtt.Load())
}

func (sess *Session) recordKeepAliveRoundTrip(rtt time.Duration) {
	sess.rtt.Store(rtt.Nanoseconds())
	// The latency in Player Info weights the previous value three to one.
	sess.tabLatencyMS.Store(int32((3*int64(sess.tabLatencyMS.Load()) + rtt.Milliseconds()) / 4))
}

// hasChunk reports whether the session is tracking column (cx,cz), the
// question the block, light, dig and sign fan-outs ask before sending an
// update. A column counts as tracked from the moment the session takes
// it on, not from the moment its chunk packet goes out - the same as the
// real server, which tracks a player whose chunk is still queued behind
// the streaming throttle.
func (sess *Session) hasChunk(cx, cz int) bool {
	sess.sentMu.Lock()
	defer sess.sentMu.Unlock()
	return sess.queued[[2]int{cx, cz}]
}

func (sess *Session) setPos(x, y, z float64, yaw, pitch float32, onGround bool) {
	sess.posMu.Lock()
	if sess.directory != nil {
		sess.directory.move(sess, x, y, z)
	}
	sess.px, sess.py, sess.pz = x, y, z
	sess.yaw, sess.pitch = yaw, pitch
	sess.onGround = onGround
	sess.posMu.Unlock()
	sess.playerRecord.markStateDirty()
}

// handleConn accepts an individual connection without a listener.
func (s *Server) handleConn(c net.Conn) {
	if !s.acceptJavaSocket() {
		_ = c.Close()
		return
	}
	s.handleAcceptedConn(c, s.nextID.Add(1))
}

// handleAcceptedConn runs handshake dispatch, then the phase state machine.
func (s *Server) handleAcceptedConn(c net.Conn, id int64) {
	// Serialize admission with shutdown before adding to its connection wait.
	s.runtimeMu.Lock()
	if s.shuttingDown.Load() {
		s.runtimeMu.Unlock()
		s.pendingJava.Add(-1)
		_ = c.Close()
		return
	}
	s.connections.Add(1)
	s.runtimeMu.Unlock()
	defer s.connections.Done()
	// untrack releases any player slot before we return this permit.
	defer s.pendingJava.Add(-1)
	sess := &Session{
		acceptedSocket: true,
		id:             id,
		server:         s,
		conn:           c,
		done:           make(chan struct{}),
		info:           clientInfo{Locale: "en_us", MainHand: 1},
	}
	sess.playerRecord.java, sess.playerRecord.core = sess, s
	sess.initOutbound()
	sess.pr = protocol.NewReader(c)
	sess.pw = protocol.NewWriter(c)
	sess.ver = LatestVersion()
	sess.teleportNext.Store(1)
	sess.state.Store(StateHandshaking)
	sess.wg.Add(1)
	go sess.writeLoop()
	defer func() {
		sess.closeQueue()
		sess.wg.Wait()
	}()
	s.track(sess)
	defer s.simulationAction(func() { s.untrack(sess) })
	// A connection accepted just before shutdown may register after the
	// shutdown snapshot. It still must not begin a new handshake.
	if s.shuttingDown.Load() {
		return
	}

	sess.readLoop()
}

// gone reports whether the session is closing or already torn down —
// name lookups must skip it so a same-named fresh session resolves.
func (sess *Session) gone() bool {
	if sess.closing.Load() {
		return true
	}
	select {
	case <-sess.done:
		return true
	default:
		return false
	}
}

func (sess *Session) readLoop() {
	// pr/pw are initialized in handleConn so the writer can start
	// before any broadcast can reach this session.
	hs, err := sess.pr.ReadPacket()
	if err != nil || hs.ID != IDHandshake {
		return
	}
	r := protocol.NewPacketReader(hs.Data)
	proto, err := r.VarInt() // client protocol version
	if err != nil {
		return
	}
	address, err := r.String()
	if err != nil {
		return
	}
	const maxAddressUnits = 255
	units := 0
	for _, ch := range address {
		units += utf16.RuneLen(ch)
		if units > maxAddressUnits {
			return
		}
	}
	if _, err := r.UShort(); err != nil { // port
		return
	}
	next, err := r.VarInt()
	if err != nil || r.Remaining() != 0 {
		return
	}
	sess.clientProto.Store(proto)

	switch next {
	case NextStatus:
		if !sess.server.EnableStatus {
			return
		}
		response := sess.server.statusResponseFor(proto)
		sess.state.Store(StateStatus)
		sess.server.handleStatus(sess, response)
	case NextLogin, NextTransfer:
		sess.state.Store(StateLogin)
		if next == NextTransfer && !sess.server.AcceptsTransfers {
			sess.server.sendLoginDisconnect(sess, `{"translate":"multiplayer.disconnect.transfers_disabled"}`)
			return
		}
		ver, ok := NegotiateVersion(proto)
		if !ok {
			reason := `{"translate":"multiplayer.disconnect.incompatible","with":[` + jsonString(LatestVersion().Name) + `]}`
			sess.server.sendLoginDisconnect(sess, reason)
			return
		}
		sess.ver = ver
		sess.server.handleLogin(sess)
	default:
		return
	}
}

func validJavaIdentifier(id string) bool {
	namespace, path, qualified := strings.Cut(id, ":")
	if !qualified {
		namespace, path = "", namespace
	}
	// Only this exact namespace is reserved. The same characters in
	// the path, including an unqualified "..", remain valid.
	if namespace == ".." {
		return false
	}
	allowed := func(char rune) bool {
		return char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || strings.ContainsRune("_.-", char)
	}
	return !strings.ContainsFunc(namespace, func(char rune) bool { return !allowed(char) }) &&
		!strings.ContainsFunc(path, func(char rune) bool { return char != '/' && !allowed(char) })
}

func readJavaString(r *protocol.PacketReader, maxUnits int32) (string, error) {
	size, err := r.VarInt()
	if err != nil {
		return "", err
	}
	if size < 0 || size > 3*maxUnits {
		return "", protocol.ErrStringTooLong
	}
	raw, err := r.Read(int(size))
	if err != nil {
		return "", err
	}
	text := decodeJavaUTF8(raw)
	if javaStringLength(text) > int(maxUnits) {
		return "", protocol.ErrStringTooLong
	}
	return text, nil
}

// writeJavaString writes UTF-8 after the caller checks the Java UTF-16 limit.
func writeJavaString(b *protocol.Buffer, text string) {
	b.VarInt(int32(len(text)))
	b.Raw([]byte(text))
}

func javaPacketDecodeDetail(state, name, packetType string, extra int) string {
	const decoder = "io.netty.handler.codec.DecoderException: "
	packet := "serverbound/minecraft:" + name
	if extra > 0 {
		return fmt.Sprintf("%sjava.io.IOException: Packet %s/%s (%s) was larger than I expected, found %d bytes extra whilst reading packet %s",
			decoder, state, packet, packetType, extra, packet)
	}
	return decoder + "Failed to decode packet '" + packet + "'"
}

func javaStringLength(text string) int {
	length := 0
	for _, char := range text {
		length += utf16.RuneLen(char)
	}
	return length
}

// OfflineUUID is the profile UUID vanilla assigns in offline mode.
// Exported so blackbox tests can build ops.json entries that name the
// same player the server will see.
func OfflineUUID(name string) [16]byte { return offlineUUID(name) }

// offlineUUID derives the vanilla offline-mode UUID:
// MD5("OfflinePlayer:"+name) with version/variant bits set.
func offlineUUID(name string) [16]byte {
	return nameUUID("OfflinePlayer:" + name)
}

func randomUUID() [16]byte {
	var uuid [16]byte
	_, _ = rand.Read(uuid[:])
	uuid[6] = (uuid[6] & 0x0f) | 0x40
	uuid[8] = (uuid[8] & 0x3f) | 0x80
	return uuid
}

func nameUUID(name string) [16]byte {
	sum := md5.Sum([]byte(name))
	sum[6] = (sum[6] & 0x0F) | 0x30
	sum[8] = (sum[8] & 0x3F) | 0x80
	return sum
}

func (sess *Session) clientTerrainReady() bool {
	return sess.loaded.Load() || sess.terrainGraceFrames >= loadedGraceFrames
}
