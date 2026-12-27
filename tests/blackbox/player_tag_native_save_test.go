//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/server"
)

func TestPlayerTagNativeSaveParity(t *testing.T) {
	const actor = "SavedPlayerTags"
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	startOfficial := func(dir string) (movingBorderDriver, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, ops, dir)
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		return movingBorderDriver{t: t, ctx: ctx, client: client}, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	checkSaved := func(world string, want ...string) {
		t.Helper()
		value, present := readPlayerSaveNBT(t, world, actor)["Tags"]
		if len(want) == 0 {
			if present {
				t.Fatalf("empty tag set saved as %#v", value)
			}
			return
		}
		list, ok := value.(nbt.List)
		if !ok || list.Elem != nbt.TagString {
			t.Fatalf("saved Tags = %#v, want TAG_List of TAG_String", value)
		}
		got := make([]string, 0, len(list.Items))
		for _, item := range list.Items {
			tag, ok := item.(string)
			if !ok {
				t.Fatalf("saved tag %T(%v) is not a string", item, item)
			}
			got = append(got, tag)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("saved tags %v, want %v", got, want)
		}
	}
	checkSelector := func(client *conformance.PlayClient, selector string) {
		t.Helper()
		if err := client.Command("execute if entity " + selector + ` run tellraw @s "tags-selected"`); err != nil {
			t.Fatal(err)
		}
		matched := false
		err := compactSaveFence(ctx, client, "tags-checked", func(p conformance.Packet) {
			matched = matched || compactSaveLiteralToken(p, "tags-selected")
		})
		if err != nil || !matched {
			t.Fatalf("selector %s matched=%t, fence error=%v", selector, matched, err)
		}
	}

	sourceDir := t.TempDir()
	source := filepath.Join(sourceDir, "world")
	seed, stopSeed := startOfficial(sourceDir)
	for _, tag := range []string{"zeta", "alpha", "mu"} {
		movingBorderReply(t, seed.command("tag @s add "+tag), "commands.tag.add.success.single")
	}
	checkSelector(seed.client, "@s[tag=zeta,tag=alpha,tag=mu]")
	stopSeed()
	checkSaved(source, "alpha", "mu", "zeta")

	world := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, source, world, "native scoreboard tags to mc-go")
	writeTags := func(world string, values []any) {
		t.Helper()
		root := readPlayerSaveNBT(t, world, actor)
		root["Tags"] = nbt.List{Elem: nbt.TagString, Items: values}
		var raw bytes.Buffer
		writer := gzip.NewWriter(&raw)
		if err := nbt.WriteNamed(writer, "", root); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		name := server.DashUUID(server.OfflineUUID(actor)) + ".dat"
		if err := os.WriteFile(filepath.Join(world, "players", "data", name), raw.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}

	}
	writeTags(world, []any{"zeta", "mu", "zeta", "alpha"})
	runtime, addr, stopGo := nativeSavePublicServer(t, world)
	client := compactSaveOpen(t, ctx, addr, 776, actor)
	checkSelector(client, "@s[tag=zeta,tag=alpha,tag=mu]")
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSaved(world, "alpha", "mu", "zeta")
	driver := movingBorderDriver{t: t, ctx: ctx, client: client}
	movingBorderReply(t, driver.command("tag @s remove alpha"), "commands.tag.remove.success.single")
	checkSelector(client, "@s[tag=zeta,tag=mu,tag=!alpha]")
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSaved(world, "mu", "zeta")

	readbackDir := t.TempDir()
	readback := filepath.Join(readbackDir, "world")
	copyVerifiedNormalColdWorld(t, world, readback, "mc-go scoreboard tags to vanilla")
	for _, tag := range []string{"zeta", "mu"} {
		movingBorderReply(t, driver.command("tag @s remove "+tag), "commands.tag.remove.success.single")
	}
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSaved(world)
	stopGo()

	official, stopOfficial := startOfficial(readbackDir)
	checkSelector(official.client, "@s[tag=zeta,tag=mu,tag=!alpha]")
	stopOfficial()
	checkSaved(readback, "mu", "zeta")

	// Both readers receive the same oversized native player list. The
	// duplicate uses an input position even though it occupies no new
	// command slot. An entry after the first 1024 must stay invisible.
	bounded := filepath.Join(t.TempDir(), "world")
	copyVerifiedNormalColdWorld(t, source, bounded, "native player with bounded scoreboard tags")
	var values []any
	var want []string
	for i := range 1023 {
		tag := fmt.Sprintf("v%04d", i)
		values = append(values, tag)
		want = append(want, tag)
	}
	writeTags(bounded, append(values, "v0000", "past"))
	verifyCapacity := func(d movingBorderDriver) {
		t.Helper()
		checkSelector(d.client, "@s[tag=v0000,tag=v1022,tag=!past]")
		movingBorderReply(t, d.command("tag @s add next"), "commands.tag.add.success.single")
		movingBorderReply(t, d.command("tag @s add full"), "commands.tag.add.failed")
		movingBorderReply(t, d.command("tag @s remove v0000"), "commands.tag.remove.success.single")
		movingBorderReply(t, d.command("tag @s add reuse"), "commands.tag.add.success.single")
		checkSelector(d.client, "@s[tag=!v0000,tag=v1022,tag=!past,tag=next,tag=!full,tag=reuse]")
	}
	want = append([]string{"next", "reuse"}, want[1:]...)
	nativeDir := t.TempDir()
	nativeWorld := filepath.Join(nativeDir, "world")
	copyVerifiedNormalColdWorld(t, bounded, nativeWorld, "same bounded list to vanilla")
	nativeDriver, stopNative := startOfficial(nativeDir)
	verifyCapacity(nativeDriver)
	stopNative()
	checkSaved(nativeWorld, want...)
	boundedRuntime, boundedAddr, stopBounded := nativeSavePublicServer(t, bounded)
	boundedClient := compactSaveOpen(t, ctx, boundedAddr, 776, actor)
	verifyCapacity(movingBorderDriver{t: t, ctx: ctx, client: boundedClient})
	if err := boundedRuntime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkSaved(bounded, want...)
	stopBounded()
}
