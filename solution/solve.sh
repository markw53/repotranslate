#!/usr/bin/env bash
# Oracle solution: install the golden Go translation into /target.
# (The verifier's build_cmd compiles it; this only stages the source tree.)
set -euo pipefail

GOLDEN_DIR="/solution/golden_repo"
if [ ! -d "$GOLDEN_DIR" ]; then
    echo "golden directory $GOLDEN_DIR is missing" >&2
    exit 1
fi

# Wipe any prior agent attempt but keep the /target git repo.
find /target -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
cp -a "$GOLDEN_DIR/." /target/
