package blackbox

import (
	"bytes"
	"fmt"
	"reflect"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSpectatorCameraLoadedWireParity(t *testing.T) {
	const viewer, subject = "LoadingCam", "CameraTarget"
	targets := requireBlackboxFiles(t, map[string]string{"view-distance": "2", "simulation-distance": "2"},
		map[string]string{"ops.json": opsJSONFor(viewer, subject)}, nil)
	defer targets.cleanup()
	cameraID := server.LatestVersion().IDs.PlaySetCamera
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			other := openChatTestPeer(t, target.addr, subject)
			capturePlayCommand(t, other, "tp @s 4.5 -60 5.5 0 0", server.IDPlaySyncPos)
			c, r, w := joinPlayQuietView(t, target.addr, viewer, 2)
			defer c.Close()
			waitTeleportBlackbox(t, c, r, w, 1)
			if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
				t.Fatal(err)
			}
			cl := playSession{conn: c, pr: r, pw: w}
			sendCommand(t, w, "gamemode spectator @s")
			readUntil(t, target.addr, cl, func(p protocol.Packet) bool {
				return p.ID == server.IDPlaySystemChatCB && chatKey(p.Data) == "commands.gamemode.success.self"
			})
			var request, camera protocol.Buffer
			request.VarInt(other.EntityID + 1)
			camera.VarInt(other.EntityID)
			// Query the selected player after each action. This proves the target
			// already exists and bounds the interval for a silent refusal.
			// A random spawn can put the target out of reach. Hold the
			// target fixed and confirm every viewer position before selecting.
			for i, x := range []float64{3.5, 11.5, 3.5} {
				tx := int32(i + 1)
				ready := i > 0
				wantCamera := i == 2
				sendCommand(t, w, fmt.Sprintf("tp @s %.1f -60 5.5 0 0", x))
				vx, vy, vz := waitTeleportBlackbox(t, c, r, w, tx+1)
				if vx != x || vy != -60 || vz != 5.5 {
					t.Fatalf("viewer at %v/%v/%v, want %v/-60/5.5", vx, vy, vz, x)
				}
				if err := c.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
					t.Fatal(err)
				}
				if i == 1 {
					if err := w.WritePacket(server.IDPlayPlayerLoadedSB, nil); err != nil {
						t.Fatal(err)
					}
				}
				if err := w.WritePacket(server.IDPlaySpectatorActionSB, request.Bytes()); err != nil {
					t.Fatal(err)
				}
				var query protocol.Buffer
				query.VarInt(tx)
				query.VarInt(other.EntityID)
				if err := w.WritePacket(server.IDPlayEntityTagQuerySB, query.Bytes()); err != nil {
					t.Fatal(err)
				}
				var moved, attached bool
				reply := readUntil(t, target.addr, cl, func(p protocol.Packet) bool {
					switch p.ID {
					case server.IDPlaySyncPos:
						x, y, z, ok := parseSyncPos(p.Data)
						if !wantCamera || moved || !ok || x != 4.5 || y != -60 || z != 5.5 {
							t.Fatalf("loaded=%v unexpected camera position %x", ready, p.Data)
						}
						moved = true
					case cameraID:
						if !moved || attached || !bytes.Equal(p.Data, camera.Bytes()) {
							t.Fatalf("loaded=%v unexpected camera target %x", ready, p.Data)
						}
						attached = true
					}
					return p.ID == server.IDPlayTagQueryCB
				})
				buf := bytes.NewReader(reply.Data)
				got, e1 := protocol.ReadVarInt(buf)
				tag, e2 := nbt.ReadUnnamed(buf)
				m, ok := tag.(map[string]any)
				want := nbt.List{Elem: nbt.TagDouble, Items: []any{4.5, -60.0, 5.5}}
				if e1 != nil || got != tx || e2 != nil || !ok || buf.Len() != 0 || !reflect.DeepEqual(m["Pos"], want) {
					t.Fatalf("target query %d: transaction=%d position=%#v errors=%v/%v", tx, got, m["Pos"], e1, e2)
				}
				if attached != wantCamera {
					t.Fatalf("viewer x=%v loaded=%v attached=%v", x, ready, attached)
				}
			}
		})
	}
}
