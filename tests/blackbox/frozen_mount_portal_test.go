package blackbox

import (
	"encoding/binary"
	"fmt"
	"mc-go/internal/server"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFrozenMountedPortalCooldownParity(t *testing.T) {
	files := map[string]string{"ops.json": opsJSONFor("FM_Observer")}
	dir := t.TempDir()
	body := ""
	for _, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
		for _, field := range []string{"Age", "Fire", "PortalCooldown", "Pos", "UUID"} {
			body += fmt.Sprintf("data modify storage fm:probe %s%s set from entity @e[tag=FM%s,limit=1] %s\n", tag, field, tag, field)
		}
	}
	for _, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
		body += fmt.Sprintf("execute store result storage fm:probe %sScale double 0.001 run attribute @e[tag=FM%s,limit=1] minecraft:scale get 1000\nexecute at @e[tag=FM%s,limit=1] run summon marker ~ ~ ~ {Tags:[FMAtomicMarker]}\ndata modify storage fm:probe %sLive set from entity @e[tag=FMAtomicMarker,limit=1] Pos\nkill @e[tag=FMAtomicMarker]\n", tag, tag, tag, tag)
	}
	for _, tag := range []string{"Root", "Child", "Free"} {
		body += fmt.Sprintf("execute at @e[tag=FM%s,limit=1] positioned ~1 ~0.25 ~ store success storage fm:probe %sWide byte 1 if entity @e[tag=FM%s,dx=0,dy=0,dz=0]\n", tag, tag, tag)
	}
	body += "execute store result storage fm:probe observer int 1 run scoreboard players get FM_Observer BBPlayerTick\nexecute store result storage fm:probe playerA int 1 run scoreboard players get FM_A BBPlayerTick\nexecute store result storage fm:probe playerB int 1 run scoreboard players get FM_B BBPlayerTick\nexecute store result storage fm:probe world long 1 run time query gametime\nsay FM_SNAPSHOT\n"
	for p, b := range map[string]string{"pack.mcmeta": `{"pack":{"description":"frozen bodies","min_format":107,"max_format":107}}`, "data/fm/function/snapshot.mcfunction": body} {
		rel := "datapacks/fm/" + p
		files["world/"+rel] = b
		loc := filepath.Join(dir, rel)
		if e := os.MkdirAll(filepath.Dir(loc), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(loc, []byte(b), 0644); e != nil {
			t.Fatal(e)
		}
	}
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "command-spam-threshold-seconds": "0"}, files, func(s *server.Server) { s.WorldDir = dir })
	defer targets.cleanup()
	run := func(addr string) {
		c, pr, pw, _ := joinPlayEid(t, addr, "FM_Observer")
		defer c.Close()
		awaitPlayReadyBlackbox(t, addr, c, pr, pw)
		sink := fmConfirmOnlySink(pr, pw)
		trace := newFrozenMountTrace(t)
		fold, links := trace.fold, trace.links
		seq := 0
		cmd := func(s string) []string {
			seq++
			tag := fmt.Sprintf("FM_RECEIPT%d", seq)
			sendCommand(t, pw, s)
			sendCommand(t, pw, "say "+tag)
			lines := fold(waitForExactSayBB(t, sink, tag, 30*time.Second))
			if strings.HasPrefix(s, "ride ") {
				for _, line := range lines {
					key, _, ok := componentArgs(line)
					if ok {
						t.Logf("ACTION %s => %s %s", s, key, chatTextPieces(line))
					}
				}
			}
			return lines
		}
		ca, pra, pwa, actorA := joinPlayEid(t, addr, "FM_A")
		defer ca.Close()
		awaitPlayReadyBlackbox(t, addr, ca, pra, pwa)
		sinkA := fmConfirmOnlySink(pra, pwa)
		_ = sinkA
		c2, pr2, pw2, actorB := joinPlayEid(t, addr, "FM_B")
		defer c2.Close()
		awaitPlayReadyBlackbox(t, addr, c2, pr2, pw2)
		// Keep B's reader draining throughout owner-frame waits.
		sink2 := fmConfirmOnlySink(pr2, pw2)
		_ = sink2
		cmd("tick freeze")
		cmd("tp FM_Observer 0.5 162 -4.5")
		cmd("tp FM_A 0.5 162 0.5")
		cmd("tp FM_B 1.5 162 0.5")
		setupPlayerTickBarrierBB(t, pw)
		observed := map[string]frozenMountSpawn{}
		for i, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
			typ := "cow"
			if tag == "Root" || tag == "Free" || tag == "Child" {
				typ = "camel"
			}
			trace.fresh = nil
			cmd(fmt.Sprintf("summon %s %d.5 162 0.5 {Tags:[FM%s],NoAI:1b,NoGravity:1b,Invulnerable:1b,Silent:1b,Age:10000,Fire:10000s,PortalCooldown:10000}", typ, i*3, tag))
			for _, e := range trace.fresh {
				if e.typ == mustEType(t, typ) {
					observed[tag] = e
				}
			}
			e, ok := observed[tag]
			if !ok {
				t.Fatal("actual body spawn absent", tag)
			}
			trace.observeSummon(e, tag)
			u := e.uuid
			n := fmt.Sprintf("UUID:[I;%d,%d,%d,%d]", int32(binary.BigEndian.Uint32(u[0:4])), int32(binary.BigEndian.Uint32(u[4:8])), int32(binary.BigEndian.Uint32(u[8:12])), int32(binary.BigEndian.Uint32(u[12:16])))
			if !structureSaidBB(cmd("execute if entity @e[tag=FM"+tag+",limit=1,nbt={"+n+"}] run say FM_ID"), "FM_ID") {
				t.Fatal("body UUID mismatch", tag)
			}
		}
		sel := func(tag string) string { return "@e[tag=FM" + tag + ",limit=1]" }
		cmd("ride " + sel("NPCChild") + " mount " + sel("NPCRoot"))
		snap := func(label string) frozenMountSnapshot {
			out := readFrozenMountSnapshot(t, cmd, label)
			t.Logf("%s %s scalars%v positions%v links%v", addr, label, out.nums, out.positions, links)
			return out
		}
		frames := func(label string) {
			waitPlayerTicksBB(t, pw, func(tag string) []string { return fold(waitForExactSayBB(t, sink, tag, 30*time.Second)) }, label, 30)
		}
		checkLinks := func(root, child []int32) {
			for attempt := 0; attempt < 8; attempt++ {
				cmd("say FM_LINK_BARRIER")
				if fmt.Sprint(links[observed["Root"].eid]) == fmt.Sprint(root) && fmt.Sprint(links[observed["Child"].eid]) == fmt.Sprint(child) && fmt.Sprint(links[observed["NPCRoot"].eid]) == fmt.Sprint([]int32{observed["NPCChild"].eid}) {
					return
				}

				for _, player := range []string{"FM_A", "FM_B"} {
					for _, line := range cmd("data get entity " + player + " Pos") {
						if strings.Contains(line, "data.entity.query") {
							t.Logf("OBSERVER_POS %s %s", player, chatTextPieces(line))
						}
					}
				}
				t.Logf("WAIT root%v child%v want%v/%v authoritativeA%t B%t", links[observed["Root"].eid], links[observed["Child"].eid], root, child, structureSaidBB(cmd("execute as FM_A on vehicle run say FM_A_VEH"), "FM_A_VEH"), structureSaidBB(cmd("execute as FM_B on vehicle run say FM_B_VEH"), "FM_B_VEH"))
				frames(fmt.Sprintf("link%d_%d", seq, attempt))
			}
			t.Fatalf("ordered links root%v child%v want%v/%v", links[observed["Root"].eid], links[observed["Child"].eid], root, child)
		}
		window := func(label string, ticking ...string) frozenMountSnapshot {
			trace.phase = label
			a := snap(label + "Before")
			frames(label)
			b := snap(label + "After")
			d := b.nums["playerA"] - a.nums["playerA"]
			if d < 30 || b.nums["observer"]-a.nums["observer"] != d || b.nums["playerB"]-a.nums["playerB"] != d || b.nums["world"] != a.nums["world"] {
				t.Fatal("owner/world receipt invalid")
			}
			for _, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
				want := 0.0
				for _, yes := range ticking {
					if tag == yes {
						want = -d
					}
				}
				for _, f := range []string{"PortalCooldown"} {
					got := b.nums[tag+f] - a.nums[tag+f]
					if got != want {
						t.Errorf("%s %s %s delta%g want%g in%g ownerframes", addr, label, tag+f, got, want, d)
					}
				}
			}
			if label == "npcSiblingScale" && (b.positions["ChildLive"] != a.positions["ChildLive"] || b.positions["ChildPos"] != a.positions["ChildPos"]) {
				t.Errorf("riding callback changed anchor before%v/%v after%v/%v", a.positions["ChildLive"], a.positions["ChildPos"], b.positions["ChildLive"], b.positions["ChildPos"])
			}
			return b
		}
		checkLinks(nil, nil)
		window("unmounted")
		cmd("ride FM_A mount " + sel("Root"))
		checkLinks([]int32{actorA}, nil)
		window("directOne", "Root")
		cmd("ride FM_B mount " + sel("Root"))
		checkLinks([]int32{actorA, actorB}, nil)
		window("directTwo", "Root")
		trace.phase = "scaleCommand"
		cmd("attribute " + sel("Root") + " minecraft:scale base set 1.5")
		cmd("attribute " + sel("Free") + " minecraft:scale base set 1.5")
		b := window("directScale", "Root")
		if b.nums["RootScale"] != 1.5 || b.nums["FreeScale"] != 1.5 {
			t.Fatal("effective scale receipt absent")
		}
		if b.positions["RootLive"][1] != 161.40625 || b.positions["RootPos"] != b.positions["RootLive"] {
			t.Errorf("mounted live resize missing %v/%v", b.positions["RootLive"], b.positions["RootPos"])
		}
		if b.positions["FreeLive"][1] != 162 || b.nums["FreeWide"] != 0 {
			t.Error("unmounted pending scale consumed")
		}
		if b.nums["RootWide"] != 1 {
			t.Error("mounted scale box not refreshed")
		}
		cmd("ride FM_A dismount")
		cmd("ride FM_B dismount")
		checkLinks(nil, nil)
		window("unlinked")
		cmd("ride " + sel("Child") + " mount " + sel("Root"))
		cmd("ride FM_A mount " + sel("Child"))
		checkLinks([]int32{observed["Child"].eid}, []int32{actorA})
		window("indirectOne", "Root", "Child")
		cmd("ride FM_B mount " + sel("Child"))
		checkLinks([]int32{observed["Child"].eid}, []int32{actorA, actorB})
		window("indirectTwo", "Root", "Child")
		cmd("ride FM_A dismount")
		cmd("ride FM_B dismount")
		checkLinks([]int32{observed["Child"].eid}, nil)
		cmd("ride " + sel("Child") + " dismount")
		checkLinks(nil, nil)
		cmd("ride FM_A mount " + sel("Root"))
		checkLinks([]int32{actorA}, nil)
		cmd("ride " + sel("Child") + " mount " + sel("Root"))
		checkLinks([]int32{actorA, observed["Child"].eid}, nil)
		window("npcSibling", "Root", "Child")
		cmd("attribute " + sel("Child") + " minecraft:scale base set 1.5")
		b = window("npcSiblingScale", "Root", "Child")
		if b.nums["ChildScale"] != 1.5 {
			t.Fatal("child effective scale absent")
		}
		if b.nums["ChildWide"] != 1 {
			t.Error("NPC sibling scale callback absent")
		}
		trace.phase = "zeroAndRetrigger"
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:5}")
		cmd("data merge entity " + sel("Free") + " {PortalCooldown:5}")
		frames("cooldownZero")
		z0 := snap("zeroAfter")
		if z0.nums["RootPortalCooldown"] != 0 || z0.nums["FreePortalCooldown"] != 5 {
			t.Errorf("zero boundary root%g free%g", z0.nums["RootPortalCooldown"], z0.nums["FreePortalCooldown"])
		}
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:10000}")
		cmd("data merge entity " + sel("Free") + " {PortalCooldown:10000}")
		window("retriggerAfterMerge", "Root", "Child")
		trace.phase = "step8"
		a := snap("stepBefore")
		cmd("tick step 8")
		deadline := time.Now().Add(15 * time.Second)
		var z frozenMountSnapshot
		for time.Now().Before(deadline) {
			z = snap("stepPoll")
			d := z.nums["world"] - a.nums["world"]
			if d > 8 {
				t.Fatal("step overrun")
			}
			if d == 8 {
				break
			}
		}
		if z.nums["world"]-a.nums["world"] != 8 {
			t.Fatal("step8 missing")
		}
		d := z.nums["playerA"] - a.nums["playerA"]
		if z.nums["observer"]-a.nums["observer"] != d || z.nums["playerB"]-a.nums["playerB"] != d {
			t.Fatal("step owner clock mismatch")
		}
		for _, tag := range []string{"Root", "Child", "Free", "NPCRoot", "NPCChild"} {
			want := -8.0
			if tag == "Root" || tag == "Child" {
				want = -d
			}
			for _, f := range []string{"PortalCooldown"} {
				if got := z.nums[tag+f] - a.nums[tag+f]; got != want {
					t.Errorf("step8 %s delta%g want%g owner%g", tag+f, got, want, d)
				}
			}
		}

		trace.phase = "portalContact"
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:200}")
		cmd("setblock 0 161 0 minecraft:nether_portal[axis=x]")
		if !structureSaidBB(cmd("execute if block 0 161 0 minecraft:nether_portal[axis=x] run say FM_PORTAL_BLOCK"), "FM_PORTAL_BLOCK") {
			t.Fatal("portal block absent")
		}
		beforeContact := snap("contactBefore")
		frames("portalContact")
		afterContact := snap("contactAfter")
		t.Logf("PORTAL_CONTACT %s cooldown %g -> %g rootlive %v -> %v frames %g", addr, beforeContact.nums["RootPortalCooldown"], afterContact.nums["RootPortalCooldown"], beforeContact.positions["RootLive"], afterContact.positions["RootLive"], afterContact.nums["playerA"]-beforeContact.nums["playerA"])
		if beforeContact.nums["RootPortalCooldown"] <= 0 || afterContact.nums["RootPortalCooldown"] != 10 || beforeContact.positions["RootLive"] != afterContact.positions["RootLive"] {
			t.Errorf("first-player contact cooldown/live before %g %v after %g %v", beforeContact.nums["RootPortalCooldown"], beforeContact.positions["RootLive"], afterContact.nums["RootPortalCooldown"], afterContact.positions["RootLive"])
		}
		cmd("setblock 0 161 0 minecraft:air")
		if !structureSaidBB(cmd("execute if block 0 161 0 minecraft:air run say FM_NO_PORTAL"), "FM_NO_PORTAL") {
			t.Fatal("portal removal absent")
		}
		frames("exitPortal")
		exit := snap("contactExit")
		if exit.nums["RootPortalCooldown"] != 0 {
			t.Errorf("cooldown failed to drain after exit: %g", exit.nums["RootPortalCooldown"])
		}
		cmd("ride FM_A dismount")
		cmd("ride FM_A mount " + sel("Child"))
		checkLinks([]int32{observed["Child"].eid}, []int32{actorA})
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:1000}")
		cmd("setblock 0 161 0 minecraft:nether_portal[axis=x]")
		if !structureSaidBB(cmd("execute if block 0 161 0 minecraft:nether_portal[axis=x] run say FM_PORTAL_NPC_FIRST"), "FM_PORTAL_NPC_FIRST") {
			t.Fatal("second portal block absent")
		}
		npcFirst := snap("npcFirstContactBefore")
		frames("npcFirstContact")
		npcLast := snap("npcFirstContactAfter")
		t.Logf("NPC_FIRST_CONTACT %s cooldown %g -> %g live %v -> %v", addr, npcFirst.nums["RootPortalCooldown"], npcLast.nums["RootPortalCooldown"], npcFirst.positions["RootLive"], npcLast.positions["RootLive"])
		if npcFirst.nums["RootPortalCooldown"] <= 0 || npcLast.nums["RootPortalCooldown"] != 300 || npcFirst.positions["RootLive"] != npcLast.positions["RootLive"] {
			t.Errorf("first-NPC contact cooldown/live before %g %v after %g %v", npcFirst.nums["RootPortalCooldown"], npcFirst.positions["RootLive"], npcLast.nums["RootPortalCooldown"], npcLast.positions["RootLive"])
		}
		cmd("setblock 0 161 0 minecraft:air")
		cmd("setblock 1 161 0 minecraft:nether_portal[axis=x]")
		if !structureSaidBB(cmd("execute if block 1 161 0 minecraft:nether_portal[axis=x] run say FM_PORTAL_EDGE"), "FM_PORTAL_EDGE") {
			t.Fatal("edge portal absent")
		}
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:1000}")
		edge := snap("edgeBefore")
		frames("edgeContact")
		edgeEnd := snap("edgeAfter")
		t.Logf("EDGE_CONTACT %s cooldown %g -> %g live %v", addr, edge.nums["RootPortalCooldown"], edgeEnd.nums["RootPortalCooldown"], edge.positions["RootLive"])
		if edge.nums["RootPortalCooldown"] <= 0 || edgeEnd.nums["RootPortalCooldown"] != 300 {
			t.Errorf("overlap edge did not retrigger: %g -> %g", edge.nums["RootPortalCooldown"], edgeEnd.nums["RootPortalCooldown"])
		}
		cmd("setblock 1 161 0 minecraft:air")
		cmd("setblock 2 161 0 minecraft:nether_portal[axis=x]")
		if !structureSaidBB(cmd("execute if block 2 161 0 minecraft:nether_portal[axis=x] run say FM_PORTAL_OUTSIDE"), "FM_PORTAL_OUTSIDE") {
			t.Fatal("outside portal absent")
		}
		cmd("data merge entity " + sel("Root") + " {PortalCooldown:1000}")
		outside := snap("outsideBefore")
		frames("outsideContact")
		outsideEnd := snap("outsideAfter")
		elapsed := outsideEnd.nums["playerA"] - outside.nums["playerA"]
		if outsideEnd.nums["world"] != outside.nums["world"] || outsideEnd.nums["playerB"]-outside.nums["playerB"] != elapsed || outsideEnd.nums["observer"]-outside.nums["observer"] != elapsed || outsideEnd.nums["RootPortalCooldown"]-outside.nums["RootPortalCooldown"] != -elapsed {
			t.Errorf("outside contact unexpectedly rearmed: %g -> %g frames %g", outside.nums["RootPortalCooldown"], outsideEnd.nums["RootPortalCooldown"], elapsed)
		}

		trace.checkRoot(addr)
	}
	run(targets.vanilla)
	run(targets.mcgo)
}
