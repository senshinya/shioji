//go:build !android

package managedagent

import "runtime"

// Pinned upstream digests from the Codex release, Claude manifest and Node
// SHASUMS256.txt. A Linux host must never install the bundled Darwin tools.
func init() {
	switch runtime.GOARCH {
	case "amd64":
		Codex = Release{"codex", "0.172.0", "https://github.com/openai/codex/releases/download/rust-v0.172.0/codex-package-x86_64-unknown-linux-musl.tar.zst", "40e15ab97830b71a642a4b7328ca4c301bf0b5e0faafe68aaa6e1a94b04ff15f", "bin/codex", 147808355}
		Claude = Release{"claude-code", "2.1.312", "https://downloads.claude.ai/claude-code-releases/2.1.312/linux-x64/claude", "4f4178ce41d83e23341ebfbaecdbcf8ea6bf7baea0690025abe49eeec3a5d01d", "claude", 293592432}
		ClaudeNode = Release{"claude-sdk-node", "22.23.5", "https://nodejs.org/dist/v22.23.5/node-v22.23.5-linux-x64.tar.gz", "c54118104acc524633b5abe106bbf44a53126ec8b4e5fa105cb92b5d7de8a1a1", "node-v22.23.5-linux-x64/bin/node", 56856114}
	case "arm64":
		Codex = Release{"codex", "0.172.0", "https://github.com/openai/codex/releases/download/rust-v0.172.0/codex-package-aarch64-unknown-linux-musl.tar.zst", "eb625b6136908e9e5f70de33ef416698cefb7043f49fd5ae154c5ba5943d34ea", "bin/codex", 147428599}
		Claude = Release{"claude-code", "2.1.312", "https://downloads.claude.ai/claude-code-releases/2.1.312/linux-arm64/claude", "dc4af28917455e009d26704b82a438353a06149e825b6cdf782908b2d28661f5", "claude", 293462200}
		ClaudeNode = Release{"claude-sdk-node", "22.23.5", "https://nodejs.org/dist/v22.23.5/node-v22.23.5-linux-arm64.tar.gz", "8bd3dc69eee8f3f226315a80d7d1d4faccf217a4c8fae500168ac2e38f3bdba3", "node-v22.23.5-linux-arm64/bin/node", 56713682}
	}
}
