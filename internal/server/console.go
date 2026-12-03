package server

import "strings"

type consoleCommandResult struct {
	lines []string
	stop  bool
}

// RunConsoleCommand executes one dedicated console line under simulation
// ownership. The host writes the returned lines before handling a stop request.
func (s *Server) RunConsoleCommand(line string) (lines []string, stop bool) {
	line = strings.TrimPrefix(strings.TrimSpace(line), "/")
	fields := splitCommandArgs(line)
	if len(fields) == 0 {
		return nil, false
	}
	var result consoleCommandResult
	s.simulationAction(func() {
		if s.ShuttingDown() {
			return
		}
		spawn := s.effectiveDefaultSpawnOwned()
		source := &commandSourceFrame{
			dim:     s.defaultSpawnDimension(spawn.dimension),
			pos:     [3]float64{float64(spawn.pos[0]), float64(spawn.pos[1]), float64(spawn.pos[2])},
			display: literal("Server"),
			level:   4,
			output:  func(message component) { result.lines = append(result.lines, message.plain()) },
			admin:   !s.consoleBroadcastDisabled,
			console: &result,
		}
		r := s.withCommandFrame(source, func() reply {
			if r, known := s.runCommandAt(neutralCommandActor, source.level, fields[0], fields[1:]); known {
				return r
			}
			r := reply{comp: unknownCommand(), styled: true, fail: &failMark{}}
			return s.finishSourceCommand(source, fields[0], source.results.completions, r)
		})
		if r.fail != nil {
			result.lines = append(result.lines, errorContext(line, r.fail.cursor(line)).plain())
		}
	})
	return result.lines, result.stop
}
