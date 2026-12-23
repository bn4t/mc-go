//go:build blackbox

package blackbox

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

type miningProbe struct {
	*movingBorderDriver
	view    *conformance.PlayClient
	pos     [3]int32
	seq     int32
	stages  []byte
	changes []world.Block
}

func openMiningProbe(t *testing.T, addr, player, watcher string) *miningProbe {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	miner := compactSaveOpen(t, ctx, addr, 776, player)
	view := compactSaveOpen(t, ctx, addr, 776, watcher)
	d := &movingBorderDriver{t: t, ctx: ctx, client: miner}
	movingBorderReply(t, d.command("fill 0 -2 0 3 -2 2 dirt"), "commands.fill.success")
	placeNoteUsePlayer(t, ctx, miner, [3]float64{0.5, -1, 1.5})
	placeNoteUsePlayer(t, ctx, view, [3]float64{1.5, -1, 1.5})
	movingBorderReply(t, d.command("gamemode survival"), "commands.gamemode.success.self")
	movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
	noteUseCondition(t, d, "if entity @s[gamemode=survival,nbt={OnGround:1b}]")
	if hands := queryNoteUseHands(t, ctx, miner, 88); hands != [2]noteUseStack{} {
		t.Fatalf("hands=%v", hands)
	}
	return &miningProbe{movingBorderDriver: d, view: view, seq: 1400}
}

func (m *miningProbe) install(x int32) {
	m.t.Helper()
	m.pos = [3]int32{x, 0, 0}
	m.command(fmt.Sprintf("setblock %d 0 0 air", x))
	movingBorderReply(m.t, m.command(fmt.Sprintf("setblock %d 0 0 dirt", x)), "commands.setblock.success")
	noteUseCondition(m.t, m.movingBorderDriver, fmt.Sprintf("if block %d 0 0 dirt", x))
	waitNoteUsePacket(m.t, m.ctx, m.view, "installed dirt", func(p conformance.Packet) bool {
		return slices.Contains(appendNoteUseUpdate(m.t, nil, p, m.pos), world.Dirt)
	})
	m.stages, m.changes = nil, nil
}

func (m *miningProbe) action(kind int32) {
	m.t.Helper()
	m.seq++
	var req protocol.Buffer
	req.VarInt(kind)
	req.Position(m.pos[0], m.pos[1], m.pos[2])
	req.Byte(4)
	req.VarInt(m.seq)
	sendChatWirePacket(m.t, m.client, server.IDPlayPlayerActionSB, req.Bytes())
	got := waitNoteUsePacket(m.t, m.ctx, m.client, "dig action acknowledgment", func(p conformance.Packet) bool {
		if p.ID == 0x05 {
			m.t.Fatalf("actor received own crack %x", p.Data)
		}
		return p.ID == server.IDPlayBlockChangedAck
	})
	if !bytes.Equal(got.Data, protocol.AppendVarInt(nil, m.seq)) {
		m.t.Fatalf("ack %x want %d", got.Data, m.seq)
	}
}

func (m *miningProbe) observe(p conformance.Packet) {
	m.t.Helper()
	if p.ID == 0x05 {
		r := protocol.NewPacketReader(p.Data)
		id, a := r.VarInt()
		x, y, z, b := r.Position()
		stage, e := r.Byte()
		if a != nil || b != nil || e != nil || r.Remaining() != 0 || id != m.client.EntityID || [3]int32{x, y, z} != m.pos {
			m.t.Fatalf("unexpected crack %x", p.Data)
		}
		m.stages = append(m.stages, stage)
	}
	m.changes = appendNoteUseUpdate(m.t, m.changes, p, m.pos)
}

func (m *miningProbe) state(label, block string) {
	m.t.Helper()
	marker := fmt.Sprintf("dig-%s-%d", label, m.seq)
	reply := m.command(fmt.Sprintf("execute if block %d 0 0 %s run tellraw @s %q", m.pos[0], block, marker))
	noteUseFence(m.t, m.ctx, m.view, marker+"-view", m.observe)
	m.t.Logf("%s stages=%v changes=%v sequence=%d", label, m.stages, m.changes, m.seq)
	if !slices.ContainsFunc(reply, func(p conformance.Packet) bool { return compactSaveLiteralToken(p, marker) }) {
		m.t.Errorf("%s expected %s at %v", label, block, m.pos)
	}
}

