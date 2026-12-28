# AGENTS

Conventions for agents (human or AI) working in this repo.

## Project shape

mc-go is a clean-room Minecraft Java Edition 26.2 (protocol 776) server
in Go, stdlib only. See README.md for build/run and the clean-room
rules — they are hard constraints, not style.

## Workflow: parity slices

Work lands in small, independently verified **slices**. Each slice:

1. **Measure** vanilla behavior first. Sources of truth, in order:
   - the wire: run the vanilla jar and observe the actual packets
     (the blackbox harness does exactly this), and
   - `javap -c -p -cp vanilla/versions/26.2/server-26.2.jar <class>` for
     constants, order-of-operations, and branch behavior. Existing
     workflows use bytecode measurement and factual table extraction;
     this is not a formal independent-team clean-room process. Do not
     copy source, decompiled source, disassembly, or implementation
     structure into Go code. Write the implementation independently
     and pin its observable behavior with tests.
2. **Implement** in Go, matching measured semantics — not an
   approximation of them.
3. **Pin** it with a differential blackbox test (`tests/blackbox/`) that
   runs against both servers, or a scripted-client test when vanilla
   has no counterpart.
4. **Log** the slice at the end of `GOAL.md`'s progress log in the
   established `## Slice — <name> (<date>)` format with
   **Measured** / **Implemented** / **Pinned** bullets, and flip the
   parity-matrix checkbox notes when a matrix item's coverage changed.

5. **Document** changed setup, user-visible capabilities and remaining limits
   in README.md or ARCHITECTURE.md as applicable. Update this file and the
   relevant `.agents/skills/*/SKILL.md` when a verified workflow changes.
   Record evidence and limitations; a passing subset is not full parity.

GOAL.md is append-mostly: new slices go at the bottom of the progress
log; matrix checkboxes get edited in place with short notes. Do not
restructure the file.

## Testing

```sh
go build ./...                                     # must stay clean
go test ./internal/...                             # unit tests
MCGO_BLACKBOX=1 go test -tags blackbox -count=1 -run TestX ./tests/blackbox/   # one pin
MCGO_BLACKBOX=1 go test -tags blackbox -timeout 45m -count=1 ./tests/blackbox/ # full suite
```

- For single-world load tests, use the opt-in TestCapacityFrames and
  TestCapacityTCP workloads in ARCHITECTURE.md. Preserve the exact revision,
  settings, CPU and memory limits and complete output. Report active movement,
  block completions, skipped actions, drain delay and tail latency alongside
  TPS. Compare frameMS and ownerWaitMS alongside the world timer, and
  include the input snapshot delay and unmatched count with backlog
  measurements. For TCP write comparisons, record serverWrites,
  writesUpTo128, wireBytes, clientBatch and trackingWriteInterval alongside
  payload and completed gameplay. Hold client batching constant when testing
  the server timer. Record the zero-interval control on the same binary. A shorter or failed run provides diagnostic data only.
  Record MCGO_TCP_GROUP_SIZE and the reported group count and pitch
  when separating player groups. Keep the default shared grid as a
  control and distinguish movement packets from global locator traffic.
  Use MCGO_TCP_SEAMS=1 and spacing 16 for a separate moving-window
  workload. Report center changes and incomplete views as well as actions.
  Run throughput trials without unrelated builds or game instances.
  Repeat small correctness trials under the race detector separately.
- Blackbox needs `java` (JDK 25) on PATH and
  `vanilla/server-26.2.jar` — fetch + datagen per README.
- `MCGO_TARGET=host:port` diffs an external server against vanilla.
- Verify the committed tree from an immutable `git archive` export before
  pushing. With concurrent agents, test committed HEAD plus only the slice's
  owned patch; unrelated in-progress files can invalidate a test result.
  Stage exact owned patches and new files, preserving other agents' work.
  Verify overlay file hashes in the export and require actual named tests to run.
  git apply in an untracked nested export can discover the outer repository and
  skip paths; an exit-zero no-tests result is not a successful behavioral check.
- Socket deadlines are absolute across login/configuration/join unless reset.
  Set the readiness budget before those reads; a streaming deadline set after
  Join cannot prevent expiry inside Join readiness. Preserve stream assertions.
