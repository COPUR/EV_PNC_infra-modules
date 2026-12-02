package main

import (
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/auditor"
)

func main() {
	os.Exit(auditor.RunApproveCLI(os.Args[1:], os.Stdout, os.Stderr))
}
