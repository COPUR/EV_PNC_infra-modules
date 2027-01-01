package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPNCMirrorMaker2CLI(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--bad-flag"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on bad flag, got %d", code)
	}
	if code := run([]string{}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 on missing args, got %d", code)
	}

	tmp := t.TempDir()
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", tmp, "--profile", filepath.Join(tmp, "missing.json")}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 on missing profile, got %d", code)
	}

	badProf := filepath.Join(tmp, "bad.json")
	_ = os.WriteFile(badProf, []byte(`{"card_id":"BAD"}`), 0o600)
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", tmp, "--profile", badProf}, &out, &errBuf); code != 1 || !strings.Contains(errBuf.String(), "ERROR:") {
		t.Fatalf("expected exit 1 with ERROR, got %d (%s)", code, errBuf.String())
	}

	root := filepath.Clean(filepath.Join("..", ".."))
	profPath := filepath.Join(root, "observability", "infm-07-mirrormaker2-cross-dc.json")

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", root, "--profile", profPath}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "pnc-mirrormaker2: OK") {
		t.Fatalf("expected exit 0 with OK summary, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--root", root, "--profile", profPath, "--render"}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), "kind: KafkaMirrorMaker2") {
		t.Fatalf("expected exit 0 with rendered YAML, got %d (out=%q err=%q)", code, out.String(), errBuf.String())
	}

	origArgs := os.Args
	origExit := exitFunc
	defer func() {
		os.Args = origArgs
		exitFunc = origExit
	}()
	gotCode := -1
	exitFunc = func(c int) { gotCode = c }
	os.Args = []string{"pnc-mirrormaker2", "--root", root, "--profile", profPath}
	main()
	if gotCode != 0 {
		t.Fatalf("main() expected exit 0, got %d", gotCode)
	}
}
