package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/COPUR/EV_PNC_infra-modules/internal/contractgate"
)

var exitFunc = os.Exit

func main() {
	exitFunc(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pnc-contract-gate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	root := fs.String("root", ".", "producer repository root")
	manifestPath := fs.String("manifest", "", "path to api-manifest.yaml")
	readmePath := fs.String("readme", "", "path to README.md for Section 2 & 3 sync")
	writeReadme := fs.Bool("write-readme", false, "append/render README Sections 2 & 3 from manifest")
	commitSHA := fs.String("commit-sha", "HEAD", "commit SHA for README Section 3 sync")
	baseOpenAPI := fs.String("base-openapi", "", "optional baseline Swagger 2.0 / OpenAPI 3.x spec")
	headOpenAPI := fs.String("head-openapi", "", "optional candidate Swagger 2.0 / OpenAPI 3.x spec")
	normalizedOut := fs.String("normalized-out", "", "optional output path for normalized OpenAPI 3.1.0 JSON")
	sarifOut := fs.String("sarif", "", "optional output path for SARIF 2.1.0 report")
	adrRef := fs.String("adr-ref", "", "optional ADR-NNNN break-glass reference for major version bumps")
	labelOverride := fs.Bool("break-glass-label", false, "break-glass label override on major version bump")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" {
		fmt.Fprintln(stderr, "usage: pnc-contract-gate --root <dir> --manifest <api-manifest.yaml> [--readme README.md] [--sarif out.sarif]")
		return 2
	}

	var findings []contractgate.Finding

	rawManifest, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: read manifest: %v\n", err)
		return 1
	}
	m, err := contractgate.ParseAndValidateManifest(rawManifest)
	if err != nil {
		findings = append(findings, contractgate.Finding{
			RuleID:  "ASP-MANIFEST-SCHEMA",
			Message: err.Error(),
			Path:    *manifestPath,
		})
	}

	discovered, _ := contractgate.DiscoverOpenAPISpecs(*root)

	if err == nil && *readmePath != "" {
		rawReadme, rErr := os.ReadFile(*readmePath)
		if rErr != nil {
			findings = append(findings, contractgate.Finding{
				RuleID:  "ASP-README-READ",
				Message: rErr.Error(),
				Path:    *readmePath,
			})
		} else if *writeReadme {
			rendered := strings.TrimRight(string(rawReadme), "\n") + "\n\n" + contractgate.RenderReadmeSections(m, *commitSHA)
			if wErr := os.WriteFile(*readmePath, []byte(rendered), 0o644); wErr != nil {
				fmt.Fprintf(stderr, "ERROR: write README: %v\n", wErr)
				return 1
			}
		} else if sErr := contractgate.ValidateReadmeSync(m, string(rawReadme)); sErr != nil {
			findings = append(findings, contractgate.Finding{
				RuleID:  "ASP-README-DRIFT",
				Message: sErr.Error(),
				Path:    *readmePath,
			})
		}
	}

	if *headOpenAPI != "" {
		headRaw, hErr := os.ReadFile(*headOpenAPI)
		if hErr != nil {
			findings = append(findings, contractgate.Finding{
				RuleID:  "ASP-OPENAPI-READ",
				Message: hErr.Error(),
				Path:    *headOpenAPI,
			})
		} else {
			normBytes, _, nErr := contractgate.NormalizeToOpenAPI31(headRaw)
			if nErr != nil {
				findings = append(findings, contractgate.Finding{
					RuleID:  "ASP-OPENAPI-NORMALIZE",
					Message: nErr.Error(),
					Path:    *headOpenAPI,
				})
			} else if *normalizedOut != "" {
				_ = os.WriteFile(*normalizedOut, append(normBytes, '\n'), 0o600)
			}
			if nErr == nil && *baseOpenAPI != "" {
				baseRaw, bErr := os.ReadFile(*baseOpenAPI)
				if bErr != nil {
					findings = append(findings, contractgate.Finding{
						RuleID:  "ASP-OPENAPI-BASE-READ",
						Message: bErr.Error(),
						Path:    *baseOpenAPI,
					})
				} else {
					oaFindings, dErr := contractgate.DiffOpenAPI(baseRaw, headRaw, contractgate.BreakGlassOptions{
						ADRRef:        *adrRef,
						LabelOverride: *labelOverride,
					})
					if dErr != nil {
						findings = append(findings, contractgate.Finding{
							RuleID:  "ASP-OPENAPI-DIFF",
							Message: dErr.Error(),
							Path:    *headOpenAPI,
						})
					} else {
						findings = append(findings, oaFindings...)
					}
				}
			}
		}
	}

	if *sarifOut != "" {
		if sarifBytes, sErr := contractgate.RenderSARIF(findings); sErr == nil {
			_ = os.WriteFile(*sarifOut, append(sarifBytes, '\n'), 0o600)
		}
	}

	if len(findings) > 0 {
		for _, fnd := range findings {
			fmt.Fprintf(stderr, "ERROR [%s]: %s\n", fnd.RuleID, fnd.Message)
		}
		return 1
	}

	fmt.Fprintf(stdout, "pnc-contract-gate: OK (service=%s, interfaces=%d, discovered_openapi=%d, 0 breaking findings)\n",
		m.Service.ID, len(m.Interfaces), len(discovered))
	return 0
}
