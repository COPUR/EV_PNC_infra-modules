package main

import (
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/packaging"
)

func main() {
	os.Exit(packaging.RunChangeRulesCLI(os.Args[1:], os.Stdout, os.Stderr))
}
