package server

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"mc-go/internal/nbt"
)

// RCON (Source-style remote console), matching the vanilla 26.2
// listener:
//   - wire: little-endian int32 length (not counting itself), int32
//     request id, int32 type, payload, two trailing NULs
//   - type 3 authenticates (payload = password); success echoes the id
//     in a type-2 packet, failure answers id -1 — and every later
//     packet on an unauthenticated connection also answers -1; the
//     connection stays open either way
//   - type 2 runs the payload as a command at level 4; the reply is
//     the flat text of every feedback message, concatenated, sent in
//     type-0 packets split at 4096 UTF-16 units before UTF-8 encoding
//   - any other type answers "Unknown request %x" (hex digits)

const (
	rconTypeCommand   = 2
	rconTypeAuth      = 3
	rconMaxReplyUnits = 4096
)

// Keep the dispatch actor stable for command callbacks.
const rconCommandActor = "RCON"
const rconSourceName = "Rcon"

// startRcon binds the RCON listener when a password is configured. It
// returns a stop func closing the listener and every open connection.
func (s *Server) startRcon() (func(), error) {
	if s.RconPassword == "" {
		return func() {}, nil
	}
	addr := s.RconAddr
	if addr == "" {
		addr = ":25575"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("rcon listen: %w", err)
	}
	r := &rconListener{srv: s, ln: ln, stop: make(chan struct{})}
	r.wg.Add(1)
	go func() { defer r.wg.Done(); r.accept() }()
	return r.close, nil
}

type rconListener struct {
	srv    *Server
	ln     net.Listener
	stop   chan struct{}
	conns  sync.Map
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (r *rconListener) accept() {
	for {
		c, err := r.ln.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			c.Close()
			return
		}
		r.conns.Store(c, struct{}{})
		r.wg.Add(1)
		r.mu.Unlock()
		go func() { defer r.wg.Done(); r.serve(c) }()
	}
}

func (r *rconListener) close() {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		close(r.stop)
		_ = r.ln.Close()
		r.conns.Range(func(k, _ any) bool { _ = k.(net.Conn).Close(); return true })
	}
	r.mu.Unlock()
	// The acceptor is included before it launches. An accepted connection
	// cannot register after closed or race a zero-count WaitGroup wait.
	r.wg.Wait()
}

