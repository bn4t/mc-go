//go:build blackbox

package blackbox

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

const supportedColdMotionY = -0.0784000015258789

// TestPlayerColdSupportedMotionParity covers ordinary cold Survival login
// at a supported position with either value of the saved ground flag.
func TestPlayerColdSupportedMotionParity(t *testing.T) {
	const watcherName = "ColdFloorWatch"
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
			seeds := []supportedColdSeed{
				{label: "saved-grounded", name: "ColdFloorTrue", pos: [3]float64{2.5, 162, 2.5}, ground: 1},
				{label: "saved-airborne", name: "ColdFloorFalse", pos: [3]float64{3.5, 162, 2.5}, ground: 0},
			}
			ops := []string{watcherName}
			for i := range seeds {
				seeds[i].write(t, worldDir)
				ops = append(ops, seeds[i].name)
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
			watcher.command("save-off", "commands.save.disabled")
			age := watcher.gameTime()
			requireSupport := func(watcher *airborneFrameObserver) {
				watcher.command("execute if loaded 2 161 2 if block 2 161 2 minecraft:stone if block 2 162 2 minecraft:air if block 2 163 2 minecraft:air"+
					" if loaded 3 161 2 if block 3 161 2 minecraft:stone if block 3 162 2 minecraft:air if block 3 163 2 minecraft:air", "commands.execute.conditional.pass")
				watcher.t.Log("verified loaded stone support at y=161 and air at both actor poses")
			}
			requireSupport(&watcher)
			watcher.command("scoreboard objectives add "+coldMotionObjective+" minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
			watcher.command("scoreboard objectives setdisplay sidebar "+coldMotionObjective, "commands.scoreboard.objectives.display.set")

			for _, seed := range seeds {
				t.Run(seed.label, func(t *testing.T) {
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

					// OpenPlay sends transport acknowledgements and Player Loaded.
					// The actor sends no position, rotation or input packets.
					checkSupportedColdOwner(t, ctx, actor, seed, &clock, 1)
					sampledFirstFrame := clock.frame == 1
					for i, advance := range []int32{1, 1, 1, 3} {
						waitColdMotionFrame(t, ctx, actor, &clock, clock.frame+advance)
						checkSupportedColdOwner(t, ctx, actor, seed, &clock, int32(i)+2)
						sampledFirstFrame = sampledFirstFrame || clock.frame == 1
					}
					// The observer's ordered pairing and absolute packets
					// pin the tracked pose through the opening frames.
					checkSupportedColdPair(t, ctx, other, actor.EntityID, seed)
					if !sampledFirstFrame {
						t.Log("owner round trips crossed frame 1; observer captured the opening ground bit and settlement bracket")
					}
					caseWatcher := airborneFrameObserver{t: t, ctx: ctx, client: other}
					if got := caseWatcher.gameTime(); got != age {
						t.Fatalf("world time changed during cold admission %d -> %d", age, got)
					}
					requireSupport(&caseWatcher)
				})
			}
		})
	}
}

type supportedColdSeed struct {
	label, name, path string
	uuid              [16]byte
	pos               [3]float64
	ground            int8
	digest            [sha256.Size]byte
}

func (seed *supportedColdSeed) write(t *testing.T, worldDir string) {
	t.Helper()
	seed.uuid = server.OfflineUUID(seed.name)
	root := map[string]any{
		"DataVersion":    int32(world.DataVersion26_2),
		"Dimension":      "minecraft:overworld",
		"UUID":           coldMotionUUIDNBT(seed.uuid),
		"Pos":            nbt.List{Elem: nbt.TagDouble, Items: []any{seed.pos[0], seed.pos[1], seed.pos[2]}},
		"Rotation":       nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}},
		"OnGround":       seed.ground,
		"FallFlying":     int8(0),
		"Health":         float32(20),
		"playerGameType": int32(server.GameModeSurvival),
		// Both seeds have the standing value in the earlier native flush.
		"Motion": nbt.List{Elem: nbt.TagDouble, Items: []any{0., float64(supportedColdMotionY), 0.}},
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
	t.Logf("%s source SHA-256 %x UUID=%v Pos=%v OnGround=%d Motion=%v", seed.label, seed.digest, root["UUID"], seed.pos, seed.ground, root["Motion"])
}

