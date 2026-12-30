// Command pnc-context-check verifies the EV PnC context repository standard.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var semver = regexp.MustCompile("^(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)\\.(0|[1-9][0-9]*)(-((0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?(\\+[0-9A-Za-z-]+(\\.[0-9A-Za-z-]+)*)?$")

type report struct {
	root   string
	errors []string
}

func (r *report) fail(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// Names that normally identify or locate a person. Authors must also mark any
// other field that carries personal data in its context.
var personalFields = map[string]bool{
	"email": true, "emailaddress": true, "phone": true, "phonenumber": true,
	"firstname": true, "lastname": true, "fullname": true,
	"vin": true, "vehicleidentificationnumber": true,
	"licenseplate": true, "licenceplate": true, "licenseplatenumber": true,
	"emaid": true, "driverref": true, "driverid": true,
	"customerid": true, "customername": true, "dateofbirth": true,
	"nationalid": true, "passportnumber": true,
}

func norm(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '_' || r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.ToLower(s))
}

func skipped(rel string) bool {
	for _, p := range strings.Split(filepath.ToSlash(rel), "/") {
		switch p {
		case ".git", ".ev-standard", "build", "target", "node_modules", ".gradle":
			return true
		}
	}
	return false
}

func check(root, profile, tag string) []string {
	r := &report{root: root}
	if profile != "service" && profile != "contracts" && profile != "docs" {
		return []string{"unknown profile: " + profile}
	}

	owned := false
	foundOwners := false
	for _, p := range []string{".github/CODEOWNERS", "CODEOWNERS", "docs/CODEOWNERS"} {
		b, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			continue
		}
		foundOwners = true
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == "*" && strings.HasPrefix(f[1], "@") {
				owned = true
			}
		}
		break
	}
	if !foundOwners || !owned {
		r.fail("CODEOWNERS must define a default owner for *")
	}

	vb, err := os.ReadFile(filepath.Join(root, "VERSION"))
	version := strings.TrimSpace(string(vb))
	if err != nil || !semver.MatchString(version) {
		r.fail("VERSION must contain a semantic version, for example 1.0.0")
	}
	if tag != "" && tag != "v"+version {
		r.fail("release tag %q does not match VERSION v%s", tag, version)
	}

	var files []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if skipped(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		r.fail("cannot read repository: %v", err)
		return r.errors
	}

	if profile == "service" {
		r.checkService(files)
	}
	for _, f := range files {
		if isContract(f, profile) {
			r.checkContract(f)
		}
	}
	return r.errors
}

func segment(path, name string) bool {
	return strings.Contains("/"+path, "/"+name+"/")
}

var (
	javaImport = regexp.MustCompile("(?m)^\\s*import\\s+(?:static\\s+)?([A-Za-z0-9_.]+)")
	java25     = regexp.MustCompile("(?:JavaVersion[.]VERSION_|JavaVersion[.]toVersion[(][ ]*|JavaLanguageVersion[.]of[(][ ]*(?:Math[.]max[(][ ]*)?|<(?:maven[.]compiler[.](?:release|source|target)|release|java[.]version)>|options[.]release[.]set[(][ ]*)25(?:[^0-9]|$)")
	otherJava  = regexp.MustCompile("(?:JavaVersion[.]VERSION_|JavaVersion[.]toVersion[(][ ]*|JavaLanguageVersion[.]of[(][ ]*(?:Math[.]max[(][ ]*)?|<maven[.]compiler[.]release>|options[.]release[.]set[(][ ]*)([0-9]+)")
)

func rread(root, f string) string {
	b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
	return string(b)
}

func (r *report) checkService(files []string) {
	layers := map[string]bool{}
	builds := 0
	found25 := false
	for _, f := range files {
		base := filepath.Base(f)
		if base == "build.gradle" || base == "build.gradle.kts" || base == "pom.xml" {
			builds++
			s := rread(r.root, f)
			if java25.MatchString(s) {
				found25 = true
			}
			for _, m := range otherJava.FindAllStringSubmatch(s, -1) {
				if m[1] != "25" {
					r.fail("%s targets Java %s; use Java 25 LTS", f, m[1])
				}
			}
		}
		idx := strings.Index("/"+f, "/src/main/java/")
		if idx < 0 || !strings.HasSuffix(f, ".java") {
			continue
		}
		pkg := ("/" + f)[idx+len("/src/main/java/"):]
		for _, l := range []string{"domain", "application", "adapters"} {
			if segment(pkg, l) {
				layers[l] = true
			}
		}
		if segment(pkg, "port") || segment(pkg, "ports") {
			layers["ports"] = true
		}
		s := rread(r.root, f)
		for _, m := range javaImport.FindAllStringSubmatch(s, -1) {
			imp := "." + strings.TrimSuffix(m[1], ".") + "."
			if segment(pkg, "domain") {
				if strings.Contains(imp, ".application.") || strings.Contains(imp, ".adapters.") ||
					strings.HasPrefix(m[1], "org.springframework.") ||
					strings.HasPrefix(m[1], "jakarta.persistence.") {
					r.fail("%s: domain must not import %s", f, m[1])
				}
			} else if segment(pkg, "application") && strings.Contains(imp, ".adapters.") {
				r.fail("%s: application must not import adapter %s", f, m[1])
			}
		}
	}
	if builds == 0 || !found25 {
		r.fail("service must have a Gradle or Maven build targeting Java 25 LTS")
	}
	for _, l := range []string{"domain", "application", "ports", "adapters"} {
		if !layers[l] {
			r.fail("hexagonal layout is missing Java sources for %s under src/main/java", l)
		}
	}
}

