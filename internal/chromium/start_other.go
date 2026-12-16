//go:build !darwin || ios

package chromium

import "os"

func lockVersion(string, bool) *os.File { return nil }

func Start(string) func() { return func() {} }
