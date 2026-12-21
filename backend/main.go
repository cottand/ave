package main

import (
	"os"

	"github.com/cottand/ave/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