- For prediction batches, the ticking-state packet only announces the
  rate. Wait for an independent acknowledgment before sending the full
  group in one write. Keep exact VarInt bodies and check the next reply
  to catch duplicate or intermediate acknowledgments.
- For multi-hop portal trips, observe each dimension change, accept the
  destination teleport and require a completed batch containing that
  position. Drop old columns on respawn. Measure elapsed game ticks
  and the live PortalCooldown before testing the return trip. Include
  advancement packets from login through the post-arrival ticks.
- For projectile tests across chunk seams, wait for every lane column
  before setting up the range. Count frozen world steps and record
  packets during command replies. Check removals by the entity IDs
  seen at launch, including before any cleanup command.
- For short frozen arrow traces use `newArrowClock` to keep command
  round trips within the 20-frame tracker interval. Track every motion
  and metadata packet across command replies, including ordinary flight
  updates when a test deliberately crosses that interval.
- Resolve relative SyncPos coordinates against a known client position before
  echoing MovePos. Seed the state with an absolute teleport and keep it current
  with any scripted client movement; raw offsets are not absolute coordinates.
- Validate both test build modes when adding shared blackbox helpers: default
  `go vet ./...` and `go test -tags blackbox -run '^$' ./tests/blackbox`.
  A vanilla-only test using tagged helpers must carry the same build tag;
  passing its tagged oracle does not prove default test compilation.
- For hopper and furnace save comparisons, wait for the fixture chunk
  to load before placing blocks or advancing time. Require a new
  `Saved the game` reply to `save-all flush` before reading regions.
  Preserve the pre-tick input counts and validate the individual slots.
  A partial official fixture is a setup failure.
  Before measuring an exact first machine tick, step a separate hopper
  in the same chunk until its cooldown decreases. Remove that hopper,
  then place the subjects. Chunk access can precede machine ticking.
  Bound the wait by elapsed time and require the exact first decrement.
  For restart probes, copy the completed save before stopping the writer.
  Check the reader’s live tick offset without editing the copied chunk.
  Use a flat world for clean-chunk controls and check its surface.
  A normally generated column may change during the steps and store a
  newer snapshot even when the machines have only counted down.
  For idle loot, compare the live slots with the saved table and seed
  before editing the chunk and check a fresh copy after the edit.
- Synchronize protocol fixtures with observed packets or queried game ticks.
  For held-item tests, complete Play admission and observe the installed
  inventory slot. A silent use control needs the exact action acknowledgment
  and a following owner receipt while the packet capture remains active.
  An observed block-state change can arrive as a single-block or section
  update. Verify column residency and capture both formats through an
  observed world-tick boundary. Placement comparisons retain entire
  reads across chat markers. Verify completed column batches and separate
  setup writes from the click with measured game time.
  A radius-scoped Block Event can arrive before its column does. Require
  the destination Chunk Data and completed batch before testing tracked
  state updates after a teleport.
  Terrain-load grace checks establish the quiet client's actual admission,
  then measure the relevant ticks before sending a single distinct use.
  Verify the acknowledged sequence and exact editor target.
  A command reply does not prove an earlier editor packet has been applied.
  Keep capture active across barriers; do not drain away the spawn/update
  packets that establish a later assertion's preconditions. Decode spawn LpVec3
  before angles; distinguish fresh body and head tracking. A pitch-only silence
  control needs an authoritative pitch receipt and actual player ticks. Complete the client
  terrain-loaded notification before entity interactions. For RUN or block-use
  timing, observe the applied controller/block state after the single action;
  command feedback alone can precede its application. For cursor return,
  observe the actual player-inventory update before querying the result.
  When a container click depends on a previous click, observe the active
  window's changed state, target slots and cursor before echoing its state ID.
- Silent query probes need a following packet-owner receipt to distinguish
  permission rejection or missing targets from an unread or stalled connection.
  Separate operator permission from game mode and query another player too.
- Invalid-packet probes must await the typed disconnect and actual connection
  closure. A subsequent chat reply can overtake a queued movement kick.
- An automatic movement echo can normalize yaw after teleport. Immediate command
  angle probes should exclude movement ingress or capture inside an atomic
  function; retain actual teleport/chunk acknowledgements for physical actions.
