package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const deployHead = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: app
spec:
  selector:
    matchLabels: {app: web}
  template:
    metadata:
      labels: {app: web}
    spec:
`

const cmApp = `apiVersion: v1
kind: ConfigMap
metadata:
  name: web-config
  namespace: app
data:
  LOG_LEVEL: info
  app.yaml: "listen: 80"
binaryData:
  blob: AAEC
`

const secretApp = `apiVersion: v1
kind: Secret
metadata:
  name: web-db
  namespace: app
data:
  password: cGFzcw==
stringData:
  user: web
`

func runKeygap(t *testing.T, files map[string]string, args ...string) (int, report, string) {
	t.Helper()
	dir := t.TempDir()
	var names []string
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, p)
	}
	sort.Strings(names)
	var out, errb bytes.Buffer
	code := run(append(append([]string{"--format", "json"}, args...), names...), strings.NewReader(""), &out, &errb)
	var rep report
	if code != 2 {
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("bad JSON: %v\n%s", err, out.String())
		}
	} else if out.Len() != 0 {
		t.Fatalf("exit 2 with stdout:\n%s", out.String())
	}
	return code, rep, errb.String()
}

func codes(rep report) []string {
	var c []string
	for _, f := range rep.Findings {
		c = append(c, f.Severity+" "+f.Code)
	}
	return c
}

func pod(spec string) string { return deployHead + spec }

func TestExternalSecretTemplateKeys(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		known        bool
	}{
		{"default replace", "{template: {data: {rendered: redacted}}}", true},
		{"explicit replace", "{template: {mergePolicy: Replace, data: {rendered: redacted}}}", true},
		{"template from", "{template: {data: {rendered: redacted}, templateFrom: [{configMap: {name: config}}]}}", false},
		{"merged data", "{template: {mergePolicy: Merge, data: {rendered: redacted}}}", false},
		{"merged secret", "{creationPolicy: Merge, template: {data: {rendered: redacted}}}", false},
		{"create or merge", "{creationPolicy: CreateOrMerge, template: {data: {rendered: redacted}}}", false},
		{"empty sources", "{template: {templateFrom: [], data: {rendered: redacted}}}", true},
		{"no template data", "{template: {}}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := `apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: ext, namespace: app}
spec:
  data: [{secretKey: raw, remoteRef: {key: example}}]
  dataFrom: [{extract: {key: more}}]
  target: ` + tc.target + "\n---\n" + pod(`      containers:
        - name: web
          env:
            - {name: A, valueFrom: {secretKeyRef: {name: ext, key: rendered}}}
            - {name: B, valueFrom: {secretKeyRef: {name: ext, key: raw}}}
`)
			code, rep, stderr := runKeygap(t, map[string]string{"input.yaml": manifest})
			if tc.known {
				if code != 1 || !reflect.DeepEqual(codes(rep), []string{"ERROR missing-key"}) || !strings.Contains(rep.Findings[0].Message, "raw") {
					t.Fatalf("wanted only the replaced key reported: %+v, %s", rep, stderr)
				}
			} else if code != 0 || len(rep.Findings) != 0 || len(rep.Notes.KeysUnknown) != 2 {
				t.Fatalf("wanted unchecked keys: %+v, %s", rep, stderr)
			}
		})
	}
}

func TestRules(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		args  []string
		want  []string
		check func(t *testing.T, rep report)
	}{
		{
			name: "all present",
			files: map[string]string{"a.yaml": cmApp + "---\n" + secretApp + "---\n" + pod(`      containers:
        - name: web
          image: web:1
          env:
            - name: LOG_LEVEL
              valueFrom: {configMapKeyRef: {name: web-config, key: LOG_LEVEL}}
            - name: DB_USER
              valueFrom: {secretKeyRef: {name: web-db, key: user}}
            - name: DB_PASSWORD
              valueFrom: {secretKeyRef: {name: web-db, key: password}}
          envFrom:
            - configMapRef: {name: web-config}
          volumeMounts:
            - {name: cfg, mountPath: /etc/web/app.yaml, subPath: app.yaml}
            - {name: cfg, mountPath: /etc/web/blob, subPath: ./blob}
      volumes:
        - name: cfg
          configMap: {name: web-config}
