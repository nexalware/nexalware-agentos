//go:build !windows

package tools

import "golang.org/x/sys/unix"

// freeSpace is the space left for files on the disk that holds folder.
func freeSpace(folder string) (uint64, bool) {
	var st unix.Statfs_t
	if unix.Statfs(folder, &st) != nil {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}
