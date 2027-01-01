package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/COPUR/EV_PNC_infra-modules/internal/mirrormaker2"
)

var exitFunc = os.Exit

func main() {
	exitFunc(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pnc-mirrormaker2", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "EV_PNC_infra-modules repository root")
	profilePath := fs.String("profile", "", "path to INFM-07 MirrorMaker 2 JSON profile")
	render := fs.Bool("render", false, "render deterministic Strimzi KafkaMirrorMaker2 YAML")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *profilePath == "" {
		fmt.Fprintln(stderr, "usage: pnc-mirrormaker2 --root <repo-root> --profile <infm-07-mirrormaker2-cross-dc.json> [--render]")
		return 2
	}

	prof, err := mirrormaker2.LoadProfile(*profilePath)
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}
	if err := mirrormaker2.ValidateProfile(prof); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}
	if err := mirrormaker2.ValidateModuleArtifacts(*root); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}

	rendered, err := mirrormaker2.RenderKafkaMirrorMaker2YAML(prof)
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 1
	}
	if *render {
		fmt.Fprint(stdout, rendered)
		return 0
	}

	fmt.Fprintf(stdout, "pnc-mirrormaker2: OK (name=%s, route=%s->%s, topics=%d, rf=%d, x10_msg_s=%d)\n",
		prof.Name, prof.SourceCluster.Region, prof.TargetCluster.Region,
		len(prof.Replication.TopicsAllowlist), prof.Durability.ReplicationFactor,
		prof.X10Baseline.NationalThroughputMsgPerS)
	return 0
}
