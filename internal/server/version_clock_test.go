package server

import (
	"testing"
	"time"
)

func TestVersionBuildTimeZones(t *testing.T) {
	for _, tc := range []struct {
		zone *time.Location
		want string
	}{
		{time.UTC, "Tue Jun 16 12:01:27 UTC 2026"},
		{time.FixedZone("CEST", 2*3600), "Tue Jun 16 14:01:27 CEST 2026"},
		{time.FixedZone("EDT", -4*3600), "Tue Jun 16 08:01:27 EDT 2026"},
		{time.FixedZone("NZST", 12*3600), "Wed Jun 17 00:01:27 NZST 2026"},
	} {
		if got := versionBuildTime(tc.zone); got != tc.want {
			t.Errorf("%s build time %q, want %q", tc.zone, got, tc.want)
		}
	}
}
