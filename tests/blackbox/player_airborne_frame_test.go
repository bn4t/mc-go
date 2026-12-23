//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestPlayerAirborneFrameParity compares velocity advancement on admitted
// player frames and the first tracked positional move after takeoff.
func TestPlayerAirborneFrameParity(t *testing.T) {
	const observerName = "AirMotionWatch"
	targets := requireBlackboxFiles(t,
		map[string]string{"gamemode": "survival", "view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(observerName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeSurvival
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(observerName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			client := compactSaveOpen(t, ctx, endpoint.addr, 776, observerName)
			defer client.Close()
			observer := airborneFrameObserver{t: t, ctx: ctx, client: client}
			observer.command("fill -3 161 -6 4 161 2 minecraft:stone", "commands.fill.success")
			observer.command("tp @s 0.5 162 -4.5 0 0", "commands.teleport.success.location.single")
			observer.command("execute if block 0 161 0 minecraft:stone", "commands.execute.conditional.pass")
			observer.command("tick freeze", "commands.tick.status.frozen")
			age := observer.gameTime()
			observer.command("scoreboard objectives add "+stationaryTime+" minecraft.custom:minecraft.play_time",
				"commands.scoreboard.objectives.add.success")
			observer.command("scoreboard objectives setdisplay sidebar "+stationaryTime,
				"commands.scoreboard.objectives.display.set")

			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, stationaryPlayer)
			defer actor.Close()
			observer.tracked.id = actor.EntityID
			observer.command("tp "+stationaryPlayer+" 0.5 162 0.5 0 0", "commands.teleport.success.location.single")
			start := [3]float64{.5, 162, .5}
			// ReadPacket acknowledges this exact owner Sync before it returns.
			waitFractionalPlayerPosition(t, actor, start)
			airborneFrameMove(t, actor, start, true)
			observer.waitFrame(observer.tracked.frame + 6)
			observer.pose("grounded", start, true)
			if got := observer.gameTime(); got != age {
				t.Fatalf("world time changed during frozen setup from %d to %d", age, got)
			}
			requireGroundedTrackerBase(t, observer.tracked.body, 0, start)
			bodyStart := len(observer.tracked.body)

			takeoffPos := start
			takeoffPos[1] += .42
			airborneFrameMove(t, actor, takeoffPos, false)
			pre := observer.pose("accepted takeoff", takeoffPos, false)
			for i := 0; i < 4; i++ {
				observer.waitFrame(pre.frame + 1)
				sample := observer.pose("no-input airborne frame", takeoffPos, false)
				checkAirborneFrameRecurrence(t, pre, sample)
				pre = sample
			}
			observer.requireTakeoffBase(bodyStart, takeoffPos)
			followupStart := len(observer.tracked.body)
			// The second move is issued on the actor immediately after the
			// observer processes the pre-move Tag Query. Both receipts and
			// the tracked body packet remain on the observer's one stream.
			nextPos := takeoffPos
			nextPos[1] += .2
			airborneFrameMove(t, actor, nextPos, false)
			post := observer.pose("accepted first subsequent move", nextPos, false)
			checkAirborneFrameRecurrence(t, pre, post)
			observer.waitFrame(post.frame + 2)
			observer.checkFollowupPacket(followupStart, takeoffPos)
			if got := observer.gameTime(); got != age {
				t.Fatalf("world time advanced during frozen player frames from %d to %d", age, got)
			}

			beforeStep := observer.pose("before world step", nextPos, false)
			checkAirborneFrameRecurrence(t, post, beforeStep)
			observer.command("tick step 1", "commands.tick.step.success")
			for {
				got := observer.gameTime()
				if got == age+1 {
					break
				}
				if got != age || observer.tracked.frame > beforeStep.frame+20 {
					t.Fatalf("step did not advance exactly once from world time %d: time=%d actor frame=%d",
						age, got, observer.tracked.frame)
				}
				observer.waitFrame(observer.tracked.frame + 1)
			}
			afterStep := observer.pose("after world step", nextPos, false)
			observer.waitFrame(afterStep.frame + 1)
			checkAirborneFrameRecurrence(t, beforeStep, afterStep)
			if got := observer.gameTime(); got != age+1 {
				t.Fatalf("world time after the step and a player frame is %d, want %d", got, age+1)
			}
		})
	}
}

type airborneFrameSample struct {
	exhaustion  float32
	tx, frame   int32
	pos, motion [3]float64
	ground      bool
}

