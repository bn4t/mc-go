package server

import (
	"bytes"
	"testing"

	"mc-go/internal/protocol"
	"mc-go/internal/world"
)

func TestGlideTrackerTransitions(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "Soar")
	sess.active.Store(true)
	sess.setMode(GameModeSurvival)
	sess.setPos(.5, 160, .5, 0, 0, false)
	flags := func(flying bool, pending bool) {
		t.Helper()
		if sess.fallFlying != flying || sess.sharedFlagsDirty != pending || ((sess.sharedFlags.Load()&0x80) != 0) != flying {
			t.Fatalf("gliding %t dirty %t flags %x, want active %t dirty %t", sess.fallFlying, sess.sharedFlagsDirty, sess.sharedFlags.Load(), flying, pending)
		}
	}
	check := func(want ...byte) {
		t.Helper()
		var packets [][]byte
		for len(sess.sendCh) > 0 {
			p := materializeOutboundPacket(t, sess, <-sess.sendCh)
			if p.id == IDPlayEntityMetadata {
				packets = append(packets, p.data)
			}
		}
		if len(want) == 0 && len(packets) == 0 {
			return
		}
		var b protocol.Buffer
		b.VarInt(sess.entityID.Load())
		b.Raw(want)
		b.Byte(255)
		if len(packets) != 1 || !bytes.Equal(packets[0], b.Bytes()) {
			t.Fatalf("metadata %x, want entries %x", packets, want)
		}
	}
	s.tryStartFallFlying(sess)
	flags(false, true)
	check()
	s.poseFlush(sess)
	check(0, 0, 0)
	sess.inv[slotArmorStart+1] = ItemStack{ID: world.ItemIDs["elytra"], Count: 1}
	s.tryStartFallFlying(sess)
	flags(true, true)
	s.tryStartFallFlying(sess)
	flags(false, true)
	check()
	s.poseFlush(sess)
	check(0, 0, 0)
	s.tryStartFallFlying(sess)
	s.poseFlush(sess)
	check(0, 0, 128)
	s.updatePlayerPose(sess)
	s.poseFlush(sess)
	check(6, 20, 1)
	sess.inv[slotArmorStart+1].Damage = 431
	s.playerTickOwned()
	flags(false, true)
	check()
	s.poseFlush(sess)
	check(0, 0, 0, 6, 20, 0)
	flags(false, false)
}