- Source-level mutation probes must query intended and unintended dimensions
  and check typed dimension/position arguments. Matching broken add/query
  handlers can otherwise agree on the wrong world. Cover primitive and batch
  leaves, including positioned-before-in coordinate-scale order.
- Executor-binding probes should retain distinct caller/other-player inventory
  sentinels and a nonplayer executor; cover scheduled neutral-source execution.
- For exact tick windows, freeze, use `/tick step N`, and observe completion
  through game time. `/tick sprint N` is asynchronous and measured 26.2
  advances N+1 ticks; wall-clock sleeps are not an exact tick counter.
- A frozen command poll is not a player frame. Compare independent base and
  living counters against actual play_time with world age fixed. Establish
  matching mode, health and admission before attributing physiology differences.
- Count consecutive watched-player `play_time` scoreboard updates on the
  same observer stream for tracker cadence. Anchor ingress-triggered packets
  between observed frames and use socket deadlines for liveness.
- Reconstruct the latest tracked position and ground flag from the observer's
  spawn, absolute and relative packets before asserting movement deltas.
  Check that the grounding receipt belongs to the current setup.
- Separate a periodic predicate's phase from evidence that its entity tick ran.
  Test a due-age tick and a second call with no age advance; distinguish fresh
  respawn body clocks from live dimension-transfer continuity.
- Check effect pulse counts with uncapped health, since a health cap can hide
  a lost final callback. Pair one-tick effects with zero-duration negatives.
- Distinguish instantaneous status tick semantics from direct potion doses.
  Use a frozen mob and unchanged game time to test add/re-give causality before
  any entity tick; preserve separate uncapped multi-tick and scaled-dose controls.
  For direct Saturation, assert food pools, consumed item and absence of active
  status together; keep arrow stored-effect origins separate.
- Player cooldowns, dimension refresh and advancement scans use player ticks. Observe `play_time`
  after the relevant item/update receipt; world tick steps and wall-clock sleeps
  do not prove that a player cooldown has elapsed. Before releasing a one-shot
  held-use probe after world stepping, observe the player pass that processes it.
  Preserve exact outcome checks. Held-use age and remembered-contact cooldown
  can use different clocks; pin player-only waits and explicit simulation deltas
  independently instead of treating one successful hit as proof of both.
- Conditional command witnesses and their barrier waits must match the exact
  decoded `/say` message body. Substrings can match syntax-error echoes,
  sender names or unconditional suffix markers. Establish block-entity creation
  before sending an editor packet, then observe its applied update receipt.
- Cap/category fixtures must observe the whole eligible domain. Capture global
  counts and new entity IDs/positions before changing retry budgets or blaming
  production; a valid spawn outside a counted arena can consume the cap.
- Pickup probes should establish source pairing before allowing collection,
  then assert actual source/recipient IDs, XP or inventory changes, count and
  retirement together. Keep world age separate from admitted player frames.
  For a cold pickup, query from the console before login after observing
  empty-server game ticks. Check both saved UUIDs, the actual delay and
  the criterion on separate admitted steps. For a frozen throw, check the
  first position packet between the two stack metadata receipts.
- Initial play readiness does not prove destination visibility after a teleport.
  Before transient-entity probes, observe the arena chunk and authoritative
  actor position; retain the original spawn/survivor/outcome assertions.
- For precipitation, confirm the destination batch and observe rain strength,
  effective biome and exact game-time deltas. Warm rain before placing water
  so scheduled fluid flow cannot change the frozen starting arrangement.
- Physics fixtures must witness the actual block state around the measured tick.
  A requested farmland state can become dirt under a solid cover. Inspect full
  aggregate results and both native/Go failure rows before claiming a baseline.
- For unsupported player motion, verify clearance across the body and its
  downward travel. Measure contact near a surface in a separate fixture.
- For randomized physics, use geometry to select a direction and pin impulse
  bounds plus displacement/velocity relations. Observe the exact first tick;
  unrelated random samples and accumulated impulses are not exact parity pins.
- Capture filters must explicitly retain large packets relevant to a probe.
  Use `setCaptureLimit` to change the limit on a running chat sink, or set
  it while holding the sink mutex for a coordinated capture edit.
  Advancement tab updates can exceed 4 KiB; decode runtime definitions and
  assert meaningful counts before comparing geometry or progress.