type airborneFrameObserver struct {
	captureJump bool
	t           *testing.T
	ctx         context.Context
	client      *conformance.PlayClient
	tracked     stationaryPlayerFrames
	tx          int32
}

func (o *airborneFrameObserver) wait(label string, match func(conformance.Packet) bool) {
	o.t.Helper()
	ctx, cancel := context.WithTimeout(o.ctx, 12*time.Second)
	defer cancel()
	ids := server.LatestVersion().IDs
	_, err := o.client.WaitPacket(ctx, func(p conformance.Packet) bool {
		if o.tracked.id != 0 {
			switch p.ID {
			case ids.PlaySetEntityMotion:
				if o.captureJump {
					id, err := protocol.NewPacketReader(p.Data).VarInt()
					if err != nil {
						o.t.Fatal(err)
					}
					if id == o.tracked.id {
						o.tracked.body = append(o.tracked.body, stationaryPlayerBodyFrame{p.ID, o.tracked.frame, p.Data})
					}
				}
			case server.IDPlayUpdateScore, ids.PlaySpawnEntity, ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot,
				ids.PlayMoveEntityRot, ids.PlayEntityTeleportCB:
				o.tracked.read(o.t, []string{fmt.Sprintf("%#x:%s", p.ID, p.Data)})
			}
		}
		return match(p)
	})
	if err != nil {
		o.t.Fatalf("waiting for %s after actor frame %d: %v", label, o.tracked.frame, err)
	}
}

func (o *airborneFrameObserver) command(text, key string) []any {
	o.t.Helper()
	if err := o.client.Command(text); err != nil {
		o.t.Fatal(err)
	}
	var args []any
	o.wait(key, func(p conformance.Packet) bool {
		if p.ID != server.IDPlaySystemChatCB {
			return false
		}
		got, parsed, ok := componentArgs(fmt.Sprintf("%#x:%s", p.ID, p.Data))
		if ok && got == key {
			args = parsed
			return true
		}
		return false
	})
	return args
}

func (o *airborneFrameObserver) gameTime() int64 {
	o.t.Helper()
	args := o.command("time query gametime", "commands.time.query.gametime")
	if len(args) == 1 {
		if age, ok := args[0].(int64); ok {
			o.t.Logf("world game time %d observed after actor frame %d", age, o.tracked.frame)
			return age
		}
	}
	o.t.Fatalf("invalid world game time receipt %#v", args)
	return 0
}

func (o *airborneFrameObserver) waitFrame(n int32) {
	o.t.Helper()
	if o.tracked.frame < n {
		o.wait(fmt.Sprintf("actor play_time %d", n), func(conformance.Packet) bool {
			return o.tracked.frame == n
		})
	}
}

func (o *airborneFrameObserver) pose(label string, want [3]float64, grounded bool) airborneFrameSample {
	o.t.Helper()
	for deadline := o.tracked.frame + 8; o.tracked.frame <= deadline; {
		sample := o.query(label)
		if sample.pos == want && sample.ground == grounded {
			return sample
		}
		o.waitFrame(sample.frame + 1)
	}
	o.t.Fatalf("%s: actor did not reach %v OnGround=%t", label, want, grounded)
	return airborneFrameSample{}
}

func (o *airborneFrameObserver) query(label string) airborneFrameSample {
	o.t.Helper()
	return o.readQuery(label, o.sendQuery())
}

// A query can separate two movements on the same connection without
// waiting a round trip between them. Read the replies in send order.
func (o *airborneFrameObserver) sendQuery() int32 {
	o.t.Helper()
	o.tx++
	var b protocol.Buffer
	b.VarInt(o.tx)
	b.VarInt(o.tracked.id)
	if err := o.client.SendPacket(server.IDPlayEntityTagQuerySB, b.Bytes()); err != nil {
		o.t.Fatal(err)
	}
	return o.tx
}

