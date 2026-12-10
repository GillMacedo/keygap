// Command keygap checks the ConfigMap and Secret references in rendered
// Kubernetes manifests against the objects in the same files, the way
// kubelet resolves them, and reports references that would stop a pod from
// starting: missing keys, missing objects, wrong namespace or kind, keys in
// binaryData read as env, and subPath mounts of files a volume won't have.
//
// It reads files only. Exit codes: 0 nothing at or above --fail-on, 1
// findings at or above it, 2 input that can't be trusted or nothing checked.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
)

const version = "0.1.0"

type report struct {
	Version   string    `json:"version"`
	Namespace string    `json:"defaultNamespace"`
	Stats     stats     `json:"stats"`
	Notes     notes     `json:"notes"`
	Findings  []finding `json:"findings"`
}

type existsFlag []objKey

func (e *existsFlag) String() string { return "" }

func (e *existsFlag) Set(s string) error {
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 {
		return fmt.Errorf("want KIND/NAME or KIND/NAMESPACE/NAME, got %q", s)
	}
	var kind string
	switch strings.ToLower(parts[0]) {
	case "configmap", "configmaps", "cm":
		kind = "ConfigMap"
	case "secret", "secrets":
		kind = "Secret"
	default:
		return fmt.Errorf("kind must be configmap or secret, got %q", parts[0])
	}
	k := objKey{kind: kind, name: parts[len(parts)-1]}
	if len(parts) == 3 {
		k.namespace = parts[1]
	}
	if k.name == "" || len(parts) == 3 && k.namespace == "" {
		return fmt.Errorf("empty name in %q", s)
	}
	*e = append(*e, k)
	return nil
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keygap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	ns := fs.String("namespace", "default", "namespace of objects that don't set one (what kubectl apply -n would use)")
	fs.StringVar(ns, "n", "default", "short for --namespace")
	failOn := fs.String("fail-on", "error", "exit 1 on findings at or above this severity: error, warn or never")
	format := fs.String("format", "text", "output format: text, json or github")
	var exists existsFlag
	fs.Var(&exists, "exists", "a ConfigMap or Secret created outside these files, as KIND/NAME or KIND/NAMESPACE/NAME (repeatable); its keys aren't checked")
	showVersion := fs.Bool("version", false, "print the version and exit")
	fs.Usage = func() {
		fmt.Fprintf(stderr, "Usage: keygap [flags] FILE_OR_DIR... (use - for stdin)\n\nChecks ConfigMap and Secret references in rendered Kubernetes manifests.\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Fprintln(stdout, "keygap", version)
		return 0
	}
	if *failOn != "error" && *failOn != "warn" && *failOn != "never" {
		fmt.Fprintf(stderr, "keygap: --fail-on must be error, warn or never, got %q\n", *failOn)
		return 2
	}
	if *format != "text" && *format != "json" && *format != "github" {
		fmt.Fprintf(stderr, "keygap: --format must be text, json or github, got %q\n", *format)
		return 2
	}
	if *ns == "" {
		fmt.Fprintln(stderr, "keygap: --namespace can't be empty")
		return 2
	}
	if fs.NArg() == 0 {
		fs.Usage()
		return 2
	}
	for i := range exists {
		if exists[i].namespace == "" {
			exists[i].namespace = *ns
		}
	}
	rep, err := analyze(fs.Args(), *ns, exists, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "keygap: can't trust the input, nothing was reported: %v\n", err)
		return 2
	}
	switch *format {
	case "json":
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(rep)
	case "github":
		writeGitHub(stdout, rep)
	default:
		writeText(stdout, rep)
	}
	return exitCode(rep.Findings, *failOn)
}

func exitCode(fs []finding, failOn string) int {
	for _, f := range fs {
		if failOn == "warn" || failOn == "error" && f.Severity == "ERROR" {
			return 1
		}
	}
	return 0
}

