//go:build blackbox

package blackbox

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestAnimalLoveStateParity(t *testing.T) {
	const user = "LoveReader"
	tg := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0"}, map[string]string{"ops.json": opsJSONFor(user)}, nil)
	defer tg.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			d := joinBoatViewer(t, ctx, host.addr, user, 8.5)
			movingBorderReply(t, d.command("tick freeze"), "commands.tick.status.frozen")
			start := d.age()
			spawn := func(i int, kind, fields string) int32 {
				t.Helper()
				x := float64(3*i) + .5
				if err := d.client.Command(fmt.Sprintf(`summon minecraft:%s %g -60 9.5 {Tags:["love%d"],PersistenceRequired:1b,Silent:1b,%s}`, kind, x, i, fields)); err != nil {
					t.Fatal(err)
				}
				return waitEntityAtBB(t, d.client, kind, x, -60, 9.5)
			}
			// Disabled AI still consumes age and breeding time. Babies and
			// adults on cooldown clear a loaded positive timer on their next tick.
			cause := []int32{1, -2, 3, -4}
			adult := spawn(0, "cow", "InLove:3,LoveCause:[I;1,-2,3,-4],NoAI:1b")
			baby := spawn(1, "pig", "InLove:5,Age:-20,LoveCause:[I;1,-2,3,-4]")
			cooling := spawn(2, "camel", "InLove:5,Age:20")
			zero := spawn(3, "chicken", "InLove:0,LoveCause:[I;0,0,0,0]")
			hurt := spawn(4, "cow", "InLove:400,LoveCause:[I;1,-2,3,-4]")
			editing := spawn(5, "pig", "InLove:600,LoveCause:[I;1,-2,3,-4],NoAI:1b")
			negative := spawn(6, "camel", "InLove:-10,NoAI:1b")
			noAI := spawn(7, "pig", "InLove:6,Age:1,NoAI:1b,LoveCause:[1,-2,3,-4]")
			lastTick := spawn(8, "pig", "InLove:6,Age:1")
			nonAnimal := spawn(9, "villager", "NoAI:1b,InLove:5,LoveCause:[I;1,-2,3,-4]")
			check := func(id, ticks int32, words []int32) {
				t.Helper()
				checkAnimalLove(t, d.query(id, nil), ticks, words)
			}
			check(adult, 3, cause)
			check(baby, 5, cause)
			check(cooling, 5, nil)
			check(zero, 0, []int32{0, 0, 0, 0})
			check(hurt, 400, cause)
			check(editing, 600, cause)
			check(negative, -10, nil)
			check(noAI, 6, cause)
			check(lastTick, 6, nil)
			if tag := d.query(nonAnimal, nil); tag["InLove"] != nil || tag["LoveCause"] != nil {
				t.Fatal("villager acquired animal breeding data")
			}
			d.command("damage @e[tag=love4,limit=1] 1")
			post := d.query(hurt, nil)
			if post["Health"] != float32(9) {
				t.Fatalf("cow health after damage: %v", post["Health"])
			}
			checkAnimalLove(t, post, 0, cause)
			d.expectAge(start)
			d.step(start, 1)
			check(adult, 2, cause)
			for id, want := range map[int32]int32{noAI: 5, lastTick: 0} {
				state := d.query(id, nil)
				if state["Age"] != int32(0) || state["InLove"] != want {
					t.Fatalf("last cooldown tick entity %d: age=%v, timer=%v, want 0 and %d", id, state["Age"], state["InLove"], want)
				}
			}
			check(baby, 0, cause)
			check(cooling, 0, nil)
			check(hurt, 0, cause)
			check(editing, 599, cause)
			check(negative, -10, nil)
			const sel = "@e[tag=love5,limit=1]"
			d.command("data modify entity " + sel + " InLove set value 0")
			check(editing, 0, cause)
			d.command("data remove entity " + sel + " LoveCause")
			check(editing, 0, nil)
			d.command("data merge entity " + sel + " {InLove:16777217,LoveCause:[I;1,2,3]}")
			check(editing, 16777217, nil)
			d.expectAge(start + 1)
			d.step(start+1, 2)
			check(adult, 0, cause)
			check(editing, 16777215, nil)
			check(negative, -10, nil)
			d.command("data remove entity " + sel + " InLove")
			check(editing, 0, nil)
			for _, edit := range []struct {
				fields string
				ticks  int32
				words  []int32
			}{
				{"InLove:-3.9d,LoveCause:[B;1b,-2b,-128b,127b]", -4, []int32{1, -2, -128, 127}},
				{"InLove:2147483648L,LoveCause:[L;-1L,2147483649L,10L,4294967298L]", -2147483648, []int32{-1, -2147483647, 10, 2}},
				{"InLove:16777219L,LoveCause:[-3.9f,-2.1f,0.9f,3.5f]", 16777219, []int32{-3, -2, 0, 3}},
				{"InLove:-1.9f,LoveCause:[1b,2s,3,4.0f]", -2, []int32{1, 2, 3, 4}},
				{"InLove:987,LoveCause:[I;0,-7,42,25,111]", 987, []int32{0, -7, 42, 25}},
				{"InLove:5,LoveCause:[-5000000000.0d,-3.9d,3.2d,5000000000.0d]", 5, []int32{-2147483648, -3, 3, 2147483647}},
				{`InLove:6,LoveCause:[1,2,3,4,"5"]`, 6, nil},
				{`InLove:"bad",LoveCause:"00112233-4455-6677-8899-aabbccddeeff"`, 0, nil},
			} {
				d.command("data merge entity " + sel + " {" + edit.fields + "}")
				check(editing, edit.ticks, edit.words)
			}
			d.expectAge(start + 3)
		})
	}
}
