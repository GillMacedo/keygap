package main

import (
	"fmt"
	"sort"
	"strings"
)

// A source is something in the input (or on the command line) that makes a
// ConfigMap or Secret exist in a namespace: the object itself, or a
// SealedSecret, ExternalSecret or cert-manager Certificate that creates it.
type source struct {
	kind      string // ConfigMap or Secret
	namespace string
	name      string
	from      string // "ConfigMap", "Secret", "SealedSecret", "ExternalSecret", "Certificate", "--exists"
	file      string
	line      int
	keysKnown bool
	keys      map[string]string // key -> where it is: data, binaryData, stringData, or a note
	maybe     map[string]string // keys that may be missing, with the reason
}

func (s *source) loc() string {
	if s.from == "--exists" {
		return "--exists"
	}
	return fmt.Sprintf("%s:%d", s.file, s.line)
}

func (s *source) desc() string {
	return fmt.Sprintf("%s %s/%s", s.kind, s.namespace, s.name)
}

// ref names the object and where it comes from, for messages.
func (s *source) ref() string {
	switch {
	case s.from == "--exists":
		return s.desc() + " (--exists)"
	case s.from != s.kind:
		return fmt.Sprintf("%s (made by the %s at %s)", s.desc(), s.from, s.loc())
	}
	return fmt.Sprintf("%s (%s)", s.desc(), s.loc())
}

