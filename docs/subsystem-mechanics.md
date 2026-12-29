# Subsystem Mechanics and Invariants

Detailed per-subsystem implementation notes and measured bounds referenced from
[`ARCHITECTURE.md`](../ARCHITECTURE.md). For runtime ownership, public APIs,
capacity benchmarks, save pipeline design, and remaining architectural stages,
see [`ARCHITECTURE.md`](../ARCHITECTURE.md). For the living parity matrix and
slice logs, see [`GOAL.md`](../GOAL.md).

## Contents

- [Scheduled ticks, chunk admission, and persistence](#scheduled-ticks-chunk-admission-and-persistence) (16 notes)
- [World clocks, weather, and heightmap caches](#world-clocks-weather-and-heightmap-caches) (3 notes)
- [Commands, execute plans, functions, and scoreboards](#commands-execute-plans-functions-and-scoreboards) (21 notes)
- [Entities, attributes, effects, mounts, and mobs](#entities-attributes-effects-mounts-and-mobs) (40 notes)
- [Physics, collisions, hazards, and automation](#physics-collisions-hazards-and-automation) (12 notes)

## Scheduled ticks, chunk admission, and persistence

Scheduled block dispatch retains a bounded current-dispatch record containing
original block identity, deadline and priority. Clone snapshots this record and
queued work before inserting destination requests; overlapping copies cannot
recursively copy their own additions. Area clearing also cancels collected work,
so the dispatcher skips canceled local entries. Fluid work remains independent.
The level advances its world age and dispatches due block and fluid callbacks
before ordinary entity ticks. A projectile can therefore read a fluid gradient
created by a scheduled spread on the same tick.
Native global sub-tick ordering and chunk queue persistence are not implemented
by this mechanism.

Scheduled block and fluid dispatch inspects due positions before gathering
player ranges. With 256 or more due chunks and at least 32 loading areas,
the server builds independent loading and simulation masks in parallel
within its worker budget. A mask groups 32 by 32 chunks per dimension and
exists for one dispatch. Only the simulation owner prepares terrain,
checks current block and fluid identities and runs callbacks in order.
Smaller sets use direct range checks.

Fluid scheduler keys retain exact builtin registered owners, distinguishing
source from flowing water/lava. A duplicate same-position/owner request retains
its first deadline and priority; different owners coexist. Dispatch rejects stale
owners after replacement. Intrinsic and waterlogged source water share the water
registration. This preserves block-only clone/clear semantics.
The simulation owner snapshots pending scheduled work into primitive per-chunk
records before asynchronous save work. World capture clones those slices and
includes tick-only generated columns. Native chunk lists retain registered
owner, signed relative int32 delay and priority; already-collected callbacks
are excluded. Output sorts by delay, priority and position because the current
queue does not retain native sub-tick insertion order. Native-server readback
is pinned. Full-chunk queue restoration retains distinct record IDs separately
from owner membership, so polling a loaded duplicate clears membership while
other records may remain. Per-owner minimum indexes keep deadline queries
constant-time; removals inspect only that owner. Restored deadlines are relative
to game age, and existing registered-owner dispatch guards remain in force.
Saved rows now activate under the bounded admission policy described below;
complete ticket lifecycles and native sub-tick order remain separate work.

Player retirement captures a detached attribute/effect snapshot before the
physical entity is removed. Subsequent disconnect/kick persistence uses this
snapshot, retaining remaining player-tick durations without offline decay.
Native attribute packing keeps permanent command/effect modifiers and omits
transient held equipment; the permanent category does not imply infinite effect
lifetime. Raw maps load before the native walking-ability movement-base override.
Effect duration, identity and modifiers remain coupled: only actual effect
transitions remove their IDs, including command-overridden active IDs. Absent
effect IDs remain ordinary command state. Hidden effect chains and attribute
modifier slices are deep-copied before asynchronous save work. JSON keeps finite
legacy numbers and represents nonfinite attribute/ability values by IEEE64 bits;
NBT retains its native numeric types. Effect templates reproduce through
`tools/geneffectattrs/README.md` and do not imply complete effect mechanics.

Native full-chunk loading now decodes detached scheduled-tick records separately
from terrain. Valid list siblings survive malformed entries; registered IDs
normalize default namespaces, numeric tags follow Java int conversion and
priority clamps to the native range. X/Z chunk ownership is checked without
inventing a Y-bound codec rule. Duplicate records and list order remain intact.
The server consumes this handoff after regions and block entities load, before
normal ticking. Protochunk promotion and the full native ticket lifecycle remain
separate from the current full-chunk loader.

Saved-tick queue primitives distinguish unactivated relative records from active
absolute deadlines. They preserve pending membership, duplicates and list order,
and can poll only an eligible chunk set without rescheduling blocked records.
Startup now defers saved rows until actual materialization and loading admission
from ready players or existing forced chunks. Loading, simulation, FULL readability
and entity-loaded predicates have separate measured radii. Due dispatch checks
simulation admission without rearming blocked deadlines; only due buckets can
prepare chunks. Loaded queries remain observational. Frozen player passes can
activate queues without advancing time, while no-session manual ticking preserves
the embedding API. Clone activates eligible source rows before copying. General
unload/repack, temporary tickets, forced-ticket persistence and a complete
asynchronous chunk lifecycle remain open.

Block conditions resolve pure FULL/materialization readiness after predicate
parsing. Unavailable positions are runtime errors, not false predicates:
unless cannot invert them. Terminal conditions report the position error while
run chains stay silent. No-controller embedding access remains unchanged;
actual chunk unloading is a separate lifecycle.

Block-tag queries require operator2 and expose the modeled canonical saved
block-entity view, omitting only outer storage identity, coordinates and packing
markers. Nested items/components and unopened loot remain intact; missing block
entities return explicit TAG_End. This route is separate from smaller client
update tags. Full subtype coverage and unloaded lookup lifecycle remain open.

Selective dimension snapshots capture only explicitly named columns and merge
those records into existing regions, preserving untouched compressed bytes and
timestamps. Empty selected tick lists clear stale work. Capture occurs under the
simulation owner; callers must serialize all writers to the same region. Each
region replacement is atomic, without fsync or multi-file transaction guarantees.
Scheduled-container retirement now uses this storage API; it does not establish
full backend/entity unloading. Untouched external records survive. A selected
record that grows past the external threshold moves its payload to a
c.<x>.<z>.mcc side file (the in-file record becomes the measured 5-byte stub),
and a record written in-file or deleted reclaims the side file, as the native
writer does.

Native entity persistence owns physical source slots after supported hydration.
Startup validates entity-region framing and decodes the same file bytes from
one read. Merges retain independent copies of the raw records and timestamps.
Terrain and entity readers reuse the zlib decoder within each region scan.
Each zlib record validates its own stream checksum.
Saves select previous, current and unsettled submission slots; successful IO
advances ownership. Registered but unsupported roots and passenger composites remain opaque
and unhydrated, including cloud, experience-orb and marker roots. Unregistered
passenger nodes are skipped so valid siblings can load; unregistered standalone
roots remain opaque. Exactly zero-byte native entity-region files contain no
records and can receive their first selected write. The final allocated sector
can end immediately after a complete record. A truncated header or record,
an overlapping allocation or a sector beyond the file blocks a merge.
Physical slots
establish replacement authority independently of declared NBT Position. Failed
loads block writes, and partial writes retain their footprint for the next save.
Unselected compressed records and timestamps survive unchanged. Writes remain
nontransactional across files and provide no fsync guarantee. Entity and chunk
region records now read in every version the real reader accepts — zlib, gzip,
none, LZ4 block streams and external c.<x>.<z>.mcc stubs. A record that fails
to decode is treated as absent during chunk loading. The writer honors server.properties
region-file-compression — deflate, the default, none or lz4 — for every region
it writes, and a record of 256 or more sectors is stored externally, its
c.<x>.<z>.mcc side file reclaimed on in-file replacement or deletion. gzip
stays readable but not selectable, matching the native property domain; the
lz4 compressor emits the measured stream framing, not the native library's
byte-identical match choices. Both directions are pinned against the real
server: mc-go-written none, LZ4 and external records are handed to vanilla,
which restores the marker chunks and saved mobs, and its own resave of the
external chunk carries the original oversized block-entity NBT. Export without loading
grants no authority over
preexisting roots. This does not implement runtime entity unloading.

Supported generic living corpses remain persistent until physical removal,
including linked passengers and dying living parents with live riders. Loading
restores saved Health/DeathTime without replaying death loot, XP or credit
callbacks; remaining admitted corpse ticks continue to retirement. Dedicated
dragon/nonliving paths, player death, animation and unloading remain separate.

Eligible hopper extraction and insertion unpack latent chest/barrel loot at the
container's own biome origin with no opening player. Disabled hoppers and full
extraction recipients preserve unopened loot; later menu access does not award
loot credit already consumed by automation. Existing one-item movement and
cooldowns remain. Native checks use explicit enabled states and default stack
caps; redstone transitions, double-chest automation, other container families
and automated latent-loot restart behavior remain separate. Hopper `/setblock`
loads its `Items` and `TransferCooldown` through the existing block-entity codec;
an omitted cooldown resets to -1, including same-state replacements, while
explicit zero stays zero. Native comparison pins exact five-slot menus, ignored
out-of-range slots, empty inventory replacement, a two-tick one-item transfer
and cold reload from a completed-save copy made before shutdown. Chest, barrel
and furnace ingress remain independent controls. This does not claim other
hopper NBT fields, redstone transitions or latent-loot restart parity. Execute biome conditions now use the existing zoomed lookup for
the bound dimension and parsed position, including edited quart boundaries and
generated terrain. Block, biome and loaded conditions resolve local caret triples through the
existing source-rotation math and cached executor eye height, then floor the
exact result to a block position. Ordinary integer and relative block positions
retain their existing parser. Native comparisons distinguish seven rotated
local targets from absolute/relative references and source negatives, eye/feet
anchors, positioned anchor reset and dimension/coordinate-scale order. The new
local path rejects mixed triples and native-invalid nonfinite, exponent and
leading-plus spellings with bounded typed-error controls. The loaded condition uses the transformed column without generating missing chunks.
The block condition retains its bound-dimension and unavailable-column guards,
and its tag, state and block-entity predicates work with local positions. The
same shared source-frame resolver now also serves `if blocks`, `if items
block`, `if data block`, `store ... block`, `positioned` and `facing` caret
triples; the plan compiler validates and resolves positioned locally. Direct
`/setblock`, `/fill` and `/clone` positions use the same source snapshot and
floored local resolution while their absolute integer/~ parsers stay in place.
The `/data` block target and from-block source sites use the active frame
for both world and local coordinates. Both `/item` block target/source
parsers also use the local resolver. `/spawnpoint` (after its optional target)
and `/setworldspawn` use the same resolver for their optional position, with
native cursor offsets: mixed triples mark the argument start, numeric failures
mark after the caret and exponents mark after the numeric prefix. `/place`
structure and feature positions and both `/fillbiome` corners also use it.
Fillbiome normalizes the quantized quart box before writing and reporting its
success coordinates, matching native for unaligned and reversed corners. All
five `/loot` position sites (spawn, insert, replace block, fish and mine) share
the resolver too; no production caller invokes the old block-position parser
directly. Complete error cursor ranges, biome tags and biome unloaded-query
errors remain separate.

Normal ocean-portal and supported standard portal commands lazily sample
FULL-chunk worldgen heightmaps after
prior ordered placement writes. Samples survive later commands, block edits and
saves on the same resident BaseChunk; weak identity keys allow replacement and
cold load to discard them. Cache metadata is never serialized or used to
materialize missing chunks. Natural ProtoChunk heightmap stages remain separate.
Native physical unloading and interactions with other command map consumers
remain unverified while the backend retains its resident columns. Other commands'
configured-zero seed fallback is unchanged by these scoped normal-portal paths.
The ocean-portal seed-zero comparison explicitly matches a persistent oak-leaf column before
its first heightmap sample. Native generated oak canopy and Go sparse decoration
differ at that column, changing whether portal debris can descend through the
low frame. This generated-decoration gap remains unresolved; the controlled
fixture establishes matched-input placement, not untouched whole-terrain parity.

The standard ruined portal is supported only when its original weighted selection
chooses on_land_surface or underground in a matching standard normal overworld. It receives the
actual generator seed, including zero, and retains WORLD_SURFACE_WG separately
from the ocean portal's OCEAN_FLOOR_WG. Generator biome coldness is independent of
live biome edits. The selected underground branch retains the same random draws, generator base
columns and original biome source. Seed 4096 pins its origin, carved air, frame,
lava, loot chest and processed magma both before and after a live snowy edit.
Actual normal seeds 0 and 1 pin the surface branch. Other source settings/dimensions and whole-terrain,
all-template/seed or native physical-unload parity remain unclaimed.

Persisted creepers restore powered and ignited state with signed fuse/radius
fields. Live ignition is sticky under false/absent NBT; powered state is
replaceable. Elapsed swell resets on cold construction and survives live edits.
Both flags serialize explicit bytes. Native readback covers actual Go entity-only
exports. The separately reproduced NPC `/tag` save failure is now fixed at the
mutation owner: nonempty Tags use a detached NBT string list and removing the
last tag omits Tags. Full SaveWorld and cold reload pass for generated creeper/pig
controls and the actual four-creeper native fixture; a native public storage
decoder accepts the Go output. This establishes tag writer compatibility, not
additional native physical-world or creeper lifecycle behavior.

Tree edge shape updates retain generation-time leaf block-tick requests in the
owning proto chunk. The provider hands detached requests to the simulation
owner, which preserves their block identity and relative delay through the
existing FULL activation and save paths. Leaf distance checks use the built-in
leaf block family: scaffolding's differently ranged property has the same name
but is not the native leaf property. Other generation-time tick families and
the provider's decoration order remain separate limitations.

## World clocks, weather, and heightmap caches

Builtin world clocks separate world age from Overworld and End totals. Each
clock owns float32 fraction/rate and a paused flag; global advance_time changes
progression and effective network rates without overwriting saved rates. Native
world_clocks.dat decoding defaults malformed/missing known entries independently
and discards unknown IDs. Legacy level Time/DayTime does not seed absent clocks.
The simulation owner captures detached nested state into LevelData.ClockStates;
the single existing native writer serializes it. Nil ClockStates preserves the
legacy internal writer API, while an explicit empty map remains empty. Clock-time
GameTest setup/teardown changes only the chosen integer total and clears its
fraction, preserving rate/pause and restoring no elapsed test time.
Command selection can explicitly choose either builtin clock independently of
the source dimension. Pause/resume/rate changes preserve the fractional position
and emit the selected clock, including repeated accepted controls. Rate parsing
uses float32 bounds; query results retain measured long-remainder behavior and
typed timeline errors. Set/add reuse the measured float32 time-argument parser
for day/second/tick units and integer saturation. Six builtin markers resolve
strictly to their next day-period occurrence, even at an exact marker boundary;
valid identifiers normalize default namespaces before lookup. Custom resources,
remaining delimiter/error precedence and completions remain partial.

Explicit /place structure supports swamp huts, desert pyramids, jungle temples, igloos, ocean/beached shipwrecks, cold/warm ocean ruins, the flat-safe jungle/swamp/desert ruined portals, flat/standard-normal overworld ocean portals, the standard normal-overworld portal's selected surface and underground setups and nether fortresses. It validates the command source position and covered chunk readiness, builds an unregistered plan over detached live blocks, applies ordered writes, installs generated block entities and admits persistent residents. The planner receives the level generator's sea level and flat top height, and each chunk's postProcess and region stream come from the level random source, as PlaceCommand does; the jungle temple's moss selector, the pyramid's cellar/roof and the beached shipwreck's sink therefore vary per placement. Command chunk snapshots are built with NewProtoChunk and filled through ProtoChunk.Set so WORLD_SURFACE_WG and OCEAN_FLOOR_WG track live blocks below y=0 as well; template pieces such as the igloo and shipwreck sample them while placing. Natural structure caches remain untouched. Command cat finalization observes registered hut context and moon phase separately from natural hut generation. Other structures and broader coordinate/dimension semantics remain incomplete.

Overworld flat command portal corner searches use the generator's original
block strata, including air and fluids. Natural generation retains its noise
columns. Other portal variants, custom flat heightmap semantics and
non-overworld command-generator columns remain partial.

## Commands, execute plans, functions, and scoreboards

An empty scoreboard skips live-value sampling and stat criterion name
construction. The persistent stat store still records awards and resets.
Adding a live objective records each online player's current value.
Stat objectives count subsequent deltas. Hidden objectives continue to
receive changes even when they have no display slot.

Scoreboard visibility derives from display-slot assignments. Hidden objectives
and score mutations do not broadcast updates. First tracking sends create,
ordered display assignments and the current score snapshot; later slot changes
use measured removal/reassignment ordering. Deleting a holder's final score
emits the global reset form, even for a hidden objective. Joining sessions receive
a detached visible-only snapshot ordered by display slot, creating each objective
once before its assignments and scores. Shared payload builders preserve live
update encoding; writes target only the new session. Persistence and exhaustive
multi-holder ordering remain separate.

Function execution uses a simulation-owned explicit stack with lazy line/member
continuations. Each call captures actor, executor, position, dimension and
rotation; temporary legacy session bindings restore after each action without
undoing actual player movement. Minimum pending costs bound the reachable
frontier, avoiding expansion of unreachable recursive tails or fork siblings.
Manual/tag, startup/tick, scheduled and advancement-reward calls use this path.
Player-only @s arguments use the bound executor, including neutral server-source
frames; nil or nonplayer executors cannot fall back to the original caller.
Argumentless clear uses that same bound player and reports the native
requires-player failure for nonplayer sources.
Supported execute forms compile before effects and share a root action budget
with the function queue. Modifier stages evaluate across source batches before
leaves mutate state; strict max_command_forks bounds and ordered score-store
callbacks preserve measured partial-fork behavior. Compiled leaves cover basic
function/tag calls, scoreboard player set/add/remove/get and clear. Unsupported
grammar falls back before effects to the existing dispatcher. Return/macros,
complete parser continuations and broader spatial consumers remain open;
the plan does not establish full command-framework parity.

Ordinary living-mob ticks maintain a runtime displacement sample independent of
stored velocity, including NoAI bodies. Parked bodies retain their last sample.
Teleport/data reload invalidate the next baseline while retaining the cached
vector until sampling. Spear relative-speed damage consumes this sample,
independently of stored velocity. Generated kinetic component facts provide
separate damage, knockback and dismount conditions; damage uses the raw attack
base and the promoted component multiplier. Spear knockback uses effective
resistance, preserves airborne Y and applies measured grounded motion. The
dragon loop and mounted-target controllers remain separate. Qualifying spear
contacts detach ordinary NPC boat riders, publish passenger/position changes
and start a boarding cooldown. Native full-block escape geometry and blocked
or water fallbacks are pinned for adult villager/cow riders. Source invulnerability
rejects contact; hurt cooldown rejection can still allow detachment. Other mounts,
players, partial floors, scaled geometry and attached seat-follow remain partial.

Instant health, instant damage and saturation use raw command tick durations,
with a one-tick default. Stored Health/Harm instances deliver through living
ticks, including undead inversion; storing or declining an instance adds no
extra dose. Direct scaled potion APIs remain separate. The complete built-in
instantaneous classifier is reproduced by tools/probeinstanteffects.

Execute contexts and child source frames retain rotation snapshots. At adopts
the selected entity rotation; as preserves source rotation. Numeric/relative
rotated and legacy rotated-as affect local teleport coordinates, including
nested function calls. Legacy fallback also binds a source frame. Orthogonal
yaw/pitch cases are pinned within3e-6 blocks; Go double trigonometry does not
reproduce native float/look-table precision at arbitrary angles. Existing numeric
parser, facing, anchor and other local-coordinate consumers remain partial.

Teleport destinations use the bound command-source dimension, including direct
execute chains, file functions and scheduled neutral sources. Player hops use
the existing dimension-change lifecycle and preserve rotation when the command
does not supply a replacement. Explicit source frames must not depend on legacy
temporary session-dimension swaps.

Ordinary server NPC damage honors the saved Invulnerable flag before species
dispatch. Bypass-tagged damage and an actual creative-player cause can bypass
it; kill-credit identity cannot. Damage commands expose numeric results for
accepted/rejected flag controls. Direct Manager/TNT and specialized dragon-part
paths, unrelated cooldown outcomes and kinetic physical contact remain separate.

Teleport relative angles resolve from the frozen command source, including
multi-target commands that also move their issuer. Each victim composes the
wrapped angular delta with its own history before pitch bounds apply. Ordinary
entities can retain whole-turn yaw; player arrival reduces whole turns with
sign-preserving remainder. This command-owned state is distinct from later
movement normalization and does not establish complete relative SyncPos parity.

Held books resolve supported page components against the opening player.
Literal and filtered page styles survive. Self and all-player selectors keep
team-decorated names, selection order, separators and trailing siblings.
Wildcard and fixed-holder scores become text. Command-storage text supports
typed formatting, interpreted compounds and terminal list selection with an
authored separator. The same path reader and typed formatter handle the opener's
live `@s` save data and existing chests at absolute or player-relative positions.
An `@e` source reads live typed save data in selector order. The resolver
collects matching path values, preserves the typed formatting and joins
them with the authored separator or an unstyled comma and space. A valid
empty selection yields empty text. Float tags contribute no text when the
page requests interpretation as a component.
These reads leave command storage and unopened chest loot intact. Successful
resolution advances the inventory state once before Open Book. If any
resolved page exceeds 32,767 UTF-16 units in compact JSON, the server keeps
all original pages and sets the resolved flag. The player pass refreshes
that slot after Open Book. Later uses keep the first result. With a chest
menu open, a selected hotbar book updates the matching slot and advances
that menu's state. Other menus and block sources remain open. The measured
multi-entity cases cover distance order and two mobs in one chunk with
arbitrary order.

Main-hand note-block use reaches the block interaction before item placement.
A successful tune wraps the note, keeps the held stack and advances the tuning
statistic. The common secondary-use gate still applies when sneaking with
an item. The changed note reaches chunk trackers before presentation. A
per-dimension index keeps one pending note event at each position. The
world block-event phase re-reads the current pitch and instrument, then
sends the sound followed by its Block Event. Glass suppresses playback
while retaining the tune. Manual tunes publish state changes during freeze,
and playback resumes with the next simulation step. Registered skeleton
playback uses a fixed pitch. Redstone updates the powered flag on each edge
and queues playback only on a rise. The same obstruction rule applies.
The custom instrument reads the live skull record above the note when its
queued event runs. A named sound uses a direct sound holder at the note center
before the Block Event. Blank heads stay silent. Commands and ordinary floor
placement supply the sound through the generic skull record. The item uses a
namespaced sound identifier across item commands, slot packets and saved item
NBT. Both native save directions preserve the held component and named and
blank floor skull records through cold joins.

Forceload reads the bound command-source level and origin. Execute-in scales
source X/Z by the old/new level coordinate ratio in both primitive and batch-plan
paths, retaining Y, rotation, anchor and executor without moving the physical
issuer. Forced-set responses remain distinct from actual chunk admission.

Frozen environmental/base player work uses the same due frame as living, food
and statistics; the faster command poll no longer advances it independently.
Normal simulation stepping and flushing retain their existing policy. Player powder-snow
accrual/thaw now follows the admitted player frame, with stationary exposure,
wearable immunity, metadata and freeze damage controls. Burning/melting, swept
paths and imported freeze state remain separate measurement boundaries.

Local teleport coordinates use independently synthesized periodic float32
trigonometry and a measured float32 basis before widening components. Public
numeric corpora pin every sine sample and representative basis outputs; command
wire controls pin their consumer. Execute-facing now updates the source's
rotation for numeric targets and forks entity feet/eyes orientations without
replacing its executor. Its independent public-observation numerical model is
pinned at command float-degree outputs; arbitrary extreme inputs, broader
execute planning and global physics math remain separate limits.

Firework command/native readers require an explosion shape. Rocket flight and explosion lists are optional; an explicit empty rocket is represented separately from absence. Typed slot controls pin admission and retained state, not all diagnostics or numeric codec bounds.

Fill commands deliver the actual changed count to result callbacks, zero for
runtime failure, and no numeric completion for syntax rejection. Endpoint FULL
readiness is observed without invoking generation; existing manual embeddings
retain their unrestricted-read convention.

Item `minecraft:custom_data` uses a comparable encoding of the typed NBT
compound. An explicit empty compound survives slot packets, native saves and
compact JSON records. The compound participates in stack comparison. Item
commands accept a compound or an SNBT string containing one, and item
predicates support presence, absence, exact equality and partial matching.

Mounted entity/player command save views and entitySaveMap consumers serialize
the direct vehicle's X/Z with the rider's own Y. Runtime seats and teleport
packets remain independent; unmounted executor-position markers witness live
seats. This does not establish player disk snapshot/RootVehicle remount parity
or scale/resize lifecycle parity.

Explicit ocean ruined-portal commands support flat and standard normal overworlds
and use original generator biomes for coldness, independently of live /fillbiome
edits. Flat sources carry original strata and a constant biome. Matching normal
sources use their actual terrain seed, including zero, and generator context.
Other generator/dimension variants remain unsupported; exact random spread
counts remain outside the pin.

Block chest/generic-container slot reads, writes and menu creation unpack armed
loot before accessing storage, using the owning block position and dimension.
Each double-chest storage half retains its own origin; changed-slot notifications
use the existing menu queue, and only opening-player access grants loot credit.
For a valid Java 26.2 collect click in an ordinary single chest, the simulation
uses the live slots and cursor even if the packet carries an older state. It
then advances the acting player's menu state once and sends a full snapshot.
The snapshot covers pending updates for that viewer. Other viewers receive
the changed slots through their existing queues.
Chest/barrel sulfur/nonsulfur command/menu cases have native pins. Double-chest
biome boundaries, hopper-specific latent storage, destruction and block restart
remain outside the new proof.

Kick replies carry the exact target session to omit from direct Java feedback
and operator echoes. Java, RCON and source-frame echo paths preserve feedback
to other recipients, independently of execute executor changes. A successful
kick of the supported one named target has numeric result 1 as well as success.
Player retirement, saves and deferred transport cleanup keep their existing
simulation ownership; this adds no generic closing-session suppression.
Native kick/leave feedback can appear in either measured pair order. The
focused fixtures preserve raw order and allow only those two exact pairs after
independent target EOF and observer receipts, with strict counts/payloads and
all other command comparisons ordered. Generic execute operator-echo policy
and other administrative disconnect families remain separately scoped.

## Entities, attributes, effects, mounts, and mobs

Ordinary player death uses a new-body reset distinct from restart restoration.
Raw attribute bases remain, while old modifiers and effects are discarded.
Absorption and levitation/raid origins reset with those effects; constructor
walking ability returns to its default independently of the copied movement
base. Initial health uses the sanitized copied maximum-health base. Copied
instances become dirty for projection, and both equipment scans reinitialize.
The owner receives abilities during respawn. End-return/keepEverything policy,
complete constructor-state copying and all healing consumers remain separate.

Vehicle movement validates NaN coordinates and nonfinite rotations before mount
authority or movement mutation, using the native typed disconnect. Coordinate
infinities remain on the existing clamp/speed-check path. This packet validation
does not establish complete vehicle physics or player-movement numeric parity.

Experience orbs expose live Age, Health and Value as short NBT fields and Count
as a positive integer. Summon and data reload share the measured counter codec,
including Java floating-count saturation. Orb health is separate from living
health, and loaded zero survives construction; Value updates use the orb metadata
slot. These live controls do not establish disk restart preservation, damage to
orb health or complete orb movement behavior.

Supported finite recurring effects include their final active callback before
expiration. A loaded one-tick regeneration, poison or wither instance executes
once, while a zero-duration instance remains inert. The final path requires an
actual entity tick; parked lifetime policy remains a separate limitation.

The Java player adapter validates raw numeric fields before shared movement
hooks, with omitted packet fields treated as zero for that check. Invalid raw
packets disconnect; a plugin-generated invalid destination still follows shared
correction/rejection behavior. Neutral avatar capability policy is unchanged.
Coordinate-infinity connection controls do not establish physical clamp parity.

Java player rotation proposals wrap to the signed half-turn range and clamp
wrapped pitch to[-90,90] before movement hooks. Authoritative plugin replacements
keep the shared rule's existing semantics. Server-pose controls are independent
from observer rotation encoding and tracker delivery.

Protocol angle bytes use native float32 scaling, mathematical floor and Java
integer saturation before retaining the low byte. Negative fractional angles
therefore encode correctly. This shared encoder does not supply missing tracker
updates or establish packet ordering.

Saturation potion drinking delivers one food/saturation dose regardless of
stored duration or duration scale, without adding an active effect. Its shared
food-dose helper does not change the separate active-tick eligibility rules.
Cloud admission also delivers Saturation directly, at full food strength despite
cloud half-dose scaling; nonplayer mobs retain no Saturation status. Typed
DurationOnUse adjusts finite cloud lifetime after each victim, after radius
removal, and preserves the-1 sentinel. Raw summon and field save/load are pinned;
complete cloud persistence and reapplication delay remain separate. Splash
Saturation likewise delivers one full player food dose without a stored status;
nearby nonplayer recipients retain no Saturation status. Noninstant splash
durations still scale, and arrows retain their separate stored-effect route.

Real Java player head tracking runs on admitted player ticks independently of
world freeze. Packed head-yaw changes fan out to tracked observers; unchanged
yaw stays silent even when pitch changes. Presence-only incarnations retain
their capability boundary. Body packet selection and precise tracker phase,
ground, rider and teleport behavior remain separate work.

Eyes/feet anchors propagate by value through source frames and function calls.
Numeric positioned resets feet; at preserves the anchor. Local teleport
coordinates add the current executor's modeled eye offset; relative coordinates
do not. Player eyes use cached effective scale and pose, including fixed sleeping
and dying dimensions. Entity eyes use reproducible baseline/named-baby facts
plus measured stand/slime variants. Runtime interaction dimensions, additional
dynamic poses and full nonplayer dimension lifecycle remain partial. Measured
nonplayer scale callbacks now refresh on living frames, as detailed below.

Entity-tag queries require operator level2 and resolve targets in the
requester's dimension. Missing targets produce no response; valid requests echo
their signed transaction ID and use the target's modeled NPC/player save view
without its outer type identifier. Player inventory/equipment comes from the
target, not the requester. Full subtype/default-field equivalence and dormant
entity lookup timing remain separate.

Experience-orb attraction targets half the authoritative player eye height,
including effective scale, rather than a fixed vertical offset. Standing
scales0.5,1,2 are pinned with first-tick NoGravity displacement controls.
Default-scale standing, forced crouch, crawl and water/sprinting swimming targets
also have first-tick controls with gravity enabled and disabled. Sleeping,
transitions, orb-in-fluid attraction and broader offsets remain separate.

The scheduler core distinguishes registered queues, detached resident containers
with absolute deadlines, and serialized containers with pending relative delays.
Generation-checked discard rejects stale save completions after reattachment;
already-collected callbacks retain their dispatch lifecycle. World snapshots
include detached records. Native-persistence worlds with ready controllers now
bind scheduled-container retirement to measured FULL-admission loss. A shared
FIFO serializes subset and full region writes; generation checks fence late
completion, and fixed serialized delays pause through cold time. Full-save,
disconnect and shutdown fences reconcile completion even after controller loss.
Backend/entity eviction, full ticket timing and normal-request sub-tick ordering
remain separate.

Experience-orb pickup runs on admitted player frames alongside regular item
touches, including while world age is frozen. The scan uses orb-sized boxes,
chooses one nearby orb and preserves the two-player-tick cooldown and mending
before XP. Each take publishes CollectItem(count1); exhaustion removes the source.
Default standing reach and spectator exclusion are pinned. Scaled/posed/vehicle
reach and moving-orb pickup timing after teleport remain separate.

Direct setblock container Items retain components supported by the common item
patch decoder, using the lossless component string bridge and preserving stack
identity/count. Chest and generic-container loot seeds accept typed long suffixes.
Unknown component models retain the previous fallback. Native item restoration
now shares modeled-field decoding while retaining dedicated recursive containers,
bundles, trim, books and potions. The common writer preserves positive repair
cost and modeled stored enchantment levels, keeping normal and stored maps
distinct. Map IDs and explicit bottle amplifiers retain zero versus absence;
nonzero dyed colors also persist. Base-color/dye palette values retain white
versus absence. Modeled banner layers, stew effects and pot sides preserve
order; stew duration 160 uses the native omitted-default encoding while zero
remains explicit. Dyed-color zero still lacks a presence model.
Arbitrary components, explicit empty/removal semantics and full codec/error-boundary
parity remain incomplete.

A physically placed lectern book resolves against a source without a player.
Fixed-holder scores are captured at placement. A self selector or wildcard
score resolves to empty text, with authored styles and siblings retained.
The stored pages stay fixed when a second player opens the lectern. Its first
full menu update carries state 1 and one book slot. A quick move leaves the
slot and cursor intact. Page navigation and the take button keep their usual
property and inventory updates. Placement packet ordering remains open.

For Java 26.2, a stale left click on the live crafting grid or the
cartography table's additional-input slot uses the ordinary item movement
and result calculation. Cartography sends one complete view at the next
revision. Crafting sends the result update after a grid mutation, then the
complete view at the following revision. Both views include the current
cursor and inventory.

Tadpole feeding resolves the admitted interaction hand, checks the frog-food
tag and consumes through the normal inventory revision path. An unlocked
tadpole gains ten percent of the remaining time after conversion to whole
seconds. The world step converts it at age 24000 and publishes the new frog.

Regular candles extinguish on an empty requested hand when the player can
build. The server emits the centered block sound, clears the lit property
and emits the actor-bound block-change event. Candle count and other state
properties survive, and held placeable items keep the placement path.

Spear use age advances on admitted player-use passes, including during world
freeze, beginning at 0 before increment. Remembered-contact cooldown remains on
level game time. Native controls distinguish these clocks independently and
retain exact contact outcomes. Stack changes, duplicate starts, complete use
retirement, hand metadata and wear remain separate.

Food exhaustion spends only when strictly above four; an exact four remains
until more exhaustion arrives. Deferred regeneration cost keeps its existing
order. Positive fractional saturation clamps to zero, and at most one
exhaustion quantum is spent per admitted frame.

The native firework explosion leaf always includes shape, including small_ball;
it is a required field rather than an omitted default. Common firework component
coverage and parser admission rules are described below.

Native cat hydration restores known variant and sound holders. Missing fields retain existing body values; a fresh body defines black/classic. Spawn metadata omits those defaults and later tabby changes emit the matching holder. Loaded observer lifecycle and arbitrary custom holders remain unproved.

Natural swamp-hut piece flags emit a witch/cat descriptor once. The simulation owner admits both persistent residents, including with frozen world time and natural spawning disabled. Native save first reconciles scheduled retirement, then drains already-generated residents before its snapshot; a loaded-world restart preserves the pair without duplicates. Exact entity RNG replay and generation completing concurrently with capture remain outside the proof.

Common native item persistence now writes modeled explosions and rockets, including required default shapes and explicit empty rocket compounds. Instrument removal persists as an explicit removal compound. Root and nested disk restart controls preserve these distinctions; arbitrary prototype/default equivalence remains incomplete.

Common native item persistence writes and recognizes the existing complete Ominous banner aggregate. Its canonical four components preserve the eight ordered layers. Full recognition clears duplicate generic patterns; incomplete aggregates keep their supported generic representation. Arbitrary custom metadata preservation remains incomplete.

Natural mineshaft chest carts use the same simulation-owned generated-entity
queue as hut residents. Generation retains the original random draws and emits
latent loot table/seed descriptors. Fresh nonliving carts retain their initial
first-tick save flag until the existing cart tick clears it; cargo unpacking
continues through the existing container machinery.

Measured positive entity type dimensions fill missing base bounds, preserving
existing runtime table entries. Already-declared static passenger seats use
measured coordinate precision. Boat class seats and rider VEHICLE offsets keep
their existing policies. Complete type tables do not imply full pose, scale,
zero-size or multi-passenger geometry parity.

An explicitly present black dyed color is distinct from absence. ItemStack keeps
existing nonzero representations and uses DyedColorZero for present RGB zero.
Effective presence participates in stacking, JSON, native/Jukebox persistence,
slot codecs and dye recipes, so black contributes to subsequent color mixing.

Hunger spends at most one four-point exhaustion quantum per admitted player
frame, strictly above four. Fractional saturation clamps to zero without
reducing food in the same quantum; regeneration exhaustion waits until the
next frame.

Cargo loot evaluates biome-only entry location conditions at the vehicle
position in its dimension. This keeps non-sulfur generated mineshaft loot on
the exact seeded evaluator. Missing biome context, compound predicates and
other unsupported shapes retain the approximate fallback. Chest/generic block
menus and /item read/write consumers also use their owning block origin. Native sulfur and nonsulfur generated-cart bags are now both pinned through
actual menus and Go restart, with independent cart and distant actor dimension/biome
witnesses. Direct disc selection and biome-override persistence remain separate.

Creepers accept flint-and-steel or fire charges from either hand, using the
shared dimension/reach gate, survival costs and creative exemptions. Ignition
and swell direction have separate metadata accessors; unchanged default flags
are omitted. This verifies ignition input and visibility, not complete fuse,
explosion, charged-creeper or arbitrary item-component behavior.

Creeper Fuse uses a typed short: absence/wrong types default to 30, while zero
and negative limits expire on the first simulation tick. Numeric coercion
preserves short wrapping. A live limit change or repeated ignition preserves
elapsed countdown; NoAI does not pause an ignited fuse. Full creeper restart and
explosion damage/geometry remain separate.

Tracked-entity relative positions use 4096 units per block, rounded to the nearest
integer with signed half ties toward positive infinity. The fractional-part
comparison preserves doubles immediately below a half step. Physical positions
remain independent from encoded endpoints; other codecs and frozen spawn-resend
timing are separate. Public API facts are reproduced in tools/probeentityposition.

Creeper ExplosionRadius defaults to 3 for absence/wrong types and uses signed-byte
coercion. Zero and negative values retain their signed explosion packet radius
while leaving observed blocks, health, motion and end crystals intact. Charged
creepers multiply the signed value. Canonical live radius edits consume the raw
field instead of allowing ExtraNBT to override it. Positive-radius sampling and
damage algorithms are unchanged; complete explosion/restart parity remains open.

Live creeper Fuse edits expose their canonical signed-short value, including
native defaults and numeric wrapping. Unknown-field carry-through preserves
unrelated tags without overriding the modeled fuse or resetting elapsed time.

Living attachment scale follows consumed dimensions independently of raw
attribute values. Passenger vectors and vertical rider points retain double
coordinate arithmetic after widening the float scale; player seats use the
existing player-frame scale cache. Chicken/player, horse/player and nested
chicken/adult-zombie/player controls pin default, half and double scale. Live
seats remain separate from direct-vehicle X/Z in serialized Pos. Other class,
baby, pose and seat policies, nonzero yaw and frozen-vehicle ticking remain
partial. The ordinary boat saved/live-position regression remains pinned.

Creeper explosion clouds snapshot active effect contents at the exploding
entity's pre-living-effect phase and use the existing immutable potion-content
cloud dose path with scale 0.25. Absolute source expiries are not carried into
recipient duration calculations: both early and delayed recipients receive the
same copied dose, including infinite duration. Cloud radius, wait, lifetime and
owner ID use their existing paths. The pin covers finite speed and infinite
speed, not complete owner damage attribution, hidden-effect chains or effects
expiring exactly on the exploding tick.

For NPC speed and slowness, live effect transitions install the canonical
movement-speed modifiers on the entity attribute instance; promotion, clear
and expiry update that instance. Attribute queries, consumers that resolve
that attribute, saved permanent modifiers and attribute packets use this shared
state. Raw hydration retains the supplied attribute records and does not
synthesize an effect modifier. The independently measured raw summon retains
an active effect without its modifier through an admitted body interval.
Native movement trajectories, all NPC movement controllers, cold effect
restoration and other effect attribute families remain separately scoped.

Zombie melee chase resolves the entity's current movement-speed attribute,
including base overrides and modifiers. A frozen same-zombie comparison pins
positive motion and a faster Speed II window toward a stationary survival
player. It does not certify other goals, controllers or whole trajectories.

## Physics, collisions, hazards, and automation

Dropped items retain the item tick's collision-bypass decision for later piston
movement in that tick. Source-base retraction uses this retained decision, not
a new overlap test after closest-space escape. Stationary-warm NoGravity item
controls cover contact, backoff and cleanup in all six directions. Scalar
collision planes include the measured 1e-7 tolerance; coordinate updates depend
on resolved movement and the amount removed by collision, preserving tiny free
movement. Restitution samples the legacy support point 0.2f below the feet and
uses float32 nonliving damping, so retained gaps still bounce on slime. Full voxel
geometry, support X/Z caching, step-up and broader entity effects remain partial.

Slime walk damping reads vertical velocity after restitution for both its
threshold and factor. A large requested fall may bounce below the damping
threshold, and a suppressed bounce supplies zero. Collision, support selection
and existing vibration paths remain unchanged; orb tail behavior is separate.

Experience-orb movement retains shared collision, restitution and vibration
effects, then applies promoted float drag/friction and its separate floor
response. That response compares incoming vertical velocity with effective
gravity, including NoGravity. Ordinary air and stone/slime contacts are pinned;
embedded full-stone escape also advances through this tail after selecting its
impulse, while skipping ordinary gravity/fluid/follow updates. First-tick escape
bounds and damping are pinned. Escape candidates now use the existing live-world
full-collision-cube predicate, including measured partial shapes. The initial overlap gate now uses positioned collision boxes with the existing
1e-7 inset, preserving clear fence corners and slab gaps. Measured face-contact
and near-boundary controls pin this distinction. Embedded fluids, arbitrary
clipping and subsequent trajectories remain separate.

Each 776 position sync records the resolved destination and connection
frame. After packet validation and terrain admission, pending movement
can update the look while leaving the travel and collision state untouched.
Vehicle movement checks the pending sync before driver authority. Movement
after more than 20 frames resends the absolute destination with the current
look and a fresh ID. Only a matching confirmation admits further travel.

The same playback gate selects vibrations for Allays within 16 blocks.
Manual tuning records the player's UUID in the selected event. A redstone
rise has no player source. The listener shares the Sculk candidate selection,
travel and NBT codec. The simulation advances it on admitted ticks and stores
the note's dimension and position with its 600-tick memory counter. Item
delivery reads that memory from the Allay. The common entity save map
publishes the listener and memory fields for Tag Query and native saves.
Pickup requires a held sample of the dropped item type. The server sends
Take Item Entity before removing the collected drop. The Allay keeps its
sample in its main-hand equipment while delivering items from its separate
inventory. Native saves and live tag queries use the same equipment map
and record the giver as `Brain.memories.minecraft:liked_player`.
Cold pairing restores the sample before the entity sends equipment, so
the original player can take it back with an empty hand after a handoff
between the Go and Java servers.
For a delivery within reach, the Allay creates a distinct item below its
eyes with velocity directed upward and toward the destination. The
spawn packet carries that launch motion and regular item physics
advances the arc. West and south note fixtures check the collected
item's replacement and passage through the note's neighborhood.
An Allay carrying a delivery outside throwing range steers toward its
remembered note in the ordinary mob movement pass. The approach uses
the same target as the throw and uses the world collision sweep to
advance the Allay through resident terrain.

Candle cakes check the local hit height and requested hand before eating.
An upper empty-hand hit extinguishes a lit candle. A hungry main-hand bite
adds two food and 0.4 saturation, advances the slice stat, and leaves ordinary
cake with one bite taken. The dropped candle pairs before the changed cake
reaches trackers. Eating uses the same food clamp and vitals queue as held food.
Ordinary cake shares that bite path. Each successful main-hand bite advances
the existing count, or removes the cake without an item drop on the last bite.
An untouched cake gives the clicked hand's candle priority over eating. The
attachment consumes a candle in Survival and plays its sound before publishing
the unlit candle cake. A partly eaten cake uses the ordinary bite path.
Boat placement uses the same registered cake shapes as player collision.
Each bite moves the west face eastward and leaves the east face fixed.

Burning survival players melt contacted powder snow, including measured two/four
cell boundary overlaps, wherever normal world interaction permits destruction.
Contact extinguishes independently of mob_griefing and preserves existing freeze
and thaw behavior. Protection can deny melting while contact still extinguishes.
Inactive player fire now settles to -20 after contact without changing the
positive-to-zero clear operation or erasing increasing warmup counters.
Other modes and swept/mixed-block paths remain separate; stationary survival
fire and soul-fire warmup is now pinned below.

Nonplayer scale remains pending until its actual living frame. The callback
consumes float scale, preserves existing type, baby and armor-stand base policies,
and adjusts grown physical boxes with a free-center search before the ordinary
entity tracker flush. Scale affects physical dimensions independently of mounted
saved-Pos conventions. Mounted attachment scaling, other dimension transitions,
context-sensitive collision shapes and world-border refinements remain partial.

Stationary survival fire and soul-fire contact warms an inactive counter toward
ignition, clears freezing and deals contact damage before the player is burning.
Short contact settles dry without a lasting burn. Already-burning contact adds
one or two ticks before the frame decrement, without shortening a longer burn.
The aggregated effect runs once per inside pass; movement ingress and mixed
hazards are separate from the stationary frame measurements.

Generic living raw summons and recursive living passengers load modern
attributes and permanent modifiers into runtime instances. Health reads the
loaded maximum before measured class overrides; a materialized max-health base
reaches its living consumer on an admitted frame without healing an injured body.
Effective scale remains distinct from the first-frame collision-box refresh.
Horse, pig and wolf cases are pinned. Other class-specific raw readers remain
separate. Wolf loading reads Health against loaded attributes before an unowned
class reset changes the maximum to 8. Frozen Health can temporarily exceed that
maximum; an admitted frame or actual positive damage setter caps it. Valid owned
wolves retain their loaded maximum without healing. Removing a valid Owner
clears its saved reference. Active taming side effects remain separate.

Fixed-position powder freezing adds one contact step plus newly intersected
vertical powder rows. Cached bounds and existing collision clipping distinguish
support, fractional placement, small gaps, zero gravity and levitation. The
reconstruction models the measured standing survival envelope while the reported
position is restored; full movement physics, retained vertical motion, impulses,
flight, swept client paths and immediate packet transients remain separate.

Frozen player owner frames consume living collision-scale caches in admitted
reciprocal riding graphs before the existing per-session seating pass. The
callback runs once globally and preserves riding NPC anchors; a meaningful root
resize can send its measured dirty movement without advancing tracker cadence.
The same graph admission advances ageable NPC growth and breeding cooldown once
per frozen owner frame; frozen world steps independently select the current
graph before the world body pass and skip its age phase. The same graph also
advances positive portal cooldown once per owner frame, with frozen world steps
skipping its cooldown phase. For a living nonriding root already on cooldown,
static nether-portal contact rearms it according to its first passenger.
Zero-cooldown portal entry and swept contact remain separate. Fire, other body
counters, AI, effects and the generic NPC seat-weld pass remain outside this
callback. Normal world frames retain their existing pipeline. Complete
frozen mounted ticking, tracker periodicity and dynamic camel NPC seat geometry
remain outside this measured callback scope.