func isContract(f, profile string) bool {
	ext := strings.ToLower(filepath.Ext(f))
	if ext != ".json" && ext != ".yaml" && ext != ".yml" && ext != ".avsc" {
		return false
	}
	if strings.HasPrefix(f, ".github/") || segment(f, "pacts") {
		return false
	}
	if ext == ".avsc" || strings.HasSuffix(f, ".schema.json") {
		return true
	}
	for _, d := range []string{"schemas", "schema", "openapi", "asyncapi", "contracts"} {
		if segment(f, d) {
			return true
		}
	}
	if profile == "contracts" {
		for _, d := range []string{"protocols", "kernel", "events", "avro"} {
			if segment(f, d) {
				return true
			}
		}
	}
	return false
}

func parse(b []byte, f string) (any, error) {
	ext := strings.ToLower(filepath.Ext(f))
	if ext == ".yaml" || ext == ".yml" {
		dec := yaml.NewDecoder(bytes.NewReader(b))
		var docs []any
		for {
			var v any
			err := dec.Decode(&v)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, err
			}
			docs = append(docs, v)
		}
		if len(docs) == 1 {
			return docs[0], nil
		}
		// Ensure every key is a string by round-tripping through JSON.
		j, err := json.Marshal(docs)
		if err != nil {
			return nil, err
		}
		var out any
		err = json.Unmarshal(j, &out)
		return out, err
	}
	var v any
	err := json.Unmarshal(b, &v)
	return v, err
}

func resolve(doc any, ref string) any {
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	cur := doc
	for _, p := range strings.Split(ref[2:], "/") {
		p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}

func marked(doc any, v any, depth int) bool {
	if depth > 20 {
		return false
	}
	switch x := v.(type) {
	case map[string]any:
		if b, ok := x["pii"].(bool); ok {
			return b
		}
		if ref, ok := x["$ref"].(string); ok {
			return marked(doc, resolve(doc, ref), depth+1)
		}
		if t, ok := x["type"].([]any); ok { // Avro nullable union
			for _, item := range t {
				if marked(doc, item, depth+1) {
					return true
				}
			}
		}
	}
	return false
}

func (r *report) checkContract(f string) {
	b, err := os.ReadFile(filepath.Join(r.root, filepath.FromSlash(f)))
	if err != nil {
		r.fail("%s: cannot read contract", f)
		return
	}
	doc, err := parse(b, f)
	if err != nil {
		r.fail("%s: invalid contract: %v", f, err)
		return
	}
	if _, err := json.Marshal(doc); err != nil {
		r.fail("%s: contract must use string mapping keys", f)
		return
	}
	checkField := func(name string, v any, where string) {
		if personalFields[norm(name)] && !marked(doc, v, 0) {
			r.fail("%s:%s: personal-data field %s must be marked pii: true", f, where, name)
		}
	}
	var walk func(v any, where string)
	walk = func(v any, where string) {
		switch x := v.(type) {
		case map[string]any:
			if p, ok := x["pii"]; ok {
				if _, isBool := p.(bool); !isBool {
					r.fail("%s:%s: pii must be a boolean", f, where)
				}
			}
			for _, key := range []string{"properties", "patternProperties"} {
				if props, ok := x[key].(map[string]any); ok {
					for name, field := range props {
						checkField(name, field, where+"/"+key+"/"+name)
					}
				}
			}
			if fields, ok := x["fields"].([]any); ok { // Avro
				for i, field := range fields {
					if m, ok := field.(map[string]any); ok {
						if name, ok := m["name"].(string); ok {
							checkField(name, m, fmt.Sprintf("%s/fields/%d", where, i))
						}
					}
				}
			}
			// OpenAPI parameters are named fields outside object properties.
			if name, ok := x["name"].(string); ok {
				if _, hasIn := x["in"].(string); hasIn {
					if schema, hasSchema := x["schema"]; hasSchema && !marked(doc, x, 0) {
						checkField(name, schema, where)
					}
				}
			}
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if k == "examples" || k == "example" || k == "enum" || k == "default" {
					continue
				}
				walk(x[k], where+"/"+k)
			}
		case []any:
			for i, item := range x {
				walk(item, fmt.Sprintf("%s/%d", where, i))
			}
		}
	}
	walk(doc, "#")
}

func main() {
	root := flag.String("root", ".", "repository root")
	profile := flag.String("profile", "service", "service, contracts or docs")
	tag := flag.String("tag", "", "release tag to compare with VERSION")
	flag.Parse()
	errs := check(*root, *profile, *tag)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e)
		}
		os.Exit(1)
	}
	fmt.Println("EV PnC repository standard: ok")
}
