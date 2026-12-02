//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type fractionalSavedPlayer struct {
	pos      [3]float64
	rotation [2]float32
	health   float32
	xp       deathXPSync
}

func TestFractionalPlayerNativeSaveParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	const name = "FractionalSave"
	want := fractionalSavedPlayer{
		pos:      [3]float64{0.5, -60, 0.5},
		rotation: [2]float32{176.25, 14.5},
		health:   14.75,
		xp:       deathXPSync{progress: 0.27272722, level: 2, total: 19},
	}
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	sourceDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, map[string]string{"ops.json": opsJSONFor(name)}, sourceDir)
	c := compactSaveOpen(t, ctx, addr, 776, name)
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("gamerule minecraft:natural_health_regeneration false"), "commands.gamerule.set")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	age := d.age()
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g %g %g", want.pos[0], want.pos[1], want.pos[2], want.rotation[0], want.rotation[1])); err != nil {
		t.Fatal(err)
	}
	checkAnchorSync(t, "official source", waitFractionalPlayerPosition(t, c, want.pos).Data, want.pos, want.rotation[0], want.rotation[1])
	if err := c.Command("damage @s 5.25 minecraft:generic"); err != nil {
		t.Fatal(err)
	}
	var damaged bool
	p := mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySystemChatCB {
			key, _, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
			damaged = damaged || ok && key == "commands.damage.success"
		}
		return damaged && p.ID == server.IDPlaySetHealth
	})
	seedHealth := decodeFractionalPlayerHealth(t, p)
	if seedHealth != want.health {
		t.Fatalf("official Set Health = %g, want %g", seedHealth, want.health)
	}
	if err := c.Command("experience add @s 19 points"); err != nil {
		t.Fatal(err)
	}
	p = mixedWait(t, c, func(p conformance.Packet) bool { return p.ID == server.IDPlaySetExperience })
	seedXP := decodeDeathXPSync(t, p)
	if seedXP != want.xp {
		t.Fatalf("official Set Experience = %+v, want %+v", seedXP, want.xp)
	}
	t.Logf("official source health=%g experience=%+v", seedHealth, seedXP)
	checkFractionalPlayerLive(t, &d, "official", want)
	d.expectAge(age)
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
	_ = c.Close()
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official server exited %d:\n%s", code, vanillaLogTailText(sourceDir))
	}
	source := filepath.Join(sourceDir, "world")
	checkFractionalPlayerFile(t, source, name, "official save", want)
	if t.Failed() {
		return
	}

	world := filepath.Join(t.TempDir(), "world")
	cpWorld(t, source, world)
	runtime, addr, stop := nativeSavePublicServer(t, world)
	defer stop()
	c = compactSaveOpen(t, ctx, addr, 776, name)
	defer c.Close()
	checkFractionalPlayerJoin(t, c, "Go cold join", want, false)
	d = movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	checkFractionalPlayerLive(t, &d, "Go cold join", want)

	// Omit angles so the write witness cannot replace the loaded rotation.
	want.pos = [3]float64{8.5, -60, -8.5}
	if err := c.Command(fmt.Sprintf("tp @s %g %g %g", want.pos[0], want.pos[1], want.pos[2])); err != nil {
		t.Fatal(err)
	}
	waitFractionalPlayerPosition(t, c, want.pos)
	if err := runtime.SaveWorld(); err != nil {
		t.Fatal(err)
	}
	checkFractionalPlayerFile(t, world, name, "Go SaveWorld", want)
	if t.Failed() {
		return
	}

	// Keep the flush receipt's world separate from logout and shutdown writes.
	readbackDir := t.TempDir()
	cpWorld(t, world, filepath.Join(readbackDir, "world"))
	_ = c.Close()
	stop()
	port, ok = freePort()
	if !ok {
		t.Fatal("no loopback port for official readback")
	}
	addr, stopVanilla := startVanillaInDir(t, jar, port, props, map[string]string{"ops.json": opsJSONFor(name)}, readbackDir)
	defer stopVanilla()
	readback := compactSaveOpen(t, ctx, addr, 776, name)
	defer readback.Close()
	checkFractionalPlayerJoin(t, readback, "official cold join", want, true)
	d = movingBorderDriver{t: t, ctx: ctx, client: readback}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	checkFractionalPlayerLive(t, &d, "official cold join", want)
}

