//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestSupportedPlayerJumpVelocityParity compares initial takeoff from the
// same support in Creative and Survival, with sprinting and Jump Boost.
func TestSupportedPlayerJumpVelocityParity(t *testing.T) {
	const observerName, jumps = "JumpObserver", "PJumps"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "gamemode": "creative", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(observerName, stationaryPlayer)},
		func(s *server.Server) {
			s.ViewDistance, s.GameMode, s.OpsRequired = 2, server.GameModeCreative, true
			s.SetOpLevel(observerName, 4)
			s.SetOpLevel(stationaryPlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			oc, opr, opw, _ := joinPlayEid(t, endpoint.addr, observerName)
			defer oc.Close()
			awaitPlayReadyBlackbox(t, endpoint.addr, oc, opr, opw)
			observer := newFtCadenceSink(opr, opw)
			sequence := 0
			command := func(text string) []string {
				sequence++
				marker := fmt.Sprintf("JUMP_BOUNDARY_%d", sequence)
				sendCommand(t, opw, text)
				sendCommand(t, opw, "say "+marker)
				return ftWaitSay(t, observer, marker)
			}
			command("tp @s 0.5 162 -4.5 0 0")
			command("fill -3 161 -2 4 161 2 minecraft:stone")
			command("scoreboard objectives add " + stationaryTime + " minecraft.custom:minecraft.play_time")
			command("scoreboard objectives setdisplay sidebar " + stationaryTime)
			command("scoreboard objectives add " + jumps + " minecraft.custom:minecraft.jump")

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, stationaryPlayer)
			defer actor.Close()
			id := actor.EntityID
			owner := airborneFrameObserver{t: t, ctx: ctx, client: actor, tracked: stationaryPlayerFrames{id: id}}
			for _, p := range actor.InitialPackets() {
				if p.ID == server.IDPlayUpdateScore {
					owner.tracked.read(t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})
				}
			}
			ids := server.LatestVersion().IDs
			capture := stationaryPlayerFrames{id: id}
			motionPrefix := fmt.Sprintf("%#x:", ids.PlaySetEntityMotion)
			metadataPrefix := fmt.Sprintf("%#x:", ids.PlayEntityMetadata)
			var sprintReceipts int
			var sprinting bool
			read := func(lines []string) {
				for _, line := range lines {
					capture.read(t, []string{line})
					if body, ok := strings.CutPrefix(line, metadataPrefix); ok {
						r := protocol.NewPacketReader([]byte(body))
						eid, eidErr := r.VarInt()
						index, indexErr := r.Byte()
						kind, kindErr := r.VarInt()
						if eidErr == nil && indexErr == nil && kindErr == nil && eid == id && index == 0 && kind == 0 {
							flags, err := r.Byte()
							if err != nil {
								t.Fatal(err)
							}
							sprinting = flags&8 != 0
							sprintReceipts++
							t.Logf("observer sprint=%t flags=%#x raw=%#x/%x", sprinting, flags, ids.PlayEntityMetadata, body)
						}
					}
					if body, ok := strings.CutPrefix(line, motionPrefix); ok {
						raw := []byte(body)
						eid, err := protocol.NewPacketReader(raw).VarInt()
						if err != nil {
							t.Fatalf("invalid Set Entity Motion entity ID in %x: %v", raw, err)
						}
						if eid == id {
							capture.body = append(capture.body, stationaryPlayerBodyFrame{packet: ids.PlaySetEntityMotion, previous: capture.frame, raw: raw})
						}
					}
				}
			}
			waitFrames := func(frames int32) {
				t.Helper()
				want := capture.frame + frames
				deadline := time.Now().Add(10 * time.Second)
				for capture.frame < want {
					if time.Now().After(deadline) {
						t.Fatalf("watched play_time %d, want at least %d; %s", capture.frame, want, observer.health())
					}
					read(observer.take())
					if capture.frame < want {
						time.Sleep(5 * time.Millisecond)
					}
				}
			}
			setSprint := func(want bool) {
				read(observer.take())
				if sprinting == want {
					return
				}
				priorReceipts := sprintReceipts
				action := int32(2)
				if want {
					action = 1
				}
				var input protocol.Buffer
				input.VarInt(id)
				input.VarInt(action)
				input.VarInt(0)
				mixedSend(t, actor, server.IDPlayPlayerCommandSB, input.Bytes())
				deadline := time.Now().Add(10 * time.Second)
				for sprintReceipts == priorReceipts || sprinting != want {
					if time.Now().After(deadline) {
						t.Fatalf("missing sprint flag %t; %s", want, observer.health())
					}
					read(observer.take())
					if sprintReceipts == priorReceipts || sprinting != want {
						time.Sleep(5 * time.Millisecond)
					}
				}
			}
			jumpScore := func() string {
				lines := command("scoreboard players get " + stationaryPlayer + " " + jumps)
				read(lines)
				for _, line := range lines {
					key, args, ok := componentArgs(line)
					if ok && key == "commands.scoreboard.players.get.success" && len(args) == 3 {
						return jumpProbeValue(args[1])
					}
					if ok && key == "commands.scoreboard.players.get.null" {
						return "absent"
					}
				}
				t.Fatal("missing typed jump-score result")
				return ""
			}
			tx := int32(0)
			queryPose := func() (map[string]any, int32) {
				t.Helper()
				tx++
				tag := queryJumpOwner(t, &owner, tx)
				return tag, owner.tracked.frame
			}
			move := func(pos [3]float64, ground bool) []byte {
				var body protocol.Buffer
				for _, coordinate := range pos {
					body.Double(coordinate)
				}
				body.Bool(ground)
				mixedSend(t, actor, server.IDPlayMovePosSB, body.Bytes())
				return body.Bytes()
			}
			const defaultStrength = 0.41999998688697815
			const boostedStrength = 0.62000000476837158
			wantBeforeScore := "absent"
			var wantBeforeExhaustion float32
			currentMode := int32(server.GameModeCreative)
			currentStrength := float64(defaultStrength)
			for _, sample := range []struct {
				name                    string
				x, rise, strength       float64
				survival, sprint, boost bool
				motion                  [3]float64
				motionHex, score        string
				exhaustion              float32
			}{
				{name: "Creative no-rise", x: -.5, strength: defaultStrength, score: "absent"},
				{
					name: "Creative ordinary", x: .5, rise: .42, strength: defaultStrength,
					motion: [3]float64{0, defaultStrength, 0}, motionHex: "f9ff7fff6b81", score: "1",
				},
				{
					name: "Creative changed strength", x: 1.5, rise: .42, strength: .75,
					motion: [3]float64{0, .75, 0}, motionHex: "f9ff7fffbff9", score: "2",
				},
				{name: "Survival no-rise", x: -.5, strength: defaultStrength, survival: true, score: "2"},
				{
					name: "Survival ordinary", x: .5, rise: .42, strength: defaultStrength, survival: true,
					motion: [3]float64{0, defaultStrength, 0}, motionHex: "f9ff7fff6b81", score: "3", exhaustion: .05,
				},
				{
					name: "Survival sprint", x: 1.5, rise: .42, strength: defaultStrength, survival: true, sprint: true,
					motion: [3]float64{0, defaultStrength, .2}, motionHex: "f9ff99996b81", score: "4", exhaustion: .25,
				},
				{
					name: "Survival Jump Boost II", x: 2.5, rise: .42, strength: defaultStrength, survival: true, boost: true,
					motion: [3]float64{0, boostedStrength, 0}, motionHex: "f9ff7fff9eb1", score: "5", exhaustion: .30000001192092896,
				},
			} {
				if sample.survival && currentMode != server.GameModeSurvival {
					read(command("gamemode survival " + stationaryPlayer))
					currentMode = server.GameModeSurvival
				}
				start := [3]float64{sample.x, 162, .5}
				read(observer.take())
				firstSetupBody := len(capture.body)
				read(command(fmt.Sprintf("tp %s %g 162 0.5 0 0", stationaryPlayer, sample.x)))
				owner.wait("owner setup teleport", func(p conformance.Packet) bool {
					if p.ID != server.IDPlaySyncPos {
						return false
					}
					t.Logf("owner position correction during %s setup raw=%x", sample.name, p.Data)
					x, y, z, ok := parseSyncPos(p.Data)
					return ok && [3]float64{x, y, z} == start
				})
				support := command(fmt.Sprintf("execute if block %g 161 0 minecraft:stone run say JUMP_STONE_SUPPORT", sample.x-.5))
				read(support)
				if !structureSaidBB(support, "JUMP_STONE_SUPPORT") {
					t.Fatalf("%s has no stone support below %v", sample.name, start)
				}
				attribute := "attribute " + stationaryPlayer + " minecraft:jump_strength"
				if sample.strength != currentStrength {
					read(command(fmt.Sprintf("%s base set %g", attribute, sample.strength)))
					currentStrength = sample.strength
				}
				lines := command(attribute + " get")
				read(lines)
				strength := 0.0
				for _, line := range lines {
					if key, args, ok := componentArgs(line); ok && key == "commands.attribute.value.get.success" && len(args) == 3 {
						var err error
						strength, err = strconv.ParseFloat(jumpProbeValue(args[2]), 64)
						if err != nil {
							t.Fatalf("invalid jump_strength result %#v: %v", args, err)
						}
					}
				}
				if strength != sample.strength {
					t.Fatalf("%s effective jump_strength %.17g, want %.17g", sample.name, strength, sample.strength)
				}

				move(start, true)
				waitFrames(6)
				if observer.spawnTime(id).IsZero() {
					t.Fatalf("observer never paired player entity %d", id)
				}
				if sample.survival && sample.rise == 0 {
					setSprint(true)
				}
				setSprint(sample.sprint)
				if sample.boost {
					read(command("effect give " + stationaryPlayer + " minecraft:jump_boost infinite 1 true"))
				}
				beforeScore := jumpScore()
				before, ownerBeforeFrame := queryPose()
				checkJumpProbePose(t, sample.name+" grounded start", before, start)
				if before["OnGround"] != int8(1) {
					t.Fatalf("%s owner was not grounded at %v: %v", sample.name, start, before["OnGround"])
				}
				checkPlayerJumpBoost(t, sample.name, before, sample.boost)
				if before["playerGameType"] != currentMode {
					t.Fatalf("%s owner game mode %v, want %d", sample.name, before["playerGameType"], currentMode)
				}
				read(observer.take())
				if sprinting != sample.sprint {
					t.Fatalf("%s sprint flag=%t, want %t", sample.name, sprinting, sample.sprint)
				}
				requireJumpObserverBase(t, capture.body, firstSetupBody, start)
				firstBody, beforeFrame := len(capture.body), capture.frame
				end := start
				end[1] += sample.rise
				var input []byte
				var after map[string]any
				var ownerAfterFrame int32
				var noRiseGround int8
				for attempt := 1; ; attempt++ {
					input = move(end, false)
					after, ownerAfterFrame = queryPose()
					checkJumpProbePose(t, sample.name+" applied input", after, end)
					if sample.rise != 0 {
						break
					}
					ground, ok := after["OnGround"].(int8)
					if !ok || (ground != 0 && ground != 1) {
						t.Fatalf("%s owner OnGround=%T %v, want TAG_Byte 0 or 1", sample.name, after["OnGround"], after["OnGround"])
					}
					noRiseGround = ground
					if actual := playerJumpNBTMotion(t, after); actual[0] != 0 || actual[1] > 0 || actual[2] != 0 {
						t.Fatalf("%s unexpected owner motion %v", sample.name, actual)
					}
					if noRiseGround == 0 || ownerAfterFrame == ownerBeforeFrame || attempt == 3 {
						break
					}
					// This no-rise owner receipt can follow the supported
					// frame. Reuse its unchanged grounded pose to sample
					// another claim without losing the first wire events.
					ownerBeforeFrame = ownerAfterFrame
				}
				read(observer.take())
				receiptFrame := capture.frame
				waitFrames(8)
				owner.wait("score closing the owner receipt bracket", func(p conformance.Packet) bool {
					if p.ID == server.IDPlaySyncPos {
						t.Logf("owner position correction after transaction %d raw=%x", tx, p.Data)
					}
					return owner.tracked.frame == ownerAfterFrame+1
				})
				afterScore := jumpScore()
				if len(capture.body) > firstBody && capture.body[len(capture.body)-1].frame() > capture.frame {
					waitFrames(1)
				}
				t.Logf("%s input=%#x/%x jump_strength=%.17g owner Before Pos=%v OnGround=%v Motion=%v After Pos=%v OnGround=%v Motion=%v; jump score %s -> %s; owner receipt bracket (%d,%d), observer requested after %d and read through %d at receipt, capture through %d",
					sample.name, server.IDPlayMovePosSB, input, strength, before["Pos"], before["OnGround"], before["Motion"], after["Pos"], after["OnGround"], after["Motion"],
					beforeScore, afterScore, ownerAfterFrame, ownerAfterFrame+1, beforeFrame, receiptFrame, capture.frame)
				if beforeScore != wantBeforeScore || afterScore != sample.score {
					t.Fatalf("%s jump score %s -> %s, want %s -> %s", sample.name, beforeScore, afterScore, wantBeforeScore, sample.score)
				}
				wantBeforeScore = sample.score
				beforeExhaustion, afterExhaustion := before["foodExhaustionLevel"], after["foodExhaustionLevel"]
				if beforeExhaustion != wantBeforeExhaustion || afterExhaustion != sample.exhaustion {
					t.Fatalf("%s owner exhaustion %T %v -> %T %v, want %g -> %g", sample.name, beforeExhaustion, beforeExhaustion, afterExhaustion, afterExhaustion, wantBeforeExhaustion, sample.exhaustion)
				}
				wantBeforeExhaustion = sample.exhaustion
				if initial := playerJumpNBTMotion(t, before); initial[1] > 0 {
					t.Fatalf("%s grounded owner retained positive velocity %v", sample.name, initial)
				}
				observed := checkPlayerJumpObserver(t, sample.name, capture.body[firstBody:], end, sample.motion, sample.motionHex)
				if sample.rise == 0 {
					if noRiseGround == 1 &&
						(ownerAfterFrame <= ownerBeforeFrame || observed.releaseFrame < 0 || ownerAfterFrame <= observed.releaseFrame) {
						t.Fatalf("%s grounded owner at frame %d without a preceding release and later player frame, input after %d, observer release after %d",
							sample.name, ownerAfterFrame, ownerBeforeFrame, observed.releaseFrame)
					}
				} else {
					if after["OnGround"] != int8(0) {
						t.Fatalf("%s owner OnGround=%v after takeoff", sample.name, after["OnGround"])
					}
					want := observed.motion
					// An owner query can precede the tracker flush and
					// still observe the initial impulse.
					for frame := observed.takeoffFrame; frame < ownerAfterFrame; frame++ {
						want[0] *= float64(float32(.91))
						want[1] = (want[1] - .08) * float64(float32(.98))
						want[2] *= float64(float32(.91))
					}
					if actual := playerJumpNBTMotion(t, after); actual != want {
						t.Fatalf("%s owner frame %d Motion=%v, want %v from observer takeoff after frame %d",
							sample.name, ownerAfterFrame, actual, want, observed.takeoffFrame)
					}
				}
			}
		})
	}
}