- For item-on-block interactions, verify default block/menu priority as well
  as selected-hand state and cost. Check effect recipients separately: the
  acting client can predict sounds/particles that only observers receive.
  Open-viewer continuity requires a usable menu backed by the same live object.
- Keep persistent component codec defaults distinct from item prototype defaults.
  An explicit empty component can differ from absence. For effect/spawn ordering,
  establish positive tracking first; batched block packets do not expose internal
  state-mutation order by themselves.
- Restore low command-sequence/fork limits before execute-based witnesses.
  Distinguish unknown-objective errors from missing-score false conditions,
  and decode nested typed error components rather than matching raw text.
- Function probes must distinguish empty/missing groups from nonempty functions
  without return: their execute-store callbacks differ. Confirm loader acceptance
  separately from a codec's partial result, including function permission level.
- Mixed avatar/session tests must await actual owned avatar retirement before
  direct legacy session teardown; Close can return before queued retirement.
- For native method experiments with injected state, list every injected field
  and distinguish method behavior from real construction/world admission. Test
  reset followed by movement before sampling; do not infer reset semantics.
- Damage-source bypass checks must use the responsible cause/direct identity,
  not kill-credit attribution. Pin health, feedback and command success/result
  stores independently; rejected damage need not reject physical contact.
  For mount transitions, require actual passenger unlink and position receipts.
  Separate source invulnerability from hurt cooldown rejection, and bind vehicle
  client IDs to observed saved identity when requested summon UUID is unsupported.
- Observe passenger-list transitions from a separate admitted client that stays
  unmounted. Native filters recipients whose own membership changed; a stale
  former-rider stream is not an unlink failure. Retain actual ordered rider IDs,
  authoritative vehicle relations and independent live/saved views. For two
  riders, use a third observer and compare all three admitted-frame counters.
- Pair raw/effective attribute queries with the physical consumer outcome. For
  healing, clear prior instant effects and observe actual player ticks before
  asserting Health; raising a maximum alone does not heal.
- Snapshot player-owned state before common retirement removes its entity.
  Native permanent effect modifiers must retain their active identity/duration;
  identifier prefixes alone do not establish ownership. Distinguish raw saved
  bases from post-load ability overrides and float32 storage from double queries.
- For exact scheduled callbacks, observe applied completion without advancing
  beyond the original deadline; game time alone can precede callback completion.
  Loaded predicates are not queue-activation witnesses and must not generate
  their own readiness. Preserve dormant relative versus blocked absolute delays.
  Distinguish FULL/admission loss, resident detachment, serialization and physical
  discard. Reticketing must invalidate stale save completions; already-collected
  callbacks are independent of future container membership.
- Reconcile completed IO independently of current controller presence or shutdown.
  A new-submission guard must not discard completion accounting. Pin last-player
  loss followed by full save, stale reticket completions and write failure/retry.
  Negative future-row probes must assert zero provider calls: retirement must not
  materialize chunks merely to save them. Automatic disk completion requires new
  saved state, not file existence or a full-save shortcut.
- Cross-dimension persistence predicates need actual destination readiness.
  A dedicated loader can establish it without moving the editor or changing
  later unqualified command contexts. Preserve strict saved-state assertions.
- Persistence probes must copy the completed save before shutdown can replace it.
  A preexisting file is not a completion receipt: verify new identifiers, types
  and deadlines. Save workers serialize detached snapshots captured by the
  simulation owner, never mutable runtime queues.
- Selective-save probes must change an unselected live neighbor and verify its
  prior disk bytes/timestamp survive. Read selected terrain and queued work with
  native before claiming writer compatibility. Serialize all same-region writers;
  selective storage support does not establish runtime unloading or IO fencing.
- Distinguish writer compatibility from loader support. Native readback of a
  Go save proves the written format and native behavior; Go restart preservation
  needs its own loading/expiry controls. Assert original deadlines before changing
  a copied fixture to allow startup time.
- Decode unordered registry-keyed state by ID while retaining strict counts,
  duplicate/missing-ID checks and typed value assertions. Positional map order
  is not a clock synchronization guarantee.
- Reject nonfinite values explicitly in numeric tolerance/range assertions;
  comparisons against NaN can otherwise pass silently.
