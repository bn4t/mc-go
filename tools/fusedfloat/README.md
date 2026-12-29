# Fused floating-point products

Go may compute `x*y + z` with one rounding on targets that have a fused
multiply-add: arm64, amd64 with `GOAMD64=v3`, ppc64, s390x and riscv64. Java
rounds the product first. The results can differ in the last digit, which is
enough to move an entity's wire position or change a generated block. An
explicit conversion such as `float64(x*y) + z` rounds the product on every
target and adds no instruction on plain amd64.

```sh
go run ./tools/fusedfloat      # list fused instructions; exit 1 if there are any
go run ./tools/fusedfloat -w   # first round products written directly in a sum
go test ./tools/fusedfloat     # the same check, plus the rewrite rules
```

The check builds `./cmd/mc-go` for linux/arm64 on any host and disassembles it,
so it reports what the compiler actually did. That includes a product that
reaches a sum through a variable, a compound assignment or an inlined call;
round those by hand where the product is computed.

Scaling by a power of two is exact, so fusing it cannot change a result. The
build uses a temporary overlay that rounds those products and the results of
standard library calls, which removes them from the report. One case is not
exempt: the compiler computes `x*2` as `x+x`, so `a*b*2` can fuse and needs
`float64(a*b)*2`. Lines that call `math.FMA` on purpose are skipped.

The check covers non-test code reachable from the server on arm64. It says
nothing about formulas that differ from vanilla for other reasons.
