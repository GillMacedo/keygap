package tests

import (
	"strings"
	"testing"
)

// TestCutFiles cuts each example and a real chart at every byte (every
// seventh for the chart). A cut in the middle of a line must always exit 2.
// A cut exactly at a line break can leave a valid, shorter manifest that
// YAML has no way to tell apart; then keygap must never report more checked
// references than the whole file has, so the header shows what was lost.
func TestCutFiles(t *testing.T) {
	for _, tc := range []struct {
		file string
		step int
	}{{brokenFile, 1}, {fixedFile, 1}, {"tests/testdata/real/grafana.yaml", 7}} {
		data := readFile(t, tc.file)
		full, r := runJSON(t, "--fail-on", "never", tc.file)
		if r.code != 0 {
			t.Fatalf("%s: exit %d", tc.file, r.code)
		}
		midLine, lineCuts, lineClean := 0, 0, 0
		for n := 1; n < len(data); n += tc.step {
			cut := data[:n]
			p := writeFile(t, "cut.yaml", cut)
			rep, r := runJSON(t, "--fail-on", "never", p)
			if !strings.HasSuffix(cut, "\n") {
				midLine++
				if r.code != 2 || r.stdout != "" {
					t.Fatalf("%s cut at byte %d (mid-line): exit %d\n%s", tc.file, n, r.code, r.stdout)
				}
				continue
			}
			lineCuts++
			if r.code == 2 {
				continue
			}
			if rep.Stats.References+rep.Stats.SubPathMounts > full.Stats.References+full.Stats.SubPathMounts {
				t.Errorf("%s cut at byte %d: checked more than the whole file", tc.file, n)
			}
			if len(rep.Findings) == 0 && full.Stats.References == rep.Stats.References && full.Stats.SubPathMounts == rep.Stats.SubPathMounts && full.Stats.Objects == rep.Stats.Objects && len(full.Findings) > 0 {
				t.Errorf("%s cut at byte %d: clean with the same counts as the whole file, which has findings", tc.file, n)
			}
			if len(rep.Findings) == 0 {
				lineClean++
			}
		}
		t.Logf("%s: %d mid-line cuts (all exit 2), %d cuts at a line break, %d of them clean", tc.file, midLine, lineCuts, lineClean)
	}
}
