//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
)

func TestSectionChangeOrderParity(t *testing.T) {
	runMobAirProbe(t, "TallWall", func(p *mobAirProbe) {
		t, c := p.t, p.client
		enableInventoryClock(p.entityReachProbe)
		// Each fill starts with a fresh section and a known traversal.
		// The digests cover the packed section, count and all ordered entries.
		for i, shape := range []struct {
			x, y, z int
			digest  string
		}{
			{2, 1, 1, "952758bce7826dec8d8acf1402a1e7097fd1ea256da198b14a003af54ff5d97c"},
			{3, 1, 1, "3045cbfae42492a515d65c2dee2393792713e4b5b8e2d03553a99f9721a1995a"},
			{4, 1, 1, "dc9a5b283cccf3a40c9a1cc03386f66c3d066ffb08036f41eb1e51e13d334c59"},
			{8, 1, 1, "7d370138ae56357e80a5563b9e01c82bc9976b839654f2d89061d6f4405d61df"},
			{16, 1, 1, "39c5b73bb80a67cffcc0fa0078c0546f088d71e640fd590aeab159a180348289"},
			{8, 3, 1, "210dfd126592edf8e04a8c9d7c70b996bdac6f4de0e4a6565eb877667bddc53c"},
			{5, 5, 1, "ca946e01fd9e46c7a81e944088731712edf79ea6a410ab96da9a0581535e7ad2"},
			{16, 2, 1, "8bc5f55871881049d97bf61da3f2b6fce7e45c8421e716d1fdc1986e81e111b6"},
			{16, 3, 1, "add9ad33fa4f749be71b45ef3a6d49ffbf4d56fce03414b111cc2b6f53450fe0"},
			{7, 7, 1, "fd1c6499194ca50b948f3f117ece4ec1a74299a3fdb808f72b4e9e095c6f6b66"},
			{16, 4, 1, "addfa3bb120d3f971c73b82baff6e1ea04b09b5d5abaa44b25760665e0905568"},
			{16, 6, 1, "017da1b5bc1eb1d42b1016d8b459ee7c9e5837179309af4d716f69fdccfb267b"},
			{14, 7, 1, "3b872af39adf6ea05bd2c2badcc57a52b9cc84d017446d51ed8c85628b5b0206"},
			{16, 8, 1, "ddaaad1d0829d301850772ad30ec8db251219894ebe11ffb6112d2298d03e80a"},
			{16, 16, 1, "0bfd0f8a0305746a9fe374a1eb25c8b8243135fc524f3d20daa5dec7635a7fdd"},
			{16, 16, 2, "c5f46ca4ab47b9758c0cba82e073aadc44f98da144374595dab779628179dac2"},
			{16, 16, 4, "7fb8dcbbc458c792d4bf8558bbdaf14f8007b55288027be2e9ea7409c60edfe4"},
			{16, 16, 8, "e011fa0a6ead4c58967a842c5b9a5028d3d088ca5f3b87c8a4fc4a7682f8a977"},
			{16, 16, 16, "9cc859ff49ecc2463941e7270061219dd253c1eebd42c772ad6303adf4307111"},
		} {
			x, y, z := shape.x, shape.y, shape.z
			base := i*16 + 16
			cmd := fmt.Sprintf("fill 0 %d 0 %d %d %d stone", base, x-1, base+y-1, z-1)
			if err := c.Command(cmd); err != nil {
				t.Fatal(err)
			}
			var replies []conformance.Packet
			var bodies [][]byte
			observe := func(q conformance.Packet) {
				switch q.ID {
				case 0x54:
					bodies = append(bodies, append([]byte(nil), q.Data...))
				case server.IDPlaySystemChatCB:
					replies = append(replies, q)
				}
			}
			if err := compactSaveFence(p.ctx, c, fmt.Sprintf("shape-%d", i), observe); err != nil {
				t.Fatal(err)
			}
			movingBorderReply(t, replies, "commands.fill.success")
			waitInventoryFrames(p.entityReachProbe, observe)
			if len(bodies) != 1 {
				t.Fatalf("%d %v got %d sections", i, shape, len(bodies))
			}
			body := bodies[0]
			r := protocol.NewPacketReader(body)
			packed, e := r.Long()
			n, err := r.VarInt()
			if e != nil || err != nil || packed != int64(base>>4) || int(n) != x*y*z {
				t.Fatalf("case %d section %x count %d", i, packed, n)
			}
			seen := make(map[int64]bool, n)
			for range n {
				v, err := r.VarLong()
				if err != nil || v>>12 != int64(server.StateStone) {
					t.Fatalf("entry %x %v", v, err)
				}
				pos := v & 4095
				if seen[pos] || int(pos>>8) >= x || int(pos&15) >= y || int((pos>>4)&15) >= z {
					t.Fatalf("shape %v unexpected position %03x", shape, pos)
				}
				seen[pos] = true
			}
			if r.Remaining() != 0 {
				t.Fatalf("trailing bytes %d", r.Remaining())
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(body)); got != shape.digest {
				t.Fatalf("case %d %dx%dx%d body digest %s want %s", i, x, y, z, got, shape.digest)
			}
		}
	})
}