- Pin actual raw summon hydration as well as direct load helpers: some entity
  branches return before generic applyEntitySave. Preserve one-dose retirement
  guards and split food/status/lifetime receipts when diagnosing cloud effects.
  For splash no-status assertions, require a positive companion effect on the
  same recipient so a missed throw cannot masquerade as correct dispatch.
- Pin gameplay-relevant behavior, not wall-clock timing minutiae the
  vanilla server itself does not hold stably (boot-dependent phase
  constants, host-sag wobble in a paced loop). Verify functionally on
  the packet level that the servers work the same — exact counts and
  kinds, tick-relative structure such as one-per-N-tick spacing with
  no slot skipped or doubled, packet bodies — and size any
  wall-clock guard only to catch gross divergence, from measurement,
  never to mirror vanilla's own jitter.
- Each server leg must independently satisfy meaningful expected values.
  Equal empty captures, stale menu caches or a decoder that truncates unknown
  definitions do not establish parity. Diagnose fixture failures on an
  unchanged baseline before changing production code or expectations.
- Vanilla legs of a test boot the real jar per test — each is slow
  (~seconds), so run the tests you touched, not the whole suite, while
  iterating.

## Commits and pushing

- Push directly to `master`; no PRs, no force-pushes.
- Commit style: lowercase, terse, area-prefixed — e.g.
  `enderman: TakeBlockGoal/LeaveBlockGoal + CARRY_STATE wire/save parity`,
  `panic flee: PanicGoal 40t window, random ±5/±4 targets`.
- Commit code + test + the GOAL.md slice entry together, one commit per
  slice.
- Never commit `vanilla/` (the jar, unpacked versions, generated data —
  gitignored), `*.test`, or world output files.
- Never commit copied Mojang source, decompiled source, disassembly,
  or translated implementation structure. Existing `*_gen.go` factual
  tables are produced by `tools/gen*` reading jar/datagen/report inputs,
  including bytecode inspection by some generators; regenerate them
  rather than hand-editing. Do not commit raw jar or datagen dumps.
- `go run ./tools/genregistries` reads `vanilla/reports` first and falls
  back to `vanilla/generated/reports` when the first directory is absent.
  It emits the equipment defaults and the item ID ranges for each
  default component with the other registry tables. Component membership
  requires one item report per registry entry.
- Regenerate per-entity attribute membership and bases with the public
  getter workflow in `tools/genattrs/README.md`. Check every shared
  living attribute as well as type-specific additions and overrides.
- Reproduce block explosion resistance with `tools/genblast/README.md`.
  A fresh import must match the block IDs in the registry report.
  Preserve explicit zero values when checking table coverage.
- Attribute registry metadata is reproduced through `tools/genattrmetadata/README.md`: public Java getters → factual TSV → independent Go generator.
- Default kinetic component facts use `tools/genkineticmetadata/README.md`.
  Bind public item component initializers through the vanilla lookup; bootstrap
  alone leaves holders unbound. Preserve promoted floats and named condition
  roles independently from runtime evaluation.
- Default armor modifier facts are reproduced with `tools/genarmorattrs/README.md`;
  preserve zero modifiers, slot restrictions and promoted float values.
- New measurement and generation slices must record their source class
  (wire observation, public documentation, report/datapack, or bytecode
  inspection), tool/version and input checksum when applicable, plus
  the corresponding differential or scripted test. Existing artifacts
  do not yet have a complete provenance manifest; do not imply that
  documenting the workflow audits their history.

## Conventions in the code

- Mob/entity goals are modeled per vanilla class/goal names in
  `internal/server/mob.go` and family files (e.g. `enderstare.go`,
  `followowner.go`, `caravan.go`) — comments cite the measured vanilla
  behavior (class/method context), not just what the code does.
- Tick ordering matters: where a step sits relative to the
  `isEffectiveAi` (NoAI) gate and other goals is part of the parity —
  the comments around `mobTickStep` document the measured order.
- `Entity` carries the wire metadata fields; `mobsync.go` flushes
  `MetaDirty`/`PosDirty` via `mobSyncFlush`.
- Generated tables (`*_gen.go`) come from the vanilla datapack/jar via
  `tools/gen*` — never hand-edit them.

