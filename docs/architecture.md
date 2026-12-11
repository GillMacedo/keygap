# Architecture

keygap is one Go program in `plugin/scripts`, built from the `.go` files alone so the installed plugin needs no module.

## Flow
1. **Read** (`load.go`). `listFiles` expands directories into `.yaml`, `.yml` and `.json` files and refuses Helm chart and kustomization directories. `readFile` refuses empty, non-UTF-8 and NUL-holding files, files without a final newline, kustomization and chart files, and files that end in a reference field with no value. It parses YAML with the copied go-yaml v2 parser (`yamlnode.go` keeps line numbers and resolves anchors and merge keys) or JSON with `encoding/json`, and `toObjects` requires each document to be an object with `apiVersion`, `kind` and `metadata.name`, expanding `*List` kinds.
2. **Index** (`index.go`). `buildIndex` records each ConfigMap (`data` and `binaryData` keys) and Secret (`data` and `stringData` keys) by kind, namespace and name, plus the Secrets that SealedSecrets, ExternalSecrets and cert-manager Certificates create, plus `--exists` objects with unknown keys.
3. **Check** (`check.go`). `podTemplates` finds pod specs in built-in workloads and in custom resources at `spec.template.spec` or `spec.jobTemplate.spec.template.spec`. `checkPod` reads volumes and containers (init, regular and ephemeral), validates the fields it uses, and checks each reference with `lookup` (object, kind, namespace, near names) and `checkKey` (keys, `binaryData`, maybe-keys). `checkSubPath` works out which files a configMap, secret or projected volume will have and checks the `subPath`.
4. **Report** (`keygap.go`). Findings sort errors first, then by file and line. Text or JSON goes to stdout; exit 1 when a finding reaches `--fail-on`. Any `errUntrusted` exits 2 with only a message on stderr.

## Kubernetes behavior it follows
From the Kubernetes source, master branch, December 2026:
- `pkg/kubelet/kubelet_pods.go`, `makeEnvironmentVariables`: `envFrom` and `valueFrom` look up the object in the pod's namespace; a missing object or key is skipped only when `optional` is true; `configMapKeyRef` and `envFrom` read `ConfigMap.Data` only; the error texts `couldn't find key %v in ConfigMap %v/%v` and `... in Secret ...`.
- `pkg/kubelet/kubelet_pods.go`, `makeMounts`: a `subPath` that doesn't exist in the volume is created with `SafeMakeDir` before the bind mount.
- `pkg/volume/configmap/configmap.go` and `pkg/volume/secret/secret.go`, `MakePayload`: without `items` every key becomes a file (ConfigMaps include `binaryData`); with `items` a missing key fails the mount (`configmap references non-existent config key`, `references non-existent secret key`) unless `optional`.
- `pkg/volume/projected/projected.go`: each configMap and secret source follows the same rules.

For ExternalSecrets, the [controller’s template application](https://github.com/external-secrets/external-secrets/blob/main/pkg/controllers/externalsecret/externalsecret_controller_template.go) uses only the output keys in a nonempty replacement template’s `data` when there are no `templateFrom` sources and the creation policy does not preserve existing keys.

## Decisions
See `docs/decisions/`.
