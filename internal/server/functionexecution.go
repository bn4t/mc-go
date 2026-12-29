package server

import "strings"

// functionFrame tracks one active function call's nesting depth, unwind target
// depth, and return-value callback (vanilla ExecutionContext Frame).
type functionFrame struct {
	depth        int
	discardDepth int
	fnID         string
	returned     bool
	onResult     func(success bool, value int)
}

func (f *functionFrame) deliver(success bool, value int) {
	if f == nil {
		return
	}
	f.returned = true
	if f.onResult != nil {
		f.onResult(success, value)
	}
}

type functionResultSignal struct {
	fnID  string
	value int
}

type functionCallResult struct {
	returned bool
	success  bool
	value    int
	signals  []functionResultSignal
	errReply *reply
}

// Function work is simulation-owned. Calls expand onto an explicit stack so a
// recursive resource consumes the native command budget without Go recursion.
type functionAction struct {
	actor           string
	source          *commandSourceFrame
	frame           *functionFrame
	lines           []string
	names           []string
	instLines       [][]string
	index           int
	call            bool
	returnParent    bool
	fallthroughTask bool
	finalize        func()
	onMemberResult  func(fnID string, success bool, value int)
	cost            int
}

type functionExecution struct {
	remaining                     int
	head, pendingCost, stagedCost int
	stack, staged                 []functionAction
	stopMarkers                   []int
	currentFrame                  *functionFrame
	inLine                        bool
	inExecuteLeaf                 bool
	inNestedExecute               bool
	inReturnRun                   bool
	directExecute                 bool
}

func (s *Server) functionSource(actor string) *commandSourceFrame {
	var source commandSourceFrame
	if parent := s.commandFrame(actor); parent != nil {
		source = *parent
	} else {
		source.dim = s.dimOf(actor)
		source.pos = s.execOrigin(actor)
		source.display = s.commandDisplayName(actor)
		if sess := s.findSessionByName(actor); sess != nil {
			_, _, _, yaw, pitch, _ := sess.Pos()
			source.rotation = [2]float32{yaw, pitch}
			if sess.execPos != nil {
				source.pos = *sess.execPos
			}
			source.executor = sess.execEnt
			if source.executor == nil {
				source.executor = &dataEntity{sess: sess}
			} else {
				source.display = source.executor.nameComp()
			}
		}
	}
	source.actor = actor
	source.level = functionPermLevel
	source.output, source.admin, source.playerFeedback = nil, false, nil
	source.results = &commandExecutionResults{}
	return &source
}

// A direct body /function line already paid its call unit. An execute leaf
// and each additional tag member need their own call unit instead.
func (s *Server) executeFunctionNames(actor string, names []string, command bool) {
	s.executeFunctionCall(actor, names, nil, command)
}

