# Runtime foundations and evidence boundaries

mc-go targets Minecraft Java 26.2 (protocol 776) behavioral parity. The
current foundations cover ownership, lifecycle, canonical identities, detached
chunk encoding, measured Java 26.1/775 plus 26.2/776 wire adaptation, and neutral
avatar admission with player presence/movement replication, and finite canonical
block views with privileged typed editing. Full parity, parallel regional
simulation and complete neutral world/gameplay replication remain unfinished.
The [parity matrix](GOAL.md) records implemented behavior; tests and
benchmarks establish only the paths they exercise.

## Runtime and ownership

`Server.Start` initializes one runtime, including the game loop, periodic
time synchronization, RCON and Query. Repeated starts share that runtime.
The property loader forms the game, RCON and Query listen addresses from
one configured host. IPv6 socket addresses use brackets around the literal.
Query Basic and Full replies retain the configured IPv6 spelling.
RCON splits command replies into fragments of up to 4,096 UTF-16 units.
Each fragment has its own UTF-8 payload and byte length. When a surrogate
pair crosses the boundary, each fragment encodes its half as `?`.
Authenticated RCON `/execute`, `/experience`, `/xp`, `/gamemode`, `/effect`,
`/setworldspawn`, `/spawnpoint`, and `/summon` use a level-four source at the
effective spawn coordinates in the overworld. The two spawn commands resolve
positions, relative angles and the saved dimension from the active source.
Explicit positions must be within the spawnable coordinate range. The commands
floor positions after adding any decimal offsets to the command source. They
wrap yaw and clamp pitch after resolving relative angles. Spawn commands and
`/rotate` use decimal yaw and pitch literals.
Dedicated text feedback includes both angles and the dimension. World-spawn
success returns one. Personal-spawn success returns the number of targets and
stores the same forced respawn point on each. Omitting the target requires a
player executor. `/spawnpoint` resolves names case-insensitively and accepts
entity selectors whose filters constrain the selection to players.
The initial source has no executing entity. `execute as` supplies the selected
executor and retains the console's permissions.
Framed RCON commands send operator feedback from each command source.
`execute at` retains the sender and `execute as` credits the selected entity.
Operator delivery observes `broadcast-rcon-to-ops` and `send_command_feedback`.
`/gamemode` returns one reply per changed player in selector order.
`/clone` resolves all three positions from the active source. Direct RCON uses
the effective world spawn as its origin. Source and destination dimensions
govern block access, and the command returns the number of blocks placed.
`execute if biome` and `execute unless biome` resolve biome IDs and tags
against the same registry and tag members sent during Configuration. The
predicate reads the source dimension at the requested loaded position.
Block-position conditions and `execute store ... block` use the exact source
position and floor it after applying fractional relative offsets.
`/data block` targets and `/data modify ... from block` sources use the same
position parser. The accessor checks column availability and dimension bounds
before reading the block entity.
`/data get` uses the same result rules for block entities, entities and
command storage. Numeric paths return the floored value within signed
32-bit bounds after applying any scale. A scaled reply includes the factor
and result. Unscaled collection and string paths return their size and UTF-16
length respectively, and a query without a path returns one.
Read paths accept compound filters, list wildcards and negative indices.
A query requires exactly one final value. If a step leaves the selection
empty, the error reports the path through that step.
`/data merge` writes the target only when the recursive NBT merge changes
its data. A change returns one. An unchanged merge reports the native error
and returns zero to `execute store`.
Single-target `/data modify` writes also report zero for equal values and
one for a successful set, merge or list insertion. Comparisons preserve
NBT tag types and list order.
Modify merge requires compounds. It reports a noncompound source before
resolving the target path. The error renders the offending tag in compact SNBT.
String sources accept optional UTF-16 offsets, including negative offsets from
the end. NBT preserves an isolated surrogate from a split, and RCON sends '?'.
String query results count UTF-16 units, including isolated units.
Modify sources can select several NBT values in path order. Set uses the
last value, insertions use the compatible values in order, and merge combines
the source compounds before applying the result to the target. String sources
convert and slice every selected value before editing the target.
Mixed lists expose their logical values in paths and retain the compound
wrappers needed to serialize those values in NBT.
Modify creates missing named parents before resolving the final target.
Existing command storage exposes those parents even when a later indexed
step fails. Block and entity edits apply their save snapshots only on
success.
Write paths can filter the root or a named compound. An unmatched parent
reports its path prefix. A missing filtered key can be initialized from the
pattern during path creation. A terminal set requires an existing match.
List filters and wildcards can select several write targets. The command
prepares the path, visits targets in order and counts changed targets or
elements. An error can leave earlier edits visible in live command storage.
Block and entity edits apply their saved snapshot after successful completion.
`/data remove` applies filters and wildcards across the matching nodes.
It returns the number of values removed and preserves the type of a
shortened array.
List insertions accept negative offsets and report the resolved out-of-range
index. Typed arrays accept numeric values with the native floor and
narrowing rules, and byte-array queries render signed values.
Indexed writes use the same numeric conversion and resolve negative indices
at each list in the path. The no-change check compares the input tag before
array coercion.
A terminal wildcard set replaces all elements and counts the input tags that
differ from the existing elements. Empty sequences attempt one insertion.
The same wildcard is available for typed `execute store` writes.
`execute if items` sums matching stack sizes across selected slots and
entities. Terminal conditions report the count and expose the result to
`execute store`.
`execute if data` counts the values selected by an NBT path, including list
wildcards and negative indices. Wildcards also traverse typed arrays.
Compound filters select the root, a named compound or matching list entries
before the rest of the read-only path is evaluated.
Unavailable block positions and missing block entities or entities stop an
execute data condition. Terminal target errors report a zero result, and
chained target errors leave later commands and their stored results untouched.
`/locate biome` uses that same registry and tag membership for searches from
the effective command source. Tag results include the biome found.
`/fillbiome` resolves its destination in the world biome registry and its
optional replacement filter against registry entries or merged tags. It
resolves both endpoints from the active command source before selecting quart
cells. The filter reads each cell's current biome, including prior edits. The
command returns the number of cells it writes.
`/loot` resolves container and harvest positions from the active command source.
Spawned loot uses precise positions with centered absolute integer X and Z
coordinates and the usual pickup delay. Explicit hand arguments require an
executing entity.
`Attach` connects a protocol frontend to it; closing one listener detaches
that listener while the runtime and other listeners continue. `Stop` owns
terminal shutdown. A stopped server cannot restart its retired world
workers. Configure server fields before starting it.
The dedicated empty-server timeout counts server tick periods with an empty
admitted roster. Pending Login and initial Configuration sessions leave that
count running. The threshold saves under simulation ownership and skips world
ticks. The paced loop keeps its grid while paused, and connection handling and
administrative commands remain available. A player admission lets the next
tick resume the simulation. The CLI skips its periodic saves during the pause.
With `/save-off`, the pause uses the native write queue for `level.dat` and
server-wide SavedData. The dedicated timer uses the same save scope and
captures currently admitted players. `/save-all flush` captures dirty chunks
and dimension state.
Tick commands on a running server queue steps for the paced loop. The reply
is sent on command admission. The loop consumes one step per simulated frame,
and `tick step stop` clears the outstanding count. The count also waits during
an empty pause until Play admission. Programmatic `StepTicks` runs synchronously.
`tick step` and `tick sprint` accept decimal durations in ticks (`t` or no
suffix), seconds (`s`) and game days (`d`). The duration is rounded to whole
ticks and must amount to at least one tick.

One simulation executor serializes gameplay actions. Java play handlers,
player initialization and teardown, console and RCON commands, frontend actions,
persistence snapshots and ticks use that ownership boundary. Public compact
JSON `SaveWorld` captures overrides under ownership, then sorts, serializes and
writes the detached snapshot outside it while the caller waits. Public
`SaveServerData` likewise captures player/block-entity JSON before writing
outside ownership. Public native `WorldDir` saves likewise detach world, entity
and player state before writing. Capture still pauses gameplay; `/save-all` and
owned disconnect saves also wait for writes under ownership.
On Unix the dedicated CLI takes a nonblocking `fcntl` lock on the native
world's `session.lock` before loading or recovering the world. That lock
conflicts with the vanilla JVM's file-channel lock. The CLI holds it through
the final save and shutdown, and closing the file releases ownership.
Native world metadata saves preserve the preceding `level.dat` byte for byte
as `level.dat_old`. The save publishes the replacement primary after it
publishes the backup, so the primary stays available during rotation.
Startup promotes a readable backup when the primary is missing or fails to
decode. Damaged primary bytes are retained under `level.dat_corrupted_*`.
A dedicated startup of a current-version save requires readable generator
metadata with a recognized Overworld generator type and a layer list for a
flat generator. Flat layers specify registered blocks and nonnegative heights
whose sum fits the native height limit of 4064. An empty layer list is valid.
The check follows `level.dat` recovery and precedes opening the server listeners.
Before loading chunks, startup applies the existing world's saved generator,
flat layers and biome, seed, and structure-generation setting. A valid saved
generator record defaults an omitted `generate_structures` field to true.
Dedicated flat worlds resolve saved biome names against built-in biomes and
declarations in enabled folder and ZIP packs. Missing or unknown names use
`minecraft:plains`. A world with datapack biomes builds its own protocol 776
biome registry in resource-path order. Configuration sends custom payloads
even with the core pack selected. Biome tags and chunk palettes use the IDs
from that same registry. Datapack biome tags merge in pack order and resolve
against the bundled tag definitions, including nested built-in references.
Dedicated startup refuses a tag with an unbound required biome entry after
pack merging. It reports the IDs and exits before opening listeners or saving
the world. An optional entry can be absent, and replacement can remove an
earlier requirement.
Native saves carry the bonus-chest flag, which defaults to false.
Native flat-world saves carry through the feature and lake flags and the
structure override in its saved NBT form, including a missing override.
Native saves include columns changed only by biome edits. They overlay the
edited quart cells on detached section palettes. The biome registry resolves
the names in each full chunk palette at load, with missing names falling back
to `minecraft:plains`. Flat-world loads restore nondefault cells as overrides.
Full native saves store `/forceload` entries in each dimension's
`chunk_tickets.dat`. Startup restores the saved entries before entity and
block-tick activation. An unreadable ticket file leaves that dimension's
forced set empty and other dimensions still load their own files.
Force-load edits validate both endpoints before checking the chunk limit.
An edit that changes a single ticket names that ticket's chunk. Edit and
query results report their chunk counts, with zero for remove-all. A query
with coordinates uses the requested chunk even beyond the edit bounds.
Forced terrain preparation supplies one cold column per wall pass. Each ticket
covers a two-chunk FULL border for block reads. The entity-loaded predicate
applies to the center column. During inactivity pause, terrain preparation
continues and the previously entity-ready forced centers retain that status.
New forced centers become entity-ready when simulation resumes. Both live
additions and restored tickets feed the preparation queue.
Removing a force ticket releases its entity-ready center and queues FULL
retirement for its materialized columns. The columns stay readable during
freeze and through the final tick of a frozen step. A running or nonfinal
stepped tick retires the temporary coverage. Inactivity pause releases it
immediately. Overlapping live tickets continue to supply their own coverage.
Network RCON `setblock` and `fill` use FULL admission for their target positions.
Both fill endpoints are checked before the command reads or edits terrain.
RCON `summon` uses the console's world-spawn position and dimension. Nested
commands resolve their own position, rotation and anchor. Summoning checks
the entity spawn bounds and returns one on success or zero on a runtime failure.
`fill` applies the current `max_block_modifications` game rule to the full
block volume before testing replacement filters.
Direct in-process block edits retain the embedded command path.
A valid fill can make interior columns readable even when its filter matches
no blocks. The read coverage survives freeze and inactivity pause and expires
on a running or nonfinal stepped tick. Entity and block tick eligibility
continues to come from simulation tickets.
`execute if blocks` and `execute unless blocks` require FULL coverage at
their three explicit positions. Comparison reads can make interior columns
temporarily readable under the same retirement rules. A matching volume
reports the number of compared cells, including zero when masked air fills
the source. Comparisons use block state and block-entity data.
`clone` and `fillbiome` check FULL coverage across their affected columns
before editing. `fillbiome` applies the modification limit to the inclusive
block volume after rounding its corners to biome cell coordinates.
Clone destinations that extend above the dimension's build height place and
count only the blocks that fit. Move clears all selected source blocks,
including ones that could not be placed. Scheduled block ticks are copied from
the full source box, including entries that translate above build height.
Masked clones skip air, cave air and void air. Fills in keep mode can place
blocks in each of those air states.
Point reads report ordinary air when a section contains only air states.
Section palettes retain cave air and void air for chunk encoding and native
saves. Reads of those variants cache section occupancy and discard that
result after a block mutation or a native load.
Native startup resolves the saved folder datapack selection once. It keeps
the enabled order, appends newly discovered folders, and excludes disabled
folders from resource loading. Saves write the resolved enabled and disabled
lists back to `level.dat`.
`/datapack list` uses the startup order for enabled folder packs and
discovers available folders when the command runs.
Native player saves use the same replacement order. A save retains the
previous `players/data/<uuid>.dat` as `<uuid>.dat_old`.
Boot caches readable native player primaries. An uncached Java login reads
that profile's primary and then its backup as needed, before resolving the
Play destination. The recovery record is scoped to the joining connection.
The read preserves both input files and archives damaged primary bytes.
Statistics and advancements load from their companion files even when the
player body starts with default state. Statistics loading validates the
whole JSON document before importing counters. A valid document can retain
recognized counters alongside unregistered types or unreadable entries.
Native advancement loading validates the entire document before restoring
any progress. At login it keeps earned criteria from the server's active
definitions and derives completion from their requirements.
The dedicated admin loader initializes missing lists as JSON empty arrays and
rewrites legacy `null` lists to that form. Pardoning the final IP ban writes
the same empty array.
Both ban files record the command issuer. Direct console and remote commands
use `Server` and `Rcon` respectively. `execute as` records the new executor,
and `execute at` retains the issuer of the spatial redirect.
The dedicated CLI reads stdin on its own goroutine. Each line enters the
simulation owner as a level-four `Server` command source. Relative console
coordinates use the lower corner of the effective default spawn block in
its resolved dimension, with zero source rotation. The CLI writes the
returned replies before the console stop request. Console, RCON, in-game stop
commands and SIGINT/SIGTERM share the dedicated CLI's one-shot save. Remote
and in-game commands request shutdown outside simulation ownership after
queuing feedback. The main goroutine joins runtime shutdown before exiting.
Internal helpers whose names end in
`Owned` require ownership and must not recursively acquire it. Sprints
yield between complete ticks so commands can interleave. Deferred plugin
enforcement uses a bounded queue of 256 actions, drained after an action;
acceptance is distinct from completion. Socket readers and writers remain
separate from simulation ownership. Initial Java joins now wait outside the
owner while a bounded runtime scheduler prepares their destination caches in
separate owner actions. Each turn completes one cold facts column or one whole
light initialization/flood, or checks at most 64 already warm entries. In the
built-in Normal Overworld with structures and worldgen overlays disabled,
the worker path can prepare one raw terrain footprint for cold column facts
or for the first uncached neighbor of a cold lighting operation. Each batch
has a private biome cache. The owner revalidates the job, its plan position
and current cache entries before accepting the raw terrain. The provider
handles decoration and publication, and lighting completes in one owner
turn. Native saves see the column after publication. Sessions remain in
Configuration until preparation completes.
The existing atomic Join,
opening chunk batch, attributes, entities and admission transaction then runs.
Join readiness tests distinguish this preparation and the complete streamed
window from receiving Play Login. Admission applies `force-gamemode` after
restoring the player, including on return from Configuration. Join Game,
initial abilities and the owner's tab row use the resolved current mode.
Both protocol 776 Join paths carry the separately restored previous mode or
`-1` when unset. The native player file omits `previousPlayerGameType` when
unset and stores a recorded mode as TAG_Int. Older Go saves with TAG_Int `-1`
load as unset and are normalized on save. Switching to Spectator enables
flight. A forced Creative admission keeps the restored flight state.
With forcing enabled,
`/defaultgamemode` also applies the new default to admitted players on the
simulation owner and returns the number whose current mode changed. The
changed player gets abilities, a Player Info update, the mode event and
refreshed abilities. Other players receive the changed roster row.
Live movement and teleport windows share that scheduler, preserving gameplay
transactions while preparing their destination in separate owned units before
final stream publication.
Chunk packet encoding can run on bounded workers after owner-side capture
of detached block states, block-entity NBT, light bytes and dimension scalars.
Encoder functions receive no live gameplay objects; completion updates
synchronized transport accounting.

Terrain prefetch workers can read the same cached structure start from
neighboring columns. Each start computes and publishes its bounds once, so
the workers can share the immutable result while generating separate columns.
Prefetch returns after its cache scan when every requested column is either
resident or pruned, before allocating the worker queue.
The built-in normal Overworld without structures or a worldgen overlay
prefetches the 5×5 union of its decoration inputs. Each of the nine
decoration centers reads a 3×3 area.
Each noise chunk reuses its sampling context for synchronous density
evaluation. Concurrent columns use separate chunks and contexts.
Block-state ownership uses an immutable 64,732-byte index built from the
generated ranges. State IDs address their owner directly, and invalid IDs
are rejected before indexing. Property and palette lookups use the same index.
Column analysis shares an immutable table indexed by canonical block state.
Each byte records random-tick eligibility, the section opacity flag and
sky obstruction separately. On three pre-generated Overworld columns, this
reduced median analysis time from 0.851 to 0.413 ms at one core and from
0.787 to 0.394 ms at four cores.
The random-tick pass uses the player's floored block coordinates to
select a center chunk, including just below a negative boundary. Each
distinct center in a dimension adds its simulation square once. A count
on each column keeps overlapping squares active until the last center
leaves. Changing the simulation distance rebuilds the union. A dimension
without play sessions releases its maps on the next pass, as does a server
with random tick speed zero. This tracks eligibility only. Precipitation,
block sampling, rule execution and the per-pass cold scan budget run at
their original point in the tick.

Random-tick and opacity flags share one ordered row per dimension and chunk
column. Each group of 64 sections uses three 64-bit masks for known,
tickable and opaque sections. A trailing-zero count skips to the next
section needing work. The active tick area keeps a reference to each
complete row until the last overlapping center leaves the column. The
first search shares the column lookup lock.
The tick pass releases the lock before scanning a cold section or applying
a rule. Block edits invalidate all three bits in place, so later
sections see writes from earlier rules in the same pass. Cold scans retain
their per-pass budget.
Crop light checks use the same row to skip runs of known clear sections.
They classify cold sections on demand and read live blocks in opaque sections.
Turf growth reads the source's cover once and each dirt target's cover once
per roll. Each new roll reads the current target so it sees earlier writes.
Budding amethyst can sprout into an actual source-water block. An existing
bud advances only when its facing matches the growth direction, and each
upgrade keeps the bud's waterlogging. A block holding water supplies fluid to
its neighbors while retaining its own block identity for growth checks.
The shared random stream reserves each draw with an atomic increment and
mixes the reserved value locally. Serial draws still replay from the seed,
and concurrent callers each reserve a distinct value in the stream.

Java wall-gameplay ticks require both Play phase and committed active admission.
Configuring, unadmitted and retired sessions do not accrue attack charge or
advance digging, hunger, combat, eating or portal state. Transport keepalive
and connection lifetime work retain their separate wall-clock behavior.
Terrain readiness opens on an empty Player Loaded report or after 60
admitted player frames, including frames while world time is frozen.
Air use, block use, digging and ordinary player movement share this check.
The movement route validates numeric fields before checking readiness.
Protocol 776 rejects trailing data on Player Loaded with a typed Play
disconnect before changing the loaded flag. Client Tick End uses the same
empty-body check before applying its movement-frame update.
A death-respawn replacement begins a fresh terrain-load grace. Its own
loaded report and admitted frames control readiness for the replacement body.
Idle policy uses the same admitted Play pass and an independent monotonic
activity clock. Accepted position changes, changed hotbar selections,
successful unsigned commands and ordinary emitted chat refresh the clock.
The simulation owner retires expired players through the typed disconnect
path. Both idle and whitelist commands serialize their properties writes
through the server's shared configuration lock.

The block world partitions overrides and height caches among shards. Point
reads and writes access the local map under its shard lock. A completed write
is visible before the caller runs its change hook. Bulk, height and snapshot
requests still use shard workers. Stop drains accepted worker requests and
in-flight point reads. Air-only sections expose ordinary air to point reads
and suppress air-on-air command placements. Their raw palettes retain stored
cave-air and void-air states. The occupancy cache is refreshed on air/non-air
transitions, override removal and native loads. Fill walks X first, then Y
and Z, so removing the last non-air block can suppress later placements in
the same section. The simulation owner handles mutable entities, sessions
and shared gameplay state. Internal snapshots containing entity pointers are
owner-only views. Legacy world
and entity accessors for in-tree tests and embeddings require the same
ownership rules. Public extension APIs keep entity pointers private.

Shared effective-attribute evaluation applies additive modifiers first, uses
that sum as the common base for every base multiplier, then applies total
multipliers. Combat and noncombat query controls pin the operation passes.
Player equipment detection materializes generated main-hand and slot-qualified
armor modifiers in the canonical attribute map. Per-slot snapshots preserve
explicit removals until that slot changes; a new life reapplies retained gear.
Initialized attack, armor and toughness consumers use that map. Equipment
and tracker flushes send raw dirty attributes to the current player owner
and tracked observers through the shared serializer.
Equipment modifiers are nonpermanent, including zero toughness rows. Initialized
player knockback also evaluates canonical resistance with generated bounds;
only detached/uninitialized sessions retain inventory synthesis. The melee
push is sent through a player victim's own connection only, gated on its
hurtMarked flag, so trackers observe no attack push; a mob victim keeps the
push in its record and the tracker's motion branch plus hurt tail publish the
native pair. Arbitrary
item attribute components and general nested-component identity remain partial.
Player health consumers narrow the effective ranged maximum to float32 and
share bounded float healing. Late living-frame refresh clamps excess health;
presence-only avatars remain outside survival simulation.
Infinite periodic effects use signed living entity age, with separate runtime
receipts preventing repeated callbacks while that age is stationary. Finite
remaining-duration alignment is unchanged. Ordinary respawn creates a fresh
player body clock; live dimension transfer preserves it.
Within-pass floating-point ordering and each gameplay consumer's integration
remain separate coverage; this does not make every attribute consumer complete.

Player current collision scale is simulation-owned state on the canonical player
record. Late player-frame work refreshes it after touch processing; actual pose
changes also refresh dimensions. New physical IDs and respawn start with constructor
scale1, while an existing record's dimension transfer preserves current bounds.
Hypothetical pose fitting uses live effective attributes. Bed/wake, effect-triggered
refresh and all cold lifecycle combinations remain separate coverage. Batched wire
outcomes do not directly establish action timing within command counter windows.

NoGravity metadata is a shared native base field: pairing packs non-default true
without consuming its pending dirty value, and tracker updates emit explicit false
resets. Static families use the existing vehicle pass as a fallback; capability-only
presence records are excluded. Nonliving base-only updates do not acquire living
health fields. Initial join skips entities already paired through chunk delivery.
These metadata changes do not complete gravity/travel or generic movement.

