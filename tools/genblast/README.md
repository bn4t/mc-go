# Per-block explosion resistance

Run the following commands from the repository root. The Go generator
uses the measured TSV in `internal/server/testdata/vanilla-26.2`. It
checks the block names against the world registry and includes all 183
zero values in the generated table.

```sh
go run ./tools/genblast -check
go test ./tools/genblast
go test ./internal/server -run '^(TestBlockBlastResistanceFacts|TestMobBlastSampleAndKeep)$'
```

To regenerate the Go table from the TSV, run `go run ./tools/genblast`.
To compare a fresh measurement with both files, use JDK 25 with the
extracted 26.2 server, libraries and registry report.

```sh
bash tools/genblast/extract.sh -check
```

For an intentional refresh, run `bash tools/genblast/extract.sh` without
`-check`. Review the changes and update the test digest and this record.
The Java probe calls the public block getter for every registry entry.
Each row contains the protocol ID, namespaced block name and the
single-precision resistance in decimal. Import checks each protocol ID
against `minecraft:block` in the registry report. The Go table keeps the
block values separate from the fluid contribution at a position.

## 26.2 inputs and outputs

Temurin 25.0.5+8 and Go 1.27.3 produced these SHA-256 digests.

| File | SHA-256 |
| --- | --- |
| `vanilla/versions/26.2/server-26.2.jar` | `183c0499c5f855570ee487dd38e141a53f0121f83a0b07a3bac2d8b6698823e8` |
| `vanilla/generated/reports/registries.json` | `9f34d4deb0b494627f6a1a1590e7fb21c11a3949d84bacb59a304e6315287b24` |
| `block_explosion_resistance.tsv` | `1f3358830cd9379920ca4a4f0586609c744ae64439ff44c22726c8720883929a` |
| `internal/server/blastresist_gen.go` | `61e1bd428c8e2d92886eca7904b8653b7f901269b92d446fe934989d99533a96` |

`TestMobExplosionCountParity` exercises air, white wool and obsidian
on both servers. The registry comparison covers all 1,196 values.
Other blocks still need gameplay tests for their individual reactions.
