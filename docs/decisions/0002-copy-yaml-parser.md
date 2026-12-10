# 0002: Copy the YAML parser and keep line numbers

**Decision:** copy go.yaml.in/yaml/v2 v2.4.2 into `plugin/scripts` (Apache-2.0 and MIT, notices kept) and walk its node tree directly in `yamlnode.go`.

**Why:** the plugin is built from its `.go` files without a module, so it can't import the package. Walking nodes instead of decoding into maps gives each value its line, so findings point at the reference. The v2 parser resolves booleans the way sigs.k8s.io/yaml, which kubectl uses, does.

**Alternatives:** decoding into `map[interface{}]interface{}` (no line numbers), or writing a YAML subset parser (too easy to get wrong on real Helm output).
