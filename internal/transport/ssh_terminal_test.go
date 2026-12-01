package transport

import (
	"slices"
	"strings"
	"testing"
)

func TestInteractiveShellCommandDirectAndSecurityOptions(t *testing.T) {
	cmd, err := (SSH{Target: "shinya@macbook-air.local", Port: 2222}).InteractiveShellCommand("")
	if err != nil {
		t.Fatal(err)
	}
	if cmd[0] != "/usr/bin/ssh" || cmd[1] != "-tt" {
		t.Fatalf("unexpected ssh invocation: %v", cmd)
	}
	for _, option := range []string{
		"StrictHostKeyChecking=yes",
		"PermitLocalCommand=no",
		"ClearAllForwardings=yes",
		"ForwardAgent=no",
		"RemoteCommand=none",
	} {
		if !slices.Contains(cmd, option) {
			t.Fatalf("missing required security option %q in %v", option, cmd)
		}
	}
	if slices.Contains(cmd, "BatchMode=yes") {
		t.Fatalf("interactive terminal should not force BatchMode=yes: %v", cmd)
	}
	if !slices.Contains(cmd, "-p") || !slices.Contains(cmd, "2222") {
		t.Fatalf("missing custom port in %v", cmd)
	}
	if cmd[len(cmd)-2] != "--" || cmd[len(cmd)-1] != "shinya@macbook-air.local" {
		t.Fatalf("target must follow -- separator: %v", cmd)
	}
}

func TestInteractiveShellCommandWorkdirQuotingAndValidation(t *testing.T) {
	dir := "/Users/shinya/it's a repo; touch /tmp/pwn"
	cmd, err := (SSH{Target: "shinya@air"}).InteractiveShellCommand(dir)
	if err != nil {
		t.Fatal(err)
	}
	remote := cmd[len(cmd)-1]
	wantPrefix := "cd -- '/Users/shinya/it'\\''s a repo; touch /tmp/pwn' || cd ~; exec \"${SHELL:-/bin/sh}\" -l"
	if remote != wantPrefix {
		t.Fatalf("unexpected remote command:\ngot:  %q\nwant: %q", remote, wantPrefix)
	}
	for _, bad := range []string{"/tmp/a\nb", "/tmp/a\rb", "/tmp/a\x00b"} {
		if _, err := (SSH{Target: "shinya@air"}).InteractiveShellCommand(bad); err == nil {
			t.Fatalf("expected invalid workdir %q to fail", bad)
		}
	}
	if _, err := (SSH{Target: "-oProxyCommand=bad"}).InteractiveShellCommand(""); err == nil {
		t.Fatal("expected option-like target to fail")
	}
}

func TestInteractiveShellCommandTailnetFailsClosedAndUsesProxySocket(t *testing.T) {
	base := SSH{TailnetPeer: "peer-1", Target: "shinya@100.88.0.102"}
	if _, err := base.InteractiveShellCommand(""); err == nil {
		t.Fatal("tailnet route without proxy socket must fail closed")
	}
	base.ProxySocket = "/tmp/shioji-tailnet/route.sock"
	cmd, err := base.InteractiveShellCommand("/srv/app")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd, " ")
	for _, want := range []string{
		"ProxyCommand=/usr/bin/nc -U '/tmp/shioji-tailnet/route.sock'",
		"ProxyJump=none",
		"ControlMaster=no",
		"ControlPath=none",
		"Port=22",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing tailnet proxy argument %q in %q", want, joined)
		}
	}
}
