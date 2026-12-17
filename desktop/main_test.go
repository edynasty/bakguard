package main

import "testing"

func TestIsCLISubcommandInvocation(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"BakGuard"}, false},
		{[]string{"BakGuard", "-psn_0_123456"}, false},
		{[]string{"BakGuard", "--preview-http", "127.0.0.1:18422"}, false},
		{[]string{"BakGuard", "-config", "/tmp/c.yaml"}, false},
		{[]string{"BakGuard", "hook", "pre-tool", "--harness", "antigravity"}, true},
		{[]string{"BakGuard", "check", "/tmp/foo.conf", "--json"}, true},
		{[]string{"BakGuard", "version"}, true},
	}
	for _, tc := range cases {
		if got := isCLISubcommandInvocation(tc.args); got != tc.want {
			t.Errorf("isCLISubcommandInvocation(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
