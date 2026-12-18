//go:build !windows

package collector

import "syscall"

func readRootDisk() (used, total uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0, 0
	}
	total = st.Blocks * uint64(st.Bsize)
	avail := st.Bavail * uint64(st.Bsize)
	if total >= avail {
		used = total - avail
	}
	return used, total
}
