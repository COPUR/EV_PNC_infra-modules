package main

import (
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/reusableci"
)

func main() {
	os.Exit(reusableci.RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}