func (s *Server) executeFunctionCall(actor string, names []string, args map[string]any, command bool) functionCallResult {
	var res functionCallResult
	if len(names) == 0 {
		return res
	}
	readyNames := make([]string, 0, len(names))
	readyLines := make([][]string, 0, len(names))
	for _, name := range names {
		rawLines := s.functions[name]
		inst, errRep := s.instantiateFunction(name, rawLines, args)
		if errRep != nil {
			res.errReply = errRep
			break
		}
		readyNames = append(readyNames, name)
		readyLines = append(readyLines, inst)
	}
	if len(readyNames) == 0 {
		return res
	}
	q := s.functionExecution
	firstCost := 1
	if command && q != nil && q.inLine && !q.inExecuteLeaf {
		firstCost = 0
	}
	if q != nil && firstCost > q.remaining-q.stagedCost {
		return res
	}
	var parentFrame *functionFrame
	parentDepth := 0
	inReturn := false
	if q != nil {
		parentFrame = q.currentFrame
		if parentFrame != nil {
			parentDepth = parentFrame.depth
		}
		inReturn = q.inReturnRun
	}
	callFrame := &functionFrame{depth: parentDepth, discardDepth: parentDepth}
	if parentFrame != nil {
		callFrame.discardDepth = parentFrame.discardDepth
	}
	// Direct body `function ...` lines without modifiers or `/return run`
	// stage onto the explicit stack so deep recursion consumes zero Go stack.
	if q != nil && q.currentFrame != nil && q.inLine && !q.inExecuteLeaf && !q.inNestedExecute && !q.inReturnRun && res.errReply == nil {
		action := functionAction{
			actor:     actor,
			source:    s.functionSource(actor),
			frame:     callFrame,
			names:     readyNames,
			instLines: readyLines,
			call:      true,
			cost:      firstCost,
		}
		q.staged = append(q.staged, action)
		q.stagedCost += firstCost
		return res
	}
	isSilent := parentFrame != nil
	var actions []functionAction
	callAction := functionAction{
		actor:        actor,
		source:       s.functionSource(actor),
		frame:        callFrame,
		names:        readyNames,
		instLines:    readyLines,
		call:         true,
		returnParent: inReturn,
		cost:         firstCost,
	}
	switch {
	case inReturn:
		callAction.onMemberResult = func(fnID string, success bool, value int) {
			if !isSilent {
				res.signals = append(res.signals, functionResultSignal{fnID: fnID, value: value})
			}
			res.returned = true
			res.success = success
			res.value = value
			if parentFrame != nil {
				parentFrame.deliver(success, value)
			}
		}
		actions = append(actions, callAction)
		if res.errReply == nil {
			ftFrame := parentFrame
			if ftFrame == nil {
				ftFrame = callFrame
			}
			actions = append(actions, functionAction{
				frame:           ftFrame,
				fallthroughTask: true,
			})
		}
	case len(names) == 1:
		callAction.onMemberResult = func(fnID string, success bool, value int) {
			if !isSilent {
				res.signals = append(res.signals, functionResultSignal{fnID: fnID, value: value})
			}
			res.returned = true
			res.success = success
			res.value = value
		}
		actions = append(actions, callAction)
	default:
		anyResult := false
		sum := 0
		callAction.onMemberResult = func(fnID string, success bool, value int) {
			if !isSilent {
				res.signals = append(res.signals, functionResultSignal{fnID: fnID, value: value})
			}
			anyResult = true
			sum += value
		}
		actions = append(actions, callAction)
		if res.errReply == nil {
			actions = append(actions, functionAction{
				frame: callFrame,
				finalize: func() {
					if anyResult {
						res.returned = true
						res.success = true
						res.value = sum
					}
				},
			})
		}
	}
	if q == nil {
		q = &functionExecution{remaining: s.gameRuleInt("minecraft:max_command_sequence_length")}
		s.functionExecution = q
		defer func() { s.functionExecution = nil }()
		q.push(actions)
		s.drainFunctionExecution(q)
		return res
	}
	stopIdx := len(q.stopMarkers)
	q.stopMarkers = append(q.stopMarkers, len(q.stack))
	prevInLine, prevDirect, prevLeaf, prevNested, prevReturnRun, prevFrame := q.inLine, q.directExecute, q.inExecuteLeaf, q.inNestedExecute, q.inReturnRun, q.currentFrame
	prevStaged, prevStagedCost := q.staged, q.stagedCost
	q.staged, q.stagedCost = nil, 0
	q.push(actions)
	q.inLine, q.directExecute, q.inExecuteLeaf, q.inNestedExecute, q.inReturnRun = false, false, false, false, false
	s.drainFunctionExecutionTo(q, stopIdx)
	q.stopMarkers = q.stopMarkers[:stopIdx]
	q.inLine, q.directExecute, q.inExecuteLeaf, q.inNestedExecute, q.inReturnRun, q.currentFrame = prevInLine, prevDirect, prevLeaf, prevNested, prevReturnRun, prevFrame
	if len(prevStaged) > 0 {
		q.staged = append(prevStaged, q.staged...)
		q.stagedCost += prevStagedCost
	}
	return res
}

func (s *Server) drainFunctionExecution(q *functionExecution) {
	s.drainFunctionExecutionTo(q, -1)
}