func (o *airborneFrameObserver) readQuery(label string, expected int32) airborneFrameSample {
	o.t.Helper()
	sample := airborneFrameSample{tx: expected}
	o.wait(fmt.Sprintf("target entity Tag Query %d", expected), func(p conformance.Packet) bool {
		if p.ID != server.IDPlayTagQueryCB {
			return false
		}
		r := bytes.NewReader(p.Data)
		tx, txErr := protocol.ReadVarInt(r)
		value, err := nbt.ReadUnnamed(r)
		tag, ok := value.(map[string]any)
		if txErr != nil || tx != expected || err != nil || !ok || r.Len() != 0 {
			o.t.Fatalf("invalid target Tag Query tx=%d, want %d, type=%T leftover=%d errors=%v/%v",
				tx, expected, value, r.Len(), txErr, err)
		}
		if tag["playerGameType"] != int32(server.GameModeSurvival) {
			o.t.Fatalf("target mode %v, want Survival TAG_Int", tag["playerGameType"])
		}
		pos, ok := tag["Pos"].(nbt.List)
		if !ok || pos.Elem != nbt.TagDouble || len(pos.Items) != 3 {
			o.t.Fatalf("invalid target Pos %v", tag["Pos"])
		}
		for i, v := range pos.Items {
			f, ok := v.(float64)
			if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
				o.t.Fatalf("invalid target Pos component %v", v)
			}
			sample.pos[i] = f
		}
		checkJumpProbePose(o.t, label, tag, sample.pos)
		sample.ground = tag["OnGround"] == int8(1)
		sample.motion = playerJumpNBTMotion(o.t, tag)
		if o.captureJump {
			sample.exhaustion, ok = tag["foodExhaustionLevel"].(float32)
			if !ok {
				o.t.Fatalf("invalid exhaustion %v", tag["foodExhaustionLevel"])
			}
		}
		sample.frame = o.tracked.frame
		return true
	})
	o.t.Logf("%s tx=%d bracket (%d,%d) Pos=%v OnGround=%t Motion=%v",
		label, sample.tx, sample.frame, sample.frame+1, sample.pos, sample.ground, sample.motion)
	return sample
}

func airborneFrameMove(t *testing.T, actor *conformance.PlayClient, pos [3]float64, ground bool) {
	t.Helper()
	var b protocol.Buffer
	for _, coordinate := range pos {
		b.Double(coordinate)
	}
	b.Bool(ground)
	if err := actor.SendPacket(server.IDPlayMovePosSB, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	t.Logf("actor Move Position %#x/%x Pos=%v OnGround=%t", server.IDPlayMovePosSB, b.Bytes(), pos, ground)
}

func checkAirborneFrameRecurrence(t *testing.T, before, after airborneFrameSample) {
	t.Helper()
	want := before.motion[1]
	for n := before.frame; n < after.frame; n++ {
		want = (want - .08) * float64(float32(.98))
	}
	if before.motion[0] != 0 || before.motion[2] != 0 ||
		after.motion[0] != 0 || after.motion[2] != 0 || math.Float64bits(after.motion[1]) != math.Float64bits(want) {
		t.Errorf("actor frames %d..%d Motion %v → %v, want purely vertical motion ending at %.17g (bits 0x%016x)",
			before.frame, after.frame, before.motion, after.motion, want, math.Float64bits(want))
	}
}

func (o *airborneFrameObserver) requireTakeoffBase(start int, want [3]float64) {
	o.t.Helper()
	for _, event := range o.tracked.body[start:] {
		if event.packet != server.LatestVersion().IDs.PlayEntityTeleportCB {
			continue
		}
		x, y, z, ok := ftAbsolutePos(event.raw)
		if ok && [3]float64{x, y, z} == want && event.raw[len(event.raw)-1] == 0 {
			return
		}
	}
	o.t.Fatalf("observer has no airborne takeoff base at %v", want)
}

func (o *airborneFrameObserver) checkFollowupPacket(start int, base [3]float64) {
	o.t.Helper()
	ids := server.LatestVersion().IDs
	var want protocol.Buffer
	want.VarInt(o.tracked.id)
	want.Short(0)
	want.Short(820)
	want.Short(0)
	want.Bool(false)
	for _, event := range o.tracked.body[start:] {
		switch event.packet {
		case ids.PlayEntityTeleportCB:
			x, y, z, ok := ftAbsolutePos(event.raw)
			if ok && [3]float64{x, y, z} == base {
				continue
			}
		case ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot:
			if ftZeroDelta(event.raw) {
				continue
			}
		default:
			continue
		}
		if event.packet != ids.PlayMoveEntityPos || !bytes.Equal(event.raw, want.Bytes()) {
			o.t.Errorf("first position change after takeoff at score bracket (%d,%d) is %#x/%x, want %#x/%x",
				event.previous, event.frame(), event.packet, event.raw, ids.PlayMoveEntityPos, want.Bytes())
		}
		return
	}
	o.t.Error("observer did not receive a position change for the first subsequent airborne move")
}
