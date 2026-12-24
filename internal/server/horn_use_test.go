package server

import (
	"mc-go/internal/world"
	"testing"
)

func TestHornPlayerFrames(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "HornFrames")
	sess.active.Store(true)
	s.clock.setFrozen(true)
	st := ItemStack{ID: world.ItemIDs["goat_horn"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: .6, Group: "demo:horn"}}
	sess.setStack(slotOffhand, st)
	s.useGoatHorn(sess, st, 1)
	if sess.useFlags != 3 || sess.usingItemID != st.ID || sess.hornUseRemaining != 140 {
		t.Fatal("offhand use did not start")
	}
	checkCooldownReceipts(t, sess, cooldownReceipt{"demo:horn", 140})
	for range 139 {
		s.playerTick()
	}
	if sess.hornUseRemaining != 1 || sess.useFlags != 3 || sess.cooldownReady("demo:horn") {
		t.Fatal("horn finished too soon")
	}
	checkCooldownReceipts(t, sess)
	s.playerTick()
	if sess.hornUseRemaining != 0 || sess.useFlags != 2 || sess.usingItemID != 0 || sess.cooldownReady("demo:horn") {
		t.Fatal("horn did not finish with a replacement timer")
	}
	checkCooldownReceipts(t, sess, cooldownReceipt{"demo:horn", 12})
	for range 10 {
		s.playerTick()
	}
	checkCooldownReceipts(t, sess)
	s.playerTick()
	checkCooldownReceipts(t, sess, cooldownReceipt{"demo:horn", 0})
	if !sess.cooldownReady("demo:horn") {
		t.Fatal("timer still active")
	}
}

func TestHornInterrupted(t *testing.T) {
	s := simulationTestServer(t)
	sess := entityViewer(t, s, 776, "HornRelease")
	sess.active.Store(true)
	st := ItemStack{ID: world.ItemIDs["goat_horn"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: .4}}
	sess.setStack(slotOffhand, st)
	s.useGoatHorn(sess, st, 1)
	for range 4 {
		s.playerTick()
	}
	sess.setStack(slotOffhand, ItemStack{})
	s.playerTick()
	if sess.hornUseRemaining != 0 || sess.useFlags != 2 || sess.usingItemID != 0 {
		t.Fatal("clearing offhand did not end use")
	}
	for range 134 {
		s.playerTick()
	}
	if sess.cooldownReady("goat_horn") {
		t.Fatal("interruption canceled the initial cooldown")
	}
	s.playerTick()
	checkCooldownReceipts(t, sess, cooldownReceipt{"minecraft:goat_horn", 140}, cooldownReceipt{"minecraft:goat_horn", 0})
	if !sess.cooldownReady("goat_horn") {
		t.Fatal("canceled use installed a second timer")
	}
}
