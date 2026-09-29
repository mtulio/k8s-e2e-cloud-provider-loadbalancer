---
name: lb-sanitize
description: Scan a diff, log bundle, report or doc for account-identifying, infra-identifying or personal data before it leaves the machine. Use before committing, sharing logs, opening a PR, or publishing a plan.
---

# Sanitize before sharing

This repository is public-facing. Its evidence comes from real clusters in real
cloud accounts, and raw run output is full of identifiers.

## 1. Run the mechanical gate

```bash
./hack/sanitize-scan.sh              # whole repo
./hack/sanitize-scan.sh path/to/dir  # one directory
```

Exit 0 and `sanitize-scan: clean` is the floor, not the ceiling. The patterns
and the reasoning for each are documented in the script.

For a change about to be committed, review the diff itself:

```bash
git diff --staged | ./hack/sanitize-scan.sh /dev/stdin || git diff --staged | less
```

## 2. Read for what a regex cannot catch

| Remove or replace | Why |
|---|---|
| Account IDs; ARNs carrying an account field | Account-identifying |
| Instance, VPC, subnet, security-group IDs; LB DNS names | Infra-identifying |
| Concrete cluster names | Infra-identifying |
| Individual email addresses, author/reviewer names, employer attribution | Personal data |
| Internal tracker keys, links to internal systems | Non-public |
| A provider's named internal data-plane architecture | Describe the observed behaviour instead |

Replace rather than delete, so the technical meaning survives: a cluster name
becomes "the test cluster"; an internal architecture name becomes "the LB data
plane" or "the health propagation layer"; an internal tracker key becomes a
description of the study it refers to.

## 3. What stays

Measured numbers, timings, request counts, verdict output and public API
attribute names. These are our own observations against documented APIs and
they are the point of the repository — **do not over-redact them.** A report
stripped of its measurements is worthless.

`OCPBUGS-86789` is public and stays.

## 4. Never

- Commit `results/`. It is gitignored; leave it that way.
- Attach raw, unscanned run logs to anything external.
