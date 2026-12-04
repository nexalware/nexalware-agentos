//go:build windows

package tools

import "golang.org/x/sys/windows"

// freeSpace is the space left for files on the disk that holds folder.
func freeSpace(folder string) (uint64, bool) {
	path, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return 0, false
	}
	var free uint64
	if windows.GetDiskFreeSpaceEx(path, &free, nil, nil) != nil {
		return 0, false
	}
	return free, true
}