func (r *rconListener) serve(c net.Conn) {
	defer func() {
		r.conns.Delete(c)
		c.Close()
	}()
	authed := false
	head := make([]byte, 4)
	for {
		if _, err := io.ReadFull(c, head); err != nil {
			return
		}
		n := int(int32(binary.LittleEndian.Uint32(head)))
		if n < 10 || n > 4096+64 {
			return // vanilla drops malformed lengths silently
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		id := int32(binary.LittleEndian.Uint32(body[:4]))
		typ := int32(binary.LittleEndian.Uint32(body[4:8]))
		payload := body[8:]
		if len(payload) >= 2 {
			payload = payload[:len(payload)-2]
		}
		switch typ {
		case rconTypeAuth:
			if string(payload) == r.srv.RconPassword {
				authed = true
				r.write(c, id, rconTypeCommand, "")
			} else {
				r.write(c, -1, rconTypeCommand, "")
			}
		case rconTypeCommand:
			if !authed {
				r.write(c, -1, rconTypeCommand, "")
				continue
			}
			r.write(c, id, 0, r.srv.rconRunWithSource(string(payload), true))
		default:
			r.write(c, id, 0, fmt.Sprintf("Unknown request %x", typ))
		}
	}
}

func (r *rconListener) write(c net.Conn, id, typ int32, payload string) {
	if len(payload) <= rconMaxReplyUnits && utf8.ValidString(payload) {
		_ = writeRconPacket(c, id, typ, payload)
		return
	}
	units := nbt.UTF16Units(payload)
	for start := 0; start < len(units); start += rconMaxReplyUnits {
		end := min(start+rconMaxReplyUnits, len(units))
		// Java substitutes '?' for each isolated surrogate in a packet,
		// including either half of a pair split across two packets.
		part := units[start:end]
		for i := 0; i < len(part); i++ {
			unit := part[i]
			switch {
			case unit >= 0xd800 && unit <= 0xdbff && i+1 < len(part) && part[i+1] >= 0xdc00 && part[i+1] <= 0xdfff:
				i++
			case unit >= 0xd800 && unit <= 0xdfff:
				part[i] = '?'
			}
		}
		if err := writeRconPacket(c, id, typ, string(utf16.Decode(part))); err != nil {
			return
		}
	}
}

func writeRconPacket(c net.Conn, id, typ int32, payload string) error {
	pkt := make([]byte, 12, len(payload)+14)
	binary.LittleEndian.PutUint32(pkt[:4], uint32(len(payload)+10))
	binary.LittleEndian.PutUint32(pkt[4:8], uint32(id))
	binary.LittleEndian.PutUint32(pkt[8:12], uint32(typ))
	pkt = append(pkt, payload...)
	pkt = append(pkt, 0, 0)
	_, err := c.Write(pkt)
	return err
}

// rconRun executes a command line as the RCON source and returns the
// flat text of the reply — every feedback message concatenated with no
// separator, parse-error context appended like a second message.
func (s *Server) rconRun(line string) string {
	return s.rconRunWithSource(line, false)
}

func (s *Server) rconRunWithSource(line string, remote bool) string {
	var result string
	s.simulationAction(func() { result = s.rconRunWithSourceOwned(line, remote) })
	return result
}

func (s *Server) rconRunOwned(line string) string {
	return s.rconRunWithSourceOwned(line, false)
}

func (s *Server) rconRunWithSourceOwned(line string, remote bool) string {
	if s.ShuttingDown() {
		return "Server closed"
	}
	fields := splitCommandArgs(line)
	if len(fields) == 0 {
		return ""
	}
	r, ok := s.runRconCommand(line, fields[0], fields[1:], remote)
	if !ok {
		r = reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
	}
	var b strings.Builder
	if r.styled {
		b.WriteString(r.comp.plain())
		for _, c := range r.extra {
			b.WriteString(c.plain())
		}
	} else {
		b.WriteString(r.text)
	}
	// RconConsoleSource sends flagged replies to operators as "[Rcon: ...]"
	// when broadcast-rcon-to-ops allows it.
	if !s.rconBroadcastDisabled {
		source := literal(rconSourceName)
		if r.opsEcho {
			s.sendOpsEchoNamed(nil, source, r.comp, r.omitFeedbackFor)
		}
		for i, c := range r.extra {
			if i < len(r.extraEcho) && r.extraEcho[i] {
				s.sendOpsEchoNamed(nil, source, c, r.omitFeedbackFor)
			}
		}
	}
	if r.fail != nil {
		b.WriteString(errorContext(line, r.fail.cursor(line)).plain())
	}
	return b.String()
}

func (s *Server) runRconCommand(input, name string, args []string, remote bool) (reply, bool) {
	if name == "weather" {
		if bad := weatherCommandSpacing(input, 0, args); bad != nil {
			return *bad, true
		}
	}
	switch name {
	case "clone", "data", "fill", "fillbiome", "loot", "setblock":
		if !remote {
			break
		}
		fallthrough
	case "effect", "execute", "experience", "gamemode", "setworldspawn", "spawnpoint", "summon", "weather", "xp":
		// The frame supplies the console's permissions and Overworld origin
		// to position and selector resolution. Its initial executor is empty.
		spawn := s.effectiveDefaultSpawnOwned()
		source := &commandSourceFrame{
			dim:        s.dims[dimOverworld],
			pos:        [3]float64{float64(spawn.pos[0]), float64(spawn.pos[1]), float64(spawn.pos[2])},
			display:    literal(rconSourceName),
			level:      4,
			admin:      !s.rconBroadcastDisabled,
			rcon:       true,
			remoteRcon: remote,
			input:      input,
		}
		var known bool
		r := s.withCommandFrame(source, func() reply {
			var out reply
			out, known = s.runCommand(neutralCommandActor, name, args)
			return out
		})
		// The frame delivered operator feedback for each leaf with its sender.
		r.opsEcho, r.extraEcho = false, nil
		return r, known
	}
	return s.runCommandAt(rconCommandActor, 4, name, args)
}
