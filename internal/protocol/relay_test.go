package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestRelayHandshakeErrorRedactsSSHDiagnostics(t *testing.T) {
	for detail, want := range map[string]string{
		"flag provided but not defined: -relay-bridge\nUsage of /Users/private/worker": "版本过旧",
		"dial unix /Users/private/via.sock: connect: no such file or directory":        "开启中转访问",
		"dial unix /Users/private/via.sock: connect: connection refused":               "开启中转访问",
		"unexpected /Users/private/worker error":                                       "无法连接中转服务",
	} {
		got := relayHandshakeError(errors.New(detail)).Error()
		if strings.Contains(got, "private") || !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
}
