//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestTerrainLoadMovementParity verifies that 776 movement waits for the
// client terrain report or the player's grace period.
func TestTerrainLoadMovementParity(t *testing.T) {
	const operator, quiet, reported = "MoveGateSetup", "MoveGateQuiet", "MoveGateLoaded"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "creative"},
		map[string]string{"ops.json": opsJSONFor(operator, quiet, reported)},
		func(s *server.Server) {
			s.GameMode = server.GameModeCreative
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			for _, name := range []string{operator, quiet, reported} {
				s.SetOpLevel(name, 4)
			}
		})
	defer targets.cleanup()
	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			owner := compactSaveOpen(t, ctx, endpoint.addr, 776, operator)
			defer owner.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: owner}
			movingBorderReply(t, d.command("fill 4 161 5 12 161 13 minecraft:stone"), "commands.fill.success")
			movingBorderReply(t, d.command("scoreboard objectives add "+frozenGateObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+frozenGateObjective), "commands.scoreboard.objectives.display.set")
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()

			quietStart := terrainLoadPose{pos: [3]float64{7.5, 162, 7.5}}
			client := openTerrainLoadMovement(t, endpoint.addr, quiet, quietStart)
			earlyTarget := terrainLoadPose{[3]float64{7.75, 162, 7.5}, [2]float32{20, 10}}
			client.move(earlyTarget)
			early := client.query(72)
			earlyFrame := client.frame
			client.read(func(protocol.Packet) bool { return client.frame >= earlyFrame+2 })
			quiet := client.query(75)
			if client.frame >= 60 {
				t.Fatalf("quiet movement receipts crossed grace: player frames %d to %d", earlyFrame, client.frame)
			}
			if early != quietStart || quiet != quietStart || len(client.corrections) != 0 {
				t.Errorf("quiet movement toward %+v changed pose or sent a correction before grace: start=%+v first=%+v later=%+v corrections=%v",
					earlyTarget, quietStart, early, quiet, client.corrections)
			}
			t.Logf("quiet early at frames %d to %d: start=%+v actual=%+v later=%+v, corrections=%v",
				earlyFrame, client.frame, quietStart, early, quiet, client.corrections)

			client.read(func(protocol.Packet) bool { return client.frame >= earlyFrame+65 })
			lateTarget := terrainLoadPose{[3]float64{8, 162, 7.5}, [2]float32{40, 5}}
			client.move(lateTarget)
			if got := client.query(73); got != lateTarget {
				t.Fatalf("unreported movement after %d player frames: got %+v, want %+v, corrections=%v",
					client.frame-earlyFrame, got, lateTarget, client.corrections)
			}
			t.Logf("quiet after %d observed player frames: exact pose %+v", client.frame-earlyFrame, lateTarget)
			d.expectAge(age)

			reportedStart := terrainLoadPose{pos: [3]float64{7.5, 162, 11.5}}
			control := openTerrainLoadMovement(t, endpoint.addr, reported, reportedStart)
			appearanceWrite(t, control.client, server.IDPlayPlayerLoadedSB, nil)
			reportedTarget := terrainLoadPose{[3]float64{8, 162, 11.5}, [2]float32{-35, 15}}
			control.move(reportedTarget)
			if got := control.query(74); got != reportedTarget || control.frame >= 60 {
				t.Fatalf("reported at player frame %d: got %+v, want %+v before grace, corrections=%v",
					control.frame, got, reportedTarget, control.corrections)
			}
			d.expectAge(age)
			t.Logf("explicit Player Loaded at player frame %d: exact pose %+v, world age %d unchanged",
				control.frame, reportedTarget, age)
		})
	}
}

type terrainLoadPose struct {
	pos      [3]float64
	rotation [2]float32
}

type terrainLoadMovement struct {
	frozenGateProbe
	entity      int32
	queued      bool
	resident    bool
	corrections []endCreditsPose
}

