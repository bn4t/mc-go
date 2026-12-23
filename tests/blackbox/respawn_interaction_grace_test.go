//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestRespawnInteractionGraceParity measures each replacement body's
// terrain-load gate while world age stays fixed.
func TestRespawnInteractionGraceParity(t *testing.T) {
	const ownerName, actorName = "GraceRespSetup", "GraceRespawn"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "creative"},
		map[string]string{"ops.json": opsJSONFor(ownerName, actorName)},
		func(s *server.Server) {
			s.GameMode = server.GameModeCreative
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			s.SetOpLevel(ownerName, 4)
			s.SetOpLevel(actorName, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla},
		{"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			owner := compactSaveOpen(t, ctx, endpoint.addr, 776, ownerName)
			defer owner.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: owner}
			movingBorderReply(t, d.command("gamerule minecraft:immediate_respawn false"), "commands.gamerule.set")
			movingBorderReply(t, d.command("fill 4 161 6 12 161 12 minecraft:dirt"), "commands.fill.success")
			for _, x := range []int{7, 8, 9, 10} {
				movingBorderReply(t, d.command(fmt.Sprintf("setblock %d 162 7 minecraft:oak_sign[rotation=0]", x)), "commands.setblock.success")
			}
			const objective = frozenGateObjective
			movingBorderReply(t, d.command("scoreboard objectives add "+objective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+objective), "commands.scoreboard.objectives.display.set")

			// OpenPlay sends Player Loaded once at admission.
			actor := compactSaveOpen(t, ctx, endpoint.addr, 776, actorName)
			defer actor.Close()
			p := respawnGraceProbe{t: t, ctx: ctx, c: actor}
			for _, packet := range actor.InitialPackets() {
				p.observe(packet)
			}
			oldPose := [3]float64{10.5, 162, 10.5}
			if err := actor.Command("tp @s 10.5 162 10.5 170 0"); err != nil {
				t.Fatal(err)
			}
			p.wait("old-body teleport", func(packet conformance.Packet) bool {
				if packet.ID != server.IDPlaySyncPos {
					return false
				}
				pose := decodeEndCreditsPose(t, packet.Data)
				return pose.pos == oldPose && pose.flags == 0 && pose.yaw == 170 && pose.pitch == 0
			})
			p.waitResident()
			movingBorderReply(t, d.command("spawnpoint "+actorName+" 7 162 10 170 0"), "commands.spawnpoint.success.single")
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			p.confirmTarget("loaded-old-body", oldPose, 10)
			old := p.use("loaded-old-body", 10, 211)
			if old.acks != 1 || old.edits != 1 || old.end == 0 {
				t.Fatalf("original loaded body at age %d did not prove interaction: %+v", age, old)
			}
			d.expectAge(age)

			freshPose := [3]float64{7.5, 162.1, 10.5}
			freshStart := p.respawn("quiet", freshPose)
			p.confirmTarget("quiet-early", freshPose, 7)
			early := p.use("quiet-early", 7, 212)
			if early.begin < freshStart || early.end-freshStart >= 60 || early.acks != 0 || early.edits != 0 {
				t.Errorf("quiet replacement score %d, early use %+v, want no ACK or editor in the first 60 frames", freshStart, early)
			}
			d.expectAge(age)

			p.wait("65 observed player frames after early use", func(conformance.Packet) bool { return p.frame >= early.end+65 })
			p.confirmTarget("quiet-late", freshPose, 8)
			late := p.use("quiet-late", 8, 213)
			if frames := late.begin - early.end; frames < 65 || late.acks != 1 || late.edits != 1 {
				t.Errorf("quiet late use after %d frames got %+v, want one ACK and editor after at least 65 frames", frames, late)
			}
			d.expectAge(age)

			reportedStart := p.respawn("reported", freshPose)
			p.confirmTarget("reported-early", freshPose, 9)
			mixedSend(t, actor, server.IDPlayPlayerLoadedSB, nil)
			reported := p.use("reported-early", 9, 214)
			d.expectAge(age)
			if reported.begin < reportedStart || reported.end-reportedStart >= 60 || reported.acks != 1 || reported.edits != 1 {
				t.Fatalf("reported replacement at score %d did not prove an early interaction: %+v", reportedStart, reported)
			}
			t.Logf("frozen world age %d, original %+v, quiet replacement score %d early %+v after %d frames %+v, reported replacement score %d %+v",
				age, old, freshStart, early, late.begin-early.end, late, reportedStart, reported)
		})
	}
}

