package server

// commandSourceFrame is a simulation-owned command source snapshot. Neutral
// actor keys are never admitted as sessions or used as display names.
// Child execute frames retain permissions while rebinding spatial context
// and, for execute-as, the optional entity and display name.
type commandSourceFrame struct {
	// Original command text for arguments spanning multiple tokens.
	input string
	// Empty actor retains the original neutral-source binding.
	actor      string
	dim        *dimension
	pos        [3]float64
	rotation   [2]float32
	anchorEyes bool
	executor   *dataEntity
	display    component
	level      int
	output     func(component)
	// The connection that issued a player command stays fixed when
	// execute as rebinds the executor and display name.
	playerFeedback *Session
	admin          bool
	console        *consoleCommandResult
	rcon           bool
	remoteRcon     bool
	results        *commandExecutionResults
	forked         bool
}

type commandExecutionResults struct {
	completions int
	successes   int
	onSuccess   func()
}

const neutralCommandActor = "\x00command-source"

func (s *Server) commandFrame(actor string) *commandSourceFrame {
	frame := s.activeCommandSource
	if frame == nil || frame.actor != actor && !(frame.actor == "" && actor == neutralCommandActor) {
		return nil
	}
	return frame
}

func (s *Server) withCommandFrame(frame *commandSourceFrame, run func() reply) reply {
	if frame != nil && frame.results == nil {
		frame.results = &commandExecutionResults{}
	}
	previous := s.activeCommandSource
	s.activeCommandSource = frame
	defer func() { s.activeCommandSource = previous }()
	return run()
}

func executeSourceFrame(parent *commandSourceFrame, ctx *executeContext) *commandSourceFrame {
	if parent.results == nil {
		parent.results = &commandExecutionResults{}
	}
	child := *parent
	child.dim, child.pos, child.executor = ctx.dim, ctx.pos, ctx.ent
	child.rotation = ctx.rotation
	child.anchorEyes = ctx.anchorEyes
	// A nested execute can redirect a fork without opening a new
	// fork. The leaf must still deliver its reply to this recipient
	// before the next target is visited.
	child.forked = parent.forked || ctx.forked
	if ctx.ent != nil && ctx.ent != parent.executor {
		child.display = ctx.ent.nameComp()
	}
	return &child
}

func (s *Server) commandDisplayName(actor string) component {
	if frame := s.commandFrame(actor); frame != nil {
		return frame.display
	}
	if sess := s.findSessionByName(actor); sess != nil {
		return playerChatName(sess)
	}
	return literal(actor)
}

// Tie player feedback to the outer command only. Direct command calls,
// console dispatch, command blocks and functions keep their own sinks.
func (s *Server) runChatCommand(sess *Session, name string, display component, input string, fields []string) (reply, bool) {
	if s.permissionLevel(name) >= commandLevel(fields[0]) {
		if bad := s.validateCommandEnd(input, 0, fields[0], fields[1:]); bad != nil {
			return *bad, true
		}
	}
	if fields[0] != "execute" && fields[0] != "help" {
		return s.runCommand(name, fields[0], fields[1:])
	}
	source := s.functionSource(name)
	source.input = input
	source.level = s.permissionLevel(name)
	source.display = display
	source.playerFeedback = sess
	var ok bool
	r := s.withCommandFrame(source, func() reply {
		var out reply
		out, ok = s.runCommand(name, fields[0], fields[1:])
		return out
	})
	return r, ok
}

// finishSourceCommand counts executed leaves rather than their numeric
// results. Nested execute dispatches already delivered their leaf feedback.
func (s *Server) finishSourceCommand(source *commandSourceFrame, name string, before int, r reply) reply {
	if source.results == nil {
		source.results = &commandExecutionResults{}
	}
	if name == "execute" && source.results.completions != before {
		return r
	}
	failure := r.fail != nil || r.outcome == commandFailed || r.comp.commandFailure
	success := !failure && (r.outcome == commandSucceeded || r.hasResult)
	source.results.completions++
	if success {
		source.results.successes++
	}
	emit := func(c component, echo bool) {
		if failure && source.forked && r.fail == nil {
			return
		}
		if source.output != nil && (source.console != nil || failure || s.gameRuleBool("minecraft:send_command_feedback")) {
			source.output(c)
		}
		if echo && source.admin && !failure && (source.console != nil || source.rcon || s.gameRuleBool("minecraft:command_block_output")) {
			s.sendOpsEchoNamed(nil, source.display, c, r.omitFeedbackFor)
		}
	}
	if r.styled {
		emit(r.comp, r.opsEcho)
	} else if r.text != "" {
		emit(literal(r.text), false)
	}
	for i, extra := range r.extra {
		emit(extra, i < len(r.extraEcho) && r.extraEcho[i])
	}
	// A later fork can send inventory changes to the same observer.
	// Deliver this success and its operator echo before running that fork,
	// then retain only the result for stores and the outer command.
	if source.forked && source.playerFeedback != nil && !failure {
		s.sendCommandReplyNamed(source.playerFeedback, source.display, "", r)
		r.styled, r.text, r.extra, r.afterFeedback = false, "", nil, nil
	}
	// Commands send feedback before their result callback. Feedback can
	// itself update/reload a command minecart's synced base fields.
	if success && source.results.onSuccess != nil {
		source.results.onSuccess()
	}
	return r
}
