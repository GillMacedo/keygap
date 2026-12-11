# keygap: find ConfigMap and Secret references that will break your Kubernetes pods

[![CI](https://github.com/GillMacedo/keygap/actions/workflows/ci.yml/badge.svg)](https://github.com/GillMacedo/keygap/actions/workflows/ci.yml) [![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**A Claude Code skill and Go CLI for platform and backend teams who ship Kubernetes manifests with Helm, kustomize or plain YAML. It checks every `secretKeyRef`, `configMapKeyRef`, `envFrom`, volume and `subPath` reference against the ConfigMaps and Secrets in the same rendered files, the way kubelet resolves them, and reports the ones that would leave a pod in CreateContainerConfigError, stuck in ContainerCreating, or holding an empty directory where it expects a config file.**

A Secret key is renamed from `password` to `db-password` and one Deployment still reads the old key. A typo, `pasword`, gets through review. A ConfigMap lives in another namespace than the pod. A kustomize `configMapGenerator` adds a hash suffix to the name, and a field kustomize doesn't rewrite still uses the plain name. `kubectl apply` and `helm upgrade` accept all of these, because the API server doesn't check references. The rollout then fails on the node with `couldn't find key pasword in Secret shop/checkout-db`. The quietest case is `subPath`: when it names a file the ConfigMap doesn't have, kubelet creates an empty directory with that name and mounts it, the pod starts, and the app finds a directory where its config file should be.

keygap reads the rendered manifests, finds every reference in every pod template (Deployments, StatefulSets, DaemonSets, Jobs, CronJobs, Pods and custom resources with `spec.template.spec`, such as Argo Rollouts), and checks each one against the ConfigMaps and Secrets in the input, plus the Secrets that SealedSecret, ExternalSecret and cert-manager Certificate objects create. It reads files only and never connects to a cluster.

## What you can ask Claude

- "This pod is stuck in CreateContainerConfigError. Which secretKeyRef or configMapKeyRef is wrong?"
- "I renamed keys in our app ConfigMap. Run keygap on the rendered chart and tell me what still reads the old names."
- "Why is /etc/app/config.yaml a directory inside the container?"
- "Check this kustomize overlay before I merge: do all env and volume references resolve in the shop namespace?"

## Install

As a Claude Code plugin:

    claude plugin marketplace add GillMacedo/keygap
    claude plugin install keygap@keygap-marketplace

Or run it with Go 1.22 or newer. It has no dependencies outside this repository:

    helm template checkout ./chart -n shop -f values-prod.yaml > rendered.yaml
    go run github.com/GillMacedo/keygap/plugin/scripts@v0.1.0 -n shop rendered.yaml

## Example

`examples/shop/broken.yaml` is a made-up checkout service, written the way `kubectl kustomize` would render it, with six common mistakes. `--fail-on never` keeps the exit code at 0 for this demo; without it, the run exits 1:

    $ go run ./plugin/scripts --fail-on never examples/shop/broken.yaml
    keygap 0.1.0: 1 file, 6 objects, 2 pod templates, 2 ConfigMaps and 2 Secrets (namespace "default" where none is set)
    checked 8 references to ConfigMaps and Secrets, 8 keys in them and 1 subPath mount

    ERROR missing-key  examples/shop/broken.yaml:73  Deployment shop/checkout, container api, env DB_PASSWORD
      secretKeyRef checkout-db key "pasword"
      Secret shop/checkout-db (examples/shop/broken.yaml:25) has no key "pasword" (it has "host", "password", "user"), so kubelet fails with 'couldn't find key pasword in Secret shop/checkout-db' and the container stays in CreateContainerConfigError
      fix: use key "password", or add "pasword" to the Secret

    ERROR binary-data-key  examples/shop/broken.yaml:78  Deployment shop/checkout, container api, env GEOIP_DB
      configMapKeyRef checkout-config-7g2m9h8c5f key "GEOIP_DB"
      key "GEOIP_DB" of ConfigMap shop/checkout-config-7g2m9h8c5f (examples/shop/broken.yaml:3) is in binaryData, and configMapKeyRef reads only data, so kubelet fails with 'couldn't find key GEOIP_DB in ConfigMap shop/checkout-config-7g2m9h8c5f' and the container stays in CreateContainerConfigError
      fix: move the key to data, or mount the ConfigMap as a volume to read binary values

    ERROR wrong-namespace  examples/shop/broken.yaml:81  Deployment shop/checkout, container api, envFrom
      configMapRef checkout-flags
      ConfigMap checkout-flags is in namespace payments, but the pod runs in shop, and pods can only read objects in their own namespace, so kubelet fails with 'configmap "checkout-flags" not found' and the container stays in CreateContainerConfigError
      fix: create the ConfigMap in namespace shop too, or move the workload

    ERROR subpath-not-in-volume  examples/shop/broken.yaml:85  Deployment shop/checkout, container api, mount /etc/checkout/config.yaml
      volume config subPath "config.yaml"
      volume config (ConfigMap shop/checkout-config-7g2m9h8c5f) will have no file "config.yaml" (it will have "GEOIP_DB", "LOG_LEVEL", "PAYMENT_TIMEOUT", "config.yml"), so kubelet creates an empty directory with that name and mounts it at /etc/checkout/config.yaml: the container finds a directory where it expects a file
      fix: use subPath "config.yml", or add "config.yaml" to the ConfigMap shop/checkout-config-7g2m9h8c5f

    ERROR missing-object  examples/shop/broken.yaml:124  CronJob shop/checkout-cleanup, container cleanup, env PAYMENT_TIMEOUT
      configMapKeyRef checkout-config key "PAYMENT_TIMEOUT"
      there is no ConfigMap shop/checkout-config in the input, but there is checkout-config-7g2m9h8c5f, so kubelet fails with 'configmap "checkout-config" not found' and the container stays in CreateContainerConfigError
      fix: use name "checkout-config-7g2m9h8c5f", or add the ConfigMap

    WARN may-be-missing  examples/shop/broken.yaml:94  Deployment shop/checkout, volume tls
      secret checkout-tls item key "ca.crt"
      Secret shop/checkout-tls (made by the Certificate at examples/shop/broken.yaml:36) may not have key "ca.crt": cert-manager writes ca.crt only when it knows the issuing CA, and with ACME issuers such as Let's Encrypt it usually doesn't. When it's missing, kubelet fails the mount with 'references non-existent secret key: ca.crt' and the pod stays in ContainerCreating
      fix: check the Secret in the cluster, or mark the reference optional

    5 errors, 1 warning

`examples/shop/fixed.yaml` is the corrected version. It also reads a Secret that an ExternalSecret creates and mounts a `binaryData` key by `subPath`, which volumes can do. It stays quiet:

    $ go run ./plugin/scripts examples/shop/fixed.yaml
    keygap 0.1.0: 1 file, 7 objects, 2 pod templates, 2 ConfigMaps and 3 Secrets (namespace "default" where none is set)
    checked 8 references to ConfigMaps and Secrets, 7 keys in them and 2 subPath mounts

    No problems in 8 checked references and 2 subPath mounts.

### A real chart

`tests/testdata/real/airflow.yaml` is `helm template` output of the Apache Airflow chart 1.22.0 with default values (Secret values redacted). Its scheduler always mounts `pod_template_file.yaml` from the `airflow-config` ConfigMap with `subPath`, but the chart adds that key to the ConfigMap only for the Kubernetes executors. With the default Celery executor nothing reads the file, so this does no harm here, but the scheduler does get an empty directory at that path:

    $ go run ./plugin/scripts --fail-on never tests/testdata/real/airflow.yaml
    keygap 0.1.0: 1 file, 39 objects, 10 pod templates, 2 ConfigMaps and 7 Secrets (namespace "default" where none is set)
    checked 72 references to ConfigMaps and Secrets, 64 keys in them and 25 subPath mounts

    ERROR subpath-not-in-volume  tests/testdata/real/airflow.yaml:1442  Deployment default/airflow-scheduler, container scheduler, mount /opt/airflow/pod_templates/pod_template_file.yaml
      volume config subPath "pod_template_file.yaml"
      volume config (ConfigMap default/airflow-config) will have no file "pod_template_file.yaml" (it will have "airflow.cfg", "airflow_local_settings.py"), so kubelet creates an empty directory with that name and mounts it at /opt/airflow/pod_templates/pod_template_file.yaml: the container finds a directory where it expects a file
      fix: set subPath to one of the volume's files, or add "pod_template_file.yaml" to the ConfigMap default/airflow-config

    1 error, 0 warnings

Add `--format json` for machine-readable output.

## What it reads

- **Rendered manifests:** multi-document YAML (`helm template`, `kubectl kustomize`, `kustomize build`, plain files), JSON including `kubectl get -o json` Lists, directories of `.yaml`, `.yml` and `.json` files, and `-` for stdin. Pass every file that defines the objects your workloads read, in one run.
- **`-n`, `--namespace`:** the namespace for objects that don't set `metadata.namespace`, as `kubectl apply -n` or `helm template -n` would use. Default `default`.
- **`--exists KIND/NAME` or `KIND/NAMESPACE/NAME` (repeatable):** a ConfigMap or Secret created some other way, by hand, by an operator or by a Job. References to it are accepted, and its keys aren't checked.
- **Makers of Secrets:** a SealedSecret (`bitnami.com`, keys from `spec.encryptedData` and `spec.template.data`), an ExternalSecret (`external-secrets.io`, name from `spec.target.name`, keys from `spec.data` or a replacement template’s nonempty `data` map), and a cert-manager Certificate (`spec.secretName`, keys `tls.crt` and `tls.key`, `ca.crt` only maybe). A `kubernetes.io/service-account-token` Secret gets `token`, `ca.crt` and `namespace`. ExternalSecret keys are unchecked when the controller merges existing keys, a template has other key sources, or `dataFrom` supplies keys without a replacement template.

It follows what kubelet does (`makeEnvironmentVariables` and `makeMounts` in `pkg/kubelet/kubelet_pods.go`, and the configMap, secret and projected volume plugins): an `optional: true` reference to a missing object or key is skipped and listed in a note, env reads only a ConfigMap's `data` while volumes also read `binaryData`, a Secret's `stringData` keys count as `data`, and a pod only reads objects in its own namespace.

## What it reports

| Code | Severity | Meaning |
|---|---|---|
| `missing-key` | ERROR | The key isn't in the ConfigMap or Secret. From env: CreateContainerConfigError. From a volume's `items`: the mount fails and the pod stays in ContainerCreating. The fix names the nearest key |
| `binary-data-key` | ERROR | `configMapKeyRef` names a key that is in `binaryData`. Env reads only `data` |
| `wrong-namespace` | ERROR | The object exists, but only in another namespace |
| `wrong-kind` | ERROR | A ConfigMap reference to a Secret's name, or the other way round |
| `missing-object` | ERROR | No such object, but one with a near name exists, such as kustomize's hash-suffixed name |
| `subpath-not-in-volume` | ERROR | The `subPath` isn't a file or directory the volume will have, so kubelet creates an empty directory and mounts that |
| `not-in-input` | WARN | The object isn't in the input. Add the file that defines it, or pass `--exists` |
| `may-be-missing` | WARN | A key only some setups write, such as `ca.crt` from cert-manager with an ACME issuer |
| `duplicate-object` | WARN | The same object is defined twice; keygap checks the last one, which `kubectl apply` leaves |

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Nothing at or above `--fail-on`, which is `error` by default. Use `--fail-on warn` to fail on warnings too, or `never`. |
| 1 | Findings at or above `--fail-on`. |
| 2 | The input can't be trusted, nothing could be checked, or the flags are wrong. Stdout is empty. |

## When it refuses

keygap exits 2 and prints only the reason when it can't trust what it read, whatever `--fail-on` says. For example, `helm template` writes its error to stderr and nothing to stdout, so a script that saved both gets this file:

    printf 'Error: execution error at (shop/templates/deployment.yaml:31:20): values.db.secretName is required\n' > failed.yaml
    go run ./plugin/scripts failed.yaml

which prints this on stderr. The program exits 2 (under `go run`, Go adds a line `exit status 2` and itself exits 1):

    keygap: can't trust the input, nothing was reported: failed.yaml: yaml: mapping values are not allowed in this context; the file starts with "Error: execution error at (shop/templates/deployment.yaml:31:20): valu ...", which looks like command output or an error message, not manifests

It does the same for an empty file (what a failed `helm template > file` leaves), a file with only comments, text that isn't YAML or JSON (HTML error pages, `kubectl`, `kustomize`, `go build`, `go vet`, `go test` and panic output), JSON that isn't Kubernetes objects or is cut off, a file without a final line break, an unrendered Helm template (`{{ }}` in YAML or in a name or key), a kustomization file or a directory holding one, a Helm chart directory, a document without `apiVersion`, `kind` or `metadata.name`, a built-in workload without a pod template or containers, a volume mount of a volume the pod doesn't declare, a reference without a name or key, `optional` that isn't a boolean, and a key that isn't a string. A single bad file among good ones fails the whole run. It also refuses when nothing was checked: no pod templates, or pod templates that read no ConfigMap or Secret.

YAML has no end marker, so a file cut exactly at a line break can still be valid, shorter YAML. keygap refuses such a file when it ends in a reference field with no value (`valueFrom:`, `items:` and the like), or when the cut leaves a mount of an undeclared volume. Otherwise the header line says how many objects, pod templates and references were read, so check those numbers against what you expect.

## Limits

- **Rendered input only.** Render Helm charts and kustomizations first. keygap checks the output you pass, so render with the values and namespace you deploy with.
- **The input is the whole world.** An object created by an operator, a Job, a Helm hook or by hand isn't in the files; keygap warns with `not-in-input` until you pass `--exists`. It can't know the keys of such objects.
- **References only.** It doesn't check images, probes, resources, RBAC, `imagePullSecrets` or what the values mean. `subPathExpr` mounts are listed as not checked.
- **Custom resources.** Pod templates are found at `spec.template.spec` and `spec.jobTemplate.spec.template.spec`. Controllers that build pods from other fields aren't covered, and keygap assumes the pods run in the custom resource's namespace.
- **Not a schema validator.** keygap doesn't report a misspelled field such as `envfrom`; it reads only the fields it knows. Use kubeconform or `kubectl apply --dry-run=server` for schema checks.
- **Env var names.** It doesn't check whether `envFrom` keys are valid environment variable names; the rules changed across Kubernetes versions.

## FAQ

**What does "couldn't find key X in Secret ns/name" mean?** A container's `env` has a `secretKeyRef` (or `configMapKeyRef`) whose `key` isn't in that Secret. kubelet can't build the environment, so the container stays in CreateContainerConfigError until the key exists. Fix the key name or add the key, or set `optional: true` if the app can run without it.

**Why is my mounted config file a directory?** The volume mount uses `subPath` with a name the ConfigMap or Secret doesn't have (often `config.yaml` against a key `config.yml`, or a path changed by `items`). kubelet creates the missing `subPath` as an empty directory before mounting it. Use the exact key, or the `path` from `items`.

**Why does "configmap X not found" happen when the ConfigMap exists?** Usually it's in a different namespace than the pod, or it's a Secret, or kustomize renamed it with a hash suffix. keygap reports each of these by name.

**Can a pod read a ConfigMap from another namespace?** No. env, envFrom and volume references always resolve in the pod's own namespace.

**Does `configMapKeyRef` work with `binaryData`?** No. Env reads only `data`. Mount the ConfigMap as a volume to get `binaryData` keys as files.

**Does it need a cluster?** No. It reads files. That also means it can't see objects that only exist in the cluster; pass those with `--exists`.

**Is it an MCP server?** No. It's a skill with one Go program, so `go run` or `go build` is all it needs.

## Tested on

- **The rules, as unit tests:** each finding, the optional and `binaryData` rules, namespaces from `-n`, kustomize hash names, items with nested paths, projected volumes, init containers, CronJobs, Pods, an Argo Rollout, SealedSecret, ExternalSecret, Certificate and service account token Secrets, a `kubectl get -o json` List, YAML anchors and merge keys, and `--exists`.
- **Real charts:** `helm template` output (Helm v3.19.0, default values) of Apache Airflow 1.22.0, Harbor 1.20.0 and Grafana 10.5.15 is in `tests/testdata/real`. Harbor (26 references, 9 `subPath` mounts) and Grafana stay quiet under `--fail-on warn`; Airflow gives the one finding shown above, which I confirmed by reading the chart's templates.
- **More real manifests, by hand:** the Argo CD v3.2.0 `install.yaml` (186 references, 173 of them optional and skipped), the kube-prometheus `manifests/` directory, the nacos-k8s `deploy/nacos` files, and `helm template` output of gitea, kube-prometheus-stack, ingress-nginx, vault and mattermost-team-edition gave no errors. The only warnings were `not-in-input` for Secrets those projects create at install time (Argo CD's `argocd-redis` from a Job, the admission webhook certificates of ingress-nginx and kube-prometheus-stack from Helm hook Jobs), and `duplicate-object` when the nacos alternatives were passed together. These runs need network and aren't part of `make test`.
- **Input it can't trust:** tests pass 27 kinds of bad file, alone and next to each example, under every `--fail-on` value and both formats, and check for exit 2 with nothing on stdout. Others run real failing `go build`, `go vet` and `go test` and feed keygap their output. A cut test cuts both examples at every byte and a real chart at every seventh byte: every mid-line cut exits 2. Of the cuts at a line break, 2 of 128 for `broken.yaml`, 20 of 145 for `fixed.yaml` and 8 of 67 for the Grafana chart still read as clean, shorter manifests, with lower counts in the header.
- **The installed plugin:** a test copies `plugin/` out of the repository and builds it with the skill's own command.
- **Go versions:** the tests pass on Go 1.22 and Go 1.27 on Linux arm64.

Not tested: a real cluster. The rules come from reading kubelet's source (`pkg/kubelet/kubelet_pods.go`, `pkg/volume/configmap`, `pkg/volume/secret`, `pkg/volume/projected` on the Kubernetes master branch in December 2026), not from running pods, because this was built without a container runtime. Also not tested: macOS and Windows, Helm 4, and a fresh Claude Code session using the skill. The `go run ...@v0.1.0` line works only once the repository is published.

## Contributing

Contributions are welcome, from people and from people working with AI agents. See [CONTRIBUTING.md](CONTRIBUTING.md). Good first issues are [listed here](https://github.com/GillMacedo/keygap/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).

### How pull requests work

1. **Open a PR.** Fork the repo, work on a branch, and keep it to one change. Write a title that says what changes for users, because it becomes the changelog line: `feat:` goes under Added and `fix:` under Fixed.
2. **Automatic check.** Code changes need tests, and `make test` must pass. Changes over 30 lines need a linked open issue (`Closes #<number>`), and a PR can have at most 800 changed lines. If something is missing, a comment tells you what to fix.
3. **Review.** Claude reviews each PR automatically. Code PRs also get a security review and are tested in a sandbox. The review then merges the PR or asks for changes, and a small problem may become a follow-up issue instead. A PR with no new commit 14 days after a change request is closed, and you can reopen it. PRs that change CI, agent settings, npm or Python dependencies, vendored code or build files can't be merged this way, and a comment says so. The same goes for anything the security review doesn't clear.
4. **Release.** A merge that changes what users install becomes a new version within about two hours, with a GitHub Release and, if the project has one, its npm package. Docs and CI changes wait for the next release.

## AI disclosure

This project was largely generated with Claude Code and reviewed by its maintainer.

## About me

I'm Giulliano Macedo, and I build developer tools at GoTech Solutions. Follow along or get in touch:

- GitHub: [GillMacedo](https://github.com/GillMacedo)
- LinkedIn: [giulliano](https://www.linkedin.com/in/giulliano/)
- X: [@giumacedo](https://x.com/giumacedo)

If `keygap` saved you some prompts, a star helps others find it.

---

Built by [Giulliano Macedo](https://github.com/GillMacedo), GoTech Solutions · [LinkedIn](https://www.linkedin.com/in/giulliano/) · [X](https://x.com/giumacedo)