type respawnGraceProbe struct {
	t                   *testing.T
	ctx                 context.Context
	c                   *conformance.PlayClient
	frame, respawnFrame int32
	column, resident    bool
	onReplacement       func(conformance.Packet)
}

func (p *respawnGraceProbe) observe(packet conformance.Packet) {
	p.t.Helper()
	r := protocol.NewPacketReader(packet.Data)
	switch packet.ID {
	case server.IDPlayUpdateScore:
		holder, a := r.String()
		objective, b := r.String()
		value, c := r.VarInt()
		if a != nil || b != nil || c != nil {
			p.t.Fatalf("invalid play_time score: %v/%v/%v", a, b, c)
		}
		if holder == p.c.Username() && objective == frozenGateObjective {
			if value < p.frame {
				p.t.Fatalf("play_time decreased from %d to %d", p.frame, value)
			}
			p.frame = value
		}
	case server.IDPlayChunkData:
		x, a := r.Int()
		z, b := r.Int()
		if a != nil || b != nil {
			p.t.Fatalf("invalid chunk coordinates: %v/%v", a, b)
		}
		p.column = p.column || (x == 0 && z == 0)
	case server.IDPlayChunkBatchDone:
		p.resident = p.resident || p.column
		p.column = false
	case server.IDPlayForgetChunk:
		key, err := r.Long()
		if err != nil || r.Remaining() != 0 {
			p.t.Fatalf("invalid Forget Chunk %x: %v", packet.Data, err)
		}
		if key == 0 {
			p.column, p.resident = false, false
		}
	}
}

func (p *respawnGraceProbe) wait(label string, match func(conformance.Packet) bool) {
	p.t.Helper()
	waitNoteUsePacket(p.t, p.ctx, p.c, label, func(packet conformance.Packet) bool {
		p.observe(packet)
		return match(packet)
	})
}

func (p *respawnGraceProbe) waitResident() {
	p.t.Helper()
	if !p.resident {
		p.wait("acknowledged arena column (0,0)", func(conformance.Packet) bool { return p.resident })
	}
}

func (p *respawnGraceProbe) confirmTarget(stage string, pose [3]float64, x int32) {
	p.t.Helper()
	witness := "respawn-grace-target-" + stage
	condition := fmt.Sprintf(
		`execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001,gamemode=creative] if data entity @s {Health:20.0f} if block %d 162 7 minecraft:oak_sign[rotation=0] run tellraw @s %q`,
		pose[0], pose[1], pose[2], x, witness)
	if err := p.c.Command(condition); err != nil {
		p.t.Fatal(err)
	}
	var found bool
	noteUseFence(p.t, p.ctx, p.c, witness+"-fence", func(packet conformance.Packet) {
		p.observe(packet)
		found = found || compactSaveLiteralToken(packet, witness)
	})
	if !found || !p.resident {
		p.t.Fatalf("%s target verified=%t resident column=%t at %v", stage, found, p.resident, pose)
	}
}

func (p *respawnGraceProbe) respawn(stage string, pose [3]float64) int32 {
	p.t.Helper()
	return p.respawnInMode(stage, pose, server.GameModeCreative)
}

