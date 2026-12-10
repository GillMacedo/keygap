package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

type finding struct {
	Severity string `json:"severity"`
	Code     string `json:"code"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Where    string `json:"where"`
	Ref      string `json:"ref"`
	Message  string `json:"message"`
	Fix      string `json:"fix"`
}

type stats struct {
	Files        int `json:"files"`
	Objects      int `json:"objects"`
	PodTemplates int `json:"podTemplates"`
	ConfigMaps   int `json:"configMaps"`
	Secrets      int `json:"secrets"`
	References   int `json:"references"`
	KeyRefs      int `json:"keyReferences"`
	SubPaths     int `json:"subPathMounts"`
}

type notes struct {
	OptionalSkipped []string `json:"optionalSkipped"`
	KeysUnknown     []string `json:"keysNotKnown"`
	Exists          []string `json:"assumedToExist"`
	SubPathExpr     []string `json:"subPathExprNotChecked"`
	Other           []string `json:"other"`
}

// ref is one place a pod reads a ConfigMap or Secret.
type ref struct {
	kind     string // ConfigMap or Secret
	name     string
	ns       string
	key      string // "" when the whole object is used
	optional bool
	use      string // env, envFrom, volume, projected
	file     string
	line     int
	where    string
	text     string
}

// podTemplate is a pod spec inside an object.
type podTemplate struct {
	obj  *object
	spec *val
	ns   string
}

type checker struct {
	ix       *index
	defNS    string
	findings []finding
	stats    stats
	notes    notes
}

// workloads maps kinds whose pod template keygap knows to its path.
var workloads = map[string][]string{
	"Pod":                   {"spec"},
	"PodTemplate":           {"template", "spec"},
	"Deployment":            {"spec", "template", "spec"},
	"StatefulSet":           {"spec", "template", "spec"},
	"DaemonSet":             {"spec", "template", "spec"},
	"ReplicaSet":            {"spec", "template", "spec"},
	"ReplicationController": {"spec", "template", "spec"},
	"Job":                   {"spec", "template", "spec"},
	"CronJob":               {"spec", "jobTemplate", "spec", "template", "spec"},
}

var builtinGroups = map[string]bool{"v1": true, "apps": true, "batch": true, "extensions": true}

func apiGroup(apiVersion string) string {
	if i := strings.IndexByte(apiVersion, '/'); i >= 0 {
		return apiVersion[:i]
	}
	return apiVersion
}

// podTemplates finds the pod specs in an object. Built-in workloads must
// have one; any other kind is searched at spec.template.spec and
// spec.jobTemplate.spec.template.spec (Argo Rollouts, Knative, KEDA).
func podTemplates(o *object, defNS string) ([]podTemplate, error) {
	ns := o.ns(defNS)
	if p, ok := workloads[o.kind]; ok && builtinGroups[apiGroup(o.apiVersion)] {
		spec := o.v.path(p...)
		if spec == nil || spec.kind != vMap {
			return nil, untrusted("%s:%d: %s %s has no %s, so the file may be cut off or invalid", o.file, o.line, o.kind, o.name, strings.Join(p, "."))
		}
		return []podTemplate{{o, spec, ns}}, nil
	}
	var out []podTemplate
	for _, p := range [][]string{{"spec", "template", "spec"}, {"spec", "jobTemplate", "spec", "template", "spec"}} {
		spec := o.v.path(p...)
		if spec != nil && spec.kind == vMap && spec.get("containers") != nil {
			out = append(out, podTemplate{o, spec, ns})
		}
	}
	return out, nil
}

func invalid(o *object, v *val, format string, args ...any) error {
	line := o.line
	if v != nil {
		line = v.line
	}
	return untrusted("%s:%d: %s %s: %s; kubectl would reject this manifest", o.file, line, o.kind, o.name, fmt.Sprintf(format, args...))
}

// fields reads name, key and optional from a reference.
func readRef(o *object, v *val, nameField string, needKey bool) (name, key string, optional bool, err error) {
	if v.kind != vMap {
		return "", "", false, invalid(o, v, "a reference is %s, expected a mapping", kindName(v))
	}
	name, ok := v.get(nameField).str()
	if !ok || name == "" {
		return "", "", false, invalid(o, v, "a reference has no %s", nameField)
	}
	if needKey {
		key, ok = v.get("key").str()
		if !ok || key == "" {
			return "", "", false, invalid(o, v, "a reference to %s has no key", name)
		}
	}
	if ov := v.get("optional"); ov != nil && ov.kind != vNull {
		if ov.kind != vBool {
			return "", "", false, invalid(o, ov, "optional is %s, expected true or false", kindName(ov))
		}
		optional = ov.b
	}
	if strings.Contains(name, "{{") || strings.Contains(key, "{{") {
		return "", "", false, untrusted("%s:%d: %s %s references %q, which has {{ }}, so it's an unrendered template; render it first", o.file, v.line, o.kind, o.name, name+" "+key)
	}
	return name, key, optional, nil
}

func seqOf(o *object, v *val, what string) ([]*val, error) {
	if v == nil || v.kind == vNull {
		return nil, nil
	}
	if v.kind != vSeq {
		return nil, invalid(o, v, "%s is %s, expected a list", what, kindName(v))
	}
	return v.items, nil
}

// volumeInfo describes a pod volume made from ConfigMaps or Secrets.
type volumeInfo struct {
	name    string
	sources []volSource
}

type volSource struct {
	r     ref
	items [][2]string // key, path; empty means every key
}

func (c *checker) checkPod(pt podTemplate) error {
	o := pt.obj
	spec := pt.spec
	label := fmt.Sprintf("%s %s/%s", o.kind, pt.ns, o.name)
	vols := map[string]*volumeInfo{}
	volList, err := seqOf(o, spec.get("volumes"), "spec.volumes")
	if err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, vv := range volList {
		vname, ok := vv.get("name").str()
		if !ok || vname == "" {
			return invalid(o, vv, "a volume has no name")
		}
		declared[vname] = true
		vi := &volumeInfo{name: vname}
		where := fmt.Sprintf("%s, volume %s", label, vname)
		add := func(sv *val, kind, nameField, use string) error {
			name, _, optional, err := readRef(o, sv, nameField, false)
			if err != nil {
				return err
			}
			vs := volSource{r: ref{kind: kind, name: name, ns: pt.ns, optional: optional, use: use, file: o.file, line: sv.line, where: where}}
			items, err := seqOf(o, sv.get("items"), "items")
			if err != nil {
				return err
			}
			for _, it := range items {
				k, ok1 := it.get("key").str()
				p, ok2 := it.get("path").str()
				if !ok1 || !ok2 || k == "" || p == "" {
					return invalid(o, it, "a volume item needs key and path")
				}
				vs.items = append(vs.items, [2]string{k, p})
			}
			vi.sources = append(vi.sources, vs)
			return nil
		}
		if cm := vv.get("configMap"); cm != nil {
			if err := add(cm, "ConfigMap", "name", "volume"); err != nil {
				return err
			}
		}
		if sec := vv.get("secret"); sec != nil {
			if err := add(sec, "Secret", "secretName", "volume"); err != nil {
				return err
			}
		}
		if pr := vv.get("projected"); pr != nil {
			srcs, err := seqOf(o, pr.get("sources"), "projected.sources")
			if err != nil {
				return err
			}
			for _, s := range srcs {
				if cm := s.get("configMap"); cm != nil {
					if err := add(cm, "ConfigMap", "name", "projected"); err != nil {
						return err
					}
				}
				if sec := s.get("secret"); sec != nil {
					if err := add(sec, "Secret", "name", "projected"); err != nil {
						return err
					}
				}
			}
		}
		if len(vi.sources) > 0 {
			vols[vname] = vi
			for _, vs := range vi.sources {
				c.checkVolumeSource(vs)
			}
		}
	}

	if pt.obj.kind == "StatefulSet" {
		vcts, err := seqOf(o, o.v.path("spec", "volumeClaimTemplates"), "spec.volumeClaimTemplates")
		if err != nil {
			return err
		}
		for _, vct := range vcts {
			if n, ok := vct.path("metadata", "name").str(); ok {
				declared[n] = true
			}
		}
	}
	if _, builtin := workloads[o.kind]; !builtin || !builtinGroups[apiGroup(o.apiVersion)] {
		declared = nil // a controller may add volumes keygap can't see
	}
	for _, field := range []string{"initContainers", "containers", "ephemeralContainers"} {
		ctrs, err := seqOf(o, spec.get(field), field)
		if err != nil {
			return err
		}
		if field == "containers" && len(ctrs) == 0 {
			return untrusted("%s:%d: %s %s has no containers, so the file may be cut off or invalid", o.file, spec.line, o.kind, o.name)
		}
		for _, ctr := range ctrs {
			cname, ok := ctr.get("name").str()
			if !ok || cname == "" {
				return invalid(o, ctr, "a container has no name")
			}
			cl := fmt.Sprintf("%s, container %s", label, cname)
			if field == "initContainers" {
				cl = fmt.Sprintf("%s, init container %s", label, cname)
			}
			if err := c.checkContainer(pt, ctr, cl, vols, declared); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *checker) checkContainer(pt podTemplate, ctr *val, label string, vols map[string]*volumeInfo, declared map[string]bool) error {
	o := pt.obj
	envs, err := seqOf(o, ctr.get("env"), "env")
	if err != nil {
		return err
	}
	for _, e := range envs {
		ename, _ := e.get("name").str()
		vf := e.get("valueFrom")
		if vf == nil {
			continue
		}
		for _, f := range []struct{ field, kind string }{{"configMapKeyRef", "ConfigMap"}, {"secretKeyRef", "Secret"}} {
			rv := vf.get(f.field)
			if rv == nil {
				continue
			}
			name, key, optional, err := readRef(o, rv, "name", true)
			if err != nil {
				return err
			}
			c.checkRef(ref{kind: f.kind, name: name, ns: pt.ns, key: key, optional: optional, use: "env", file: o.file, line: lineOf(rv, "key"),
				where: fmt.Sprintf("%s, env %s", label, ename), text: fmt.Sprintf("%s %s key %q", f.field, name, key)})
		}
	}
	envFrom, err := seqOf(o, ctr.get("envFrom"), "envFrom")
	if err != nil {
		return err
	}
	for _, e := range envFrom {
		for _, f := range []struct{ field, kind string }{{"configMapRef", "ConfigMap"}, {"secretRef", "Secret"}} {
			rv := e.get(f.field)
			if rv == nil {
				continue
			}
			name, _, optional, err := readRef(o, rv, "name", false)
			if err != nil {
				return err
			}
			c.checkRef(ref{kind: f.kind, name: name, ns: pt.ns, optional: optional, use: "envFrom", file: o.file, line: rv.line,
				where: fmt.Sprintf("%s, envFrom", label), text: fmt.Sprintf("%s %s", f.field, name)})
		}
	}
	mounts, err := seqOf(o, ctr.get("volumeMounts"), "volumeMounts")
	if err != nil {
		return err
	}
	for _, m := range mounts {
		vname, _ := m.get("name").str()
		if declared != nil && !declared[vname] {
			// The API server rejects this, so the pod spec is invalid or the
			// file was cut off inside its volumes list.
			return invalid(o, m, "%s mounts volume %q, which the pod doesn't declare (the file may be cut off)", label, vname)
		}
		vi := vols[vname]
		if vi == nil {
			continue
		}
		mountPath, _ := m.get("mountPath").str()
		if expr, _ := m.get("subPathExpr").str(); expr != "" {
			c.notes.SubPathExpr = append(c.notes.SubPathExpr, fmt.Sprintf("%s, mount %s", label, mountPath))
			continue
		}
		sp, _ := m.get("subPath").str()
		if sp == "" {
			continue
		}
		c.checkSubPath(vi, sp, mountPath, fmt.Sprintf("%s, mount %s", label, mountPath), o.file, lineOf(m, "subPath"))
	}
	return nil
}

func lineOf(v *val, key string) int {
	if c := v.get(key); c != nil {
		return c.line
	}
	return v.line
}

func (c *checker) add(sev, code string, r ref, msg, fix string) {
	c.findings = append(c.findings, finding{Severity: sev, Code: code, File: r.file, Line: r.line, Where: r.where, Ref: r.text, Message: msg, Fix: fix})
}

// failure says what kubelet does when a reference can't be resolved.
func failure(r ref, kubeletMsg string) string {
	if r.use == "env" || r.use == "envFrom" {
		return fmt.Sprintf("kubelet fails with '%s' and the container stays in CreateContainerConfigError", kubeletMsg)
	}
	return fmt.Sprintf("kubelet fails the mount with '%s' and the pod stays in ContainerCreating", kubeletMsg)
}

func notFoundMsg(r ref) string {
	return fmt.Sprintf("%s %q not found", strings.ToLower(r.kind), r.name)
}

func keyMsg(r ref) string {
	switch {
	case r.use == "env":
		return fmt.Sprintf("couldn't find key %s in %s %s/%s", r.key, r.kind, r.ns, r.name)
	case r.kind == "ConfigMap":
		return "configmap references non-existent config key: " + r.key
	}
	return "references non-existent secret key: " + r.key
}

// lookup resolves a reference to its source. When it isn't there, it
// reports why and returns nil.
func (c *checker) lookup(r ref) *source {
	c.stats.References++
	if r.key != "" {
		c.stats.KeyRefs++
	}
	s := c.ix.byKey[objKey{r.kind, r.ns, r.name}]
	if s != nil {
		if s.from == "--exists" {
			c.notes.Exists = append(c.notes.Exists, fmt.Sprintf("%s %s/%s", r.kind, r.ns, r.name))
		}
		return s
	}
	if r.optional {
		c.notes.OptionalSkipped = append(c.notes.OptionalSkipped, fmt.Sprintf("%s (%s %s/%s isn't in the input)", r.where, r.kind, r.ns, r.name))
		return nil
	}
	other := "Secret"
	if r.kind == "Secret" {
		other = "ConfigMap"
	}
	if o := c.ix.byKey[objKey{other, r.ns, r.name}]; o != nil {
		c.add("ERROR", "wrong-kind", r,
			fmt.Sprintf("there is no %s %s/%s, but there is %s, so %s", r.kind, r.ns, r.name, o.ref(), failure(r, notFoundMsg(r))),
			fmt.Sprintf("reference it as a %s (%s)", other, refFieldFor(other, r.use)))
		return nil
	}
	var elsewhere []string
	for _, s := range c.ix.all {
		if s.kind == r.kind && s.name == r.name && s.namespace != r.ns {
			elsewhere = append(elsewhere, s.namespace)
		}
	}
	if len(elsewhere) > 0 {
		sort.Strings(elsewhere)
		c.add("ERROR", "wrong-namespace", r,
			fmt.Sprintf("%s %s is in namespace %s, but the pod runs in %s, and pods can only read objects in their own namespace, so %s", r.kind, r.name, strings.Join(dedupe(elsewhere), ", "), r.ns, failure(r, notFoundMsg(r))),
			fmt.Sprintf("create the %s in namespace %s too, or move the workload", r.kind, r.ns))
		return nil
	}
	var names []string
	for _, s := range c.ix.all {
		if s.kind == r.kind && s.namespace == r.ns {
			names = append(names, s.name)
		}
	}
	if best := nearestName(r.name, names); best != "" {
		c.add("ERROR", "missing-object", r,
			fmt.Sprintf("there is no %s %s/%s in the input, but there is %s, so %s", r.kind, r.ns, r.name, best, failure(r, notFoundMsg(r))),
			fmt.Sprintf("use name %q, or add the %s", best, r.kind))
		return nil
	}
	c.add("WARN", "not-in-input", r,
		fmt.Sprintf("%s %s/%s isn't in the input; if nothing else creates it, %s", r.kind, r.ns, r.name, failure(r, notFoundMsg(r))),
		fmt.Sprintf("add it to the files you check, pass --exists %s/%s/%s if it's created another way, or mark the reference optional", strings.ToLower(r.kind), r.ns, r.name))
	return nil
}

func refFieldFor(kind, use string) string {
	switch {
	case use == "env" && kind == "Secret":
		return "secretKeyRef"
	case use == "env":
		return "configMapKeyRef"
	case use == "envFrom" && kind == "Secret":
		return "secretRef"
	case use == "envFrom":
		return "configMapRef"
	case use == "volume" && kind == "Secret":
		return "secret.secretName"
	case use == "volume":
		return "configMap.name"
	case kind == "Secret":
		return "projected secret source"
	}
	return "projected configMap source"
}

func dedupe(s []string) []string {
	var out []string
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

func (c *checker) checkRef(r ref) {
	s := c.lookup(r)
	if s == nil || r.key == "" {
		return
	}
	c.checkKey(r, s)
}

// checkKey checks one key against a source that exists. It returns whether
// the key will be there.
func (c *checker) checkKey(r ref, s *source) bool {
	if !s.keysKnown {
		c.notes.KeysUnknown = append(c.notes.KeysUnknown, fmt.Sprintf("%s: key %q of %s", r.where, r.key, s.ref()))
		return true
	}
	where, ok := s.keys[r.key]
	if ok && r.use == "env" && r.kind == "ConfigMap" && where == "binaryData" {
		if r.optional {
			c.notes.OptionalSkipped = append(c.notes.OptionalSkipped, fmt.Sprintf("%s (key %q is in binaryData, which env doesn't read)", r.where, r.key))
			return false
		}
		c.add("ERROR", "binary-data-key", r,
			fmt.Sprintf("key %q of %s is in binaryData, and configMapKeyRef reads only data, so %s", r.key, s.ref(), failure(r, keyMsg(r))),
			"move the key to data, or mount the ConfigMap as a volume to read binary values")
		return false
	}
	if ok {
		return true
	}
	if why, maybe := s.maybe[r.key]; maybe {
		if !r.optional {
			c.add("WARN", "may-be-missing", r,
				fmt.Sprintf("%s may not have key %q: %s. When it's missing, %s", s.ref(), r.key, why, failure(r, keyMsg(r))),
				"check the Secret in the cluster, or mark the reference optional")
		}
		return true
	}
	if r.optional {
		c.notes.OptionalSkipped = append(c.notes.OptionalSkipped, fmt.Sprintf("%s (%s has no key %q)", r.where, s.desc(), r.key))
		return false
	}
	keys := s.sortedKeys()
	have := "it has no keys"
	if len(keys) > 0 {
		have = "it has " + strings.Join(quoteAll(keys), ", ")
	}
	fix := fmt.Sprintf("add key %q to the %s, or fix the key name", r.key, s.kind)
	if best := nearestName(r.key, keys); best != "" {
		fix = fmt.Sprintf("use key %q, or add %q to the %s", best, r.key, s.kind)
	}
	c.add("ERROR", "missing-key", r,
		fmt.Sprintf("%s has no key %q (%s), so %s", s.ref(), r.key, have, failure(r, keyMsg(r))),
		fix)
	return false
}

func quoteAll(s []string) []string {
	out := make([]string, len(s))
	for i, v := range s {
		out[i] = fmt.Sprintf("%q", v)
	}
	if len(out) > 12 {
		out = append(out[:12], fmt.Sprintf("and %d more", len(s)-12))
	}
	return out
}

func (c *checker) checkVolumeSource(vs volSource) {
	r := vs.r
	r.text = fmt.Sprintf("%s %s", strings.ToLower(r.kind[:1])+r.kind[1:], r.name)
	if r.use == "projected" {
		r.text = "projected " + r.text
	}
	s := c.lookup(r)
	if s == nil {
		return
	}
	for _, it := range vs.items {
		kr := r
		kr.key = it[0]
		kr.text = fmt.Sprintf("%s item key %q", r.text, it[0])
		c.stats.KeyRefs++
		c.checkKey(kr, s)
	}
}

// checkSubPath checks that a subPath names a file or directory the volume
// will have. When it doesn't, kubelet creates an empty directory there
// (makeMounts in pkg/kubelet/kubelet_pods.go) and the container sees a
// directory where it expects a file.
func (c *checker) checkSubPath(vi *volumeInfo, sp, mountPath, where, file string, line int) {
	entries := map[string]bool{}
	var descs []string
	for _, vs := range vi.sources {
		s := c.ix.byKey[objKey{vs.r.kind, vs.r.ns, vs.r.name}]
		if s == nil {
			if !vs.r.optional {
				return // the volume fails to mount; lookup already reported it
			}
			descs = append(descs, fmt.Sprintf("%s %s/%s (optional, not in the input)", vs.r.kind, vs.r.ns, vs.r.name))
			continue
		}
		if !s.keysKnown {
			c.notes.KeysUnknown = append(c.notes.KeysUnknown, fmt.Sprintf("%s: subPath %q in %s", where, sp, s.ref()))
			return
		}
		descs = append(descs, s.desc())
		if len(vs.items) == 0 {
			for _, k := range s.sortedKeys() {
				entries[k] = true
			}
			continue
		}
		for _, it := range vs.items {
			_, ok := s.keys[it[0]]
			_, maybe := s.maybe[it[0]]
			if !ok && !maybe {
				if !vs.r.optional {
					return // the mount fails; checkKey already reported it
				}
				continue
			}
			p := path.Clean(it[1])
			for p != "." && p != "/" {
				entries[p] = true
				p = path.Dir(p)
			}
		}
	}
	c.stats.SubPaths++
	clean := path.Clean(strings.TrimPrefix(sp, "./"))
	if entries[clean] {
		return
	}
	var files []string
	for e := range entries {
		files = append(files, e)
	}
	sort.Strings(files)
	have := "it will have no files"
	if len(files) > 0 {
		have = "it will have " + strings.Join(quoteAll(files), ", ")
	}
	r := ref{file: file, line: line, where: where, text: fmt.Sprintf("volume %s subPath %q", vi.name, sp)}
	fix := fmt.Sprintf("set subPath to one of the volume's files, or add %q to the %s", clean, strings.Join(descs, " or "))
	if best := nearestName(clean, files); best != "" {
		fix = fmt.Sprintf("use subPath %q, or add %q to the %s", best, clean, strings.Join(descs, " or "))
	}
	c.add("ERROR", "subpath-not-in-volume", r,
		fmt.Sprintf("volume %s (%s) will have no file %q (%s), so kubelet creates an empty directory with that name and mounts it at %s: the container finds a directory where it expects a file", vi.name, strings.Join(descs, ", "), clean, have, mountPath),
		fix)
}

// nearestName returns the candidate that looks like a typo of name, or a
// kustomize-generated name (name plus a hash suffix), or "".
func nearestName(name string, cands []string) string {
	best, bestD := "", 3
	norm := func(s string) string {
		return strings.NewReplacer("-", "", "_", "", ".", "").Replace(strings.ToLower(s))
	}
	for _, c := range cands {
		if c == name {
			continue
		}
		if strings.HasPrefix(c, name+"-") && len(c) == len(name)+11 {
			return c // kustomize's configMapGenerator and secretGenerator suffix
		}
		d := 3
		switch {
		case norm(c) == norm(name):
			d = 0
		case len(name) >= 4:
			d = levenshtein(name, c)
		}
		if d < bestD || d == bestD && c < best {
			best, bestD = c, d
		}
	}
	if bestD <= 2 {
		return best
	}
	return ""
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}
