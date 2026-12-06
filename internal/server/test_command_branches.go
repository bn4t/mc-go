package server

import "mc-go/internal/protocol"

func testCommandBranches() []commandBranch {
	const arg = cmdNodeArgument | cmdNodeExecutable
	const literal = cmdNodeLiteral | cmdNodeExecutable
	var registry protocol.Buffer
	registry.String("minecraft:test_instance")
	tests := func(children ...commandBranch) []commandBranch {
		return []commandBranch{{flags: arg, name: "tests", parser: "minecraft:resource_selector", properties: registry.Bytes(), children: children}}
	}
	unbounded := func(flags byte, name string, children ...commandBranch) commandBranch {
		return commandBranch{flags: flags, name: name, parser: "brigadier:integer", properties: []byte{0}, children: children}
	}
	untilFailed := commandBranch{flags: arg, name: "untilFailed", parser: "brigadier:bool"}
	repetitions := integerArgumentWithMinimum("numberOfTimes", 0)
	repetitions.children = []commandBranch{untilFailed}
	rotation := untilFailed
	rotation.children = []commandBranch{unbounded(arg, "rotationSteps", unbounded(arg, "testsPerRow"))}
	fullRun := repetitions
	fullRun.children = []commandBranch{rotation}
	return []commandBranch{
		{flags: cmdNodeLiteral, name: "run", children: tests(fullRun)},
		{flags: cmdNodeLiteral, name: "runmultiple", children: tests(unbounded(arg, "amount"))},
		{flags: literal, name: "runthese", children: []commandBranch{repetitions}},
		{flags: literal, name: "runclosest", children: []commandBranch{repetitions}},
		{flags: literal, name: "runthat", children: []commandBranch{repetitions}},
		{flags: literal, name: "runfailed", children: []commandBranch{
			{flags: arg, name: "onlyRequiredTests", parser: "brigadier:bool", children: []commandBranch{fullRun}}, fullRun,
		}},
		{flags: cmdNodeLiteral, name: "verify", children: tests()},
		{flags: cmdNodeLiteral, name: "locate", children: tests()},
		{flags: literal, name: "resetclosest"},
		{flags: literal, name: "resetthese"},
		{flags: literal, name: "resetthat"},
		{flags: literal, name: "clearthat"},
		{flags: literal, name: "clearthese"},
		{flags: literal, name: "clearall", children: []commandBranch{unbounded(arg, "radius")}},
		{flags: literal, name: "stop"},
		{flags: literal, name: "pos", children: []commandBranch{{flags: arg, name: "var", parser: "brigadier:string", properties: []byte{0}}}},
		{flags: cmdNodeLiteral, name: "create", children: []commandBranch{{flags: arg | cmdNodeSuggestions, name: "id", parser: "minecraft:resource_location", children: []commandBranch{
			unbounded(arg, "width", unbounded(cmdNodeArgument, "height", unbounded(arg, "depth"))),
		}}}},
	}
}
