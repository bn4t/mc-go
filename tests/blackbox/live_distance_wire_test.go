package blackbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestLiveDistanceWireParity(t *testing.T) {
	rpcPort, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	const token = "0123456789abcdefghijklmnopqrstuvwxyzABCD"
	var mcgo *server.Server
	targets := requireBlackboxFiles(t, map[string]string{
		"management-server-enabled":     "true",
		"management-server-host":        "127.0.0.1",
		"management-server-port":        strconv.Itoa(rpcPort),
		"management-server-secret":      token,
		"management-server-tls-enabled": "false",
	}, nil, func(s *server.Server) { mcgo = s })
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			first := openChatTestPeer(t, target.addr, "DistanceFirst")
			second := openChatTestPeer(t, target.addr, "DistanceSecond")
			for _, peer := range []*conformance.PlayClient{first, second} {
				checkJoinDistances(t, peer, ids, 8, 8)
			}
			for _, step := range []struct {
				setting string
				id      int32
				value   byte
			}{
				{"view_distance", ids.PlayChunkCacheRadius, 4},
				{"simulation_distance", ids.PlaySetSimulationDistance, 3},
				{"view_distance", ids.PlayChunkCacheRadius, 6},
				{"simulation_distance", ids.PlaySetSimulationDistance, 7},
			} {
				if target.name == "vanilla" {
					setNativeDistance(t, rpcPort, token, step.setting, step.value)
				} else if step.id == ids.PlayChunkCacheRadius {
					mcgo.SetViewDistance(int(step.value))
				} else {
					mcgo.SetSimulationDistance(int(step.value))
				}
				for _, peer := range []*conformance.PlayClient{first, second} {
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == ids.PlayChunkCacheRadius || p.ID == ids.PlaySetSimulationDistance
					})
					cancel()
					if err != nil || p.ID != step.id || !bytes.Equal(p.Data, []byte{step.value}) {
						t.Fatalf("%s %s: got packet %#x body %x error %v, want %#x %02x", peer.Username(), step.setting, p.ID, p.Data, err, step.id, step.value)
					}
				}
			}
			late := openChatTestPeer(t, target.addr, "DistanceLate")
			checkJoinDistances(t, late, ids, 6, 7)
		})
	}
}

func checkJoinDistances(t *testing.T, peer *conformance.PlayClient, ids server.ProtoIDs, view, simulation int32) {
	t.Helper()
	var joined bool
	for _, p := range peer.InitialPackets() {
		switch p.ID {
		case ids.PlayChunkCacheRadius, ids.PlaySetSimulationDistance:
			t.Fatalf("unexpected distance update in the join burst: %#x %x", p.ID, p.Data)
		case ids.PlayJoinGame:
			r := protocol.NewPacketReader(p.Data)
			_, idErr := r.Int()
			_, hardcoreErr := r.Bool()
			dimensions, countErr := r.VarInt()
			if err := errors.Join(idErr, hardcoreErr, countErr); err != nil || dimensions < 0 || dimensions > 32 {
				t.Fatalf("invalid Join Game dimensions %d: %v", dimensions, err)
			}
			for range dimensions {
				if _, err := r.String(); err != nil {
					t.Fatal(err)
				}
			}
			_, maxPlayersErr := r.VarInt()
			gotView, viewErr := r.VarInt()
			gotSimulation, simulationErr := r.VarInt()
			if err := errors.Join(maxPlayersErr, viewErr, simulationErr); err != nil || gotView != view || gotSimulation != simulation {
				t.Fatalf("%s join distances %d/%d, want %d/%d: %v", peer.Username(), gotView, gotSimulation, view, simulation, err)
			}
			joined = true
		}
	}
	if !joined {
		t.Fatalf("%s received no Join Game", peer.Username())
	}
}

// The official server's local management socket is only the driver for
// the gameplay capture. One masked text request fits in a short frame.
func setNativeDistance(t *testing.T, port int, token, setting string, value byte) {
	t.Helper()
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	req, err := http.NewRequest(http.MethodGet, "http://"+addr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	req.Header.Set("Authorization", "Bearer "+token)
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	res, err := http.ReadResponse(r, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("management upgrade: %s", res.Status)
	}
	request := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"minecraft:serversettings/%s/set","params":[%d]}`, setting, value)
	if len(request) >= 126 {
		t.Fatal("management fixture requires a short text frame")
	}
	frame := []byte{0x81, 0x80 | byte(len(request)), 13, 74, 131, 215}
	for i := range len(request) {
		frame = append(frame, request[i]^frame[2+i%4])
	}
	if _, err := conn.Write(frame); err != nil {
		t.Fatal(err)
	}
	for {
		var header [2]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			t.Fatal(err)
		}
		length := int(header[1])
		if header[0] != 0x81 || length > 126 {
			t.Fatalf("unexpected management frame header %x", header)
		}
		if length == 126 {
			var extended uint16
			if err := binary.Read(r, binary.BigEndian, &extended); err != nil {
				t.Fatal(err)
			}
			length = int(extended)
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			t.Fatal(err)
		}
		var result struct {
			ID     int
			Result byte
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result.ID == 1 {
			if result.Result != value {
				t.Fatalf("management update %s=%d: %s", setting, value, body)
			}
			return
		}
	}
}
