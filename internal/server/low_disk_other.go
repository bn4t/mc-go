//go:build !linux && !darwin

package server

func worldDiskSpaceLow(string) bool { return false }
