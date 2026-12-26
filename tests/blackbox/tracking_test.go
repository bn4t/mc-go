package blackbox

import (
	"bytes"
	"fmt"
	"slices"
	"testing"
	"time"

	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

// Read the reply and the following player frames. A wall time window
// can expire before the first tracker pass on a cold join.
func trackRead(t *testing.T, tag string, peer playSession, entID int32, receipt string, frames int32) []string {
	t.Helper()
	if err := peer.conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var got []string
	var start, last int32
	var ack bool
	readUntil(t, tag, peer, func(p protocol.Packet) bool {
		r := protocol.NewPacketReader(p.Data)
		switch p.ID {
		case server.IDPlaySystemChatCB:
			if chatKey(p.Data) == receipt {
				ack = true
			}
		case server.IDPlayUpdateScore:
			name, x := r.String()
			obj, y := r.String()
			frame, z := r.VarInt()
			if x != nil || y != nil || z != nil {
				t.Fatal("invalid score")
			}
			if name != "Trk" || obj != "trackAge" || !ack {
				return false
			}
			if last != 0 && frame != last+1 {
				t.Fatalf("%s frame %d after %d", tag, frame, last)
			}
			last = frame
			if start == 0 {
				start = frame
			}
			return frame-start >= frames
		case server.IDPlaySyncPos:
			t.Fatalf("%s unexpected viewer correction %x", tag, p.Data)
		case server.IDPlayRemoveEntity:
			count, err := r.VarInt()
			if err != nil || count < 0 || int(count) > r.Remaining() {
				t.Fatal("invalid removal list")
			}
			for range count {
				id, err := r.VarInt()
				if err != nil {
					t.Fatal(err)
				}
				if id == entID {
					got = append(got, "remove")
				}
			}
			if r.Remaining() != 0 {
				t.Fatal("trailing removal data")
			}
		case 0x01, 0x23, 0x35, 0x36, 0x37, 0x63, 0x83:
			id, err := r.VarInt()
			if err != nil {
				t.Fatal(err)
			}
			if id != entID {
				return false
			}
			body := p.Data[len(p.Data)-r.Remaining():]
			switch p.ID {
			case 0x01:
				got = append(got, "add")
			case 0x63:
				got = append(got, "data")
			case 0x83:
				got = append(got, "attributes")
			default:
				// The independent 60-frame refresh can land in any leg.
				if p.ID == 0x35 && bytes.Equal(body, []byte{0, 0, 0, 0, 0, 0, 1}) {
					return false
				}
				got = append(got, fmt.Sprintf("%02x %x", p.ID, body))
			}
		}
		return false
	})
	return got
}

func TestEntityTrackingParity(t *testing.T) {
	targets := requireBlackboxFiles(t, nil, map[string]string{"ops.json": opsJSONFor("Trk")}, nil)
	defer targets.cleanup()

	// Command teleports can use either an absolute pose or a fixed-point
	// delta. Encode the expected data independently of the server tracker.
	absolute := func(x, z float64) string {
		var b protocol.Buffer
		b.Double(x)
		b.Double(-60)
		b.Double(z)
		for range 3 {
			b.Double(0)
		}
		b.Float(0)
		b.Float(0)
		b.Bool(true)
		return fmt.Sprintf("23 %x", b.Bytes())
	}
	added := func(x, z float64) []string { return []string{"add", "data", "attributes", absolute(x, z)} }
	legs := []struct {
		dest string
		want []string
	}{
		{"10.5 -60 10.5", []string{absolute(10.5, 10.5)}}, // ground flag changes
		{"12.5 -60 10.5", []string{"35 20000000000001"}},
		{"14.5 -60 10.5", []string{"35 20000000000001"}},
		{"7.5 -60 10.5", []string{"35 90000000000001"}},
		{"7.5 -60 10.5", nil},
		{"15.5 -60 10.5", []string{absolute(15.5, 10.5)}}, // +8 overflows a short
		{"25.5 -60 25.5", []string{absolute(25.5, 25.5)}},
		{"30.5 -60 31.5", []string{"35 50000000600001"}},
		{"31.5 -60 31.5", []string{"35 10000000000001"}}, // over 32, same section
		{"31.5 -44 31.5", []string{"remove"}},
		{"30.5 -44 31.5", nil}, // inside 32, still in that section
		{"30.5 -60 31.5", added(30.5, 31.5)},
		{"40.5 -60 8.5", []string{absolute(40.5, 8.5)}},
		{"32.5 -60 8.5", []string{"35 80000000000001"}}, // -8 fits
		{"41.5 -60 8.5", []string{absolute(41.5, 8.5)}},
		{"40.50001 -44 8.5", []string{"remove"}},
		{"40.5 -60 8.5", added(40.5, 8.5)},
		{"140.5 -60 140.5", []string{"remove"}},
		{"141.5 -60 141.5", nil},
		{"8.5 -60 8.5", added(8.5, 8.5)},
	}
	run := func(tag, addr string) {
		t.Helper()
		c, pr, pw := joinPlayBlackbox(t, addr, "Trk")
		defer c.Close()
		if err := c.SetDeadline(time.Now().Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		drainToJoinBlackbox(t, tag, pr)
		peer := playSession{conn: c, pr: pr, pw: pw}
		// No Client Information packet. At the initial two-column radius,
		// moving the viewer by a few blocks can change the diagonal result.
		needed := map[[2]int32]bool{{0, 0}: true, {1, 1}: true, {2, 0}: true}
		complete := false
		observe := func(p protocol.Packet) {
			switch p.ID {
			case server.IDPlayChunkData:
				r := protocol.NewPacketReader(p.Data)
				x, a := r.Int()
				z, b := r.Int()
				if a != nil || b != nil {
					t.Fatal("invalid column")
				}
				delete(needed, [2]int32{x, z})
			case server.IDPlayChunkBatchDone:
				complete = len(needed) == 0
			}
		}
		observePlayReadyBB(t, tag, c, pr, pw, observe)
		if err := c.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
			t.Fatal(err)
		}
		sendCommand(t, pw, "tp @s 8.5 -60 8.5 0 0")
		synced := false
		for !complete || !synced {
			p, err := pr.ReadPacket()
			if err != nil {
				t.Fatalf("%s waiting for %v or viewer teleport %v", tag, needed, err)
			}
			observe(p)
			if answerLiveness(t, peer, p) || p.ID != server.IDPlaySyncPos {
				continue
			}
			r := protocol.NewPacketReader(p.Data)
			id, a := r.VarInt()
			x, b := r.Double()
			y, h := r.Double()
			z, d := r.Double()
			if a != nil || b != nil || h != nil || d != nil {
				t.Fatal("invalid player position")
			}
			if err := pw.WritePacket(server.IDPlayTeleportConfirmSB, protocol.AppendVarInt(nil, id)); err != nil {
				t.Fatal(err)
			}
			if x == 8.5 && y == -60 && z == 8.5 {
				if err := sendMovePosRot(pw, x, y, z); err != nil {
					t.Fatal(err)
				}
				synced = true
			}
		}
		sendCommand(t, pw, "execute if entity @s[x=8.5,y=-60,z=8.5,distance=..0.0001]")
		readUntil(t, tag, peer, func(p protocol.Packet) bool {
			return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.execute.conditional.pass_count"
		})
		// Keep the same entity available to the command selector during the
		// out-of-range leg, regardless of when the distant column loads.
		sendCommand(t, pw, "forceload add 140 140")
		readUntil(t, tag, peer, func(p protocol.Packet) bool {
			return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.forceload.added.single"
		})
		ready := false
		for deadline := time.Now().Add(15 * time.Second); !ready && time.Now().Before(deadline); {
			if err := c.SetReadDeadline(deadline); err != nil {
				t.Fatal(err)
			}
			sendCommand(t, pw, "execute if loaded 140 -60 140")
			readUntil(t, tag, peer, func(p protocol.Packet) bool {
				if p.ID != server.IDPlaySystemChatCB {
					return false
				}
				ready = chatKey(p.Data) == "commands.execute.conditional.pass"
				return ready || bytes.Contains(p.Data, []byte("commands.execute.conditional.fail"))
			})
			if !ready {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if !ready {
			t.Fatalf("%s distant armor stand column never became ready", tag)
		}
		sendCommand(t, pw, "scoreboard objectives add trackAge minecraft.custom:minecraft.play_time")
		sendCommand(t, pw, "scoreboard objectives setdisplay sidebar trackAge")
		sendCommand(t, pw, "summon minecraft:armor_stand 8.5 -60 8.5 {Marker:1b,NoGravity:1b}")
		if err := c.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		var entID int32
		readUntil(t, tag, peer, func(p protocol.Packet) bool {
			if p.ID != server.IDPlaySpawnEntity {
				return false
			}
			r := protocol.NewPacketReader(p.Data)
			id, idErr := r.VarInt()
			_, uuidErr := r.UUID()
			ty, tyErr := r.VarInt()
			name, known := server.EntityTypeName(ty)
			if idErr != nil || uuidErr != nil || tyErr != nil || !known || name != "armor_stand" {
				return false
			}
			entID = id
			return true
		})
		// Confirm that this is the stand at the measured starting point.
		sendCommand(t, pw, "execute if entity @e[type=armor_stand,x=8.5,y=-60,z=8.5,distance=..0.001,limit=1]")

		trackRead(t, tag, peer, entID, "commands.execute.conditional.pass_count", 6)
		for _, leg := range legs {
			sendCommand(t, pw, "tp @e[type=minecraft:armor_stand,limit=1] "+leg.dest)
			got := trackRead(t, tag, peer, entID, "commands.teleport.success.location.single", 12)
			if !slices.Equal(got, leg.want) {
				t.Errorf("%s %s got %q want %q", tag, leg.dest, got, leg.want)
			}
		}
	}
	run("vanilla", targets.vanilla)
	run("mc-go", targets.mcgo)
}
