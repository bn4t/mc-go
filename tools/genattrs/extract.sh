#!/usr/bin/env bash
# Run from the repository root with JDK 25 and the extracted 26.2 bundle.
set -euo pipefail
classpath=vanilla/versions/26.2/server-26.2.jar
while IFS= read -r library; do
  classpath+=":$library"
done < <(find vanilla/libraries -name '*.jar' -type f | sort)
java -cp "$classpath" tools/genattrs/AttributeSuppliers.java \
  "${1:-internal/server/testdata/vanilla-26.2/attr_suppliers.tsv}"