Retracting piston source-base movement has measured routes for default-size
NoGravity armor stands and ordinary stands/cows. Physical carried-head geometry
differs from the live world-collision shape. Ordinary east-facing floor controls
retain the source base's internal occupied-cell planes during directional block
clipping and reverse ejection. NoGravity/NoAI cows also have six-axis
normal-collision pins. General entity move policies, vertical gravity/travel,
step-up, cumulative piston limits and scaled variants remain separate.

Embedded regular items apply fluid/gravity acceleration before closest-space
escape velocity, then move without collision and apply float air drag/friction.
Restitution uses zero effective gravity for NoGravity entities, including the
remaining fraction across a retained contact gap; item controls pin this path.
The same float arithmetic applies to ordinary items. Five full-block single-exit
chambers with and without gravity pin direction, bounds and motion/displacement
relations. Item neighbor selection now checks occupied collision volume in the
live world, including partial blocks and measured piston/shulker contexts. A
32366-state empty-context census pins the independent full-cube predicate;
thirteen tie/near-tie controls retain existing direction priority. Orb eligibility
keeps its material policy. Random sequence, exhaustive no-exit/embedded-fluid
combinations, initially grounded cases and XP-orb movement remain incomplete.

Opening shulker lids push supported native dropped items, armor stands and cows.
Six-axis NoGravity apparatus and wall controls distinguish stand noPhysics
bypass from cow block clipping; Marker and capability-only records are excluded.
Gravity/travel, scaled variants, existing velocity, hard entity collisions, other
move policies and actual player displacement remain separate measurements.

Vehicle cargo menus bind to the live entity inventory rather than a synthetic
block position. Native saves and data reloads share that inventory; reloads
preserve its identity and queue updates for current viewers. Validity follows
the current entity bounds, dimension and player reach. Chest boats offer one
passenger seat before ordinary inventory access. The kill-command removal path
spills current cargo before removing the entity, independently of entity_drops.
Item commands use the same cargo slots, capacity bounds and lazy loot path,
including existing hotbar/inventory slot aliases and shared-viewer updates.
Creative attack removal and survival destruction also spill cargo; entity_drops
gates only the survival vehicle item. Other damage causes and complete vehicle
runtime behavior remain separate work.

## Gameplay resources and callbacks

Startup advancement definitions belong to each Server. The built-in generated
metadata remains immutable; folder-pack overrides feed that server's
command lookup, modeled trigger evaluators, visibility tree and wire definitions.
Resource identity is separate from tree attachment: a valid definition with a
missing or cyclic parent can still be granted and rewarded without becoming a
visible tree node. Completion is recorded before reward callbacks, then rewards
run XP, loot, recipes and function before the completion announcement. Functions
use the rewarded player's source at permission level two. This covers startup
folder packs and modeled triggers. Displayed definitions use a runtime codec and
independent tidy-tree layout. Overrides reflow both affected tabs, including
displayless replacements; built-in wire data retains its captured icon/component
bytes while coordinates are rewritten. Complete component schemas, pack selection,
ZIP/reload and custom loot overlays are still separate work.

Scheduled file functions use a simulation-owned world-age queue independent
of block/fluid deadlines. Name plus deadline defines event identity; an event
is removed before callback dispatch so clear/replace/self-rescheduling are safe.
Execution resolves the startup registry with permission two, an Overworld
server source at the spawn block and no entity executor. Summon can resolve
that command frame directly. Native saves capture detached scheduled-event
containers under simulation ownership; background writers never read the live
queue. Startup restores event keys separately from callback targets/types and
resolves current functions or function tags on dispatch. Startup tags use
required-first dependency resolution, optional acyclic ordering and first-member
deduplication. Load/tick entry points run before world-age advancement; frozen
player ticks do not invoke them. Nonempty no-return function calls do not
complete execute-store consumers; empty tags report failure and numeric zero.
Full function syntax compilation, complex optional-cycle ordering, macros,
returns, command-sequence limits and equal-deadline wire ordering remain open.

Custom tick criteria fire on connection ticks after menu validation and before
inventory touching, including while the world is frozen. Startup compilation
caches supported player/entity/context predicates in the server registry.
Unevaluated valid conditions remain distinct from false, so inversion cannot
turn them into awards. Biome predicates query the current world; native NBT
views share player Tags. Advancement progress predicates reuse the locked
server-owned completion/criterion matcher, including custom resources. Numeric
fields retain exact JSON tokens where their
codecs consume integers, separately from typed NBT conversion.
The ordinary Play bootstrap rebuilds the returning player's visible tree
from saved progress and sends one reset after the initial inventory update.
The client uses that reset to populate its advancement screen and suppress
toasts for saved completions. Later progression uses the existing live
update path.

Replacing either captured startup recipe advancement defers the first reset
until runtime visibility/progress is derived; replacing crafting_table also
suppresses its captured recipe unlock. The player records completion of the
built-in crafting table tick criterion under the same lock as progress.
This saves repeated lookups until revocation or another join. Revoking
the criterion still schedules progress and restores it before the next
flush. A custom crafting table definition retains its own triggers.
Complete player-predicate evaluation
and reconciliation of saved criteria after pack changes remain separate work.

Jukebox state has one typed owner across command hydration, native disk data
and interaction. Migration retires legacy generic backing so an ejected record
cannot reappear. A private record codec preserves modeled persistent components and explicit
empty-container presence. Identity excludes root count/client selection and
normalizes measured item prototype defaults; optional elapsed-time omission
can retain an existing playback clock.
Content ejection and block-entity retirement are separate effects, allowing
command flags to suppress drops while still sending the stop notification.
Interaction ejection stops playback before spawning the record; block-update
packets can arrive later through their separate batch. General component
presence/removal semantics and nested prototype normalization remain partial.

Tool transformations use an explicit compatible block-entity write policy.
The same live storage object remains available during on-place and neighbor
callbacks; command replacements retain their separate retirement semantics.
Open copper-chest viewers use storage identity plus compatible owner states.
Transformation tables come from the reproducible tools/gentooltransforms
registry-fact generator; effect recipients are distinct from state/cost behavior.

Structure editors, powered structure blocks and jigsaw generation reuse the
runtime's native template repository and placement path. Placement options keep
shape handling separate from side-effect suppression, and preserve distinct
integrity and placement random streams. Powered SAVE captures in memory; editor
SAVE can write native templates. Powered LOAD bypasses the editor's size-preparation
step. Generation reuses worldgen pool planning and processors; feature-pool
placement, non-overworld planner context and complete pack resolution remain
unverified or incomplete. These mutable resources and placement actions retain
the simulation ownership boundary; they do not add parallel gameplay ownership.

Test-block editors preserve native mode, message and powered fields. Test-instance
controller packets preserve typed records and error markers, answer unresolved-test
initialization/query requests, and support editing, default barrier-shell reset
and AIR-skipping native SAVE. SAVE can use an unregistered selected resource key;
normal-server export reports that exporting is disabled. Barrier cleanup visits shell faces
rather than the full volume, without adding a size cap to native integer dimensions.
The captured registered test adds exact description/size queries, template-name
resolution for SAVE, and rotated volume clearing/placement for RESET. Its built-in
`always_pass` RUN prepares the controller and barrier shell, stays frozen with the
world, and finishes on the third world tick. Mutable template and runner state
belong to each server. Startup test/environment catalogs are server-owned;
profile-specific overlays preserve captured rows and append sorted custom keys
for protocols 775/776. Function/block-based definitions use canonical defaults;
difficulty/weather/builtin-clock environments compose with all_of. START emits power;
receiver edges retain transient activation across native merges, but not saves.
ACCEPT precedes FAIL. Success clears the enclosure immediately; failures publish
on the next world tick and retain it. Setup and timeout use world ticks.
Difficulty/weather activate immediately when RUN is accepted. Activation captures
prior effective settings; all_of restores children in reverse order, and completion
or accepted replacement retires each activation once. Weather restores a preset
chosen from effective rain/thunder, rather than the previous flags/countdown.
Freeze pauses test progression and weather interpolation, but not environment setup.
Weather state preserves float32 recurrence. Ongoing level packets carry rain/raw
thunder; initial join sends effective thunder (rain × thunder). Continuous level
broadcasts are dimension-filtered; threshold transitions use native global routing.
The precipitation comparison warms rain over 120 measured world ticks, confirms
the destination chunk batch and biome samples, then checks ice, snow layers and
cauldrons after 768 equal world ticks at random tick speed 4096. Frozen setup
keeps scheduled water flow from aging the initial block arrangement.
Native Weather.Type.apply writes global server weather while capture uses the
initiating level's effective weather (clear in non-weather dimensions). This slice's
wire coverage is Overworld; cross-dimension routing remains unpinned. Random cycles,
complete timers, rejected RUN during an active environment and shutdown cleanup
remain partial or unpinned.
Other functions/environments, holder references within all_of, LOG reports, retries,
pack selection/ZIP/reload,
nondefault padding/sky access/definition rotation, oversized regions and complete
text validation remain partial. Active geometry edits, force-load cleanup, exact
live/global placement RNG interleaving and outside notifications during strict
clearing remain unpinned.

Command blocks and command minecarts share execution mechanics while supplying
different spatial and entity sources. Result callbacks must read the current
source fields after each successful command leaf: a command can reload its own
NBT or replace its block while executing. Feedback occurs before the success
callback, and initial tracking eligibility is distinct from the subsequently
loaded fields. Command-block data reload therefore preserves the executing
block-entity identity and the accessor's original target type and coordinates.

Item-on-block dispatch uses the selected hand and explicit inventory slot.
Block-item callbacks precede main-hand default interactions and the item-use
wrapper. Creative costs depend on which path succeeds: measured hive bottle
harvesting shrinks the stack inside the block callback, while ordinary
creative item uses preserve it. Native jukebox records feed the same typed
store used by interactions, ticking, data queries and disk chunk serialization;
client chunk enumeration is separate and must be kept in sync. Full component
and song lifecycle parity is still under development.

## Protocol and plugin APIs

External frontends can import [`api/frontend`](api/frontend/frontend.go)
and construct a runtime through [`server`](server/server.go), without
importing internal packages. Frontends own transport, framing, codecs,
authentication and authorization. The restricted core returns detached
player/status snapshots and accepts typed movement, teleport, kick and
privileged command actions. `Core.Admit` creates a transient avatar from a
trusted frontend's authenticated profile. Its host-issued `player.ID` identifies
one admission; reconnecting never reuses the previous incarnation. A Java session
embeds the same authoritative player record that a neutral avatar uses without
allocating a fake Java connection. The action boundary
checks cancellation and shutdown under simulation ownership before
dispatch; cancellation does not roll back an admitted action. Movement
shares Java's validation, collision, hooks and canonical commit path.
Custom frontends must stop their own transport workers when their supplied
context ends; the runtime cannot forcibly join arbitrary adapter goroutines.

Avatar connections control only their own presence and movement. A detached
snapshot of active players comes first, followed by reliable revisioned added,
moved, removed and correction values. Revisions increase within each stream;
gaps are allowed. Pose, dimension, game mode and entity identity changes are
coalesced at complete ownership boundaries, including Java command and tick
paths. The first changed record occupies a single slot. A second distinct
record moves both into a set for that action. Retirement clears either
form and full-state equality suppresses unchanged updates. Pending changes
flush before a new snapshot is captured and registered. Queries by incarnation
read the last committed immutable state, including inside hooks.

Java configuring logins and avatars share capacity and identity reservations.
Neutral duplicate profiles reject. Exact-profile Java replacement retires its
predecessor only after policy and required initial FIFO admission succeed;
denied or failed setup preserves it. Old transport teardown cannot resolve a
name again and retire its successor. These are offline/trusted-frontend identity
policies, not a new account authentication mechanism.

Each avatar has a mailbox, defaulting to 128 queued updates and 1 MiB of detached
state/text storage. Initial snapshot capacity is reserved before copying its
payload. `Next` transfers value ownership and releases the queued charge, so
this is not an in-flight, adapter-copy or total heap limit. A failed queue
retires only that avatar. Iterative removal fanout preserves revision order
through cascading overflows. Canceling one `Next` leaves the connection intact.

The admission context and attachment own connection lifetime. `Close` signals
immediately and schedules owned retirement. One `Admit` per attachment and one
`Move` per connection may await the owner; concurrent requests return `ErrBusy`.
That mutex wait cannot itself be canceled, but lifetime and request cancellation
are rechecked before commit and after movement hooks. No goroutine is created
per waiting request. Migration note: attachment detachment now revokes retained
`Core.Snapshot` and `Core.Execute` capabilities, which previously remained usable
until runtime shutdown. Other attachments continue independently.

`frontend.Blocks` is an optional attachment capability, leaving existing Core
implementations unchanged. `WatchBlocks` captures one fixed half-open box of
canonical block handles and registers its interest under the same simulation
owner. Pending changes flush before that baseline. Snapshots use x-fastest
ordering and carry an immutable catalog; deltas contain detached final values.
Revisions order observed commits with gaps, rather than identifying every world
mutation or serving as a whole-world compare-and-set version.

The world records accepted writes only for interested cells. Direct owned
`SetBlock` and `Restore` deletions use that same recorder. Sparse final reads
batched by shard follow accepted writes and establish their completion barrier;
workers never call frontends or enter gameplay ownership. Action ends and
complete tick yields flush the journal, coalescing repeated positions and
suppressing unchanged values against each view's private baseline. Java retains
its separate tick-end block/light packet timing. This reliability contract covers
owner-committed gameplay, commands, typed edits and owned direct writes. Raw
concurrent storage calls remain outside transaction/snapshot guarantees.

Each view is limited to 65,536 cells, with at most four per attachment. Host
defaults reserve at most 64 views and 1,048,576 baseline/interest cells; payload
budgets cover 64 MiB of queued/reserved bytes and 4,096 queued/reserved messages. Each
mailbox defaults to 64 messages and 2 MiB. Initial snapshot reservations precede
payload, baseline and journal allocation. Cell/view reservations remain held
until owned cleanup removes the interest; `Next` and terminal closure release
queued payload charges. These limits do not cap checked-out values, capture
temporaries, map/slice backing capacity, adapter copies, GC or total heap.
Closing a view signals immediately and schedules owned cleanup once; already
retired handles do not schedule cleanup. Overflow closes only that view, and
attachment teardown removes its views without retiring another attachment.

`EditBlock` accepts an explicit dimension, position, complete canonical target
and optional expected-state key. It enters the existing command-style write
pipeline, including immediate neighbor, block-entity, lighting and entity side
effects. Policy runs before mutation; context, catalog, bounds and comparison
conditions are rechecked afterward. Only the target is modifiable. This policy
applies to the typed privileged entry point, not every Java dig/place or physics
write. One requested cell can cause effects elsewhere; it is not a rollback
transaction, NBT editor or player placement/inventory action.

Plugins can submit lifecycle-bound deferred edits through optional
`plugin.BlockEditor`. They use the existing 256-action pending queue and return
one buffered outcome before closing the receipt channel; callbacks must never
wait on a receipt while holding gameplay ownership. Submission means acceptance,
not application: inspect `EditOutcome.Err` and `Result.Applied`; immediate
rejection returns no receipt. Cancellation/unload/shutdown completes queued work
without mutation. Once dispatch begins, the owner checks
cancellation before writing and reports its actual result; late cancellation
does not rewrite committed success. `Applied` means the write pipeline ran,
and `After` is read after its immediate synchronous effects. Later deferred
edits or scheduled ticks can supersede it before stream publication, so receipts
do not promise a corresponding delta or revision. Legacy block observations
remain unchanged; `TopicBlockEdited` is additive and lossy, separate from the
reliable block stream. Frontends authorize privileged edits themselves.

The bundled Java frontend admits measured 26.1/775 and 26.2/776 profiles
against one authoritative world. Profiles select configuration, codecs,
dispatch and named registry projections. Entity and item gameplay handles
retain canonical 776 registration order; wire IDs never determine core type
classification. Incoming slots and recipe displays resolve to canonical values
before mutation. Public `server.JavaProfiles` distinguishes admission from
complete content representation.

An optional Java 26.2 Login cookie request runs on the connection reader
after identity checks and capacity reservation. It uses the existing writer
before compression, with encryption already active in online mode. The
reader bounds the response with `KeepAliveTimeout`. It delivers the client
value through the admission's buffered cookie receipt. Identity, policy and
reservation decisions retain the results established by Login.

The server parses `bug-report-link` when applying properties and caches an
immutable Server Links payload for session writers. It sends the built-in bug
report entry after Brand and before Feature Flags. A valid URI beyond the Java
string limit produces a Configuration Disconnect at that point.

Startup resource packs accept Java's abbreviated UUID syntax and send the
normalized identifier. A configured SHA-1 over 40 UTF-16 units ends
Configuration after registry and tag delivery with `configuration_error`.
A URL over the Java string limit ends the same phase with a Resource Pack Push
encoding error.

In protocol 776, echoing the advertised known-pack list lets the server omit
the built-in registry payloads. It still sends each registry key and entry
name in wire ID order. Other selections receive the full payloads. Startup
GameTest registry overlays apply their additions and replacements after this
choice, so those entries carry their own payloads even when they replace a
core entry. Default Update Tags uses the captured membership. At native-world
startup, folder-pack item tags resolve ordered values, references and
replacements against each protocol's captured item lists. The server caches
the resulting payloads for session writers. Beacon slots use the resolved
canonical item membership from the same load. The differential checks cover
the complete default stream and selected item tags and beacon payments.

The initial protocol 776 Known Packs reply accepts up to 64 entries. A codec
failure or trailing bytes sends the corresponding translated Configuration
Disconnect with the native decoder detail before Registry Data is queued.
A valid repeat during the Code of Conduct or resource-pack task resends
registries and tags while the active task stays pending. Malformed repeats
receive the same decoder detail. Either form closes the connection directly
after Finish.

Protocol 776 Pong replies carry four bytes. Before Finish Configuration and
in Play, an invalid body receives the native decoder detail for that state.
The detail distinguishes a short body from the number of trailing bytes.
After Finish Configuration, an invalid Pong closes the connection before
Play admission.

Play Ping Request reads a signed eight-byte token, which Pong Response echoes.
A short request receives the protocol 776 decoder diagnostic. A complete
token followed by extra bytes receives the trailing-data diagnostic instead.

Protocol 776 Keep Alive replies carry one signed eight-byte token. Before
Finish Configuration and in Play, a rejected body receives the native
decoder detail for that state. While Finish acknowledgement is pending,
an invalid body closes the socket directly. A complete reply still goes
through the phase's outstanding challenge check.

A Play keepalive can already be in the reader's buffer behind earlier
actions. Between handlers the reader can identify a complete, matching
eight-byte reply in that same buffer. The watchdog leaves it for the
ordered handler. This check neither consumes frames nor reads the socket.
It stops at a partial frame, a compressed body or the
first reply with the wrong token or length. Buffered confirmation does
not retire the probe, change latency, or carry over to another challenge.

Protocol 776 Custom Payload validates the channel identifier and permits
up to 32,767 opaque bytes on an unknown channel. The brand channel carries
one Java string. Unreadable values and oversized unknown payloads receive
the decoder failure detail, and a complete brand followed by extra bytes
receives the trailing-data detail. Both details use the active
Configuration or Play disconnect, with direct closure in the Finish
acknowledgement window.

Protocol 776 Custom Click Action validates its identifier and the optional
NBT tag within the declared slice. Padding inside the slice is accepted.
An invalid tag receives the decoder failure detail. Extra bytes outside a
valid slice receive the trailing-data detail in Configuration and Play.
Malformed actions close the socket while Finish acknowledgement is pending.

An enabled code of conduct loads localized files at startup and caches the
encoded text. After reading known packs and sending registries and tags, the
server selects a prompt using the latest Client Information. The same
Configuration reader handles keepalives while waiting for an empty acceptance
packet. Acceptance releases the next task, including any configured resource
pack. Trailing acknowledgment bytes get a decoder error before Finish.
An empty acknowledgment during registry synchronization or the resource-pack
task reports which task was active. After Finish, either body closes the
connection directly.

A configured server resource pack is offered after registry data and tags.
The server builds the offer once when applying properties and shares the
immutable payload across session writers. The Configuration reader waits
for a terminal response while continuing to accept Client Information.
Accepted and Downloaded report progress. A required decline flushes a
Configuration Disconnect before teardown. A failed download or a discard
following withdrawal completes the Configuration task with either required
setting. A malformed 26.2 response receives the active phase's typed decoder
diagnostic. An unreadable UUID or status has the codec-failure detail, and
a complete response with bytes left over has the trailing-data detail.
An invalid response while awaiting Finish acknowledgement closes the socket
before Play admission.

During initial Configuration, the connection reader owns one outstanding
keepalive token and accepts the matching eight-byte echo. It schedules work
with socket read deadlines and sends through the session FIFO. A receipt
from the writer starts the response timeout after the socket write completes.
Before queuing Finish Configuration the reader stops scheduling
challenges and clears the read deadline. The client may echo a pending token
until it acknowledges Finish. Play starts with its own keepalive state.
The two phases share `Server.KeepAliveEvery` and `Server.KeepAliveTimeout`,
which default to 10 seconds and 30 seconds.

An embedding can start a server-triggered 26.2 Configuration hold on the
simulation owner and request the held profile's return by UUID. The owner
captures the persistent state and withdraws the old Play presence. The
Start Configuration acknowledgment releases its admission slot. The
connection reader runs Configuration keepalives until the return request.
After Finish Configuration is acknowledged, the owner attempts to reserve
a slot for prepared Play admission with a fresh entity. A full server sends
the translated Play Disconnect before any Join Game. Java Status lists the
profile again on successful admission. Set Held Slot uses the retained
selection. A disconnect during the hold uses the captured save.

Java Play cookie requests and stores use the connection's outbound FIFO.
The simulation owner correlates the response by key on that session and
releases its pending request on completion or Play departure. The caller
receives the result on a buffered channel. The client owns stored bytes.
During a Transfer, the destination can request the same key in Login. An
official 26.2 client retained the value across independent offline listeners
while the source admission retired and a separate destination admission began.

Held Configuration cookies share the Play encoding and outbound FIFO. The
hold mutex protects one pending request and the decision to return to
Play. The Configuration reader matches the response by key and delivers
the result without taking simulation ownership. A pending response keeps
the hold open, and reader exit completes the pending request.

Initial Configuration can run one selected cookie exchange after conduct and
resource packs, before Finish. The reader keeps the request local to that
admission and resolves it by key. The read deadline stays at the earlier of
the task budget and the keepalive deadline. The embedding receives the
result on a buffered channel. A nil selector or plan proceeds directly to
Finish.

Client Information can update the session throughout Configuration. The last
valid packet before the finish acknowledgement supplies the settings for Play
admission and the initial chunk window.
In protocol 776, Configuration and Play report the Client Information codec
failure for invalid fields and the byte count for trailing data. After the
server sends Finish Configuration, either malformed body closes the socket
directly.
The settings also supply the player's main hand and skin-parts mask. A tracker
receives the latest nondefault appearance in the pairing bundle. Once the
player is admitted, the player frame flushes initial and changed appearance
fields through ordinary metadata delivery to the owner and trackers.
Repeated Client Information with the same appearance leaves those fields clean.
Full Player Info rows use the current session mode and hat flag. Existing
player rows replay the measured latency in whole milliseconds, using the
same conversion as the live update. A change to
the hat bit in Play sends one `UPDATE_HAT` row to all Play clients, independent
of entity tracking.
Chat visibility uses the latest settings in both Configuration and Play.
Full mode receives player, disguised and system chat. System mode keeps
system chat, and Hidden suppresses it. Action bars continue in all modes.
An ordinary chat attempt in Hidden mode gets the red disabled-chat notice
from the server.

