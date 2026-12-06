package server

import (
	"fmt"
	"math"

	"mc-go/internal/protocol"
)

type commandBranch struct {
	flags      byte
	name       string
	parser     string
	properties []byte
	suggestion string
	redirect   string
	children   []commandBranch
}

func timeCommandBranches(defaultClock bool) []commandBranch {
	var nonnegativeTime, signedTime, rate, timeline protocol.Buffer
	nonnegativeTime.Int(0)
	signedTime.Int(math.MinInt32)
	rate.Byte(3) // both Float bounds are present
	rate.Float(.00001)
	rate.Float(1000)
	timeline.String("minecraft:timeline")
	executable := byte(cmdNodeLiteral | cmdNodeExecutable)
	arg := byte(cmdNodeArgument | cmdNodeExecutable)
	suggest := arg | cmdNodeSuggestions

	query := []commandBranch{
		{flags: executable, name: "time"},
		{flags: suggest, name: "timeline", parser: "minecraft:resource", properties: timeline.Bytes(),
			children: []commandBranch{{flags: executable, name: "repetition"}}},
	}
	if defaultClock {
		query = append(query, commandBranch{flags: executable, name: "gametime"})
	}
	branches := []commandBranch{
		{flags: cmdNodeLiteral, name: "set", children: []commandBranch{
			{flags: arg, name: "time", parser: "minecraft:time", properties: nonnegativeTime.Bytes()},
			{flags: suggest, name: "timemarker", parser: "minecraft:resource_location"},
		}},
		{flags: cmdNodeLiteral, name: "add", children: []commandBranch{
			{flags: arg, name: "time", parser: "minecraft:time", properties: signedTime.Bytes()},
		}},
		{flags: executable, name: "pause"},
		{flags: executable, name: "resume"},
		{flags: cmdNodeLiteral, name: "rate", children: []commandBranch{
			{flags: arg, name: "rate", parser: "brigadier:float", properties: rate.Bytes()},
		}},
		{flags: cmdNodeLiteral, name: "query", children: query},
	}
	if defaultClock {
		var clock protocol.Buffer
		clock.String("minecraft:world_clock")
		branches = append(branches, commandBranch{flags: cmdNodeLiteral, name: "of", children: []commandBranch{
			{flags: cmdNodeArgument, name: "clock", parser: "minecraft:resource",
				properties: clock.Bytes(), children: timeCommandBranches(false)},
		}})
	}
	return branches
}

func encodeCommandBranches(profile *javaProfile, first int32, roots map[string]int32, branches []commandBranch) ([]int32, [][]byte, error) {
	var nodes [][]byte
	var encode func([]commandBranch) ([]int32, error)
	encode = func(branches []commandBranch) ([]int32, error) {
		indexes := make([]int32, 0, len(branches))
		for _, branch := range branches {
			index := len(nodes)
			indexes = append(indexes, first+int32(index))
			nodes = append(nodes, nil)
			children, err := encode(branch.children)
			if err != nil {
				return nil, err
			}
			var b protocol.Buffer
			b.Byte(branch.flags)
			writeCommandChildren(&b, children)
			if branch.flags&cmdNodeRedirect != 0 {
				// An unnamed destination is the graph root.
				var target int32
				if branch.redirect != "" {
					var ok bool
					target, ok = roots[branch.redirect]
					if !ok {
						return nil, fmt.Errorf("command branch %q redirects to missing root %q", branch.name, branch.redirect)
					}
				}
				b.VarInt(target)
			}
			b.String(branch.name)
			if branch.parser != "" {
				parserID, err := profile.builtinRegistryID("minecraft:command_argument_type", branch.parser)
				if err != nil {
					return nil, err
				}
				b.VarInt(parserID)
				b.Raw(branch.properties)
			}
			if branch.flags&cmdNodeSuggestions != 0 {
				suggestion := branch.suggestion
				if suggestion == "" {
					suggestion = "minecraft:ask_server"
				}
				b.String(suggestion)
			}
			nodes[index] = b.Bytes()
		}
		return indexes, nil
	}
	children, err := encode(branches)
	return children, nodes, err
}

func writeCommandChildren(b *protocol.Buffer, children []int32) {
	b.VarInt(int32(len(children)))
	for _, index := range children {
		b.VarInt(index)
	}
}
