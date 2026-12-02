//go:build blackbox

package blackbox

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

const restoredEffectPlayer = "RestoredEffects"

type restoredEffectCase struct {
	name          string
	amp, duration int32
	flags         byte
}

var restoredEffectCases = []restoredEffectCase{
	{name: "speed", amp: 2, duration: 900000, flags: 0x05},
	{name: "water_breathing", duration: -1, flags: 0x02},
	{name: "fire_resistance", amp: 200, duration: 700000, flags: 0x07},
}

type restoredEffectWire struct {
	id, amp, duration int32
	flags             byte
}

func TestColdRestoredEffectFieldsParity(t *testing.T) {
	jar := blackboxJar(t)
	port, ok := freePort()
	if !ok {
		t.Skip("loopback unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	props := map[string]string{"gamemode": "adventure", "view-distance": "2", "simulation-distance": "2", "generate-structures": "false"}
	ops := map[string]string{"ops.json": opsJSONFor(restoredEffectPlayer)}
	seedDir := t.TempDir()
	addr, say, wait := vanillaConsole(t, jar, port, props, ops, seedDir)
	seedRestoredEffects(t, ctx, addr)
	say("stop")
	if code := wait(); code != 0 {
		t.Fatalf("official source exited %d:\n%s", code, vanillaLogTailText(seedDir))
	}
	source := filepath.Join(seedDir, "world")
	sourceDurations := checkRestoredEffectDisk(t, source, "stopped official source", nil)
	copyWorld := func(t *testing.T, world string) {
		t.Helper()
		cpWorld(t, source, world)
		uuid := server.DashUUID(server.OfflineUUID(restoredEffectPlayer))
		hash := func(world string) [32]byte {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(world, "players", "data", uuid+".dat"))
			if err != nil {
				t.Fatal(err)
			}
			return sha256.Sum256(data)
		}
		want := hash(source)
		if got := hash(world); got != want {
			t.Fatalf("cold player file SHA-256 %x, want %x", got, want)
		}
		t.Logf("cold player file SHA-256 %x", want)
	}
	t.Run("vanilla", func(t *testing.T) {
		dir := t.TempDir()
		copyWorld(t, filepath.Join(dir, "world"))
		port, ok := freePort()
		if !ok {
			t.Fatal("no second official listen port")
		}
		addr, stop := startVanillaInDir(t, jar, port, props, ops, dir)
		defer stop()
		c := compactSaveOpen(t, ctx, addr, 776, restoredEffectPlayer)
		defer c.Close()
		checkColdRestoredEffects(t, ctx, c, sourceDurations)
	})
	t.Run("mc-go", func(t *testing.T) {
		world := filepath.Join(t.TempDir(), "world")
		copyWorld(t, world)
		runtime, addr, stop := nativeSavePublicServer(t, world)
		defer stop()
		c := compactSaveOpen(t, ctx, addr, 776, restoredEffectPlayer)
		defer c.Close()
		checkColdRestoredEffects(t, ctx, c, sourceDurations)
		if err := runtime.SaveWorld(); err != nil {
			t.Fatal(err)
		}
		checkRestoredEffectDisk(t, world, "Go public save", sourceDurations)
	})
}

func seedRestoredEffects(t *testing.T, ctx context.Context, addr string) {
	t.Helper()
	c := compactSaveOpen(t, ctx, addr, 776, restoredEffectPlayer)
	defer c.Close()
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	movingBorderReply(t, d.command("tp @s 8.5 -60 -8.5 0 0"), "commands.teleport.success.location.single")
	const potion = `minecraft:potion[minecraft:potion_contents={custom_effects:[{id:"minecraft:speed",amplifier:2b,duration:900000,ambient:true,show_particles:false,show_icon:true},{id:"minecraft:water_breathing",duration:-1,show_icon:false},{id:"minecraft:fire_resistance",amplifier:-56b,duration:700000,ambient:true}]}]`
	movingBorderReply(t, d.command("item replace entity @s weapon.mainhand with "+potion), "commands.item.entity.set.success.single")
	var use protocol.Buffer
	use.VarInt(0) // Main hand.
	use.VarInt(1) // Action sequence.
	use.Float(0)
	use.Float(0)
	if err := c.SendPacket(server.IDPlayUseItemSB, use.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := c.Command("tick step 40"); err != nil {
		t.Fatal(err)
	}
	warm := map[int32]restoredEffectWire{}
	readyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := c.WaitPacket(readyCtx, func(packet conformance.Packet) bool {
		if effect, ok := decodeRestoredEffect(t, packet, c.EntityID); ok {
			warm[effect.id] = effect
		}
		return len(warm) == len(restoredEffectCases)
	})
	if err != nil {
		t.Fatalf("did not see every actual typed potion effect: %v (%v)", err, warm)
	}
	for _, tc := range restoredEffectCases {
		id, _ := server.MobEffectID(tc.name)
		want := restoredEffectWire{id: id, amp: tc.amp, duration: tc.duration, flags: tc.flags | 8}
		if got := warm[id]; got != want {
			t.Fatalf("warm native %s %+v, want %+v", tc.name, got, want)
		}
		t.Logf("warm native %s amplifier=%d duration=%d flags=0x%02x", tc.name, want.amp, want.duration, want.flags)
	}
	movingBorderReply(t, d.command("save-all flush"), "commands.save.success")
}

func decodeRestoredEffect(t *testing.T, p conformance.Packet, owner int32) (restoredEffectWire, bool) {
	t.Helper()
	if p.ID != server.IDPlayUpdateMobEffect {
		return restoredEffectWire{}, false
	}
	r := protocol.NewPacketReader(p.Data)
	eid, eidErr := r.VarInt()
	id, idErr := r.VarInt()
	amp, ampErr := r.VarInt()
	duration, durationErr := r.VarInt()
	flags, flagsErr := r.Byte()
	if eidErr != nil || idErr != nil || ampErr != nil || durationErr != nil || flagsErr != nil || r.Remaining() != 0 {
		t.Fatalf("malformed Update Mob Effect %x", p.Data)
	}
	return restoredEffectWire{id: id, amp: amp, duration: duration, flags: flags}, eid == owner
}

func checkColdRestoredEffects(t *testing.T, ctx context.Context, c *conformance.PlayClient, durations map[string]int32) {
	t.Helper()
	var order []string
	got := map[int32][]restoredEffectWire{}
	observe := func(packet conformance.Packet) {
		switch packet.ID {
		case server.IDPlaySyncPos:
			order = append(order, "Sync Position")
		case server.IDPlaySetHealth:
			order = append(order, "Health")
		case server.IDPlayChunkBatchStart:
			order = append(order, "Batch Start")
		case server.IDPlayUpdateAttributes:
			r := protocol.NewPacketReader(packet.Data)
			if eid, err := r.VarInt(); err == nil && eid == c.EntityID {
				order = append(order, "own Attributes")
			}
		}
		if effect, ok := decodeRestoredEffect(t, packet, c.EntityID); ok {
			got[effect.id] = append(got[effect.id], effect)
			order = append(order, fmt.Sprintf("effect %d", effect.id))
		}
	}
	for _, packet := range c.InitialPackets() {
		observe(packet)
	}
	fenceCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := compactSaveFence(fenceCtx, c, "cold-restored-effects", observe); err != nil {
		t.Fatal(err)
	}
	afterEffects := []string{"own Attributes", "Health", "Batch Start"}
	complete := func() bool {
		for _, marker := range afterEffects {
			if !slices.Contains(order, marker) {
				return false
			}
		}
		return true
	}
	if !complete() {
		if _, err := c.WaitPacket(fenceCtx, func(p conformance.Packet) bool {
			observe(p)
			return complete()
		}); err != nil {
			t.Fatalf("cold initial attributes, health and chunk batch: %v; order=%v", err, order)
		}
	}
	t.Logf("cold own update order %v", order)
	positionAt := slices.Index(order, "Sync Position")
	firstSyncAt := min(slices.Index(order, afterEffects[0]), slices.Index(order, afterEffects[1]), slices.Index(order, afterEffects[2]))
	if positionAt == -1 {
		t.Fatal("cold join did not send Sync Position")
	}
	if len(got) != len(restoredEffectCases) {
		t.Errorf("cold own effect ID set = %v, want %d effects", got, len(restoredEffectCases))
	}
	d := movingBorderDriver{t: t, ctx: ctx, client: c}
	live := readRestoredEffectsLive(t, &d)
	for _, tc := range restoredEffectCases {
		id, _ := server.MobEffectID(tc.name)
		want := restoredEffectWire{id: id, amp: tc.amp, duration: durations[tc.name], flags: tc.flags}
		updates := got[id]
		if len(updates) != 1 || updates[0] != want {
			t.Errorf("cold own %s updates %+v, want one %+v", tc.name, updates, want)
		}
		t.Logf("cold own %s updates %+v", tc.name, updates)
		at := slices.Index(order, fmt.Sprintf("effect %d", id))
		if at <= positionAt || at >= firstSyncAt {
			t.Errorf("cold %s effect must follow Sync Position and precede own Attributes, Health and the opening batch", tc.name)
		}
		checkRestoredEffectLive(t, live["minecraft:"+tc.name], tc, want.duration)
	}
}

func readRestoredEffectsLive(t *testing.T, d *movingBorderDriver) map[string]map[string]string {
	t.Helper()
	args := movingBorderReply(t, d.command("data get entity @s active_effects"), "commands.data.entity.query")
	if len(args) != 2 {
		t.Fatalf("live effects query args %#v", args)
	}
	raw := strings.TrimSpace(mobKBComponentTextBB(args[1]))
	t.Logf("live active effects %s", raw)
	if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
		t.Fatalf("live effects are not a list: %q", raw)
	}
	// Read the fixture's flat scalar compounds by ID. Each server may
	// serialize the list in a different order.
	rows := map[string]map[string]string{}
	rest := strings.TrimSpace(raw[1 : len(raw)-1])
	for rest != "" {
		row, next, ok := strings.Cut(rest, "}")
		if !ok || !strings.HasPrefix(row, "{") {
			t.Fatalf("malformed live effect row in %q", raw)
		}
		fields := map[string]string{}
		for _, pair := range strings.Split(row[1:], ",") {
			key, value, ok := strings.Cut(pair, ":")
			if !ok {
				t.Fatalf("malformed field in live effects %q", raw)
			}
			fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
		name := strings.Trim(fields["id"], "\"'")
		if _, duplicate := rows[name]; name == "" || duplicate {
			t.Fatalf("unexpected live effect ID %q in %q", name, raw)
		}
		rows[name] = fields
		rest = strings.TrimSpace(next)
		if rest != "" {
			var separated bool
			rest, separated = strings.CutPrefix(rest, ",")
			if !separated {
				t.Fatalf("malformed live effects list %q", raw)
			}
			rest = strings.TrimSpace(rest)
		}
	}
	if len(rows) != len(restoredEffectCases) {
		t.Fatalf("live effects contain %d rows, want %d: %q", len(rows), len(restoredEffectCases), raw)
	}
	return rows
}

func checkRestoredEffectLive(t *testing.T, fields map[string]string, tc restoredEffectCase, duration int32) {
	t.Helper()
	if fields == nil {
		t.Errorf("missing %s in live effect list", tc.name)
		return
	}
	ticks, err := strconv.ParseInt(fields["duration"], 10, 32)
	if err != nil || !restoredEffectDurationMatches(int32(ticks), duration) {
		t.Errorf("%s live duration %q, want remaining ticks within saved %d", tc.name, fields["duration"], duration)
	}
	wants := restoredEffectByteFields(tc)
	for _, key := range []string{"amplifier", "ambient", "show_particles", "show_icon", "hidden_effect"} {
		got, gotOK := fields[key]
		want, wantOK := wants[key]
		if gotOK != wantOK || gotOK && got != fmt.Sprintf("%db", want) {
			t.Errorf("%s live %s=%q (%t), want %db (%t)", tc.name, key, got, gotOK, want, wantOK)
		}
	}
}

func restoredEffectByteFields(tc restoredEffectCase) map[string]int8 {
	fields := map[string]int8{"show_icon": int8(tc.flags >> 2 & 1)}
	if tc.amp != 0 {
		fields["amplifier"] = int8(tc.amp)
	}
	if tc.flags&1 != 0 {
		fields["ambient"] = 1
	}
	if tc.flags&2 == 0 {
		fields["show_particles"] = 0
	}
	return fields
}

func restoredEffectDurationMatches(value, remaining int32) bool {
	if remaining == -1 {
		return value == -1
	}
	return value > 0 && value <= remaining
}

func checkRestoredEffectDisk(t *testing.T, world, label string, maximum map[string]int32) map[string]int32 {
	t.Helper()
	player := readPlayerSaveNBT(t, world, restoredEffectPlayer)
	effects, _ := player["active_effects"].(nbt.List)
	if effects.Elem != nbt.TagCompound || len(effects.Items) != len(restoredEffectCases) {
		t.Fatalf("%s active_effects = %#v", label, effects)
	}
	byName := map[string]map[string]any{}
	for _, value := range effects.Items {
		row, _ := value.(map[string]any)
		name, _ := row["id"].(string)
		byName[name] = row
	}
	durations := map[string]int32{}
	for _, tc := range restoredEffectCases {
		row := byName["minecraft:"+tc.name]
		duration, ok := row["duration"].(int32)
		wantDuration := tc.duration
		if maximum != nil {
			wantDuration = maximum[tc.name]
		}
		if !ok || !restoredEffectDurationMatches(duration, wantDuration) {
			t.Fatalf("%s %s duration %T %v, want TagInt remaining within %d", label, tc.name, row["duration"], row["duration"], wantDuration)
		}
		durations[tc.name] = duration
		wants := restoredEffectByteFields(tc)
		for _, key := range []string{"amplifier", "ambient", "show_particles", "show_icon", "hidden_effect"} {
			got, gotOK := row[key]
			want, wantOK := wants[key]
			if gotOK != wantOK || gotOK && got != want {
				t.Fatalf("%s %s %s=%T %v (%t), want TagByte %d (%t)", label, tc.name, key, got, got, gotOK, want, wantOK)
			}
		}
		t.Logf("%s %s duration=%d typed row=%#v", label, tc.name, duration, row)
	}
	return durations
}
