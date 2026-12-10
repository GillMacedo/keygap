# Changelog

All notable changes are documented here, in [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. This project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-10

### Added
- `keygap` CLI and the `checking-configmap-and-secret-references` skill: check env `configMapKeyRef` and `secretKeyRef`, `envFrom`, configMap, secret and projected volume, and `subPath` references in rendered Kubernetes manifests against the ConfigMaps and Secrets in the input, following kubelet's rules.
- Findings: `missing-key`, `binary-data-key`, `wrong-namespace`, `wrong-kind`, `missing-object`, `subpath-not-in-volume`, `not-in-input`, `may-be-missing`, `duplicate-object`.
- Secrets made by SealedSecret, ExternalSecret and cert-manager Certificate objects, and `--exists` for objects made outside the files.
- YAML, JSON and `kubectl get -o json` List input, directories and stdin; text and JSON output; `--fail-on`.
- Exit 2 with nothing on stdout for input it can't trust or a run that checked nothing.
