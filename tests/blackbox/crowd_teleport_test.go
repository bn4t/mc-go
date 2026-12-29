//go:build blackbox

package blackbox

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// crowdClient answers the packets a waiting client must answer and records
// the columns completed by each acknowledged batch.
type crowdClient struct {
	name    string
	mu      sync.Mutex
	pending [][2]int32
	columns map[[2]int32]bool
	syncs   int
	err     error
}

func (c *crowdClient) read(pr *protocol.Reader, pw *protocol.Writer) {
	for {
		p, err := pr.ReadPacket()
		if err == nil {
			r := protocol.NewPacketReader(p.Data)
			switch p.ID {
			case server.IDPlayKeepAliveCB:
				err = pw.WritePacket(server.IDPlayKeepAliveSB, p.Data)
			case server.IDPlaySyncPos:
				var id int32
				if id, err = r.VarInt(); err == nil {
					err = pw.WritePacket(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id))
				}
				// Every destination here is absolute. A real client echoes it.
				var echo protocol.Buffer
				for range 3 {
					var v float64
					if err == nil {
						v, err = r.Double()
					}
					echo.Double(v)
				}
				echo.Float(0)
				echo.Float(0)
				echo.Byte(0)
				if err == nil {
					err = pw.WritePacket(server.IDPlayMovePosRotSB, echo.Bytes())
				}
				c.mu.Lock()
				c.syncs++
				c.mu.Unlock()
			case server.IDPlayChunkData:
				var x, z int32
				if x, err = r.Int(); err == nil {
					z, err = r.Int()
				}
				c.mu.Lock()
				c.pending = append(c.pending, [2]int32{x, z})
				c.mu.Unlock()
			case server.IDPlayChunkBatchDone:
				err = ackChunkBatch(pw)
				c.mu.Lock()
				for _, key := range c.pending {
					c.columns[key] = true
				}
				c.pending = c.pending[:0]
				c.mu.Unlock()
			case server.IDPlayDisconnect:
				err = fmt.Errorf("disconnected: %q", p.Data)
			}
		}
		if err != nil {
			c.mu.Lock()
			c.err = err
			c.mu.Unlock()
			return
		}
	}
}

func (c *crowdClient) await(t *testing.T, syncs int, column [2]int32, deadline time.Time) {
	t.Helper()
	for {
		c.mu.Lock()
		err, seen, done := c.err, c.syncs, c.columns[column]
		c.mu.Unlock()
		if err != nil {
			t.Fatalf("%s lost its connection before column %v: %v", c.name, column, err)
		}
		if done && seen >= syncs {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s position syncs=%d column %v completed=%v", c.name, seen, column, done)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Vanilla admits any number of players at once and moves them all in one
// command. Every connection must survive simultaneous joins, one shared cold
// destination, and a different cold window for each player.
func TestCrowdJoinAndTeleportParity(t *testing.T) {
	const op, crowd = "CrowdLead", 48
	hosts := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2", "max-players": "100", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(op)}, func(s *server.Server) { s.MaxPlayers = 100 })
	defer hosts.cleanup()
	for _, host := range []struct{ name, addr string }{{"vanilla", hosts.vanilla}, {"mc-go", hosts.mcgo}} {
		t.Run(host.name, func(t *testing.T) {
			oc, opr, opw, _ := joinPlayEid(t, host.addr, op)
			defer oc.Close()
			awaitPlayReadyBlackbox(t, host.addr, oc, opr, opw)
			sink := newFtCadenceSink(opr, opw)
			run := func(cmd, marker, key string) string {
				t.Helper()
				sendCommand(t, opw, cmd)
				sendCommand(t, opw, "say "+marker)
				for _, line := range ftWaitSay(t, sink, marker) {
					if got, args, ok := componentArgs(line); ok && got == key {
						return fmt.Sprint(args)
					}
				}
				t.Fatalf("missing %s for %q", key, cmd)
				return ""
			}
			run("gamemode spectator @s", "CROWD_MODE_OK", "commands.gamemode.success.self")
			run("defaultgamemode spectator", "CROWD_DEFAULT_OK", "commands.defaultgamemode.success")

			clients := make([]*crowdClient, crowd)
			var joins sync.WaitGroup
			for i := range clients {
				c := &crowdClient{name: fmt.Sprintf("Crowd%02d", i), columns: map[[2]int32]bool{}}
				clients[i] = c
				joins.Go(func() {
					conn, pr, pw, _ := joinPlayEid(t, host.addr, c.name)
					t.Cleanup(func() { conn.Close() })
					awaitPlayReadyBlackbox(t, c.name, conn, pr, pw)
					go c.read(pr, pw)
				})
			}
			joins.Wait()
			if t.Failed() {
				t.FailNow()
			}
			deadline := time.Now().Add(60 * time.Second)
			moved := run("tp @a[name=!"+op+"] 4000.5 100 4000.5", "CROWD_SHARED_OK", "commands.teleport.success.location.multiple")
			t.Logf("shared destination feedback %s", moved)
			for _, c := range clients {
				c.await(t, 1, [2]int32{250, 250}, deadline)
			}
			for i, c := range clients {
				sendCommand(t, opw, fmt.Sprintf("tp %s %d.5 100 -8000.5", c.name, 8000+320*i))
			}
			sendCommand(t, opw, "say CROWD_SPREAD_OK")
			ftWaitSay(t, sink, "CROWD_SPREAD_OK")
			deadline = time.Now().Add(60 * time.Second)
			for i, c := range clients {
				c.await(t, 2, [2]int32{int32(500 + 20*i), -501}, deadline)
			}
		})
	}
}
