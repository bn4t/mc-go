//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const (
	shallowColdFrames   = 16
	shallowColdAttempts = 3
)

// TestPlayerColdShallowGapParity compares two short falls from saved feet
// positions above a stone floor during ordinary cold Survival login.
func TestPlayerColdShallowGapParity(t *testing.T) {
	const watcherName = "ColdGapWatch"
	if os.Getenv(targetProp) != "" {
		t.Skip("cold player-file comparison needs in-process mc-go configuration")
	}
	jar := blackboxJar(t)
	for _, endpoint := range []string{"vanilla", "mc-go"} {
		t.Run(endpoint, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			dir := t.TempDir()
			worldDir := filepath.Join(dir, "world")
			cases := []shallowColdCase{
				{label: "gap-0.42", name: "ColdGapLow", pos: [3]float64{2.5, 162.42, 2.5}, contacts: []int32{7, 13}},
				{label: "gap-0.75", name: "ColdGapHigh", pos: [3]float64{3.5, 162.75, 2.5}, contacts: []int32{12}, observerAbsolutes: []int32{12, 14}},
			}
			ops := []string{watcherName}
			for i := range cases {
				tc := &cases[i]
				for attempt := range tc.seeds {
					name := tc.name
					if attempt > 0 {
						name = fmt.Sprintf("%s%d", name, attempt+1)
					}
					seed := &tc.seeds[attempt]
					seed.label, seed.name, seed.pos = tc.label, name, tc.pos
					seed.write(t, worldDir)
					ops = append(ops, name)
				}
			}
			var addr string
			if endpoint == "vanilla" {
				addr, _ = startVanillaInDir(t, jar, port,
					map[string]string{"level-name": "world", "gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
					map[string]string{"ops.json": opsJSONFor(ops...)}, dir)
			} else {
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					s.WorldDir = worldDir
					s.GameMode = server.GameModeSurvival
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.OpsRequired = true
					for _, name := range ops {
						s.SetOpLevel(name, 4)
					}
				})
			}

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			other := compactSaveOpen(t, ctx, addr, 776, watcherName)
			defer other.Close()
			watcher := airborneFrameObserver{t: t, ctx: ctx, client: other}
			watcher.command("forceload add 0 0", "commands.forceload.added.single")
			watcher.command("fill 0 161 0 8 161 8 minecraft:stone", "commands.fill.success")
			watcher.command("tp @s 2.5 162 6.5 0 0", "commands.teleport.success.location.single")
			watcher.command("tick freeze", "commands.tick.status.frozen")
			// Leave more room for owner query round trips inside each
			// logical player frame. All assertions still use play_time.
			watcher.command("tick rate 5", "commands.tick.rate.success")
			watcher.command("save-off", "commands.save.disabled")
			age := watcher.gameTime()
			requireFloor := func(watcher *airborneFrameObserver) {
				for _, x := range []int{2, 3} {
					condition := fmt.Sprintf("execute if loaded %[1]d 161 2 if block %[1]d 161 2 minecraft:stone"+
						" if block %[1]d 162 2 minecraft:air if block %[1]d 163 2 minecraft:air if block %[1]d 164 2 minecraft:air", x)
					watcher.command(condition, "commands.execute.conditional.pass")
				}
				watcher.t.Log("verified loaded stone at y=161 and clear shallow-gap columns through y=164")
			}
			requireFloor(&watcher)
			watcher.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			watcher.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective, "commands.scoreboard.objectives.display.set")

			for _, tc := range cases {
				t.Run(tc.label, func(t *testing.T) {
					caseWatcher := airborneFrameObserver{t: t, ctx: ctx, client: other}
					var missing []int32
					for i, seed := range tc.seeds {
						t.Logf("cold attempt %d with fresh actor %s", i+1, seed.name)
						missing = checkShallowColdAttempt(t, ctx, addr, other, seed, tc.contacts, tc.observerAbsolutes)
						if got := caseWatcher.gameTime(); got != age {
							t.Fatalf("world time changed during cold admission %d -> %d", age, got)
						}
						requireFloor(&caseWatcher)
						if t.Failed() || len(missing) == 0 {
							return
						}
						t.Logf("owner query round trips missed score samples %v", missing)
					}
					t.Fatalf("owner did not provide all required play_time samples in %d attempts, last missing %v", len(tc.seeds), missing)
				})
			}
		})
	}
}

type shallowColdCase struct {
	label, name       string
	pos               [3]float64
	contacts          []int32
	observerAbsolutes []int32
	seeds             [shallowColdAttempts]shallowColdSeed
}

type shallowColdSeed struct {
	label, name, path string
	uuid              [16]byte
	pos               [3]float64
	digest            [sha256.Size]byte
}

