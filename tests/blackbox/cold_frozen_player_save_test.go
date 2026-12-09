//go:build blackbox

package blackbox

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestColdFrozenPlayerNativeSaveParity(t *testing.T) {
	const actor, cap = "FrozenSave", int32(140)
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"view-distance": "2", "simulation-distance": "2"}
	ops := map[string]string{"ops.json": opsJSONFor(actor)}
	startOfficial := func(t *testing.T, dir string) (*conformance.PlayClient, func()) {
		t.Helper()
		port, ok := freePort()
		if !ok {
			t.Fatal("loopback port unavailable")
		}
		addr, say, wait := vanillaConsole(t, jar, port, props, ops, dir)
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		return client, func() {
			say("stop")
			if code := wait(); code != 0 {
				t.Fatalf("vanilla exited %d:\n%s", code, vanillaLogTailText(dir))
			}
		}
	}
	checkSaved := func(t *testing.T, world string) {
		t.Helper()
		if got := readPlayerSaveNBT(t, world, actor)["TicksFrozen"]; got != cap {
			t.Fatalf("saved TicksFrozen = %T(%v), want int32(%d)", got, got, cap)
		}
	}

	sourceDir := t.TempDir()
	sourceWorld := filepath.Join(sourceDir, "world")
	seed, stopSeed := startOfficial(t, sourceDir)
	for _, packet := range seed.InitialPackets() {
		if frozen, found := ownFrozenPlayerMetadata(t, seed.EntityID, packet); found {
			t.Fatalf("fresh player sent frozen tick metadata %d", frozen)
		}
	}
	for _, command := range []string{
		"tick freeze",
		"gamerule minecraft:freeze_damage false",
		"tp @s 0.5 -60 0.5",
		"fill 0 -60 0 0 -57 0 minecraft:powder_snow",
	} {
		if err := seed.Command(command); err != nil {
			t.Fatal(err)
		}
	}
	freezeCtx, cancelFreeze := context.WithTimeout(ctx, 30*time.Second)
	defer cancelFreeze()
	if _, err := seed.WaitPacket(freezeCtx, func(packet conformance.Packet) bool {
		got, found := ownFrozenPlayerMetadata(t, seed.EntityID, packet)
		return found && got == cap
	}); err != nil {
		t.Fatalf("powder snow exposure did not reach %d freezing ticks: %v", cap, err)
	}
	driver := movingBorderDriver{t: t, ctx: ctx, client: seed}
	movingBorderReply(t, driver.command("save-all flush"), "commands.save.success")
	checkSaved(t, sourceWorld)
	stopSeed()
	checkSaved(t, sourceWorld)

	t.Run("vanilla-cold-reference", func(t *testing.T) {
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		copyVerifiedNormalColdWorld(t, sourceWorld, world, "vanilla freezing to vanilla")
		client, stop := startOfficial(t, dir)
		checkColdFrozenPlayerJoin(t, client, cap)
		stop()
		checkSaved(t, world)
	})

	t.Run("mc-go-cold-and-vanilla-readback", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyVerifiedNormalColdWorld(t, sourceWorld, world, "vanilla freezing to mc-go")
		runtime, addr, stopGo := nativeSavePublicServer(t, world)
		client := compactSaveOpen(t, ctx, addr, 776, actor)
		checkColdFrozenPlayerJoin(t, client, cap)
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		checkSaved(t, world)
		_ = client.Close()
		deadline := time.Now().Add(10 * time.Second)
		for runtime.OnlineCount() != 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if runtime.OnlineCount() != 0 {
			t.Fatal("mc-go did not retire the frozen player after disconnect")
		}
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		checkSaved(t, world)
		dir := t.TempDir()
		readback := filepath.Join(dir, "world")
		copyVerifiedNormalColdWorld(t, world, readback, "mc-go freezing to vanilla")
		stopGo()
		official, stopOfficial := startOfficial(t, dir)
		checkColdFrozenPlayerJoin(t, official, cap)
		stopOfficial()
		checkSaved(t, readback)
	})
}

func checkColdFrozenPlayerJoin(t *testing.T, client *conformance.PlayClient, want int32) {
	t.Helper()
	for _, packet := range client.InitialPackets() {
		if packet.ID == server.IDPlaySetHealth {
			break
		}
		if count, found := ownFrozenPlayerMetadata(t, client.EntityID, packet); found {
			if count != want {
				t.Fatalf("opening frozen tick metadata = %d, want %d", count, want)
			}
			return
		}
	}
	t.Fatalf("missing opening frozen tick metadata before health, want %d", want)
}

func ownFrozenPlayerMetadata(t *testing.T, entityID int32, packet conformance.Packet) (int32, bool) {
	t.Helper()
	if packet.ID != server.IDPlayEntityMetadata {
		return 0, false
	}
	r := protocol.NewPacketReader(packet.Data)
	id, err := r.VarInt()
	if err != nil {
		t.Fatal(err)
	}
	if id != entityID {
		return 0, false
	}
	for {
		idx, err := r.Byte()
		if err != nil {
			t.Fatal(err)
		}
		if idx == 0xff {
			return 0, false
		}
		kind, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if idx == 7 {
			value, err := r.VarInt()
			if kind != 1 || err != nil {
				t.Fatalf("frozen tick metadata serializer=%d value=%d error=%v", kind, value, err)
			}
			return value, true
		}
		if kind < 0 || kind > 255 || !skipMetaVal(r, byte(kind)) {
			t.Fatalf("unsupported metadata serializer %d at index %d", kind, idx)
		}
	}
}
