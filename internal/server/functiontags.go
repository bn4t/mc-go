package server

func (s *Server) loadFunctionTags() {
	definitions := make(map[string][]resourceTagEntry)
	applyResourceTagDefinitions(definitions, s.loadFolderResourceTags("function"))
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

func functionCallReply(scheduled component, res functionCallResult) reply {
	r := functionCommandReply(scheduled)
	for _, sig := range res.signals {
		r.extra = append(r.extra, translatable("commands.function.result", sig.fnID, int32(sig.value)))
		r.extraEcho = append(r.extraEcho, true)
	}
	if res.errReply != nil {
		r.extra = append(r.extra, res.errReply.comp)
		r.extraEcho = append(r.extraEcho, false)
		r.hasResult = true
		r.result = 0
		r.outcome = commandFailed
		return r
	}
	if res.returned {
		r.hasResult = true
		r.result = res.value
		if res.success {
			r.outcome = commandSucceeded
		} else {
			r.outcome = commandFailed
		}
	}
	return r
}

func (s *Server) runFunctionTag(player, id string) reply {
	return s.runFunctionTagWithArgs(player, id, nil)
}

func (s *Server) runFunctionTagWithArgs(player, id string, fnArgs map[string]any) reply {
	names := s.functionTags[id]
	if len(names) == 0 {
		r := componentReply(commandError("commands.function.scheduled.no_functions", id))
		r.hasResult = true
		r.outcome = commandFailed
		return r
	}
	res := s.executeFunctionCall(player, names, fnArgs, true)
	if len(names) == 1 {
		return functionCallReply(translatable("commands.function.scheduled.single", names[0]), res)
	}
	joined := component{text: ""}
	for i, name := range names {
		if i != 0 {
			joined.extra = append(joined.extra, component{color: "gray", text: ", "})
		}
		joined.extra = append(joined.extra, component{emptyKey: name})
	}
	return functionCallReply(translatable("commands.function.scheduled.multiple", joined), res)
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
