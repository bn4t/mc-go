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

const frozenGateObjective = "FrozenGateFrames"

// TestFrozenInteractionGraceParity separates an unreported client's
// interaction grace from world age while its own admitted player clock advances.
func TestFrozenInteractionGraceParity(t *testing.T) {
	const setup, quiet, reported = "GateFrozenSetup", "GateFrozenQuiet", "GateFrozenLoaded"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "simulation-distance": "2", "gamemode": "creative"},
		map[string]string{"ops.json": opsJSONFor(setup, quiet, reported)},
		func(s *server.Server) {
			s.GameMode = server.GameModeCreative
			s.ViewDistance, s.SimulationDistance = 2, 2
			s.OpsRequired = true
			for _, name := range []string{setup, quiet, reported} {
				s.SetOpLevel(name, 4)
			}
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{
		{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo},
	} {
		t.Run(endpoint.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			owner := compactSaveOpen(t, ctx, endpoint.addr, 776, setup)
			defer owner.Close()
			d := movingBorderDriver{t: t, ctx: ctx, client: owner}
			movingBorderReply(t, d.command("fill 4 161 6 12 161 12 minecraft:dirt"), "commands.fill.success")
			for _, x := range []int{7, 10} {
				movingBorderReply(t, d.command(fmt.Sprintf("setblock %d 162 7 minecraft:oak_sign[rotation=0]", x)), "commands.setblock.success")
			}
			movingBorderReply(t, d.command("scoreboard objectives add "+frozenGateObjective+" minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
			movingBorderReply(t, d.command("scoreboard objectives setdisplay sidebar "+frozenGateObjective), "commands.scoreboard.objectives.display.set")
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			age := d.age()
			p := openFrozenGateProbe(t, endpoint.addr, quiet, 7)

			early := p.use(181, "quiet-early")
			if early.end >= 60 {
				t.Fatalf("quiet early use completed at frame %d, want a receipt before frame 60", early.end)
			}
			if early.acks != 0 || early.edits != 0 {
				t.Errorf("quiet early use got %+v, want no ACK or editor before grace", early)
			}
			d.expectAge(age)
			earlyFrame := p.frame
			p.waitFrame(earlyFrame+65, nil)
			p.confirmTarget("after-player-grace")
			late := p.use(182, "quiet-late")
			d.expectAge(age)
			if frames := late.begin - earlyFrame; frames < 65 || late.edits != 1 || late.acks != 1 {
				t.Errorf("quiet use after %d admitted frames got %+v, want one editor and one ACK after at least 65 frames", frames, late)
			}
			t.Logf("frozen world game time %d, quiet early %+v, quiet after %d admitted frames %+v",
				age, early, late.begin-earlyFrame, late)

			control := openFrozenGateProbe(t, endpoint.addr, reported, 10)
			appearanceWrite(t, control.client, server.IDPlayPlayerLoadedSB, nil)
			loaded := control.use(183, "reported-early")
			d.expectAge(age)
			if control.frame >= 60 || loaded.edits != 1 || loaded.acks != 1 {
				t.Fatalf("reported control closed at frame %d with %+v, want exact editor and ACK before grace", control.frame, loaded)
			}
			t.Logf("frozen world game time %d, reported before grace %+v", age, loaded)
		})
	}
}

type frozenGateProbe struct {
	t      *testing.T
	name   string
	client playSession
	sign   [3]int32
	pose   [3]float64
	frame  int32
}

func openFrozenGateProbe(t *testing.T, addr, name string, x int32) *frozenGateProbe {
	t.Helper()
	conn, pr, pw := joinPlayQuietView(t, addr, name, 2)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(25 * time.Second)); err != nil {
		t.Fatal(err)
	}
	p := &frozenGateProbe{
		t: t, name: name, client: playSession{conn: conn, pr: pr, pw: pw},
		sign: [3]int32{x, 162, 7}, pose: [3]float64{float64(x) + 0.5, 162, 10.5},
	}
	appearanceReadUntil(t, p.client, func(packet protocol.Packet) bool {
		p.score(packet)
		return packet.ID == server.IDPlaySyncPos
	})
	sendCommand(t, pw, fmt.Sprintf("tp @s %g %g %g 180 0", p.pose[0], p.pose[1], p.pose[2]))
	appearanceReadUntil(t, p.client, func(packet protocol.Packet) bool {
		p.score(packet)
		if packet.ID != server.IDPlaySyncPos {
			return false
		}
		got := decodeEndCreditsPose(t, packet.Data)
		return got.pos == p.pose && got.flags == 0 && (got.yaw == 180 || got.yaw == -180) && got.pitch == 0
	})
	p.confirmTarget("initial")
	p.waitFrame(1, nil)
	return p
}