func queryJumpOwner(t *testing.T, owner *airborneFrameObserver, tx int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(tx)
	query.VarInt(owner.tracked.id)
	mixedSend(t, owner.client, server.IDPlayEntityTagQuerySB, query.Bytes())
	var tag map[string]any
	owner.wait(fmt.Sprintf("owner Tag Query %d", tx), func(p conformance.Packet) bool {
		if p.ID == server.IDPlaySyncPos {
			t.Logf("owner position correction around transaction %d raw=%x", tx, p.Data)
		}
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		got, txErr := protocol.ReadVarInt(r)
		value, err := nbt.ReadUnnamed(r)
		var ok bool
		tag, ok = value.(map[string]any)
		if txErr != nil || got != tx || err != nil || !ok || r.Len() != 0 {
			t.Fatalf("invalid owner Tag Query transaction=%d want=%d value=%T remaining=%d errors=%v/%v",
				got, tx, value, r.Len(), txErr, err)
		}
		return true
	})
	return tag
}

func checkPlayerJumpBoost(t *testing.T, label string, tag map[string]any, want bool) {
	t.Helper()
	effects, _ := tag["active_effects"].(nbt.List)
	for _, item := range effects.Items {
		effect, _ := item.(map[string]any)
		if effect["id"] == "minecraft:jump_boost" {
			if !want || jumpProbeValue(effect["amplifier"]) != "1" || effect["duration"] != int32(-1) {
				t.Fatalf("%s unexpected owner effect %#v", label, effect)
			}
			t.Logf("%s owner Jump Boost effect %#v", label, effect)
			return
		}
	}
	if want {
		t.Fatalf("%s missing infinite Jump Boost II in owner save", label)
	}
}

