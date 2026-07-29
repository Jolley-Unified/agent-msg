package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/joshuajolley/agent-msg/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, cmd.ErrNotFound) {
			os.Exit(3)
		}
		os.Exit(1)
	}
}
