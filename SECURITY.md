# Security

Report vulnerabilities through [GitHub's private vulnerability reporting](https://github.com/GillMacedo/keygap/security/advisories/new), not in a public issue.

`keygap` only reads the files you pass it. It doesn't run your code, connect to a cluster, or write files. It never prints Secret values, only key names, but key and object names appear in its output, so check them before sharing a report.

A missed or wrong finding is a normal bug. If `keygap` writes a file, opens a network connection, prints a Secret value, or reports a clean result for input it couldn't read, report it privately. `keygap` is a diagnostic aid and doesn't enforce anything.
