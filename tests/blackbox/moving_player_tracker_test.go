//go:build blackbox

package blackbox

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

type movingTrackerPacket struct {
	id   int32
	body []byte // movement fields after the tracked entity ID
}

// TestGroundedPlayerTrackerParity checks the observer's grounded movement
// packets behind independent pose receipts from the moving player's socket.
func TestGroundedPlayerTrackerParity(t *testing.T) {
	const observerName = "MoveObserver"
	targets := requireBlackboxFiles(t,
		map[string]string{"view-distance": "2", "gamemode": "creative", "command-spam-threshold-seconds": "0"},
		map[string]string{"ops.json": opsJSONFor(observerName, stationaryPlayer)},
		func(s *server.Server) {
			s.ViewDistance = 2
			s.GameMode = server.GameModeCreative
			s.OpsRequired = true
			s.SetOpLevel(observerName, 4)
			s.SetOpLevel(stationaryPlayer, 4)
		})
	defer targets.cleanup()

	for _, endpoint := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(endpoint.name, func(t *testing.T) {
			oc, opr, opw, _ := joinPlayEid(t, endpoint.addr, observerName)
			defer oc.Close()
			awaitPlayReadyBlackbox(t, endpoint.addr, oc, opr, opw)
			observer := newFtCadenceSink(opr, opw)
			serial := 0
			command := func(text string) []string {
				serial++
				marker := fmt.Sprintf("MOVING_TRACKER_%d", serial)
				sendCommand(t, opw, text)
				sendCommand(t, opw, "say "+marker)
				return ftWaitSay(t, observer, marker)
			}
			command("tp @s 0.5 162 -4.5 0 0")
			command("fill -3 161 -2 4 161 2 minecraft:stone")
			command("scoreboard objectives add " + stationaryTime + " minecraft.custom:minecraft.play_time")
			command("scoreboard objectives setdisplay sidebar " + stationaryTime)

			ac, apr, apw, id := joinPlayEid(t, endpoint.addr, stationaryPlayer)
			defer ac.Close()
			awaitPlayReadyBlackbox(t, endpoint.addr, ac, apr, apw)
			owner := newFtCadenceSink(apr, apw)
			ids := server.LatestVersion().IDs
			capture := stationaryPlayerFrames{id: id}
			headPrefix := fmt.Sprintf("%#x:", ids.PlayRotateHead)
			read := func(lines []string) {
				for _, line := range lines {
					capture.read(t, []string{line})
					if body, ok := strings.CutPrefix(line, headPrefix); ok {
						raw := []byte(body)
						if eid, err := protocol.NewPacketReader(raw).VarInt(); err == nil && eid == id {
							capture.body = append(capture.body, stationaryPlayerBodyFrame{packet: ids.PlayRotateHead, previous: capture.frame, raw: raw})
						}
					}
				}
			}
			waitFrames := func(frames int32) {
				want := capture.frame + frames
				deadline := time.Now().Add(10 * time.Second)
				for capture.frame < want && time.Now().Before(deadline) {
					read(observer.take())
					if capture.frame < want {
						time.Sleep(5 * time.Millisecond)
					}
				}
				if capture.frame < want {
					t.Fatalf("watched play_time %d, want at least %d; %s", capture.frame, want, observer.health())
				}
			}
			logged := 0
			logBodies := func() {
				for logged < len(capture.body) {
					event := capture.body[logged]
					if event.frame() > capture.frame {
						break // Wait for the following watched score before reporting the bracket.
					}
					t.Logf("  observer scores (%d,%d) %s raw=%#x/%x", event.previous, event.frame(), movingTrackerBody(t, event), event.packet, event.raw)
					logged++
				}
			}
			read(observer.take())
			firstSetupBody := len(capture.body)
			read(command("tp " + stationaryPlayer + " 0.5 162 0.5 0 0"))
			waitFrames(8)
			spawned := false
			for _, event := range capture.body {
				if event.packet == ids.PlaySpawnEntity {
					spawned = true
					break
				}
			}
			if !spawned {
				t.Fatalf("watcher did not pair real player entity %d", id)
			}
			t.Logf("setup paired entity %d; watched scores continuous 1..%d", id, capture.frame)
			logBodies()
			owner.take()

			// The near input uses positive and negative nonintegral wire units.
			// A later change exercises the combined body packet independently.
			start := [3]float64{.5, 162, .5}
			near := [3]float64{.625 + 3.0/16384, 162, .4375 - 3.0/16384}
			combined := [3]float64{near[0] + .125, near[1], near[2] + .0625}
			cases := []struct {
				name   string
				packet int32
				pos    [3]float64
				rot    [2]float32
				ground bool
				want   []movingTrackerPacket
			}{
				{"ground baseline", server.IDPlayMovePosSB, start, [2]float32{}, true, nil},
				{"near quantized position", server.IDPlayMovePosSB, near, [2]float32{}, true, []movingTrackerPacket{
					{ids.PlayMoveEntityPos, []byte{0x02, 0x01, 0, 0, 0xfe, 0xff, 1}},
				}},
				{"yaw and pitch", server.IDPlayMoveRotSB, near, [2]float32{22.6, -11.3}, true, []movingTrackerPacket{
					{ids.PlayMoveEntityRot, []byte{16, 247, 1}}, {ids.PlayRotateHead, []byte{16}},
				}},
				{"pitch only", server.IDPlayMoveRotSB, near, [2]float32{22.6, 5.9}, true, []movingTrackerPacket{
					{ids.PlayMoveEntityRot, []byte{16, 4, 1}},
				}},
				{"combined position and yaw", server.IDPlayMovePosRotSB, combined, [2]float32{-22.6, 5.9}, true, []movingTrackerPacket{
					{ids.PlayMoveEntityPosRot, []byte{2, 0, 0, 0, 1, 0, 239, 4, 1}}, {ids.PlayRotateHead, []byte{239}},
				}},
				{"jump ground boundary", server.IDPlayMovePosSB, [3]float64{combined[0], 162.42, combined[2]}, [2]float32{-22.6, 5.9}, false, nil},
			}
			for i, tc := range cases {
				read(observer.take())
				requestedAfter := capture.frame
				firstBody := len(capture.body)
				var move protocol.Buffer
				if tc.packet != server.IDPlayMoveRotSB {
					for _, coord := range tc.pos {
						move.Double(coord)
					}
				}
				if tc.packet != server.IDPlayMovePosSB {
					for _, angle := range tc.rot {
						move.Float(angle)
					}
				}
				move.Bool(tc.ground) // Values 0 and 1 use only the ground bit.
				if err := apw.WritePacket(tc.packet, move.Bytes()); err != nil {
					t.Fatal(err)
				}
				tag := movingTrackerOwnerQuery(t, owner, apw, id, int32(i+1))
				wantPos := nbt.List{Elem: nbt.TagDouble, Items: []any{tc.pos[0], tc.pos[1], tc.pos[2]}}
				wantRot := nbt.List{Elem: nbt.TagFloat, Items: []any{tc.rot[0], tc.rot[1]}}
				if !reflect.DeepEqual(tag["Pos"], wantPos) || !reflect.DeepEqual(tag["Rotation"], wantRot) {
					t.Errorf("%s owner did not apply input: Pos=%v Rotation=%v; want %v %v", tc.name, tag["Pos"], tag["Rotation"], wantPos, wantRot)
				}
				ground, ok := tag["OnGround"].(int8)
				if !ok || (ground != 0 && ground != 1) || (ground == 1) != tc.ground {
					t.Fatalf("%s owner OnGround %v, want %t", tc.name, tag["OnGround"], tc.ground)
				}
				read(observer.take())
				ownerReceiptAfter := capture.frame
				waitFrames(4)
				t.Logf("%s input=%#x/%x owner Pos=%v Rotation=%v OnGround=%d; watched scores continuous 1..%d, request after %d, owner receipt observed after %d",
					tc.name, tc.packet, move.Bytes(), tag["Pos"], tag["Rotation"], ground, capture.frame, requestedAfter, ownerReceiptAfter)
				logBodies()
				if !tc.ground || i == 0 {
					continue
				}
				if i == 1 {
					requireGroundedTrackerBase(t, capture.body[:firstBody], firstSetupBody, start)
				}
				checkGroundedTrackerPackets(t, tc.name, id, capture.body[firstBody:], tc.want)
			}
			if logged < len(capture.body) {
				waitFrames(1)
				logBodies()
			}
		})
	}
}