func openTerrainLoadMovement(t *testing.T, addr, name string, start terrainLoadPose) *terrainLoadMovement {
	t.Helper()
	conn, reader, writer := joinPlayQuietView(t, addr, name, 2)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(25 * time.Second)); err != nil {
		t.Fatal(err)
	}
	p := &terrainLoadMovement{frozenGateProbe: frozenGateProbe{
		t: t, name: name, client: playSession{conn: conn, pr: reader, pw: writer},
	}}
	p.read(func(packet protocol.Packet) bool { return packet.ID == server.IDPlaySyncPos && p.entity != 0 })
	sendCommand(t, writer, fmt.Sprintf("tp @s %g %g %g 0 0", start.pos[0], start.pos[1], start.pos[2]))
	p.read(func(packet protocol.Packet) bool {
		if packet.ID != server.IDPlaySyncPos {
			return false
		}
		pose := decodeEndCreditsPose(t, packet.Data)
		return pose.flags == 0 && pose.pos == start.pos && pose.yaw == 0 && pose.pitch == 0
	})
	p.read(func(protocol.Packet) bool { return p.resident && p.frame > 0 })
	if got := p.query(71); got != start || p.frame >= 60 {
		t.Fatalf("%s start pose %+v at player frame %d, want %+v before grace", name, got, p.frame, start)
	}
	p.corrections = nil
	return p
}

func (p *terrainLoadMovement) read(match func(protocol.Packet) bool) {
	p.t.Helper()
	for {
		packet, err := p.client.pr.ReadPacket()
		if err != nil {
			p.t.Fatalf("%s reading Play stream at player frame %d: %v", p.name, p.frame, err)
		}
		r := protocol.NewPacketReader(packet.Data)
		p.score(packet)
		switch packet.ID {
		case server.IDPlayJoinGame:
			p.entity, err = r.Int()
			if err != nil || p.entity <= 0 {
				p.t.Fatalf("%s invalid Join Game entity ID %d: %v", p.name, p.entity, err)
			}
		case server.IDPlaySyncPos:
			pose := decodeEndCreditsPose(p.t, packet.Data)
			p.corrections = append(p.corrections, pose)
			id, err := r.VarInt()
			if err != nil {
				p.t.Fatal(err)
			}
			appearanceWrite(p.t, p.client, server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
		case server.IDPlayChunkData:
			x, xErr := r.Int()
			z, zErr := r.Int()
			if xErr != nil || zErr != nil {
				p.t.Fatalf("%s chunk coordinates %d,%d: %v/%v", p.name, x, z, xErr, zErr)
			}
			p.queued = p.queued || (x == 0 && z == 0)
		case server.IDPlayChunkBatchDone:
			p.resident = p.resident || p.queued
			p.queued = false
		case server.IDPlayDisconnect:
			p.t.Fatalf("%s Play disconnect: %s", p.name, chatTextBlackbox(p.t, packet.Data))
		}
		answerLiveness(p.t, p.client, packet)
		if match(packet) {
			return
		}
	}
}

func (p *terrainLoadMovement) move(to terrainLoadPose) {
	p.t.Helper()
	var body protocol.Buffer
	for _, axis := range to.pos {
		body.Double(axis)
	}
	body.Float(to.rotation[0])
	body.Float(to.rotation[1])
	body.Byte(1) // On ground, no horizontal collision.
	appearanceWrite(p.t, p.client, server.IDPlayMovePosRotSB, body.Bytes())
}

func (p *terrainLoadMovement) query(transaction int32) terrainLoadPose {
	p.t.Helper()
	var body protocol.Buffer
	body.VarInt(transaction)
	body.VarInt(p.entity)
	appearanceWrite(p.t, p.client, server.IDPlayEntityTagQuerySB, body.Bytes())
	var actual terrainLoadPose
	p.read(func(packet protocol.Packet) bool {
		if packet.ID != server.IDPlayTagQueryCB {
			return false
		}
		reader := bytes.NewReader(packet.Data)
		id, idErr := protocol.ReadVarInt(reader)
		root, nbtErr := nbt.ReadUnnamed(reader)
		tag, ok := root.(map[string]any)
		pos, _ := tag["Pos"].(nbt.List)
		rotation, _ := tag["Rotation"].(nbt.List)
		if idErr != nil || nbtErr != nil || id != transaction || !ok || reader.Len() != 0 ||
			pos.Elem != nbt.TagDouble || len(pos.Items) != len(actual.pos) ||
			rotation.Elem != nbt.TagFloat || len(rotation.Items) != len(actual.rotation) {
			p.t.Fatalf("%s pose query transaction=%d, want %d, Pos=%v Rotation=%v rest=%d errors=%v/%v",
				p.name, id, transaction, pos, rotation, reader.Len(), idErr, nbtErr)
		}
		for i := range actual.pos {
			actual.pos[i] = pos.Items[i].(float64)
		}
		for i := range actual.rotation {
			actual.rotation[i] = rotation.Items[i].(float32)
		}
		return true
	})
	return actual
}
