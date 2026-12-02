// The Runtime.app executable is a native service host, never a GUI frontend.
package main

import (
	"fmt"
	"os"
	"shioji/internal/runtimehost"
)

func main() {
	if err := runtimehost.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