`)},
			want: nil,
			check: func(t *testing.T, rep report) {
				if rep.Stats.References != 5 || rep.Stats.KeyRefs != 3 || rep.Stats.SubPaths != 2 {
					t.Errorf("stats %+v", rep.Stats)
				}
			},
		},
		{
			name: "missing key with suggestion",
			files: map[string]string{"a.yaml": secretApp + "---\n" + pod(`      containers:
        - name: web
          env:
            - name: P
              valueFrom: {secretKeyRef: {name: web-db, key: Password}}
`)},
			want: []string{"ERROR missing-key"},
			check: func(t *testing.T, rep report) {
				f := rep.Findings[0]
				if !strings.Contains(f.Fix, `use key "password"`) || !strings.Contains(f.Message, "couldn't find key Password in Secret app/web-db") || f.Line != 27 {
					t.Errorf("%+v", f)
				}
			},
		},
		{
			name: "optional key and object missing are notes",
			files: map[string]string{"a.yaml": secretApp + "---\n" + pod(`      containers:
        - name: web
          env:
            - name: P
              valueFrom: {secretKeyRef: {name: web-db, key: nope, optional: true}}
            - name: Q
              valueFrom: {configMapKeyRef: {name: gone, key: x, optional: true}}
          envFrom:
            - secretRef: {name: gone-too, optional: true}
`)},
			want: nil,
			check: func(t *testing.T, rep report) {
				if len(rep.Notes.OptionalSkipped) != 3 {
					t.Errorf("notes %+v", rep.Notes)
				}
			},
		},
		{
			name: "wrong kind",
			files: map[string]string{"a.yaml": secretApp + "---\n" + pod(`      containers:
        - name: web
          envFrom:
            - configMapRef: {name: web-db}
`)},
			want: []string{"ERROR wrong-kind"},
		},
		{
			name: "wrong namespace, default namespace from flag",
			files: map[string]string{"a.yaml": strings.Replace(cmApp, "  namespace: app\n", "", 1) + "---\n" + pod(`      containers:
        - name: web
          envFrom:
            - configMapRef: {name: web-config}
`)},
			want: []string{"ERROR wrong-namespace"},
			check: func(t *testing.T, rep report) {
				if !strings.Contains(rep.Findings[0].Message, "in namespace default, but the pod runs in app") {
					t.Error(rep.Findings[0].Message)
				}
			},
		},
		{
			name: "namespace flag puts both in the same namespace",
			files: map[string]string{"a.yaml": strings.Replace(cmApp, "  namespace: app\n", "", 1) + "---\n" + pod(`      containers:
        - name: web
          envFrom:
            - configMapRef: {name: web-config}
`)},
			args: []string{"-n", "app"},
			want: nil,
		},
		{
			name: "kustomize hash name",
			files: map[string]string{"a.yaml": strings.Replace(cmApp, "web-config", "web-config-5h8m9k2f7t", 1) + "---\n" + pod(`      containers:
        - name: web
          envFrom:
            - configMapRef: {name: web-config}
`)},
			want: []string{"ERROR missing-object"},
			check: func(t *testing.T, rep report) {
				if !strings.Contains(rep.Findings[0].Fix, "web-config-5h8m9k2f7t") {
					t.Error(rep.Findings[0].Fix)
				}
			},
		},
		{
			name: "object not in input, then --exists",
			files: map[string]string{"a.yaml": pod(`      containers:
        - name: web
          env:
            - name: TOKEN
              valueFrom: {secretKeyRef: {name: api-token, key: token}}
`)},
			want: []string{"WARN not-in-input"},
		},
		{
			name: "--exists with namespace",
			files: map[string]string{"a.yaml": pod(`      containers:
        - name: web
          env:
            - name: TOKEN
              valueFrom: {secretKeyRef: {name: api-token, key: token}}
