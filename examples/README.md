# Examples

`shop/` holds a made-up checkout service, rendered the way `kubectl kustomize` would print it. Names, hosts and values are invented.

- `shop/broken.yaml` has six common mistakes: a misspelled Secret key, a `binaryData` key read as env, a ConfigMap in another namespace, a `subPath` that doesn't match the ConfigMap key, a kustomize-generated name used without its hash suffix, and `ca.crt` read from a cert-manager Secret.
- `shop/fixed.yaml` is the corrected version and must stay quiet.

    go run ./plugin/scripts examples/shop/broken.yaml
    go run ./plugin/scripts examples/shop/fixed.yaml

Real chart output is in `tests/testdata/real/`.
