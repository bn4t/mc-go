//go:build !linux && !darwin

package server

import "testing"

func capacityProcessUsage(*testing.T) capacityProcessSample {
	return capacityProcessSample{}
}
