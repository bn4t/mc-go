# mc-go

A clean-room, multithreaded Minecraft Java Edition server written in Go using
only the standard library. The target is **full behavioral parity with the
vanilla 26.2 server (protocol 776)**, verified by blackbox tests that run
scripted protocol clients against both `mc-go` and the real Mojang server and
diff observable behavior. Parity covers packet contents, ordering, and
game-tick rules where they affect clients; runtime benchmarks report wall-clock
latency, throughput, and allocations separately.

This is the consolidated repository at [bn4t/mc-go](https://github.com/bn4t/mc-go).
The active implementation comes from `mc-go-parity`; earlier experiments are
preserved as independent modules in [`legacy/`](legacy/README.md) with their
original Git history (see [MIGRATION.md](MIGRATION.md)).

## Documentation map

| Document | Contents |
| --- | --- |
| [README.md](README.md) | Overview, quick-start, CLI flags, repository layout, testing, clean-room rules |
| [docs/capabilities.md](docs/capabilities.md) | Detailed per-subsystem verified capabilities and explicit remaining limits |
| [ARCHITECTURE.md](ARCHITECTURE.md) | Runtime ownership, public APIs, single-world capacity & benchmark tables, persistence design, provenance, remaining stages |
| [docs/subsystem-mechanics.md](docs/subsystem-mechanics.md) | Detailed subsystem implementation mechanics and invariants referenced from `ARCHITECTURE.md` |
| [GOAL.md](GOAL.md) | Living parity matrix, runtime verification matrix, and slice-by-slice progress log |
| [AGENTS.md](AGENTS.md) | Parity-slice workflow, canonical testing invariants, code/commit conventions, generator/probe index |
| [conformance/README.md](conformance/README.md) | Portable stdlib-only TCP conformance runner (`mc-conformance`) for Java 26.1/775 and 26.2/776 |
| [Real-client playtesting skill](.agents/skills/testing-mc-go-real-client/SKILL.md) | Launch recipe, kick debugging, and step-by-step official 26.2 client runbooks |
| [MIGRATION.md](MIGRATION.md) | Repository consolidation provenance and preserved archive refs |

## Requirements

- **Go 1.27.1+** (see `go.mod`) — building and running `mc-go` uses only the Go
  standard library.
- **JDK 25** (class-file major version 69) — only needed to run the vanilla
  oracle and data generator, not to build `mc-go`.
- **`vanilla/server-26.2.jar`** (only for blackbox parity tests / datagen),
  pinned by SHA-1:

  ```sh
  mkdir -p vanilla
  curl -LsSf https://piston-data.mojang.com/v1/objects/823e2250d24b3ddac457a60c92a6a941943fcd6a/server.jar -o vanilla/server-26.2.jar
  echo "823e2250d24b3ddac457a60c92a6a941943fcd6a  vanilla/server-26.2.jar" | sha1sum -c -
  ```

- Regenerate the bundled data packs and reports after fetching the jar:

  ```sh
  (cd vanilla && java -DbundlerMainClass=net.minecraft.data.Main -jar server-26.2.jar --all)
  ```

## Build and run

Quick start with a compact JSON block-override file:

```sh
go build -o mc-go ./cmd/mc-go
./mc-go -addr :25565 -gamemode creative -world world.json
```

Or run like the vanilla server with a native world directory and
`server.properties` (placed in `-server-dir` or passed via `-properties`;
missing keys are filled with vanilla defaults and written back, while CLI flags
override file values):

```sh
mkdir -p run
printf 'server-ip=127.0.0.1\nserver-port=25565\nonline-mode=false\ngamemode=survival\n' > run/server.properties
./mc-go -server-dir run
```

### CLI flags

All flags in [`cmd/mc-go/main.go`](cmd/mc-go/main.go):

| Flag | Default | Description |
| --- | --- | --- |
| `-addr` | `:25565` | TCP listen address |
| `-motd` | `mc-go from scratch` | Server list description |
| `-max-players` | `20` | Status max players and login cap |
| `-frontend` | `java` | Protocol frontend (`java` accepts Java Edition 26.1/775 and 26.2/776) |
| `-gamemode` | `survival` | Default game mode (`survival`, `creative`, `adventure`, `spectator`) |
| `-world` | `world.json` | Compact JSON block-override save file (empty disables persistence) |
| `-world-dir` | `""` | Vanilla-format world directory (`level.dat` + region files); takes precedence over `-world` and holds a vanilla-compatible `session.lock` on Unix |
| `-server-dir` | `.` | Directory for vanilla admin files (`ops.json`, `whitelist.json`, bans, `usercache.json`) and `server-icon.png` (empty skips) |
| `-properties` | `""` | Path to `server.properties` (auto-loaded from `<server-dir>/server.properties` if present) |
| `-level-name` | `""` | Level name written into `level.dat` (empty uses directory name) |
| `-level-type` | `""` | Overworld generator for a new world: `flat` (default without `server.properties`), `normal`, `amplified`, or `large_biomes` (saved worlds keep their own) |
| `-seed` | `1` | World seed written into generator settings (explicit `0` is valid) |
| `-generate-structures` | `true` | Whether new worlds generate structures |
| `-save-interval` | `5m` | Autosave period (`0` disables) |
| `-rcon-addr` | `""` | RCON listen address (defaults to `:25575` when `-rcon-password` is set) |
| `-rcon-password` | `""` | RCON password (empty disables RCON) |
| `-enable-query` | `false` | Enable the GameSpy4 UDP query listener |
| `-query-addr` | `""` | Query listen address (defaults to `-addr`) |
| `-simulation-workers` | `0` | Max concurrent simulation workers including owner (`0` uses `GOMAXPROCS`; `1` runs serial phases) |
| `-tracking-write-interval` | `0` | Optional shared timer (up to `20ms`) grouping small movement, head, and locator writes ahead of the usual end-of-frame flush (`0` = frame grouping only) |
| `-chunk-encoding-workers` | `0` | Max concurrent chunk encoders (`0` uses `GOMAXPROCS` at pool startup) |
| `-chunk-encoding-jobs` | `0` | Max reserved, queued, and active chunk snapshots (`0` uses `128`) |
| `-chunk-encoding-bytes` | `0` | Chunk encoder input budget in bytes (`0` uses `64 MiB`) |
| `-chunk-terrain-cache-bytes` | `0` | Reusable encoded terrain cache budget (`0` uses 1/128 of `GOMEMLIMIT` or `32 MiB`; `-1` disables) |

Key `server.properties` behavior (see
[docs/capabilities.md#server-configuration-persistence-and-public-extension-apis](docs/capabilities.md#server-configuration-persistence-and-public-extension-apis)
and [ARCHITECTURE.md#native-world-saves](ARCHITECTURE.md#native-world-saves)
for complete details):

- Supports `server-ip` (including bare/bracketed IPv6 for game, RCON, and
  Query), `server-port`, `motd`, `max-players`, `enable-status`,
  `hide-online-players`, `online-mode`, `accepts-transfers`,
  `network-compression-threshold`, `white-list`, `enforce-whitelist`,
  `gamemode`, `force-gamemode`, `difficulty`, `hardcore`, view/simulation
  distances, `region-file-compression` (`deflate`, `none`, `lz4` — verified to
  open in vanilla, including `.mcc` side files), `pause-when-empty-seconds`
  (CLI default `60`), RCON, and Query.
- On reopen, a saved native world's generator type, flat layers/biome, seed,
  and explicit structure-generation setting take precedence over startup
  settings. Dedicated stdin reads console commands (`stop` flushes world and
  server data before shutdown).

## Implementation status

`mc-go` is under active parity development. Gameplay currently runs under one
simulation owner, with shard workers serving parallel bulk terrain reads and
bounded worker pools handling detached chunk encoding, locator/movement/attribute
phases, and raw cold-join terrain preparation. Measured Java 26.1/775 and
26.2/776 clients, neutral presence/movement avatars, and finite canonical block
views share the same world.

> A verified scenario or subset does not establish complete vanilla 26.2 parity
> for its entire subsystem. See [docs/capabilities.md](docs/capabilities.md)
> for the full per-subsystem notes and [GOAL.md](GOAL.md) for the living parity
> matrix and slice-by-slice evidence.

| Subsystem | Verified capabilities (bounded subsets) | Key remaining limits |
| --- | --- | --- |
| **Protocol & transport** | Handshake/status/ping, offline & online encrypted login, compression (`-1`/`0`/positive), 26.2 Configuration (known packs, 29 registries, tags, brand, server links, conduct, resource packs, keepalives, reentry), 26.1/775 + 26.2/776 admission, all 256 rows tracked in [protocol 776 wire inventory](internal/server/testdata/protocol776-wire-inventory.tsv), official 26.2 client join & cold restart | Full release-wide packet payload/lifecycle coverage; complete 26.1/775 gameplay parity |
| **Chat, roster & debug** | Signed chat verification/chains, visibility filters, player list & latency cadence, locator bar waypoints across dimensions, sculk/hive/bee/raid debug subscriptions | Broader chat/moderation edge cases and additional debug channels |
| **Commands & data** | All 90 stock command trees in the Commands packet (permission levels 0–4), Brigadier argument graphs/redirects, `/execute` (including local caret math, `store`, `if data`/`items`/`biome`/`blocks`), `/data`, `/scoreboard`, `/team`, `/function` (with `$` macros, `/return` unwinding and line continuations), `/schedule`, `/loot`, `/item`, `/bossbar`, `/random`, `/tick`, `/time`, `/forceload`, `/fillbiome`, `/locate`, `/place` | Some specialized unchecked argument types, full command-framework parity |
| **Worldgen, chunks & lighting** | Flat presets + Overworld/Nether/End generators, chunk batching & pacing (distances 2–32), sky/block light propagation, selected `/place structure` templates (swamp huts, pyramids, igloos, shipwrecks, ocean ruins, ruined portals, nether fortresses), Nether/End portals | Whole-terrain decoration parity, full structure set & natural generation parity, parallel regional simulation |
| **Blocks, redstone & containers** | Chests/double chests, barrels, hoppers, furnaces/smokers/blast furnaces, crafters, dispensers/droppers, shulker boxes, brewing stands, beacons, lecterns, jukeboxes, note blocks, sculk sensors, pistons, beds, respawn anchors, fluids, maps, tool transforms | Full redstone timing/sub-tick order, broader block-entity & container edge cases, banner map markers & item-frame map displays |
| **Player, survival & progression** | Movement/gravity/fluid/elytra/powder-snow physics, sleep & night skip, inventory/crafting/drag/throw/swap wire parity, merchant trades, statistics, advancements, death/respawn & personal spawn points | Full movement/collision physics & swept-path parity, complete advancement/recipe/gameplay coverage |
| **Entities, mobs & combat** | Mob goals, attributes & permanent/effect modifiers, status effects & potion/cloud doses, mounts & scaled seats, projectiles, pickups, combat/damage-source rules | Exhaustive entity AI, pose/scale lifecycle, and per-mob behavioral parity |
| **Persistence & extensions** | Vanilla 26.2 native saves (`level.dat` + rotation, Anvil regions with deflate/none/lz4 & `.mcc`, entity regions, `players/data`, `world_clocks.dat`, `chunk_tickets.dat`, stats, advancements, admin JSONs), compact JSON saves, public `api/*` & `server` extension boundary | Remaining numeric-save migrations, full unknown-field preservation, complete chunk-ticket & physical unload lifecycles, full neutral world/gameplay replication |

## Layout

| Path | Role |
| --- | --- |
| `cmd/mc-go/` | Dedicated server CLI binary |
| `cmd/mc-conformance/` | Standalone portable TCP conformance CLI |
| `internal/protocol/` | Wire framing, VarInt, compression, encryption |
| `internal/compression/` | Compression helpers used by protocol/region codecs |
| `internal/server/` | Sessions, game tick, commands (Brigadier-style tree), entities/mobs and goals, survival mechanics, world save, admin files |
| `internal/world/` | Sharded block world, block-state registry, Anvil region files, `level.dat` |
| `internal/worldgen/` | Built-in flat and normal Overworld/Nether/End terrain and structure generators |
| `internal/data/` | Registries, recipes, tags, advancements, loot tables generated from vanilla data packs (`*_gen.go`) |
| `internal/nbt/`, `internal/loot/`, `internal/event/`, `internal/plugin/` | NBT codec, loot engine, event bus, internal plugin wiring |
| `api/event/`, `api/plugin/`, `api/frontend/`, `api/player/`, `api/worldview/`, `api/registry/`, `server/` | Public extension contracts and runtime constructor usable by external modules (transient presence/movement avatars, privileged actions, finite canonical block views) |
| `plugins/` | Example plugins (`hello`, `anticheat`); `cmd/mc-go` links only `hello` |
| `conformance/` | Portable stdlib-only TCP smoke profile, manifests, JSON reports, and bounded wire transcripts for Java 775/776 |
| `tests/blackbox/` | Differential parity suite (discoverable with default `go test`; `-tags blackbox` compatibility retained; oracle comparisons gated by `MCGO_BLACKBOX=1`) |
| `tools/gen*`, `tools/probe*`, `tools/collisionfull/` | Generators and public-API probes producing `*_gen.go` tables and factual TSV/hex fixtures (`vanilla/` is gitignored and recreated locally) |
| `docs/` | Organized capability reference (`capabilities.md`) and detailed subsystem mechanics (`subsystem-mechanics.md`) |
| `legacy/` | Preserved earlier Go modules (`legacy/mc-go/`, `legacy/mc-proto-go/`) kept independent from the active server |

## Testing

```sh
go build ./...
go vet ./...
go test ./...                          # core, public APIs, and Java-free TCP checks
go test -tags blackbox -run '^$' ./tests/blackbox  # tagged compilation check
MCGO_BLACKBOX=1 go test -tags blackbox -count=1 -run TestEnderStareParity ./tests/blackbox/
MCGO_BLACKBOX=1 go test -tags blackbox -timeout 45m -count=1 ./tests/blackbox/
```

Portable Java-free TCP smoke check against any endpoint (see
[conformance/README.md](conformance/README.md) for manifests, statuses, and
limits):

```sh
go run ./cmd/mc-conformance -endpoint 127.0.0.1:25565
```

Differential blackbox tests boot `mc-go` and the vanilla jar and diff wire
behavior using scripted protocol clients (plus single-runtime tests against
`mc-go`). Oracle comparisons skip with an explicit reason unless
`MCGO_BLACKBOX=1` is set and JDK 25 + the oracle jar are present — tests never
download jars, so a default `go test ./...` run does not establish vanilla
parity for skipped scenarios.

### Test environment variables

| Variable | Default | Purpose |
| --- | --- | --- |
| `MCGO_BLACKBOX` | unset | Set to `1` to enable vanilla oracle comparisons and generated-terrain cold-join workloads |
| `MCGO_VANILLA_JAR` | `vanilla/server-26.2.jar` | Path to the Java 26.2 (protocol 776) oracle jar |
| `MCGO_VANILLA_775_JAR` | `vanilla/server-26.1.jar` | Optional Java 26.1 (protocol 775) oracle jar |
| `MCGO_DEDICATED_CONSOLE_BINARY` | unset | Absolute path to a built `mc-go` executable for dedicated stdin, shutdown, and native Statistics handoff tests (e.g. `TestNativeStatisticsHandoff`) |
| `MCGO_TARGET` | unset | Run the parity suite against an external `host:port` server instead of in-process `mc-go` (embedded-config/player-seed fixtures remain local-only) |
| `MCGO_CONFORMANCE_REPORT` | unset | Write JSON `mc-conformance/v1` reports during `TestPortableConformanceVanilla*` |

- **Pre-publication export check:** Validate a clean export of the committed
  tree with `git archive HEAD`, build it, and run the public `server` package
  tests (whose external consumer module imports `server.New`,
  `server.JavaProfiles`, and `api/registry`; working-tree success alone can miss
  ignored sources).
- **Capacity & performance workloads:** See
  [ARCHITECTURE.md#single-world-capacity](ARCHITECTURE.md#single-world-capacity)
  and the [runtime verification matrix](GOAL.md#runtime-verification).
- **Testing invariants & real-client playtesting:** See
  [AGENTS.md#testing](AGENTS.md#testing) for canonical fixture/synchronization
  rules, and
  [`.agents/skills/testing-mc-go-real-client/SKILL.md`](.agents/skills/testing-mc-go-real-client/SKILL.md)
  for playtesting with an unmodified 26.2 client.

## Clean-room rules

- Go standard library only — no Minecraft libraries, no generated Mojang code.
- No copied Mojang source, decompiled source, disassembly, or copied
  implementation structure. The Go implementation is independently written.
- Current evidence sources include the running vanilla jar as a black-box
  oracle, public protocol documentation, official reports and bundled data
  packs. Existing workflows also inspect bytecode with `javap` to measure
  constants, operation ordering and branch behavior; some generators extract
  factual tables from that output. This is the repository's existing provenance,
  not a claim of a formal independent-team clean-room process. Bytecode
  measurement does not authorize translating or copying Mojang's
  implementation. See [AGENTS.md](AGENTS.md) for contribution rules and
  [ARCHITECTURE.md](ARCHITECTURE.md) for evidence boundaries and remaining work.
- Public protocol documentation (minecraft.wiki, protocol 776) is the reference
  for packet IDs, shapes, and semantics.
- Every behavior change is proven by a blackbox test comparing `mc-go` and
  vanilla, or by a scripted-client test where vanilla has no counterpart.
