package server

func (s *Server) loadFunctionTags() {
	definitions := make(map[string][]resourceTagEntry)
	applyResourceTagDefinitions(definitions, loadFolderResourceTags(s.WorldDir, "function"))
	s.functionTags = resolveResourceTags(definitions, s.functions)
	s.functionTagLoadPending = true
}

func (s *Server) functionTagsStep() {
	if s.functionTagLoadPending {
		s.functionTagLoadPending = false
		s.runServerFunctionList(s.functionTags["minecraft:load"])
	}
	s.runServerFunctionList(s.functionTags["minecraft:tick"])
}

// Nonempty function calls without /return produce feedback but do not invoke
// the enclosing execute-store result consumer.
func functionCommandReply(c component) reply {
	r := opsEchoReply(c)
	r.outcome = commandOutcomeUnknown
	return r
}

func (s *Server) runFunctionTag(player, id string) reply {
	names := s.functionTags[id]
	s.executeFunctionNames(player, names, true)
	switch len(names) {
	case 0:
		r := componentReply(commandError("commands.function.scheduled.no_functions", id))
		r.hasResult = true
		r.outcome = commandFailed
		return r
	case 1:
		return functionCommandReply(translatable("commands.function.scheduled.single", names[0]))
	}
	joined := component{text: ""}
	for i, name := range names {
		if i != 0 {
			joined.extra = append(joined.extra, component{color: "gray", text: ", "})
		}
		joined.extra = append(joined.extra, component{emptyKey: name})
	}
	return functionCommandReply(translatable("commands.function.scheduled.multiple", joined))
}

func (s *Server) runServerFunctionList(names []string) {
	if len(names) == 0 {
		return
	}
	sx, sy, sz := s.WorldSpawn()
	frame := commandSourceFrame{dim: s.dims[dimOverworld], pos: [3]float64{float64(floor(sx)), float64(floor(sy)), float64(floor(sz))}, display: literal("Server"), level: functionPermLevel}
	s.withCommandFrame(&frame, func() reply {
		for _, name := range names {
			s.executeFunctionNames(neutralCommandActor, []string{name}, false)
		}
		return reply{}
	})
}