func analyze(args []string, ns string, exists []objKey, stdin io.Reader) (*report, error) {
	files, err := listFiles(args)
	if err != nil {
		return nil, err
	}
	stdinSeen := false
	var objs []*object
	for _, f := range files {
		if f == "-" {
			if stdinSeen {
				return nil, untrusted("- (stdin) given twice")
			}
			stdinSeen = true
		}
		got, err := readFile(f, stdin)
		if err != nil {
			return nil, err
		}
		objs = append(objs, got...)
	}
	ix, err := buildIndex(objs, ns, exists)
	if err != nil {
		return nil, err
	}
	c := &checker{ix: ix, defNS: ns}
	c.stats.Files = len(files)
	c.stats.Objects = len(objs)
	for _, s := range ix.all {
		if s.from == "ConfigMap" {
			c.stats.ConfigMaps++
		} else if s.from != "--exists" {
			c.stats.Secrets++
		}
	}
	for _, o := range objs {
		pts, err := podTemplates(o, ns)
		if err != nil {
			return nil, err
		}
		for _, pt := range pts {
			c.stats.PodTemplates++
			if err := c.checkPod(pt); err != nil {
				return nil, err
			}
		}
	}
	if c.stats.PodTemplates == 0 {
		return nil, untrusted("found no pod templates (Pod, Deployment, StatefulSet, DaemonSet, Job, CronJob or a custom resource with spec.template.spec) in %d objects, so nothing was checked", len(objs))
	}
	if c.stats.References == 0 && c.stats.SubPaths == 0 {
		return nil, untrusted("the %d pod templates read no ConfigMaps or Secrets, so nothing was checked", c.stats.PodTemplates)
	}
	for _, d := range ix.duplicates {
		c.findings = append(c.findings, finding{Severity: "WARN", Code: "duplicate-object", File: d.file, Line: d.line,
			Where: fmt.Sprintf("%s %s/%s", d.kind, d.namespace, d.name), Ref: d.from,
			Message: fmt.Sprintf("%s %s/%s is defined more than once; kubectl apply applies each in turn, so the last one wins, and keygap checks against that one", d.kind, d.namespace, d.name),
			Fix:     "keep one definition"})
	}
	c.notes.Other = append(c.notes.Other, ix.notes...)
	sort.SliceStable(c.findings, func(i, j int) bool {
		a, b := c.findings[i], c.findings[j]
		if a.Severity != b.Severity {
			return a.Severity == "ERROR"
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	if c.findings == nil {
		c.findings = []finding{}
	}
	c.notes.Exists = uniq(c.notes.Exists)
	return &report{Version: version, Namespace: ns, Stats: c.stats, Notes: c.notes, Findings: c.findings}, nil
}

func uniq(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func listNote(w io.Writer, label string, items []string) {
	if len(items) == 0 {
		return
	}
	fmt.Fprintf(w, "note: %s: %d\n", label, len(items))
	for i, it := range items {
		if i == 5 {
			fmt.Fprintf(w, "  and %d more (see --format json)\n", len(items)-5)
			break
		}
		fmt.Fprintf(w, "  %s\n", it)
	}
}

func writeText(w io.Writer, r *report) {
	s := r.Stats
	fmt.Fprintf(w, "keygap %s: %s, %s, %s, %s and %s (namespace %q where none is set)\n", r.Version,
		plural(s.Files, "file", "files"), plural(s.Objects, "object", "objects"), plural(s.PodTemplates, "pod template", "pod templates"),
		plural(s.ConfigMaps, "ConfigMap", "ConfigMaps"), plural(s.Secrets, "Secret", "Secrets"), r.Namespace)
	fmt.Fprintf(w, "checked %s to ConfigMaps and Secrets, %s in them and %s\n", plural(s.References, "reference", "references"), plural(s.KeyRefs, "key", "keys"), plural(s.SubPaths, "subPath mount", "subPath mounts"))
	listNote(w, "optional references kubelet will skip because the object or key isn't there", r.Notes.OptionalSkipped)
	listNote(w, "keys not checked, because they're made outside these files", r.Notes.KeysUnknown)
	listNote(w, "assumed to exist (--exists), keys not checked", r.Notes.Exists)
	listNote(w, "subPathExpr not checked", r.Notes.SubPathExpr)
	for _, n := range r.Notes.Other {
		fmt.Fprintf(w, "note: %s\n", n)
	}
	errs, warns := 0, 0
	for _, f := range r.Findings {
		if f.Severity == "ERROR" {
			errs++
		} else {
			warns++
		}
		fmt.Fprintf(w, "\n%s %s  %s:%d  %s\n  %s\n  %s\n  fix: %s\n", f.Severity, f.Code, f.File, f.Line, f.Where, f.Ref, f.Message, f.Fix)
	}
	fmt.Fprintln(w)
	if len(r.Findings) == 0 {
		fmt.Fprintf(w, "No problems in %s and %s.\n", plural(s.References, "checked reference", "checked references"), plural(s.SubPaths, "subPath mount", "subPath mounts"))
		return
	}
	fmt.Fprintf(w, "%s, %s\n", plural(errs, "error", "errors"), plural(warns, "warning", "warnings"))
}

func escapeGitHubData(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	return r.Replace(s)
}

func escapeGitHubProp(s string) string {
	r := strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
	return r.Replace(s)
}

func writeGitHub(w io.Writer, r *report) {
	for _, f := range r.Findings {
		level := "warning"
		if f.Severity == "ERROR" {
			level = "error"
		}
		var props []string
		if f.File != "" {
			props = append(props, "file="+escapeGitHubProp(f.File))
		}
		if f.Line > 0 {
			props = append(props, fmt.Sprintf("line=%d", f.Line))
		}
		if f.Code != "" {
			props = append(props, "title="+escapeGitHubProp(f.Code))
		}
		msg := f.Message
		if f.Fix != "" {
			msg += " (fix: " + f.Fix + ")"
		}
		if len(props) > 0 {
			fmt.Fprintf(w, "::%s %s::%s\n", level, strings.Join(props, ","), escapeGitHubData(msg))
		} else {
			fmt.Fprintf(w, "::%s::%s\n", level, escapeGitHubData(msg))
		}
	}
}
