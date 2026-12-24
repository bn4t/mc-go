# Per-entity attribute suppliers

Use JDK 25, Go and the extracted 26.2 bundle described in the root README.
Run from the repository root.

```sh
bash tools/genattrs/extract.sh
go run ./tools/genattrs
go test ./internal/server -run '^(TestEntityAttributeSupplierMembership|TestAttributeMetadataMatchesRegisteredDefaultsAndSyncPolicy)$'
```

The Java probe uses the built-in registries and the public
`DefaultAttributes` and `AttributeSupplier` getters. It asks about every
registered attribute for each supported entity type. An absent attribute
has no row. An attribute with base zero has a row with value zero.
The 40 registered defaults use the `#default` key. The remaining 2,619 rows
cover 93 entity types. Each type has all 26 shared living attributes,
with additional attributes and overrides specific to that type.

The optional first argument to `extract.sh` selects an output path for
comparison. The Go generator reads the checked-in TSV. It sorts both
levels and generates `internal/server/entityattr_gen.go`.

| 26.2 input or output | SHA-256 |
| --- | --- |
| Server bundle | `cdacdfb25898de5e4b4b0e5ddcc2722f77067e46605709c2d886c000ebb63ec5` |
| Inner server jar | `183c0499c5f855570ee487dd38e141a53f0121f83a0b07a3bac2d8b6698823e8` |
| `attr_suppliers.tsv` | `fdaca45890843ef58c356ad54a3688e460d475d10fa1a16b3b51e98c596c4515` |

For a behavioral check, run the tagged server comparisons with the
official jar available.

```sh
MCGO_BLACKBOX=1 go test -tags blackbox -count=1 -run '^(TestArmorStandAttributeWireParity|TestCamelFallSupplierParity)$' ./tests/blackbox
```
