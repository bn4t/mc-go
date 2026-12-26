package server

import (
	"encoding/hex"
	"mc-go/internal/world"
	"testing"
)

// A fresh DATA block with a saved author. The query adds components
// between mirror and ignoreEntities in the native key order.
func TestStructureBlockPacketFieldOrder(t *testing.T) {
	s := simulationTestServer(t)
	d := s.dims[dimOverworld]
	pos := world.Pos{X: 9, Y: -55, Z: 11}
	s.simulationAction(func() {
		state, ok := world.BlockStateOf("structure_block", map[string]string{"mode": "data"})
		if !ok {
			t.Fatal("no structure block state")
		}
		s.setSilentBlock(d, pos, state)
		g := s.structureBlockAt(d, pos)
		g.fields["author"] = "Keeper"
		const lead = "0a0800086d6574616461746100000800066d6972726f7200044e4f4e45"
		const fields = "01000e69676e6f7265456e74697469657301010007706f776572656400040004736565640000" +
			"000000000000080006617574686f7200064b6565706572080008726f746174696f6e00044e4f" +
			"4e45030004706f7358000000000800046d6f6465000444415441030004706f73590000000103" +
			"000573697a655800000000030004706f735a00000000050009696e746567726974793f800000" +
			"01000773686f77616972000800046e616d6500000100067374726963740003000573697a6559" +
			"0000000003000573697a655a0000000001000f73686f77626f756e64696e67626f780100"
		update, err := encodeBlockEntityUpdateTag("structure_block", g.fields)
		if err != nil || hex.EncodeToString(update) != lead+fields {
			t.Fatalf("structure update %x, %v", update, err)
		}
		tag, err := s.blockQueryTag(d, pos)
		if err != nil || hex.EncodeToString(tag) != lead+"0a000a636f6d706f6e656e747300"+fields {
			t.Fatalf("structure query %x, %v", tag, err)
		}
	})
}