## Environment notes

- Discover installed Go/JDK paths rather than assuming a workstation path.
  In the current managed workspace, `source /workspace/mcgo-tools/activate.sh`
  selects Go 1.27.3 and Temurin 25.0.5+8. Minecraft 26.2 needs JDK 25
  (class-file major version 69).
- On this four-core managed host, limit real-oracle runs to two JVMs using
  `/tmp/mcgo-oracle.lock` and `/tmp/mcgo-oracle-secondary.lock`, one lock per
  top-level test invocation. These paths are local coordination conventions,
  not prerequisites for other environments. A second concurrent JVM can sag
  a pacing-window pin running in the other invocation by ~2 frames
  (measured: frozen-cadence consecutive gaps 57.75/60.57 while a parallel
  verification JVM booted; the same pin passed 60 ± 0.05 sequentially) —
  batches containing frame-window pins get one lock, sequential only.
- Vanilla measurements for mob goals use the unpacked jar at
  `vanilla/versions/26.2/server-26.2.jar` (created by running the
  bundler jar once, e.g. the datagen command in README.md).
- The flat blackbox world runs `spawn-monsters=false` +
  `spawn-animals=false` — tests summon mobs explicitly.
- `/tick sprint` on vanilla is ASYNC: commands queued behind it
  interleave mid-sprint. Wait for the `commands.tick.sprint.report`
  chat before reading post-sprint state.
- Real-client playtesting: `.agents/skills/testing-mc-go-real-client/`
  has the launch recipe and the debugging checklist for kicks.
  On dimension changes record the destination column and Player Loaded
  independently. Confirm the rendered hotbar against inventory packets
  and a live query before using the carried item. For cold entity UUID
  warnings compare the original saved roots to Add Entity identities,
  client warnings and the final saved roots on independent world copies.
  For player inventory clicks compare menu revisions from the initial
  snapshot through the cursor clear. Check intermediate stack counts,
  the reopened menu and a cold join on a copy of the saved world.
  For a partially cooked item, compare live menu timers and slot counts
  with the saved chunk after a confirmed flush. If only the timers changed,
  preserve the first snapshot before marking the chunk for a second save.
  For trades, compare offer uses, both payments, returned slots and XP.
  On a cold join retain the merchant UUID when comparing menu titles.
  When taking a recipe, compare each predicted result against the
  intermediate previews. Check crafted counts and advancement criteria
  in both saves as well as the stacks displayed on reconnect. Keep the
  original list order for player Inventory comparisons. Include occupied
  slots on both sides of the hotbar and main inventory boundary.
  When recording player number-key swaps, include the offhand and
  displaced equipment. Record repeated preview packets individually
  and check both Inventory and equipment on a cold join. Separate
  one-click and three-packet drag traces before comparing revisions.
  For recipe drops, freeze before seeding and record each item spawn
  between previews. Compare both drop counters and crafted counts.
  Check the saved advancement criteria even when all stacks match.

When replacing legacy command-context swaps with explicit source frames, audit
every spatial consumer for position, dimension and rotation. Pin direct,
function and scheduled neutral-source dimension changes, plus public frontend
lifecycle/window regressions. Preserve exact pose assertions; change an old
expected value only after an independent native measurement establishes it.


Command eye constants are reproduced with tools/gencommandeyes/README.md:
public dimension getters and static dimension objects produce a normalized
fixture, then an independent stdlib generator emits float32 tables. Registry
dimensions alone do not prove runtime pose, baby inheritance or scale behavior.


Local command-coordinate numerics are reproduced with
`tools/probecommandmath/README.md`: public API observations form the factual
corpus; independent Go geometry must match declared float widths and phase
boundaries. Keep complete sample membership checks and a command-consumer wire
pin. Basis equality alone does not prove arbitrary weighted-sum ordering.


Facing-command numerical facts are reproduced with
`tools/probefacingmath/README.md`, including an independent constant derivation.
Keep source position/executor distinct from selected facing targets. Record the
measured finite command domain; matching float-degree consumers does not imply
bit-identical intermediate atan values or arbitrary nonfinite behavior.