func (p *frozenGateProbe) confirmTarget(stage string) {
	p.t.Helper()
	token := "frozen-gate-reach-" + stage
	sendCommand(p.t, p.client.pw, fmt.Sprintf(
		"execute if entity @s[x=%g,y=%g,z=%g,distance=..0.001] if block %d %d %d minecraft:oak_sign[rotation=0] run tellraw @s %q",
		p.pose[0], p.pose[1], p.pose[2], p.sign[0], p.sign[1], p.sign[2], token))
	witnessed := false
	appearanceFence(p.t, p.client, token+"-fence", func(packet protocol.Packet) {
		p.score(packet)
		witnessed = witnessed || compactSaveLiteralToken(conformance.Packet{ID: packet.ID, Data: packet.Data}, token)
	})
	if !witnessed {
		p.t.Fatalf("%s missing exact sign and position witness for %s", p.name, stage)
	}
}

func (p *frozenGateProbe) score(packet protocol.Packet) {
	p.t.Helper()
	if packet.ID != server.IDPlayUpdateScore {
		return
	}
	r := protocol.NewPacketReader(packet.Data)
	holder, a := r.String()
	objective, b := r.String()
	value, c := r.VarInt()
	if a != nil || b != nil || c != nil {
		p.t.Fatalf("invalid player frame score %x: %v %v %v", packet.Data, a, b, c)
	}
	if holder != p.name || objective != frozenGateObjective || value == p.frame {
		return
	}
	if p.frame != 0 && value != p.frame+1 {
		p.t.Fatalf("%s play_time jumped from %d to %d", p.name, p.frame, value)
	}
	p.frame = value
}

func (p *frozenGateProbe) waitFrame(want int32, observe func(protocol.Packet)) {
	p.t.Helper()
	if p.frame >= want {
		return
	}
	if observe == nil {
		observe = p.score
	}
	appearanceReadUntil(p.t, p.client, func(packet protocol.Packet) bool {
		observe(packet)
		return p.frame >= want
	})
}

type frozenGateUse struct {
	begin, end  int32
	acks, edits int
	ordered     []string
}

func (p *frozenGateProbe) use(seq int32, label string) frozenGateUse {
	p.t.Helper()
	out := frozenGateUse{begin: p.frame}
	observe := func(packet protocol.Packet) {
		p.score(packet)
		r := protocol.NewPacketReader(packet.Data)
		switch packet.ID {
		case server.IDPlayBlockChangedAck:
			got, err := r.VarInt()
			if err != nil || r.Remaining() != 0 || got != seq {
				p.t.Fatalf("%s action ACK %x seq=%d err=%v, want %d", label, packet.Data, got, err, seq)
			}
			out.acks++
			out.ordered = append(out.ordered, fmt.Sprintf("ack(%d)", got))
		case server.IDPlayOpenSignEditor:
			x, y, z, posErr := r.Position()
			front, sideErr := r.Bool()
			if posErr != nil || sideErr != nil || r.Remaining() != 0 || [3]int32{x, y, z} != p.sign || !front {
				p.t.Fatalf("%s editor %x position=[%d %d %d] front=%t errs=%v %v, want the front of %v", label, packet.Data, x, y, z, front, posErr, sideErr, p.sign)
			}
			out.edits++
			out.ordered = append(out.ordered, fmt.Sprintf("editor(%v front=%t)", p.sign, front))
		}
	}
	var use protocol.Buffer
	use.VarInt(0)
	use.Position(p.sign[0], p.sign[1], p.sign[2])
	use.VarInt(3)
	use.Float(0.5)
	use.Float(0.5)
	use.Float(1)
	use.Bool(false)
	use.Bool(false)
	use.VarInt(seq)
	appearanceWrite(p.t, p.client, server.IDPlayUseItemOnSB, use.Bytes())
	appearanceFence(p.t, p.client, "frozen-gate-owner-"+label, observe)
	p.waitFrame(p.frame+5, observe)
	appearanceFence(p.t, p.client, "frozen-gate-frames-"+label, observe)
	out.end = p.frame
	return out
}
