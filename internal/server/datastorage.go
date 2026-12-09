package server

import (
	"strconv"
	"strings"
)

// /data storage — get, merge, remove, modify — against the global
// CommandStorage map. Vanilla resolves a missing id to an empty
// compound rather than failing, so queries on fresh storage reply
// with the {} collapse. Replies measured on 26.2: a read answers
// commands.data.storage.query with the id as an {"":id} compound and
// the pretty tag; every write answers commands.data.storage.modified
// with the id as a bare string argument.
func (s *Server) runDataStorage(player string, args []string) reply {
	if len(args) < 3 {
		return componentReply(commandError("command.unknown.command"))
	}
	id, valid := commandStorageID(args[2])
	if !valid {
		return errToken("argument.id.invalid", 3)
	}
	modified := func() reply {
		return opsEchoReply(translatable("commands.data.storage.modified", id))
	}

	switch args[0] {
	case "get":
		var target any = s.storageRead(id)
		if len(args) > 3 {
			steps, ok := parseNBTPath(args[3])
			if !ok {
				return componentReply(commandError("command.unknown.command"))
			}
			var found bool
			target, found = nbtGet(target, steps)
			if !found {
				return componentReply(commandError("arguments.nbtpath.nothing_found", args[3]))
			}
		}
		r := componentReply(translatable("commands.data.storage.query",
			nestedCompound{key: "", value: id},
			component{extra: nbtPrettyElems(target), text: ""}))
		r.result, r.hasResult = nbtResult(target), true
		return r

	case "merge":
		if len(args) < 4 {
			return componentReply(commandError("command.unknown.command"))
		}
		tg, _, perr := parseSNBTCompound(args[3], 0)
		if perr != nil || tg == nil || tg.kind != snbtCompound {
			return componentReply(commandError("command.unknown.command"))
		}
		m := s.storageRead(id)
		nbtMergeInto(m, snbtToValue(tg))
		s.storageSet(id, m)
		return modified()

	case "remove":
		if len(args) < 4 {
			return componentReply(commandError("command.unknown.command"))
		}
		steps, ok := parseNBTPath(args[3])
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		m := s.storageRead(id)
		if !nbtRemove(m, steps) {
			return componentReply(commandError("commands.data.merge.failed"))
		}
		s.storageSet(id, m)
		return modified()

	case "modify":
		// data modify storage <id> <path> <op> <source> — the same
		// set/merge/append/prepend/insert ops and value|from|string
		// sources the entity and block scopes take.
		if len(args) < 7 {
			return componentReply(commandError("command.unknown.command"))
		}
		steps, ok := parseNBTPath(args[3])
		if !ok {
			return componentReply(commandError("command.unknown.command"))
		}
		op := args[4]
		rest := args[5:]
		sourceToken := 6
		var insertIdx int
		if op == "insert" {
			v, err := strconv.Atoi(rest[0])
			if err != nil || len(rest) < 2 {
				return componentReply(commandError("command.unknown.command"))
			}
			insertIdx = v
			rest = rest[1:]
			sourceToken++
		}
		val, serr := s.modifySource(player, rest, sourceToken)
		if serr != nil {
			return *serr
		}
		m := s.storageRead(id)
		if !nbtModify(m, steps, op, insertIdx, val) {
			return componentReply(commandError("commands.data.merge.failed"))
		}
		s.storageSet(id, m)
		return modified()
	}
	return componentReply(commandError("command.unknown.command"))
}

// storageRead returns the id's compound or an empty fresh map — vanilla
// resolves a missing id to {} without creating the entry.
func (s *Server) storageRead(id string) map[string]any {
	id, valid := commandStorageID(id)
	if !valid {
		return map[string]any{}
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if m := s.storage[id]; m != nil {
		return m
	}
	return map[string]any{}
}

// storageExists reports whether the id was written — `execute if data
// storage <id>` reads true only for storage that exists.
func (s *Server) storageExists(id string) bool {
	id, valid := commandStorageID(id)
	if !valid {
		return false
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	_, ok := s.storage[id]
	return ok
}

// storageWrite returns the id's live compound, creating the entry.
func (s *Server) storageWrite(id string) map[string]any {
	id, valid := commandStorageID(id)
	if !valid {
		return map[string]any{}
	}
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	m := s.storage[id]
	if m == nil {
		m = map[string]any{}
		s.storage[id] = m
		s.rememberStorageNamespaceLocked(id)
	}
	return m
}

// storageSet commits an update and drops entries that became empty.
func (s *Server) storageSet(id string, value map[string]any) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()
	if len(value) == 0 {
		delete(s.storage, id)
	} else {
		s.storage[id] = value
		s.rememberStorageNamespaceLocked(id)
	}
}

func (s *Server) rememberStorageNamespaceLocked(id string) {
	if s.storageNamespaces == nil {
		s.storageNamespaces = map[string]struct{}{}
	}
	namespace, _, _ := strings.Cut(id, ":")
	s.storageNamespaces[namespace] = struct{}{}
}

// storageCompound resolves a `from storage`/`string storage` source:
// the id's compound (empty when nobody wrote it) or a path inside it.
func (s *Server) storageCompound(id string) map[string]any {
	return s.storageRead(id)
}
