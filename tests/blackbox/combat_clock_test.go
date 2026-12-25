package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Keep all evidence on the same connection, including packets arriving
// before a command's reply or during a check of the world clock.
type combatClock struct {
	t       *testing.T
	peer    *conformance.PlayClient
	age     int64
	observe func(conformance.Packet)
	extra   []int32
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

func (c *combatClock) command(command, key string) []any {
	c.t.Helper()
	var result []any
	found := false
	ids := []int32{server.IDPlaySpawnEntity, server.IDPlayEntityMetadata, server.IDPlayEntityEvent, server.IDPlayRemoveEntity, server.IDPlayLevelEvent, server.IDPlaySetEquipment, server.IDPlayTakeItem, server.LatestVersion().IDs.PlaySound}
	for _, f := range capturePlayCommand(c.t, c.peer, command, append(ids, c.extra...)...) {
		if c.observe != nil {
			c.observe(f)
		}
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