func (p *respawnGraceProbe) respawnInMode(stage string, pose [3]float64, mode byte) int32 {
	p.t.Helper()
	if err := p.c.Command("kill @s"); err != nil {
		p.t.Fatal(err)
	}
	p.wait(stage+" Combat Death", func(packet conformance.Packet) bool {
		if packet.ID != server.IDPlayCombatDeath {
			return false
		}
		id, err := protocol.NewPacketReader(packet.Data).VarInt()
		if err != nil || id != p.c.EntityID {
			p.t.Fatalf("%s Combat Death identified %d with error %v, want %d", stage, id, err, p.c.EntityID)
		}
		return true
	})
	before := p.frame
	mixedSend(p.t, p.c, server.IDPlayClientStatusSB, []byte{0})
	var respawns, positions int
	var health bool
	p.wait(stage+" replacement body and chunk batch", func(packet conformance.Packet) bool {
		if respawns > 0 && p.onReplacement != nil {
			p.onReplacement(packet)
		}
		switch packet.ID {
		case server.IDPlayRespawn:
			respawns++
			p.respawnFrame = p.frame
			p.column, p.resident = false, false
			info := decodeRespawnBlackbox(p.t, stage, packet.Data)
			if respawns != 1 || info.dim != "minecraft:overworld" || info.mode != mode ||
				!info.deathLoc || info.cooldown != 0 || info.dataKept != 0 {
				p.t.Fatalf("%s unexpected Respawn #%d: %+v", stage, respawns, info)
			}
		case server.IDPlaySyncPos:
			positions++
			if respawns != 1 || positions != 1 {
				p.t.Fatalf("%s arrival teleport %d after %d Respawn packets", stage, positions, respawns)
			}
			got := decodeEndCreditsPose(p.t, packet.Data)
			if got.pos != pose || got.velocity != ([3]float64{}) || got.flags != 0 || got.yaw != 170 || got.pitch != 0 {
				p.t.Fatalf("%s replacement teleport %+v, want absolute %v at (170, 0) and zero velocity", stage, got, pose)
			}
		case server.IDPlaySetHealth:
			health = health || (respawns == 1 && decodeEndReturnHealth(p.t, packet).health == 20)
		}
		return respawns == 1 && positions == 1 && health && p.resident
	})
	return before
}

func (p *respawnGraceProbe) use(stage string, x, seq int32) frozenGateUse {
	p.t.Helper()
	var request protocol.Buffer
	request.VarInt(0)
	request.Position(x, 162, 7)
	request.VarInt(3)
	request.Float(0.5)
	request.Float(0.5)
	request.Float(1)
	request.Bool(false)
	request.Bool(false)
	request.VarInt(seq)
	out := frozenGateUse{begin: p.frame}
	observe := func(packet conformance.Packet) {
		p.observe(packet)
		r := protocol.NewPacketReader(packet.Data)
		switch packet.ID {
		case server.IDPlayBlockChangedAck:
			id, err := r.VarInt()
			if err != nil || r.Remaining() != 0 || id != seq {
				p.t.Fatalf("%s ACK %x = %d/%v, want %d", stage, packet.Data, id, err, seq)
			}
			out.acks++
			out.ordered = append(out.ordered, fmt.Sprintf("ack(%d)", id))
		case server.IDPlayOpenSignEditor:
			bx, y, z, a := r.Position()
			front, b := r.Bool()
			if a != nil || b != nil || r.Remaining() != 0 || bx != x || y != 162 || z != 7 || !front {
				p.t.Fatalf("%s editor %x, want front of (%d,162,7)", stage, packet.Data, x)
			}
			out.edits++
			out.ordered = append(out.ordered, fmt.Sprintf("front(%d,162,7)", x))
		}
	}
	mixedSend(p.t, p.c, server.IDPlayUseItemOnSB, request.Bytes())
	noteUseFence(p.t, p.ctx, p.c, "respawn-grace-sent-"+stage, observe)
	finalFrame := p.frame + 5
	waitNoteUsePacket(p.t, p.ctx, p.c, "five observed player frames after "+stage, func(packet conformance.Packet) bool {
		observe(packet)
		return p.frame >= finalFrame
	})
	noteUseFence(p.t, p.ctx, p.c, "respawn-grace-read-"+stage, observe)
	out.end = p.frame
	if !p.resident || out.acks > 1 || out.edits > 1 {
		p.t.Fatalf("%s resident=%t duplicate/unreliable wire result %+v", stage, p.resident, out)
	}
	return out
}
