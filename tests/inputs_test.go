package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// badInputs are files keygap must refuse: exit 2, nothing on stdout,
// whatever --fail-on and --format say.
func badInputs(t *testing.T) map[string]string {
	fixed := readFile(t, fixedFile)
	deploy := fixed[strings.Index(fixed, "apiVersion: apps/v1"):strings.Index(fixed, "---\napiVersion: batch/v1")]
	return map[string]string{
		"empty":                            "",
		"blank lines":                      "\n\n  \n",
		"comments only":                    "# Source: chart/templates/cm.yaml\n---\n# nothing\n",
		"no final newline":                 strings.TrimSuffix(fixed, "\n"),
		"binary garbage":                   "\x00\x01\x02\xff\xfe garbage\n",
		"not UTF-8":                        "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: \xff}\n",
		"random text":                      "hello world, this is not yaml at all\n",
		"html error page":                  "<!DOCTYPE html>\n<html><head><title>502 Bad Gateway</title></head><body>nginx</body></html>\n",
		"json error":                       "{\"message\": \"Not Found\", \"status\": 404}\n",
		"json cut off":                     "{\"apiVersion\": \"v1\", \"kind\": \"List\", \"items\": [\n",
		"helm error":                       "Error: execution error at (bad/templates/cm.yaml:4:26): name is required\n\nUse --debug flag to render out invalid YAML\n",
		"helm path error":                  "Error: path \"./nochart\" not found\n",
		"kustomize error":                  "Error: accumulating resources: accumulation err='accumulating resources from 'deployment.yaml': open /src/base/deployment.yaml: no such file or directory'\n",
		"kubectl error":                    "error: the server doesn't have a resource type \"deploymnets\"\n",
		"panic":                            "panic: runtime error: invalid memory address or nil pointer dereference\n[signal SIGSEGV: segmentation violation code=0x1 addr=0x0 pc=0x4a2b3c]\n\ngoroutine 1 [running]:\nmain.main()\n\t/src/main.go:12 +0x1c\nexit status 2\n",
		"unrendered template":              "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .Values.name }}\ndata:\n  a: b\n",
		"quoted template":                  strings.Replace(fixed, "name: checkout-db\n                  key: password", "name: \"{{ .Release.Name }}-db\"\n                  key: password", 1),
		"kustomization":                    "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - deployment.yaml\n",
		"top-level list":                   "- apiVersion: v1\n  kind: ConfigMap\n",
		"no apiVersion":                    "kind: Deployment\nmetadata: {name: x}\n",
		"no name":                          "apiVersion: v1\nkind: ConfigMap\nmetadata: {}\n",
		"invalid yaml":                     "apiVersion: v1\nkind: ConfigMap\n  metadata: : :\n\tdata:\n",
		"tab indentation":                  "apiVersion: v1\nkind: ConfigMap\nmetadata:\n\tname: x\n",
		"deployment cut before containers": deploy[:strings.Index(deploy, "      containers:")],
		"optional as string":               strings.Replace(fixed, "name: checkout-flags\n", "name: checkout-flags\n                optional: \"no\"\n", 1),
		"key as number":                    strings.Replace(fixed, "key: LOG_LEVEL", "key: 12", 1),
		"data as list":                     strings.Replace(fixed, "data:\n  NEW_CART: \"true\"", "data:\n  - NEW_CART", 1),
	}
}

func TestRefusesBadInput(t *testing.T) {
	for name, data := range badInputs(t) {
		t.Run(name, func(t *testing.T) {
			p := writeFile(t, "input.yaml", data)
			for _, others := range [][]string{nil, {fixedFile}, {brokenFile}} {
				for _, failOn := range []string{"error", "warn", "never"} {
					for _, format := range []string{"text", "json"} {
						args := append([]string{"--fail-on", failOn, "--format", format}, others...)
						args = append(args, p)
						r := runTool(t, args...)
						if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "can't trust the input") {
							t.Fatalf("%v: exit %d\nstdout: %s\nstderr: %s", args, r.code, r.stdout, r.stderr)
						}
					}
				}
			}
		})
	}
}