func checkSupportedColdOwner(t *testing.T, ctx context.Context, actor *conformance.PlayClient, seed supportedColdSeed, clock *coldMotionClock, tx int32) {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(actor.EntityID)
	if err := actor.SendPacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_, err := actor.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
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
		checkJumpProbePose(t, "supported cold owner", tag, seed.pos)
		ground := tag["OnGround"].(int8)
		motion := playerJumpNBTMotion(t, tag)
		t.Logf("owner Tag Query tx=%d play_time=%d Pos=%v OnGround=%d Motion=%v bits=%016x",
			tx, clock.frame, seed.pos, ground, motion, playerSaveMotionBits(motion))
		if clock.frame > 0 {
			wantGround := seed.ground
			if clock.frame >= 2 {
				wantGround = 1
			}
			if ground != wantGround {
				t.Errorf("owner play_time %d OnGround=%d, want %d from saved OnGround=%d", clock.frame, ground, wantGround, seed.ground)
			}
			checkSupportedMotion(t, "supported cold owner", motion, [3]float64{0, supportedColdMotionY, 0})
		}
		return true
	})
	if err != nil {
		t.Fatalf("waiting for cold owner Tag Query %d: %v", tx, err)
	}
}

func checkSupportedColdPair(t *testing.T, ctx context.Context, other *conformance.PlayClient, id int32, seed supportedColdSeed) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	clock := coldMotionClock{holder: seed.name}
	ids := server.LatestVersion().IDs
	var events []stationaryPlayerBodyFrame
	_, err := other.WaitPacket(ctx, func(p conformance.Packet) bool {
		clock.score(t, p)
		switch p.ID {
		case ids.PlaySpawnEntity, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot, ids.PlayMoveEntityRot, ids.PlayEntityTeleportCB, ids.PlaySetEntityMotion:
			eid, err := protocol.NewPacketReader(p.Data).VarInt()
			if err != nil {
				t.Fatalf("invalid observer entity id in %#x/%x: %v", p.ID, p.Data, err)
			}
			if eid == id {
				events = append(events, stationaryPlayerBodyFrame{packet: p.ID, previous: clock.frame, raw: p.Data})
				t.Logf("observer actor packet %#x/%x after play_time=%d", p.ID, p.Data, clock.frame)
			}
		}
		return clock.frame >= 6
	})
	if err != nil {
		t.Fatalf("waiting for observer play_time 6, last frame=%d: %v", clock.frame, err)
	}
	wantCount := 2
	if seed.ground == 0 {
		wantCount++
	}
	if len(events) != wantCount {
		t.Errorf("observer saw %d actor packets through play_time 6, want %d", len(events), wantCount)
	}
	if len(events) < 2 {
		return
	}

	pair := events[0]
	if pair.packet != ids.PlaySpawnEntity || pair.previous != 0 {
		t.Fatalf("first observer actor packet %#x/%x after play_time=%d, want Add Entity before play_time 1", pair.packet, pair.raw, pair.previous)
	}
	r := protocol.NewPacketReader(pair.raw)
	_, _ = r.VarInt() // Validated when the observer bound this event to id.
	uuid, a := r.UUID()
	kind, b := r.VarInt()
	pos := coldMotionWireVec(t, r)
	start := len(pair.raw) - r.Remaining()
	x, y, z, c := r.ReadLpVec3()
	packed := pair.raw[start : len(pair.raw)-r.Remaining()]
	if a != nil || b != nil || c != nil || uuid != seed.uuid || kind != server.EntityTypePlayer ||
		pos != seed.pos || x != 0 || y != 0 || z != 0 || !bytes.Equal(packed, []byte{0}) {
		t.Fatalf("observer pair %#x/%x UUID=%x type=%d Pos=%v Motion=(%g,%g,%g) packed=%x, want UUID=%x player at %v with canonical zero motion",
			pair.packet, pair.raw, uuid, kind, pos, x, y, z, packed, seed.uuid, seed.pos)
	}
	t.Logf("observer Add Entity Pos=%v Motion=(%g,%g,%g) packed=%x", pos, x, y, z, packed)

	var delta protocol.Buffer
	delta.VarInt(id)
	delta.Short(0)
	delta.Short(0)
	delta.Short(0)
	delta.Bool(seed.ground == 1)
	opening := events[1]
	if opening.packet != ids.PlayMoveEntityPos || opening.previous != 0 || !bytes.Equal(opening.raw, delta.Bytes()) {
		t.Errorf("observer opening update %#x/%x after play_time %d, want %#x/%x before play_time 1",
			opening.packet, opening.raw, opening.previous, ids.PlayMoveEntityPos, delta.Bytes())
	}
	if seed.ground == 0 && len(events) >= 3 {
		absolute := events[2]
		if absolute.packet != ids.PlayEntityTeleportCB || absolute.previous != 2 {
			t.Fatalf("observer settlement %#x/%x after play_time %d, want Entity Position Sync between scores 2 and 3",
				absolute.packet, absolute.raw, absolute.previous)
		}
		t.Logf("observer settlement between scores 2 and 3: %s", movingTrackerBody(t, absolute))
		checkSupportedAbsolute(t, id, absolute, seed.pos, [3]float64{0, supportedColdMotionY, 0}, true)
	}
}
