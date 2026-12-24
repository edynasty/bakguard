//go:build !darwin

package daemon

func readSystemProxySnapshot() systemProxySnapshot {
	return systemProxySnapshot{}
}
