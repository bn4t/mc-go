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
	"strings"
	"testing"
	"time"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func liveDistanceTargets(t *testing.T, props, files map[string]string, configure func(*server.Server)) (targets, func(*testing.T, string, int32, int32)) {
	t.Helper()
	rpcPort, ok := freePort()
	if !ok {
		t.Skip("loopback binds blocked in this environment")
	}
	const token = "0123456789abcdefghijklmnopqrstuvwxyzABCD"
	props["management-server-enabled"] = "true"
	props["management-server-host"] = "127.0.0.1"
	props["management-server-port"] = strconv.Itoa(rpcPort)
	props["management-server-secret"] = token
	props["management-server-tls-enabled"] = "false"
	var mcgo *server.Server
	tg := requireBlackboxFiles(t, props, files, func(s *server.Server) {
		if configure != nil {
			configure(s)
		}
		mcgo = s
	})
	return tg, func(t *testing.T, target string, id, value int32) {
		t.Helper()
		ids := server.LatestVersion().IDs
		switch id {
		case ids.PlayChunkCacheRadius:
			if target == "vanilla" {
				setNativeDistance(t, rpcPort, token, "view_distance", value)
			} else {
				mcgo.SetViewDistance(int(value))
			}
		case ids.PlaySetSimulationDistance:
			if target == "vanilla" {
				setNativeDistance(t, rpcPort, token, "simulation_distance", value)
			} else {
				mcgo.SetSimulationDistance(int(value))
			}
		default:
			t.Fatalf("unknown distance packet %#x", id)
		}
	}
}

func TestLiveDistanceWireParity(t *testing.T) {
	tg, set := liveDistanceTargets(t, map[string]string{}, nil, nil)
	defer tg.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			first := openChatTestPeer(t, target.addr, "DistanceFirst")
			second := openChatTestPeer(t, target.addr, "DistanceSecond")
			for _, peer := range []*conformance.PlayClient{first, second} {
				checkJoinDistances(t, peer, ids, 8, 8)
			}
			update := func(id, value int32) {
				t.Helper()
				set(t, target.name, id, value)
				for _, peer := range []*conformance.PlayClient{first, second} {
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					p, err := peer.WaitPacket(ctx, func(p conformance.Packet) bool {
						return p.ID == ids.PlayChunkCacheRadius || p.ID == ids.PlaySetSimulationDistance
					})
					cancel()
					want := mixedVI(nil, value)
					if err != nil || p.ID != id || !bytes.Equal(p.Data, want) {
						t.Fatalf("%s: got packet %#x body %x error %v, want %#x %x", peer.Username(), p.ID, p.Data, err, id, want)
					}
				}
			}
			join := func(name string, view, simulation int32) {
				t.Helper()
				late := openChatTestPeer(t, target.addr, name)
				checkJoinDistances(t, late, ids, view, simulation)
				_ = late.Close()
			}
			view, sim := ids.PlayChunkCacheRadius, ids.PlaySetSimulationDistance
			update(view, 8)
			update(sim, 8)
			update(view, 4)
			update(sim, 3)
			update(view, 1)
			update(sim, 1)
			update(view, 0)
			update(sim, 0)
			join("DistanceZero", 0, 0)
			update(view, -1)
			update(sim, -1)
			update(sim, 1)
			join("DistanceSigned", -1, 1)
			update(view, 33)
			update(view, 128)
			join("DistanceWide", 128, 1)
			update(view, 6)
			update(sim, 7)
			join("DistanceLate", 6, 7)
		})
	}
}

func TestDistancePropertyJoinParity(t *testing.T) {
	for _, test := range []struct {
		name, view, sim   string
		wantView, wantSim int32
	}{
		{"wide", "128", "1", 128, 1},
		{"signed", "-1", "-1", -1, -1},
		{"overflow", "2147483648", "-2147483649", 10, 10},
	} {
		t.Run(test.name, func(t *testing.T) {
			props := map[string]string{"view-distance": test.view, "simulation-distance": test.sim}
			configure := blackboxProperties(t, "view-distance="+test.view+"\nsimulation-distance="+test.sim+"\n")
			tg := requireBlackboxFiles(t, props, nil, configure)
			defer tg.cleanup()
			for _, target := range []struct{ name, addr string }{{"vanilla", tg.vanilla}, {"mc-go", tg.mcgo}} {
				t.Run(target.name, func(t *testing.T) {
					// A negative simulation distance can prevent opening terrain from arriving.
					// Record the Join Game header directly, independently of chunk readiness.
					c, pr, _ := joinPlayQuiet(t, target.addr, "DistanceStart")
					defer c.Close()
					p, err := pr.ReadPacket()
					if err != nil || p.ID != server.IDPlayJoinGame {
						t.Fatalf("expected Join Game, got %#x: %v", p.ID, err)
					}
					checkDistanceHeader(t, p.Data, test.wantView, test.wantSim)
				})
			}
		})
	}
}

