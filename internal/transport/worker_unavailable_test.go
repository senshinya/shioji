package transport

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"testing"
)

func TestProcessConnClassifiesOpenSSHExitCodes(t *testing.T) {
	cases := []struct {
		name              string
		script            string
		wantWorkerUnavail bool
	}{
		{name: "remote command not found 127", script: "echo 'shioji-worker: not found' >&2; exit 127", wantWorkerUnavail: true},
		{name: "remote worker socket failure 1", script: "echo 'connect failed' >&2; exit 1", wantWorkerUnavail: true},
		{name: "remote clean EOF 0", script: "exit 0", wantWorkerUnavail: true},
		{name: "openssh transport failure 255", script: "echo 'Connection refused' >&2; exit 255", wantWorkerUnavail: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command("/bin/sh", "-c", tc.script)
			conn, err := dialProcess(cmd)
			if err != nil {
				t.Fatalf("dialProcess: %v", err)
			}
			conn.classifySSH = true
			defer conn.Close()

			buf := make([]byte, 32)
			_, err = conn.Read(buf)
			if err == nil {
				t.Fatal("expected read error")
			}
			if got := IsWorkerUnavailable(err); got != tc.wantWorkerUnavail {
				t.Fatalf("IsWorkerUnavailable(%v) = %v, want %v", err, got, tc.wantWorkerUnavail)
			}
		})
	}
}

func TestSSHTCPCommandEnforcesSecurityInvariants(t *testing.T) {
	s := SSH{Target: "dev@example.com", Port: 2222}
	cmd, err := s.tcpCommand(context.Background(), "127.0.0.1", 8080)
	if err != nil {
		t.Fatalf("tcpCommand: %v", err)
	}
	if !slices.Contains(cmd.Args, "StrictHostKeyChecking=yes") {
		t.Fatalf("missing StrictHostKeyChecking=yes: %v", cmd.Args)
	}
	if !slices.Contains(cmd.Args, "RemoteCommand=none") || !slices.Contains(cmd.Args, "PermitLocalCommand=no") {
		t.Fatalf("missing RemoteCommand=none / PermitLocalCommand=no: %v", cmd.Args)
	}
	if idx := slices.Index(cmd.Args, "-W"); idx < 0 || idx+1 >= len(cmd.Args) || cmd.Args[idx+1] != "127.0.0.1:8080" {
		t.Fatalf("missing -W 127.0.0.1:8080: %v", cmd.Args)
	}

	tailnetMissing := SSH{Target: "dev@100.88.0.5", TailnetPeer: "peer-1"}
	if _, err := tailnetMissing.tcpCommand(context.Background(), "127.0.0.1", 8080); err == nil {
		t.Fatal("expected Tailnet without ProxySocket to fail closed")
	}

	tailnetOK := SSH{Target: "dev@100.88.0.5", TailnetPeer: "peer-1", ProxySocket: "/tmp/shioji-tailnet.sock"}
	cmd, err = tailnetOK.tcpCommand(context.Background(), "localhost", 3000)
	if err != nil {
		t.Fatalf("tailnet tcpCommand: %v", err)
	}
	if !slices.Contains(cmd.Args, "ProxyJump=none") || !slices.Contains(cmd.Args, "ControlMaster=no") {
		t.Fatalf("missing tailnet fail-closed options: %v", cmd.Args)
	}

	for _, badHost := range []string{"", "-oProxyCommand=id", "a b", "host/path", "host\nfoo"} {
		if _, err := s.tcpCommand(context.Background(), badHost, 8080); err == nil {
			t.Fatalf("expected bad host %q to be rejected", badHost)
		}
	}
	for _, badPort := range []int{0, -1, 65536} {
		if _, err := s.tcpCommand(context.Background(), "127.0.0.1", badPort); err == nil {
			t.Fatalf("expected bad port %d to be rejected", badPort)
		}
	}
	if !IsWorkerUnavailable(workerUnavailableError("worker stopped", errors.New("exit 1"))) {
		t.Fatal("workerUnavailableError should match IsWorkerUnavailable")
	}
}