A standalone protocol 776 Chat Acknowledgement must decode to one VarInt
before it can advance the receiver's chat window. An unreadable VarInt
receives the Play codec-failure detail. A complete VarInt with extra bytes
receives the trailing-data detail before the offset is validated against the
window.

Protocol 776 chat messages decode text with Java's UTF-8 replacement rules
and enforce both the byte and UTF-16 length limits. The Play decoder supplies
the exact reason for codec failures and trailing bytes after a complete
acknowledgement. The framing check runs before content and signature validation.

The Java frontend still owns version-specific replication. Typed entity
metadata helpers use measured accessor schemas; legacy sound, particle, damage,
equipment and block-entity builders use a transitional presentation adapter
before FIFO admission. Already-profiled slots and blocks are not projected
twice. Projection is pure and per viewer: mandatory failure retires that
recipient, and partial packet buffers never enter its queue. Item ingress
rejects unknown or unmodeled semantic component data before mutation. Particle
commands support measured option forms and simple item templates; unmeasured
inline or component-bearing item options reject explicitly.

The public avatar capability covers player presence and movement only. It has
no inventory, combat, survival simulation, persistence or world/chunk replication
through the avatar connection. The separate finite block capability omits light,
block-entity/NBT data, entities, chunk protocols and moving view windows.
Gameplay selectors remain Java-session based; explicit plugin ID enforcement
can target an admitted avatar. Presence-only entities do not activate inside-
block/tripwire gameplay, environmental movement or dimension parking. A separate
external consumer module exercises admission and lifetime against actual 775
and 776 TCP observers without importing internal packages. This is not a
complete neutral game frontend.
Gameplay rules remain 26.2. Five newer attributes are omitted for 775, which
does not establish equivalent older-client prediction or full 26.1 parity.

[`api/plugin`](api/plugin/plugin.go) exposes copied query values, commands,
observations, movement hooks and queued enforcement. API version 1 and
optional dependency metadata are validated before plugin initialization.
A manager cancels plugin resources and closes initialized plugins in
reverse dependency order; partial initialization also rolls back. Legacy
internal import aliases preserve existing in-tree plugin compatibility.
Plugin-owned goroutines must cooperate with `Context` cancellation and
`Close`; the manager does not discover or forcibly stop them.
Admission hooks are deny-only decisions before reservation. Movement proposals
carry immutable incarnation IDs; additive typed join/leave observations carry
detached states. Existing join/leave topics retain their legacy map payloads.
Queued name-based enforcement
captures the live ID when accepted, then checks that exact incarnation and plugin
lifetime when executed. Acceptance is
not confirmation that a mutation ran. Narrow panic boundaries cover plugin
initialization, individual cleanup, commands, hooks and external frontend
`Serve`; panic failure replies are generic and private logs retain attribution.
Plugins remain trusted code, without arbitrary goroutine recovery, execution timeouts,
dynamic loading or a security sandbox.

[`api/registry`](api/registry/state.go) represents complete namespaced block
states with sorted properties. Immutable catalogs assign dense, catalog-local
32-bit handles; adapters translate them through immutable numeric projections.
Builtin handles retain historical order for existing generated behavior tables.
The 776 block projection is complete. The measured 775 projection represents
29,873 states, including 5,186 renumbered values, and lacks 2,493 newer states.
Missing states reject by default; explicit visual fallback changes only a
viewer's encoded presentation. A mapping from another catalog cannot be used
to interpret the runtime's handles.

JSON world override saves now persist canonical keys in format version 2.
Version 1 loads through the historical 776 projection before resolving keys
into the current catalog. Unknown states reject before replacing overrides.
The change covers this JSON format; native region files continue using their
existing names/properties codec. Immutable name catalogs now identify items and
components, and adapter-owned tables project builtin and configured numeric
domains. Legacy item JSON numeric saves still require a separate migration;
these wire boundaries do not make every saved numeric field catalog-portable.

The event bus supplies lossy, asynchronous observations of committed
actions. It cannot cancel or modify gameplay. Movement hooks are separate
synchronous decisions before commit: lower priorities run first, ties use
registration order, cancellation stops dispatch and a panic rejects the
move. Movement, admission and block-edit dispatch check the subscription and
its owning scopes when admitting a handler. Expired handlers are skipped.
Cancellation during a running handler rejects the current action. Hook
changes are validated again before session/entity state or
movement observations are committed. Hooks must return promptly and must
not retain proposal pointers or wait on another simulation action; plugin
enforcement requests are queued to avoid recursive ownership.

## Slow clients

Each Java session has a FIFO writer queue bounded by both packet count and
bytes. Defaults are 4,096 packets, 8 MiB and a five-second socket write
deadline, configurable before startup. The budgets include the active
write. Enqueue never waits for a socket or queue space; exceeding a budget
closes that client because omitting ordered game-state packets would make
its view inconsistent. Cleanup releases queued payloads and wakes readers.
The first 128 packet slots, or the packet limit if lower, reside in
the handoff channel. Bursts use additional 128-slot pages on demand.
While pages are pending, new packets always join the last page. The
writer refills the empty channel in FIFO order and releases drained
pages. An open chunk batch can cross a page boundary before any of
its packets retire. Active writes still count towards both budgets.
Compression changes use the same FIFO. The protocol writer serializes
complete frames, including threshold changes, and rejects short writes.
Small frames share a 512-byte buffer with their header. Larger single
frames keep the payload separate to avoid copying it.
For protocol 776, the chunk pump marks the start of a batch. The FIFO
consumer waits for its columns before exposing that start to the client,
which times the batch to choose its next rate. It groups at most 64
columns and two markers. An intervening packet flushes the prefix and
keeps its own deadline and receipt. All grouped packets remain charged
until the write completes or the connection closes. The deadline starts
after snapshot resolution. Each writer allocates a 64 KiB scratch buffer
on its first group, outside the uncompressed queue budget. An individual
frame larger than the buffer goes directly through the same output stream.
When compression applies, the packet ID and payload feed one zlib stream.
The configured threshold applies after the uncompressed Set Compression
packet and includes the packet ID in the body length. The serverbound reader
rejects compressed packets whose declared inflated length is below the
threshold, and accepts raw frames with a zero data length marker. A negative
threshold omits Set Compression and keeps both directions uncompressed.

The optional `-tracking-write-interval` starts one timer for the server.
The default of zero leaves writes immediate. With a positive interval up
to 20 ms, small Play position, rotation, head and locator packets can wait
for the next timer event. Each connection has at most one scheduled entry
and 64 pending packets. Packet and byte limits apply from admission.
The group releases early when full, on an explicit flush or before any
other packet, including a write receipt or a change in compression.
Scheduling delay and a slow socket can increase actual delivery time.
The timer releases its own lock before touching any connection. It stops
with the game loop and releases the final pending writes. Disconnected
clients discard any remaining tail. The writer keeps its FIFO order,
frame boundaries, deadlines and accounting throughout.

Buffered VarInts and longs encode into stack arrays before being copied
into the packet body. Chunk palettes use this path for their lengths and
packed storage words.

The chunk encoder uses up to `GOMAXPROCS` workers at pool startup. The
job limit and a positive `-chunk-encoding-workers` setting can lower that
count. The flags `-chunk-encoding-jobs` and `-chunk-encoding-bytes` set
separate job and snapshot limits. The defaults are 128 jobs and 64 MiB of
reserved/queued/running asynchronous snapshot inputs. An unresolved result
occupies its packet's FIFO position; later deltas and dimension transitions
cannot overtake it. Ready results consume the session's output budget.
Queued cancellation releases its input reservation; running work retains its
reservation until it finishes. Shutdown wakes future waiters and joins workers.

Temporary encoder saturation defers ordinary batches without consuming pending
columns or pacing credit. Initial join preserves its packet ordering using a
synchronous fallback that holds one additional owner-side snapshot at a time.
That fallback, capture temporaries, encoded outputs and GC overhead are outside
the asynchronous input quota; the quota is not a total heap cap. Light capture
reservation includes both edge sections and copied block-entity NBT.

An additional cache can reuse protocol 776 heightmaps and encoded
sections when nearby players see the same terrain. The simulation owner
checks the world, column revision, coordinates, vertical bounds, block
mapping and all biome entries. A collision or a pending worker means a
fresh capture. Workers publish detached bytes only to the result object
for that revision. Every send still captures block entities and lighting,
and each session retains its own packet and delivery charges. Protocol
775 still inspects the full block array for bed projection.

`Server.ChunkTerrainCacheBytes` sets a separate retention budget. The
default is 1/128 of a configured Go soft memory limit or 32 MiB without
one. A negative value disables reuse. Each 64 KiB slot allows up to 30
KiB for the biome key and encoded prefix together. The remainder covers
a column revision table and slot overhead. Larger prefixes bypass the
cache. In-flight inputs still count against the encoder reservation.

The chunk pacing fixture advances simulation ticks to verify acknowledgment
credit and batch spacing. The TCP fixture verifies the batch stream and uses
wall-clock deadlines for liveness.
`BenchmarkChunkEncodingPool` measures reservation through completed detached
encoding and checks each body against the serial codec. The runtime matrix
records one- and four-core results.
Mixed block and biome palettes write each padded 64-bit word directly into
the packet buffer. This removes the temporary mapped IDs and packed word
array. With four workers and four cores, the measured 32-column batch
median fell from 4.36 ms to 3.27 ms and allocated about 1.77 MB less.

`TestConcurrentPlayJoins` measures one or four simultaneous offline TCP joins
on a flat world with a prewarmed window and view distance two. The current
fixture uses Adventure so each client joins at the warmed center. Each client
decodes all 49 columns and reads through the final batch boundary. After
timing ends, the fixture compares all chunk packet bodies with the observer's
and checks that every session is still admitted. See the runtime matrix
for results.

`TestConcurrentColdPlayJoins` starts one or four clients together after
the observer confirms the distant flat-world destinations are untracked.
The distinct-destination cohort loads four saved player positions from
compact records and verifies each arrival position and center. Each client
completes all 49 columns, which the fixture compares with a subsequent warm
join at its destination. The original observer keeps issuing commands
throughout admission. The opt-in `normal-distinct=4` case starts with four
absent generated base-cache windows in a seeded normal Overworld. It checks
resident terrain after admission and compares all 196 bodies against warm
references. The observer log includes p50, p95 and p99 for commands sent
before cohort readiness. A reply that arrives after readiness still counts
if its command was sent before readiness.
The goal log records readiness, observer replies and peak memory on one and
four cores.

`TestSustainedPlayTCP` measures a four-client 776 control and an eight-client
775/776 cohort with warmed windows. It checks ordered ping replies, typed
rotation queries and each actor's block edits on every viewer's stream.
The mixed cohort uses a block with distinct wire IDs to check both client
projections. Each round waits for the block update published by the
simulation tick. The goal log records throughput and per-kind latency on
one and four cores, including paired runs of a scratch 16-client mixed
cohort with the same warmed-window and delivery checks.

The deterministic default-budget test queues the combined configuration
and play join burst without a writer: 68 packets and 227,844 payload bytes
at view distance 10 in the tested flat-world fixture. This checks startup
headroom for that fixture, not every possible join, modded registry or
production backlog.

## Single-world capacity

The first target is 1,000 active players in one world on one server near
20 TPS. The longer-term goal is to increase sustained player capacity as
cores and memory are added. Measure independent work and dense interactions
separately. Shared state, memory bandwidth and packet fan-out all affect
where a particular machine saturates.
A frame has a 50 ms budget. Count movement handling as well as the player
and world phases. A tick timer that starts after the input queue drains
can miss most of the cost.

At 32 online players, Java 776 movement and client tick-end packets
share a FIFO of waiting readers. Each connection waits for its request
to finish. The owner can also consume one empty client tick end after
a move if the entire raw frame is already buffered. A partial frame,
compressed body, intervening packet or phase switch stays with the reader.
Both packets count toward a group of at most 64. The first reader takes
only ready requests without waiting to fill a group. It yields gameplay
ownership between complete actions after 2 ms or at the end of that
group. A single slow handler may take longer. Every packet rechecks
Play state and has its own hook drain and publication boundary. World
ticks and commands can take ownership between groups. Grouping avoids
repeated lock handoffs. Mutating actions still commit sequentially.

`TestCapacityFrames` is an opt-in simulation workload. Use the same test
file, settings, host and Go version when comparing two revisions. Avoid
overlapping compiles, other game instances or race instrumentation during a
timing run. For example, to take a short baseline at two CPU limits, run

```sh
for cores in 1 4
do
  GOMAXPROCS=$cores MCGO_PLAYERS=1000 MCGO_FRAMES=6 MCGO_WARMUP=3 \
    go test -count=1 -timeout=30m -v -run '^TestCapacityFrames$' ./internal/server
done
go test -run '^$' -bench '^BenchmarkEntityTickSelection$' -benchmem -cpu=1,4 ./internal/server
```

Each admitted protocol 776 player moves once per frame along a radius
1.25 circle on a grid in the same flat Overworld. View and simulation
distances are four. `MCGO_SPACING` accepts 16, 32 (default) or 48 blocks.
The locator bar uses the server default unless `MCGO_CAPACITY_LOCATOR` is
set explicitly. Each input must reach its requested coordinates. During
the measurement every player must remain connected, receive another
player's movement and be observed moving by a peer.

Use `MCGO_SIMULATION_WORKERS` to vary the simulation worker limit
independently of `GOMAXPROCS`. Zero follows the runtime. For diagnosis,
`MCGO_FRAME_CPU=/tmp/example.pprof` collects CPU samples after warmup.
Supply a fresh path for each process and omit `-cpuprofile` in this mode.

The test reports phase means and total frame percentiles in milliseconds.
Allocation is decimal MB per frame, and heap size is a final sample.
Packet counts and unframed payload bytes are per-frame averages.
Warmup includes initial pairing. The test runs without pacing and drains
the real outbound queues in memory after each frame. It starts with
delivered windows and excludes the login exchange, terrain streaming,
skylight, wire compression and TCP. Small samples identify expensive paths.
Use sustained network sessions for capacity and tail-latency claims.

The Java listeners share a budget of 256 pending connections per server.
This covers handshake, Status, Login and any other socket without a
reserved player slot. Once a player reserves a slot the socket leaves
this budget. `max-players`, protocol-specific admission and operator
exceptions still apply. Returning to Configuration or retiring a player
counts the socket again until a slot is reclaimed or the socket closes.
If many players return together the server refuses new sockets until
the count falls below 256. Existing connections continue. Size file
descriptor limits for players plus transient sockets and world files.
Loopback tests need descriptors for both ends of each connection.

`TestCapacityTCP` opens a private loopback TCP listener. It runs both the
server and the load generator in the same Go process. Limits and memory
samples cover both. To compare the same traffic at different CPU counts
on an otherwise idle host, use a fresh process for each setting, for example

```sh
for cores in 1 2 4
do
  GOMAXPROCS=$cores GOMEMLIMIT=3500MiB MCGO_TCP_PLAYERS=48 \
    MCGO_TCP_SECONDS=20 MCGO_TCP_VIEW=2 MCGO_TCP_SPACING=16 \
    go test -count=1 -timeout=45m -v -run '^TestCapacityTCP$' ./internal/server
done
```

Record CPU affinity and quota separately. Use `MCGO_SIMULATION_WORKERS`
to vary simulation parallelism on the same cores. `GOMEMLIMIT` is a
soft limit. Record the actual memory available, including space for
socket buffers. Increase `MCGO_TCP_PLAYERS` (2 to 16,384 in this test)
until the workload misses its target. For a longer trial increase
`MCGO_TCP_SECONDS` (4 to 3,600, default 10). Vary the negotiated view
(2 to 32, default 4), spacing in blocks (6 to 16 times view minus two,
default 16) and concurrent logins (`MCGO_TCP_JOINERS`, up to 128,
default up to eight). A fresh `MCGO_TCP_CPU` path records CPU samples
from the start of gameplay through verification.

By default, all clients occupy one square grid. Set
`MCGO_TCP_GROUP_SIZE` to an exact divisor of the population, at least two,
to put smaller grids in disjoint view windows. For example, use 1,000
players, a group size of 8, view 2 and spacing 16 for 125 groups of
eight. The reported pitch is the distance in blocks between group
origins. The gap is still the spacing inside each group. The test checks
that each client observes movement in its own group and rejects movement
packets from a different group. All groups share the same listener,
Overworld and simulation. Global communication, including the locator,
remains active. Spreading out increases the number of distinct columns
and changes observer traffic. Compare this with the original grid and
with a tightly spaced crowd on the same build.

Set `MCGO_TCP_SEAMS=1` to move the starting grid eight blocks west.
With the default 16-block spacing every player crosses a chunk boundary
and returns during the same circular movement. The first column crosses
from chunk zero to negative X. Other spacings can mix stationary and
changing windows. The test checks the sequence of distinct centers,
newly received and forgotten columns, and the exact final view after
drain. Keep this workload separate from the default grid.

Each client joins the same flat Overworld through compressed protocol
776. After all home positions and full chunk windows arrive, each client
moves in a small circle and sends a client tick end at 20 Hz. Once a
second each alternates placing and breaking stone in Creative. Completion
requires the matching sequence acknowledgement and the authoritative
block update, either alone or within a section update. The test checks
the exact cell and state on the wire and the final block in the world.
Each client must observe another player moving and be
observed moving. The server must reach every final position, keep every
client through the trial and release them at shutdown.

Durations are p50/p95/p99/maximum in milliseconds. `tickMS` follows
the existing world timer used by `/tick query`. In the paced game loop
`playersMS` measures the preceding part of the frame under simulation
ownership. `frameMS` includes both parts, summed per sample before sorting.
`ownerWaitMS` measures how long the paced loop waited to acquire that
ownership. Wall TPS also reflects input processing and pacing. Compare
wall TPS with actual sends per player per second, completed actions during
the window, skipped opportunities while awaiting replies, late replies
and time to drain outstanding work. Once senders stop, `inputSnapshot`
records time since the end of the window. The harness matches each
server pose to the circular path, disambiguating repeated yaw values with
both coordinates. `outstanding` and the four `inputsBehind` percentiles
are lower bounds for matched clients at window end. Check `unmatched`
and the snapshot delay. Clients can still make progress during sampling.
On Linux and macOS, `processCPU` is user plus system CPU time divided
by elapsed time during active play. One busy core measures 1.0. This
includes the clients and network handling. The measurement excludes
joining, draining and shutdown. `peakRSSMB` is the process high-water
mark since startup through that window, including warmup. Other platforms
report CPU use as unavailable.
Each load client normally sends individual movement, optional block
action and tick-end packets in separate writes. Set `MCGO_TCP_BATCH=1`
to group each turn in a single client write. All frames still use
the negotiated protocol and compression. Keepalives and other control
responses share the write lock. The block timer in this mode starts
before the grouped write and includes delivery of the movement.
The client writer also allocates a 64 KiB buffer on its first batch.
Report `clientBatch` with these results. Both modes include the load
generator in the CPU and memory figures.

Use `MCGO_TCP_TRACK_INTERVAL_US` in the range 0 through 20000 to
test the optional server timer. Compare `trackingWriteInterval` with
zero on the same executable. Keep client batching, worker count, CPU
affinity, memory limits and the player layout unchanged. In particular
the client write setting and the server timer work independently.

The TCP test samples completed server-side Write calls on the loopback
sockets just before and after the active window. It reports the call
count, calls of up to 128 bytes, total framed bytes after compression
and mean bytes per call. These counts exclude the client writers.
A single Write may contain several packets and may require more than
one system call. The counter on each socket has its own lock. Sampling
takes time, so the boundaries can differ slightly between connections.

A disconnect can end a window early. Use the reported duration and test
status when interpreting partial results. Queue peaks are per-connection lower
bounds sampled every 250 ms. Payload volume excludes framing and counts
uncompressed Play bodies during the window. The test checks completion.
A pass can still have unacceptable latency, reduced input rate or low TPS.
This traffic includes skylight, chunk delivery, compression and local
socket I/O. It excludes Internet delay, new terrain exploration, survival
AI load and durable storage. Measure those costs separately before making
a production capacity claim.

#### Tracking write timer on four CPUs

TestCapacityTCP used the same executable for all three runs. It was
built from `954e013d` with the tracking timer change, Go 1.27.3,
`-trimpath -buildvcs=false -ldflags=-w`. The SHA-256 was
`30b03d2ddd08ba8ffca6dd245ff6bada6c31d51389a246ca56919cdcafb6db5e`.
The server and its loopback clients shared CPUs 0–3, a four-CPU
quota and a 16 GiB container. GOMAXPROCS was 4, GOMEMLIMIT 3500MiB
and GOGC 100. Simulation workers were automatic. Each run used CPU
profiling and a 20 s window after eight concurrent joiners completed
all views. The flat creative Overworld used view and simulation
distance 2, spacing 16, no seams, grouped client input
(`MCGO_TCP_BATCH=1`) and one shared grid (`MCGO_TCP_GROUP_SIZE=0`,
pitch 496 or 640 for 512 or 1,000 players). The server timer was
disabled or set to 18,000 µs. Quartets give p50/p95/p99/maximum.

| Metric | 512 immediate | 512 at 18 ms | 1,000 at 18 ms |
| --- | ---: | ---: | ---: |
| Online / TPS / sampled frames | 512 / 20.00 / 400 | 512 / 20.00 / 400 | 1000 / 20.00 / 399 |
| All views ready | 15.47167858s | 17.867345429s | 43.165638442s |
| Movement inputs / Hz per player | 204748 / 19.99 | 204528 / 19.97 | 399988 / 20.00 |
| Remote movement packets | 931341 | 906921 | 1335556 |
| Snapshot delay / unmatched / outstanding | 2.486342ms / 0 / 139 | 4.85259ms / 0 / 7103 | 2.851523ms / 0 / 233479 |
| Inputs behind per player | 0/1/1/1 | 14/16/17/19 | 233/236/237/239 |
| Actions in window / late / skipped | 10207 / 33 / 0 | 9789 / 350 / 87 | 2313 / 649 / 16885 |
| Drain / pending / players behind | 54.640941ms / 0 / 0 | 740.768021ms / 0 / 0 | 10.007755846s / 155 / 1000 |
| Mismatched blocks / incomplete actions | 0 / 0 | 0 / 0 | 155 / 155 |
| Action latency, ms | 205.55/769.30/852.69/956.12 | 255.30/892.88/991.61/1133.57 | 7631.81/14952.06/15348.63/15783.25 |
| World tick, ms | 12.28/19.41/29.23/63.37 | 13.05/20.48/29.07/205.06 | 11.58/20.60/28.95/137.31 |
| Frame, ms | 19.73/29.25/40.08/71.12 | 20.24/29.04/53.39/215.10 | 24.26/38.15/72.20/150.51 |
| Players, ms | 6.99/10.88/13.81/28.67 | 6.62/10.79/14.97/78.38 | 12.11/20.42/33.20/83.12 |
| Owner wait, ms | 0.68/3.62/7.89/12.08 | 0.83/3.39/6.57/137.15 | 0.89/6.47/10.53/72.87 |
| Process CPU cores / host steal % | 2.370 / 5.76 | 2.175 / 5.87 | 2.332 / 6.22 |
| Peak RSS / final heap, MB | 715.36 / 361.44 | 726.50 / 441.87 | 1227.47 / 941.10 |
| Server writes / up to 128 bytes | 1509982 / 1497606 | 850702 / 688902 | 856714 / 747045 |
| Framed bytes / decoded payload, MB | 74336172 / 465.38 | 71921421 / 446.35 | 78719177 / 164.49 |
| Missing peers / silent / corrections | 0 / 0 / 0 | 0 / 0 / 0 | 0 / 0 / 0 |

