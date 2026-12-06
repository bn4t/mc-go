//go:build linux || darwin

package server

import "syscall"

func worldDiskSpaceLow(path string) bool {
	const warningBytes = 64 << 20
	var stats syscall.Statfs_t
	if err := syscall.Statfs(path, &stats); err != nil || stats.Bsize <= 0 {
		return false
	}
	// Compare block counts to avoid overflowing a bytes-available product.
	blockBytes := uint64(stats.Bsize)
	return stats.Bavail < (warningBytes+blockBytes-1)/blockBytes
}
