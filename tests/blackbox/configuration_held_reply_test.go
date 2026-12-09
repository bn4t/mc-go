//go:build blackbox

package blackbox

import (
	"os"
	"strings"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestHeldConfigurationReplyFramingParity(t *testing.T) {
	jar := blackboxJar(t)
	t.Setenv("JAVA_TOOL_OPTIONS", strings.TrimSpace(os.Getenv("JAVA_TOOL_OPTIONS")+
		" -DMC_DEBUG_ENABLED=true -DMC_DEBUG_DEV_COMMANDS=true"))
	for _, target := range []string{"vanilla", "mc-go"} {
		t.Run(target, func(t *testing.T) {
			port, ok := freePort()
			if !ok {
				t.Skip("loopback unavailable")
			}
			var addr string
			var begin func(*testing.T, string)
			var finish func(*testing.T, [16]byte)
			if target == "vanilla" {
				var console func(string)
				addr, console, _ = vanillaConsole(t, jar, port,
					map[string]string{"view-distance": "2", "simulation-distance": "2"}, nil, "")
				begin = func(_ *testing.T, name string) { console("debugconfig config " + name) }
				finish = func(_ *testing.T, uuid [16]byte) { console("debugconfig unconfig " + server.DashUUID(uuid)) }
			} else {
				var backend *server.Server
				addr = startMcGoCfg(t, port, func(s *server.Server) {
					backend = s
					s.ViewDistance, s.SimulationDistance = 2, 2
					s.KeepAliveEvery = 2 * time.Second
				})
				begin = func(t *testing.T, name string) {
					if !backend.BeginJavaReconfiguration(name) {
						t.Fatal("Configuration hold rejected")
					}
				}
				finish = func(t *testing.T, uuid [16]byte) {
					if !backend.FinishJavaReconfiguration(uuid) {
						t.Fatal("return from held Configuration rejected")
					}
				}
			}

			info := clientInformationWire{locale: "en_us", view: 2, colors: 1, hand: 1, listing: 1, appendExtraByte: true}
			for _, tc := range []struct {
				name   string
				id     int32
				body   []byte
				packet string
				class  string
				extra  int
			}{
				{"Packs", server.IDConfigKnownPacks, []byte{0}, "", "", 0},
				{"BadPacks", server.IDConfigKnownPacks, []byte{0, 0}, "select_known_packs", "ServerboundSelectKnownPacks", 1},
				{"Conduct", configAcceptConductID, nil, "", "", 0},
				{"BadConduct", configAcceptConductID, []byte{0}, "accept_code_of_conduct", "ServerboundAcceptCodeOfConductPacket", 1},
				{"BadFinish", server.IDConfigFinishAck, []byte{0}, "finish_configuration", "ServerboundFinishConfigurationPacket", 1},
				{"ShortInfo", server.IDConfigClientInformation, nil, "client_information", clientInformationWireClass, 0},
				{"ExtraInfo", server.IDConfigClientInformation, info.encode(), "client_information", clientInformationWireClass, 1},
			} {
				t.Run(tc.name, func(t *testing.T) {
					name := "Held" + tc.name
					actor, _ := appearanceJoin(t, addr, name, appearanceSettings(0x7f, 1), nil, nil)
					defer actor.conn.Close()
					if err := actor.conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
						t.Fatal(err)
					}
					begin(t, name)
					appearanceReadUntil(t, actor, func(p protocol.Packet) bool {
						return p.ID == server.IDPlayStartConfiguration
					})
					appearanceWrite(t, actor, server.IDPlayConfigurationAcknowledgedSB, nil)
					appearanceWrite(t, actor, tc.id, tc.body)
					read := func() protocol.Packet {
						t.Helper()
						p, err := actor.pr.ReadPacket()
						if err != nil {
							t.Fatal(err)
						}
						if p.ID == server.IDConfigKeepAliveCB {
							appearanceWrite(t, actor, server.IDConfigKeepAliveSB, p.Data)
						}
						return p
					}
					if tc.name == "Packs" {
						if p := read(); p.ID != server.IDConfigKeepAliveCB {
							t.Fatalf("got packet %#x instead of a held Configuration keepalive", p.ID)
						}
						finish(t, server.OfflineUUID(name))
						for {
							p := read()
							if p.ID == server.IDConfigKeepAliveCB {
								continue
							}
							if p.ID != server.IDConfigFinish || len(p.Data) != 0 {
								t.Fatalf("got packet %#x/%x, want empty Finish", p.ID, p.Data)
							}
							break
						}
						appearanceWrite(t, actor, server.IDConfigFinishAck, nil)
						drainToJoinBlackbox(t, target, actor.pr)
						return
					}
					p := read()
					for p.ID == server.IDConfigKeepAliveCB {
						p = read()
					}
					if p.ID != server.IDConfigDisconnect {
						t.Fatalf("got packet %#x, want Configuration Disconnect", p.ID)
					}
					reason := assertWireDisconnect(t, actor.pr, p.Data, false, "disconnect.genericReason")
					if tc.packet != "" {
						assertCommonPacketDecodeDetail(t, reason, "configuration", tc.packet, tc.class, tc.extra)
						return
					}
					const want = "Internal Exception: java.lang.IllegalStateException: Unexpected request for task finish, current task: null, requested: server_code_of_conduct"
					args, ok := reason["with"].(nbt.List)
					if len(reason) != 2 || !ok || args.Elem != nbt.TagString || len(args.Items) != 1 || args.Items[0] != want {
						t.Fatalf("Disconnect = %#v, want one detail %q", reason, want)
					}
				})
			}
		})
	}
}
