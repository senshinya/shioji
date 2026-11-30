package ui

import (
	n "github.com/egoist/mygo/ui"
	"shioji/internal/conversationui"
)

// Keep the prompt compact beside its underscore in the 20-DIP viewBox.
const commandTerminalIconPath = conversationui.CommandIconPath

var commandTerminalIcon = svg(commandTerminalIconPath)
var gitCommandIcon = newTranscriptIcon(conversationui.GitCommandIconPath)

func commandActivityIcon(command string) *n.SVG {
	if conversationui.IsGitCommand(command) {
		return gitCommandIcon
	}
	return transcriptCommandIcon
}