// TestRefusesRealFailedOutput feeds keygap what real failed commands print:
// a Go build error and a failing go test run.
func TestRefusesRealFailedOutput(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module bad\n\ngo 1.22\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() { undefinedCall() }\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "x_test.go"), []byte("package main\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t.Fatal(\"boom\") }\n"), 0o644)
	for _, args := range [][]string{{"build", "."}, {"vet", "."}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err == nil {
			t.Fatalf("go %v succeeded", args)
		}
		p := writeFile(t, "out.yaml", string(out))
		if r := runTool(t, "--fail-on", "never", fixedFile, p); r.code != 2 || r.stdout != "" {
			t.Errorf("go %v output: exit %d\n%s", args, r.code, r.stdout)
		}
	}
	os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644)
	cmd := exec.Command("go", "test", ".")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("go test succeeded")
	}
	p := writeFile(t, "out.yaml", string(out))
	if r := runTool(t, "--fail-on", "never", p); r.code != 2 || r.stdout != "" {
		t.Errorf("go test output: exit %d\n%s", r.code, r.stdout)
	}
}

func TestRefusesBadArgs(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--fail-on", "sometimes", fixedFile},
		{"--format", "xml", fixedFile},
		{"--exists", "pod/x", fixedFile},
		{"-n", "", fixedFile},
		{"examples/no-such-file.yaml"},
		{"-", "-"},
	} {
		r := runTool(t, args...)
		if r.code != 2 || r.stdout != "" {
			t.Errorf("%v: exit %d\n%s", args, r.code, r.stdout)
		}
	}
}

func TestRefusesHelmChartAndKustomizationDirs(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "chart", "templates"), 0o755)
	os.WriteFile(filepath.Join(dir, "chart", "Chart.yaml"), []byte("apiVersion: v2\nname: x\nversion: 0.1.0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "chart", "templates", "d.yaml"), []byte(readFile(t, fixedFile)), 0o644)
	if r := runTool(t, dir); r.code != 2 || !strings.Contains(r.stderr, "Helm chart") {
		t.Errorf("chart dir: exit %d %s", r.code, r.stderr)
	}
	k := t.TempDir()
	os.WriteFile(filepath.Join(k, "kustomization.yaml"), []byte("resources: [d.yaml]\n"), 0o644)
	os.WriteFile(filepath.Join(k, "d.yaml"), []byte(readFile(t, fixedFile)), 0o644)
	if r := runTool(t, k); r.code != 2 || !strings.Contains(r.stderr, "kustomiz") {
		t.Errorf("kustomize dir: exit %d %s", r.code, r.stderr)
	}
	if r := runTool(t, t.TempDir()); r.code != 2 {
		t.Errorf("empty dir: exit %d", r.code)
	}
}

// TestRefusesNothingToCheck covers files that are fine next to others but
// give keygap nothing to check on their own.
func TestRefusesNothingToCheck(t *testing.T) {
	fixed := readFile(t, fixedFile)
	for name, data := range map[string]string{
		"only configmaps": fixed[:strings.Index(fixed, "---\napiVersion: v1\nkind: Secret")],
		"no references":   "apiVersion: v1\nkind: Pod\nmetadata: {name: p}\nspec:\n  containers:\n    - name: c\n      image: busybox\n",
	} {
		p := writeFile(t, "input.yaml", data)
		for _, failOn := range []string{"error", "warn", "never"} {
			r := runTool(t, "--fail-on", failOn, p)
			if r.code != 2 || r.stdout != "" || !strings.Contains(r.stderr, "nothing was checked") {
				t.Errorf("%s: exit %d\n%s%s", name, r.code, r.stdout, r.stderr)
			}
		}
	}
}
