package main

import (
	"log/slog"
	"os"
	"watch-power-bt/cmd"
)

func main() {

	err := cmd.Execute()

	if err != nil {
		slog.Error("The command failed", "error", err)
		os.Exit(1)
	}
}
