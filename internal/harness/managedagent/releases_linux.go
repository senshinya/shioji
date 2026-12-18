//go:build !android

package managedagent

import "runtime"

// Pinned upstream digests from the Codex release, Claude manifest and Node
// SHASUMS256.txt. A Linux host must never install the bundled Darwin tools.
func init() {
	switch runtime.GOARCH {
	case "amd64":
		Codex = Release{"codex", "0.177.3", "https://github.com/openai/codex/releases/download/rust-v0.177.3/codex-package-x86_64-unknown-linux-musl.tar.zst", "574e1162676303e8df246a8a7a781788a2bbfe878d832333478a52af7c775fda", "bin/codex", 141939241}
		Antigravity = Release{"antigravity", "1.6.0", "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.0-6289397793030144/linux-x64/cli_linux_x64.tar.gz", "fa87f972d284c69cc2dad2ed3f080c7a3ef2293ab49798ac6f338acd7db8b4c6", "antigravity", 129748436}
		Claude = Release{"claude-code", "2.1.321", "https://downloads.claude.ai/claude-code-releases/2.1.321/linux-x64/claude", "426c33815ca6645a772f722fbff10dbf2cbdb124a8aeab733c1365dbf8bbf61f", "claude", 341910032}
		ClaudeNode = Release{"claude-sdk-node", "22.23.5", "https://nodejs.org/dist/v22.23.5/node-v22.23.5-linux-x64.tar.gz", "c54118104acc524633b5abe106bbf44a53126ec8b4e5fa105cb92b5d7de8a1a1", "node-v22.23.5-linux-x64/bin/node", 56856114}
	case "arm64":
		Codex = Release{"codex", "0.177.3", "https://github.com/openai/codex/releases/download/rust-v0.177.3/codex-package-aarch64-unknown-linux-musl.tar.zst", "5fda5aafa3b0f43462508a58bd711dc4c0847d7918d898ef2f976fce2022715a", "bin/codex", 141707953}
		Antigravity = Release{"antigravity", "1.6.0", "https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.0-6289397793030144/linux-arm/cli_linux_arm64.tar.gz", "b638ca47e4d6accf481455061cd8108daea8b89ac92f76594aa06ded6a3b4ae8", "antigravity", 118936667}
		Claude = Release{"claude-code", "2.1.321", "https://downloads.claude.ai/claude-code-releases/2.1.321/linux-arm64/claude", "6bea0633074627ba79328e00115ed0588c3acf906a8463612b25db696dbfd3f0", "claude", 341501368}
		ClaudeNode = Release{"claude-sdk-node", "22.23.5", "https://nodejs.org/dist/v22.23.5/node-v22.23.5-linux-arm64.tar.gz", "8bd3dc69eee8f3f226315a80d7d1d4faccf217a4c8fae500168ac2e38f3bdba3", "node-v22.23.5-linux-arm64/bin/node", 56713682}
	}
}