When sampling relative saved timers, a clean native save may leave old chunk bytes. Require an independently new persisted marker in the same compound as the timer before declaring automatic unload complete; equal game time and delay can describe an earlier save. Keep activation, FULL loss, serialization, physical discard and cold timer behavior distinct.


For shulker lid movement probes, require a fresh position sync and
a successful move to the start of the probe. Wait for the matching
block-entity query reply before sampling each attempted move. An
immediate position command can return the earlier pose.

For NPC environmental fixtures, freeze setup and reads, validate actual blocks and bodies, and prove exact world-step completion through game time. Player frames require separate receipts; preserve original health, fire, freeze, melt and retirement outcomes when repairing synchronization.


A capped freeze counter does not establish its increment: use independent uncapped player-frame windows in normal and frozen worlds. Native zero TicksFrozen is omitted, so assert canonical membership rather than an explicit zero tag. Keep stationary, re-entry and movement-path exposure claims separate.


Base entity dimensions and first unrotated attachment facts are reproduced by
`tools/genentitybounds/README.md`. Preserve existing runtime class/pose overrides;
type-record attachment defaults are not interchangeable with live vehicle seats.

Presence and a zero component value are separate facts. Pin absent, explicit
zero and nonzero through ingress, persistence and a physical consumer. Creative
slot probes need an actual packet-owner receipt and a retained-state sentinel;
a following chat command does not prove the slot edit was applied.


Resource overrides must follow toolchain activation. This workspace activation
sets GOMAXPROCS=4, and work/run-oracle.sh sources it again; use
`work/run-oracle.sh env GOMAXPROCS=2 ...` when requesting a two-thread oracle.
Record the effective environment rather than assuming an outer export survived.

On this shared four-core workspace, limit new compilations to two build slots
(`/tmp/mcgo-build-a.lock` and `/tmp/mcgo-build-b.lock`). Hold a slot for build,
vet or test-binary compilation, then release it before executing tests or waiting
for an oracle slot. Compile blackbox binaries before taking the JVM lock; CPU
contention during startup can consume the harness readiness budget.


Entity persistence changes must pin supported deletion/movement alongside opaque
roots and passenger composites. Check serializer capability before hydration;
preserve failed submission footprints and reject stale load receipts. Verify
unselected compressed payloads/timestamps and physical source-slot authority.
Run socket-dependent regression tests with local networking enabled. Execute
precompiled test binaries from their package directory so relative fixtures resolve.

Entity-region tests must distinguish native zero-byte unused files from nonzero
corruption, and unregistered passenger IDs from registered entities lacking
serializers. Pin valid siblings, standalone opaque roots and the first selected
write into a native empty file.

Distinguish original generator inputs from edited live blocks/biomes in structure
commands. Establish positive original and edited-biome witnesses before choosing
a source callback; preserve natural-generation and unsupported-context behavior.

For saved numeric limits, separate absent/wrong-type defaults from valid zero,
negative and wrapped values. Pin actual deadlines and elapsed-state continuity
through live edits; a runtime positive-only fallback can hide an ingress bug.

A full verification can compile uniquely named package test binaries with
`go test -c` under a build slot, then release the slot and execute every binary
from its own package directory. Preserve complete `go list ./...` test-package
membership, default/tagged build modes, executable hashes, logs and exit codes;
no-test compilation is a build check, not behavioral proof. Bound runtime workers
separately from native JVMs. When reclaiming compiler cache, hold both build slots
and check that no compiler is active; preserve sources, patches, logs and explicit
verification binaries. Cache eviction alone is not a source change.

Distinguish dying state from physical removal in persistence checks. Preserve
root/passenger topology and saved Health/DeathTime through actual damage, native
save/read and cold restart; pin remaining countdown and no replayed callbacks.
Startup game time can advance before corpse admission, so inspect independent
corpse counters. Identify deliberately injected credit/session fields in guards.

Separate an isolated clear/reset method from its later world-contact settlement.
Retain positive and increasing-inactive counter controls; normalization must not
erase progress toward ignition. Pace eventual-outcome probes by actual admitted
frames, not by the number of read-only polls.

Entity position quantization facts are reproduced with tools/probeentityposition.
Pin signed half ties and adjacent representable doubles; Go math.Round has a
different negative-half convention. Establish equal physical positions before
attributing a relative packet mismatch to quantization. Keep raw packet arrays
when normalizing only independently observed native timing variability.

