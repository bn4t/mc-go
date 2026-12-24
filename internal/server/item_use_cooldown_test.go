package server

import (
	"fmt"
	"math"
	"mc-go/internal/protocol"
	"mc-go/internal/world"
	"testing"
)

func TestUseCooldownPatch(t *testing.T) {
	s := New("unused")
	defer s.Stop()
	for _, tc := range []struct {
		token, raw string
		patch      UseCooldownPatch
		ticks      int32
	}{
		{"egg[use_cooldown={seconds:0.001f}]", "01a40801001a3a83126f00", UseCooldownPatch{Seconds: .001}, 0},
		{"egg[use_cooldown={seconds:0.0499f}]", "01a40801001a3d4c63f100", UseCooldownPatch{Seconds: .0499}, 0},
		{"egg[use_cooldown={seconds:0.05f}]", "01a40801001a3d4ccccd00", UseCooldownPatch{Seconds: .05}, 1},
		{"egg[use_cooldown={seconds:0.075f}]", "01a40801001a3d99999a00", UseCooldownPatch{Seconds: .075}, 1},
		{"egg[minecraft:use_cooldown={seconds:0.251f,cooldown_group:'jam'}]", "01a40801001a3e808312010d6d696e6563726166743a6a616d", UseCooldownPatch{Seconds: .251, Group: "minecraft:jam"}, 5},
		{"ender_pearl[use_cooldown={seconds:1f}]", "01f8080000", UseCooldownPatch{}, 20},
		{"ender_pearl[!minecraft:use_cooldown]", "01f80800011a", UseCooldownPatch{Removed: true}, -1},
		{"egg[!use_cooldown]", "01a4080000", UseCooldownPatch{}, -1},
		{"wind_charge[use_cooldown={seconds:0.5f,cooldown_group:'wind_charge'}]", "01e10901001a3f00000001156d696e6563726166743a77696e645f636861726765", UseCooldownPatch{Seconds: .5, Group: "minecraft:wind_charge"}, 10},
		{"wind_charge[use_cooldown={seconds:0.5f}]", "01e1090000", UseCooldownPatch{}, 10},
		{"goat_horn[use_cooldown={seconds:0.4f,cooldown_group:'cue:short'}]", "01e70a01001a3ecccccd01096375653a73686f7274", UseCooldownPatch{Seconds: .4, Group: "cue:short"}, 8},
		{"goat_horn[!use_cooldown]", "01e70a0000", UseCooldownPatch{}, -1},
	} {
		t.Run(tc.token, func(t *testing.T) {
			it, _, ok := s.parseItemStack([]string{tc.token}, 1)
			if !ok || it.UseCooldown != tc.patch {
				t.Fatalf("got %+v valid=%t want %+v", it.UseCooldown, ok, tc.patch)
			}
			name, _ := world.ItemName(it.ID)
			if n, set := it.cooldownTicks(name); set != (tc.ticks >= 0) || set && n != tc.ticks {
				t.Errorf("ticks %d set %t", n, set)
			}
			var b protocol.Buffer
			writeSlot(&b, it)
			if got := fmt.Sprintf("%x", b.Bytes()); got != tc.raw {
				t.Fatalf("wire %s want %s", got, tc.raw)
			}
			r := protocol.NewPacketReader(b.Bytes())
			if got, err := readSlot(r); err != nil || r.Remaining() != 0 || got != it {
				t.Fatalf("slot %+v err %v", got.UseCooldown, err)
			}
			if got := itemFromNBT(itemNBT(it)); got != it {
				t.Fatalf("native %+v round trip from %v", got.UseCooldown, itemNBT(it))
			}
			plain := ItemStack{ID: it.ID, Count: 1}
			if !it.Stackable(it) || it.Stackable(plain) != (tc.patch == (UseCooldownPatch{})) {
				t.Error("stack identity lost")
			}
		})
	}
	if ticks, ok := (ItemStack{UseCooldown: UseCooldownPatch{Seconds: 1e38}}).cooldownTicks("egg"); !ok || ticks != math.MaxInt32 {
		t.Fatalf("long duration %d, %t", ticks, ok)
	}
	for _, v := range []string{"{}", "{seconds:-1}", "{seconds:0}", "{seconds:'1'}", "{seconds:1,cooldown_group:'BAD'}"} {
		if _, _, ok := s.parseItemStack([]string{"egg[use_cooldown=" + v + "]"}, 1); ok {
			t.Fatalf("accepted %q", v)
		}
	}
}

