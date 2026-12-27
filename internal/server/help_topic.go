package server

import "strings"

// Keep the exact greedy topic. Smart usage prints this spelling as the
// prefix, even when the reader stops at an earlier node of the tree.
func (s *Server) helpTopic(player string, args []string) string {
	if frame := s.commandFrame(player); frame != nil && frame.input != "" {
		input := frame.input
		if root := len(splitCommandArgs(input)) - len(args) - 1; root >= 0 {
			start, end := tokenBounds(input, root)
			if input[start:end] == "help" && end < len(input) && input[end] == ' ' {
				return input[end+1:]
			}
		}
	}
	return strings.Join(args, " ")
}

func (s *Server) runHelp(player string, args []string) reply {
	level := s.permissionLevel(player)
	topic := s.helpTopic(player, args)
	if topic == "" {
		return helpReply(helpLines(level))
	}
	root, _, _ := strings.Cut(topic, " ")
	node, ok := helpRoot(root, level)
	if !ok {
		r := componentReply(commandError("commands.help.failed"))
		r.hasResult = true
		return r
	}
	node, _ = s.helpDescendant(node, topic, len(root))
	lines := make([]string, 0, len(node.children))
	for _, child := range node.children {
		lines = append(lines, "/"+topic+" "+helpUsage(child, node.flags&cmdNodeExecutable != 0))
	}
	return helpReply(lines)
}

func helpReply(lines []string) reply {
	if len(lines) == 0 {
		return reply{outcome: commandSucceeded, hasResult: true}
	}
	extra := make([]component, len(lines)-1)
	for i, line := range lines[1:] {
		extra[i] = literal(line)
	}
	r := componentReplyWith(literal(lines[0]), extra...)
	r.hasResult, r.result = true, len(lines)
	return r
}

// Use the same permission-specific nodes advertised in the Commands
// packet. Message and redirect roots are encoded separately at join.
func helpRoot(name string, level int) (commandBranch, bool) {
	if commandLevel(name) > level {
		return commandBranch{}, false
	}
	flags, branches := knownCommandBranches(name, level)
	switch name {
	case "xp", "tp", "tell", "w", "tm":
		return commandBranch{}, true
	case "me", "say", "teammsg", "msg":
		label := "message"
		if name == "me" {
			label = "action"
		}
		message := commandBranch{flags: cmdNodeArgument | cmdNodeExecutable, name: label, parser: "minecraft:message"}
		if name == "msg" {
			message = commandBranch{flags: cmdNodeArgument, name: "targets", parser: "minecraft:entity", properties: []byte{2}, children: []commandBranch{message}}
		}
		flags, branches = cmdNodeLiteral, []commandBranch{message}
	case "datapack":
		if level < 4 {
			var allowed []commandBranch
			for _, b := range branches {
				if b.name != "create" {
					allowed = append(allowed, b)
				}
			}
			branches = allowed
		}
	}
	return commandBranch{name: name, flags: flags, children: branches}, flags != 0
}

func helpLabel(b commandBranch) string {
	if b.flags&3 == cmdNodeArgument {
		return "<" + b.name + ">"
	}
	return b.name
}

// Follow required single children. Stop at a redirect, a choice, or
// the first optional continuation of an executable node.
func helpUsage(b commandBranch, optional bool) string {
	name := helpLabel(b)
	if optional {
		name = "[" + name + "]"
	}
	switch {
	case b.flags&cmdNodeRedirect != 0:
		if b.redirect == "" {
			return name + " ..."
		}
		return name + " -> " + b.redirect
	case len(b.children) == 0:
		return name
	case len(b.children) == 1 && b.flags&cmdNodeExecutable == 0:
		return name + " " + helpUsage(b.children[0], false)
	}
	labels := make([]string, len(b.children))
	for i, child := range b.children {
		labels[i] = helpLabel(child)
	}
	choices := strings.Join(labels, "|")
	if b.flags&cmdNodeExecutable != 0 {
		return name + " [" + choices + "]"
	}
	return name + " (" + choices + ")"
}

// A topic can have multiple arguments at the same position. A single
// entity can be a teleport destination, or the target of a following
// location. Prefer a complete match. If none consumes
// the topic, keep the first readable branch. Literals take precedence.
func (s *Server) helpDescendant(node commandBranch, topic string, offset int) (commandBranch, int) {
	if len(node.children) == 0 || offset+1 >= len(topic) || topic[offset] != ' ' || topic[offset+1] == ' ' {
		return node, offset
	}
	start, end := nextCommandArg(topic, offset+1)
	if start != offset+1 || start == end || end < len(topic) && topic[end] != ' ' {
		return node, offset
	}
	word := topic[start:end]
	for _, b := range node.children {
		if b.flags&3 == cmdNodeLiteral && b.name == word {
			return s.helpDescendant(b, topic, end)
		}
	}
	best, through := node, offset
	for _, b := range node.children {
		if b.flags&3 != cmdNodeArgument {
			continue
		}
		stop, ok := s.helpArgument(b, topic, start, end)
		if !ok {
			continue
		}
		child, read := s.helpDescendant(b, topic, stop)
		if read == len(topic) {
			return child, read
		}
		if through == offset {
			best, through = child, read
		}
	}
	return best, through
}
