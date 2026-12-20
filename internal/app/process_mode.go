package app

// ProcessMode affects local transcript presentation only.
type ProcessMode string

const (
	ProcessFull  ProcessMode = "full"
	ProcessFold  ProcessMode = "fold"
	ProcessFocus ProcessMode = "focus"
)

var ProcessModes = [...]ProcessMode{ProcessFull, ProcessFold, ProcessFocus}

func (m ProcessMode) Label() string {
	switch m {
	case ProcessFold:
		return "折叠过程"
	case ProcessFocus:
		return "专注"
	default:
		return "完整"
	}
}