type playerJumpObserverSample struct {
	takeoffFrame, releaseFrame int32
	motion                     [3]float64
}

func checkPlayerJumpObserver(t *testing.T, label string, events []stationaryPlayerBodyFrame, end, wantMotion [3]float64, motionHex string) playerJumpObserverSample {
	t.Helper()
	ids := server.LatestVersion().IDs
	motionIndex, absoluteIndex := -1, -1
	result := playerJumpObserverSample{releaseFrame: -1}
	for i, event := range events {
		r := bytes.NewReader(event.raw)
		if _, err := protocol.ReadVarInt(r); err != nil {
			t.Fatal(err)
		}
		switch event.packet {
		case ids.PlaySetEntityMotion:
			payload := event.raw[len(event.raw)-r.Len():]
			motion := protocol.NewPacketReader(payload)
			x, y, z, err := motion.ReadLpVec3()
			if err != nil || motion.Remaining() != 0 {
				t.Fatalf("%s invalid Set Entity Motion %x: %v, remaining %d", label, event.raw, err, motion.Remaining())
			}
			t.Logf("  observer scores (%d,%d) separate velocity [%.17g %.17g %.17g] raw=%#x/%x", event.previous, event.frame(), x, y, z, event.packet, event.raw)
			if y > 0 {
				if motionIndex != -1 || fmt.Sprintf("%x", payload) != motionHex {
					t.Fatalf("%s unexpected observer velocity payload %x, want one %s", label, payload, motionHex)
				}
				motionIndex = i
			}
		case ids.PlayEntityTeleportCB:
			var sync struct {
				Position [3]float64
				Velocity [3]float64
				Rotation [2]float32
				Ground   bool
			}
			if err := binary.Read(r, binary.BigEndian, &sync); err != nil || r.Len() != 0 {
				t.Fatalf("%s invalid Entity Position Sync %x: %v, remaining %d", label, event.raw, err, r.Len())
			}
			t.Logf("  observer scores (%d,%d) absolute %+v raw=%#x/%x", event.previous, event.frame(), sync, event.packet, event.raw)
			if motionHex == "" && result.releaseFrame < 0 && sync.Position == end && !sync.Ground {
				result.releaseFrame = event.previous
			}
			if sync.Velocity[1] > 0 || (motionHex != "" && sync.Position == end) {
				if motionHex == "" || absoluteIndex != -1 || sync.Position != end || sync.Velocity != wantMotion || sync.Rotation != [2]float32{} || sync.Ground {
					t.Fatalf("%s unexpected moving absolute %+v, want one %v with velocity %v and no rotation or ground", label, sync, end, wantMotion)
				}
				absoluteIndex = i
				result.takeoffFrame = event.previous
				result.motion = sync.Velocity
			}
		default:
			t.Logf("  observer scores (%d,%d) %s raw=%#x/%x", event.previous, event.frame(), movingTrackerBody(t, event), event.packet, event.raw)
			if motionHex == "" && result.releaseFrame < 0 &&
				(event.packet == ids.PlayMoveEntityPos || event.packet == ids.PlayMoveEntityPosRot) &&
				ftZeroDelta(event.raw) && event.raw[len(event.raw)-1] == 0 {
				result.releaseFrame = event.previous
			}
		}
	}
	if motionHex != "" && (motionIndex < 0 || absoluteIndex <= motionIndex || events[motionIndex].previous != events[absoluteIndex].previous) {
		t.Fatalf("%s observer want positive motion followed by its absolute in one observed frame, got indexes %d and %d", label, motionIndex, absoluteIndex)
	}
	return result
}

