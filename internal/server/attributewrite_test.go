package server

import (
	"math"
	"strings"
	"testing"

	"mc-go/internal/nbt"
)

func TestAttributeWriteLifecycle(t *testing.T) {
	s := nativeSaveTestServer(t)
	enforceSession(t, s, "P")
	s.runSummon("P", []string{"pig", "1", "0", "1", `{Tags:["WriteProbe"],NoAI:1b}`})
	var pig *Entity
	for _, row := range s.entities.All() {
		if row.Type == mustEntityType("pig") {
			pig, _ = s.entities.GetPtr(row.ID)
		}
	}
	if pig == nil {
		t.Fatal("missing pig")
	}
	command := func(args string) reply {
		t.Helper()
		return s.runAttribute("P", append([]string{"@e[tag=WriteProbe,limit=1]"}, strings.Fields(args)...))
	}
	write := func(args string) {
		t.Helper()
		if r := command(args); r.fail != nil || !r.hasResult || r.result != 1 || r.outcome != commandSucceeded {
			t.Fatalf("%s: %+v", args, r)
		}
	}
	requireDirty := func(names ...string) {
		t.Helper()
		if pig.AttrDirty != (len(names) > 0) || len(pig.AttrsDirty) != len(names) {
			t.Fatalf("dirty=%v set=%v want %v", pig.AttrDirty, pig.AttrsDirty, names)
		}
		for _, name := range names {
			if !pig.AttrsDirty[name] {
				t.Fatalf("missing %s update", name)
			}
		}
		s.mobSyncFlush(pig)
		if pig.AttrDirty || len(pig.AttrsDirty) != 0 {
			t.Fatal("attribute update was not consumed")
		}
	}
	if got := entitySaveMap(pig, s.clock.count, s.entities).m["attributes"]; got == nil {
		t.Fatal("missing empty list")
	} else if list, ok := got.(nbt.List); !ok || list.Elem != nbt.TagEnd || len(list.Items) != 0 {
		t.Fatalf("unwritten attributes %#v", got)
	}
	// Flush the initial pairing before checking command-driven changes.
	s.mobSyncFlush(pig)
	requireDirty()
	write("gravity base reset")
	for _, args := range []string{"gravity base set NaN", "gravity modifier remove BAD", "gravity modifier add :a:b 1 add_value", "gravity base reset extra", "gravity modifier remove probe:x extra"} {
		if r := command(args); r.fail == nil || r.hasResult {
			t.Fatalf("%s: %+v", args, r)
		}
	}
	requireDirty()
	if len(pig.AttrTouched) != 0 {
		t.Fatal("read or syntax error created an instance")
	}
	if r := command("gravity modifier remove probe:x"); r.fail != nil || !r.hasResult || r.result != 0 || r.outcome != commandFailed {
		t.Fatalf("missing modifier %+v", r)
	}
	requireDirty("gravity")
	write("gravity base set 0.08")
	requireDirty()
	write("movement_speed base set -0.0")
	write("movement_speed base set 0.0")
	write("gravity base set 0.3")
	write("gravity base set 0.3")
	requireDirty("movement_speed", "gravity")
	write("movement_speed base set 0.0")
	if v, ok := pig.AttrBase["movement_speed"]; !ok || v != 0 || !math.Signbit(v) {
		t.Fatal("equal write replaced the raw negative zero")
	}
	requireDirty()
	write("movement_speed base reset")
	write("gravity base reset")
	requireDirty("movement_speed", "gravity")
	write("movement_speed base reset")
	requireDirty()
	write("scale modifier add :raw 1 add_value")
	if m, ok := pig.AttrMods["scale"]["minecraft:raw"]; !ok || !m.permanent || m.value != 1 {
		t.Fatalf("wrong modifier %v", pig.AttrMods)
	}
	requireDirty("scale")
	write("scale base reset")
	requireDirty()
	write("scale modifier remove raw")
	requireDirty("scale")
}
