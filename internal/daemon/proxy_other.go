//go:build !darwin

package daemon

// ConfigureSystemProxy is a no-op on non-darwin platforms where standard proxy env vars apply.
func ConfigureSystemProxy() {}
