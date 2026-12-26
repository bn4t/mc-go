package blackbox

import (
	"context"
	"slices"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// TestDamageTypeHurtSoundParity pins Player.getHurtSound's dispatch
// through the damage_type's `effects` field: burning types all play
// entity.player.hurt_on_fire regardless of name, and thorns shares
// the plain hurt sound. The victim synthesizes the voice
// from the damage event, but receives the thorns secondary sound.
// Check the victim and the nearby listener separately.
func TestDamageTypeHurtSoundParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil,
		map[string]string{"ops.json": opsJSONFor("P", "Q")}, nil)
	defer targets.cleanup()
	t.Cleanup(func() { vanillaLogTail(t) })

	// type name -> expected entity.player.hurt_* registry id.
	cases := []struct {
		typ string
		snd int32
	}{
		{"generic", 1312},
		// hurt() runs playSecondaryHurtSound after the hurt voice:
		// thorns damage additionally broadcasts enchant.thorns.hit,
		// which lands last in the window.
		{"thorns", 1622},
		{"mob_attack", 1312},
		{"drown", 1313},
		{"freeze", 1314},
		{"in_fire", 1315},
		{"on_fire", 1315},
		{"lava", 1315},
		{"campfire", 1315},
		{"hot_floor", 1315},
		{"fireball", 1315},
		{"unattributed_fireball", 1315},
		{"sulfur_cube_hot", 1315},
		{"sweet_berry_bush", 1316},
	}

	// hurtSoundSet is every id a hurt can legitimately emit —
	// player hurt/death variants plus the thorns secondary sound.
	hurtSoundSet := map[int32]bool{
		1311: true, 1312: true, 1313: true, 1314: true,
		1315: true, 1316: true, 1622: true,
	}

	run := func(addr string) {
		ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
		defer cancel()
		p := compactSaveOpen(t, ctx, addr, 776, "P")
		defer p.Close()
		victim := &combatClock{t: t, peer: p}
		victim.freeze()
		q := compactSaveOpen(t, ctx, addr, 776, "Q")
		defer q.Close()
		observer := &combatClock{t: t, peer: q, age: victim.age}
		victim.command("gamemode survival P", "")
		victim.command("tp P 0 -60 0 0 0", "commands.teleport.success.location.single")
		observer.command("tp Q 1 -60 0 0 0", "commands.teleport.success.location.single")
		victim.command("scoreboard objectives add hurtTick minecraft.custom:minecraft.play_time", "commands.scoreboard.objectives.add.success")
		victim.waitForPlayerClock("hurtTick")
		observer.now()
		var heard [2][]int32
		for i, peer := range []*combatClock{victim, observer} {
			peer.observe = func(p conformance.Packet) {
				if p.ID == server.LatestVersion().IDs.PlaySound {
					id, err := protocol.NewPacketReader(p.Data).VarInt()
					if err != nil {
						t.Fatal(err)
					}
					if hurtSoundSet[id-1] {
						heard[i] = append(heard[i], id-1)
					}
				}
			}
		}
		for _, tc := range cases {
			// A loaded server can tick too slowly for a wall-clock delay.
			// Use the recipient's actual combat clock to separate hits.
			victim.waitPlayerFrames("hurtTick", 12)
			victim.command("damage P 1 minecraft:"+tc.typ, "commands.damage.success")
			victim.now()
			observer.now()
			var self []int32
			other := []int32{tc.snd}
			if tc.typ == "thorns" {
				self = []int32{tc.snd}
				other = []int32{1312, tc.snd}
			}
			if !slices.Equal(heard[0], self) || !slices.Equal(heard[1], other) {
				t.Errorf("%s /damage %s victim %v, observer %v, want %v and %v", addr, tc.typ, heard[0], heard[1], self, other)
			}
			heard = [2][]int32{}
		}
	}
	run(targets.vanilla)
	run(targets.mcgo)
}

// confirmMovePos answers a SyncPos packet the way a real client does —
// TeleportConfirmSB with the echoed confirm id, then a MovePosSB echo
// so the server actually adopts the teleported position (vanilla keeps
// the entity at its old spot for broadcast-range checks without it).
func confirmMovePos(data []byte, pw *protocol.Writer) {
	r := protocol.NewPacketReader(data)
	id, err := r.VarInt()
	if err != nil {
		return
	}
	var b protocol.Buffer
	b.VarInt(id)
	_ = pw.WritePacket(server.IDPlayTeleportConfirmSB, b.Bytes())
	x, _ := r.Double()
	y, _ := r.Double()
	z, _ := r.Double()
	var mb protocol.Buffer
	mb.Double(x)
	mb.Double(y)
	mb.Double(z)
	mb.Byte(0)
	_ = pw.WritePacket(server.IDPlayMovePosSB, mb.Bytes())
}