// Read the observer's full position stream so a setup completed by a relative
// packet retains the precise base from the previous absolute or pairing.
func requireJumpObserverBase(t *testing.T, events []stationaryPlayerBodyFrame, firstSetupBody int, want [3]float64) {
	t.Helper()
	ids := server.LatestVersion().IDs
	var position [3]float64
	havePosition, grounded := false, false
	groundReceipt := -1
	for i, event := range events {
		if event.packet == ids.PlaySetEntityMotion {
			continue
		}
		r := protocol.NewPacketReader(event.raw)
		if _, err := r.VarInt(); err != nil {
			t.Fatalf("invalid observer entity ID in %x: %v", event.raw, err)
		}
		if event.packet == ids.PlaySpawnEntity || event.packet == ids.PlayEntityTeleportCB {
			if event.packet == ids.PlaySpawnEntity {
				_, uuidErr := r.UUID()
				_, kindErr := r.VarInt()
				if uuidErr != nil || kindErr != nil {
					t.Fatalf("invalid observer pairing header %x: %v %v", event.raw, uuidErr, kindErr)
				}
			}
			for axis := range position {
				var err error
				position[axis], err = r.Double()
				if err != nil {
					t.Fatalf("invalid observer position %x: %v", event.raw, err)
				}
			}
			havePosition = true
			if event.packet == ids.PlaySpawnEntity {
				groundReceipt = -1
				continue // Add Entity has a position and no ground flag.
			}
			if _, err := r.Read(3*8 + 2*4); err != nil {
				t.Fatalf("invalid observer absolute body %x: %v", event.raw, err)
			}
		}
		if event.packet == ids.PlayMoveEntityPos || event.packet == ids.PlayMoveEntityPosRot {
			if !havePosition {
				t.Fatalf("observer delta arrived before a position base: %x", event.raw)
			}
			for axis := range position {
				delta, err := r.Short()
				if err != nil {
					t.Fatalf("invalid observer delta %x: %v", event.raw, err)
				}
				if delta != 0 {
					scaled := position[axis] * 4096
					units := math.Floor(scaled)
					if scaled-units >= .5 {
						units++
					}
					position[axis] = (units + float64(delta)) / 4096
				}
			}
		}
		if event.packet == ids.PlayMoveEntityRot || event.packet == ids.PlayMoveEntityPosRot {
			if _, err := r.Read(2); err != nil {
				t.Fatalf("invalid observer rotation %x: %v", event.raw, err)
			}
		}
		var err error
		grounded, err = r.Bool()
		if err != nil || r.Remaining() != 0 {
			t.Fatalf("invalid observer ground flag %x: %v, remaining %d", event.raw, err, r.Remaining())
		}
		groundReceipt = i
	}
	if !havePosition || position != want || !grounded || groundReceipt < firstSetupBody {
		for _, event := range events[firstSetupBody:] {
			t.Logf("setup observer scores (%d,%d) raw=%#x/%x", event.previous, event.frame(), event.packet, event.raw)
		}
		t.Fatalf("observer base=%v present=%t grounded=%t, ground receipt=%d, setup start=%d; want fresh grounded base %v",
			position, havePosition, grounded, groundReceipt, firstSetupBody, want)
	}
	event := events[groundReceipt]
	t.Logf("grounded observer base %v at scores (%d,%d), receipt=%#x/%x", position, event.previous, event.frame(), event.packet, event.raw)
}

