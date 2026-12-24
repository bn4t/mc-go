package blackbox

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"mc-go/internal/nbt"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestOpsAdminParity(t *testing.T) {
	targets := requireBlackboxFiles(t, map[string]string{"command-spam-threshold-seconds": "0", "view-distance": "3"}, map[string]string{
		"ops.json": opsJSONFor("P", "Q"),
	}, func(s *server.Server) {
		// Vanilla's ops.json grants P and Q level 4; seed mc-go's
		// table the same way so /op and /deop see the state.
		s.ViewDistance = 3
		s.SetOpLevel("P", 4)
		s.SetOpLevel("Q", 4)
	})
	defer targets.cleanup()

	cmds := []string{
		`ban`,
		`ban Q`,
		`ban Q`,
		`ban zznoone`,
		`ban zznoone2 bad behavior here`,
		`pardon`,
		`pardon Q`,
		`pardon Q`,
		`pardon zznoone`,
		`kick`,
		`kick zznoone`,
		`op`,
		`op P`,
		`whitelist`,
		`whitelist on`,
		`whitelist on`,
		`whitelist off`,
		`whitelist off`,
		`whitelist on`,
		`whitelist list`,
		`whitelist add Q`,
		`whitelist add zznoone`,
		`whitelist add Q`,
		`whitelist list`,
		`whitelist remove zznoone`,
		`whitelist remove Q`,
		`whitelist remove zznoone`,
		`whitelist reload`,
		`deop Q`,
		`deop Q`,
		`deop zznoone`,
		`op zznoone`,
		`list`,
		`list uuids`,
		`list x`,
		`seed`,
		`help`,
		`help 2`,
		`help ban`,
		`help nosuchcommand`,
		`me waves happily`,
		`me`,
		`kick Q`,
		`kick Q bye reason`,
		`kick zznoone`,
	}

	numRe := regexp.MustCompile(`d\(-?[0-9.e+]+\)|f\(-?[0-9.e+]+\)|i\(-?[0-9]+\)|b\([0-9]+\)|l\(-?[0-9]+\)|"-?[0-9]+(?:\.[0-9]+)?"`)
	// /help's plain-text command usages enumerate /gamerule rules in
	// map order — random on both servers. Sort the (a|b|c) groups so
	// the listing compares on membership.
	altRe := regexp.MustCompile(`\(([^()]*)\)`)
	wlRe := regexp.MustCompile(`commands\.whitelist\.list", "with": \[\{"": N\}, \{"": "([^"]*)"\}\]`)
	norm := func(ev string) string {
		ev = altRe.ReplaceAllStringFunc(ev, func(g string) string {
			parts := strings.Split(g[1:len(g)-1], "|")
			sort.Strings(parts)
			return "(" + strings.Join(parts, "|") + ")"
		})
		// whitelist.list joins the name table in iteration order —
		// hash order on both servers, so sort the joined names.
		return wlRe.ReplaceAllStringFunc(ev, func(g string) string {
			m := wlRe.FindStringSubmatch(g)
			parts := strings.Split(m[1], ", ")
			sort.Strings(parts)
			return strings.Replace(g, m[1], strings.Join(parts, ", "), 1)
		})
	}

	run := func(addr string) [][]string {
		c, pr, pw := joinPlayQuiet(t, addr, "P")
		defer c.Close()
		_ = c.SetDeadline(time.Time{})
		sendClientInformation(t, pw)
		_ = pw.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		var writeP, writeQ sync.Mutex
		sink := newChatSinkWriteGuard(pr, pw, true, &writeP)
		sink.setCaptureLimit(1 << 20)

		c2, pr2, pw2 := joinPlayQuiet(t, addr, "Q")
		defer c2.Close()
		_ = c2.SetDeadline(time.Time{})
		sendClientInformation(t, pw2)
		_ = pw2.WritePacket(server.IDPlayPlayerLoadedSB, nil)
		sink2 := newChatSinkWriteGuard(pr2, pw2, true, &writeQ)
		sink2.setCaptureLimit(1 << 20)

		// Require both players to see Q's marker. The first ban of Q
		// closes that stream, so later commands can only fence on P.
		const timeout = 20 * time.Second
		send := func(p *sync.Mutex, w *protocol.Writer, cmd string) {
			p.Lock()
			defer p.Unlock()
			sendCommand(t, w, cmd)
		}
		send(&writeQ, pw2, "say ADMIN_READY")
		waitForExactSayBB(t, sink, "ADMIN_READY", timeout)
		waitForExactSayBB(t, sink2, "ADMIN_READY", timeout)

		qOnline := true
		var out [][]string
		for i, cmd := range cmds {
			marker := fmt.Sprintf("ADMIN_DONE_%d", i)
			send(&writeP, pw, cmd)
			send(&writeP, pw, "say "+marker)
			linesP := waitForExactSayBB(t, sink, marker, timeout)
			var linesQ []string
			banning := qOnline && cmd == "ban Q"
			if banning {
				// Accept closure only after the full typed disconnect has
				// arrived. The remaining observer must also see Q leave.
				deadline := time.Now().Add(timeout)
				for {
					sink2.mu.Lock()
					err := sink2.err
					sink2.mu.Unlock()
					if err != nil {
						if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
							t.Fatalf("Q ban ended with %v", err)
						}
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("Q stayed connected after ban", sink2.health())
					}
					time.Sleep(10 * time.Millisecond)
				}
				linesQ = sink2.take()
				qOnline = false
				send(&writeP, pw, "say ADMIN_AFTER_BAN")
				linesP = append(linesP, waitForExactSayBB(t, sink, "ADMIN_AFTER_BAN", timeout)...)
			} else if qOnline {
				linesQ = waitForExactSayBB(t, sink2, marker, timeout)
			}
			var evs []string
			var disconnects int
			left := false
			collect := func(who string, lines []string) {
				for _, line := range lines {
					prefix, body, ok := strings.Cut(line, ":")
					if !ok {
						continue
					}
					var kind string
					switch prefix {
					case "0x20":
						kind = "disconnect"
					case "0x21":
						if structureSaidBB([]string{line}, marker) || structureSaidBB([]string{line}, "ADMIN_AFTER_BAN") {
							continue
						}
						kind = "disguised"
					case "0x79":
						kind = "chat"
					default:
						continue
					}
					buf := strings.NewReader(body)
					root, err := nbt.ReadUnnamed(buf)
					if err != nil {
						t.Fatalf("%s %q %s: %v", who, cmd, kind, err)
					}
					component, _ := root.(map[string]any)
					key, _ := component["translate"].(string)
					if kind == "disconnect" {
						if !banning || who != "Q" || key != "multiplayer.disconnect.banned" || buf.Len() != 0 {
							t.Fatalf("unexpected %s disconnect after %q: %#v", who, cmd, root)
						}
						disconnects++
					}
					if kind == "chat" && strings.HasPrefix(key, "chat.type.advancement") {
						continue
					}
					if who == "P" && key == "multiplayer.player.left" {
						left = true
					}
					evs = append(evs, who+":"+kind+" "+norm(numRe.ReplaceAllString(maskUUID(renderNBT(root, true)), "N")))
				}
			}
			collect("P", linesP)
			collect("Q", linesQ)
			if banning && (disconnects != 1 || !left) {
				t.Fatalf("ban Q disconnects=%d leave=%v %v", disconnects, left, evs)
			}
			out = append(out, evs)
		}
		return out
	}

	want := run(targets.vanilla)
	got := run(targets.mcgo)
	byWho := func(evs []string) (p, q []string) {
		for _, e := range evs {
			if strings.HasPrefix(e, "Q:") {
				q = append(q, e[2:])
			} else {
				p = append(p, e[2:])
			}
		}
		return p, q
	}
	for i, cmd := range cmds {
		// Order between two connections is delivery racy; per-connection
		// order is the comparable part.
		wantP, wantQ := byWho(want[i])
		gotP, gotQ := byWho(got[i])
		for side, pair := range map[string][2][]string{"P": {wantP, gotP}, "Q": {wantQ, gotQ}} {
			we, ge := pair[0], pair[1]
			if len(we) != len(ge) {
				t.Errorf("cmd %q %s: vanilla %v\n  mc-go %v", cmd, side, we, ge)
				continue
			}
			for j := range we {
				if we[j] != ge[j] {
					t.Errorf("cmd %q %s event %d:\n  vanilla %s\n  mc-go   %s", cmd, side, j, we[j], ge[j])
				}
			}
		}
	}
}