The 512-player runs passed the final checks. Fewer writes reduced
system CPU time from 15.31 to 11.79 seconds, but the grouped run
delivered fewer actions on time and had higher tail latency. The
1,000-player run failed after the ten-second drain limit. Latency
includes completed actions only. No clients disconnected during play.
Shutdown took 3.77, 4.62 and 16.96 seconds respectively. Keep the
timer optional and measure the actual workload before enabling it.

#### Player tracking and locator validation under load

The following TestCapacityTCP runs used the settings in the preceding
timer test with 1,000 players, clientBatch 1 and trackingWriteInterval
18 ms. The first included the directory viewer bits. The second
also reused complete locator membership. Both were built from
`954e013d` with the preceding timer change and the indicated source
changes. Executable SHA-256 values in column order were
`505e36c3e033e5ad9c94816e98909a8eb484a256917e1e666fe5beac64156391` and
`8758e9de5263f51aaf91144bd069b73df5801b437797f04da9719ac80db1aa41`.

| Metric | Viewer bits | + Locator validation |
| --- | ---: | ---: |
| Online / TPS / sampled frames | 1000 / 20.00 / 400 | 1000 / 19.99 / 400 |
| All views ready | 50.74162412s | 47.177693038s |
| Movement inputs / Hz per player | 399446 / 19.97 | 399760 / 19.98 |
| Remote movement packets | 1047223 | 1310126 |
| Snapshot delay / unmatched / outstanding | 3.014478ms / 0 / 280978 | 1.914393ms / 0 / 235428 |
| Inputs behind per player | 281/283/285/286 | 235/238/240/243 |
| Actions in window / late / skipped | 1943 / 205 / 17058 | 2046 / 701 / 16947 |
| Drain / pending / players behind | 10.084368324s / 768 / 1000 | 10.00339143s / 299 / 1000 |
| Mismatched blocks / incomplete actions | 767 / 767 | 299 / 299 |
| Action latency, ms | 6034.57/16192.20/17690.03/18829.72 | 7117.42/14430.76/14814.24/15169.40 |
| World tick, ms | 13.00/24.74/42.00/268.07 | 11.74/22.54/32.72/178.37 |
| Frame, ms | 27.48/44.47/76.12/278.71 | 25.76/39.82/57.50/188.81 |
| Players, ms | 13.15/24.69/38.18/216.14 | 13.29/22.27/31.38/37.19 |
| Owner wait, ms | 1.13/6.10/14.50/43.25 | 0.88/6.38/13.42/18.04 |
| Process CPU cores / host steal % | 2.330 / 9.66 | 2.366 / 8.01 |
| Peak RSS / final heap, MB | 1296.65 / 1122.66 | 1340.61 / 1155.31 |
| Server writes / up to 128 bytes | 722324 / 653931 | 832438 / 722879 |
| Framed bytes / decoded payload, MB | 63144159 / 136.51 | 77229114 / 152.64 |
| Missing peers / silent / corrections | 0 / 0 / 0 | 0 / 0 / 0 |

Both runs failed the drain check. No player disconnected during play.
Shutdown took 17.67 and 18.71 seconds. Host contention varied and
both runs left more outstanding inputs than the timer control.
The lookup benchmarks alone cannot predict sustainable throughput.

#### Shared world load on four CPUs

These short diagnostic runs use the server and test code from
`082e944b` with the completed crafting criterion optimization in
this change. They ran under Go 1.27.3 on CPUs 0–3 with four CPUs and
16 GiB assigned to the container, GOMAXPROCS=4, GOGC=100 and
GOMEMLIMIT=3500MiB. Both runs used automatic simulation workers,
eight concurrent joins, CPU profiling, grouped client writes
(`MCGO_TCP_BATCH=1`), view and simulation distance 2, a single grid
(`MCGO_TCP_GROUP_SIZE=0`), spacing 16 and no seam crossing.
TestCapacityTCP included all load clients, using one flat creative
Overworld and a 20 second active window after view delivery.
The two runs observed 5.2% and 6.9% host steal time respectively.

| Metric | 512 players | 1,000 players |
| --- | ---: | ---: |
| Grid pitch, blocks | 496 | 640 |
| Initial views, s | 18.52 | 46.97 |
| Ticks / TPS | 400 / 20.00 | 400 / 20.00 |
| Movement inputs / Hz per player | 204736 / 19.99 | 399998 / 20.00 |
| Observed remote movements | 921986 | 1393432 |
| Snapshot delay, ms / unmatched | 1.095 / 0 | 1.445 / 0 |
| Outstanding inputs at snapshot | 126 | 223996 |
| Inputs behind per player | 0/1/1/1 | 224/227/228/230 |
| Actions completed in window / late / skipped | 10198 / 41 / 0 | 2479 / 523 / 16523 |
| Drain, ms / actions pending / players behind | 52.8 / 0 / 0 | 10008.8 / 477 / 1000 |
| Action latency, ms | 187.63/574.72/741.86/908.29 | 5086.79/13650.62/15885.28/15998.23 |
| World tick, ms | 12.20/21.42/37.43/98.12 | 10.10/19.07/28.81/153.50 |
| Frame, ms | 19.12/30.77/49.88/105.80 | 24.32/36.77/48.17/162.80 |
| Players, ms | 7.02/11.15/19.22/67.28 | 13.94/19.40/29.25/41.00 |
| Owner wait, ms | 0.88/3.90/7.60/32.24 | 1.02/4.96/9.72/15.12 |
| CPU cores / peak RSS, MB | 2.375 / 704.83 | 2.605 / 1201.10 |
| Server writes / up to 128 bytes | 1529540 / 1519500 | 1543854 / 1530783 |
| Wire bytes / decoded payload, MB | 73984237 / 463.79 | 81814829 / 174.59 |
| Unexpected disconnects / corrections | 0 / 0 | 0 / 0 |
| Shutdown, s | 4.85 | 20.61 |

The 512-player run passed with high response latency. The 1,000-player
run failed, with 476 incorrect final blocks at the end of the drain.
Both held 20 TPS. Only completed actions enter latency percentiles.
The larger run delivered less payload during the window while inputs
accumulated. These runs leave sustained capacity and production
hardware requirements open.

The vehicle, minecart, knot, cloud, effect and short-lived entity passes
capture eligible IDs and types at each phase boundary. The simulation
rechecks the live body before use. No manager lock spans the tick callbacks.
This keeps removals visible and admits newly created entities to later
phases without copying every player's full entity six times.

The simulation owner keeps the active neutral avatar mailboxes in name
order. Java movement still advances the shared revision when the list is
empty. Publishing a revision visits only those mailboxes, and failed
recipients retire after the current publication finishes. The full active
player list remains available for snapshots and admission checks.

### Parallel player attributes

At the end of each player frame, the simulation owner takes one roster
of active players. Workers read the current bodies under a shared manager
read lock. Each worker updates only its own players' collision scales and
applies health limits to active Java players. Presence-only avatars keep
their scale updates. The server finishes this work before starting the
next action. This phase uses the same worker setting as the locator,
with at least 64 records per worker. Item pickup, combat, callbacks and
packet publication retain their existing order.

### Parallel locator updates

The simulation owner snapshots each receiver's position, published view,
receive range and game mode. It captures each source, nested passengers
and icon once. Workers read this shared snapshot and own disjoint ranges
of receivers. Each receiver keeps its original connection table and its
own bounded packet queue. No worker can advance the world. The owner
waits for the entire phase before processing later changes.

`Server.SimulationWorkers` or `-simulation-workers` bounds the total
concurrency of a simulation phase, including the calling goroutine. The
default follows `GOMAXPROCS`. One forces a serial phase. Locator updates
use at least 16 receivers per lane for the full pass. Smaller groups can
run in parallel when only published view centers changed.
A running server creates workers lazily as phases grow. Each has a
single buffered invitation. Every range is claimed once, with the first
range reserved for the calling goroutine. Workers and the caller may
finish any ranges that have not started. The caller waits for all active
work and clears the reference to the phase inputs. A delayed invitation
cannot run completed work. Idle goroutines stay parked until shutdown,
bounded by the largest worker count used. Shutdown closes their channels
and joins them. Calls outside the runtime use temporary workers.

Natural spawning freezes one list of players per dimension. Each tracked
player contributes to four 16 by 16 chunk tiles. Simulation workers can
classify disjoint tiles with a minimum of four per lane. They count the
entire union of the 17 by 17 tickets and check candidate chunks and their
eight neighbors without generating terrain. Local cap checks visit only
the tile's players and require a non-spectator strictly within 128 blocks
horizontally. The simulation owner merges tiles in first-encounter order,
shuffles and applies all spawn attempts and cap updates. When there are
at least 32 players and categories eligible to spawn, pack attempts use
a per-tick spatial index of non-spectator positions. Bounding boxes in
all three dimensions reject only subtrees that cannot improve the nearest
distance. The search has no maximum radius. Small lists keep the linear
scan. `BenchmarkNearestSpawnPlayer` includes one rebuild per tick. See
`BenchmarkSpawnCandidateTiles` for a dense grid and two separated layouts.

Immediate movement and command updates
still run at the point of the original action. The periodic pass shares
input proportional to the number of sources and receivers. The persistent
connection tables can still grow with every reachable source per player.

During a wave of logins, most existing player pairs can be stationary.
With at least 32 ordinary players in one dimension and no movement
request for a pair table, remember each receiver's last settled inputs.
If all of those players remain unchanged, visit new receivers in full
and existing receivers only for the arrivals. A change to an existing
receiver or source, a removal or a still-broken link can require the
full pass. The saved inputs take linear space. Each new player can
still require a marker in every existing client and vice versa.

For an ordinary group of at least 32 Java players sharing a dimension,
the owner can reuse the last locator frame between movement packets.
For each distant pair, the last two transmitted bearings determine a
range of directions where neither viewer needs an update. Compare the
current relative position against this range. Parallel motion or motion
along the line between players can preserve both bearings. The ordinary
packet path handles the edge of the range, signed angle wrap, near-vertical
views and the transition at 332 blocks. A new view center takes effect
on the next applicable visit. Generic actions revalidate all inputs
before reuse. Changed connections, custom ranges, spectators, additional
transmitters and passenger trees can require the full path.

For a settled table the owner matches the current roster to live bodies
once, then releases the manager lock. A membership snapshot can supply
the same mapping again only when every connection was present in the
table. An additional connection outside Play prevents this shortcut.
Every pass looks up the live body again. For an ordinary player the
source and receiver share the same position, mode and UUID. Workers
read that pose once and still check custom ranges, body ownership,
phase, view center and withdrawal. Workers compare receiver and
source inputs for disjoint sets of at least 64 players. The owner waits
for every set before using the result. A match can skip the periodic
icon and source tables when no view center needs work. A new player,
additional transmitter or pending center can still require a full
frame. A change to the runtime memory limit can also prevent reuse.

Ready groups with at least eight requests and 4,096 potential
request-to-player comparisons can plan marker checks in parallel. Each
worker reads the current table and writes a separate list of peers to
revisit. The list always includes earlier readers in the same group.
The owner compares the proposed position with the accepted pose before
using a list and rechecks each candidate. Moving across columns, changing
view centers or running deferred callbacks can require a full row.
These lists hold at most one index per peer per request in a group.
Movement commits, hooks and packet order remain under one owner.

When most markers cannot change, two bits per destination identify
the bearings and block markers to check. A move inside the same
block can skip block markers. A move inside the same chunk can skip
chunk markers. The owner uses these bits when at most a third of a
row needs inspection. Other rows keep the full scan or worker plan.
Changing a connection updates both directions.

When a source enters a face-adjacent block without changing its view,
observers with the same vector marker and icon can share the encoded
update for that step. Each still changes its own position record and
pays its own outbound charge. A diagonal move, stale position, pending
view change or pair with an angular marker keeps the ordinary checks.

Distant pairs can also skip a bearing check when *every* position
within 1.25 horizontal blocks of each recorded point keeps both last
bearings valid. The relative vector can then change by at most 2.5
blocks. The check leaves this much room at the sphere, sign cut and
both angular boundaries, independently of height. Exiting either disk
runs the full row at the accepted position, updates that point and
recomputes both directions. A view change or a different packet can
still invalidate the pair. The ordinary per-pair test remains available
for rows with many moving bearings.

The optional movement table stores 32 bytes per ordered pair, or 32 MB
for 1,000 players, plus row metadata. The extra bit sets are enabled
only if budgeting 33 bytes per pair also fits, allowing for word rounding
and a shared list of candidates. The table backing arrays can use at most
one eighth of the Go runtime's soft memory limit. Set `GOMEMLIMIT` for
the process to match its share of the machine. Go defaults to no practical
limit. A larger table falls back to direct visits. This threshold only
controls this optimization. It does not cap player admission, other
allocations, network bandwidth or the number of visible pairs.

Use `go test -run '^$' -bench '^BenchmarkWaypointFrame$' -benchmem -cpu=1,2,4 -count=3 ./internal/server`
to isolate the locator phase at different populations. Compare complete
frames separately with `TestCapacityFrames` and load clients.

## Tracking and performance evidence

For ordinary grounded protocol 776 player movement, the observer tracker
sends relative position and body rotation from its last transmitted pose.
The session keeps the exact sent position. A watcher pairing before the next
update receives that position and the last-sent angles. The pending update
can then advance both the existing and newly paired watchers. Immediate
teleports and corrections establish a fresh basis for subsequent movement.
Play admission initializes the player entity's body pitch, body yaw and head
yaw from its session pose. For a restored player, owner Sync Position carries
the saved float angles. Existing and later observers receive the packed angles
in Add Entity.

The spawn encoder selects movement state with the canonical entity type.
Only the transmitted type and type-specific data use the viewer's registry.
A player without an active tracker uses live coordinates. Pairing a new
viewer at that position leaves the shared movement baseline intact.

For a supported takeoff, the player body records the effective jump impulse.
Sprint adds a horizontal impulse and Jump Boost increases the vertical
velocity. Accepted jumps record the jump statistic and charge Survival and
Adventure exhaustion once.
Protocol 776 observers receive Set Entity Motion
followed by the absolute airborne pose with the same velocity. Owner entity
queries expose the current motion. In ordinary air travel, gravity and drag
advance on the player frame even while world time is frozen. Accepted
airborne movement preserves that motion and sends relative updates from
the established observer pose. Client movement supplies the player's position.
An ordinary live teleport into clear air sends an absolute zero-velocity
position. After the destination and its neighbors are resident, player
frames advance downward motion and resolve the earlier ground flag.
The pending motion belongs to the current position and synchronization
sequence. Teleport and tracker callbacks can check residency without
generating terrain.
For an unsupported ordinary airborne pose loaded from a player file, the
opening owner Sync Position and observer Add Entity both carry zero velocity.
The admitted player tracker then advances gravity and drag from zero on the
first player frame, including while world time is frozen. The saved velocity
stays available to persistence without seeding the live tracker.
A restored pose resting on solid support also starts with zero opening
velocity. A saved grounded flag is visible in the initial observer delta.
The first player frame applies the standing vertical motion. A saved airborne
flag at the same supported height settles after downward motion begins, and
the observer tracker emits the resulting grounded absolute pose.
For a restored airborne pose above nearby support, the cold tracker checks
the downward path of the feet against contextual collision shapes. Contact
resets vertical motion and sets the ground flag while leaving the client pose
fixed. A later frame can clear the flag if the new descent falls short. The
observer cadence samples completed player frames and can skip a one-frame
contact. Accepted movement resumes the regular movement path.
A saved grounded flag over clear air appears in the opening delta and on
the first gravity frame. The first unsupported downward step clears the
flag and continues airborne motion.
An accepted supported landing carries its current travel motion until the
player frame resolves contact against the block's collision shape. The
frame settles vertical motion using the effective gravity and drag, and can
restore the grounded flag after a same-height release. The support check runs
on entry, ground-state transitions and gravity refresh. Steady grounded moves
reuse their established tracker state.
Movement counters follow the accepted movement, including Spectator
movement. Creative and Spectator players accrue zero movement exhaustion.

For groups of at least 16 play sessions, simulation workers prepare a
small collision query for each active, spawned player before ordered
player effects. The query covers five cells per axis and keeps up to
eight static obstacles extending above the base of the player's cell.
It can prove a destination clear within the interior of that volume.
The same read records full support faces at the exact foot level and
whether every cell at or above that level is dry. A player within the
dry bounds can skip water, lava and bubble contact scans. Full support
under the center of an ordinary foot box can answer the boolean
ground test. Selecting a specific surface for travel still examines all
nearby live shapes. A missed proof always takes the live path.
The worker also marks columns with four air cells from the foot layer.
Only an intact stamp and a fully covered swept box can exclude contact
with webs, bushes, lava, fire, cauldrons, powder snow or portals. The
test includes both pose dimensions and the fixed standing box for
endpoint effects. Even in air the server settles the fire counter
and clears the previous powder flag.
A possible overlap still uses the original old and new box comparisons.
Scaffolding, powder snow, moving pistons, shulker boxes, crowded geometry
and missing provider columns all keep the live path. Preparation does
not request missing terrain.

A read captures up to four chunk column counters and checks them again
at use, including after movement hooks. Each world using these reads
has 4,096 counters (32 KiB). Two columns sharing a counter can force
extra live checks. Block writes and restore invalidate affected reads,
and a region import replaces the table. Worker reads finish before
ordered gameplay changes. A stamp alone does not serialize mutations.

The pose-fit query scans entity membership under the manager read lock
after checking blocks. The collision checks read current entity fields
under gameplay ownership and release the lock when the query returns.
Four-mover TCP runs with the same observed movement cut median process
allocations from about 911 MB to 742 MB over the measured interval.

Enter-block recipe checks look up criteria by the block at the player's
feet, flooring all three coordinates even below zero. Water grants keep
the generated order. The active game advancement
registry records which blocks have a supported criterion after data-pack
replacements are loaded. Ordinary blocks skip the game advancement scan.
Blocks with a match still use the existing criterion and reward path.

Full connection scans share a list of registered sessions until a join,
replacement or disconnect. The first ordered scan sorts by connection ID.
Selectors get their own slice and each pass tests live protocol state.
An older scan may finish after a disconnect, as with the underlying
session map. It cannot restore the old membership. Visitors run without
the registration lock and can change membership themselves.

Java movement uses 64-block horizontal cells for potential observers.
The search spans the server's view distance. At a positive server cap
of two chunks or less, every client request resolves to the same cap.
A higher cap still checks the individual setting. The regular pairing predicate
still checks dimension, the individual radius, exact distance, retirement
state and delivered columns. Each moving body also visits existing viewers
outside those cells, and a moving viewer retires old distant subjects.
A reverse index lets body movement visit the paired recipients directly.
Each bound body mirrors one window of 2,048 registration numbers as
256 bytes of viewer bits. The full maps remain authoritative. Distant
registration numbers and unbound or superseded bodies use those maps.
New connections get fresh numbers even when an entity ID is reused.
The directory skips a scan of distant subjects or viewers only when it
accounts for every corresponding map entry inside the search circle.
A duplicate ID counts only at its current bound body. A mob, a missing
owner or a distant entry can still require the full reverse scan.
Absolute movement takes a single snapshot of the moving body if any
viewers are paired. The directory keeps one reusable recipient buffer
and clears its pointers after all writers finish. For a player
with 128 or more viewers the simulation workers can admit the packets to separate queues in parallel, preserving
the individual protocol and impulse order. Other bodies still check
tracking range and section rules on the owner. Use
`BenchmarkAbsolutePlayerUpdate` for 0, 12 and 1,000 paired viewers in
a directory of 1,000 connections.
The directory takes a snapshot of candidates and releases its lock before
sending packets. Registration, movement, death, reconfiguration, dimension
changes and disconnects update or clear the relevant memberships.
Each cell stores its players and horizontal positions together. Removal
fills the gap from the end of the cell and releases excess storage as a
crowd leaves. Each viewer also keeps four recent 8×8 masks of delivered
columns. Delivery, unloading and view resets update them under the same
lock as the full set. Any miss consults that set. A queued chunk alone
still grants no visibility.

For an ordinary player whose head turns during relative movement, the
tracker visits its viewers once. Each eligible viewer receives the
relative packet before the head rotation on its own bounded queue.
The owner can divide audiences of 128 or more between simulation workers
in ranges of at least 64. It waits for them before the next update.
Sleeping position and pose data can go between the two packets, so a
pending bed change keeps separate sends. The owner reuses storage for
one audience and drops the viewer references at the end of the pass.
`BenchmarkTrackedPlayerUpdate` measures packet admission and retirement
without socket writers.

Block and light updates use the queued window, which can lag behind a
player's new position. A reverse index groups 8 by 8 chunk columns into
tiles and stores one 64-bit mask per player present in the tile. The
publisher updates membership when it queues or forgets columns and
discards it on a reset or disconnect. Players still waiting for their
first publication are considered for every update. When a tile has more
than 64 candidates and covers at least half the directory, broadcasts
scan the directory directly to avoid copying a large crowd.

The sender checks the current dimension and play state after releasing
the index lock. A queued column can receive block changes. A light
update requires a delivered column with at least one missing neighbor
in the current view. The sender takes one snapshot of position and
radius, checks the nine delivery bits together and only builds a light
packet on the first matching viewer. Run `BenchmarkColumnAudience` and
`BenchmarkLightBorder` to measure these checks separately.

For 256 or more candidates the owner can divide block and section
updates into ranges of at least 128 recipients. Workers share a single
encoding per protocol profile. A failed encoding only closes viewers on
that profile. The owner still generates light on the first eligible
border and can divide the remaining viewers into ranges using the same
threshold. Each pass finishes before later sends. Each viewer retains
its own queue limits. `BenchmarkColumnPublication` compares serial and
automatic worker counts for one edit seen by 1,000 viewers. It times
admission and checks each packet count outside the timed interval.

The entity manager keeps a separate set of bodies without attached Java
sessions, including neutral avatars. Movement still checks these bodies.
Unbound player registrations use a full lookup of live session positions.
The tracking microbenchmark below measures that fallback against a previous
scan. `TestCapacityFrames` exercises the indexed Java path. World read
and chunk encoding benchmarks measure separate costs. Run them with the
supported Go toolchain.

```sh
go test ./internal/server -run '^$' -bench 'Benchmark(RetrackSession|TrackingWorldRead|TrackingChunkEncoding)$' -benchmem -benchtime=300ms -count=3
```