`)},
			args: []string{"--exists", "secret/app/api-token"},
			want: nil,
			check: func(t *testing.T, rep report) {
				if len(rep.Notes.Exists) != 1 || len(rep.Notes.KeysUnknown) != 1 {
					t.Errorf("%+v", rep.Notes)
				}
			},
		},
		{
			name: "binaryData read as env",
			files: map[string]string{"a.yaml": cmApp + "---\n" + pod(`      containers:
        - name: web
          env:
            - name: B
              valueFrom: {configMapKeyRef: {name: web-config, key: blob}}
      volumes:
        - name: v
          configMap:
            name: web-config
            items: [{key: blob, path: data/blob.bin}]
`)},
			want: []string{"ERROR binary-data-key"},
		},
		{
			name: "volume items missing key and nested subPath",
			files: map[string]string{"a.yaml": cmApp + "---\n" + pod(`      containers:
        - name: web
          volumeMounts:
            - {name: v, mountPath: /etc/a, subPath: conf/app.yaml}
            - {name: v, mountPath: /etc/b, subPath: conf}
            - {name: v, mountPath: /etc/c, subPath: app.yaml}
      volumes:
        - name: v
          configMap:
            name: web-config
            items:
              - {key: app.yaml, path: conf/app.yaml}
`)},
			want: []string{"ERROR subpath-not-in-volume"},
			check: func(t *testing.T, rep report) {
				if !strings.Contains(rep.Findings[0].Fix, `"conf/app.yaml"`) && !strings.Contains(rep.Findings[0].Message, `"conf/app.yaml"`) {
					t.Error(rep.Findings[0])
				}
			},
		},
		{
			name: "volume item key missing",
			files: map[string]string{"a.yaml": secretApp + "---\n" + pod(`      containers:
        - name: web
          volumeMounts:
            - {name: v, mountPath: /etc/a, subPath: pw}
      volumes:
        - name: v
          secret:
            secretName: web-db
            items:
              - {key: passwd, path: pw}
`)},
			want: []string{"ERROR missing-key"},
			check: func(t *testing.T, rep report) {
				if !strings.Contains(rep.Findings[0].Message, "references non-existent secret key: passwd") || !strings.Contains(rep.Findings[0].Message, "ContainerCreating") {
					t.Error(rep.Findings[0].Message)
				}
			},
		},
		{
			name: "optional volume item missing makes subPath a directory",
			files: map[string]string{"a.yaml": secretApp + "---\n" + pod(`      containers:
        - name: web
          volumeMounts:
            - {name: v, mountPath: /etc/a, subPath: pw}
      volumes:
        - name: v
          secret:
            secretName: web-db
            optional: true
            items:
              - {key: passwd, path: pw}
`)},
			want: []string{"ERROR subpath-not-in-volume"},
		},
		{
			name: "projected volume, init container",
			files: map[string]string{"a.yaml": cmApp + "---\n" + secretApp + "---\n" + pod(`      initContainers:
        - name: init
          volumeMounts:
            - {name: all, mountPath: /x, subPath: user}
            - {name: all, mountPath: /y, subPath: LOG_LEVEL}
            - {name: all, mountPath: /z, subPath: missing}
      containers:
        - name: web
      volumes:
        - name: all
          projected:
            sources:
              - configMap: {name: web-config}
              - secret: {name: web-db}
              - serviceAccountToken: {path: token}
`)},
			want: []string{"ERROR subpath-not-in-volume"},
			check: func(t *testing.T, rep report) {
				if !strings.Contains(rep.Findings[0].Where, "init container init") {
					t.Error(rep.Findings[0].Where)
				}
			},
		},
		{
			name: "sealed secret, external secret, certificate, token secret",
			files: map[string]string{"a.yaml": `apiVersion: bitnami.com/v1alpha1