func checkFractionalPlayerJoin(t *testing.T, c *conformance.PlayClient, label string, want fractionalSavedPlayer, waitForVitals bool) {
	t.Helper()
	var syncs int
	var health []float32
	var xp []deathXPSync
	collect := func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlaySyncPos:
			syncs++
			checkAnchorSync(t, label, p.Data, want.pos, want.rotation[0], want.rotation[1])
		case server.IDPlaySetHealth:
			health = append(health, decodeFractionalPlayerHealth(t, p))
		case server.IDPlaySetExperience:
			xp = append(xp, decodeDeathXPSync(t, p))
		}
	}
	for _, p := range c.InitialPackets() {
		collect(p)
	}
	// Official vitals can arrive on the first player tick after readiness.
	if waitForVitals && (len(health) == 0 || len(xp) == 0) {
		mixedWait(t, c, func(p conformance.Packet) bool {
			collect(p)
			return len(health) != 0 && len(xp) != 0
		})
	}
	t.Logf("%s health=%v experience=%+v", label, health, xp)
	if syncs != 1 || !slices.Equal(health, []float32{want.health}) || !slices.Equal(xp, []deathXPSync{want.xp}) {
		t.Errorf("%s: %d Sync Position packets, health=%v experience=%+v, want one position, [%g] and [%+v]", label, syncs, health, xp, want.health, want.xp)
	}
}

func waitFractionalPlayerPosition(t *testing.T, c *conformance.PlayClient, pos [3]float64) conformance.Packet {
	t.Helper()
	return mixedWait(t, c, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySyncPos {
			return false
		}
		x, y, z, ok := parseSyncPos(p.Data)
		return ok && [3]float64{x, y, z} == pos
	})
}

func decodeFractionalPlayerHealth(t *testing.T, p conformance.Packet) float32 {
	t.Helper()
	r := protocol.NewPacketReader(p.Data)
	health, healthErr := r.Float()
	food, foodErr := r.VarInt()
	saturation, saturationErr := r.Float()
	if healthErr != nil || foodErr != nil || saturationErr != nil || r.Remaining() != 0 || food != 20 || saturation != 5 {
		t.Fatalf("malformed or unexpected Set Health %x (health=%g, food=%d, saturation=%g)", p.Data, health, food, saturation)
	}
	return health
}

func checkFractionalPlayerLive(t *testing.T, d *movingBorderDriver, label string, want fractionalSavedPlayer) {
	t.Helper()
	var rotation [2]float32
	var sawRotation bool
	for _, p := range d.command("data get entity @s Rotation") {
		key, args, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if ok && key == "commands.data.entity.query" && len(args) == 2 {
			rotation = playerRotationPairBB(playerRotationTextBB(args[1]))
			sawRotation = true
		}
	}
	if !sawRotation || rotation != want.rotation {
		t.Errorf("%s live Rotation=%v, receipt=%t, want %v", label, rotation, sawRotation, want.rotation)
	}
	const token = "fractional-player-live"
	cmd := fmt.Sprintf(`execute if entity @s[gamemode=adventure,x=%g,y=%g,z=%g,distance=..0.01] if data entity @s {Health:%gf,XpP:%gf,XpLevel:%d,XpTotal:%d} run tellraw @s "%s"`,
		want.pos[0], want.pos[1], want.pos[2], want.health, want.xp.progress, want.xp.level, want.xp.total, token)
	if !slices.ContainsFunc(d.command(cmd), func(p conformance.Packet) bool { return compactSaveLiteralToken(p, token) }) {
		t.Errorf("%s live Adventure position, Health or XP predicate did not match", label)
	}
}

func checkFractionalPlayerFile(t *testing.T, world, name, label string, want fractionalSavedPlayer) {
	t.Helper()
	data := readPlayerSaveNBT(t, world, name)
	pos, _ := data["Pos"].(nbt.List)
	rotation, _ := data["Rotation"].(nbt.List)
	health, healthIsFloat := data["Health"].(float32)
	progress, progressIsFloat := data["XpP"].(float32)
	t.Logf("%s Pos=%#v Rotation=%#v Health=%T %v (0x%08x) XpP=%T %v (0x%08x) XpLevel=%T %v XpTotal=%T %v",
		label, pos, rotation, data["Health"], data["Health"], math.Float32bits(health), data["XpP"], data["XpP"], math.Float32bits(progress),
		data["XpLevel"], data["XpLevel"], data["XpTotal"], data["XpTotal"])
	if pos.Elem != nbt.TagDouble || !slices.Equal(pos.Items, []any{want.pos[0], want.pos[1], want.pos[2]}) {
		t.Errorf("%s Pos=%#v, want TagDouble list %v", label, pos, want.pos)
	}
	if rotation.Elem != nbt.TagFloat || !slices.Equal(rotation.Items, []any{want.rotation[0], want.rotation[1]}) {
		t.Errorf("%s Rotation=%#v, want TagFloat list %v", label, rotation, want.rotation)
	}
	if !healthIsFloat || health != want.health || !progressIsFloat || progress != want.xp.progress ||
		data["XpLevel"] != want.xp.level || data["XpTotal"] != want.xp.total {
		t.Errorf("%s Health and XP tags differ from TagFloat Health=%g XpP=%g and TagInt XpLevel=%d XpTotal=%d",
			label, want.health, want.xp.progress, want.xp.level, want.xp.total)
	}
}
