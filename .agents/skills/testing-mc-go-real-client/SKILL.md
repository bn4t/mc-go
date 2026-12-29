---
name: testing-mc-go-real-client
description: Playtest mc-go with the official Minecraft Java client and use client logs and scripted protocol comparisons to diagnose failures.
---

# Real-client playtesting of mc-go

- [Client and server setup](#client-and-server-setup)
- [Toolchain](#toolchain)
- [Driving the client and recording](#driving-the-client-and-recording)
- [Debugging kicks](#debugging-kicks)
- [Tick-liveness and player-tick readiness](#tick-liveness-and-player-tick-readiness)
- [Availability and evidence](#availability-and-evidence)
- [Playtest runbooks](#playtest-runbooks)
- [Scripted wire-comparison notes](#scripted-wire-comparison-notes)

## Client and server setup

Use the unmodified Minecraft Java 26.2 client. For a direct launch in a test
environment, use `net.minecraft.client.main.Main` with the version manifest's
JVM and game arguments, the matching platform libraries, and a working display.
Verify downloaded artifacts against the manifest and asset index before launch.
Use an isolated server directory and bind the test service to loopback.

```sh
test_dir=$(mktemp -d)
printf 'server-ip=127.0.0.1\nserver-port=25565\nonline-mode=false\ngamemode=creative\n' > "$test_dir/server.properties"
go build -o "$test_dir/mc-go" ./cmd/mc-go
"$test_dir/mc-go" -server-dir "$test_dir"
```

## Toolchain

- Discover Go and Java with `command -v` and check their versions. In the
  managed workspace, source `/workspace/mcgo-tools/activate.sh` for Go 1.27.3
  and Temurin 25.0.5+8 (resource overrides must follow activation;
  `work/run-oracle.sh` re-sources it, so use `work/run-oracle.sh env GOMAXPROCS=2 ...`).
  MC 26.2 requires JDK 25 (class-file major version 69); JDK 17 is too old.
- Stop the test server with the console's `stop` command to flush native world
  and player data.
- Client version must match mc-go's advertised protocol
  (`internal/server/const.go`: `ProtocolVersion` / `VersionName`).
- ALSA/OpenAL errors and authlib 401s in the client log are benign (no sound
  card, offline account).

## Driving the client and recording

- **Before recording:** `wmctrl -r :ACTIVE: -b add,maximized_vert,maximized_horz`
  on the Minecraft window (it starts small). Do NOT use `xdotool Super+Up` — it
  tiles on GNOME.
- Direct connect through **Multiplayer → Add Server → `127.0.0.1:25565` → Join**.
- Check the rendered world and a client-side Play receipt before running
  commands that set up gameplay. The server's Login-stage log precedes
  Configuration and Play admission.
- **F3 shows XYZ** — the reliable way to assert movement (compare coords
  before/after holding W). In-game the pointer is captured: `mouse_move`
  produces relative deltas and pitch clamps at ±90, so verify actions via F3
  coords and screenshots, not cursor position.
- **Creative inventory:** press E, hover a grid item, press a number key (1–9)
  to assign it to that hotbar slot — more reliable than drag-click.
- **Block breaking:** Creative break is instant (single left-click). Survival
  break needs `left_mouse_down` + hold ~1–3 s + `left_mouse_up`; watch for the
  crack overlay.

## Debugging kicks

For `"Failed to decode packet 'clientbound/X'"` kicks, capture the client's
disconnect screen and application log alongside the server log. For a wire
comparison, use the same client actions on each server:

1. Write a raw-socket probe that does handshake (proto 776) → `login_start` →
   reads framed packets → answers config (echo `select_known_packs`, ack
   `finish_configuration`) → dumps Play packets as hex.
2. Diff the same packet's bytes from a real vanilla 26.2 server (leftover ones
   may run on random ports; check `ss -tlnp` for `java`). Field-level byte diff
   shows schema gaps immediately.
3. Common bug class in mc-go: **registry IDs out of range** — the client's
   decoder validates VarInt IDs against the registries sent in Configuration. If
   mc-go sends clock ID 2 for a 2-entry `world_clock` registry, or attribute IDs
   84/132 for a 40-entry attribute registry, the client throws `DecoderException`.
   Always check sent IDs against the registry size mc-go itself transmitted.
4. Rejoins exercise a different code path (mc-go's `markJoined`/returning-player
   branch) — test disconnect → rejoin, not just first join.

## Tick-liveness and player-tick readiness

Do this check before diagnosing tick-driven features:

- Survival dig, hunger drain, item despawn/pickup, furnaces, and daylight
  advance all live in `Server.GameTick`, which only runs from `runGameLoop`
  (started by `startGameTicks` inside `Server.Serve`). If `main` or a frontend
  calls `fe.Serve(ln)` directly, that loop may never start while everything
  packet-driven still works.
- **Check:** run `/time query gametime` twice a few seconds apart. Same number
  twice means the game clock is dead — every tick-driven feature will silently
  no-op even though packets are acked.
- **Controlled stepping:** `/tick freeze` then `/tick step N` advances the
  requested simulation ticks; observe actual game-time completion before
  checking results (a command reply alone is not a completion barrier). E.g.
  latch a survival dig, step 30 ticks, and observe the final block/drop.
  `/tick sprint N` is asynchronous and measured 26.2 advances `N+1` ticks, so do
  not use its argument as an exact elapsed-tick count.
- **Player-tick readiness:** For scripted combat or advancement probes, first
  observe the relevant inventory or state receipt, then measure player
  `play_time` statistic changes. World-time steps and elapsed wall time do not
  establish player cooldown readiness. Keep exact damage assertions and include
  a reduced tick-rate control when timing is the suspected cause.

## Availability and evidence

Check the matching client jar, libraries, native binaries, assets and display
for each environment. Record the executable revision, client version, server
mode, client log receipts and rendered results. Protocol-only checks have their
own evidence.

On December 4, 2026, the official 26.2 client reached Play in the managed
environment using a private X display and software OpenGL. After `save-all flush`
and `stop`, fresh server and client processes reopened the same world. Both
sessions displayed the gold blocks and seven diamonds in the hotbar. The native
26.2 save stored the Overworld region under
`dimensions/minecraft/overworld/region` and the player under `players/data`. The
exact revision and verification receipts are recorded in `GOAL.md`.

For timing bugs, retain actual packet order and establish preconditions from
spawn/update receipts. Serverbound editor and command packets can complete on
different paths. When a container closes, first observe the expected direct
player-inventory update before querying the returned cursor stack. A later
command reply alone does not establish close application. If the expected packet
cannot establish final state, capture timing and request an authoritative
inventory resync; a resync must not manufacture an earlier ordering claim.

## Playtest runbooks

### Survival 2×2 inventory and cursor return

Start with empty slots and put two oak planks, three oak planks and five quartz
in hotbar slots 1–3 with separate item replacements. Open the inventory and
left-click menu slots 36, 1, 37, 3 and 38. Check the four-stick preview and the
five quartz on the cursor. Close, reopen and close again. Compare both
directions from the first inventory snapshot through the second close, including
the two then five planks in direct inventory updates. Check the live inventory
and stopped player file. Load a copy on the official server without repeating
setup, then compare the initial inventory, rendered menu and next save.

### Merchant trades across world copies

Use the two explicit offers in `TestMerchantPredictionParity`. Start in Survival
at `(8.5, -60, 7.5)`, looking south with pitch 8, with the farmer two blocks
ahead. Wait for the rendered client and starting slots. Freeze the world, select
the first offer, take the result, put it in hotbar slot 0, select the second
offer and shift-click its result once. Close, reopen and close again. Expect
uses 1 and 2 and XP 19. Save and stop. Load a verified copy on the other
endpoint and rejoin without applying setup. Compare both menu titles including
the UUID, contents and offers, allowing the new window number. Shift-click the
first result after selecting it. Reopen, select that offer again and verify the
crossed-out offer, three wheat and empty result. Close and check direct returns,
four total uses on that offer and XP 25. Repeat with the two server roles
reversed.

### Crafting result takes and reverse handoffs

Start with just the two plank stacks. Left-click 36, 1, 37, 3 and 0, then
right-click 0. Look for eight sticks on the cursor, one plank in slot 3 and a
button in the result. Left-click 36, right-click 0 and left-click 37. Compare
the result predictions and each revision against
`TestStockPlayerCraftResultWireParity`. Close the menu and check the saved
stacks and crafted counts. For the reverse handoff, load a copy of the vanilla
save on mc-go, reconnect and save again. Compare advancement IDs, criteria and
completion independently of timestamps.

### Shift-click crafting and Inventory list order

Use the two plank stacks and 18 oak logs in the third hotbar slot. Place the
planks in grid slots 1 and 3 as above. Shift-click the result and check eight
sticks and the button preview. Shift-click the remaining plank, put the logs in
slot 2 and shift-click the result. Compare all menu revisions against
`TestStockPlayerCraftQuickMoveWireParity`. The 72 crafted planks merge with the
returned plank. Check the actual list order in `/data` and the native player
file before and after a restart: slots 7, 8 and 9 should contain nine planks,
eight sticks and 64 planks in that order (sorting by slot before comparison
hides ordering bugs).

### Clean-chunk hopper and pending-loot checks

Use a separate flat test world when checking whether machine ticks alone cause a
new save. Confirm the surface block before starting and keep the original client
world intact for gameplay and restart comparisons. For a handoff, copy the
acknowledged save before shutdown and read a timer to check the first tick on
the copy so placing a new probe does not cause an extra write.

When testing a newly loaded chunk under `/tick freeze`, wait for a separate
hopper in the chunk to count down exactly once (using a wall-clock timeout) and
remove the probe before placing a timed fixture. For a hopper with a pending
loot table, query its block data before opening the menu, compare the live
contents with the saved table and seed on a copy after a confirmed flush, and
test the effect of a block edit in that chunk on a second copy.

### Lit furnace live-timer restart

Record the menu ID, each slot revision and the four timer properties in order.
Use the recipe book to place three raw iron into a lit furnace starting from
zero cooking progress with at least 600 ticks of fuel left. From a frozen game,
step 399 ticks and confirm one raw iron, two results, two recipe uses and
cooking progress of 199. Keep the UI open, query the furnace and run
`save-all flush`. Wait for the save acknowledgement and read the actual region
(a clean chunk can still hold the timers from the previous completion).

Keep that first copy. For a live-timer copy, change an unused air block in the
same chunk to stone and back to air, flush again and verify the saved timers and
slots before copying. Exclude `session.lock` and check the source and
destination file hashes. Queue `tick freeze` on stdin at startup and confirm the
game time before the first input. Reopen the furnace in the client: one tick
should produce three ingots and clear the input. Shift-click the result, check
the crafted count and experience and confirm the empty recipe-use record.
Compare the original and reopened menus from their respective opening revisions
(reopening counts as an extra station interaction).

### Number-key swaps and drag-trace separation

Seed the first three Survival hotbar slots with four carved pumpkins, an iron
helmet and two oak logs. Hover over the helmet slot and press 1, 2, 1, F and 4
separately (the displaced helmet uses the fourth hotbar slot before going back
on the head). Left-click the offhand and the first hotbar slot. Press 3 over the
top-left input, then F and 3 over the result. Expect two previews after F and a
final empty preview after 3. Compare the ten clicks and revisions against
`TestStockPlayerSwapWireParity`. Close and reopen the menu, check the helmet,
both four-plank stacks and the three-plus-one pumpkins in live queries and the
native save, and recheck on a cold join.

Inspect the seventh action before comparing traces: a held mouse button can
generate drag start, selection of slot 36 and drag end. Keep that case for
`TestPlayerDragWireParity` and use a brief press on a fresh run for the
ten-click comparison.

### Crafting drops (Q / Ctrl+Q) and advancement isolation

Freeze a fresh Survival world and put four oak logs and five quartz in the first
two hotbar slots. Press 1 over the top-left grid slot, Q and then Ctrl+Q over
the result, then Q over slot 37. Close, reopen and close. Compare the four clicks
and inventory revisions with `TestStockPlayerThrowWireParity`. Ctrl+Q predicts
two logs remaining, but the server consumes all three and corrects slot 1 at
revision 10. Check the four separate stacks of four planks and one quartz before
unfreezing. After saving, compare four retained quartz, 13 crafted planks, 16
dropped planks, one dropped quartz and five drop actions. Compare advancement
IDs, criteria and completion flags: a preview alone should never unlock the
stick recipe. Use a fresh world for every replay so previous unlocks cannot mask
a false award.

### Survival inventory across a Nether transfer

Use separate fresh worlds for the two endpoints. Set flat seed 1 with one
bedrock, two dirt and one grass block layer, biome `minecraft:the_void`,
structures off, view distance and simulation distance 3, spawn protection 0,
Survival and Peaceful. Disable network compression for the loopback packet
recorder. Use an unmodified client with render distance 3. After `StockProbe`
has sent Player Loaded and rendered the Overworld, run these console commands,
waiting for force loading before the fills:

```text
execute in minecraft:the_nether run forceload add 0 0
give StockProbe minecraft:emerald_block 3
give StockProbe minecraft:diamond 7
execute in minecraft:the_nether run fill 0 158 0 15 158 15 minecraft:gold_block
execute in minecraft:the_nether run fill 6 159 12 10 160 12 minecraft:blue_concrete
execute in minecraft:the_nether run tp StockProbe 8.5 159 8.5 0 45
```

Record Respawn, each position sync and confirmation, Player Loaded, arrival of
column `(0, 0)` and the grounded move. Count corrections before the platform
renders separately. Check the hotbar before any interactions. Without moving the
view, tap jump once, wait for the grounded return and right-click once. Check
the placement sequence and acknowledgment, the visible block and hotbar, then
query the server:

```text
data get entity StockProbe Pos
data get entity StockProbe Dimension
data get entity StockProbe Inventory
execute in minecraft:the_nether if block 8 159 10 minecraft:emerald_block
save-all flush
```

Copy the flushed world and stop the server. Check the saved player and Nether
region. Relaunch both processes with the same world and identity without
repeating setup. Verify the rendered block and remaining stacks and repeat the
queries. Run `execute in minecraft:overworld run tp StockProbe 0.5 -60 0.5 0 0`.
Check the new dimension, column, ground and inventory, then repeat the save
checks. The Nether block must survive the return.

### Entity identity after a cold join

For a duplicate UUID warning, keep the original flushed copy untouched and start
each build on a separate copy with the same player identity. Before startup,
read the UUIDs of entity roots in the destination region. Record the numeric ID,
UUID, type and position from Add Entity, including packets before Player Loaded.
Follow removals and re-pairings. Check a client warning against the two numeric
IDs and their positions (a second pairing alone does not establish a live
collision).

Compare delivered UUIDs to the starting set, requiring both a restored identity
and a fresh one before drawing conclusions about reuse. Check saved roots for
duplicates again after flush and after process exit, recording population
separately. `TestNativeEntityUUIDSurvivesRuntimeIDReuse` exercises the collision
deterministically even when live spawn population varies.

### Thrown items and delayed mob pickup across a restart

On Survival with the world frozen, observe the hotbar update before pressing Q.
Match the thrown item UUID and thrower to the player action. At release the
tracker sends the stack, a zero relative position and the stack again; keep the
observer connected across all three packets. Ctrl+Q on a different slot tests a
whole stack. Compare the custom drop statistic per action and the dropped-item
statistics per item.

For a delayed mob pickup, place an AI-disabled persistent piglin before the
throw, keep the ingot in reach and move the thrower clear. Flush a copy after 39
world steps and confirm age 39, pickup delay 1, no offhand equipment and no
award yet. On each cold server, observe game time advance without players,
freeze via console and query both entities before joining. With the same player,
verify both UUIDs and the held inventory. Step once to clear the delay, once to
collect and once to see equipment. Check the award on the thrower's connection
and in the flushed advancement file. Log changed flags separately, including
zombification immunity, and keep this copy separate from the finished run.

## Scripted wire-comparison notes

For the full canonical set of blackbox/scripted testing invariants (clocks,
synchronization, persistence, entities, commands, physics, and build-mode
checks), see [`AGENTS.md#testing`](../../../AGENTS.md#testing). Keep these
helper-specific details in mind when translating playtest bugs into scripted
protocol tests:

- **Native 26.2 offhand storage:** Offhand lives at `equipment.offhand`, not
  legacy `Inventory` slot `-106`. Retain the packet-driven inventory cache
  across actions (clear + reseed of the same stack can coalesce without a slot
  delta).
- **Exact `/say` witness helpers:** Conditional `execute ... run say MARKER`
  witnesses must decode the exact Disguised Chat packet (26.2 ID `0x21`) body —
  see `structureSaidBB` and its negative controls. `sawMarker` is a generic
  feedback-key search and is insufficient on its own for command-success
  assertions.
- **Large runtime definition packets:** Advancement tab updates can exceed
  4 KiB. `newUseClient` accepts optional large-packet IDs without changing its
  default capture policy; decode runtime definitions and check meaningful node
  counts.
- **Summon coordinates and pairing:** Use decimal X/Z coordinates for exact
  summon identities (integer tokens center at `+0.5`). Start capture before
  readiness drains can consume spawn or metadata packets.
- **Mounted `Pos` vs live seats:** `/data get ... Pos` on a mounted entity is
  its serialized representation (direct vehicle X/Z with rider Y). Measure live
  position independently (e.g. an unmounted marker summoned at the rider
  executor).
- **Frozen dying mobs & scale settling:** Frozen dying mobs still obstruct
  building until removal ticks finish (track the same entity ID through spawn,
  death status and removal; selectors omit corpses). Attribute replies do not
  prove settled body dimensions — observe positive `play_time` advancement for
  settled player scale, and note that a use ACK can flush on the next connection
  tick before player work.
- **Random physics & periodic controls:** An item `Age 1` witness isolates its
  first movement tick; reject apparatus that moves during setup. For periodic
  effects, pair a zero-interval amplifier with a wrapped `amplifier 32` on a
  short finite duration so high-amplifier bugs cannot pass on only the first
  control.
- **Default legacy sink vs relative `SyncPos`:** The default legacy sink is not
  a general position simulator; an opt-in stateful teleport sink resolves
  relative `SyncPos` offsets after an absolute seed, and fixtures that send
  their own movement must update that base too.
