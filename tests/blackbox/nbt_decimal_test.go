//go:build blackbox

package blackbox

import (
	"reflect"
	"strings"
	"testing"

	"mc-go/conformance"
)

// Include values on either side of both notation boundaries, the
// smallest subnormals and two low velocities from a walking creeper.
func TestNBTDecimalParity(t *testing.T) {
	const floats = "-0.0f,0.0f,1.0f,-1000000f,9999999f,10000000f,10000001f,-9999999f,-1.2e7f,2.5e12f,1.0e23f,0.001f,0.000999999f,0.0001f,-0.00000001f,3.271693870221347e-6f,4.1791078698612455e-18f,1e-40f,1e-43f,1e-45f,1.17549435e-38f,3.4028235e38f"
	const doubles = "-0.0d,0.0d,1.0d,-1000000d,9999999d,10000000d,10000001d,-9999999d,-1.2e7d,2.5e12d,1.0e23d,0.001d,0.000999999d,0.0001d,-0.00000001d,3.271693870221347e-6d,4.1791078698612455e-18d,1e-40d,1e-43d,1e-45d,1.17549435e-38d,3.4028235e38d,1e-323d,4.9e-324d,1.7976931348623157e308d,2.2250738585072014e-308d,9007199254740991d,0.9999999999999999d"
	const floatText = "[0.0f, 0.0f, 1.0f, -1000000.0f, 9999999.0f, 1.0E7f, 1.0000001E7f, -9999999.0f, -1.2E7f, 2.5E12f, 1.0E23f, 0.001f, 9.99999E-4f, 1.0E-4f, -1.0E-8f, 3.271694E-6f, 4.179108E-18f, 1.0E-40f, 9.9E-44f, 1.4E-45f, 1.1754944E-38f, 3.4028235E38f]"
	const doubleText = "[0.0d, 0.0d, 1.0d, -1000000.0d, 9999999.0d, 1.0E7d, 1.0000001E7d, -9999999.0d, -1.2E7d, 2.5E12d, 1.0E23d, 0.001d, 9.99999E-4d, 1.0E-4d, -1.0E-8d, 3.271693870221347E-6d, 4.1791078698612455E-18d, 1.0E-40d, 1.0E-43d, 1.0E-45d, 1.17549435E-38d, 3.4028235E38d, 9.9E-324d, 4.9E-324d, 1.7976931348623157E308d, 2.2250738585072014E-308d, 9.007199254740991E15d, 0.9999999999999999d]"
	var reference []any
	withRelationPair(t, func(t *testing.T, d *combatClock, _ *conformance.PlayClient) {
		var replies []any
		check := func(command, key, text string) {
			t.Helper()
			args := relReplies(t, d, command, "commands.data."+key)[0]
			if text != "" && (len(args) == 0 || mobKBComponentTextBB(args[len(args)-1]) != text) {
				t.Fatalf("%s returned %v want %q", command, args, text)
			}
			replies = append(replies, args)
		}
		const get = "data get storage mcgo:probe"
		const change = "data modify storage mcgo:probe text set string storage mcgo:probe "
		check("data merge storage mcgo:probe {f:["+floats+"],d:["+doubles+"]}", "storage.modified", "")
		check(get+" f", "storage.query", floatText)
		check(get+" d", "storage.query", doubleText)
		check(get, "storage.query", "{d: "+doubleText+", f: "+floatText+"}")
		for _, pair := range [][2]string{
			{"f[15]", "3.271694E-6f"}, {"f[19]", "1.4E-45f"},
			{"d[3]", "-1000000.0d"}, {"d[6]", "1.0000001E7d"},
			{"d[13]", "1.0E-4d"}, {"d[22]", "9.9E-324d"},
		} {
			check(change+pair[0], "storage.modified", "")
			check(get+" text", "storage.query", `"`+pair[1]+`"`)
		}
		for i, value := range []string{floatText, doubleText} {
			check(change+[]string{"f", "d"}[i], "modify.expected_value", strings.ReplaceAll(value, " ", ""))
			check(get+" text", "storage.query", `"9.9E-324d"`)
		}
		if len(replies) != 20 {
			t.Fatalf("received %d replies", len(replies))
		}
		if reference == nil {
			reference = replies
			return
		}
		for i, reply := range replies {
			if !reflect.DeepEqual(reference[i], reply) {
				t.Fatalf("reply %d components %v want %v", i, reply, reference[i])
			}
		}
	})
}
