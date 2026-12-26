package blackbox

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Keep all evidence on the same connection, including packets arriving
// before a command's reply or during a check of the world clock.
type combatClock struct {
	t              *testing.T
	peer           *conformance.PlayClient
	age            int64
	observe        func(conformance.Packet)
	extra          []int32
	receiptTimeout time.Duration
}

func (c *combatClock) receiptBudget() time.Duration {
	if c.receiptTimeout > 0 {
		return c.receiptTimeout
	}
	return 10 * time.Second
}

// freezeAt waits for all requested columns in completed batches, including
// those already received at login. A summon receipt alone does not establish
// that the observer can see an entity in the destination chunk.
func (c *combatClock) freezeAt(view byte, x, y, z float64, needed map[[2]int32]bool) {
	c.t.Helper()
	c.extra = []int32{server.IDPlayChunkData, server.IDPlayChunkBatchDone, server.IDPlaySyncPos}
	var complete, synced bool
	c.observe = func(p conformance.Packet) {
		switch p.ID {
		case server.IDPlayChunkData:
			r := protocol.NewPacketReader(p.Data)
			cx, a := r.Int()
			cz, b := r.Int()
			if a != nil || b != nil {
				c.t.Fatal("short chunk coordinates")
			}
			delete(needed, [2]int32{cx, cz})
		case server.IDPlayChunkBatchDone:
			complete = len(needed) == 0
		case server.IDPlaySyncPos:
			synced = true
		}
	}
	for _, p := range c.peer.InitialPackets() {
		c.observe(p)
	}
	if err := c.peer.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(view)); err != nil {
		c.t.Fatal(err)
	}
	c.freeze()
	synced = false
	c.command(fmt.Sprintf("tp @s %g %g %g 0 0", x, y, z), "commands.teleport.success.location.single")
	deadline := time.Now().Add(20 * time.Second)
	for !complete || !synced {
		if time.Now().After(deadline) {
			c.t.Fatalf("missing columns %v, completed batch %v, position %v", needed, complete, synced)
		}
		if got := c.now(); got != c.age {
			c.t.Fatalf("time changed while loading columns: %d, want %d", got, c.age)
		}
	}
	if err := c.peer.Move(x, y, z, 0, 0, true); err != nil {
		c.t.Fatal(err)
	}
	c.extra = nil
	c.observe = nil
}

// waitForEntityTicks checks simulation admission after freezeAt has
// established client visibility. New entities in a column that starts
// ticking late can enter the tick list after more recent summons.
func (c *combatClock) waitForEntityTicks(columns ...[2]int32) {
	c.t.Helper()
	if len(columns) == 0 || c.observe != nil {
		c.t.Fatal("check ticking columns before observing test subjects")
	}
	paired := make([]bool, len(columns))
	ages := make([]float64, len(columns))
	itemType, _ := server.EntityTypeID("item")
	c.observe = func(p conformance.Packet) {
		if p.ID != server.IDPlaySpawnEntity {
			return
		}
		add, ok := fwDecodeSpawn(fwPkt{id: p.ID, data: p.Data})
		if !ok {
			c.t.Fatalf("bad clock spawn %x", p.Data)
		}
		if add.typ != itemType || add.y != -30 {
			return
		}
		for i, pos := range columns {
			if add.x == float64(pos[0]*16)+8.5 && add.z == float64(pos[1]*16)+8.5 {
				paired[i] = true
			}
		}
	}
	for i, pos := range columns {
		c.command(fmt.Sprintf(`summon item %.1f -30 %.1f {Tags:["bb_timer","bb_timer%d"],NoGravity:1b,PickupDelay:32767s,Item:{id:"minecraft:stone",count:1}}`, float64(pos[0]*16)+8.5, float64(pos[1]*16)+8.5, i), "commands.summon.success")
	}
	for range 60 {
		c.advance(1)
		all := true
		for i := range columns {
			a := c.command(fmt.Sprintf("data get entity @e[type=item,tag=bb_timer%d,limit=1]", i), "commands.data.entity.query")
			if len(a) != 2 {
				c.t.Fatalf("missing clock %d", i)
			}
			reader := snbtReader{s: mobKBComponentTextBB(a[1])}
			m, _ := reader.value().(map[string]any)
			age, ok := m["Age"].(float64)
			if !ok || reader.truncated || age < ages[i] || age > ages[i]+1 {
				c.t.Fatalf("invalid age in %v, got %v after %v", columns[i], age, ages[i])
			}
			all = all && paired[i] && age == ages[i]+1
			ages[i] = age
		}
		if all {
			c.observe = nil
			c.command("kill @e[type=item,tag=bb_timer]", "")
			c.command("execute if entity @e[type=item,tag=bb_timer]", "commands.execute.conditional.fail")
			c.t.Logf("ticking columns %v, ages %v", columns, ages)
			return
		}
	}
	c.t.Fatalf("missing ticking columns %v, paired %v ages %v", columns, paired, ages)
}

