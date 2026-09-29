#!/usr/bin/env bash
# Pre-share / pre-commit scan for anything that must not leave this repo.
#
# What it looks for, and why each pattern is shaped the way it is:
#
#   arn:aws:<svc>:<region>:<12 digits>   Account-bearing ARNs. The account field
#                                        is required on purpose — a bare
#                                        "arn:aws:elasticloadbalancing" prefix
#                                        check in code is a public API format
#                                        string, not account-identifying.
#   (^|[^0-9])[0-9]{12}([^0-9]|$)        Bare AWS account IDs. The non-digit
#                                        boundaries keep Go pseudo-version
#                                        timestamps (20250916161632) out.
#   @redhat.com                          Personal addresses / attribution.
#   SPLAT-                               Non-public tracker keys. Refer to "a
#                                        2021-2022 shutdown-propagation study".
#   Hyperplane                           A provider's internal data-plane name.
#                                        Describe the behaviour instead: "the LB
#                                        data plane" / "health propagation layer".
#
# OCPBUGS-86789 is deliberately NOT matched: it is public, and it is why this
# repo exists.
#
# Measured numbers, timings, request counts and public API attribute names stay.
# Those are our own observations against documented APIs.
#
# Exit status: 0 when clean, 1 when something matched.
set -uo pipefail

cd "$(dirname "$0")/.." || exit 2

PATTERN='arn:aws:[a-z0-9-]+:[a-z0-9-]*:[0-9]{12}'
PATTERN+='|(^|[^0-9])[0-9]{12}([^0-9]|$)'
PATTERN+='|@redhat\.com'
PATTERN+='|SPLAT-'
PATTERN+='|Hyperplane'

# go.sum is hashes; bin/ is build output; this script names the patterns it hunts.
hits=$(grep -rEn "$PATTERN" "${1:-.}" \
	--exclude-dir=.git \
	--exclude-dir=bin \
	--exclude-dir=results \
	--exclude=go.sum \
	--exclude=sanitize-scan.sh 2>/dev/null)

if [[ -n "$hits" ]]; then
	echo "sanitize-scan: found content that must not be shared:"
	echo "$hits"
	exit 1
fi

echo "sanitize-scan: clean"
