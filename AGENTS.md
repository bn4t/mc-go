# AGENTS

Conventions for agents (human or AI) working in this repo.

- [Project shape](#project-shape)
- [Workflow: parity slices](#workflow-parity-slices)
- [Testing](#testing)
- [Commits, pushing, and generated tables](#commits-pushing-and-generated-tables)
- [Conventions in the code](#conventions-in-the-code)
- [Environment notes](#environment-notes)

## Project shape

mc-go is a clean-room Minecraft Java Edition 26.2 (protocol 776) server in Go,
stdlib only. See [README.md](README.md) for build/run and the clean-room rules
— they are hard constraints, not style.

## Workflow: parity slices

Work lands in small, independently verified **slices**. Each slice:

1. **Measure** vanilla behavior first. Sources of truth, in order:
   - the wire: run the vanilla jar and observe the actual packets (the blackbox
     harness does exactly this), and
   - `javap -c -p -cp vanilla/versions/26.2/server-26.2.jar <class>` for
     constants, order-of-operations, and branch behavior. Existing workflows use
     bytecode measurement and factual table extraction; this is not a formal
     independent-team clean-room process. Do not copy source, decompiled source,
     disassembly, or implementation structure into Go code. Write the
     implementation independently and pin its observable behavior with tests.
2. **Implement** in Go, matching measured semantics — not an approximation of
   them.
3. **Pin** it with a differential blackbox test (`tests/blackbox/`) that runs
   against both servers, or a scripted-client test when vanilla has no
   counterpart.
4. **Log** the slice at the end of `GOAL.md`'s progress log in the established
   `## Slice — <name> (<date>)` format with **Measured** / **Implemented** /
   **Pinned** bullets, and flip the parity-matrix checkbox notes when a matrix
   item's coverage changed.
5. **Document** changed setup, user-visible capabilities and remaining limits in
   [README.md](README.md) (high-level summary, flags, setup),
   [docs/capabilities.md](docs/capabilities.md) (detailed per-subsystem
   behavior), [ARCHITECTURE.md](ARCHITECTURE.md) (runtime architecture and
   benchmarks), or [docs/subsystem-mechanics.md](docs/subsystem-mechanics.md)
   (detailed subsystem mechanics) as applicable. Update this file and the
   relevant `.agents/skills/*/SKILL.md` when a verified workflow changes. Record
   evidence and limitations; a passing subset is not full parity.

`GOAL.md` is append-mostly: new slices go at the bottom of the progress log;
matrix checkboxes get edited in place with short notes. Do not restructure the
file.

## Testing

```sh
go build ./...                                     # must stay clean
go vet ./...                                       # default build mode
go test ./internal/...                             # unit tests
go test -tags blackbox -run '^$' ./tests/blackbox  # tagged build check
MCGO_BLACKBOX=1 go test -tags blackbox -count=1 -run TestX ./tests/blackbox/   # one pin
MCGO_BLACKBOX=1 go test -tags blackbox -timeout 45m -count=1 ./tests/blackbox/ # full suite
```

### Build modes, prerequisites, and verification exports

- Blackbox needs `java` (JDK 25) on `PATH` and `vanilla/server-26.2.jar` — fetch
  + datagen per [README.md](README.md#requirements).
- `MCGO_TARGET=host:port` diffs an external server against vanilla.
- Vanilla legs of a test boot the real jar per test — each is slow (~seconds),
  so run the tests you touched, not the whole suite, while iterating.
- Validate both test build modes when adding shared blackbox helpers: default
  `go vet ./...` and `go test -tags blackbox -run '^$' ./tests/blackbox`. A
  vanilla-only test using tagged helpers must carry the same build tag; passing
  its tagged oracle does not prove default test compilation.
- Verify the committed tree from an immutable `git archive` export before
  pushing. With concurrent agents, test committed HEAD plus only the slice's
  owned patch; unrelated in-progress files can invalidate a test result. Stage
  exact owned patches and new files, preserving other agents' work. Verify
  overlay file hashes in the export and require actual named tests to run.
  `git apply` in an untracked nested export can discover the outer repository
  and skip paths; an exit-zero no-tests result is not a successful behavioral
  check.

### Load and capacity benchmarks

- Use the opt-in `TestCapacityFrames` and `TestCapacityTCP` workloads in
  [ARCHITECTURE.md](ARCHITECTURE.md#single-world-capacity). Preserve the exact
  revision, settings, CPU and memory limits, and complete output.
- Report active movement, block completions, skipped actions, drain delay, and
  tail latency alongside TPS. Compare `frameMS` and `ownerWaitMS` alongside the
  world timer, and include the input snapshot delay and unmatched count with
  backlog measurements.
- For TCP write comparisons, record `serverWrites`, `writesUpTo128`,
  `wireBytes`, `clientBatch`, and `trackingWriteInterval` alongside payload and
  completed gameplay. Hold client batching constant when testing the server
  timer. Record the zero-interval control on the same binary. A shorter or
  failed run provides diagnostic data only.
- Record `MCGO_TCP_GROUP_SIZE` and the reported group count and pitch when
  separating player groups. Keep the default shared grid as a control and
  distinguish movement packets from global locator traffic.
- Use `MCGO_TCP_SEAMS=1` and spacing 16 for a separate moving-window workload.
  Report center changes and incomplete views as well as actions.
- Run throughput trials without unrelated builds or game instances. Repeat small
  correctness trials under the race detector separately.

### Synchronization, clocks, and packet capture

- **Socket phase deadlines:** Socket deadlines are absolute across
  login/configuration/join unless reset. Set the readiness budget before those
  reads; a streaming deadline set after Join cannot prevent expiry inside Join
  readiness. Preserve stream assertions.
- **Exact tick windows:** Freeze, use `/tick step N`, and observe completion
  through game time. `/tick sprint N` is asynchronous and measured 26.2 advances
  `N+1` ticks; wall-clock sleeps are not an exact tick counter.
- **Player frames vs frozen polls:** A frozen command poll is not a player
  frame. Compare independent base and living counters against actual `play_time`
  with world age fixed. Establish matching mode, health and admission before
  attributing physiology differences.
- **Protocol fixture synchronization:** Synchronize protocol fixtures with
  observed packets or queried game ticks. For held-item tests, complete Play
  admission and observe the installed inventory slot. A silent use control needs
  the exact action acknowledgment and a following owner receipt while packet
  capture remains active. An observed block-state change can arrive as a
  single-block or section update — verify column residency and capture both
  formats through an observed world-tick boundary. Placement comparisons retain
  entire reads across chat markers. Verify completed column batches and separate
  setup writes from the click with measured game time. A radius-scoped Block
  Event can arrive before its column does; require the destination Chunk Data
  and completed batch before testing tracked state updates after a teleport.
  Terrain-load grace checks establish the quiet client's actual admission, then
  measure the relevant ticks before sending a single distinct use. Verify the
  acknowledged sequence and exact editor target. A command reply does not prove
  an earlier editor packet has been applied; commands overtake packets that
  wait for the next tick on both servers. When the body format of a gameplay
  packet changes, update its entry in `play_decode.go` and the sample in
  `play_decode_test.go`; the test compares the check on arrival with the handler. `awaitPacketTick` sends a queued
  request and waits for its reply. Keep capture active across
  barriers; do not drain away the spawn/update packets that establish a later
  assertion's preconditions. Decode spawn `LpVec3` before angles; distinguish
  fresh body and head tracking. A pitch-only silence control needs an
  authoritative pitch receipt and actual player ticks. Complete the client
  terrain-loaded notification before entity interactions. For RUN or block-use
  timing, observe the applied controller/block state after the single action;
  command feedback alone can precede its application. For cursor return, observe
  the actual player-inventory update before querying the result. When a
  container click depends on a previous click, observe the active window's
  changed state, target slots and cursor before echoing its state ID.
- **Prediction batches:** The ticking-state packet only announces the rate. Wait
  for an independent acknowledgment before sending the full group in one write.
  Keep exact VarInt bodies and check the next reply to catch duplicate or
  intermediate acknowledgments.
- **Capture limits and large packets:** Capture filters must explicitly retain
  large packets relevant to a probe. Use `setCaptureLimit` to change the limit
  on a running chat sink, or set it while holding the sink mutex for a
  coordinated capture edit. Advancement tab updates can exceed 4 KiB; decode
  runtime definitions and assert meaningful counts before comparing geometry or
  progress.
- **Silent queries and invalid packets:** Silent query probes need a following
  packet-owner receipt to distinguish permission rejection or missing targets
  from an unread or stalled connection. Separate operator permission from game
  mode and query another player too. Invalid-packet probes must await the typed
  disconnect and actual connection closure — a subsequent chat reply can
  overtake a queued movement kick.
- **Functional parity vs host jitter:** Pin gameplay-relevant behavior, not
  wall-clock timing minutiae the vanilla server itself does not hold stably
  (boot-dependent phase constants, host-sag wobble in a paced loop). Verify
  functionally on the packet level that the servers work the same — exact counts
  and kinds, tick-relative structure such as one-per-N-tick spacing with no slot
  skipped or doubled, packet bodies — and size any wall-clock guard only to
  catch gross divergence, from measurement, never to mirror vanilla's own
  jitter.
- **Independent legs and numeric hygiene:** Each server leg must independently
  satisfy meaningful expected values. Equal empty captures, stale menu caches or
  a decoder that truncates unknown definitions do not establish parity. Diagnose
  fixture failures on an unchanged baseline before changing production code or
  expectations. Reject nonfinite values explicitly in numeric tolerance/range
  assertions; comparisons against `NaN` can otherwise pass silently.

### World, chunks, movement, and physics

- **Multi-hop portals:** Observe each dimension change, accept the destination
  teleport, and require a completed batch containing that position. Drop old
  columns on respawn. Measure elapsed game ticks and the live `PortalCooldown`
  before testing the return trip. Include advancement packets from login through
  the post-arrival ticks.
- **Relative teleports and movement echoes:** Resolve relative `SyncPos`
  coordinates against a known client position before echoing `MovePos`. Seed the
  state with an absolute teleport and keep it current with any scripted client
  movement; raw offsets are not absolute coordinates. An automatic movement echo
  can normalize yaw after teleport; immediate command angle probes should
  exclude movement ingress or capture inside an atomic function, while retaining
  actual teleport/chunk acknowledgements for physical actions.
- **Projectiles and arrows:** For projectile tests across chunk seams, wait for
  every lane column before setting up the range. Count frozen world steps and
  record packets during command replies. Check removals by the entity IDs seen
  at launch, including before any cleanup command. For short frozen arrow traces
  use `newArrowClock` to keep command round trips within the 20-frame tracker
  interval. Track every motion and metadata packet across command replies,
  including ordinary flight updates when a test deliberately crosses that
  interval.
- **Precipitation:** Confirm the destination batch and observe rain strength,
  effective biome and exact game-time deltas. Warm rain before placing water so
  scheduled fluid flow cannot change the frozen starting arrangement.
- **Physics, collisions, and exposure geometry:** Physics fixtures must witness
  the actual block state around the measured tick — a requested farmland state
  can become dirt under a solid cover. Inspect full aggregate results and both
  native/Go failure rows before claiming a baseline. For unsupported player
  motion, verify clearance across the body and its downward travel; measure
  contact near a surface in a separate fixture. For randomized physics, use
  geometry to select a direction and pin impulse bounds plus
  displacement/velocity relations; observe the exact first tick (unrelated
  random samples and accumulated impulses are not exact parity pins). For
  shulker lid movement probes, require a fresh position sync and a successful
  move to the start of the probe, then wait for the matching block-entity query
  reply before sampling each attempted move (an immediate position command can
  return the earlier pose). For exposure-rate geometry, retain source-cell
  receipts and full-double position checks (rounded coordinates can erase a
  small support gap); preserve old numeric expectations when correcting a
  fixture's geometry only after independent native measurement establishes that
  geometry, and separate settled post-movement windows from the immediate
  packet-to-frame transient and full movement simulation.
- **Structures, volumes, and block properties:** Distinguish original generator
  inputs from edited live blocks/biomes in structure commands; establish
  positive original and edited-biome witnesses before choosing a source
  callback, and preserve natural-generation and unsupported-context behavior.
  For normal-world structure comparisons, witness the actual loaded height
  column, including leaves and other decoration, before treating a final frame
  difference as a placement defect; a protected initial spread target does not
  protect blocks lower in an unconditional debris drip. Preserve the failed
  geometry assertions; when generator decoration differs, measure and pin an
  explicit matching live column on both servers and scope the proof to that
  input rather than claiming untouched whole-terrain parity from a controlled
  canopy fixture. A stored zero is not a count receipt when the underlying
  command can fail: keep `fill`/`clone`/`blocks` comparison volumes below their
  limits, require admitted success-or-empty replies for every count band, sum
  exact results, preserve oversized-volume or premature-readiness attempts as
  invalid fixture evidence, and freeze corrected source and expectations
  together before unchanged-baseline and candidate comparisons. Native
  block-property names do not establish property identity: when a behavior reads
  a named property from another block family, inspect the public property
  domains and equality and pin a runtime neighbor control before matching it.

### Entities, effects, attributes, and mounts

- **Tracker cadence and wire position:** Count consecutive watched-player
  `play_time` scoreboard updates on the same observer stream for tracker
  cadence. Anchor ingress-triggered packets between observed frames and use
  socket deadlines for liveness. Reconstruct the latest tracked position and
  ground flag from the observer's spawn, absolute and relative packets before
  asserting movement deltas; check that the grounding receipt belongs to the
  current setup. A position-sync packet is physical movement only when its
  absolute position changes the preceding decoded wire position — establish that
  position from the controlled spawn and apply every relative delta in order,
  retaining all raw syncs and testing tracker periodicity separately instead of
  silently dropping packets.
- **Transient entities and population caps:** Initial play readiness does not
  prove destination visibility after a teleport; before transient-entity probes,
  observe the arena chunk and authoritative actor position while retaining the
  original spawn/survivor/outcome assertions. Cap/category fixtures must observe
  the whole eligible domain: capture global counts and new entity IDs/positions
  before changing retry budgets or blaming production (a valid spawn outside a
  counted arena can consume the cap).
- **Pickups:** Establish source pairing before allowing collection, then assert
  actual source/recipient IDs, XP or inventory changes, count and retirement
  together. Keep world age separate from admitted player frames. For a cold
  pickup, query from the console before login after observing empty-server game
  ticks; check both saved UUIDs, the actual delay and the criterion on separate
  admitted steps. For a frozen throw, check the first position packet between
  the two stack metadata receipts.
- **Effects and potion delivery:** Separate a periodic predicate's phase from
  evidence that its entity tick ran; test a due-age tick and a second call with
  no age advance, and distinguish fresh respawn body clocks from live
  dimension-transfer continuity. Check effect pulse counts with uncapped health
  (a health cap can hide a lost final callback) and pair one-tick effects with
  zero-duration negatives. Distinguish instantaneous status tick semantics from
  direct potion doses: use a frozen mob and unchanged game time to test
  add/re-give causality before any entity tick, and preserve separate uncapped
  multi-tick and scaled-dose controls. For direct Saturation, assert food pools,
  consumed item and absence of active status together; keep arrow stored-effect
  origins separate. Preserve one-dose retirement guards and split
  food/status/lifetime receipts when diagnosing cloud effects. For splash
  no-status assertions, require a positive companion effect on the same
  recipient so a missed throw cannot masquerade as correct dispatch.
- **Player cooldowns and held-use clocks:** Player cooldowns, dimension refresh
  and advancement scans use player ticks. Observe `play_time` after the relevant
  item/update receipt; world tick steps and wall-clock sleeps do not prove that
  a player cooldown has elapsed. Before releasing a one-shot held-use probe
  after world stepping, observe the player pass that processes it and preserve
  exact outcome checks. Held-use age and remembered-contact cooldown can use
  different clocks; pin player-only waits and explicit simulation deltas
  independently instead of treating one successful hit as proof of both.
- **Attributes, raw summons, and healing:** Pair raw/effective attribute queries
  with the physical consumer outcome. For healing, clear prior instant effects
  and observe actual player ticks before asserting `Health`; raising a maximum
  alone does not heal. Pin actual raw summon hydration as well as direct load
  helpers (some entity branches return before generic `applyEntitySave`); a
  valid raw summon that fails hydration is a separate production defect, not an
  unsupported fixture — preserve that red case when narrowing command-based
  probes. Raw summon attribute probes must inspect saved instances before
  queries that can materialize them; pin raw base, effective value, permanent
  modifier identity, amount and operation alongside a physical consumer.
  Distinguish raw summons, live edits and cold restoration: class overrides can
  change effective maximum health before a living frame caps `Health`, and a
  normalized cold record does not establish the ordering for an initially
  over-maximum record. Health/max-health probes must distinguish raw, live merge
  and actual cold restore before an admitted tick; retain normalized records,
  valid `Owner` state, actual damage and no-heal controls (an unfrozen
  sleep-paced query can observe a later clamp, and applied damage need not equal
  a class maximum's additional normalization).
- **Damage, mounts, and scaled attachments:** Damage-source bypass checks must
  use the responsible cause/direct identity, not kill-credit attribution. Pin
  health, feedback and command success/result stores independently; rejected
  damage need not reject physical contact. For mount transitions, require actual
  passenger unlink and position receipts, separate source invulnerability from
  hurt cooldown rejection, and bind vehicle client IDs to observed saved
  identity when requested summon UUID is unsupported. Observe passenger-list
  transitions from a separate admitted client that stays unmounted (native
  filters recipients whose own membership changed, so a stale former-rider
  stream is not an unlink failure); retain actual ordered rider IDs,
  authoritative vehicle relations and independent live/saved views, and for two
  riders use a third observer and compare all three admitted-frame counters.
  Scaled attachment coordinates can retain double arithmetic even when
  dimensions and scale are floats: measure the live point before changing legacy
  constants, do not cast every attachment to `float32`, bind ordered passenger
  IDs to saved UUIDs, and retain atomic pre-callback positions alongside
  admitted-frame seats (a frozen world clock does not prove that a
  player-mounted vehicle did not tick).
- **Dimension callbacks, environmental fixtures, and state resets:** For
  dimension callbacks, witness pending and refreshed collision boxes separately
  from effective attributes, saved `Pos` and independently observed live
  position; keep resize before the existing tracker flush and pin its cadence
  (a second flush can shift packet phase), retain zero movement packets in
  timing checks, and record raw arrays before normalizing independently measured
  native arrival variation. For NPC environmental fixtures, freeze setup and
  reads, validate actual blocks and bodies, and prove exact world-step
  completion through game time; player frames require separate receipts, and
  preserve original health, fire, freeze, melt and retirement outcomes when
  repairing synchronization. A capped freeze counter does not establish its
  increment: use independent uncapped player-frame windows in normal and frozen
  worlds; native zero `TicksFrozen` is omitted, so assert canonical membership
  rather than an explicit zero tag, and keep stationary, re-entry and
  movement-path exposure claims separate. Separate an isolated clear/reset
  method from its later world-contact settlement, retain positive and
  increasing-inactive counter controls (normalization must not erase progress
  toward ignition), and pace eventual-outcome probes by actual admitted frames,
  not by the number of read-only polls. For native method experiments with
  injected state, list every injected field, distinguish method behavior from
  real construction/world admission, and test reset followed by movement before
  sampling rather than inferring reset semantics.

### Commands, functions, and inventories

- **Source frames and executor binding:** Source-level mutation probes must
  query intended and unintended dimensions and check typed dimension/position
  arguments (matching broken add/query handlers can otherwise agree on the
  wrong world); cover primitive and batch leaves, including positioned-before-in
  coordinate-scale order. Executor-binding probes should retain distinct
  caller/other-player inventory sentinels and a nonplayer executor, and cover
  scheduled neutral-source execution. When replacing legacy command-context
  swaps with explicit source frames, audit every spatial consumer for position,
  dimension and rotation; pin direct, function and scheduled neutral-source
  dimension changes plus public frontend lifecycle/window regressions, and
  preserve exact pose assertions (change an old expected value only after an
  independent native measurement establishes it).
- **Witnesses, budgets, and functions:** Conditional command witnesses and their
  barrier waits must match the exact decoded `/say` message body (substrings can
  match syntax-error echoes, sender names or unconditional suffix markers);
  establish block-entity creation before sending an editor packet, then observe
  its applied update receipt. Restore low command-sequence/fork limits before
  execute-based witnesses, distinguish unknown-objective errors from
  missing-score false conditions, and decode nested typed error components
  rather than matching raw text. Function probes must distinguish empty/missing
  groups from nonempty functions without return (their `execute store` callbacks
  differ), and confirm loader acceptance separately from a codec's partial
  result, including function permission level. Native functions can suppress
  ordinary command feedback: for an atomic physiology snapshot, store all values
  and the admitted-frame counter inside the function, then query the stored
  scores outside it, requiring a function receipt and every field (a marker
  alone does not prove suppressed queries were observed; report sampled
  threshold brackets honestly rather than inventing an unseen frame).
- **Interactions, components, caches, and sessions:** For item-on-block
  interactions, verify default block/menu priority as well as selected-hand
  state and cost; check effect recipients separately (the acting client can
  predict sounds/particles that only observers receive), and open-viewer
  continuity requires a usable menu backed by the same live object. Keep
  persistent component codec defaults distinct from item prototype defaults —
  presence and a zero or empty component value are separate facts (pin absent,
  explicit zero/empty and nonzero through ingress, persistence and a physical
  consumer). For effect/spawn ordering, establish positive tracking first
  (batched block packets do not expose internal state-mutation order by
  themselves). Creative slot probes need an actual packet-owner receipt and a
  retained-state sentinel (a following chat command does not prove the slot edit
  was applied). Mixed avatar/session tests must await actual owned avatar
  retirement before direct legacy session teardown (`Close` can return before
  queued retirement). Measure command-cache lifetime across edits, repeated
  calls, saves and cold reloads (one successful invocation does not establish
  retention); tie retained metadata to the actual resident identity, test GC and
  replacement, prove missing-column checks do not invoke a provider, keep
  temporary runtime maps out of saved data and natural generation caches, and
  require a positive freshly changed terrain receipt on copied-save restarts.

### Persistence, saves, and scheduled ticks

- **Hoppers, furnaces, and automation:** Wait for the fixture chunk to load
  before placing blocks or advancing time, and require a new `Saved the game`
  reply to `save-all flush` before reading regions. Preserve pre-tick input
  counts and validate individual slots (a partial official fixture is a setup
  failure). Before measuring an exact first machine tick, step a separate hopper
  in the same chunk until its cooldown decreases, remove that hopper, then place
  the subjects (chunk access can precede machine ticking; bound the wait by
  elapsed time and require the exact first decrement). For restart probes, copy
  the completed save before stopping the writer and check the reader's live tick
  offset without editing the copied chunk. Use a flat world for clean-chunk
  controls and check its surface (a normally generated column may change during
  steps and store a newer snapshot even when machines have only counted down).
  For idle loot, compare live slots with the saved table and seed before editing
  the chunk and check a fresh copy after the edit. Automation probes must
  witness input items, counts, cooldown and actual enabled block state before
  stepping; keep command ingress separate from transfer logic (if the setup
  route is defective, preserve its red case and rerun unchanged production with
  the corrected fixture), and use player-free controls plus a positive
  fresh-menu advancement alongside absence of credit after automated unpacking.
- **Player snapshots and unordered registries:** Snapshot player-owned state
  before common retirement removes its entity. Native permanent effect modifiers
  must retain their active identity/duration (identifier prefixes alone do not
  establish ownership). Distinguish raw saved bases from post-load ability
  overrides and `float32` storage from double queries. Decode unordered
  registry-keyed state by ID while retaining strict counts, duplicate/missing-ID
  checks and typed value assertions (positional map order is not a clock
  synchronization guarantee). For saved numeric limits, separate
  absent/wrong-type defaults from valid zero, negative and wrapped values, and
  pin actual deadlines and elapsed-state continuity through live edits (a
  runtime positive-only fallback can hide an ingress bug).
- **Scheduled callbacks, async IO, and selective saves:** For exact scheduled
  callbacks, observe applied completion without advancing beyond the original
  deadline (game time alone can precede callback completion); loaded predicates
  are not queue-activation witnesses and must not generate their own readiness.
  Preserve dormant relative versus blocked absolute delays, distinguish
  FULL/admission loss, resident detachment, serialization and physical discard,
  and ensure reticketing invalidates stale save completions while
  already-collected callbacks remain independent of future container membership.
  Reconcile completed IO independently of current controller presence or
  shutdown (a new-submission guard must not discard completion accounting); pin
  last-player loss followed by full save, stale reticket completions and write
  failure/retry. Negative future-row probes must assert zero provider calls
  (retirement must not materialize chunks merely to save them); automatic disk
  completion requires new saved state, not file existence or a full-save
  shortcut. When sampling relative saved timers, a clean native save may leave
  old chunk bytes — require an independently new persisted marker in the same
  compound as the timer before declaring automatic unload complete (equal game
  time and delay can describe an earlier save). Cross-dimension persistence
  predicates need actual destination readiness (a dedicated loader can establish
  it without moving the editor or changing later unqualified command contexts;
  preserve strict saved-state assertions).
- **Copy-before-shutdown, writer vs loader, and entity regions:** Persistence
  probes must copy the completed save before shutdown can replace it; a
  preexisting file is not a completion receipt (verify new identifiers, types
  and deadlines). Save workers serialize detached snapshots captured by the
  simulation owner, never mutable runtime queues. Selective-save probes must
  change an unselected live neighbor and verify its prior disk bytes/timestamp
  survive; read selected terrain and queued work with native before claiming
  writer compatibility, and serialize all same-region writers (selective storage
  support does not establish runtime unloading or IO fencing). Distinguish
  writer compatibility from loader support: native readback of a Go save proves
  the written format and native behavior, while Go restart preservation needs
  its own loading/expiry controls (assert original deadlines before changing a
  copied fixture to allow startup time). Entity persistence changes must pin
  supported deletion/movement alongside opaque roots and passenger composites,
  check serializer capability before hydration, preserve failed submission
  footprints, reject stale load receipts, verify unselected compressed
  payloads/timestamps and physical source-slot authority, run socket-dependent
  regression tests with local networking enabled, and execute precompiled test
  binaries from their package directory so relative fixtures resolve.
  Entity-region tests must distinguish native zero-byte unused files from
  nonzero corruption, and unregistered passenger IDs from registered entities
  lacking serializers; pin valid siblings, standalone opaque roots and the first
  selected write into a native empty file. Distinguish dying state from physical
  removal in persistence checks: preserve root/passenger topology and saved
  `Health`/`DeathTime` through actual damage, native save/read and cold restart,
  pin remaining countdown and no replayed callbacks, inspect independent corpse
  counters (startup game time can advance before corpse admission), and identify
  deliberately injected credit/session fields in guards. Keep measured native
  world output in ignored evidence with hashes and an explicit fixture-input
  recipe; an opt-in fixture test skipped by default is not a proof receipt; bind
  restart packets to saved UUIDs, preserve pairing through readiness,
  distinguish entity-only export from whole-world saves, and reproduce the exact
  pre-save mutation before attributing an encoding failure.

## Commits, pushing, and generated tables

- Push directly to `master`; no PRs, no force-pushes.
- Commit style: lowercase, terse, area-prefixed — e.g.
  `enderman: TakeBlockGoal/LeaveBlockGoal + CARRY_STATE wire/save parity`,
  `panic flee: PanicGoal 40t window, random ±5/±4 targets`.
- Commit code + test + the `GOAL.md` slice entry together, one commit per slice.
- Never commit `vanilla/` (the jar, unpacked versions, generated data —
  gitignored), `*.test`, or world output files.
- Never commit copied Mojang source, decompiled source, disassembly, or
  translated implementation structure. Existing `*_gen.go` factual tables are
  produced by `tools/gen*` reading jar/datagen/report inputs, including bytecode
  inspection by some generators; regenerate them rather than hand-editing. Do
  not commit raw jar or datagen dumps.
- New measurement and generation slices must record their source class (wire
  observation, public documentation, report/datapack, or bytecode inspection),
  tool/version and input checksum when applicable, plus the corresponding
  differential or scripted test. Existing artifacts do not yet have a complete
  provenance manifest; do not imply that documenting the workflow audits their
  history.

### Generator and probe workflows

| Tool / workflow | Scope and key invariants |
| --- | --- |
| `go run ./tools/genregistries` | Reads `vanilla/reports` first and falls back to `vanilla/generated/reports`. Emits equipment defaults and item ID ranges for each default component alongside registry tables; component membership requires one item report per registry entry. |
| [`tools/genattrs`](tools/genattrs/README.md) | Public getter workflow for per-entity attribute membership and bases; check every shared living attribute as well as type-specific additions and overrides. |
| [`tools/genattrmetadata`](tools/genattrmetadata/README.md) | Public Java getters → factual TSV → independent Go generator for attribute registry metadata. |
| [`tools/genarmorattrs`](tools/genarmorattrs/README.md) | Default armor modifier facts; preserve zero modifiers, slot restrictions and promoted float values. |
| [`tools/geneffectattrs`](tools/geneffectattrs/README.md) | Public `MobEffect.createModifiers` factual TSV and generator for effect attribute templates. |
| [`tools/genkineticmetadata`](tools/genkineticmetadata/README.md) | Default kinetic component facts; bind public item component initializers through the vanilla lookup (bootstrap alone leaves holders unbound) and preserve promoted floats and named condition roles independently from runtime evaluation. |
| [`tools/genblast`](tools/genblast/README.md) | Block explosion resistance; fresh import must match block IDs in the registry report and preserve explicit zero values. |
| [`tools/gencommandeyes`](tools/gencommandeyes/README.md) | Command eye constants from public dimension getters and static dimension objects → normalized fixture → float32 tables; registry dimensions alone do not prove runtime pose, baby inheritance or scale behavior. |
| [`tools/genentitybounds`](tools/genentitybounds/README.md) | Base entity dimensions and first unrotated attachment facts; preserve runtime class/pose overrides (type-record attachment defaults are not interchangeable with live vehicle seats). |
| [`tools/gentooltransforms`](tools/gentooltransforms/README.md) | Runtime reflection mappings for axe stripping, copper scraping, and wax removal/application. |
| [`tools/fusedfloat`](tools/fusedfloat/README.md) | Lists products that an arm64 build of the server fuses into a sum; `-w` rounds the direct ones. Power-of-two scaling is exact and is not reported. |
| [`tools/collisionfull`](tools/collisionfull/README.md) | Full-collision bitset fixture (`BlockState.isCollisionShapeFullBlock`) verifying the independent Go geometry predicate. |
| [`tools/probecommandmath`](tools/probecommandmath/README.md) | Local command-coordinate numerics; public API corpus verified against independent Go geometry matching declared float widths and phase boundaries, with complete sample membership checks and a wire pin (basis equality alone does not prove arbitrary weighted-sum ordering). |
| [`tools/probefacingmath`](tools/probefacingmath/README.md) | Facing-command numerical facts and independent constant derivation; keep source position/executor distinct from facing targets and record the measured finite domain (matching float-degree consumers does not imply bit-identical intermediate `atan` or nonfinite behavior). |
| [`tools/probeentityposition`](tools/probeentityposition/README.md) | Entity position quantization facts; pin signed half ties and adjacent representable doubles (Go `math.Round` has a different negative-half convention), establish equal physical positions before attributing relative mismatches to quantization, and retain raw packet arrays when normalizing observed timing variability. |
| [`tools/probeeffectcadence`](tools/probeeffectcadence/README.md) / [`tools/probeinstanteffects`](tools/probeinstanteffects/README.md) | Public `MobEffect` tick-predicate cadence and instantaneous-effect metadata fixtures. |
| [`tools/probemobresize`](tools/probemobresize/README.md) / [`tools/probeseatattachments`](tools/probeseatattachments/README.md) | Public `Entity.refreshDimensions` guard observations and scaled seat attachment getter facts. |

## Conventions in the code

- Mob/entity goals are modeled per vanilla class/goal names in
  `internal/server/mob.go` and family files (e.g. `enderstare.go`,
  `followowner.go`, `caravan.go`) — comments cite the measured vanilla behavior
  (class/method context), not just what the code does.
- Tick ordering matters: where a step sits relative to the `isEffectiveAi`
  (NoAI) gate and other goals is part of the parity — the comments around
  `mobTickStep` document the measured order.
- `Entity` carries the wire metadata fields; `mobsync.go` flushes
  `MetaDirty`/`PosDirty` via `mobSyncFlush`.
- Generated tables (`*_gen.go`) come from the vanilla datapack/jar via
  `tools/gen*` — never hand-edit them.
- Java rounds every floating product. Go may fuse `x*y + z` into one operation
  on arm64 and `GOAMD64=v3`, which changes the last digit. Write
  `float64(x*y) + z` (or `float32`), including when the product reaches the sum
  through a variable or a return value. Prefer `v = float64(v * drag)` to
  `v *= drag` when something is then added to `v`. Test code that recomputes a
  production value needs the same conversion. Run `go run ./tools/fusedfloat`
  after numeric changes; it must print nothing.

## Environment notes

### Toolchain and blackbox environment

- Discover installed Go/JDK paths rather than assuming a workstation path.
  Minecraft 26.2 needs JDK 25 (class-file major version 69).
- Vanilla measurements for mob goals use the unpacked jar at
  `vanilla/versions/26.2/server-26.2.jar` (created by running the bundler jar
  once, e.g. the datagen command in [README.md](README.md#requirements)).
- The flat blackbox world runs `spawn-monsters=false` + `spawn-animals=false` —
  tests summon mobs explicitly.
- `/tick sprint` on vanilla is ASYNC: commands queued behind it interleave
  mid-sprint. Wait for the `commands.tick.sprint.report` chat before reading
  post-sprint state.
- Real-client playtesting:
  [`.agents/skills/testing-mc-go-real-client/SKILL.md`](.agents/skills/testing-mc-go-real-client/SKILL.md)
  has the launch recipe, kick-debugging checklist, and step-by-step Survival
  runbooks (dimension changes and `Player Loaded`, hotbar vs inventory packets,
  cold entity UUID warnings against saved roots, player inventory click/drag
  revisions, furnace live-timer vs clean-chunk saves, merchant trade handoffs,
  recipe-take previews and list order, number-key swaps, and recipe drop
  counters and advancement criteria).

### Managed four-core workspace conventions

These paths and lock files are local coordination conventions on the four-core
managed host, not prerequisites for other environments:

- `source /workspace/mcgo-tools/activate.sh` selects Go 1.27.3 and Temurin
  25.0.5+8 and sets `GOMAXPROCS=4`. Resource overrides must follow toolchain
  activation; `work/run-oracle.sh` sources activation again, so use
  `work/run-oracle.sh env GOMAXPROCS=2 ...` when requesting a two-thread oracle
  and record the effective environment rather than assuming an outer export
  survived.
- Limit real-oracle runs to two JVMs using `/tmp/mcgo-oracle.lock` and
  `/tmp/mcgo-oracle-secondary.lock`, one lock per top-level test invocation. A
  second concurrent JVM can sag a pacing-window pin running in the other
  invocation by ~2 frames (measured: frozen-cadence consecutive gaps 57.75/60.57
  while a parallel verification JVM booted; the same pin passed 60 ± 0.05
  sequentially) — batches containing frame-window pins get one lock, sequential
  only.
- Limit new compilations to two build slots (`/tmp/mcgo-build-a.lock` and
  `/tmp/mcgo-build-b.lock`). Hold a slot for build, vet or test-binary
  compilation, then release it before executing tests or waiting for an oracle
  slot. Compile blackbox binaries before taking the JVM lock; CPU contention
  during startup can consume the harness readiness budget.
- A full verification can compile uniquely named package test binaries with
  `go test -c` under a build slot, then release the slot and execute every
  binary from its own package directory. Preserve complete `go list ./...`
  test-package membership, default/tagged build modes, executable hashes, logs
  and exit codes; no-test compilation is a build check, not behavioral proof.
  Bound runtime workers separately from native JVMs. When reclaiming compiler
  cache, hold both build slots and check that no compiler is active; preserve
  sources, patches, logs and explicit verification binaries (cache eviction
  alone is not a source change).
