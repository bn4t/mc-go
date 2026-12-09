//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const coldPortalPlayer = "CooldownSave"
const coldPortalSeed = int32(600)
const coldPortalYaw, coldPortalPitch = float32(22.5), float32(-11.25)

func TestColdPortalCooldownSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{
		"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false",
	}
	ops := map[string]string{"ops.json": opsJSONFor(coldPortalPlayer)}
	source, initial := seedColdPortalWorld(t, ctx, jar, props, ops)

	startOfficial := func(t *testing.T, from string) (string, string, func()) {
		t.Helper()
		p, ok := freePort()
		if !ok {
			t.Skip("loopback unavailable")
		}
		dir := t.TempDir()
		world := filepath.Join(dir, "world")
		copyColdPortalWorld(t, from, world)
		address, stop := startVanillaInDir(t, jar, p, props, ops, dir)
		return address, world, stop
	}

	t.Run("official-cold", func(t *testing.T) {
		address, _, stop := startOfficial(t, source)
		defer stop()
		checkColdPortalJoin(t, ctx, address, initial, coldPortalSeed)
	})

	t.Run("go-cold-and-official-readback", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyColdPortalWorld(t, source, world)
		runtime, address, stop := nativeSavePublicServer(t, world)
		defer stop()
		d := checkColdPortalJoin(t, ctx, address, initial, coldPortalSeed)
		moved := [3]float64{0.75, initial[1], initial[2]}
		if err := d.client.Move(moved[0], moved[1], moved[2], coldPortalYaw, coldPortalPitch, true); err != nil {
			t.Fatal(err)
		}
		checkFallSavePose(t, d, "Go accepted move", moved, "if block ~ ~ ~ minecraft:air")
		movingBorderReply(t, d.command("scoreboard objectives remove "+effectiveSpawnFrameObjective), "commands.scoreboard.objectives.remove.success")
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		remaining := checkColdPortalSave(t, world, moved, coldPortalSeed)

		// Copy the completed public flush before disconnect writes again.
		address, readbackWorld, stopOfficial := startOfficial(t, world)
		defer stopOfficial()
		_ = d.client.Close()
		stop()
		official := checkColdPortalJoin(t, ctx, address, moved, remaining)
		movingBorderReply(t, official.command("save-all flush"), "commands.save.success")
		checkColdPortalSave(t, readbackWorld, moved, remaining)
	})
}

func seedColdPortalWorld(t *testing.T, ctx context.Context, jar string, props, ops map[string]string) (string, [3]float64) {
	t.Helper()
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	sourceDir := t.TempDir()
	source := filepath.Join(sourceDir, "world")
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, sourceDir)
	seed := compactSaveOpen(t, ctx, addr, 776, coldPortalPlayer)
	checkColdPortalJoinField(t, seed, 0)
	initial := [3]float64{0.5, -60, 0.5}
	if err := seed.Command("tp @s 0.5 -60 0.5 22.5 -11.25"); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "vanilla seed", waitFractionalPlayerPosition(t, seed, initial).Data, initial, coldPortalYaw, coldPortalPitch)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	_ = seed.Close()
	root := readPlayerSaveNBT(t, source, coldPortalPlayer)
	if root["PortalCooldown"] != int32(0) {
		t.Fatalf("fresh player saved PortalCooldown %T(%v), want int32(0)", root["PortalCooldown"], root["PortalCooldown"])
	}
	// The longer synthetic cooldown stays positive through readiness and a
	// public flush. The official player file supplies the rest of the state.
	root["PortalCooldown"] = coldPortalSeed
	var raw bytes.Buffer
	w := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(w, "", root); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coldPortalPlayerFile(source), raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return source, initial
}

func coldPortalPlayerFile(world string) string {
	return filepath.Join(world, "players", "data", server.DashUUID(server.OfflineUUID(coldPortalPlayer))+".dat")
}

func copyColdPortalWorld(t *testing.T, from, to string) {
	t.Helper()
	copyTree(t, from, to)
	before, err := os.ReadFile(coldPortalPlayerFile(from))
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(coldPortalPlayerFile(to))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("copied player file differs from the completed input")
	}
	t.Logf("exact input player file SHA-256 %x", sha256.Sum256(after))
}

