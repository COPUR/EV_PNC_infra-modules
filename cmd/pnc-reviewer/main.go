package main

import (
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/reviewer"
)

func main() {
	os.Exit(reviewer.RunCLI(os.Args[1:], reviewer.DefaultDeps(), os.Stdout, os.Stderr))
}