kind: SealedSecret
metadata: {name: sealed, namespace: app}
spec:
  encryptedData: {password: AgB4}
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: ext, namespace: app}
spec:
  target: {name: ext-target}
  data:
    - secretKey: api-key
      remoteRef: {key: x}
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: ext-all, namespace: app}
spec:
  dataFrom:
    - extract: {key: x}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: c, namespace: app}
spec:
  secretName: web-tls
---
apiVersion: v1
kind: Secret
metadata:
  name: sa-token
  namespace: app
  annotations: {kubernetes.io/service-account.name: web}
type: kubernetes.io/service-account-token
---
` + pod(`      containers:
        - name: web
          env:
            - {name: A, valueFrom: {secretKeyRef: {name: sealed, key: password}}}
            - {name: B, valueFrom: {secretKeyRef: {name: ext-target, key: api-key}}}
            - {name: C, valueFrom: {secretKeyRef: {name: ext-all, key: anything}}}
            - {name: D, valueFrom: {secretKeyRef: {name: web-tls, key: tls.key}}}
            - {name: E, valueFrom: {secretKeyRef: {name: sa-token, key: token}}}
            - {name: F, valueFrom: {secretKeyRef: {name: web-tls, key: ca.crt}}}
            - {name: G, valueFrom: {secretKeyRef: {name: ext, key: api-key}}}
`)},
			want: []string{"WARN may-be-missing", "WARN not-in-input"},
			check: func(t *testing.T, rep report) {
				if len(rep.Notes.KeysUnknown) != 1 {
					t.Errorf("%+v", rep.Notes)
				}
			},
		},
		{
			name: "cronjob, job, pod, custom resource with a pod template",
			files: map[string]string{"a.yaml": cmApp + `---
apiVersion: batch/v1
kind: CronJob
metadata: {name: cj, namespace: app}
spec:
  schedule: "* * * * *"
  jobTemplate:
    spec:
      template:
        spec:
          containers:
            - name: c
              envFrom: [{configMapRef: {name: web-confg}}]
---
apiVersion: v1
kind: Pod
metadata: {name: p, namespace: app}
spec:
  containers:
    - name: c
      env: [{name: X, valueFrom: {configMapKeyRef: {name: web-config, key: LOG_LEVL}}}]
---
apiVersion: argoproj.io/v1alpha1
kind: Rollout
metadata: {name: r, namespace: app}
spec:
  template:
    spec:
      containers:
        - name: c
          env: [{name: X, valueFrom: {configMapKeyRef: {name: web-config, key: log_level}}}]