func checkColdPortalSave(t *testing.T, world string, pos [3]float64, upper int32) int32 {
	t.Helper()
	data := readPlayerSaveNBT(t, world, coldPortalPlayer)
	remaining, valid := data["PortalCooldown"].(int32)
	got, _ := data["Pos"].(nbt.List)
	if !valid || remaining <= 0 || remaining >= upper || got.Elem != nbt.TagDouble || !slices.Equal(got.Items, []any{pos[0], pos[1], pos[2]}) {
		t.Fatalf("flush cooldown %T(%v) with pose %#v, want positive below %d and pose %v", data["PortalCooldown"], data["PortalCooldown"], data["Pos"], upper, pos)
	}
	t.Logf("completed flush PortalCooldown int32(%d), pose %v", remaining, pos)
	return remaining
}

func checkColdPortalJoin(t *testing.T, ctx context.Context, address string, pos [3]float64, cooldown int32) *movingBorderDriver {
	t.Helper()
	client := compactSaveOpen(t, ctx, address, 776, coldPortalPlayer)
	checkColdPortalJoinField(t, client, cooldown)
	syncs := 0
	for _, p := range client.InitialPackets() {
		if p.ID == server.IDPlaySyncPos {
			checkAnchorSync(t, "cooldown cold pose", p.Data, pos, coldPortalYaw, coldPortalPitch)
			syncs++
		}
	}
	if syncs != 1 {
		t.Fatalf("cold pose received %d Sync Position packets, want one", syncs)
	}
	d := &movingBorderDriver{t: t, ctx: ctx, client: client}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age := d.age()
	before := getColdPortalCooldown(t, d)
	movingBorderReply(t, d.command("scoreboard objectives add "+effectiveSpawnFrameObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	waitEffectiveSpawnFrames(t, d, "cold cooldown decay")
	after := getColdPortalCooldown(t, d)
	d.expectAge(age)
	if before > cooldown || after <= 0 || after >= before {
		t.Fatalf("cold cooldown sample %d→%d, want decreasing positive values at most %d", before, after, cooldown)
	}
	t.Logf("observed live cooldown %d→%d with frozen game age %d", before, after, age)
	return d
}

func getColdPortalCooldown(t *testing.T, d *movingBorderDriver) int32 {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s PortalCooldown"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("unexpected live cooldown receipt %#v", args)
	}
	value, err := strconv.ParseInt(playerRotationTextBB(args[1]), 10, 32)
	if err != nil {
		t.Fatalf("invalid live cooldown receipt %#v", args[1])
	}
	return int32(value)
}

func checkColdPortalJoinField(t *testing.T, c *conformance.PlayClient, want int32) {
	t.Helper()
	for _, p := range c.InitialPackets() {
		if p.ID != server.IDPlayJoinGame {
			continue
		}
		r := protocol.NewPacketReader(p.Data)
		if _, err := r.Read(5); err != nil { // entity ID and hardcore byte
			t.Fatal(err)
		}
		count, err := r.VarInt()
		if err != nil || count < 1 || count > 64 {
			t.Fatalf("Join Game dimension count %d, err %v", count, err)
		}
		for range count {
			if _, err := r.String(); err != nil {
				t.Fatal(err)
			}
		}
		for range 3 { // limits and distances
			if _, err := r.VarInt(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := r.Read(3); err != nil { // flags preceding CommonPlayerSpawnInfo
			t.Fatal(err)
		}
		kind, kindErr := r.VarInt()
		dim, dimErr := r.String()
		if kindErr != nil || dimErr != nil || kind != 0 || dim != "minecraft:overworld" {
			t.Fatalf("Join Game dimension %d/%q, errors %v/%v", kind, dim, kindErr, dimErr)
		}
		if _, err := r.Read(12); err != nil { // hashed seed, modes, debug and flat
			t.Fatal(err)
		}
		death, err := r.Bool()
		if err != nil || death {
			t.Fatalf("Join Game unexpected death location presence %t, err %v", death, err)
		}
		got, err := r.VarInt()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.VarInt(); err != nil || r.Remaining() != 2 {
			t.Fatalf("Join Game sea level or final flags invalid, err %v, bytes %d", err, r.Remaining())
		}
		t.Logf("Join Game PortalCooldown %d, exact input %d", got, want)
		if got != want {
			t.Errorf("Join Game PortalCooldown = %d, want %d", got, want)
		}
		return
	}
	t.Fatal("Join Game packet missing")
}
