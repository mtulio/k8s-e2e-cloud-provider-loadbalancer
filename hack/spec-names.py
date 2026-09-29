#!/usr/bin/env python3
"""Print the suite's spec names, one per line, sorted.

Reads a Ginkgo JSON report (`--ginkgo.json-report=FILE`) and emits the full
spec name as the run commands, the docs and the aggregator see it: the
container hierarchy joined with the leaf text.

Diff two of these across a refactor — a change that only moves code must not
change this list.
"""
import json
import sys


def main(path):
    try:
        with open(path) as f:
            report = json.load(f)
    except (OSError, json.JSONDecodeError) as err:
        sys.exit(
            "spec-names: cannot read Ginkgo report %s: %s\n"
            "The suite probably failed before writing it — run `make dry-run` "
            "to see why." % (path, err)
        )

    names = sorted(
        " ".join(spec["ContainerHierarchyTexts"] + [spec["LeafNodeText"]])
        for suite in report
        for spec in suite["SpecReports"]
        if spec.get("LeafNodeText")
    )
    if not names:
        sys.exit("spec-names: the report contains no specs")

    print("\n".join(names))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit("usage: spec-names.py <ginkgo-json-report>")
    main(sys.argv[1])
