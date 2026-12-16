//go:build !windows

package appservice

import (
	"os"
	"path/filepath"
	"syscall"
)

func statFSQuota(path string) (total, used, free int64, ok bool) {
	target := path
	for target != "" && target != string(filepath.Separator) {
		if _, err := os.Stat(target); err == nil {
			break
		}
		parent := filepath.Dir(target)
		if parent == target {
			break
		}
		target = parent
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(target, &st); err != nil {
		return 0, 0, 0, false
	}
	bsize := uint64(st.Bsize)
	totalU := st.Blocks * bsize
	freeU := st.Bavail * bsize
	var usedU uint64
	if totalU > freeU {
		usedU = totalU - freeU
	}
	return int64(totalU), int64(usedU), int64(freeU), totalU > 0
}
