//go:build blackbox

package blackbox

import (
	"context"
	"reflect"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSleepingPlayerNativeSaveParity(t *testing.T) {
	withEffectiveSpawnServers(t, func(t *testing.T, addr, world string, save func() error) {
		ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
		defer cancel()
		peer := compactSaveOpen(t, ctx, addr, 776, effectiveDriverName)
		d := movingBorderDriver{t: t, ctx: ctx, client: peer}
		command := func(cmd, receipt string) {
			t.Helper()
			movingBorderReply(t, d.command(cmd), receipt)
		}
		readSave := func() map[string]any {
			t.Helper()
			if save == nil {
				command("save-all flush", "commands.save.success")
			} else if err := save(); err != nil {
				t.Fatal(err)
			}
			return readPlayerSaveNBT(t, world, effectiveDriverName)
		}
		awake := readSave()
		if _, present := awake["sleeping_pos"]; present || awake["SleepTimer"] != int16(0) {
			t.Fatalf("awake file has sleeping_pos=%#v and SleepTimer=%#v", awake["sleeping_pos"], awake["SleepTimer"])
		}

		command("gamerule minecraft:spawn_mobs false", "commands.gamerule.set")
		command("gamerule minecraft:players_sleeping_percentage 101", "commands.gamerule.set")
		command("setblock 10 -60 10 minecraft:red_bed[part=foot,facing=south,occupied=false]", "commands.setblock.success")
		command("setblock 10 -60 11 minecraft:red_bed[part=head,facing=south,occupied=false]", "commands.setblock.success")
		command("time set 13000", "commands.time.set.absolute")
		command("tp @s 10.5 -60 9.5", "commands.teleport.success.location.single")

		const seq = 73
		var use protocol.Buffer
		use.VarInt(0)
		use.Position(10, -60, 10)
		use.VarInt(1)
		use.Float(.5)
		use.Float(1)
		use.Float(.5)
		use.Bool(false)
		use.Bool(false)
		use.VarInt(seq)
		mixedSend(t, peer, server.IDPlayUseItemOnSB, use.Bytes())
		mixedWait(t, peer, func(p conformance.Packet) bool {
			if p.ID != server.IDPlayBlockChangedAck {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			got, err := r.VarInt()
			return err == nil && got == seq && r.Remaining() == 0
		})

		startAge := d.age()
		for d.age() < startAge+105 {
			select {
			case <-ctx.Done():
				t.Fatal("world age did not advance through the sleep window")
			case <-time.After(200 * time.Millisecond):
			}
		}
		const marker = "sleep-save-rested"
		var rested bool
		for _, p := range d.command(`execute if data entity @s {SleepTimer:100s,sleeping_pos:[I;10,-60,11]} if block 10 -60 11 minecraft:red_bed[occupied=true] run tellraw @s "` + marker + `"`) {
			rested = rested || compactSaveLiteralToken(p, marker)
		}
		if !rested {
			t.Fatal("missing live 100-tick sleep and occupied bed receipt")
		}
		asleep := readSave()
		if got := asleep["SleepTimer"]; got != int16(100) {
			t.Errorf("asleep SleepTimer = %#v (%T), want short(100)", got, got)
		}
		if got, want := asleep["sleeping_pos"], []int32{10, -60, 11}; !reflect.DeepEqual(got, want) {
			t.Errorf("asleep sleeping_pos = %#v, want %#v", got, want)
		}
	})
}