func (seed *shallowColdSeed) write(t *testing.T, worldDir string) {
	t.Helper()
	seed.uuid = server.OfflineUUID(seed.name)
	root := map[string]any{
		"DataVersion":    int32(world.DataVersion26_2),
		"Dimension":      "minecraft:overworld",
		"UUID":           coldMotionUUIDNBT(seed.uuid),
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{seed.pos[0], seed.pos[1], seed.pos[2]}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
		"OnGround":       int8(0),
		"FallFlying":     int8(0),
		"Health":         float32(20),
		"playerGameType": int32(server.GameModeSurvival),
		// Both seeds use the same native airborne save's upward velocity.
		"Motion": nbt.List{Elem: nbt.TagDouble, Items: []any{0., math.Float64frombits(0x3fd5532610ebedf5), 0.}},
	}
	var raw bytes.Buffer
	gz := gzip.NewWriter(&raw)
	if err := nbt.WriteNamed(gz, "", root); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	playerDir := filepath.Join(worldDir, "players", "data")
	if err := os.MkdirAll(playerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	seed.path = filepath.Join(playerDir, server.DashUUID(seed.uuid)+".dat")
	seed.digest = sha256.Sum256(raw.Bytes())
	if err := os.WriteFile(seed.path, raw.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s source SHA-256 %x UUID=%v Pos=%v OnGround=%d Motion=%v", seed.label, seed.digest, root["UUID"], seed.pos, root["OnGround"], root["Motion"])
}

type shallowColdOwnerSample struct {
	frame       int32
	pos, motion [3]float64
	ground      bool
}

func waitShallowColdOwner(t *testing.T, ctx context.Context, actor *conformance.PlayClient, clock *coldMotionClock, match func(conformance.Packet) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		if p.ID == server.IDPlaySyncPos {
			t.Logf("additional owner Sync Position after play_time=%d raw=%x", clock.frame, p.Data)
		}
		return match(p)
	})
	if err != nil {
		t.Fatalf("owner packet wait at play_time=%d: %v", clock.frame, err)
	}
}

func observeShallowColdOwner(t *testing.T, ctx context.Context, actor *conformance.PlayClient, seed shallowColdSeed, clock *coldMotionClock, tx int32) shallowColdOwnerSample {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(actor.EntityID)
	if err := actor.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	var sample shallowColdOwnerSample
	waitShallowColdOwner(t, ctx, actor, clock, func(p conformance.Packet) bool {
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		id, a := protocol.ReadVarInt(r)
		value, b := nbt.ReadUnnamed(r)
		tag, ok := value.(map[string]any)
		if a != nil || b != nil || id != tx || !ok || r.Len() != 0 {
			t.Fatalf("invalid owner Tag Query tx=%d want=%d type=%T remaining=%d errors=%v/%v", id, tx, value, r.Len(), a, b)
		}
		if !reflect.DeepEqual(tag["UUID"], coldMotionUUIDNBT(seed.uuid)) || tag["playerGameType"] != int32(server.GameModeSurvival) {
			t.Fatalf("unexpected owner UUID=%v mode=%v", tag["UUID"], tag["playerGameType"])
		}
		ground, ok := tag["OnGround"].(int8)
		if !ok || (ground != 0 && ground != 1) {
			t.Fatalf("invalid owner OnGround=%v", tag["OnGround"])
		}
		pos, ok := tag["Pos"].(nbt.List)
		if !ok || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 {
			t.Fatalf("invalid owner Pos=%v", tag["Pos"])
		}
		for i, coordinate := range pos.Items {
			v, ok := coordinate.(float64)
			if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("invalid owner Pos component %v", coordinate)
			}
			sample.pos[i] = v
		}
		sample.motion = playerJumpNBTMotion(t, tag)
		sample.frame, sample.ground = clock.frame, ground != 0
		t.Logf("owner Tag Query tx=%d play_time=%d Pos=%v OnGround=%d Motion=%v bits=%016x",
			tx, sample.frame, sample.pos, ground, sample.motion, playerSaveMotionBits(sample.motion))
		return true
	})
	return sample
}

func checkShallowColdAttempt(t *testing.T, ctx context.Context, addr string, watcher *conformance.PlayClient, seed shallowColdSeed, contacts, observerAbsolutes []int32) []int32 {
	t.Helper()
	raw, err := os.ReadFile(seed.path)
	if err != nil || sha256.Sum256(raw) != seed.digest {
		t.Fatalf("source changed before cold join: SHA-256 %x, expected %x, error=%v", sha256.Sum256(raw), seed.digest, err)
	}
	actor := compactSaveOpen(t, ctx, addr, 776, seed.name)
	defer actor.Close()
	clock := coldMotionClock{holder: seed.name}
	syncs := 0
	for _, p := range actor.InitialPackets() {
		clock.score(t, p)
		if p.ID == server.IDPlaySyncPos {
			checkColdMotionSync(t, p.Data, seed.pos, clock)
			syncs++
		}
	}
	if syncs != 1 {
		t.Fatalf("cold Join had %d Sync Position packets, want one", syncs)
	}

	// The actor only sends the standard admission acknowledgements and
	// Tag Queries. The scores identify the frame of each typed sample.
	var sampled [shallowColdFrames + 1]bool
	for tx := int32(1); ; tx++ {
		sample := observeShallowColdOwner(t, ctx, actor, seed, &clock, tx)
		if sample.frame <= shallowColdFrames {
			sampled[sample.frame] = true
			if sample.pos != seed.pos {
				t.Errorf("owner score %d Pos=%v, want unchanged %v", sample.frame, sample.pos, seed.pos)
			}
			if sample.frame > 0 {
				motion := shallowColdMotionAt(sample.frame, contacts)
				grounded := slices.Contains(contacts, sample.frame)
				if sample.ground != grounded || !supportedMotionEqual(sample.motion, motion) {
					t.Errorf("owner score %d OnGround=%t Motion=%v, want OnGround=%t Motion=%v",
						sample.frame, sample.ground, sample.motion, grounded, motion)
				}
			}
		}
		if sample.frame >= shallowColdFrames {
			break
		}
		waitShallowColdOwner(t, ctx, actor, &clock, func(conformance.Packet) bool {
			return clock.frame > sample.frame
		})
	}
	checkShallowColdObserver(t, ctx, watcher, actor.EntityID, seed, contacts, observerAbsolutes)

	var missing []int32
	for _, contact := range contacts {
		for frame := contact - 1; frame <= contact+1; frame++ {
			if !sampled[frame] {
				missing = append(missing, frame)
			}
		}
	}
	if !sampled[shallowColdFrames] {
		missing = append(missing, shallowColdFrames)
	}
	return missing
}