A historical Linux/amd64 Go 1.27.3 sample at the `6e28441` foundation,
on an AMD EPYC 9V74 with
`GOMAXPROCS=5` and concurrent development load, produced these
three-sample medians:

| Entities / players | Previous scan | Pass-local lookup | Previous bytes / allocations | Lookup bytes / allocations |
| --- | ---: | ---: | ---: | ---: |
| 128 / 8 | 76.9 µs | 26.5 µs | 40,064 / 9 | 1,152 / 1 |
| 1,024 / 64 | 1.965 ms | 0.380 ms | 320,768 / 65 | 13,928 / 10 |
| 8,192 / 256 | 44.38 ms | 1.438 ms | 1,310,720 / 257 | 84,392 / 14 |

The world-read sample median was 984 ns, 128 bytes and one allocation.
The chunk-encoding sample median was 4.40 ms for an 11,380-byte packet;
allocation counts varied across samples. Scheduling contention produced
wide timing variation, so these measurements are illustrative and should
be repeated on an idle machine before comparing small changes. Synthetic
state, stable pairings and no sockets or concurrent tick load do not
establish player capacity, sustained TPS or production tail latency.

The canonical block handle increases state storage from two to four bytes.
A 16×384×16 destination grows from 196,608 to 393,216 bytes. With unchanged
block-column routing, the same FillBox fixture's allocated bytes grew from
about 215,600 to 423,200 bytes per call; sampled median time was 0.784 versus
0.849 ms. These measurements include worker-response allocation and exclude
the preallocated destination. A chunk-aligned routing experiment increased
the single-chunk median to 3.706 ms and was reverted; storage remains routed
by block-column coordinates.

On provider-backed terrain, each shard's bulk column read resolves an immutable
base chunk only when an unoverridden block needs it. The operation reuses that
pointer for subsequent reads in the same chunk. Edits, including explicit air,
still take priority. Concurrent scalar and bulk lookups share the existing
base-cache publication path, and the bulk read releases its local reference
when the shard operation ends.

Each shard can retain one bulk-read response buffer of up to 256 KiB. A
worker fills its own contiguous response. The caller copies the results
into the existing X-fastest layout before returning the buffer to its
shard. Concurrent requests hold separate responses. A dedicated lock guards
only the spare buffer, and shutdown clears it after the worker exits.

An earlier `BenchmarkProvidedFillBox` comparison of warm immutable terrain
and sparse edits used baseline `acbd9cb`. Five alternating samples use eight
world shards, a preallocated destination and Go 1.27.3 on Linux/amd64 (AMD
EPYC 9V74, four-core quota). The table reports median milliseconds per read.

| Full-height columns | One core, baseline → cached chunk lookup | Four cores, baseline → cached chunk lookup | Allocations per read |
| --- | ---: | ---: | ---: |
| One 16×16 chunk | 2.120 → 0.736 | 1.412 → 0.631 | 93 on both revisions |
| Four 16×16 chunks | 9.876 → 4.127 | 4.822 → 2.585 | 109 on both revisions |