func TestDigReachTransitionWireParity(t *testing.T) {
	const player, watcher = "DigChange", "DigView"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"}, map[string]string{"ops.json": opsJSONFor(player, watcher)}, nil)
	defer targets.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			m := openMiningProbe(t, host.addr, player, watcher)
			age := m.age()
			m.initClock()
			reach := func(base string) {
				t.Helper()
				movingBorderReply(t, m.command("attribute @s minecraft:block_interaction_range base set "+base), "commands.attribute.base_value.set.success")
			}
			// Probe a finish with no prior start at two positions.
			m.frames(16)
			for _, x := range []int32{3, 0} {
				m.install(x)
				m.action(2)
				if x == 0 {
					m.state("origin", "air")
					if !bytes.Equal(m.stages, []byte{0xff}) || !slices.Equal(m.changes, []world.Block{world.Air}) {
						t.Errorf("origin finish: expected clear and air")
					}
				} else {
					m.state("other", "dirt")
					if len(m.stages) != 0 || len(m.changes) != 0 {
						t.Errorf("unrelated finish changed the target")
					}
				}
			}
			// An immediate finish after cancellation may still complete
			// on a later player frame. Allow bare-handed dirt to mature.
			m.install(3)
			m.action(0)
			m.action(1)
			m.action(2)
			m.frames(17)
			m.state("early-stop", "air")
			if !slices.Contains(m.stages, 0xff) || !slices.Equal(m.changes, []world.Block{world.Air}) {
				t.Errorf("expected canceled dig to complete after finish")
			}
			for _, lane := range []string{"cancel", "early_cancel", "distant_cancel", "distant_finish", "border_finish"} {
				m.install(3)
				m.action(0)
				if lane != "early_cancel" {
					// Stage seven directly witnesses a finishable dig.
					waitNoteUsePacket(t, m.ctx, m.view, "finishable dig", func(p conformance.Packet) bool {
						m.observe(p)
						return len(m.stages) >= 8
					})
					if !bytes.Equal(m.stages, []byte{0, 1, 2, 3, 4, 5, 6, 7}) || len(m.changes) != 0 {
						t.Fatalf("%s stages=%v updates=%v", lane, m.stages, m.changes)
					}
				}
				switch lane {
				case "border_finish":
					movingBorderReply(t, m.command("worldborder set 6"), "commands.worldborder.set.immediate")
				case "cancel", "early_cancel":
					m.action(1)
					m.frames(16)
					m.state(lane+"-canceled", "dirt")
					if len(m.stages) < 2 || m.stages[0] != 0 || slices.Index(m.stages, 0xff) != len(m.stages)-1 || len(m.changes) != 0 {
						t.Errorf("expected crack clear without breaking")
					}
					m.stages = nil
				default:
					reach("0")
					if lane == "distant_cancel" {
						m.action(1)
					} else {
						m.action(2)
					}
					m.state(lane+"-distant", "dirt")
					if slices.Contains(m.stages, 0xff) || len(m.changes) != 0 {
						t.Errorf("%s premature clear or break", lane)
					}
					reach("4.5")
				}
				m.action(2)
				m.state(lane+"-finish", "air")
				if len(m.stages) == 0 || slices.Index(m.stages, 0xff) != len(m.stages)-1 || !slices.Equal(m.changes, []world.Block{world.Air}) {
					t.Errorf("%s expected clear and air update", lane)
				}
			}
			m.expectAge(age)
		})
	}
}

func (m *miningProbe) initClock() {
	t := m.t
	t.Helper()
	movingBorderReply(t, m.command("scoreboard objectives add DigClock minecraft.custom:minecraft.play_time"), "commands.scoreboard.objectives.add.success")
	movingBorderReply(t, m.command("scoreboard players set @s DigClock 0"), "commands.scoreboard.players.set.success.single")
}

func (m *miningProbe) frames(n int32) {
	t := m.t
	t.Helper()
	frame := func() int32 {
		return readEndReturnInteger(t, m.movingBorderDriver, "scoreboard players get @s DigClock", "commands.scoreboard.players.get.success")
	}
	until := frame() + n
	deadline := time.Now().Add(10 * time.Second)
	for frame() < until {
		if time.Now().After(deadline) {
			t.Fatal("mining player clock stalled")
		}
	}
}
