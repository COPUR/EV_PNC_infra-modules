package main

import (
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/springtemplate"
)

func main() {
	os.Exit(springtemplate.RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}
