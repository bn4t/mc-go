package server

import "testing"

func TestBugReportLinkURISyntax(t *testing.T) {
	for _, test := range []struct {
		value string
		valid bool
	}{
		{"http:issues[open]", true},
		{"https:///", true},
		{"https://#", true},
		{"https://", false},
		{"http:#issues", false},
		{"file:/issues", false},
		{"http://u@@host.invalid:registry/issues", true},
		{"http://a%2Fb.invalid/issues", true},
		{"HtTp://éxample.invalid/路径/😀?q=é", true},
		{"http://host.invalid/issues\u00a0open", false},
		{"http://host.invalid/issues[open]", false},
		{"http://host.invalid/issues%5bopen%5d?state=[open]#issue[1]", true},
		{"http://host.invalid/issues?state=%GG", false},
		{"http://host.invalid/issues#issue%", false},
		{"http://[fe80::1%eth_0]:65536/issues", true},
		{"http://[::ffff:192.168.001.001]/issues", true},
		{"http://[::ffff:192.168.256.001]/issues", false},
		{"http://[fe80::1%eth-0]/issues", false},
		{"http://[::1]:2147483648/issues", false},
		{"http://host.invalid:2147483648/issues", true},
	} {
		if got := validBugReportLink(test.value); got != test.valid {
			t.Errorf("validBugReportLink(%q) = %t, want %t", test.value, got, test.valid)
		}
	}
}
