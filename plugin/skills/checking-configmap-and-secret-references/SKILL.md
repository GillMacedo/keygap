---
name: checking-configmap-and-secret-references
description: Checks the ConfigMap and Secret references in rendered Kubernetes manifests (helm template, kubectl kustomize, plain YAML or kubectl get -o json output) against the objects in the same files, the way kubelet resolves them. Finds what stops a pod from starting or hands it the wrong files - a secretKeyRef or configMapKeyRef key that doesn't exist, a volume items key that doesn't exist, a ConfigMap or Secret in another namespace or of the other kind, a kustomize-generated name used without its hash suffix, a binaryData key read as an env var, and a subPath naming a file the volume won't have, which kubelet turns into an empty directory. Use when a pod is stuck in CreateContainerConfigError or ContainerCreating with "couldn't find key", "non-existent config key" or "not found", when a mounted config file shows up as a directory, and when reviewing a change to Helm values, kustomize overlays or manifests that touch env, envFrom, volumes, ConfigMaps or Secrets.
---

# Checking ConfigMap and Secret references

keygap reads rendered manifests and checks each env, envFrom, volume and subPath reference to a ConfigMap or Secret against the objects in the same files. It follows kubelet's rules: `optional: true` references are skipped, env reads only a ConfigMap's `data`, volumes also read `binaryData`, and pods only see objects in their own namespace. It reads files only: no cluster, no network. It needs Go 1.22 or newer.

## Get the inputs

1. **Rendered manifests, never templates.** For Helm: `helm template RELEASE CHART -f values.yaml -n NAMESPACE > rendered.yaml`. For kustomize: `kubectl kustomize overlays/prod > rendered.yaml`. Check that the command exited 0: a failed render leaves an empty or partial file. Plain manifest directories can be passed as they are.
2. **Everything that defines the ConfigMaps and Secrets** the workloads use, in the same run: pass several files or a directory. keygap also understands SealedSecret, ExternalSecret (keys from `spec.data`) and cert-manager Certificate objects as makers of Secrets.
3. **The namespace** for objects without `metadata.namespace`: `-n NAMESPACE`, the same as `kubectl apply -n` or `helm template -n`. Default is `default`.
4. **Objects made another way** (created by hand, by an operator, by a Job): `--exists secret/NAMESPACE/NAME` or `--exists configmap/NAME`. Their keys aren't checked. Ask the user before assuming an object exists in the cluster.

## Run it

Build it once, then run it:

    go build -o "${TMPDIR:-/tmp}/keygap" $(ls "${CLAUDE_PLUGIN_ROOT}"/scripts/*.go | grep -v _test.go)
    "${TMPDIR:-/tmp}/keygap" -n NAMESPACE rendered.yaml

Add `--format json` for machine-readable output, `--fail-on warn` to fail on warnings too, and `-` to read stdin.

## Read the exit code first

- **0:** nothing at or above `--fail-on` (default `error`). Read the header and notes: the counts say how many references were checked, and the notes list optional references kubelet will skip and keys that weren't checked.
- **1:** findings at or above `--fail-on`.
- **2:** nothing was reported. The message says why: an empty file, failed command output, an unrendered Helm template or kustomization, YAML or JSON that doesn't parse, a file cut off mid-line, an invalid manifest, or nothing to check (no pod templates, or none that read a ConfigMap or Secret). Fix the input and run again. Never describe exit 2 as a clean result.

## Check each finding

- **ERROR `missing-key`:** the key isn't in the ConfigMap or Secret. env and envFrom fail with CreateContainerConfigError; a volume item fails the mount and the pod stays in ContainerCreating. The fix names the nearest key when there is a likely typo.
- **ERROR `binary-data-key`:** `configMapKeyRef` names a key that is in `binaryData`. Env reads only `data`.
- **ERROR `wrong-namespace`:** the object exists, but only in another namespace. Check `-n` first: a wrong default namespace causes this too.
- **ERROR `wrong-kind`:** a ConfigMap reference to a Secret's name, or the other way round.
- **ERROR `missing-object`:** no such object, but one with a near name exists, often kustomize's hash-suffixed name used in a field kustomize doesn't rewrite.
- **ERROR `subpath-not-in-volume`:** the subPath isn't a file the volume will have. kubelet creates an empty directory there and mounts it, so the app finds a directory where it expects a file. Common when a key is renamed (`config.yml` and `config.yaml`) or when `items` remaps paths.
- **WARN `not-in-input`:** the object isn't in the files. Ask whether something else creates it; if so, rerun with `--exists`.
- **WARN `may-be-missing`:** a key only some setups write, such as `ca.crt` in a cert-manager Secret from an ACME issuer.
- **WARN `duplicate-object`:** the same object is defined twice; keygap checks the last definition, the one `kubectl apply` leaves.

## Report

1. Errors first: file and line, the workload and container, the reference, what kubelet will do, and the fix.
2. Then warnings, saying what you'd need to know to clear each.
3. Say what wasn't checked: references to objects passed with `--exists`, ExternalSecret keys marked unknown in the report (such as keys merged from another source), `subPathExpr` mounts, and optional references kubelet will skip.

## Don't

Don't say the pods will start because keygap found nothing: it checks references only, not images, probes, resources, RBAC or values. Don't run it on Helm templates or kustomization directories; render them first. Don't pass `--exists` for an object without the user's confirmation that it exists in that namespace.