func shallowColdMotionAt(frame int32, contacts []int32) [3]float64 {
	var motion [3]float64
	for n := int32(1); n <= frame; n++ {
		if slices.Contains(contacts, n) {
			motion[1] = 0
		}
		motion[1] = (motion[1] - .08) * float64(float32(.98))
	}
	return motion
}

func checkShallowColdObserver(t *testing.T, ctx context.Context, watcher *conformance.PlayClient, id int32, seed shallowColdSeed, contacts, absolutes []int32) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	clock := coldMotionClock{holder: seed.name}
	ids := server.LatestVersion().IDs
	var events []stationaryPlayerBodyFrame
	_, err := watcher.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		switch p.ID {
		case ids.PlaySpawnEntity, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayEntityTeleportCB, ids.PlaySetEntityMotion, ids.PlayRotateHead:
			eid, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatalf("invalid observer entity id in %#x/%x: %v", p.ID, p.Data, err)
			}
			if eid == id {
				events = append(events, stationaryPlayerBodyFrame{packet: p.ID, previous: clock.frame, raw: p.Data})
				t.Logf("observer scores (%d,%d) actor packet %#x/%x", clock.frame, clock.frame+1, p.ID, p.Data)
			}
		}
		return clock.frame >= shallowColdFrames
	})
	if err != nil {
		t.Fatalf("waiting for observer play_time=%d (got %d): %v", shallowColdFrames, clock.frame, err)
	}
	if len(events) != 2+len(absolutes) {
		t.Fatalf("observer saw %d actor packets through score %d, want %d", len(events), clock.frame, 2+len(absolutes))
	}

	pair := events[0]
	if pair.packet != ids.PlaySpawnEntity || pair.previous != 0 {
		t.Fatalf("observer opening packet %#x/%x after score %d, want Add Entity before score 1", pair.packet, pair.raw, pair.previous)
	}
	r := protocol.NewPacketReader(pair.raw)
	_, _ = r.VarInt() // Already matched this packet to the actor's id.
	uuid, a := r.UUID()
	kind, b := r.VarInt()
	pos := coldMotionWireVec(t, r)
	start := len(pair.raw) - r.Remaining()
	x, y, z, c := r.ReadLpVec3()
	packed := pair.raw[start : len(pair.raw)-r.Remaining()]
	if a != nil || b != nil || c != nil || uuid != seed.uuid || kind != server.EntityTypePlayer ||
		pos != seed.pos || x != 0 || y != 0 || z != 0 || !bytes.Equal(packed, []byte{0}) {
		t.Fatalf("observer Add Entity %#x/%x UUID=%x type=%d Pos=%v Motion=(%g,%g,%g) packed=%x, want UUID=%x player at %v with canonical zero motion",
			pair.packet, pair.raw, uuid, kind, pos, x, y, z, packed, seed.uuid, seed.pos)
	}

	var delta protocol.Buffer
	delta.VarInt(id)
	delta.Short(0)
	delta.Short(0)
	delta.Short(0)
	delta.Bool(false)
	opening := events[1]
	if opening.packet != ids.PlayMoveEntityPos || opening.previous != 0 || !bytes.Equal(opening.raw, delta.Bytes()) {
		t.Errorf("observer opening update %#x/%x after score %d, want %#x/%x before score 1",
			opening.packet, opening.raw, opening.previous, ids.PlayMoveEntityPos, delta.Bytes())
	}
	for i, frame := range absolutes {
		event := events[i+2]
		if event.packet != ids.PlayEntityTeleportCB || event.previous != frame {
			t.Fatalf("observer update %#x/%x after score %d, want Entity Position Sync between scores %d and %d",
				event.packet, event.raw, event.previous, frame, frame+1)
		}
		t.Logf("observer scores (%d,%d) %s", event.previous, event.frame(), movingTrackerBody(t, event))
		checkSupportedAbsolute(t, id, event, seed.pos, shallowColdMotionAt(frame, contacts), slices.Contains(contacts, frame))
	}
}
