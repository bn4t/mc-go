//go:build linux || darwin

package server

import "syscall"

func worldDiskSpaceLow(path string) bool {
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil || stats.Bsize <= 0 {
		return false
	}

	return lowWorldSpace(uint64(stats.Bavail), uint64(stats.Bsize))
}

// The warning is strictly below 64 MiB available to this account.
// Compare the last low byte as a block count to avoid a product overflow.
func lowWorldSpace(blocks, size uint64) bool {
	const threshold = 64 << 20
	return size != 0 && blocks <= (threshold-1)/size
}
