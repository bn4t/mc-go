#!/usr/bin/env bash
# Run from the repository root with the extracted server and JDK 25.
set -euo pipefail
base="$PWD"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cp="$base/vanilla/versions/26.2/server-26.2.jar"
while IFS= read -r library; do
  cp+=":$library"
done < <(find "$base/vanilla/libraries" -type f -name '*.jar' | sort)
javac -cp "$cp" -d "$tmp" tools/genblast/BlastFacts.java
(
  cd "$tmp"
  java -cp "$tmp:$cp" BlastFacts "$tmp/blocks.tsv"
)
go run ./tools/genblast -measure "$tmp/blocks.tsv" "$@"
