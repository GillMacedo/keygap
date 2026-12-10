package tests

import (
	"reflect"
	"strings"
	"testing"
)

func TestBrokenExample(t *testing.T) {
	rep, r := runJSON(t, brokenFile)
	if r.code != 1 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	want := []string{
		"ERROR missing-key 73",
		"ERROR binary-data-key 78",
		"ERROR wrong-namespace 81",
		"ERROR subpath-not-in-volume 85",
		"ERROR missing-object 124",
		"WARN may-be-missing 94",
	}
	if got := codesOf(rep); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	if rep.Stats.PodTemplates != 2 || rep.Stats.References != 8 || rep.Stats.SubPathMounts != 1 {
		t.Errorf("stats %+v", rep.Stats)
	}
}

func TestFixedExampleIsQuiet(t *testing.T) {
	r := runTool(t, fixedFile)
	if r.code != 0 || !strings.Contains(r.stdout, "No problems in 8 checked references and 2 subPath mounts.") {
		t.Fatalf("exit %d:\n%s%s", r.code, r.stdout, r.stderr)
	}
	for _, failOn := range []string{"error", "warn", "never"} {
		if r := runTool(t, "--fail-on", failOn, fixedFile); r.code != 0 {
			t.Errorf("--fail-on %s: exit %d", failOn, r.code)
		}
	}
}

func TestExitCodes(t *testing.T) {
	for failOn, want := range map[string]int{"error": 1, "warn": 1, "never": 0} {
		for _, format := range []string{"text", "json"} {
			if r := runTool(t, "--fail-on", failOn, "--format", format, brokenFile); r.code != want {
				t.Errorf("--fail-on %s --format %s: exit %d, want %d", failOn, format, r.code, want)
			}
		}
	}
	// A file whose only finding is a warning.
	warnOnly := strings.Replace(readFile(t, fixedFile), "              subPath: GEOIP_DB\n", "              subPath: GEOIP_DB\n            - name: extra\n              mountPath: /etc/extra\n", 1)
	warnOnly = strings.Replace(warnOnly, "      volumes:\n", "      volumes:\n        - name: extra\n          secret:\n            secretName: made-elsewhere\n", 1)
	p := writeFile(t, "warn.yaml", warnOnly)
	for failOn, want := range map[string]int{"error": 0, "warn": 1, "never": 0} {
		rep, r := runJSON(t, "--fail-on", failOn, p)
		if r.code != want || len(rep.Findings) != 1 || rep.Findings[0].Code != "not-in-input" {
			t.Errorf("--fail-on %s: exit %d, want %d, %v", failOn, r.code, want, codesOf(rep))
		}
	}
	if r := runTool(t, "--exists", "secret/shop/made-elsewhere", "--fail-on", "warn", p); r.code != 0 {
		t.Errorf("--exists: exit %d\n%s", r.code, r.stdout)
	}
}

func TestStdinAndDirectory(t *testing.T) {
	r := runToolStdin(t, readFile(t, brokenFile), "--fail-on", "never", "-")
	if r.code != 0 || !strings.Contains(r.stdout, "5 errors, 1 warning") || !strings.Contains(r.stdout, "stdin:73") {
		t.Errorf("stdin: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := runToolStdin(t, "", "-"); r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "stdin is empty") {
		t.Errorf("empty stdin: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	// --exists for an object the input defines keeps its keys checked.
	if rep, r := runJSON(t, "--exists", "secret/shop/checkout-db", "--fail-on", "never", brokenFile); r.code != 0 || len(rep.Findings) != 6 {
		t.Errorf("--exists on a defined object: exit %d, %v", r.code, codesOf(rep))
	}
	r = runTool(t, "--fail-on", "never", "examples/shop")
	if !strings.Contains(r.stdout, "2 files") || !strings.Contains(r.stdout, "duplicate-object") {
		t.Errorf("directory:\n%s%s", r.stdout, r.stderr)
	}
}

func TestGitHubFormat(t *testing.T) {
	r := runTool(t, "--format", "github", brokenFile)
	if r.code != 1 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) != 6 {
		t.Fatalf("got %d lines, want 6:\n%s", len(lines), r.stdout)
	}
	wantPrefixes := []string{
		"::error file=" + brokenFile + ",line=73,title=missing-key::",
		"::error file=" + brokenFile + ",line=78,title=binary-data-key::",
		"::error file=" + brokenFile + ",line=81,title=wrong-namespace::",
		"::error file=" + brokenFile + ",line=85,title=subpath-not-in-volume::",
		"::error file=" + brokenFile + ",line=124,title=missing-object::",
		"::warning file=" + brokenFile + ",line=94,title=may-be-missing::",
	}
	for i, prefix := range wantPrefixes {
		if !strings.HasPrefix(lines[i], prefix) {
			t.Errorf("line %d = %q, want prefix %q", i, lines[i], prefix)
		}
	}
	if r := runTool(t, "--format", "github", "--fail-on", "never", brokenFile); r.code != 0 {
		t.Errorf("--fail-on never: exit %d", r.code)
	}
	if r := runTool(t, "--format", "github", fixedFile); r.code != 0 || r.stdout != "" {
		t.Errorf("fixedFile: exit %d, stdout=%q", r.code, r.stdout)
	}
}
