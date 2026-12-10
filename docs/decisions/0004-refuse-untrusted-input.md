# 0004: Refuse input it can't trust

**Decision:** keygap exits 2 with nothing on stdout when an input file is empty, isn't YAML or JSON, isn't Kubernetes objects, is an unrendered template or kustomization, looks cut off, is an invalid manifest in a field keygap reads, or when the run checked nothing. One bad file fails the whole run, whatever `--fail-on` says.

**Why:** a failed `helm template > rendered.yaml` leaves an empty file, and a CI step that pipes failed output into a checker must not pass. "No problems" has to mean the references were read and resolve.

**Limit:** YAML has no end marker, so a file cut exactly at a line break can still be valid and shorter. keygap catches the cases it can (a trailing reference field with no value, a mount of an undeclared volume) and prints counts in the header for the rest.
