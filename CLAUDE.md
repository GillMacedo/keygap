# keygap

Claude Code skill and Go CLI that checks ConfigMap and Secret references (env `configMapKeyRef` and `secretKeyRef`, `envFrom`, configMap, secret and projected volumes, and `subPath` mounts) in rendered Kubernetes manifests against the objects in the same files, following kubelet's rules, and reports references that would stop a pod from starting or mount an empty directory.

## Architecture
`plugin/scripts/keygap.go` holds the CLI, flags, exit codes and the text report. `plugin/scripts/load.go` lists and reads input files and refuses anything that isn't complete, rendered manifests (`readFile`, `toObjects`, `checkDocEnds`). `plugin/scripts/yamlnode.go` turns the copied YAML parser's nodes, and JSON, into `val` trees with line numbers. `plugin/scripts/index.go` collects the ConfigMaps and Secrets the input defines or creates (`buildIndex`). `plugin/scripts/check.go` finds pod templates and checks each reference (`checkPod`, `lookup`, `checkKey`, `checkSubPath`). `plugin/scripts/yaml_*.go` is go.yaml.in/yaml/v2 copied in, so the plugin builds with no go.mod. `plugin/skills/checking-configmap-and-secret-references/SKILL.md` tells Claude how to use it. See `docs/architecture.md`.

## Commands
- `make test`: gofmt, vet and tests, including `tests/`, which run the built binary on the examples, on real chart output and on bad input
- `make lint`: plugin manifest validation (needs Claude Code)
- `make demo`: run on the examples

## Conventions
- Standard library only, plus the copied YAML parser. Read files only: never connect to a cluster, never write files, never print Secret values.
- Any input it can't fully read or trust exits 2 with nothing on stdout, whatever `--fail-on` says. So does a run that checked nothing. Add a case to `badInputs` in `tests/inputs_test.go` for each new kind of input.
- Every rule follows kubelet or API server code. Link the source in the pull request and in `docs/architecture.md`.
- Tests must not assume the machine they run on: build for the host, and read `runtime` for anything platform-specific.

## Do and don't
- Do run `make test` on Go 1.22 and on the current Go release before calling a change done.
- Don't add `go.mod` requirements: the installed plugin has no module.
- Don't print "No problems" for a run that checked nothing.
- Don't add test data with real Secret values; redact them as `tests/testdata/real/README.md` describes.

## Definition of done
`make test` and `make lint` pass, README output matches a real run, and `ROADMAP.md` and docs are updated when relevant.
