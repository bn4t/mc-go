package blackbox

import (
	"fmt"
	"testing"
	"time"

	"mc-go/conformance"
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
