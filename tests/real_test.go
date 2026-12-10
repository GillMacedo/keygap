package tests

import (
	"strings"
	"testing"
)

// TestRealCharts runs keygap on helm template output of three public charts
// (see testdata/real/README.md).
func TestRealCharts(t *testing.T) {
	// Airflow's chart mounts pod_template_file.yaml from its ConfigMap with
	// subPath in every scheduler, but writes that key only for the
	// Kubernetes executors. With the default CeleryExecutor the scheduler
	// gets an empty directory at that path.
	rep, r := runJSON(t, "tests/testdata/real/airflow.yaml")
	if r.code != 1 || len(rep.Findings) != 1 {
		t.Fatalf("airflow: exit %d, %v\n%s", r.code, codesOf(rep), r.stderr)
	}
	f := rep.Findings[0]
	if f.Code != "subpath-not-in-volume" || !strings.Contains(f.Ref, `"pod_template_file.yaml"`) || !strings.Contains(f.Where, "airflow-scheduler") {
		t.Errorf("airflow: %+v", f)
	}
	if rep.Stats.References != 72 || rep.Stats.SubPathMounts != 25 {
		t.Errorf("airflow stats %+v", rep.Stats)
	}

	// Healthy charts stay quiet.
	for file, refs := range map[string]int{"tests/testdata/real/harbor.yaml": 26, "tests/testdata/real/grafana.yaml": 4} {
		rep, r := runJSON(t, "--fail-on", "warn", file)
		if r.code != 0 || len(rep.Findings) != 0 || rep.Stats.References != refs {
			t.Errorf("%s: exit %d, %v, %+v\n%s", file, r.code, codesOf(rep), rep.Stats, r.stderr)
		}
	}
}
