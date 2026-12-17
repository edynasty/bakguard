//go:build darwin

package daemon

import "testing"

func TestParseScutilProxyOutputAndBypass(t *testing.T) {
	sample := `<dictionary> {
  ExceptionsList : <array> {
    0 : 127.0.0.1
    1 : 192.168.0.0/16
    2 : localhost
    3 : *.local
    4 : <local>
  }
  HTTPEnable : 1
  HTTPPort : 7897
  HTTPProxy : 127.0.0.1
  HTTPSEnable : 1
  HTTPSPort : 7897
  HTTPSProxy : 127.0.0.1
  SOCKSEnable : 1
  SOCKSPort : 7897
  SOCKSProxy : 127.0.0.1
}
`
	snap := parseScutilProxyOutput(sample)
	if snap.httpURL != "http://127.0.0.1:7897" {
		t.Fatalf("unexpected httpURL: %q", snap.httpURL)
	}
	if snap.httpsURL != "http://127.0.0.1:7897" {
		t.Fatalf("unexpected httpsURL: %q", snap.httpsURL)
	}
	if snap.socksURL != "socks5://127.0.0.1:7897" {
		t.Fatalf("unexpected socksURL: %q", snap.socksURL)
	}
	if !matchesNoProxy("127.0.0.1", snap.noProxy) {
		t.Fatal("expected 127.0.0.1 to match noProxy")
	}
	if !matchesNoProxy("192.168.1.50", snap.noProxy) {
		t.Fatal("expected 192.168.1.50 to match CIDR noProxy")
	}
	if !matchesNoProxy("my-mac.local", snap.noProxy) {
		t.Fatal("expected *.local to match noProxy")
	}
	if matchesNoProxy("www.googleapis.com", snap.noProxy) {
		t.Fatal("did not expect www.googleapis.com to bypass proxy")
	}
}