// Read a player score only after the server reports a successful query.
// A score that has not been created yet is different from a stored zero.
func (c *combatClock) playerScore(objective string) int64 {
	c.t.Helper()
	args := c.command("scoreboard players get @s "+objective, "commands.scoreboard.players.get.success")
	return c.playerScoreValue(objective, args)
}

func (c *combatClock) playerScoreValue(objective string, args []any) int64 {
	c.t.Helper()
	if len(args) >= 2 {
		if m, ok := args[1].(map[string]any); ok {
			if v, ok := m[""].(int32); ok {
				return int64(v)
			}
		}
		if v, err := strconv.ParseInt(mobKBComponentTextBB(args[1]), 10, 32); err == nil {
			return v
		}
	}
	c.t.Fatalf("missing score for %s in %v", objective, args)
	return 0
}

// waitPlayerFrames holds the world clock still while a tracker gets
// another pass. Observe every packet before and during the wait. The
// fixture must have installed a minecraft.custom:minecraft.play_time
// objective for this player before the action.
func (c *combatClock) waitPlayerFrames(objective string, n int64) {
	c.t.Helper()
	frame := func() int64 { return c.playerScore(objective) }
	deadline := time.Now().Add(c.receiptBudget())
	target := frame() + n
	for frame() < target {
		if time.Now().After(deadline) {
			c.t.Fatalf("player clock did not reach %d", target)
		}
	}
	if now := c.now(); now != c.age {
		c.t.Fatalf("world advanced during player frames to %d, want %d", now, c.age)
	}
}

func (c *combatClock) capture(command string) []conformance.Packet {
	c.t.Helper()
	ids := []int32{server.IDPlaySpawnEntity, server.IDPlayEntityMetadata, server.IDPlayEntityEvent, server.IDPlayRemoveEntity, server.IDPlayLevelEvent, server.IDPlaySetEquipment, server.IDPlayTakeItem, server.LatestVersion().IDs.PlaySound}

	frames := capturePlayCommandWithin(c.t, c.peer, command, c.receiptBudget(), append(ids, c.extra...)...)
	if c.observe != nil {
		for _, f := range frames {
			c.observe(f)
		}
	}
	return frames
}

// Creating the objective doesn't assign the first play_time score.
// Wait for the server to witness a player tick before querying its value.
func (c *combatClock) waitForPlayerClock(objective string) {
	c.t.Helper()
	marker := "clock-started-" + objective
	cmd := fmt.Sprintf(`execute if score @s %s matches 1.. run tellraw @s "%s"`, objective, marker)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, f := range c.capture(cmd) {
			if compactSaveLiteralToken(f, marker) {
				return
			}
		}
	}
	c.t.Fatalf("player clock %s did not start", objective)
}

func (c *combatClock) command(command, key string) []any {
	c.t.Helper()
	var result []any
	found := false
	for _, f := range c.capture(command) {
		if f.ID == server.IDPlaySystemChatCB && key != "" {
			k, args, ok := componentArgs(fmt.Sprintf("%#x:%s", f.ID, f.Data))
			if ok && k == key {
				found = true
				result = args
			}
		}
	}
	if key != "" && !found {
		c.t.Fatalf("missing %s after %s", key, command)
	}
	return result
}
func (c *combatClock) now() int64 {
	c.t.Helper()
	args := c.command("time query gametime", "commands.time.query.gametime")
	if len(args) != 1 {
		c.t.Fatalf("bad game time %v", args)
	}
	v, ok := args[0].(int64)
	if !ok {
		c.t.Fatalf("bad game time argument %#v", args[0])
	}
	return v
}
func (c *combatClock) freeze() {
	c.t.Helper()
	c.command("tick freeze", "commands.tick.status.frozen")
	c.age = c.now()
}
func (c *combatClock) advance(n int64) {
	c.t.Helper()
	c.age += n
	c.command(fmt.Sprintf("tick step %d", n), "commands.tick.step.success")
	deadline := time.Now().Add(10*time.Second + time.Duration(n)*100*time.Millisecond)
	for {
		now := c.now()
		if now == c.age {
			return
		}
		if now > c.age || time.Now().After(deadline) {
			c.t.Fatalf("world age %d after %d steps, want %d", now, n, c.age)
		}
	}
}