func TestUseCooldownCreativeSlot(t *testing.T) {
	s := New("unused")
	defer s.Stop()
	for _, number := range []int32{775, 776} {
		profile, _ := javaProfileFor(number)
		p := slotTestSession(profile)
		p.server = s
		for _, want := range []ItemStack{
			{ID: world.ItemIDs["egg"], Count: 4, UseCooldown: UseCooldownPatch{Seconds: 1.5, Group: "suite:test"}},
			{ID: world.ItemIDs["ender_pearl"], Count: 3, UseCooldown: UseCooldownPatch{Removed: true}},
			{ID: world.ItemIDs["chorus_fruit"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: .2}},
		} {
			var b protocol.Buffer
			b.Short(36)
			b.Raw(untrustedSlotForTest(t, profile, want))
			s.handleCreativeSlot(p, protocol.Packet{ID: IDPlayCreativeSlotSB, Data: b.Bytes()})
			if got := p.stackAt(36); got != want {
				t.Fatalf("%d slot %+v want %+v", number, got.UseCooldown, want.UseCooldown)
			}
		}
	}
}

func TestUseCooldownSharedKey(t *testing.T) {
	s := simulationTestServer(t)
	p := entityViewer(t, s, 776, "GroupTimer")
	egg := ItemStack{ID: world.ItemIDs["egg"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: .1, Group: "minecraft:snowball"}}
	s.applyUseCooldown(p, egg, "egg")
	if p.cooldownReady("snowball") || p.cooldownReady("minecraft:snowball") || !p.cooldownReady("egg") {
		t.Fatal("cooldown identity mismatch")
	}
	p.tickCooldowns()
	if p.cooldownReady("snowball") {
		t.Fatal("expired one frame early")
	}
	p.tickCooldowns()
	if !p.cooldownReady("snowball") {
		t.Fatal("stale timer")
	}
	checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:snowball", 2}, cooldownReceipt{"minecraft:snowball", 0})
	egg.UseCooldown = UseCooldownPatch{Seconds: .01}
	s.applyUseCooldown(p, egg, "egg")
	p.tickCooldowns()
	checkCooldownReceipts(t, p, cooldownReceipt{"minecraft:egg", 0}, cooldownReceipt{"minecraft:egg", 0})
}

func TestUseCooldownChecksum(t *testing.T) {
	for _, tc := range []struct {
		seconds float32
		group   string
		sum     int32
	}{
		{.251, "minecraft:jam", 978412408},
		{.001, "", -1923388253},
		{.5, "", -818046427},
		{.4, "suite:test", 496422780},
		{1.5, "suite:test", -1318806132},
		{.5, "minecraft:wind_charge", -576510849},
		{1, "", 978556113},
		{.1, "minecraft:", 1481580567},
	} {
		it := ItemStack{ID: world.ItemIDs["egg"], Count: 1, UseCooldown: UseCooldownPatch{Seconds: tc.seconds, Group: tc.group}}
		check := hashedSlotPrediction{present: true, id: it.ID, count: it.Count, hasPatch: true, checksums: []slotComponentChecksum{{compUseCooldown, uint32(tc.sum)}}}
		if !check.matches(it) {
			t.Errorf("prediction rejected %+v", it.UseCooldown)
		}
		it.UseCooldown.Seconds = math.Nextafter32(tc.seconds, 2)
		if check.matches(it) {
			t.Errorf("prediction accepted changed seconds %+v", it.UseCooldown)
		}
	}
}