func TestLiveDistanceWindowParity(t *testing.T) {
	const name = "DistanceWindow"
	const start = "view-distance=0\nsimulation-distance=0\n"
	files := map[string]string{"ops.json": opsJSONFor(name)}
	props := map[string]string{"view-distance": "0", "simulation-distance": "0"}
	configure := blackboxPropertiesWithFiles(t, start, files)
	targets, set := liveDistanceTargets(t, props, files, configure)
	defer targets.cleanup()
	ids := server.LatestVersion().IDs
	for _, target := range []struct{ name, addr string }{{"vanilla", targets.vanilla}, {"mc-go", targets.mcgo}} {
		t.Run(target.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
			defer cancel()
			c := openChatTestPeer(t, target.addr, name)
			checkJoinDistances(t, c, ids, 0, 0)
			initial := c.InitialPackets()
			center, err := liveWindowCenter(initial)
			if err != nil {
				t.Fatal(err)
			}
			shape := liveWindowShape(t, server.ProtocolVersion)
			w := &liveWindowTrace{}
			if err := readLiveWindow(ctx, c, shape, w, center, initial, nil); err != nil {
				t.Fatal(err)
			}
			if err := c.SendPacket(server.IDPlayClientInfoSB, clientInformationBody(3)); err != nil {
				t.Fatal(err)
			}
			// At a cold edge vanilla can resend a newly generated column during
			// expansion. Make all 81 columns resident first, keeping the send
			// radius at two until the server changes it.
			if err := c.Command("forceload add ~-64 ~-64 ~64 ~64"); err != nil {
				t.Fatal(err)
			}
			liveWindowFence(t, ctx, c, shape, w, "distance-ready")
			var probe strings.Builder
			probe.WriteString("execute")
			for x := center[0] - 4; x <= center[0]+4; x++ {
				for z := center[1] - 4; z <= center[1]+4; z++ {
					fmt.Fprintf(&probe, " if loaded %d -60 %d", x*16, z*16)
				}
			}
			probe.WriteString(` run tellraw @s "all-columns-ready"`)
			for ready := false; !ready; {
				if err := c.Command(probe.String()); err != nil {
					t.Fatal(err)
				}
				if err := coldJoinToken(ctx, c, "distance-residency", func(p conformance.Packet) error {
					if p.ID == server.IDPlaySystemChatCB && bytes.Contains(p.Data, []byte("all-columns-ready")) {
						ready = true
					}
					return w.apply(c, shape, p)
				}); err != nil {
					t.Fatalf("waiting for 81 resident columns: %v", err)
				}
			}
			check := func(radius int32) {
				t.Helper()
				side := 2*radius + 1
				if w.open || w.center != center || len(w.loaded) != int(side*side) {
					t.Fatalf("center %v, %d columns, batch open=%t, want %v and %d columns", w.center, len(w.loaded), w.open, center, side*side)
				}
				for x := center[0] - radius; x <= center[0]+radius; x++ {
					for z := center[1] - radius; z <= center[1]+radius; z++ {
						if w.loaded[[2]int32{x, z}] == nil {
							t.Fatalf("missing column %d,%d at %v", x, z, center)
						}
					}
				}
			}
			check(3)
			for i, step := range []struct {
				id, value       int32
				loaded          int
				chunks, forgets int
			}{
				{ids.PlayChunkCacheRadius, 128, 81, 32, 0},
				{ids.PlayChunkCacheRadius, 128, 81, 0, 0},
				{ids.PlaySetSimulationDistance, 1, 81, 0, 0},
				{ids.PlayChunkCacheRadius, 1, 49, 0, 32},
				{ids.PlayChunkCacheRadius, 0, 49, 0, 0},
				{ids.PlayChunkCacheRadius, 3, 81, 32, 0},
				{ids.PlayChunkCacheRadius, 2, 49, 0, 32},
			} {
				wasChunks, wasForgets := w.chunks, w.forgets
				set(t, target.name, step.id, step.value)
				updates := 0
				apply := func(p conformance.Packet) error {
					if p.ID == ids.PlayChunkCacheRadius || p.ID == ids.PlaySetSimulationDistance {
						updates++
						if p.ID != step.id || !bytes.Equal(p.Data, mixedVI(nil, step.value)) || updates != 1 {
							return fmt.Errorf("step %d: update #%d %#x %x, want %#x %d", i, updates, p.ID, p.Data, step.id, step.value)
						}
					}
					if err := w.apply(c, shape, p); err != nil {
						return fmt.Errorf("step %d, setting %d: %w", i, step.value, err)
					}
					if updates == 0 && (w.chunks != wasChunks || w.forgets != wasForgets || w.open) {
						return fmt.Errorf("step %d: chunk traffic preceded distance update", i)
					}
					return nil
				}
				for updates == 0 || len(w.loaded) != step.loaded || w.open {
					p, err := c.ReadPacket(ctx)
					if err != nil {
						t.Fatalf("step %d after %d updates, %d columns: %v", i, updates, len(w.loaded), err)
					}
					if err := apply(p); err != nil {
						t.Fatal(err)
					}
				}
				if err := coldJoinToken(ctx, c, fmt.Sprintf("distance-done-%d", i), apply); err != nil {
					t.Fatal(err)
				}
				if w.chunks-wasChunks != step.chunks || w.forgets-wasForgets != step.forgets {
					t.Fatalf("step %d: received %d new and %d forgotten columns, want %d and %d", i, w.chunks-wasChunks, w.forgets-wasForgets, step.chunks, step.forgets)
				}
				if step.loaded == 81 {
					check(4)
				} else {
					check(3)
				}
			}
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
			checkDistanceHeader(t, p.Data, view, simulation)
			joined = true
		}
	}
	if !joined {
		t.Fatalf("%s received no Join Game", peer.Username())
	}
}

func checkDistanceHeader(t *testing.T, data []byte, view, simulation int32) {
	t.Helper()
	r := protocol.NewPacketReader(data)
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
		t.Fatalf("join distances %d/%d, want %d/%d: %v", gotView, gotSimulation, view, simulation, err)
	}
}

// The official server's local management socket is only the driver for
// the gameplay capture. One masked text request fits in a short frame.
func setNativeDistance(t *testing.T, port int, token, setting string, value int32) {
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
			Result *int32
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatal(err)
		}
		if result.ID == 1 {
			if result.Result == nil || *result.Result != value {
				t.Fatalf("management update %s=%d: %s", setting, value, body)
			}
			return
		}
	}
}
