package server

import (
	"bytes"
	"testing"
	"time"

	"mc-go/internal/protocol"
)

func TestKnockbackMotionPacket(t *testing.T) {
	s := New("unused")
	s.GameMode = GameModeSurvival
	ca, pra, _ := joinPlay(t, s, "Alice")
	defer ca.Close()
	drainJoinBurst(t, pra)
	cb, prb, _ := joinPlay(t, s, "Bob")
	defer cb.Close()
	drainJoinBurst(t, prb)
	drainToQuiet(t, prb)
	alice := s.findSessionByName("Alice")
	bob := s.findSessionByName("Bob")
	bob.setPos(4, -60, 2, -90, 0, true)
	alice.setPos(6, -60, 2, 0, 0, true)
	bob.attackTicker = 200
	bob.sprinting = true
	s.handleAttack(bob, attackPacket(t, alice.entityID.Load()))
	// A fully charged sprint hit combines the base and sprint impulses
	// along +X. Initial health metadata for either player is unrelated.
	wantMotion := encodeEntityMotion(alice.entityID.Load(), .7, .4, 0)
	var flags protocol.Buffer
	flags.VarInt(bob.entityID.Load())
	flags.Raw([]byte{0, 0, 0, 0xff})
	pra.SetDeadline(time.Now().Add(5 * time.Second))
	var sawMotion, sawReset bool
	for !sawMotion || !sawReset {
		p, err := pra.ReadPacket()
		if err != nil {
			t.Fatalf("motion=%t sprint reset=%t: %v", sawMotion, sawReset, err)
		}
		switch p.ID {
		case IDPlayEntityMotion:
			if bytes.Equal(p.Data, wantMotion) {
				sawMotion = true
			}
		case IDPlayEntityMetadata:
			if bytes.Equal(p.Data, flags.Bytes()) {
				sawReset = true
			}
		}
	}
	if bob.sprinting {
		t.Fatal("attacker still sprinting after sprint hit")
	}
}
