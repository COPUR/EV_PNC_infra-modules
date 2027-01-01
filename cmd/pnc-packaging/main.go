package main

import (
	"io"
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/packaging"
)

var exitFunc = os.Exit

func run(argv []string, stdout, stderr io.Writer) int {
	return packaging.RunChangeRulesCLI(argv, stdout, stderr)
}

func main() {
	exitFunc(run(os.Args[1:], os.Stdout, os.Stderr))
}
