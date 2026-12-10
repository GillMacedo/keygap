# Roadmap

## Done in 0.1.0
- env, envFrom, volume, projected volume and subPath references, checked the way kubelet resolves them.
- SealedSecret, ExternalSecret and cert-manager Certificate as makers of Secrets.

## Next
- `imagePullSecrets` that name a Secret missing from the input, or one that isn't of type `kubernetes.io/dockerconfigjson`.
- Read keys of ExternalSecrets that use `spec.target.template.data`.
- A GitHub Actions example that renders a chart and runs keygap on pull requests.
- Optionally compare against `kubectl get configmaps,secrets -o json` output from a cluster, names and keys only, for objects made outside the repository.

## Not planned
- Connecting to a cluster or reading Secret values.
- Rendering Helm charts or kustomizations itself; use `helm template` and `kubectl kustomize`.