func (s *source) sortedKeys() []string {
	var ks []string
	for k := range s.keys {
		ks = append(ks, k)
	}
	for k := range s.maybe {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

type objKey struct{ kind, namespace, name string }

type index struct {
	byKey      map[objKey]*source
	all        []*source
	duplicates []*source // a second definition of the same object
	notes      []string
}

func (ix *index) add(s *source) {
	k := objKey{s.kind, s.namespace, s.name}
	if old, ok := ix.byKey[k]; ok {
		if s.from == "--exists" {
			return // the input defines it, so its keys are known
		}
		if old.from == s.from {
			// kubectl apply applies both; the later one wins.
			ix.duplicates = append(ix.duplicates, s)
		} else {
			// Two different things make the same object, such as a Secret
			// and the SealedSecret that writes it. Keep every key either has.
			if old.keys == nil {
				old.keys = map[string]string{}
			}
			for kk, w := range s.keys {
				old.keys[kk] = w
			}
			for kk, w := range s.maybe {
				if old.maybe == nil {
					old.maybe = map[string]string{}
				}
				old.maybe[kk] = w
			}
			old.keysKnown = old.keysKnown && s.keysKnown
			return
		}
	}
	ix.byKey[k] = s
	ix.all = append(ix.all, s)
}

func isCore(o *object) bool { return o.apiVersion == "v1" }

// buildIndex collects every ConfigMap and Secret the input defines or
// creates. defNS is the namespace for objects that don't set one.
func buildIndex(objs []*object, defNS string, exists []objKey) (*index, error) {
	ix := &index{byKey: map[objKey]*source{}}
	for _, o := range objs {
		ns := o.ns(defNS)
		group := o.apiVersion
		if i := strings.IndexByte(group, '/'); i >= 0 {
			group = group[:i]
		}
		where := fmt.Sprintf("%s:%d %s %s", o.file, o.line, o.kind, o.name)
		switch {
		case o.kind == "ConfigMap" && isCore(o):
			s := &source{kind: "ConfigMap", namespace: ns, name: o.name, from: "ConfigMap", file: o.file, line: o.line, keysKnown: true, keys: map[string]string{}}
			for _, field := range []string{"data", "binaryData"} {
				if err := addKeys(s, o.v.get(field), field, where); err != nil {
					return nil, err
				}
			}
			ix.add(s)
		case o.kind == "Secret" && isCore(o):
			s := &source{kind: "Secret", namespace: ns, name: o.name, from: "Secret", file: o.file, line: o.line, keysKnown: true, keys: map[string]string{}}
			for _, field := range []string{"data", "stringData"} {
				if err := addKeys(s, o.v.get(field), field, where); err != nil {
					return nil, err
				}
			}
			if t, _ := o.v.get("type").str(); t == "kubernetes.io/service-account-token" {
				for _, k := range []string{"token", "ca.crt", "namespace"} {
					if _, ok := s.keys[k]; !ok {
						s.keys[k] = "added by the token controller"
					}
				}
			}
			ix.add(s)
		case o.kind == "SealedSecret" && group == "bitnami.com":
			s := &source{kind: "Secret", namespace: ns, name: o.name, from: "SealedSecret", file: o.file, line: o.line, keysKnown: true, keys: map[string]string{}}
			if err := addKeys(s, o.v.path("spec", "encryptedData"), "spec.encryptedData", where); err != nil {
				return nil, err
			}
			if err := addKeys(s, o.v.path("spec", "template", "data"), "spec.template.data", where); err != nil {
				return nil, err
			}
			ix.add(s)
		case o.kind == "ExternalSecret" && group == "external-secrets.io":
			spec := o.v.get("spec")
			policy, _ := spec.path("target", "creationPolicy").str()
			if policy == "None" {
				ix.notes = append(ix.notes, fmt.Sprintf("%s has creationPolicy None, so it creates no Secret", where))
				continue
			}
			name := o.name
			if n, ok := spec.path("target", "name").str(); ok && n != "" {
				name = n
			}
			s := &source{kind: "Secret", namespace: ns, name: name, from: "ExternalSecret", file: o.file, line: o.line, keys: map[string]string{}}
			template := spec.path("target", "template")
			mergesSecret := policy == "Merge" || policy == "CreateOrMerge"
			if template != nil {
				// Replace uses the template's output keys, even for dataFrom input.
				data := template.get("data")
				from := template.get("templateFrom")
				policyField := template.get("mergePolicy")
				merge, _ := policyField.str()
				replaces := policyField == nil || merge == "Replace"
				noSources := from == nil || (from.kind == vSeq && len(from.items) == 0)
				hasDataKeys := data != nil && data.kind == vMap && len(data.keys) > 0
				s.keysKnown = !mergesSecret && replaces && noSources && hasDataKeys
				if s.keysKnown {
					if err := addKeys(s, data, "spec.target.template.data", where); err != nil {
						return nil, err
					}
				}
				ix.add(s)
				continue
			}
			s.keysKnown = !mergesSecret && spec.get("dataFrom") == nil
			if d := spec.get("data"); d != nil && d.kind == vSeq {
				for _, it := range d.items {
					if k, ok := it.get("secretKey").str(); ok {
						s.keys[k] = "spec.data"
					}
				}
			}
			ix.add(s)
		case o.kind == "Certificate" && group == "cert-manager.io":
			name, ok := o.v.path("spec", "secretName").str()
			if !ok || name == "" {
				continue
			}
			s := &source{kind: "Secret", namespace: ns, name: name, from: "Certificate", file: o.file, line: o.line, keysKnown: true,
				keys:  map[string]string{"tls.crt": "written by cert-manager", "tls.key": "written by cert-manager"},
				maybe: map[string]string{"ca.crt": "cert-manager writes ca.crt only when it knows the issuing CA, and with ACME issuers such as Let's Encrypt it usually doesn't"}}
			if f := o.v.path("spec", "additionalOutputFormats"); f != nil && f.kind == vSeq {
				for _, it := range f.items {
					switch t, _ := it.get("type").str(); t {
					case "CombinedPEM":
						s.keys["tls-combined.pem"] = "spec.additionalOutputFormats"
					case "DER":
						s.keys["key.der"] = "spec.additionalOutputFormats"
					}
				}
			}
			if ks := o.v.path("spec", "keystores"); ks != nil {
				s.keysKnown = false
			}
			ix.add(s)
		}
	}
	for _, e := range exists {
		ix.add(&source{kind: e.kind, namespace: e.namespace, name: e.name, from: "--exists"})
	}
	return ix, nil
}

func addKeys(s *source, m *val, field, where string) error {
	if m == nil || m.kind == vNull {
		return nil
	}
	if m.kind != vMap {
		return untrusted("%s: %s is %s, expected a mapping", where, field, kindName(m))
	}
	for _, k := range m.keys {
		if strings.Contains(k, "{{") {
			return untrusted("%s: %s key %q has {{ }}, so it's an unrendered template; render it first", where, field, k)
		}
		s.keys[k] = field
	}
	return nil
}