`},
			want: []string{"ERROR missing-object", "ERROR missing-key", "ERROR missing-key"},
			check: func(t *testing.T, rep report) {
				if rep.Stats.PodTemplates != 3 {
					t.Errorf("%+v", rep.Stats)
				}
				if !strings.Contains(rep.Findings[2].Fix, `"LOG_LEVEL"`) {
					t.Error(rep.Findings[2].Fix)
				}
			},
		},
		{
			name: "kubectl List in JSON",
			files: map[string]string{"a.json": `{
  "apiVersion": "v1",
  "kind": "List",
  "items": [
    {"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "c", "namespace": "x"}, "data": {"k": "v"}},
    {
      "apiVersion": "v1",
      "kind": "Pod",
      "metadata": {"name": "p", "namespace": "x"},
      "spec": {"containers": [{"name": "c", "env": [{"name": "K", "valueFrom": {"configMapKeyRef": {"name": "c", "key": "kk"}}}]}]}
    }
  ]
}
`},
			want: []string{"ERROR missing-key"},
			check: func(t *testing.T, rep report) {
				if rep.Findings[0].Line != 10 {
					t.Errorf("line %d", rep.Findings[0].Line)
				}
			},
		},
		{
			name: "anchors and merge keys",
			files: map[string]string{"a.yaml": cmApp + "---\n" + pod(`      containers:
        - name: web
          env:
            - name: A
              valueFrom:
                configMapKeyRef: &ref {name: web-config, key: LOG_LEVEL}
            - name: B
              valueFrom:
                configMapKeyRef:
                  <<: *ref
                  key: MISSING
`)},
			want: []string{"ERROR missing-key"},
		},
		{
			name: "duplicate object",
			files: map[string]string{"a.yaml": cmApp + "---\n" + cmApp + "---\n" + pod(`      containers:
        - name: web
          envFrom: [{configMapRef: {name: web-config}}]
`)},
			want: []string{"WARN duplicate-object"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, rep, stderr := runKeygap(t, tc.files, tc.args...)
			if code == 2 {
				t.Fatalf("exit 2: %s", stderr)
			}
			if got := codes(rep); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v\n%+v", got, tc.want, rep.Findings)
			}
			wantCode := 0
			for _, w := range tc.want {
				if strings.HasPrefix(w, "ERROR") {
					wantCode = 1
				}
			}
			if code != wantCode {
				t.Errorf("exit %d, want %d", code, wantCode)
			}
			if tc.check != nil {
				tc.check(t, rep)
			}
		})
	}
}

func TestRefuses(t *testing.T) {
	cases := map[string]string{
		"optional as string":    pod("      containers:\n        - name: web\n          envFrom: [{configMapRef: {name: x, optional: \"true\"}}]\n"),
		"key as number":         pod("      containers:\n        - name: web\n          env: [{name: X, valueFrom: {configMapKeyRef: {name: x, key: 8080}}}]\n"),
		"ref without name":      pod("      containers:\n        - name: web\n          env: [{name: X, valueFrom: {secretKeyRef: {key: k}}}]\n"),
		"no containers":         pod("      containers: []\n"),
		"no template":           "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: d}\nspec:\n  replicas: 1\n",
		"template in name":      pod("      containers:\n        - name: web\n          envFrom: [{configMapRef: {name: \"{{ .Values.cm }}\"}}]\n"),
		"no refs":               pod("      containers:\n        - name: web\n          image: x\n"),
		"no workloads":          cmApp,
		"env not a list":        pod("      containers:\n        - name: web\n          env: {name: X}\n"),
		"container has no name": pod("      containers:\n        - image: web\n          envFrom: [{configMapRef: {name: x}}]\n"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			code, _, stderr := runKeygap(t, map[string]string{"a.yaml": data})
			if code != 2 || !strings.Contains(stderr, "can't trust the input") {
				t.Fatalf("exit %d: %s", code, stderr)
			}
		})
	}
}

func TestExistsFlag(t *testing.T) {
	var e existsFlag
	for _, bad := range []string{"secret", "pod/x", "secret//x", "secret/a/b/c", "configmap/"} {
		if err := e.Set(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := e.Set("CM/ns/x"); err != nil || e[0] != (objKey{"ConfigMap", "ns", "x"}) {
		t.Errorf("%v %+v", err, e)
	}
}

func TestNearestName(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cands []string
		want  string
	}{
		{"pasword", []string{"user", "password"}, "password"},
		{"db_host", []string{"DB-HOST", "x"}, "DB-HOST"},
		{"app", []string{"app-5h8m9k2f7t", "apx"}, "app-5h8m9k2f7t"},
		{"abc", []string{"abd"}, ""},
		{"token", []string{"ca.crt"}, ""},
	} {
		if got := nearestName(tc.name, tc.cands); got != tc.want {
			t.Errorf("nearestName(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestExitCodes(t *testing.T) {
	warnOnly := map[string]string{"a.yaml": pod("      containers:\n        - name: web\n          envFrom: [{secretRef: {name: elsewhere}}]\n")}
	for failOn, want := range map[string]int{"error": 0, "warn": 1, "never": 0} {
		if code, _, _ := runKeygap(t, warnOnly, "--fail-on", failOn); code != want {
			t.Errorf("--fail-on %s: exit %d, want %d", failOn, code, want)
		}
	}
	var out, errb bytes.Buffer
	if code := run([]string{"--fail-on", "sometimes", "x"}, nil, &out, &errb); code != 2 || out.Len() != 0 {
		t.Errorf("bad flag: exit %d", code)
	}
}
