# keygap plugin

This plugin adds the `checking-configmap-and-secret-references` skill to Claude Code. The skill runs `scripts/keygap.go`, which reads rendered Kubernetes manifests (`helm template`, `kubectl kustomize`, plain YAML or `kubectl get -o json` output) and checks every env, envFrom, volume and subPath reference to a ConfigMap or Secret against the objects in the same files, the way kubelet resolves them. It needs Go 1.22 or newer. It reads files only.

See the repository README for examples, exit codes and limits: https://github.com/GillMacedo/keygap

## Install

    claude plugin marketplace add GillMacedo/keygap
    claude plugin install keygap@keygap-marketplace