func (s *Server) drainFunctionExecutionTo(q *functionExecution, stopIdx int) {
	for len(q.stack) > q.head {
		if stopIdx >= 0 && len(q.stack) <= q.stopMarkers[stopIdx] {
			break
		}
		last := len(q.stack) - 1
		action := q.stack[last]
		q.stack[last] = functionAction{}
		q.stack = q.stack[:last]
		q.pendingCost -= action.cost
		if action.cost > q.remaining {
			break
		}
		q.remaining -= action.cost
		if action.fallthroughTask {
			if action.frame != nil {
				action.frame.deliver(false, 0)
				q.discardAtDepth(action.frame.discardDepth)
			}
			continue
		}
		if action.finalize != nil {
			action.finalize()
			continue
		}
		if action.call {
			name := action.names[action.index]
			var lines []string
			if action.instLines != nil {
				lines = action.instLines[action.index]
			} else {
				lines = s.functions[name]
			}
			if action.index+1 < len(action.names) {
				next := action
				next.index++
				next.cost = 1
				q.appendAction(next)
			}
			childDepth := 1
			if action.frame != nil {
				childDepth = action.frame.depth + 1
			}
			discardDepth := childDepth
			if action.returnParent {
				if action.frame != nil {
					discardDepth = action.frame.discardDepth
				} else {
					discardDepth = 0
				}
			}
			childFrame := &functionFrame{
				depth:        childDepth,
				discardDepth: discardDepth,
				fnID:         name,
			}
			if action.onMemberResult != nil {
				cb := action.onMemberResult
				fnID := name
				childFrame.onResult = func(success bool, value int) {
					cb(fnID, success, value)
				}
			}
			if len(lines) != 0 {
				member := *action.source
				member.results = &commandExecutionResults{}
				q.appendAction(functionAction{actor: action.actor, source: &member, frame: childFrame, lines: lines, cost: 1})
			}
			q.trimBudget()
			continue
		}
		line := action.lines[action.index]
		if action.index+1 < len(action.lines) {
			next := action
			next.index++
			q.appendAction(next)
		}
		fields := splitCommandArgs(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		q.inLine = true
		q.currentFrame = action.frame
		q.directExecute = functionDirectExecute(fields)
		s.runFunctionLine(action, fields)
		q.inLine = false
		q.currentFrame = nil
		q.push(q.staged)
		q.staged = nil
		q.stagedCost = 0
	}
}

// discardAtDepth unwinds all queued and staged actions at frame depth >= depth,
// mirroring vanilla ExecutionContext.discardAtDepthOrHigher(depth).
func (q *functionExecution) discardAtDepth(depth int) {
	for len(q.stack) > q.head {
		top := q.stack[len(q.stack)-1]
		if top.frame == nil || top.frame.depth < depth {
			break
		}
		q.pendingCost -= top.cost
		q.stack[len(q.stack)-1] = functionAction{}
		q.stack = q.stack[:len(q.stack)-1]
	}
	if q.head == len(q.stack) {
		q.stack = q.stack[:0]
		q.head = 0
	}
	if len(q.staged) > 0 {
		kept := q.staged[:0]
		q.stagedCost = 0
		for _, a := range q.staged {
			if a.frame != nil && a.frame.depth >= depth {
				continue
			}
			kept = append(kept, a)
			q.stagedCost += a.cost
		}
		q.staged = kept
	}
}

func (q *functionExecution) push(actions []functionAction) {
	end, cost := len(actions), 0
	for i, action := range actions {
		if cost+action.cost > q.remaining {
			end = i
			break
		}
		cost += action.cost
	}
	for i := end - 1; i >= 0; i-- {
		q.appendAction(actions[i])
	}
	q.trimBudget()
}

func (q *functionExecution) appendAction(action functionAction) {
	if len(q.stack) == cap(q.stack) && q.head != 0 {
		length := len(q.stack) - q.head
		copy(q.stack, q.stack[q.head:])
		clear(q.stack[length:])
		q.stack = q.stack[:length]
		for i := range q.stopMarkers {
			q.stopMarkers[i] -= q.head
			if q.stopMarkers[i] < 0 {
				q.stopMarkers[i] = 0
			}
		}
		q.head = 0
	}
	q.stack = append(q.stack, action)
	q.pendingCost += action.cost
}

// Every pending action has a minimum charge. Work below a prefix that
// already exhausts the remaining budget cannot run, including after a
// recursive fork inserts more work. A moving head avoids repeated copies.
func (q *functionExecution) trimBudget() {
	for q.pendingCost > q.remaining && q.head < len(q.stack) {
		q.pendingCost -= q.stack[q.head].cost
		q.stack[q.head] = functionAction{}
		q.head++
	}
	if q.head == len(q.stack) {
		q.stack = q.stack[:0]
		q.head = 0
	}
}

// Execute modifiers consume a body action, and their resulting commands
// consume leaf actions. Function leaves enqueue their calls so a child's body
// runs before the next fork's call; ordinary leaves finish synchronously.
func (s *Server) functionExecuteLeaf(actor string, sub []string, run func() reply) reply {
	q := s.functionExecution
	if q == nil || !q.inLine {
		return run()
	}
	// Pure `execute run` redirects collapse to the body's command action.
	// Nested execute syntax is still the same compiled command chain.
	if q.directExecute || len(sub) != 0 && sub[0] == "execute" {
		if !q.directExecute {
			prev := q.inNestedExecute
			q.inNestedExecute = true
			defer func() { q.inNestedExecute = prev }()
		}
		return run()
	}
	if s.functionLeafQueues(sub) {
		previous := q.inExecuteLeaf
		q.inExecuteLeaf = true
		defer func() { q.inExecuteLeaf = previous }()
		return run()
	}
	if q.remaining <= 0 {
		return reply{}
	}
	q.remaining--
	return run()
}

func (s *Server) functionLeafQueues(sub []string) bool {
	if len(sub) < 2 || sub[0] != "function" {
		return false
	}
	if strings.HasPrefix(sub[1], "#") {
		id, ok := jigsawIdentifier(sub[1][1:])
		return ok && len(s.functionTags[id]) != 0
	}
	_, ok := s.functions[normalizeID(sub[1])]
	return ok
}

// Existing player helpers also consult these session-scoped fields. Bind them
// only for the action; actual position/dimension changes remain persistent.
func (s *Server) runFunctionLine(action functionAction, fields []string) reply {
	if sess := s.findSessionByName(action.actor); sess != nil {
		previousEntity, previousPosition := sess.execEnt, sess.execPos
		sess.execEnt, sess.execPos = action.source.executor, &action.source.pos
		defer func() { sess.execEnt, sess.execPos = previousEntity, previousPosition }()
	}
	return s.withCommandFrame(action.source, func() reply {
		r, _ := s.runCommandAt(action.actor, functionPermLevel, fields[0], fields[1:])
		return r
	})
}

func functionDirectExecute(fields []string) bool {
	if len(fields) < 2 || fields[0] != "execute" || fields[1] != "run" {
		return false
	}
	for len(fields) >= 2 && fields[0] == "execute" && fields[1] == "run" {
		fields = fields[2:]
	}
	return len(fields) != 0 && fields[0] != "execute"
}
