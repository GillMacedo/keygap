# Real chart output

These files are `helm template` output (Helm v3.19.0, default values, release names `airflow`, `harbor` and `grafana`) of three public charts. `tests/real_test.go` runs keygap on them.

| File | Chart | Version | License |
|---|---|---|---|
| `airflow.yaml` | `airflow` from https://airflow.apache.org | 1.22.0 | Apache-2.0, The Apache Software Foundation |
| `harbor.yaml` | `harbor` from https://helm.goharbor.io | 1.20.0 | Apache-2.0, the Harbor authors |
| `grafana.yaml` | `grafana` from https://grafana.github.io/helm-charts | 10.5.15 | Apache-2.0, Grafana Labs |

Every value under `data` and `stringData` in Secrets was replaced with `UkVEQUNURUQ=` ("REDACTED") or `REDACTED`, because the charts generate random passwords and keys at render time. Keys and everything else are unchanged. The Apache License 2.0 text is at https://www.apache.org/licenses/LICENSE-2.0.

Rendered with:

    helm template airflow airflow --repo https://airflow.apache.org --version 1.22.0
    helm template harbor harbor --repo https://helm.goharbor.io --version 1.20.0
    helm template grafana grafana --repo https://grafana.github.io/helm-charts --version 10.5.15
