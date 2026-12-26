//go:build blackbox

package blackbox

import (
	"crypto/sha256"
	"fmt"
	"testing"

	"mc-go/conformance"
	"mc-go/internal/protocol"
	"mc-go/internal/server"
	"mc-go/internal/world"
)

func TestDropStatisticsOrderParity(t *testing.T) {
	runMobAirProbe(t, "Tallies", func(p *mobAirProbe) {
		c, t := p.client, p.t
		p.command("gamemode creative")
		enableInventoryClock(p.entityReachProbe)
		idle := func(conformance.Packet) {}
		names := make([]string, len(world.ItemIDs)+1)
		for name, id := range world.ItemIDs {
			if id > 0 && id < int32(len(names)) {
				names[id] = name
			}
		}
		drop, ok := server.CustomStatID("drop")
		if !ok {
			t.Fatal("drop")
		}
		if drop != 24 {
			t.Fatalf("custom drop ID %d", drop)
		}
		// Each digest covers every (category, ID) pair in a 26.2 response,
		// one byte per field for this fixture. Check values independently.
		// Vary the item selection on the way down to exercise bucket ties
		// that depend on the earlier 197-row response.
		counts := make(map[int32]int32)
		var actions, lastTime int32
		for frame, tc := range []struct {
			n, offset int
			order     string
		}{
			{0, 0, "5b990a544e19141942e260f4d1e6eeca8e4aa35e69cad4abe6ab653a0c064453"},
			{1, 0, "a3803ac682b840c5c148f6119e38bf942f46d81054a1f6c46df9a6037558678d"},
			{6, 0, "27040033910bbbeac034b280e32d6a8aaf6f95df8c1ca4b87af46508f87133c3"},
			{7, 0, "4c2ebe37f20ef59277e3f1e3975df232159e9fd6ee7d9094da2c12d4448d3833"},
			{8, 0, "b97ea3b364c6c42c4be5a0e23f5df8c84b634dd2b90b483110579c8aa11c67e9"},
			{12, 0, "51115956b88ccdc0efd592653098167b53ed278c176b48ecd7a681e5b5ac10d5"},
			{18, 0, "3ee3960feddd34fbe982def11c4bfd19c6ac5fc5a321673bb5a02125e1331283"},
			{19, 0, "cf58e1f0e5f1742d85df62b9a214b1968a038604fda69f91e08765a474117bd5"},
			{20, 0, "a325f6fecf1f17e95c0dfeff80c017130a20f1826a7c67362f421557c8e6506e"},
			{23, 0, "6b697b7441631e9178eb7708fd1c2bd7b7cdba2b6fecd853113b9a4ed73875a6"},
			{24, 0, "4c90c49f0d7dd47a4f464411cd7bd99e9bf24608ecc361fcee2687d85074bc25"},
			{40, 0, "27af289a0b9f769dbea35cf95e1fbf478550b736f767a03e2068ace33f6eafed"},
			{43, 0, "0efe5fa0c6df26b1e1db01bdc567955ec67ad830cc3a2b01f003457f70396fe4"},
			{44, 0, "6d8aa111505e29878df817affe8571f0da0bdc3ea410fbfcd9973d27bb1eee02"},
			{76, 0, "7c438da79df197becc1ecbbeac6d2955f925090e97515951322a8cfc6bf8169d"},
			{91, 0, "75801428c474601579529594acecc1bb7211d3ceadeb0cbfd323746b81dd0286"},
			{92, 0, "dff43b2fb6d2b88496af13eea9c7d5860e281428c32860913c1b8dbd451d85aa"},
			{150, 0, "85a43c959eb6e72036bb8abdd72ec696bad8b4286142fc1e22c14025a998148f"},
			{187, 0, "7c04db85d6634f1b1bfa6d6933a52bb09e0305176b36f57ce5edd1cbb2d5e378"},
			{188, 0, "b08e1daeaa7673b70228e827bfe5bc846097040bbc2f108ea1a371cb8464375e"},
			{192, 0, "d51a61f05d894c8c69a216fbb9666c100fdaf468804f06fe15f13075a0bb4a83"},
			{8, 0, "b97ea3b364c6c42c4be5a0e23f5df8c84b634dd2b90b483110579c8aa11c67e9"},
			{1, 0, "a3803ac682b840c5c148f6119e38bf942f46d81054a1f6c46df9a6037558678d"},
			{20, 0, "a325f6fecf1f17e95c0dfeff80c017130a20f1826a7c67362f421557c8e6506e"},
			{0, 0, "5b990a544e19141942e260f4d1e6eeca8e4aa35e69cad4abe6ab653a0c064453"},
			{5, 23, "04a4f2b0f4aa67974ec722ef99f6d1447f527d5d0cc17d1ceba7b140feceb2d7"},
			{6, 6, "b876dad57c17b832f5057e184efb21306cc1e6ce4c0ef545d872f875bafdb930"},
			{7, 6, "00c8b09fe4b378933dbd8962af0a1ba449b292b4c9ec5eb57d14ad459f210836"},
			{8, 114, "799fe6cc0f508dc573d48ebceb404f787dcbc06eacbad142b8549084859061a8"},
			{9, 97, "6f7a492422811a5fa111c0926e759352f9af94d508b2c2274323859674a311c4"},
			{10, 80, "dcba94c2b776f2cc8ec901a5a93f817cbe86b7d7ef2c17ad438c843a0fede12d"},
			{11, 63, "58a9edb4bd993f1a29df8fa57250ba9a1f50d932d0cca48379dc8b1051400f6b"},
			{12, 46, "bb6d932a083f7c3476e3056d5a48f569990cf834a8ed7a369b6ef92bfa817688"},
			{13, 29, "4054cfd6dd072e94f9eb8a24bf6dce3655720df96bbfabe9794cf9c83f1075f2"},
			{15, 12, "e67332e9f022405c8c03de9d051c5e94fbe6cce943c28277c277f4b73d02e35f"},
			{17, 12, "f2f4576f0c87fa7c032aa9d943f4950974e6a907b112af79b699d2388ca102b8"},
			{18, 3, "e9473b4f17683b16d936c298593b4d35fcea7c0b449dfff440b4414a35a29bb1"},
			{19, 3, "9f1cb9b56df9368646a7658ce4f5f27f5ff70212b132673624a63000110a545c"},
			{22, 45, "317a0ead9c4d0be56ff16730b02d420ea70d727f04603450d729845819acaf8d"},
			{23, 56, "a24b71ef82450488ca8d58d018fabc3ec0d2880752ca3453d3cc0363b25e8211"},
			{24, 5, "3c379337d438c25a2bcd68ed36850342cc081df30287751d8dd4027532a7d98e"},
			{30, 2, "c0b5e0a9084da4542fd15bbfcb64477938ef366f389fe566bd08db65badbdb32"},
			{32, 5, "7f3262b5cc1bd6685ad1b274178b745b7f6c4e973c38c927d7c33a8502043357"},
		} {
			n := tc.n
			amount := int32(1 + frame%3)
			pending := make(map[int32]int32)
			waitInventoryFrames(p.entityReachProbe, idle)
			for i := 0; i < n; i++ {
				id := (i*17+tc.offset)%227 + 1
				counts[int32(id)] += amount
				pending[int32(id)] = counts[int32(id)]
				actions++
				sendCreativeBudgetStack(t, c, 36, names[id], amount)
				var b protocol.Buffer
				b.VarInt(3)
				b.Position(0, 0, 0)
				b.Byte(1)
				b.VarInt(int32(frame*512 + i + 1))
				sendChatWirePacket(t, c, server.IDPlayPlayerActionSB, b.Bytes())
			}
			phase := fmt.Sprintf("drops-%d", frame)
			rows := giveAwardStats(t, c, phase, idle)
			var order []byte
			var tick int32
			for _, r := range rows {
				switch {
				case r.cat == 8 && r.id >= 1 && r.id <= 4:
					if r.val <= lastTime || tick != 0 && tick != r.val {
						t.Fatalf("%s timer %+v, previous %d other %d", phase, r, lastTime, tick)
					}
					tick = r.val
				case r.cat == 8 && r.id == drop:
					if r.val != actions || n == 0 {
						t.Fatalf("%s drop count %d after %d actions", phase, r.val, actions)
					}
				case r.cat == 5 && pending[r.id] > 0:
					if r.val != pending[r.id] {
						t.Fatalf("%s item %d dropped %d, want %d", phase, r.id, r.val, pending[r.id])
					}
					delete(pending, r.id)
				default:
					t.Fatalf("%s unexpected stat %+v", phase, r)
				}
				order = append(order, byte(r.cat), byte(r.id))
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(order)); got != tc.order || len(pending) != 0 {
				t.Fatalf("%s order %s, want %s, missing %v, rows %+v", phase, got, tc.order, pending, rows)
			}
			lastTime = tick
			p.command("kill @e[type=item]")
		}
	})
}