In the one-core profile, base-cache entry lookups accounted for 580 of 840 ms
of baseline CPU samples and received no samples with the cached chunk lookup. The flat
world controls had overlapping ranges. Reproduction commands and generated End
TCP results are in [GOAL.md](GOAL.md#slice--generated-end-window-and-bulk-terrain-reads-2026-12-02).

For the later buffer comparison against `896d3ae`, four-core, one-chunk
provider reads fell from 297,524 to 13,796 bytes allocated per call and
median time fell from 404 to 355 microseconds. Four moving clients
maintained a median 20.01 TPS with 33% less allocated memory. Cold joins
allocated about 11.5% less at both core settings. The one-core cohort's
median observer p95 rose from 223 to 248 milliseconds. Full terrain
digests, warm readbacks and resource measurements are recorded in
[GOAL.md](GOAL.md#slice--reuse-shard-buffers-for-bulk-terrain-reads-2026-12-04).

Biome zoom shares the first coordinate salt round across the eight candidate
corners. Each high neighbor adds one to the corresponding low result with
signed wraparound. The remaining random calculations, floating-point order
and tie handling stay local to each corner. Four-core cold joins reproduced
the same generated columns with median readiness of 31.92 seconds, compared
with 32.25 seconds at the pinned baseline.

Final four-byte snapshot benchmarks, using a mixed-block fixture with skylight
disabled, measured these three-sample medians at 200 ms per sample:

| Operation | Elapsed per operation | Allocated bytes | Allocations |
| --- | ---: | ---: | ---: |
| Capture on owner | 0.981 ms | 816,777 | 106 |
| Encode detached snapshot | 0.384 ms | 90,816 | 1,021 |
| Capture and submit on owner | 0.978 ms | measured without worker completion | measured without worker completion |
| Capture and encode synchronously | 1.491 ms | 907,566 | 1,127 |

Capture-and-submit owner elapsed time was about 34% below synchronous work
in this fixture. It excludes completion wait and does not establish lower
total CPU, client latency, sustained TPS or player capacity. Cold lighting
materialization remains owner-side. The single-valued palette fast path is
an independent encoding allocation/CPU improvement. Reproduce with:

```sh
go test ./internal/server -run '^$' -bench '^BenchmarkChunkSnapshot$' -benchmem -benchtime=200ms -count=3
go test ./internal/world -run '^$' -bench '^BenchmarkChunkRouting' -benchmem -benchtime=300ms -count=3
```

Fresh skylight columns now share one detached full-column read when preparing
random-tick flags, non-air counts and sky tops. The three predicates remain
independent, and repeated canonical states share classification only within
that analysis. Publication fills absent entries while preserving existing
incremental light values. Warm columns and section-local flag invalidation
retain their existing paths; skylight-disabled dimensions still prepare flags
alone. This adds no halo preparation, light-flood concurrency or persistent
cache, and does not add invalidation for raw `World.Restore` calls that bypass
the existing light-write pipeline. Preparation and light materialization still
run synchronously under simulation ownership.

Cold facts scans reuse a private `World.FillBox` destination under the
dimension's existing `lightMu`. Each dimension lazily retains at most
384 KiB, the size of one built-in Overworld column. The world read
overwrites the destination on each scan. Published counts, tops and flags
own their storage and remain valid after the next scan. The
[cold join comparison](GOAL.md#slice--reuse-the-cold-column-facts-destination-2026-12-04)
records allocations, readiness and observer latency at one and four cores.

The matching before/after harness is
`internal/server/column_preparation_bench_test.go`, SHA-256
`d4787091a42c78a82d6dbacb3abf5d384d30336c2e30b81d438251f4e60d5ff3`.
The baseline is a clean archive of `ab791d032a4e6b1ca5864c44b5405fde676f96e4`
with only that benchmark added. Sequential five-sample runs used Linux/amd64,
Go 1.27.3, AMD EPYC 9V74 and `GOMAXPROCS=5`, at 200 ms per sample. Both use the
same flat world with a fixed 64-cell stone/grass/glass/water canopy and eight
world shards. Cold resets dimension and section caches over that immutable
world, excluding worker construction and package codec initialization. The
materialization control shares precomputed immutable neighboring count/top
facts so its excluded setup does not dominate benchmark calibration.

| Operation | Baseline median (range) | Fused median (range) | Baseline bytes / allocations | Fused bytes / allocations |
| --- | ---: | ---: | ---: | ---: |
| Cold column facts | 9.355 ms (9.099–10.793) | 0.951 ms (0.888–1.076) | 2,371,012 / 2,438 | 822,029 / 111 |
| Warm column facts | 834 ns (789–883) | 815 ns (789–837) | 0 / 0 | 0 / 0 |
| One invalidated flag section | 142 µs (121–175) | 103 µs (101–123) | 30,512 / 93 | 30,512 / 93 |
| Cold sky tops alone | 6.138 ms (5.700–7.832) | 5.225 ms (4.970–5.325) | 817,717 / 97 | 817,714 / 97 |
| Cold non-air counts alone | 1.531 ms (1.284–3.414) | 0.952 ms (0.908–1.061) | 817,817 / 103 | 817,816 / 103 |
| Sky materialization, facts warm | 1.592 ms (1.523–1.680) | 1.550 ms (1.533–1.750) | 270,320 / 1,063 | 270,320 / 1,063 |
| Cold skylight window and opening batch | 1.333 s (1.215–2.891) | 0.834 s (0.814–0.846) | 331,396,912 / 183,821 | 253,638,888 / 68,969 |
| Warm skylight window and opening batch | 12.613 ms (10.786–46.487) | 11.831 ms (10.898–14.654) | 8,190,824 / 5,851 | 8,190,826 / 5,851 |
| Cold skyless window and opening batch | 133.175 ms (127.135–145.938) | 130.254 ms (123.543–146.407) | 45,151,088 / 115,918 | 45,150,752 / 115,915 |
| Warm skyless window and opening batch | 11.909 ms (11.504–12.510) | 11.606 ms (10.955–13.024) | 7,835,287 / 5,734 | 7,835,282 / 5,734 |

The window fixture uses radius 2: enumeration and synchronous preparation of
the 49 fresh view columns and existing light margin, followed by capture,
completed synchronous encoding and outbound admission of the nine-column
opening batch. It excludes socket delivery, encoder workers, concurrent ticks
and the remaining paced batches. Both versions emit exactly 86,024 opening
chunk-body bytes with skylight and 30,602 without it. The cold skylight median
fell about 37.5%, with about 23.5% fewer allocated bytes and 62.5% fewer
allocations in this fixture. Unchanged skyline/count-only control code and
wide overlapping warm/skyless ranges expose scheduling variation; their timing
differences are not additional optimization claims. These are bounded operation
measurements, not sustained TPS, client latency or player-capacity evidence.

```sh
GOMAXPROCS=5 go test ./internal/server -run '^$' -bench '^(BenchmarkColumnPreparation|BenchmarkSendWindowPreparation)$' -benchmem -benchtime=200ms -count=5
```

Initial Java join preparation now trades longer cold-join readiness for shorter
observer delays in a measured two-observer fixture. One runtime scheduler owns
at most 32 reserved/building/queued/running jobs and runs independently of the
game tick, including while frozen. Jobs rotate after complete owner actions;
there is no parallel simulation, mid-action unlock or preemption of plugin
callbacks. Each column initialization and its flood remain atomic, while valid
initialization light marks can reach existing viewers earlier between units or
in different batches; final canonical light and block state remain authoritative.
Plans use the admitted client radius, at most 32. Their two coordinate
slice capacities total at most 9,530 entries, or 152,480 bytes on a 64-bit host,
plus a temporary 5,041-byte deduplication grid. This bounds scheduler coordinate
storage, not total heap; allocator overhead, receipts, callers and cache contents
are separate. Completion releases plan arrays before signaling its receipt.

Preparation captures only destination routing facts, without restoring session
state or creating an entity. Final ownership rechecks destination, view radius,
dimension and incarnation before the existing atomic join transaction. Changes
permit at most three replans after the initial plan. Final admission retains
ordinary cache rechecks and can refill facts invalidated during preparation.
Saturation, invalid targets,
exhausted replanning and known cancellation close the connection without adding
an invented pre-Join packet. Host/session/runtime cancellation stops between
whole units; a running unit retains its slot until it finishes. Remote peer EOF
is still detected only when the existing packet reader resumes. Shutdown joins
the scheduler before retiring world workers. Native world/player files, owned
command/disconnect saves and other long actions retain synchronous behavior;
public compact saves and live-window preparation are described separately below.

The recorded TCP measurements used
`tests/blackbox/cold_join_responsiveness_test.go`, SHA-256
`b529308fcde7e4fbbc912c1134f1cfec366a2c446850a6565c76318f812b5272`.
The measured version is available in `1092545`. The current fixture reads the
initial cache centers from the observers' actual Play packets.
Its baseline is a clean archive of
`b4e3e692e0ed3d492a60bf67deded1dbad4e6b3a` with only that file added.
Five sequential baseline and five optimized runs used the same flat world,
radius 2, initially ready 775/776 observers, a distant untouched world spawn,
and new 776 cold/warm joiners. Observers issue one token request at a time with
20 ms pacing. The first 775 request also edits one stone cell; that separately
labeled mutation/fence is excluded from token quantiles. Timings include socket
transport, command processing, ticks, decoding and client scheduling. Raw start,
end and readiness timestamps are retained; quantiles below use nearest rank on
pooled token-only samples across the five runs.

| Operation | Baseline | Scheduled preparation |
| --- | ---: | ---: |
| Cold full-49-column readiness median (range) | 865.5 ms (861.9–884.1) | 992.5 ms (980.0–1,052.6) |
| Warm full-49-column readiness median (range) | 61.0 ms (59.4–72.9) | 60.8 ms (53.4–65.6) |
| Cold 775 token count / completed before readiness | 9 / 9 | 175 / 172 |
| Cold 775 token p50 / p95 / maximum | 743.4 / 821.5 / 821.5 ms | 5.66 / 16.24 / 45.68 ms |
| Cold 776 token count / completed before readiness | 14 / 14 | 183 / 181 |
| Cold 776 token p50 / p95 / maximum | 39.79 / 821.59 / 821.59 ms | 5.33 / 30.11 / 45.68 ms |
| Warm 775 token count / p95 / maximum | 11 / 44.44 / 44.44 ms | 11 / 39.24 / 39.24 ms |
| Warm 776 token count / p95 / maximum | 11 / 44.51 / 44.51 ms | 11 / 39.66 / 39.66 ms |

Cold readiness increased about 14.7% while substantially more observer work
completed. This is a responsiveness tradeoff, not a preparation-speed result.
One outstanding request means baseline stalls yield fewer samples, so this is
not a fixed offered-rate capacity test. Warm ranges overlap. The separate
mutation/fence median is 38.01 versus 40.14 ms, with ranges 35.32–41.23 versus
34.57–41.04 ms. Both protocols independently verify final block/heightmap/light
contents and the required bootstrap order. Deterministic tests separately prove
real public avatar movement and block edits complete while preparation remains
unfinished; the timing harness alone does not prove the exact overlap point.

The optimized-only quantum benchmark uses
`internal/server/join_preparation_bench_test.go`, SHA-256
`950293380e9f4bc662e3436dcaffd00d040a8e3b70cf7b36a3835b493c94b9c1`.
It has no observer, sockets, ticks or pending deferred work. Three 100 ms samples
of the same mixed-canopy radius-2 fixture perform 49 facts units, 121 whole light
units and one completion turn. Total preparation median is 854.6 ms
(828.4–873.2). Work timing begins after ownership acquisition and ends at the
helper return: observed maxima are 4.628 ms for facts and 16.622 ms for light.
Complete uncontended turn wall time additionally includes acquisition and the
empty deferred-action/stream-flush boundary; maxima are 4.630 and 16.627 ms.
These are separate measurements, neither a contended owner-hold nor tick bound.
Whole light floods, callbacks and other actions can still exceed these samples.

Actual warm scheduler reservation/submission/worker completion takes a median
45.54 µs (44.58–47.93), 288 bytes and two allocations. Plan construction is
separate: radius 2 takes 6.237 µs and 3,160 bytes/six allocations; radius 32 takes
0.771 ms and 161,112 bytes/six allocations. These measure added components,
not the total warm-join overhead. All measurements used Linux/amd64 Go 1.27.3,
AMD EPYC 9V74, `GOMAXPROCS=5` and archive-compatible `GOFLAGS=-buildvcs=false`.
They establish no hard latency guarantee, sustained TPS or player-capacity claim.

```sh
MCGO_COLD_JOIN_REPORT=/tmp/join-probes.jsonl GOMAXPROCS=5 go test ./tests/blackbox -run '^TestColdJoinResponsiveness$' -count=5 -timeout=5m -v
GOMAXPROCS=5 go test ./internal/server -run '^$' -bench '^BenchmarkJoinPreparation(Quantum|WarmAdmission|Plan)$' -benchmem -benchtime=100ms -count=3
```

## Live window preparation

Java chunk windows derive their center from the containing blocks of the
player's X and Z position, including just below a negative chunk boundary.
Initial preparation uses the saved pose or stored spawn suggestion. For a
fresh player, the advertised Play center follows the selected physical column.

Already admitted Java players share the initial-join preparation scheduler and
its global limit of 32 reserved/building/queued/running jobs. Movement, teleport,
respawn and dimension-change transactions commit their existing pose and control
packets atomically, then stage a detached desired window. A replacement
window normally waits for preparation to finish. Tick and acknowledgement
pumps pause the old pending queue without spending its batch credits.

After a dimension reset, a 776 player arriving inside a resident Nether
forced loading area can receive its columns on the first connection tick.
The queue takes up to 64 nearest columns within one chunk of a forced
ticket and requires each column and its eight neighbors to be resident.
This dimension has no skylight. Random tick flags can fill on demand.
The scheduler skips the queued columns and prepares the rest. Batch
credit and encoder reservations still apply. A reset clears the queue and
a retarget closes early streaming before pruning the old window.
Already admitted asynchronous chunk futures retain their FIFO positions.

Each session retains one job and its latest scalar target. A generation changes
for target changes, reset and retirement, so an A-to-B-to-A sequence cannot
publish the first A plan. Retargeting retains its existing reservation and
releases old coordinate arrays before building replacements. Reset invalidates
the target while retaining that slot for a replacement in the same owned
transaction; retirement cancels it. An identical already published target
can pump pending chunks directly. Its last completed publication pruned the
queue. A partial opening or retarget retains the live job, and reset clears
the target even when the next window will have identical coordinates.
`BenchmarkPublishedWindow` compares the completed path with a fresh prune at
view distances 2, 10 and 32. Saturation closes only the requesting recipient
and has no synchronous cold fallback.

Ordinary turns check at most 64 warm entries and perform at most one complete
cold facts-column scan or light initialization/flood. Final metadata checks may
visit the entire bounded plan, refill at most one invalidated facts column and
yield again. Continual edits can delay completion. The final owned transaction
revalidates the session incarnation, dimension and generation before publishing
the replacement tracking set. Terminal live scheduler bookkeeping retires the
reservation before deferred actions run, so a successor staged at that boundary
can reserve its own job. Running
cancellation retains its quota until the whole unit returns; shutdown joins the
shared worker before world workers retire.

Publication drops pending columns outside the replacement window and queues
Forget Level Chunk for streamed columns that left it before pumping a destination
batch. Still-needed pending columns retain their FIFO order. The 775 and 776
wire comparisons cover one-column movement and disjoint teleports at view
distance two. New-dimension entities remain gated on delivered chunks. Whole
light floods, metadata scans, final snapshot capture, plugin callbacks and
unrelated gameplay work have no hard
deadline; simulation remains serial and cache preparation remains owner work.

The recorded TCP measurements used
`tests/blackbox/live_window_responsiveness_test.go`, SHA-256
`c41f3b7d7c5265e54c79488dad7ffe9be6ab16c59bacb04f902f1c87601178b4`.
The measured version is available in `1092545`. The current fixture reads
each observer's initial cache center from Play.
The baseline is a clean archive of
`d837805394d025626654fa07e26b9d87e5884fce` with only that test added.
Five sequential fresh-server runs per implementation use ready 775/776
observers and a ready 776 mover, radius two and an untouched destination at
chunk center (100, 100). Each observer issues one token request at a time and
waits 20 ms after each response. Readiness requires 49 unique independently
decoded chunks and the final acknowledged batch completion. A complete return
to center (0, 0), outside measurement, precedes the warm repeat to (100, 100);
that repeat also checks canonical center section, heightmap and light equality.
Timings include TCP, commands, ticks, decoding and client scheduling. Raw probe
start/end/readiness timestamps include responses completed beyond readiness.
Quantiles use nearest rank on pooled samples across the five runs.

| Operation | Baseline | Cooperative live preparation |
| --- | ---: | ---: |
| Cold full-window readiness median (range) | 904.13 ms (813.31–1,003.39) | 988.39 ms (923.25–994.66) |
| Cold 775 token count / completed before readiness | 7 / 7 | 179 / 178 |
| Cold 775 token p50 / p95 / maximum | 811.30 / 964.73 / 964.73 ms | 5.40 / 16.87 / 60.16 ms |
| Cold 776 token count / completed before readiness | 7 / 6 | 178 / 177 |
| Cold 776 token p50 / p95 / maximum | 811.24 / 972.87 / 972.87 ms | 5.68 / 18.16 / 60.00 ms |
| Warm full-window readiness median (range) | 62.44 ms (54.58–108.95) | 56.21 ms (53.94–75.12) |
| Warm 775 token count / p50 / p95 / maximum | 6 / 53.31 / 108.16 / 108.16 ms | 8 / 24.44 / 74.35 / 74.35 ms |
| Warm 776 token count / p50 / p95 / maximum | 5 / 59.96 / 108.23 / 108.23 ms | 8 / 24.02 / 74.30 / 74.30 ms |

Cold readiness grows about 9.3% while more observer work completes. This is a
responsiveness tradeoff, not faster preparation. One outstanding request yields
fewer baseline samples during stalls, so these are not fixed offered-rate
capacity measurements. Warm ranges overlap and sample counts are small; no warm
speed improvement is established. The TCP fixture does not measure allocation
bytes or prove exact overlap with a particular preparation unit; deterministic
tests separately pin that ownership handoff. These Linux/amd64 measurements use
Go 1.27.3, AMD EPYC 9V74, `GOMAXPROCS=5` and `GOFLAGS=-buildvcs=false`. Raw logs,
reports and immutable baseline exports remain outside the repository.

```sh
MCGO_LIVE_WINDOW_REPORT=/tmp/live-probes.jsonl GOMAXPROCS=5 GOFLAGS=-buildvcs=false go test ./tests/blackbox -run '^TestLiveWindowResponsiveness$' -count=5 -timeout=5m -v
```

## Compact world saves

Public `SaveWorld` in compact `WorldPath` mode captures all dimensions' block
overrides under the simulation owner, retaining only private override maps,
immutable catalogs and detached destination paths. Canonical version-two
conversion, sorting, JSON encoding and file writes run outside ownership. The
public call still waits for its own write result; returning success means the
file writes returned successfully, without an fsync or crash-atomic guarantee.
An accepted save represents its capture point, so later gameplay edits belong
to a later save.

Each runtime admits one unfinished compact snapshot/write job, reserving it
before copying any overrides. Other public callers wait outside ownership
without capturing another snapshot, then recheck shutdown and capture their
own state when admitted. This bounds admitted jobs, not bytes: capture and
retained maps still cost O(total overrides), and serialization creates further
temporary output. Capture itself can pause gameplay. A worker reads no live
world, dimension or session and never needs the simulation owner to finish.

Compact `/save-all` uses the same ordered writer, waits for any previously
submitted job, then captures and waits for its own save under ownership. Its
wait can still block gameplay. Shutdown rejects unadmitted compact saves and
drains an accepted receipt before world workers retire, without starting an
independent compact save. Separate runtimes or other processes writing the same
paths have no new coordination contract.

Native `WorldDir` saves retain precedence and use detached captures described
below. Owned disconnect data saves remain blocking;
the public `SaveServerData` path is described below. The CLI still calls
`SaveWorld` and `SaveServerData` separately; there is no atomic snapshot or commit across those
stores or across dimension files. Its periodic timer still does not consult
the existing `/save-off` state. Native player-file errors retain their existing
recording/propagation behavior. Shutdown adds no independent autosave.

The recorded API and TCP measurements used
`tests/blackbox/compact_save_responsiveness_test.go`, SHA-256
`0ebafbc3fd1a5b97618f438e76044cba20d0aa86f7832e645b2df187dd6acbe6`.
The measured version is available in `1092545`. The current fixture uses
Adventure to keep both observers at the origin during setup.
Its baseline is clean archive `d31459f6ea9a8b8ef468c300b04f95e39d93b47f`
with only that test added. Five sequential runs per implementation load a fixed
canonical-v2 fixture: 262,144 overrides, split 131,072 overworld and 65,536 each
nether/end, totaling 15,532,104 bytes. Entries use stone, dirt, glass and
`oak_log[axis=y]` at distant coordinates, with reversed input order. Public
runtime startup, loading, complete 49-column readiness on both 775/776
observers, token fences and a garbage collection precede measurement. There is
no injected writer delay. Each observer issues one token at a time and paces
20 ms after responses while the host calls public `SaveWorld`.

API timing ends when `SaveWorld` returns. Every saved row is then checked for
version, count, coordinate, canonical state, uniqueness and x/y/z order. Both
implementations produce identical file hashes in every included run. The
overworld output SHA-256 is
`03fa1403c04e90afb4c0823d9c2af5ae0225cbacc64c3875c901a94e422dafae`;
nether/end are each
`c2ab46fe99d553d51fc099e72b101f6e8e266b30682c865226c493d0946131be`.
The input SHA-256 values are
`3a5e78a96f223045b9242da541680f554c92c0118edc037be67c9249dfb63ce3`
and `ac0a3dc2085ed706fada8928dc6ee59c1a38e0a1aa603739d3601cead3434b8d`.
Raw call/API-completion and observer start/end timestamps retain responses
completed beyond API return; quantiles use nearest rank on pooled samples.

| Operation | Baseline | Detached public compact save |
| --- | ---: | ---: |
| API completion median (range) | 234.643 ms (200.975–293.542) | 215.295 ms (206.071–221.390) |
| 775 token count / completed before API return | 5 / 0 | 39 / 39 |
| 775 token p50 / p95 / maximum | 235.013 / 293.814 / 293.814 ms | 0.213 / 68.012 / 70.060 ms |
| 776 token count / completed before API return | 5 / 0 | 40 / 40 |
| 776 token p50 / p95 / maximum | 235.003 / 293.789 / 293.789 ms | 0.230 / 67.741 / 70.047 ms |
| 775 first-response median (range) | 235.013 ms (201.501–293.814) | 67.753 ms (53.133–70.060) |
| 776 first-response median (range) | 235.003 ms (201.465–293.789) | 67.741 ms (53.029–70.047) |

Observer work completes before the public save returns. The first response
still waits roughly 53–70 ms here, including capture, contention, transport and
client scheduling; it does not isolate or bound owner hold. API completion
ranges overlap, establishing no serialization or disk-speed improvement. One
outstanding request yields fewer baseline samples during stalls, so this is
not a fixed offered-rate capacity test. Filesystem/page-cache, CPU and GC
effects are included; there is no fsync operation or memory improvement claim.
The measurements use Linux/amd64 Go 1.27.3, AMD EPYC 9V74, `GOMAXPROCS=5` and
`GOFLAGS=-buildvcs=false`. Raw logs, reports and baseline exports remain outside
the repository. Race-instrumented runs establish functionality separately.

```sh
MCGO_COMPACT_SAVE_REPORT=/tmp/save-probes.jsonl GOMAXPROCS=5 GOFLAGS=-buildvcs=false go test ./tests/blackbox -run '^TestCompactSaveResponsiveness$' -count=5 -timeout=10m -v
```

## Native world saves

The default spawn in `level.dat` carries a dimension, block position and two
float32 angles. The native save captures these values together under the
spawn lock. `/setworldspawn` uses the executing command dimension. A change
to any field broadcasts the stored record.
Join preparation and admission use the spawn dimension for new players and
the player's saved dimension and position for returning players. When admitting
a fresh Overworld player, the simulation owner resolves the physical position
from standable terrain near the stored column. The surface search reads one copied
column at a time into reusable scratch space. Outside Adventure, the floored
distance to the nearest border edge limits `minecraft:respawn_radius`. A
distance of one block or less forces a one-block search. An exhausted search
and Adventure both resolve height in the stored column. Admission uses a
returning player's explicit saved pose when present. In the warm, exhausted
25-column benchmark, the reusable buffer reduced bytes allocated per search
by about 42 percent at both CPU settings. The goal log records the samples
and reproduction commands.

The generated Overworld handoff fixture joins a distant cold window, then
checks the same player pose and both terrain edits in the native copies
and initial streams. The compact record that seeds the pose stays outside
the copied world.

The simulation owner keeps a separate effective default spawn record for
the Set Default Spawn Position packet on Join, death respawn and End return.
The stored dimension and angles carry through. A stored block on the minimum
border edge is inside. One on the maximum edge is outside. An outside record uses
the containing block of the border center at the `MOTION_BLOCKING` height.
The height read uses FULL ticket coverage and existing terrain. A missing
column contributes the dimension's minimum Y without a generation request.
The owner refreshes the record at startup, after a changed `/setworldspawn`,
before advancing a world tick's border, and on the player cadence when the
world is frozen. Border edits alone send no spawn packet to existing clients.

Death without a personal spawn searches for a physical position from the
effective default spawn and uses that record's dimension and rotation. Fresh
join searches start from the stored coordinates. Same-dimension and
cross-dimension deaths both send abilities, Respawn with a zero data-kept
mask, an absolute position sync, Default Spawn, difficulty and experience.
The level information group follows with the destination border, full clock
state, a second Default Spawn, weather when applicable, the chunk loading
event and tick state. Join shares that level information group. Cross-dimension
death uses the existing tracking and chunk-window transition. Travel uses its
own arrival fields, relative movement rules and destination advancement trigger.

End return without a loaded personal destination uses the same effective
default search. A removed non-forced Nether anchor triggers the missing-spawn
event on both exits. The first credits return clears the player's saved point.
A cold player decodes `seenCredits` as a numeric byte before approaching a
portal. A zero byte selects the credits event. A nonzero byte selects direct
portal return. The player file stores that flag as a byte.
A later portal exit keeps the record. Closing the first credits sends
Abilities, Respawn with data-kept mask 1 and cooldown zero, an absolute
Sync Position, Default Spawn,
difficulty and experience. The level information group carries the second
Default Spawn. A later cross-dimension exit sends Respawn with mask 3 and
cooldown 10, difficulty, absolute Sync Position, Abilities and the level
information group. Both send health followed by the retained experience
after level synchronization. A later exit to the current dimension uses
the ordinary teleport path with the resolved angles and keeps terrain
readiness, so movement can resume after teleport acknowledgment alone.
If the chunk center
changes, the measured exit sends Sync Position followed by the new center.
Physical End entry and later exits set the player portal cooldown. The player
frame refreshes a positive cooldown during portal contact and decrements it
when the player is clear. The same session value backs live player NBT and the
saved integer `PortalCooldown`. The first credits return clears it.
The cross-dimension fixture verifies those fields through two physical
entries, the first credits return and a later portal exit to the Overworld.
An ordinary dimension transfer holds cooldown decay until the current
position teleport is confirmed. A confirmation for an earlier teleport
leaves the hold active. The matching confirmation resumes the countdown
independently of Player Loaded. In-dimension teleports leave the transfer
state alone.
Ordinary dimension transfers encode the active session cooldown in Respawn.
Portal entry sets the cooldown before the transfer. A command teleport uses
the existing value. Death respawn clears the old body's cooldown, matching the
zero in Respawn, live player NBT and the next player save.
For an ordinary forced personal point, both
routes use the same feet and head clearance and arrival offset as death.
An obstructed point uses the effective default. The first credits return
clears the point and emits the missing-spawn event between Abilities and
Respawn. Later portal travel keeps the point and sends the event before
dimension transfer. An intact Overworld bed uses the shared stand-up search
and faces the bed at zero pitch. Charged Nether anchors and forced empty
anchors use the shared stand-up search and facing calculation. Both End
routes retain the charge and omit anchor sounds. A removed bed or depleted
non-forced anchor follows the fallback and record-retention rules for an
obstructed forced point. After anchor removal, a forced record can use the
generic landing and saved angles when clearance permits. The complete
credits and post-arrival lifecycle still need coverage.

The new body retains experience and personal Score when `minecraft:keep_inventory` applies or
the player was a spectator. Otherwise, the dying player drops seven XP per
level up to 100 and the respawn packet reports the new body's zero experience.
Post-health XP refresh, permission and command refresh, and the exact ordering
of the remaining inventory and tracking packets need separate coverage.

An ordinary forced personal point checks its feet and head states. The check
uses legacy solidity and the block's liquid flag. Signs, banners and pressure
plates have their own acceptance rule. A valid point uses offsets
`(0.5, 0.1, 0.5)` and the saved angles, including outside the border. A rejected
point in a known dimension clears the personal record and emits the missing
spawn event between Abilities and Respawn, then uses the effective default
spawn. An unregistered dimension uses the same default arrival and keeps the
original personal record.

A usable Overworld bed records its head position and the player's click-time
angles before the sleep window check. Registration requires sleeping reach
to either half. Neither overhead cell may suffocate the player. A repeat
interaction updates the angles and suppresses the spawn confirmation when the
dimension and position match. The native codec omits the false forced flag.
On death the bed stand-up search takes precedence. The arrival turns toward
the bed with zero pitch. Additional bed terrain cases need separate coverage.

The default interaction with a charged Nether anchor stores zero rotation
and leaves an existing record at the same position intact. An anchor death
arrival checks the ring at anchor height, one block below and one above, then
the cell directly above. The strict pass precedes the relaxed danger pass.
Both require the standing box to fit inside the border. The shared floor
calculation uses measured collision tops for panes and iron bars. An accepted
ordinary arrival spends one charge. Forced arrivals preserve the charge count
and can use an empty anchor. The anchor check and mutation run on the
simulation owner. After synchronization, the returning player alone receives
the deplete sound from the anchor's integer coordinates.

The `difficulty_settings` compound in `level.dat` stores the difficulty name,
lock flag and hardcore flag. A fresh world starts from server properties,
with `hardcore=true` selecting Hard. A native world restores its saved
settings before sending Join Game and Change Difficulty. The native save
captures them under the rules lock and writes both flags as NBT bytes.
Live difficulty updates apply the hardcore Hard setting under the same lock
before publishing the effective value to players.
Play difficulty requests honor the difficulty lock. Both lock changes and
accepted difficulty changes publish the current state to Play recipients.
In a hardcore world, a death respawn sends the replacement's Respawn and
Sync Position with its prior mode. The owner then receives Spectator
abilities and the mode event before the restored vitals. The Player Info
update publishes the mode to the owner and the other Play recipients.

Native 26.2 weather uses one world-root `data/minecraft/weather.dat`. The
successful startup path restores its three signed integer timers and two
flags before admission. The server initializes the visible rain intensity
from the rain flag and the thunder intensity from both flags. The detached
native save captures the timers and flags together under simulation ownership.
The worker replaces the complete weather file atomically. The live frame
continues to interpolate weather intensity independently of the saved timers.

On startup, a native 26.2 world restores `data/minecraft/world_border.dat` from
each dimension's directory. The protocol 776 join sends that dimension's border.
Native saves capture a value copy under simulation ownership and write it with
each dimension's other artifacts. Center, diameter, lerp target and
damage settings use NBT doubles. Warning duration uses an NBT int and wire
VarInt in ticks, with a 300-tick default. A saved stationary border has a zero
NBT long duration and equal size and target.

The simulation owner advances moving borders once per admitted game tick,
before world age increments. Each border caches its current diameter and
holds the original segment and remaining ticks. Initialize Border and the
detached save snapshot read that same state. The spawn search uses the
previous tick's diameter while the border is moving and the exact target
at completion. Reloading starts a new segment at the saved diameter for the
saved remainder. A timed `add` adds its delta
to the current diameter and extends the existing remainder. An untimed `add`
applies its result immediately. Completion replaces the moving border with
its exact target. `/worldborder get` rounds the display and command result
to a whole block.

Border commands use the active command frame's dimension and origin. An
`execute in` transform applies before a relative center is resolved. The
center and size changes fan out to clients in the selected dimension.
Scheduled cross-dimension order, collision interpolation, full chunk-ticket
lifecycle, personal End-return validation, non-Overworld spawn
search, and older warning-time migration remain open.
The fresh-player fixture pins the border geometry on the observed game tick.
Native capture at the start of asynchronous spawn preparation still needs a
probe with a border update during preparation.

Native player and SavedData files reuse gzip writer workspaces. Each operation
keeps its own NBT and compressed buffers. The writer releases the output buffer
before returning to the pool, and the native save worker retains the existing
snapshot ownership and file write order.

Filled maps use a server-owned store shared by all dimensions. Startup reads
the allocation index and records in `data/minecraft/maps`. Existing numeric
filenames also set a lower bound on the next map ID. A save captures the dirty
records under simulation ownership, then the worker atomically replaces each
record and the index before writing captured player inventories. A successful
save retires only allocations included in its snapshot. Locking a map carries
over its colors and banner markers. Scaling it aligns the new center to the
larger grid and starts with a blank color array.

Each connection samples its 46 inventory slots at the ordered player
frame boundary. An exclusive inventory lock advances a revision under
that same lock. The owner reuses a valid snapshot at an equal revision.
A later writer causes an exact slot comparison, so cursor activity or
reverting an edit before the sample cannot fire a false advancement.
Live slot mutations must hold the exclusive lock. Selecting a hand and
updating held maps still run independently of the revision.

A new viewer receives only the occupied equipment slots of a player.
The pairing encoder reads the selected hand and the seven other slots
under the inventory read lock and writes directly to detached packet
bytes. Later updates can also transmit empty slots to clear equipment.

Equipment uses a separate, in-place comparison. All visible slots must
agree with the last broadcast, and the held item and armor must agree
with the modifier inputs of the current body. This avoids constructing
several large stack copies when the slots are unchanged. A new body
rebuilds its attributes. Soul Speed still follows the player's location
and pending attribute updates still reach the appropriate viewers.

During admitted player frames, locked-map delivery uses the existing player
inventory snapshot to maintain carrier membership. On a changed inventory,
the owner records which slots contain filled maps while checking decorations.
It still checks those slots every frame for hand selection and map data
that became available. Removing the last copy retires the delivery state.
Inventories with no maps or outstanding carriers need no per-frame slot
scan. The owner groups carriers
by map ID and reads its immutable record once. Each new carrier receives the
full 128 × 128 color plane. A changed list of in-range, same-dimension player
markers sends a decoration update. Removing a map drops that carrier's receipt
and updates the markers of the remaining carriers. Packet bodies are shared
within a protocol profile and each session accounts for its own queued bytes.

Native entity coverage includes registered boats/rafts and chest variants, plus
plain/chest/hopper/furnace/TNT minecarts. Their measured cargo, subtype state and
supported passenger trees survive cross-implementation save handoff. Root
suppression must match the loader's supported-type policy and actual passenger
membership; unsupported parent types retain supported children as independent
roots. Iterative tree restoration has no additional depth cutoff, and structural
Passengers data is rebuilt from live children. Command-cart passenger trees
and spawner carts remain open, as do complete vehicle movement, cargo access
and loot generation.

A standalone firework rocket joins the owned records only if its item can
round-trip through the stack codec. Rockets with unsupported payloads and
passenger trees containing rockets stay opaque. A restored rocket waits for
its source column to activate before its first projectile tick. Its owner
UUID survives independently of the in-memory link to a boosted player.

One direct player rider can save a boat under the player's native `RootVehicle`
and remount it on admission. Native entity regions load eagerly. To match cold
admission, the player file can claim a duplicate boat UUID when every live copy
is an unoccupied boat of the same type accounted for by an owned root record,
and none of those columns are tracked or force-loaded. Ownership counts each
root within its slot. An unfinished region write retains the larger count for
each slot until completion supplies the exact new counts. Mounted logout
retires the displaced region records after writing the player's file. Active
copies retain their claim.

The server checks owned boat copies before adding a `/forceload` ticket or
publishing new columns from a prepared player window. A single already active
boat keeps its UUID when a new column contains another owned copy of the same
boat type. For a force-load range, earlier columns in the command's normalized
X-then-Z traversal already hold their tickets when the next column is checked.
When all copies belong to one newly active slot, the first root in its native
record order keeps the UUID. Native save snapshots preserve that order through
a save before activation by capturing roots in entity ID order. The check runs
before entity pairing, and the next world save writes the surviving roots in
each affected slot.

Entity commands consult the owned slots for a duplicate boat UUID before
exposing a region copy. A copy in an inactive owned slot stays out of
selectors and literal UUID lookups. The native admission and save paths
retain access to the underlying record. Canonical UUID arguments can also
resolve command-targetable players and ordinary visible entities.

Public `SaveWorld` with `WorldDir` reserves one unfinished native job before
capturing level metadata, all selected dimension columns, block-entity NBT,
light layers, entity NBT and player data under simulation ownership. The worker
retains private values and paths, with no live worlds, sessions or callbacks.
NBT encoding, compression and file writing run outside ownership; the caller
waits for its own write result. Busy public callers wait outside ownership,
then recheck shutdown and capture their own state when admitted.

`TestNativeSaveResponsiveness` measures public `SaveWorld` while two live
TCP clients send one request at a time. It checks the copied 26.2 save for
`level.dat`, both player files and the 16 edited overworld columns, then
restarts from that copy and verifies the saved blocks. See the
[runtime matrix](GOAL.md#runtime-verification) for the one- and four-core results.

`TestSustainedNativeSaveResponsiveness` adds three successive public saves
of 64 edited columns across four region files. Both Java profiles stay
connected and issue ordered command bursts. Each completed save has its own
copy, which is reopened to verify 512 distinct block states. The test also
checks that both player files exist. The measurement interval covers each
public save call. Edits, copies and readback run outside that interval.

On three or more Go scheduler slots, a full-region save can encode records
on the writer and one helper. Both use the same encoder on disjoint
contiguous ranges of the detached snapshot. The writer joins the helper,
chooses the first error in record order and assembles and publishes the
region. Smaller scheduler budgets, single-record regions and selective
merges use the serial encoder.

The detached region writer scans each section for the first block state
that differs from the first cell. Uniform sections write a single palette
entry with implicit indexes. For mixed sections, the leading cells keep
index zero and the remaining states enter the palette in YZX order.

Terrain and entity regions use the same default zlib compressor pool as
the packet writer. The pool reuses compressor workspace and idle writers
are eligible for garbage collection. Each completed stream owns its
output bytes until the region or socket finishes writing.

Native capture materializes full terrain columns selected by the existing
override-based region selection, in addition to nested data copies. Capture
and memory cost grow with the selected world and can pause gameplay; the one-job
limit bounds concurrency, not bytes, heap or latency. Native names/properties,
file layout and selection rules remain unchanged. The native player snapshot
seeds remembered records, then overlays current admitted Java incarnations;
this corrects the previous collector's stale remembered-player precedence and
excludes configuring, retired and replaced sessions from the active overlay.
Neutral avatars retain their existing transient persistence policy.

Native statistics export preserves registered counters from legacy compact
player records with a missing or partial `stats_order`. It writes recorded
categories and entries in their original sequence, then sorts the unlisted
categories and entries.
Cold Login replays the saved insertion order and adds unlisted registered
counters before sending the first statistics reply.

The native player codec records whether `Pos` contains three valid double coordinates.
Join preparation and Play restore use that presence when choosing the player's
dimension and position, including at Y = 0. Compact JSON snapshots carry the
same presence flag. For older compact records, a nonzero Y identifies a saved
position. Native cold loads preserve finite fractional rotation, health,
absorption, experience progress, food saturation and exhaustion from the
player file. The writer stores these values as float tags and keeps food level,
experience level and total as integers. Fall distance retains double precision
in the player snapshot and native file. Player movement rounds each descent to
float32 before adding it to the double accumulator used by landing damage.
The native save snapshot captures tracked player travel motion under simulation
ownership and encodes `Motion` as three TAG_Double components. The live player
save query uses the same motion lookup. The persistence record retains finite
motion read from native files. Standing, airborne and supported-landing writes
are covered by typed file and live-query comparisons.
The Join Game spawn information uses the restored portal cooldown before
player frames can advance it. Public world saves capture the current integer
alongside the updated player pose.
Native player saves include a positive `TicksFrozen` as an integer tag. The
snapshot captures it before entity retirement, and cold admission restores
the new entity's counter before sending its opening metadata and health.
Compact player records and Configuration reentry carry the same counter.
When another player begins tracking a frozen player, the spawn bundle
includes that player's positive freezing counter with the other metadata.
Cold admission decodes the native `FallFlying` flag as a byte and sends it
in the opening shared metadata. Live NBT reads and player saves use the
active glide state as player ticks check the equipped glider.
While gliding, player NBT reads and native saves include the resolved
glide velocity as a double list in `Motion`. Glide travel applies the
player's gravity attribute, `NoGravity` and Slow Falling on the player
frame. The server resolves glide collision and velocity between client
position reports.
Dry-air velocity carries into an Elytra glide and back into ordinary
travel on a manual cancel. Losing eligible equipment or gaining
Levitation ends the glide before travel on that frame and hands over
the last resolved glide velocity.
The world projectile pass applies thrust from an attached firework before
the corresponding glide travel. Frozen player frames still resolve glide
movement, and an explicit world step advances the rocket before travel.
Submerged gliders retain their glide flag and use the liquid movement
calculation. The same velocity carries between liquid and dry glide.
Cancelling a glide transfers that velocity back to ordinary liquid
movement. Starting a glide in lava transfers it into glide movement.
Dry contact with a climbable block cancels glide and moves the player
under the air and climbable movement rules on that frame.
Ordinary airborne travel clears velocity on each blocked horizontal axis
before applying air drag. Velocity along the wall and falling continue
from the same accepted player pose.
The effective `air_drag_modifier` scales the horizontal and vertical
drag losses for ordinary travel. Each loss is computed in float32 before
the resulting retention is clamped at zero and applied to velocity.
On the first floor contact, the last airborne frame applies horizontal
air drag and records the grounded state at the accepted pose.
The next travel frame uses friction from the surface below the starting
pose, whether the descent settles again or the player leaves the ground.
The player's effective `friction_modifier` scales the surface's loss of
speed. The resulting horizontal multiplier combines with the modified
air drag on frames that start grounded.
Residual horizontal velocity keeps grounded travel active when the feet
are flush with the support surface. Once that velocity reaches zero, the
settled body can idle at its accepted pose.
An idle tracked player with downward velocity rechecks the collision
shapes underfoot on each player frame. Removing the support resumes descent
at the accepted pose.
A live change to the player's effective air drag also schedules a
supported frame while idle. The player recalculates the standing vertical
velocity at the same pose, including when the previous drag had reduced
that velocity to zero.
If footing disappeared while vertical velocity was zero, the refresh
applies the current vertical forces at rest. Descent starts on the next
player frame once the velocity is downward.
An upward collision with a ceiling clears incoming vertical velocity
before the frame applies gravity or Levitation and air drag.
When airborne horizontal movement hits a block and the player stays on a
climbable, travel clears the blocked velocity and applies an upward
impulse before gravity and drag.
Native player saves omit the equipment compound when all equipped slots
are empty.
Cold player files also restore the signed integer
`current_impulse_context_reset_grace_time` and the byte flag
`spawn_extra_particles_on_fall`. Positive grace counts down on player
frames and a damaging landing clears it. A flagged landing emits block
particles using the fall distance accrued before the landing packet, then
clears the flag. Live player NBT and persistent saves use these values.
A successful mace smash against a grounded target arms the extra particles
for a future landing. An airborne target leaves the pending flag unchanged.
The optional native `current_explosion_impact_pos` is written as a list of
three doubles. Its saved Y limits landing damage after the full distance has
been recorded for statistics. A damaging or fully cushioned landing clears
the impact and timer. A light landing retains the impact while grace is
nonzero. Grounded movement clears an expired impact.
Cobweb contact resets fall distance during admitted player ticks and
after accepted movement. When the landing ray from the feet hits a
cobweb, the player discards banked fall distance before accounting for
the final descent. A positive final distance still emits the landing
vibration, even when it causes no damage. Upper-body contact can still
reset distance and clear a zero-grace impact after the landing check.
A signed negative or positive grace value preserves the impact on contact. Ordinary
airborne travel checks the tracked descent through the web, clipped at
solid shapes, before advancing vertical motion. The accepted client
position remains the player pose. Native and compact player saves restore
`NoGravity` on the joining body. The live save view and opening metadata
expose its enabled value, which suppresses travel gravity. Death respawn
resets the flag with the new body.
In ordinary tracked travel, a cobweb contact latches a slowdown for the
next move. That move clears the tracked velocity before applying gravity
and drag. The simulated vertical displacement uses the cobweb factor from
the contact, including Weaving, for collision and contact checks. A web
below the reported pose can reset motion again after gravity builds enough
descent to reach it.
The first player tick with positive fall distance records the origin for
Fall From World Height. A cobweb ray resets it at the departure height
before the new descent. Body contact resets it at the accepted height.
A dry landing checks the origin after applying damage, so a fatal landing
cannot complete the advancement. Death respawn starts with no fall origin.
The fall reset ray also checks water along the first eight blocks of
travel. A dry descent still accrues its own distance after a ray hit.
The living frame checks actual water overlap against the inset player
box, including shallow and waterlogged cells. A move can refresh a dry
body's water contact after the owner's landing-particle check. A wet
body keeps that contact through its exit move until the next living
frame. The contact flag is transient and a new body starts dry.
Each living frame overlapping a lava volume halves the player's fall
distance. Lava damage tests the block's fluid surface along accepted
movement, so a crossing can ignite and hurt the player before the next
living frame. Fire Resistance blocks player damage from the vanilla
fire damage types. The lava fall-distance reduction still applies.
Climbable blocks use their full cell in the fall reset ray. A living
frame also resets the accumulated fall when the feet are in a climbable
block or an open trapdoor directly above a ladder facing the same way.
Active ability flight clears fall distance on the living player frame
while the player is unmounted. Dry descent can accrue distance again
when the ability is disabled.
Sweet berry bushes also reset the banked fall along the feet ray and
clear the remaining distance and expired impact point on body contact.
They use the shared stuck slowdown for tracked descent at every age.
A mature bush deals one point of contact damage when either known
horizontal movement component reaches the thorn threshold. The effect
can repeat during occupied player frames until client tick-end packets
clear the known movement.
Powder snow uses the feet block at the end of a move. Ordinary tracked
travel checks the endpoint of the collision-clipped descent, including
when it reaches powder below the reported player pose. The next
simulated descent uses the powder factor of 1.5 and clears the incoming
tracked velocity. Freezing uses its own body-contact pass.
An airborne honey side slide uses the player's tracked descent and the
swept body's contact with the cell. The slide caps vertical velocity,
scales lateral velocity on faster descent, and clears fall distance.
Sticky Situation uses actual slide contact at every twentieth world
tick, including when a frozen world stays on that tick.
When tracked descent reaches slime or a bed, the nearest support supplies
the rebound coefficient. The collision fraction determines the velocity
before the frame applies ordinary gravity and drag. The player publishes
the grounded collision frame and resumes airborne motion on the following
frame. Sneaking suppresses the rebound. A rebound emits the frequency-2
game event at the simulated impact position.
Passive player water travel averages flow across the submerged cells,
scales shallow contact by its depth, and applies the minimum push for a
nearly still player. Water drag and liquid gravity run after the push.
Stored velocity continues to decay in still water as the reported pose
stays under client movement control. Running and frozen player frames
publish their connection tick and living updates in one simulation
action, so a query sees the counter, motion and effect state together.
Passive lava currents use the same stored travel motion with a
dimension-specific push. Horizontal drag is one half in lava. Vertical
drag and liquid gravity depend on submersion depth. The first living
frame can apply a current without reducing the loaded fall distance.
Gravity also advances stored player motion in still water and lava.
Fluid overlap selects liquid drag, so feet above the surface use air
drag. Walking or swimming across the surface carries the stored motion
into the next travel frame. A floor clips descending liquid motion
before that frame applies gravity.
Slow Falling limits gravity during descent in air and liquids. In air,
Levitation approaches the effect amplifier's upward target before drag.
Floor and ceiling contact constrain the tracked movement, and expiration
hands the stored velocity back to ordinary gravity. In a running frame,
air travel reads effects at the world age that frame will consume.
Player bubble columns apply impulses after travel drag. Collision-clipped
movement determines which cells push and whether the player is grounded.
The column's block volume controls impulse contact while fluid submersion
chooses water or air drag. A covered cell and an exposed top have
different limits. The accepted client pose remains the saved position.
A player wind charge records the affected player's position and raises the
grace timer to at least 40 frames. A Breeze charge clears grace and keeps
any existing point until the usual movement or landing reset. Spectators
receive the explosion presentation without a player impulse.
Wind bursts add their impulse to a living mob's existing velocity. The
mob's tracked motion packet carries that sum. Wind charges trace block
collision shapes along their flight and offset a block contact by one
quarter block along the hit face. A direct mob hit can precede the wall
on the same segment. Player and deflection contact order have open cases.
The native save and live player NBT share the signed-short `HurtTime`
countdown. A fresh hit starts the countdown at ten player frames. Cold
admission restores the saved value, positive counts decrement on the
living tick, and respawn clears the previous body's count.
Native player saves carry the entity's `Invulnerable` byte through cold
admission and the dead body's save. Damage checks apply it before changing
health, with the same damage-type and creative-source exceptions as for
mobs. The replacement body starts with the flag clear.
Cold admission resolves the effective game mode before it applies the saved
flight state. Survival and Adventure clear flight, Spectator enables it, and
Creative preserves the saved value, including when the server forces
Creative. A forced mode also uses the restored flight state when a held
Configuration connection returns to Play. A nonzero numeric native
`abilities.flying` tag enables the saved flag. Zero, missing and nonnumeric
values leave it clear. The opening abilities packet, live NBT and the next
byte-valued save use the state after applying the game mode.
Cold admission restores the signed-short `SleepTimer` of an awake player.
A negative value stays fixed. A positive value advances through player ticks,
including while world time is frozen, and clears at 110. Admission from a saved
sleeping position wakes the player and clears the timer.
Cold admission restores the player's numeric `Air` as the live integer
counter. The player and its observers receive that counter before the first
refill update. A missing value defaults to 300. Compact saves distinguish
an explicit zero from an absent field, and native saves write the live
counter as a signed short. Death respawn starts at 300.
Native player burn time loads as a signed short. A cold burning player
publishes the burning flag on its first living update. Death clears positive
burn time to zero, and the next dead-player frame settles it to -20.
Snapshots retain the live counter, including the zero on the death frame.
Player scoreboard tags travel as a native string list and a compact JSON
array. Cold admission restores the distinct tags before selectors can run.
Native saves omit an empty tag set.
The dedicated `/tag list` reply sorts distinct labels by UTF-16 code units.
Its command result is the number of listed labels, including zero for an
empty set. Add and remove results count the entities whose tags changed.

The initial Play burst sends Set Held Slot after applying the native
`SelectedItemSlot` and inventory. Cold admission and Play reentry both
send the session's restored selection.

Cold joins send saved effects before the opening attributes, health and first
chunk batch. These effect updates preserve ambient, particle and icon flags
and apply immediately on the client with the blend bit clear. Saved absorption
also sends the player's own absorption metadata before health and experience.
A saved dirty max-absorption instance is sent with the other restored dirty
attributes in that opening group. Join then flushes those attributes to
trackers before opening subsequent broadcasts to the joining player.

The per-player `respawn` record carries a dimension, block position, yaw, pitch
and forced flag independently of the player's current position. Native saves
and the live player save view share its NBT encoding, and compact JSON carries
the same values. Unset records are omitted from both formats.

Player travel through a Nether portal keeps the fractions across and up
the opening after accounting for the current synchronized pose and
effective scale. It centers the feet on the exit plane and turns the
view by 90 degrees if the axes change. The fixed-frame comparison checks
unobstructed exits. It does not settle where newly generated portals
are built or how to displace the body around obstructions.

The native `entered_nether_pos` field stores three doubles. Portal and command
transfers from the Overworld to the Nether record the precise departure
position. A Nether-to-Overworld transfer uses the saved horizontal distance for
the Nether travel criterion, and leaving the Nether for another dimension
clears the record. Same-dimension teleports retain it.

The latest death location carries the dimension and containing block at the
time of death. Native player files and the live save view use the optional
`LastDeathLocation` compound. Compact JSON preserves the same record, and the
Java profile sends it in the shared spawn info for Join Game and Respawn.
Cold load restores a zero-health player as dead without replaying the kill.
The first metadata for the local player and the opening Set Health packet
encode the restored float health.
The imported signed-short `DeathTime` appears in live player data and saves
until a successful body replacement clears it. The admitted player frame
advances the dead body's age and Play Time independently of the world clock.
At age 20 the body and its trackers receive the completion event before
removal packets in their respective streams. The simulation owner retires
both directions of pairing while retaining the respawnable session.
A cold body restored past the death tracking threshold begins with an
empty entity view. An existing watcher can still see that body until it
receives the retirement event and removal.
An immediate respawn request for that body completes any due retirement
before the replacement, even when the client has yet to send Player Loaded.
An early same-dimension respawn removes any remaining pairs before the
arrival. A same-dimension respawn sends the replacement body to its watcher.
The returning player's existing-neighbor pairings resume on its first
accepted movement, including rotation alone. Its chunk acknowledgment and
Player Loaded leave that pairing state unchanged.
Cross-dimension death returns introduce the body to destination trackers.
Early returns send old pair removals before Respawn. A return after the
age-20 retirement uses the removals already sent. The returning player's
destination pairs resume on accepted movement.
The reverse handoff captures a completed Go save while the dead player remains
connected, then verifies the exact copied player file on Java.

Owned `/save-all` waits for any accepted native job, captures its own state and
waits for its write while retaining ownership. Owned disconnect player and
metadata writes also wait for the earlier native job before touching its files,
so these paths still block gameplay. Disconnect writes remain allowed during
shutdown. Shutdown rejects unadmitted public saves, joins connection cleanup
and the final native receipt before retiring world workers, and adds no
independent autosave.

A successfully committed Java admission supersedes every still-tracked admitted
Java session with the same UUID for remembered/native persistence. This includes
retired transports waiting for kick grace or delayed cleanup. An owner-only
sticky flag survives the newer session's own retirement, so older cleanup cannot
overwrite its native inventory, statistics or advancements, or seed stale
remembered data into a later save. Configuring, denied and failed admissions do
not transfer authority; UUID matching follows native player-file identity.
Admission scans O(tracked sessions), retaining one flag per existing session and
no additional identity history. Ordinary disconnects still save, and cleanup,
JSON write scheduling, formats and native write fences retain their existing
paths. The remembered-content correction also protects JSON snapshots after a
kick/rejoin; this does not detach disconnect I/O.

Authoritative ordinary disconnects and native `.dat` ingestion synchronize
existing aliases of that UUID and write the incoming key. Native ingestion
retains its UUID filename key; name-only stores gain no extra alias. Active JSON
snapshots apply the same normalization to their private cloned player map, so
every alias receives the current incarnation's state without changing live
remembered records. Legacy name-keyed records without a UUID use the collector's existing
offline-UUID rule when matching aliases. Unrelated identities retain their
values. Native snapshots therefore do not choose among divergent aliases after
these updates; JSON preserves its schema, historical keys and alias cardinality.
Synchronization
scans O(remembered entries) per disconnect under the existing store lock; native
boot batches ingestion in O(existing aliases + loaded players). This establishes
no memory or latency bound. Metadata loading keeps its existing per-key behavior. Raw JSON import and name-first restore lookup
retain their compatibility rules: conflicting imported values have no reliable
recency information and remain ambiguous until an authoritative update for that
UUID. Malformed or conflicting native files are not newly reconciled.

Level, dimension and entity write errors return from `SaveWorld`; native
player/metadata errors retain their existing first-error recording in
`dataSaveErr` while `SaveWorld` can return success. Later jobs remain admissible
after failures. Successful return means writes returned successfully, without
fsync, crash durability or atomicity across files, dimensions or the separate
JSON store. Errors can leave partially updated files. Separate runtimes and
processes writing the same directory gain no coordination contract.

## Server-data JSON saves

Public `SaveServerData` captures its schema-three player/block-entity JSON under
the simulation owner, then waits outside ownership for detached serialization
and writing. The schema and its numeric item IDs remain unchanged; this is not
a canonical-item migration. Capture includes inventory, carried, ender and body
items, chest/container items, sign state, statistics, advancement criteria and
recipe-book data. A shared iterative memo copies every reachable item
`Contents` array, preserving private aliases and cycles. Cyclic graphs produce
the standard JSON serialization error.
Maps and slices, including remembered offline-player data, are detached too.

The snapshot starts with all remembered name/UUID keys, then overlays current
admitted Java players from the canonical active-player index. An otherwise empty
online set no longer erases remembered players on save. Retired/replaced Play
sessions cannot override a current incarnation, and late replacement cleanup
does not overwrite its successor's remembered record. The same authority fence
also covers retired kick/rejoin predecessors and native player-file writes as
described above; JSON write scheduling and schema remain unchanged.

Each runtime reserves one unfinished server-data job before capture, separately
from its compact-world save slot. Busy public callers wait without ownership or
another snapshot, then recheck shutdown and capture their own cut. Capture and
cloning still cost O(captured data) time and storage; job count is not a payload
or heap cap. Only detached workers take the global `dataSaveMu` around encoding
and file writing. The fence excludes overlapping JSON writes across runtimes,
without establishing a cross-runtime snapshot or an order between their
gameplay actions. Workers use no live sessions, stores or owner locks.

Owned disconnect saves wait on the same runtime receipt and write their own
snapshot while retaining ownership, so they still block gameplay. They remain
allowed during shutdown: connection cleanup finishes before Shutdown reads and
joins the final data receipt outside ownership, alongside the compact-world
receipt. Public unadmitted requests are rejected after shutdown begins. Stop
adds no independent autosave; existing disconnect writes are retained.
Native public world saves use their own detached job; owned disconnect
`.dat`/metadata writes and `/save-all` still wait under ownership. Compact block
overrides and server-data JSON have
separate capture points and no atomic cross-store commit or fsync guarantee.

Two unchanged regression bodies fail on clean baseline
`b5c544ed940a873167e5c8a510c2903de6849f54`: a save with only remembered
players drops their name/UUID records, and late replacement cleanup regresses
its successor's stored item count from seven to one. The baseline probe SHA-256
is `214537752e05a4be52621edffd461154125fa23f5a167311c7fe12b572a9013d`;
the two exact function bodies are
`ed6afd887475d322a12e4dc7e14a7f5373e050612cf2065101a3900f02f81003`.
The committed tests pin those failures independently of asynchronous writing.

The recorded API and TCP measurements used
`tests/blackbox/server_data_save_responsiveness_test.go`, SHA-256
`eb31a9b9f5037b352f78c7f1e6d6786d7b1c629c028d21a98938886a5a1b7d0a`.
The measured version is available in `1092545`. The current fixture uses
Adventure during join setup and switches the observers to Creative before
sampling.
Five sequential baseline and five optimized samples use a clean archive of that
same commit with only the harness added. A fixed schema-three seed contains
2,048 chests, 2,048 generic containers and 2,048 signs, with nested item contents;
two ready 775/776 players are active and no remembered offline players are
seeded. Excluding offline entries keeps the workloads comparable despite the
separate retention fix. The seed is 12,220,607 bytes, SHA-256
`383fad217fce36d70bf9fbe44669c74d3cd71a0e3fcc36b6da2ac390ebe4e7e6`.
Loading, frozen runtime startup, complete 49-column readiness, token fences and
fixture-garbage collection precede measurement. There is no injected delay.

Each observer keeps one token outstanding and waits 20 ms after responses while
the host calls public `SaveServerData`. After return, every saved block-entity
record is checked for dimension/position, uniqueness, nested items and scalar
state, alongside the expected two active player records. Unordered slices are
compared semantically. Output is approximately 12,224,750–12,224,764 bytes;
random player fields and map/list order preclude a single byte-hash comparison.
Raw API and observer timestamps retain responses completed beyond API return;
quantiles use nearest rank on pooled samples.

| Operation | Baseline | Detached public server-data save |
| --- | ---: | ---: |
| API completion median (range) | 185.373 ms (181.808–189.860) | 228.578 ms (223.354–257.983) |
| 775 token count / completed before API return | 5 / 0 | 40 / 40 |
| 775 token p50 / p95 / maximum | 185.686 / 190.210 / 190.210 ms | 0.159 / 77.117 / 97.340 ms |
| 776 token count / completed before API return | 5 / 0 | 40 / 40 |
| 776 token p50 / p95 / maximum | 185.570 / 190.142 / 190.142 ms | 0.173 / 76.997 / 97.246 ms |
| 775 first-response median (range) | 185.686 ms (182.267–190.210) | 77.117 ms (69.908–97.340) |
| 776 first-response median (range) | 185.570 ms (182.181–190.142) | 76.997 ms (69.831–97.246) |
| Whole-process TotalAlloc delta median | 144.17 MB | 232.86 MB |
| Whole-process heap after API return median | 217.98 MB | 327.84 MB |

The complete save is about 23.3% slower in this fixture while observer requests
complete before it returns. Deep copying also has a material memory cost. The
memory counters include the server and TCP clients, are neither isolated
operation allocations nor peak measurements, and establish no snapshot/heap
bound. Heap before measurement is approximately 139.60 MB in both cases; MB
here is decimal. First responses still wait roughly 70–97 ms, including capture,
contention, TCP and scheduling rather than isolated owner hold. Filesystem/page
cache, CPU and GC effects are included. One outstanding request produces fewer
baseline samples during stalls; there is no fixed offered-rate, throughput,
hard latency or player-capacity result. Measurements use Linux/amd64 Go 1.27.3,
AMD EPYC 9V74, `GOMAXPROCS=5` and `GOFLAGS=-buildvcs=false`. Raw logs, reports,
baseline exports and whole-process counters remain outside the repository.

```sh
MCGO_DATA_SAVE_REPORT=/tmp/data-save-probes.jsonl GOMAXPROCS=5 GOFLAGS=-buildvcs=false go test ./tests/blackbox -run '^TestServerDataSaveResponsiveness$' -count=5 -timeout=10m -v
```

## Packet frame compression

A compressed packet borrows one zlib decoder while reading its body.
Each use resets the stream and releases the input reference before
returning it to the pool. The result is a separate byte slice. Initial
output space is at most 8 KiB. Larger results grow with actual output
up to the declared length. A separate byte checks for excess output.
Both the exact length and a complete zlib trailer are required. The 8 MiB ceiling still applies.

The framed packet writer borrows a zlib compressor for each compressed frame.
Reset starts a fresh stream at the default compression level. The resulting
bytes belong to the frame, so the compressor returns to the pool before the
connection writes the payload. This lets concurrent sessions share idle
compressors and bounds the time each write holds one to the compression work.

The packet-writer benchmark uses synthetic payloads and an `io.Discard` sink.
These are medians of three 300 ms runs with Go 1.27.3 on Linux/amd64 and
`GOMAXPROCS=2`. The timings cover encoding and compression in one writer.

| Payload | Time before | Time with pooling | Bytes allocated before / with pooling | Allocations before / with pooling |
| --- | ---: | ---: | ---: | ---: |
| 1 KiB repetitive | 54.5 µs | 4.97 µs | 1,077,344 / 1,393 | 23 / 7 |
| 50 KiB repetitive | 270 µs | 92.9 µs | 1,133,712 / 58,024 | 24 / 8 |
| 50 KiB incompressible | 231 µs | 40.0 µs | 1,190,880 / 118,562 | 24 / 8 |

```sh
GOMAXPROCS=2 go test ./internal/protocol -run '^$' -bench '^BenchmarkWriteCompressedPacket$' -benchtime 300ms -count 3
```

## Conformance and provenance

The Java handshake accepts an address of up to 255 UTF-16 code units. The
next-state field ends the packet body before dispatch to Status, Login or
Transfer. The Transfer intent enters normal login when `accepts-transfers`
is enabled. A disabled transfer receives a Login Disconnect before Login Start.
An unsupported protocol in a Login handshake receives the typed incompatible
version reason and closes before Login Start. For protocol 776, trailing
Login Start bytes elicit a Login Disconnect with
the decoder reason. A Login Acknowledged packet with a body closes the
connection before Configuration begins.
Profile-ban Login Disconnects carry the reason as a literal string or a
nested default translation. The persisted ban omits a default reason and
retains any explicit literal. The distinction survives restart.
Initial and held Configuration both require an empty Finish acknowledgment.
A body on either acknowledgment closes the connection before Play admission.
Before the server sends Finish, an early reply with a body receives the
Finish Configuration decoder detail while the initial task is pending.
During an operator-controlled hold, malformed Known Packs, conduct and
premature Finish bodies receive typed Configuration decoder errors. A valid
Known Packs reply leaves the hold pending. Empty conduct acceptance reports
that there is no active task.

The Java status session accepts one empty status request and an eight-byte
ping. It finishes the pong before closing. A terminating request preserves
the first valid status reply when a client sends consecutive frames together.
With `enable-status=false`, the connection closes at the Status intent.
The status JSON carries a literal MOTD string. Its online count and sample
come from an immutable snapshot of the committed Java roster. The session
captures the snapshot at the Status handshake and uses it for the request.
Empty and hidden samples are omitted. Client Information from Configuration
or Play controls whether the next snapshot includes a player's identity
or the anonymous entry.
The embedding's `OnlineCount` and avatar admission include pending Java
reservations, so the embedding count can temporarily exceed the Java limit.
Java 26.2 Login checks occupied slots, which include neutral
avatars. The initial Login and Configuration phases reserve the identity
and claim the Play slot after the client acknowledges Finish, before join
preparation. At that boundary, the simulation owner checks profile bans,
whitelist membership, offline 26.2 IPv4 bans and capacity in that order.
Direct Java gameplay lookups require committed Play admission. Login and
Configuration may reserve the identity and slot before Join Game, but
commands that look up a live session cannot publish inventory or movement
to a connection at that point.
A configured operator UUID passes the whitelist check. Refusals use the
corresponding Play Disconnect reason. Profile and address bans carry the
custom reason or the translated default.
Saved ban expiry times are parsed on load. A matching lookup prunes due
rows and rebuilds their indexes under the ban lock before making the
admission decision. Lookup leaves the persisted files untouched.
Offline 26.2 Java Login and Play admission use the current profile UUID
for profile bans and whitelist membership. A matching configured operator
UUID passes the whitelist checks. With the offline 26.2 whitelist active,
Login checks profile bans, whitelist membership, IP bans and capacity in
that order.
Offline IPv4 Login encodes custom reasons as literal strings and omitted
reasons as the default translation. IP-ban file writes preserve omission.
IPv6 bans resolve the numeric endpoint from the TCP address. They save
bare canonical addresses and load older bracketed rows into the same
index. Go denies a fresh connection from this index and accepts either
literal spelling for a pardon. Java 26.2's measured reconnect and pardon
behavior differs for IPv6.
The server rebuilds its membership indexes from the persisted whitelist
rows whenever they change. Startup creates `[]` when `whitelist.json`
is absent. A reload with a missing file keeps the active list. A readable
malformed or null document produces an empty list. In an array, startup
and reload skip invalid profile objects and use the last valid row for
each normalized UUID. A non-object ends the load and keeps the preceding
profiles. Both paths preserve the bytes of existing documents. Startup
reads `white-list` from the configured properties. A malformed or
non-array `ops.json` is replaced with `[]` at startup, leaving the
server with an empty persisted operator list. The whitelist commands
serialize flag changes and write the configured file when one is present. A file write failure leaves the live
admission change in effect. With enforcement enabled, successful enable,
remove and reload commands check active Java Play membership. The
simulation owner retires unlisted connections from the roster. Each
connection's terminal packet seals its outbound queue. The writer
half-closes TCP output after the packet, and the read deadline bounds
transport cleanup while pending input drains. Profile and IPv4 bans use the
same disconnect path. Player-issued bans queue their feedback before
the terminal packet. An address ban queues every affected session's
terminal packet before retiring the first player, so departure chat and
Player Info Remove packets reach only the remaining sessions. Roster
retirement finishes in the command's simulation action. The owner releases
world links and remembers the retired player's state in that action. TCP
teardown later persists the capture under the same incarnation checks as an
ordinary disconnect.
The offline command profile cache indexes `usercache.json` by UUID and
folded name. First Play admission records the profile and its refreshed expiry.
The connection writes the cache off the simulation owner before processing
its first Play input. An admitted offline 26.2 operator's `/ban`, `/pardon`,
`/whitelist add` and `/whitelist remove` use the cache before testing UUID
membership. A removal uses the UUID even if the saved list carries a stale
name. A command miss inserts the lowercase offline identity and saves the
cache. Graceful shutdown retries dirty rows. The saver serializes atomic
file replacements and releases the index lock before encoding and I/O.
The saved cache contains at most 1,000 profiles ordered by recent use. The
live indexes retain older entries, so a later lookup can promote a profile
back into the next save. Startup applies the same file limit to an oversized
cache. Login retains its case-sensitive UUID calculation.
The 26.2 Java whitelist-add command uses the admitted roster for `@a`
selection. It applies selector filters to that roster and emits per-profile
replies in selection order. The list commits the selected UUIDs together
and retains its existing file order.
Ordinary Login, enabled Transfer and held Configuration return share the
configured operator exception. At capacity, an online Login can proceed to
authentication when an exception exists. The simulation owner checks
`bypassesPlayerLimit` in `ops.json` using the profile UUID.
A server-triggered Configuration hold releases the slot with Play presence
when it queues Start. The reader still waits for the client's Start
acknowledgment before entering Configuration. It asks the simulation owner
to recheck profile bans, the whitelist and the applicable address ban,
then reserve again after the client acknowledges Finish and before
preparing a new Play body.
An unsolicited Configuration acknowledgment in protocol 776 Play queues
a typed disconnect and retires the admission. An empty body reports the
unexpected phase. Extra bytes report the packet decode failure.
While a requested acknowledgment is pending, extra bytes use the same
decode diagnostic in a Configuration Disconnect and close the connection.
UDP Query reads an immutable list of committed Java players in
admission order. Basic counts the current list. Full counts and emits
the names from a reply cached for five seconds across query clients.
Each Full reply carries the requesting client's challenge identifier.
Basic encodes the TCP port as a little-endian short. Full uses a decimal
string for the port.
The sample takes a uniformly selected contiguous window of up to 12
committed Java sessions in admission order, then shuffles the entries.
The simulation owner publishes roster changes at the end of its action.
The runtime's player pass refreshes the snapshot after five seconds.
Status handshakes load the published snapshot without acquiring simulation
ownership. Listing preference updates take effect at the next refresh.
Startup checks `server-icon.png` in the server directory, then `icon.png` in
the native world directory if the first path has no regular file. A valid
64 × 64 PNG that fits is base64-encoded once using its original bytes. An
invalid selected file leaves the favicon absent. If the icon alone exceeds
the status string limit, startup validates it through the file and retains
an overflow flag. Otherwise the Status handler checks the full serialized
response against the 32,767 UTF-16 code unit limit before queuing it. The
VarInt prefix gives the UTF-8 byte length. On overflow the request
connection closes. Standalone ping and ordinary login still work.

The public [`conformance`](conformance/README.md) runner and
`cmd/mc-conformance` use declarative endpoint/version/capability manifests,
explicit pass/fail/unsupported/infrastructure results and bounded framed
wire transcripts. Its 775 and 776 smoke profiles check status, ping, login,
configuration/join and rejection/liveness contracts. They account for the
measured session-ID and Join Game field differences. The opt-in `play-chunks`
capability continues into a stationary view-distance-two session, requiring an
explicit caller-supplied dimension/registry shape. It validates chunk-batch
grammar, independently decodes the complete 49-column window, checks initial
position/cache-center/player-attribute readiness and sends the measured control
replies. This profile requires a compatible offline endpoint with a minimum
view distance of two; it does not derive bounds from implementation tables.
Deliberately broken independent TCP controls test its ability to detect
failures. These bounded checks do not provide a complete protocol grammar or
certify all gameplay parity.

Differential tests compare observable behavior with the pinned vanilla
jar. Scripted client tests cover implementation-specific contracts. The
blackbox package is discoverable by ordinary `go test`; oracle comparisons
still require explicit environment opt-in and local prerequisites. No
test silently downloads an oracle. Missing prerequisites produce explicit
skips, so record which comparisons actually ran when reporting coverage.

The Go implementation is independently written and uses the standard
library. No copied Mojang source, decompiled source, disassembly or copied
implementation structure belongs in it. Existing repository provenance
is broader than a formal independent-team clean-room process:
[AGENTS.md](AGENTS.md) historically permits `javap` measurement of
constants, ordering and branch behavior, while generators including
`genfoods` and `genpotions` extract factual tables from that output. Other
generators consume official reports and bundled datapacks. The jar has
therefore not been used exclusively as a running black-box oracle or a
datapack source. Disclosing those inputs does not authorize copying or
translating implementation structure, or audit every preexisting artifact.

New measurement and generation slices record source class, tool/version,
input checksum when applicable, independently written implementation and
the corresponding differential or scripted test. A complete provenance
manifest for existing generated artifacts remains future work.

New 775 block projection data is generated by `tools/genblockmapping` from
the official 26.1 and 26.2 datagen block reports. Its header and measurement
manifest record report/JAR hashes and exact/missing/renumbered counts.
Named wire fixtures carry their own measurement provenance. Current item,
entity-accessor and recipe slices also record official runtime reflection and
public stream-codec observations with independently selected values, oracle
checksums and probe hashes. These are factual observations, not copied or
translated implementation structure.

Publication validation also builds a clean `git archive` of the committed
tree and runs a separate consumer module importing `server.New`,
`server.JavaProfiles` and `api/registry`. This catches source packages present
in a working tree but accidentally excluded by ignore rules. The `/server`
binary ignore has a directory-only exception for the public Go package.

## Remaining stages

1. Audit remaining concrete-server mutation entry points and pointer
   escapes. Retain one simulation owner until independent region ownership
   is demonstrated.
2. Introduce region-owned state, deterministic cross-region messages,
   entity migration handoffs and barriers for global systems. Benchmark
   realistic mixed loads before introducing parallel workers.
3. Migrate remaining persisted numeric domains, including legacy item JSON,
   and broaden measured coverage of unsupported cross-version content.
4. Replace more Java packet-shaped presentation paths with typed core events,
   extend plugin mutation APIs beyond current admission/movement/edit decisions
   and queued enforcement, and broaden finite block views to richer world/entity
   replication and gameplay capabilities beyond transient presence/movement.
5. Add sustained load scenarios with tick p50/p95/p99, queue bytes,
   disconnect reasons, CPU, heap, allocation rate and tracked entity count.
6. Expand differential gameplay coverage and the conformance corpus;
   retain per-slice evidence and explicit unsupported behavior.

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

Dropped items retain the item tick's collision-bypass decision for later piston
movement in that tick. Source-base retraction uses this retained decision, not
a new overlap test after closest-space escape. Stationary-warm NoGravity item
controls cover contact, backoff and cleanup in all six directions. Scalar
collision planes include the measured 1e-7 tolerance; coordinate updates depend
on resolved movement and the amount removed by collision, preserving tiny free
movement. Restitution samples the legacy support point 0.2f below the feet and
uses float32 nonliving damping, so retained gaps still bounce on slime. Full voxel
geometry, support X/Z caching, step-up and broader entity effects remain partial.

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


Ordinary player death uses a new-body reset distinct from restart restoration.
Raw attribute bases remain, while old modifiers and effects are discarded.
Absorption and levitation/raid origins reset with those effects; constructor
walking ability returns to its default independently of the copied movement
base. Initial health uses the sanitized copied maximum-health base. Copied
instances become dirty for projection, and both equipment scans reinitialize.
The owner receives abilities during respawn. End-return/keepEverything policy,
complete constructor-state copying and all healing consumers remain separate.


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


Java player rotation proposals wrap to the signed half-turn range and clamp
wrapped pitch to[-90,90] before movement hooks. Authoritative plugin replacements
keep the shared rule's existing semantics. Server-pose controls are independent
from observer rotation encoding and tracker delivery.


Protocol angle bytes use native float32 scaling, mathematical floor and Java
integer saturation before retaining the low byte. Negative fractional angles
therefore encode correctly. This shared encoder does not supply missing tracker
updates or establish packet ordering.


Slime walk damping reads vertical velocity after restitution for both its
threshold and factor. A large requested fall may bounce below the damping
threshold, and a suppressed bounce supplies zero. Collision, support selection
and existing vibration paths remain unchanged; orb tail behavior is separate.


Instant health, instant damage and saturation use raw command tick durations,
with a one-tick default. Stored Health/Harm instances deliver through living
ticks, including undead inversion; storing or declining an instance adds no
extra dose. Direct scaled potion APIs remain separate. The complete built-in
instantaneous classifier is reproduced by tools/probeinstanteffects.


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

Each 776 position sync records the resolved destination and connection
frame. After packet validation and terrain admission, pending movement
can update the look while leaving the travel and collision state untouched.
Vehicle movement checks the pending sync before driver authority. Movement
after more than 20 frames resends the absolute destination with the current
look and a fresh ID. Only a matching confirmation admits further travel.

Real Java player head tracking runs on admitted player ticks independently of
world freeze. Packed head-yaw changes fan out to tracked observers; unchanged
yaw stays silent even when pitch changes. Presence-only incarnations retain
their capability boundary. Body packet selection and precise tracker phase,
ground, rider and teleport behavior remain separate work.


Ordinary server NPC damage honors the saved Invulnerable flag before species
dispatch. Bypass-tagged damage and an actual creative-player cause can bypass
it; kill-credit identity cannot. Damage commands expose numeric results for
accepted/rejected flag controls. Direct Manager/TNT and specialized dragon-part
paths, unrelated cooldown outcomes and kinetic physical contact remain separate.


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


Block conditions resolve pure FULL/materialization readiness after predicate
parsing. Unavailable positions are runtime errors, not false predicates:
unless cannot invert them. Terminal conditions report the position error while
run chains stay silent. No-controller embedding access remains unchanged;
actual chunk unloading is a separate lifecycle.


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


Teleport relative angles resolve from the frozen command source, including
multi-target commands that also move their issuer. Each victim composes the
wrapped angular delta with its own history before pitch bounds apply. Ordinary
entities can retain whole-turn yaw; player arrival reduces whole turns with
sign-preserving remainder. This command-owned state is distinct from later
movement normalization and does not establish complete relative SyncPos parity.


Block-tag queries require operator2 and expose the modeled canonical saved
block-entity view, omitting only outer storage identity, coordinates and packing
markers. Nested items/components and unopened loot remain intact; missing block
entities return explicit TAG_End. This route is separate from smaller client
update tags. Full subtype coverage and unloaded lookup lifecycle remain open.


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
order; stew duration160 uses the native omitted-default encoding while zero
remains explicit. Dyed-color zero still lacks a presence model.
Arbitrary components, explicit empty/removal semantics and full codec/error-boundary
parity remain incomplete.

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

Tadpole feeding resolves the admitted interaction hand, checks the frog-food
tag and consumes through the normal inventory revision path. An unlocked
tadpole gains ten percent of the remaining time after conversion to whole
seconds. The world step converts it at age 24000 and publishes the new frog.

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

Regular candles extinguish on an empty requested hand when the player can
build. The server emits the centered block sound, clears the lit property
and emits the actor-bound block-change event. Candle count and other state
properties survive, and held placeable items keep the placement path.


Spear use age advances on admitted player-use passes, including during world
freeze, beginning at0 before increment. Remembered-contact cooldown remains on
level game time. Native controls distinguish these clocks independently and
retain exact contact outcomes. Stack changes, duplicate starts, complete use
retirement, hand metadata and wear remain separate.


Forceload reads the bound command-source level and origin. Execute-in scales
source X/Z by the old/new level coordinate ratio in both primitive and batch-plan
paths, retaining Y, rotation, anchor and executor without moving the physical
issuer. Forced-set responses remain distinct from actual chunk admission.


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


Food exhaustion spends only when strictly above four; an exact four remains
until more exhaustion arrives. Deferred regeneration cost keeps its existing
order. Positive fractional saturation clamps to zero, and at most one
exhaustion quantum is spent per admitted frame.


The native firework explosion leaf always includes shape, including small_ball;
it is a required field rather than an omitted default. Common firework component
coverage and parser admission rules are described below.


Native cat hydration restores known variant and sound holders. Missing fields retain existing body values; a fresh body defines black/classic. Spawn metadata omits those defaults and later tabby changes emit the matching holder. Loaded observer lifecycle and arbitrary custom holders remain unproved.


Natural swamp-hut piece flags emit a witch/cat descriptor once. The simulation owner admits both persistent residents, including with frozen world time and natural spawning disabled. Native save first reconciles scheduled retirement, then drains already-generated residents before its snapshot; a loaded-world restart preserves the pair without duplicates. Exact entity RNG replay and generation completing concurrently with capture remain outside the proof.


Firework command/native readers require an explosion shape. Rocket flight and explosion lists are optional; an explicit empty rocket is represented separately from absence. Typed slot controls pin admission and retained state, not all diagnostics or numeric codec bounds.


Common native item persistence now writes modeled explosions and rockets, including required default shapes and explicit empty rocket compounds. Instrument removal persists as an explicit removal compound. Root and nested disk restart controls preserve these distinctions; arbitrary prototype/default equivalence remains incomplete.


Common native item persistence writes and recognizes the existing complete Ominous banner aggregate. Its canonical four components preserve the eight ordered layers. Full recognition clears duplicate generic patterns; incomplete aggregates keep their supported generic representation. Arbitrary custom metadata preservation remains incomplete.


Explicit /place structure supports swamp huts, desert pyramids, jungle temples, igloos, ocean/beached shipwrecks, cold/warm ocean ruins, the flat-safe jungle/swamp/desert ruined portals, flat/standard-normal overworld ocean portals, the standard normal-overworld portal's selected surface and underground setups and nether fortresses. It validates the command source position and covered chunk readiness, builds an unregistered plan over detached live blocks, applies ordered writes, installs generated block entities and admits persistent residents. The planner receives the level generator's sea level and flat top height, and each chunk's postProcess and region stream come from the level random source, as PlaceCommand does; the jungle temple's moss selector, the pyramid's cellar/roof and the beached shipwreck's sink therefore vary per placement. Command chunk snapshots are built with NewProtoChunk and filled through ProtoChunk.Set so WORLD_SURFACE_WG and OCEAN_FLOOR_WG track live blocks below y=0 as well; template pieces such as the igloo and shipwreck sample them while placing. Natural structure caches remain untouched. Command cat finalization observes registered hut context and moon phase separately from natural hut generation. Other structures and broader coordinate/dimension semantics remain incomplete.

Fill commands deliver the actual changed count to result callbacks, zero for
runtime failure, and no numeric completion for syntax rejection. Endpoint FULL
readiness is observed without invoking generation; existing manual embeddings
retain their unrestricted-read convention.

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

Item `minecraft:custom_data` uses a comparable encoding of the typed NBT
compound. An explicit empty compound survives slot packets, native saves and
compact JSON records. The compound participates in stack comparison. Item
commands accept a compound or an SNBT string containing one, and item
predicates support presence, absence, exact equality and partial matching.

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

Mounted entity/player command save views and entitySaveMap consumers serialize
the direct vehicle's X/Z with the rider's own Y. Runtime seats and teleport
packets remain independent; unmounted executor-position markers witness live
seats. This does not establish player disk snapshot/RootVehicle remount parity
or scale/resize lifecycle parity.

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

Overworld flat command portal corner searches use the generator's original
block strata, including air and fluids. Natural generation retains its noise
columns. Other portal variants, custom flat heightmap semantics and
non-overworld command-generator columns remain partial.

Creepers accept flint-and-steel or fire charges from either hand, using the
shared dimension/reach gate, survival costs and creative exemptions. Ignition
and swell direction have separate metadata accessors; unchanged default flags
are omitted. This verifies ignition input and visibility, not complete fuse,
explosion, charged-creeper or arbitrary item-component behavior.

Explicit ocean ruined-portal commands support flat and standard normal overworlds
and use original generator biomes for coldness, independently of live /fillbiome
edits. Flat sources carry original strata and a constant biome. Matching normal
sources use their actual terrain seed, including zero, and generator context.
Other generator/dimension variants remain unsupported; exact random spread
counts remain outside the pin.

Creeper Fuse uses a typed short: absence/wrong types default to30, while zero
and negative limits expire on the first simulation tick. Numeric coercion
preserves short wrapping. A live limit change or repeated ignition preserves
elapsed countdown; NoAI does not pause an ignited fuse. Full creeper restart and
explosion damage/geometry remain separate.

Burning survival players melt contacted powder snow, including measured two/four
cell boundary overlaps, wherever normal world interaction permits destruction.
Contact extinguishes independently of mob_griefing and preserves existing freeze
and thaw behavior. Protection can deny melting while contact still extinguishes.
Inactive player fire now settles to -20 after contact without changing the
positive-to-zero clear operation or erasing increasing warmup counters.
Other modes and swept/mixed-block paths remain separate; stationary survival
fire and soul-fire warmup is now pinned below.

Supported generic living corpses remain persistent until physical removal,
including linked passengers and dying living parents with live riders. Loading
restores saved Health/DeathTime without replaying death loot, XP or credit
callbacks; remaining admitted corpse ticks continue to retirement. Dedicated
dragon/nonliving paths, player death, animation and unloading remain separate.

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

Tracked-entity relative positions use 4096 units per block, rounded to the nearest
integer with signed half ties toward positive infinity. The fractional-part
comparison preserves doubles immediately below a half step. Physical positions
remain independent from encoded endpoints; other codecs and frozen spawn-resend
timing are separate. Public API facts are reproduced in tools/probeentityposition.

Creeper ExplosionRadius defaults to3 for absence/wrong types and uses signed-byte
coercion. Zero and negative values retain their signed explosion packet radius
while leaving observed blocks, health, motion and end crystals intact. Charged
creepers multiply the signed value. Canonical live radius edits consume the raw
field instead of allowing ExtraNBT to override it. Positive-radius sampling and
damage algorithms are unchanged; complete explosion/restart parity remains open.

Live creeper Fuse edits expose their canonical signed-short value, including
native defaults and numeric wrapping. Unknown-field carry-through preserves
unrelated tags without overriding the modeled fuse or resetting elapsed time.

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
class reset changes the maximum to8. Frozen Health can temporarily exceed that
maximum; an admitted frame or actual positive damage setter caps it. Valid owned
wolves retain their loaded maximum without healing. Removing a valid Owner
clears its saved reference. Active taming side effects remain separate.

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

Living attachment scale follows consumed dimensions independently of raw
attribute values. Passenger vectors and vertical rider points retain double
coordinate arithmetic after widening the float scale; player seats use the
existing player-frame scale cache. Chicken/player, horse/player and nested
chicken/adult-zombie/player controls pin default, half and double scale. Live
seats remain separate from direct-vehicle X/Z in serialized Pos. Other class,
baby, pose and seat policies, nonzero yaw and frozen-vehicle ticking remain
partial. The ordinary boat saved/live-position regression remains pinned.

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
columns and original biome source. Seed4096 pins its origin, carved air, frame,
lava, loot chest and processed magma both before and after a live snowy edit.
Actual normal seeds0 and1 pin the surface branch. Other source settings/dimensions and whole-terrain,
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

Creeper explosion clouds snapshot active effect contents at the exploding
entity's pre-living-effect phase and use the existing immutable potion-content
cloud dose path with scale 0.25. Absolute source expiries are not carried into
recipient duration calculations: both early and delayed recipients receive the
same copied dose, including infinite duration. Cloud radius, wait, lifetime and
owner ID use their existing paths. The pin covers finite speed and infinite
speed, not complete owner damage attribution, hidden-effect chains or effects
expiring exactly on the exploding tick.

Fixed-position powder freezing adds one contact step plus newly intersected
vertical powder rows. Cached bounds and existing collision clipping distinguish
support, fractional placement, small gaps, zero gravity and levitation. The
reconstruction models the measured standing survival envelope while the reported
position is restored; full movement physics, retained vertical motion, impulses,
flight, swept client paths and immediate packet transients remain separate.

Kick replies carry the exact target session to omit from direct Java feedback
and operator echoes. Java, RCON and source-frame echo paths preserve feedback
to other recipients, independently of execute executor changes. A successful
kick of the supported one named target has numeric result1 as well as success.
Player retirement, saves and deferred transport cleanup keep their existing
simulation ownership; this adds no generic closing-session suppression.
Native kick/leave feedback can appear in either measured pair order. The
focused fixtures preserve raw order and allow only those two exact pairs after
independent target EOF and observer receipts, with strict counts/payloads and
all other command comparisons ordered. Generic execute operator-echo policy
and other administrative disconnect families remain separately scoped.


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

Tree edge shape updates retain generation-time leaf block-tick requests in the
owning proto chunk. The provider hands detached requests to the simulation
owner, which preserves their block identity and relative delay through the
existing FULL activation and save paths. Leaf distance checks use the built-in
leaf block family: scaffolding's differently ranged property has the same name
but is not the native leaf property. Other generation-time tick families and
the provider's decoration order remain separate limitations.