// Read the observer's full position stream so a setup completed by a relative
// packet retains the precise base from the previous absolute or pairing.
func requireGroundedTrackerBase(t *testing.T, events []stationaryPlayerBodyFrame, firstSetupBody int, want [3]float64) {
	t.Helper()
	ids := server.LatestVersion().IDs
	var position [3]float64
	havePosition, grounded := false, false
	groundReceipt := -1
	for i, event := range events {
		if event.packet == ids.PlaySetEntityMotion {
			continue // The jump probe checks motion separately.
		}
		r := protocol.NewPacketReader(event.raw)
		if _, err := r.VarInt(); err != nil {
			t.Fatalf("invalid observer entity ID in %x: %v", event.raw, err)
		}
		switch event.packet {
		case ids.PlayRotateHead:
			if _, err := r.Byte(); err != nil || r.Remaining() != 0 {
				t.Fatalf("invalid observer head rotation %x: %v, remaining %d", event.raw, err, r.Remaining())
			}
			continue
		case ids.PlaySpawnEntity, ids.PlayEntityTeleportCB:
			if event.packet == ids.PlaySpawnEntity {
				_, uuidErr := r.UUID()
				kind, kindErr := r.VarInt()
				if uuidErr != nil || kindErr != nil || kind != server.EntityTypePlayer {
					t.Fatalf("invalid observer player pairing header %x: type %d, %v %v", event.raw, kind, uuidErr, kindErr)
				}
			}
			for axis := range position {
				var err error
				position[axis], err = r.Double()
				if err != nil {
					t.Fatalf("invalid observer position %x: %v", event.raw, err)
				}
			}
			havePosition = true
			if event.packet == ids.PlaySpawnEntity {
				if _, _, _, err := r.ReadLpVec3(); err != nil {
					t.Fatalf("invalid observer pairing motion %x: %v", event.raw, err)
				}
				if _, err := r.Read(3); err != nil {
					t.Fatalf("invalid observer pairing rotation %x: %v", event.raw, err)
				}
				if _, err := r.VarInt(); err != nil || r.Remaining() != 0 {
					t.Fatalf("invalid observer pairing data %x: %v, remaining %d", event.raw, err, r.Remaining())
				}
				grounded, groundReceipt = false, -1
				continue // Add Entity has a position and no ground flag.
			}
			if _, err := r.Read(3*8 + 2*4); err != nil {
				t.Fatalf("invalid observer absolute body %x: %v", event.raw, err)
			}
		case ids.PlayMoveEntityPos, ids.PlayMoveEntityPosRot:
			if !havePosition {
				t.Fatalf("observer delta arrived before a position base: %x", event.raw)
			}
			for axis := range position {
				delta, err := r.Short()
				if err != nil {
					t.Fatalf("invalid observer delta %x: %v", event.raw, err)
				}
				// Zero preserves the exact prior coordinate. Otherwise the
				// codec rounds to the nearest 1/4096 with half ties toward
				// positive infinity before adding the signed delta.
				if delta != 0 {
					scaled := position[axis] * 4096
					units := math.Floor(scaled)
					if scaled-units >= .5 {
						units++
					}
					position[axis] = (units + float64(delta)) / 4096
				}
			}
		case ids.PlayMoveEntityRot:
		default:
			t.Fatalf("unexpected observer body packet %#x: %x", event.packet, event.raw)
		}
		if event.packet == ids.PlayMoveEntityRot || event.packet == ids.PlayMoveEntityPosRot {
			if _, err := r.Read(2); err != nil {
				t.Fatalf("invalid observer rotation %x: %v", event.raw, err)
			}
		}
		var err error
		grounded, err = r.Bool()
		if err != nil || r.Remaining() != 0 {
			t.Fatalf("invalid observer ground flag %x: %v, remaining %d", event.raw, err, r.Remaining())
		}
		groundReceipt = i
	}
	if !havePosition || position != want || !grounded || groundReceipt < firstSetupBody {
		for _, event := range events[firstSetupBody:] {
			t.Logf("setup observer scores (%d,%d) raw=%#x/%x", event.previous, event.frame(), event.packet, event.raw)
		}
		t.Fatalf("observer base=%v present=%t grounded=%t, ground receipt=%d, setup start=%d; want fresh grounded base %v",
			position, havePosition, grounded, groundReceipt, firstSetupBody, want)
	}
	event := events[groundReceipt]
	t.Logf("grounded observer base %v at scores (%d,%d), receipt=%#x/%x", position, event.previous, event.frame(), event.packet, event.raw)
}