For dimension callbacks, witness pending and refreshed collision boxes separately
from effective attributes, saved Pos and independently observed live position.
Keep resize before the existing tracker flush and pin its cadence; a second flush
can shift packet phase. Retain zero movement packets in timing checks, and record
raw arrays before normalizing independently measured native arrival variation.
A position-sync packet is physical movement only when its absolute position
changes the preceding decoded wire position. Establish that position from the
controlled spawn and apply every relative delta in order; retain all raw syncs
and test tracker periodicity separately instead of silently dropping packets.
A valid raw summon that fails hydration is a separate production defect, not an
unsupported fixture; preserve that red case when narrowing command-based probes.

Native functions can suppress ordinary command feedback. For an atomic
physiology snapshot, store all values and the admitted-frame counter inside the
function, then query the stored scores outside it. Require a function receipt
and every field; a marker alone does not prove suppressed queries were observed.
Report sampled threshold brackets honestly rather than inventing an unseen frame.

Raw summon attribute probes must inspect saved instances before queries that can
materialize them. Pin raw base, effective value, permanent modifier identity,
amount and operation alongside a physical consumer. Distinguish raw summons,
live edits and cold restoration: class overrides can change effective maximum
health before a living frame caps Health. A normalized cold record does not
establish the ordering for an initially over-maximum record.

Automation probes must witness input items, counts, cooldown and actual enabled
block state before stepping. Keep command ingress separate from transfer logic;
if the setup route is defective, preserve its own red case and rerun unchanged
production with the corrected fixture. Use player-free controls and a positive
fresh-menu advancement alongside absence of credit after automated unpacking.

Scaled attachment coordinates can retain double arithmetic even when dimensions
and scale are floats. Measure the live point before changing legacy constants;
do not cast every attachment to float32. Bind ordered passenger IDs to saved
UUIDs, and retain atomic pre-callback positions alongside admitted-frame seats.
A frozen world clock does not prove that a player-mounted vehicle did not tick.

Measure command-cache lifetime across edits, repeated calls, saves and cold
reloads; one successful invocation does not establish retention. Tie retained
metadata to the actual resident identity, test GC and replacement, and prove
that missing-column checks do not invoke a provider. Keep temporary runtime
maps out of saved data and natural generation caches. A copied-save restart
needs a positive freshly changed terrain receipt, not only a map-count check.

Health/max-health probes must distinguish raw, live merge and actual cold restore
before an admitted tick. Retain normalized records, valid Owner state, actual
damage and no-heal controls. An unfrozen sleep-paced query can observe a later
clamp; applied damage need not equal a class maximum’s additional normalization.

Keep measured native world output in ignored evidence, with hashes and an
explicit fixture-input recipe. An opt-in fixture test skipped by default is
not a proof receipt. Bind restart packets to saved UUIDs, preserve pairing
through readiness, and distinguish entity-only export from whole-world saves.
Reproduce the exact pre-save mutation before attributing an encoding failure.

For exposure-rate geometry, retain source-cell receipts and full-double position
checks: rounded coordinates can erase a small support gap. Preserve old numeric
expectations when correcting a fixture’s geometry only after independent native
measurement establishes that geometry. Separate settled post-movement windows
from the immediate packet-to-frame transient and full movement simulation.

For normal-world structure comparisons, witness the actual loaded height column,
including leaves and other decoration, before treating a final frame difference
as a placement defect. A protected initial spread target does not protect blocks
lower in an unconditional debris drip. Preserve the failed geometry assertions;
when generator decoration differs, measure and pin an explicit matching live
column on both servers and scope the proof to that input. Do not claim untouched
whole-terrain parity from a controlled canopy fixture.

A stored zero is not a count receipt when the underlying command can fail.
Keep fill/clone/blocks comparison volumes below their limits, require admitted
success-or-empty replies for every count band, and sum exact results. Preserve
oversized-volume or premature-readiness attempts as invalid fixture evidence,
not production RED or native output variation. Freeze corrected source and
expectations together before unchanged-baseline and candidate comparisons.

Native block-property names do not establish property identity. When a behavior
reads a named property from another block family, inspect the public property
domains and equality and pin a runtime neighbor control before matching it.
