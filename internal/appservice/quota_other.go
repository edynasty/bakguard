//go:build windows

package appservice

func statFSQuota(_ string) (total, used, free int64, ok bool) {
	return 0, 0, 0, false
}