func checkGroundedTrackerPackets(t *testing.T, label string, id int32, got []stationaryPlayerBodyFrame, want []movingTrackerPacket) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s observer movement packet count %d, want %d", label, len(got), len(want))
		return
	}
	for i, packet := range want {
		var body protocol.Buffer
		body.VarInt(id)
		body.Raw(packet.body)
		if got[i].packet != packet.id || !bytes.Equal(got[i].raw, body.Bytes()) {
			t.Errorf("%s observer packet %d %#x/%x, want %#x/%x", label, i, got[i].packet, got[i].raw, packet.id, body.Bytes())
		}
	}
}

func movingTrackerOwnerQuery(t *testing.T, sink *ftCadenceSink, pw *protocol.Writer, id, transaction int32) map[string]any {
	t.Helper()
	var query protocol.Buffer
	query.VarInt(transaction)
	query.VarInt(id)
	if err := pw.WritePacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("%#x:", server.IDPlayTagQueryCB)
	correctionPrefix := fmt.Sprintf("%#x:", server.IDPlaySyncPos)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, line := range sink.take() {
			body, ok := strings.CutPrefix(line, prefix)
			if !ok {
				if correction, ok := strings.CutPrefix(line, correctionPrefix); ok {
					t.Logf("owner position correction around transaction %d raw=%x", transaction, correction)
				}
				continue
			}
			r := bytes.NewReader([]byte(body))
			tx, err := protocol.ReadVarInt(r)
			if err != nil || tx != transaction {
				t.Fatalf("owner Tag Query Response transaction %d, want %d, error %v", tx, transaction, err)
			}
			value, err := nbt.ReadUnnamed(r)
			tag, ok := value.(map[string]any)
			if err != nil || !ok || r.Len() != 0 {
				t.Fatalf("invalid owner Tag Query Response for transaction %d, value %T, remaining %d, error %v", tx, value, r.Len(), err)
			}
			return tag
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("owner Tag Query Response %d missing; %s", transaction, sink.health())
	return nil
}

func movingTrackerBody(t *testing.T, event stationaryPlayerBodyFrame) string {
	t.Helper()
	r := bytes.NewReader(event.raw)
	if _, err := protocol.ReadVarInt(r); err != nil {
		t.Fatal(err)
	}
	read := func(value any) {
		t.Helper()
		if err := binary.Read(r, binary.BigEndian, value); err != nil || r.Len() != 0 {
			t.Fatalf("invalid body packet %#x: %x, remaining %d, error %v", event.packet, event.raw, r.Len(), err)
		}
	}
	ids := server.LatestVersion().IDs
	switch event.packet {
	case ids.PlaySpawnEntity:
		return "pairing spawn"
	case ids.PlayMoveEntityPos:
		var b struct {
			Delta  [3]int16
			Ground bool
		}
		read(&b)
		return fmt.Sprintf("relative position %v ground=%t", b.Delta, b.Ground)
	case ids.PlayMoveEntityRot:
		var b struct {
			Rotation [2]byte
			Ground   bool
		}
		read(&b)
		return fmt.Sprintf("body rotation %v ground=%t", b.Rotation, b.Ground)
	case ids.PlayMoveEntityPosRot:
		var b struct {
			Delta    [3]int16
			Rotation [2]byte
			Ground   bool
		}
		read(&b)
		return fmt.Sprintf("relative position %v body rotation %v ground=%t", b.Delta, b.Rotation, b.Ground)
	case ids.PlayEntityTeleportCB:
		var b struct {
			Position [3]float64
			Velocity [3]float64
			Rotation [2]float32
			Ground   bool
		}
		read(&b)
		return fmt.Sprintf("absolute position %v velocity %v body rotation %v ground=%t", b.Position, b.Velocity, b.Rotation, b.Ground)
	case ids.PlayRotateHead:
		var yaw byte
		read(&yaw)
		return fmt.Sprintf("head yaw %d", yaw)
	default:
		t.Fatalf("unexpected body packet %#x: %x", event.packet, event.raw)
		return ""
	}
}