func jumpProbeValue(value any) string {
	if wrapped, ok := value.(map[string]any); ok {
		value = wrapped[""]
	}
	return fmt.Sprint(value)
}

func checkJumpProbePose(t *testing.T, label string, tag map[string]any, position [3]float64) {
	t.Helper()
	wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{position[0], position[1], position[2]}}
	wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{float32(0), float32(0)}}
	if !reflect.DeepEqual(tag["Pos"], wantPos) || !reflect.DeepEqual(tag["Rotation"], wantRot) {
		t.Fatalf("%s owner Pos=%v Rotation=%v, want %v %v", label, tag["Pos"], tag["Rotation"], wantPos, wantRot)
	}
	if ground, ok := tag["OnGround"].(int8); !ok || (ground != 0 && ground != 1) {
		t.Fatalf("%s invalid OnGround %v", label, tag["OnGround"])
	}
}

func playerJumpNBTMotion(t *testing.T, tag map[string]any) [3]float64 {
	t.Helper()
	motion, ok := tag["Motion"].(nbt.List)
	if !ok || motion.Elem != nbt.TagDouble || len(motion.Items) != 3 {
		t.Fatalf("invalid owner Motion %v", tag["Motion"])
	}
	var values [3]float64
	for i, v := range motion.Items {
		values[i], ok = v.(float64)
		if !ok || math.IsNaN(values[i]) || math.IsInf(values[i], 0) {
			t.Fatalf("invalid owner Motion component %v", v)
		}
	}
	return values
}
