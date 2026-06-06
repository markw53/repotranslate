#!/bin/bash
set -uo pipefail

TEST_LOG=$(mktemp /tmp/sycamore-verifier.XXXXXX.log)
export TEST_LOG

cleanup_and_reward() {
    local exit_code=$?
    mkdir -p /logs/verifier
    if [ "${exit_code}" -eq 0 ]; then
        echo 1 > /logs/verifier/reward.txt
    else
        echo 0 > /logs/verifier/reward.txt
    fi
    if [ ! -f /logs/verifier/reward.json ]; then
        python3 - "${exit_code}" "$TEST_LOG" "$STDOUT_LOG" "$STDERR_LOG" <<'PY' > /logs/verifier/reward.json 2>/dev/null || \
            echo '{"score":0.0,"error":"verifier early exit; fallback writer also failed"}' > /logs/verifier/reward.json
import json, sys
rc = int(sys.argv[1])
tail = ""
for path in sys.argv[2:]:
    try:
        with open(path, "r", errors="replace") as f:
            tail += f"\n--- {path} ---\n" + f.read()[-3000:]
    except Exception:
        pass
json.dump({
    "score": 0.0 if rc != 0 else 1.0,
    "error": f"verifier exit rc={rc} (no reward.json from scoring step)",
    "diagnostic_log": tail,
}, sys.stdout)
PY
    fi
    rm -f "$STDOUT_LOG" "$STDERR_LOG" "$TEST_LOG" 2>/dev/null || true
    exit "${exit_code}"
}

STDOUT_LOG=$(mktemp)
STDERR_LOG=$(mktemp)
export STDOUT_LOG STDERR_LOG
trap cleanup_and_reward EXIT

TARGET_DIR="/target"
cd "$TARGET_DIR" || { echo "ERROR: target dir $TARGET_DIR missing"; exit 1; }

# Make sure git operations against /target work regardless of the
# uid/gid mismatch between the base image's WORKDIR and the runtime user.
git config --global safe.directory '*' >/dev/null 2>&1 || true
git config --global init.defaultBranch main >/dev/null 2>&1 || true

# Some sycamore base images ship /target with an empty `git init`
# (HEAD points at refs/heads/main but there are no commits yet).
# When `go build` walks the dir tree for VCS stamping it runs
# `git log -1`, which fails with exit 128 ('does not have any commits
# yet'), aborting the build with 'error obtaining VCS status'.
# Drop a commit-less .git so go's auto-vcs detection becomes a no-op.
if [ -d "$TARGET_DIR/.git" ]; then
    if ! git -C "$TARGET_DIR" rev-parse --verify HEAD >/dev/null 2>&1; then
        echo "==> removing commit-less .git in $TARGET_DIR (would break go-build VCS stamping)"
        rm -rf "$TARGET_DIR/.git"
    fi
fi

if [ -f /tests/test_patch.diff ]; then
    TARGET_BASENAME=$(basename "$TARGET_DIR")
    PATCH_FIRST_PATH=$(awk '/^diff --git / {print $4; exit}' /tests/test_patch.diff | sed 's#^b/##')
    PATCH_LEAD=$(printf '%s' "$PATCH_FIRST_PATH" | cut -d/ -f1)
    if [ "$PATCH_LEAD" = "$TARGET_BASENAME" ]; then
        STRIP=2
    else
        STRIP=1
        for p in 0 1 2 3; do
            first=$(printf '%s' "$PATCH_FIRST_PATH" | cut -d/ -f$((p + 1)))
            if [ -n "$first" ] && [ "$first" != "$PATCH_FIRST_PATH" ] && [ -e "$first" ]; then
                STRIP=$((p + 1))
                break
            fi
        done
    fi
    echo "==> applying test_patch.diff with -p${STRIP} (first path: $PATCH_FIRST_PATH, target basename: $TARGET_BASENAME)"
    # Try git apply first (works without a .git dir); fall back to
    # patch with -N -f --batch which tolerates 'create from /dev/null'
    # diffs whose pre/post hashes are zeroed out (sycamore behavioral
    # patches sometimes ship that way and confuse plain patch).
    APPLIED=0
    if git apply --whitespace=nowarn -p"$STRIP" /tests/test_patch.diff 2>/dev/null; then
        APPLIED=1
    elif command -v patch >/dev/null 2>&1; then
        if patch -p"$STRIP" -N -f --batch -i /tests/test_patch.diff; then
            APPLIED=1
        fi
    fi
    if [ "$APPLIED" -ne 1 ]; then
        echo "ERROR: failed to apply test_patch.diff (tried git apply -p${STRIP}, patch -p${STRIP} -N -f)"
        exit 1
    fi
fi

BUILD_CMD=$(python3 -c "import json,sys; print(json.load(open('/tests/config.json'))['build_cmd'])")
TEST_CMD=$(python3 -c "import json,sys; print(json.load(open('/tests/config.json'))['test_cmd'])")

set +e
echo "==> build: $BUILD_CMD" | tee -a "$TEST_LOG" >&2
bash -c "$BUILD_CMD" > >(tee -a "$STDOUT_LOG" "$TEST_LOG" >/dev/null) 2> >(tee -a "$STDERR_LOG" "$TEST_LOG" >&2)
BUILD_EXIT=$?
echo "==> test: $TEST_CMD" | tee -a "$TEST_LOG" >&2
bash -c "$TEST_CMD" > >(tee -a "$STDOUT_LOG" "$TEST_LOG" >/dev/null) 2> >(tee -a "$STDERR_LOG" "$TEST_LOG" >&2)
RUN_EXIT=$?
set -e

cp "$STDOUT_LOG" /logs/verifier/run-stdout.txt 2>/dev/null || true
cp "$STDERR_LOG" /logs/verifier/run-stderr.txt 2>/dev/null || true

python3 /tests/log_parsers.py "$STDOUT_LOG" "$STDERR_LOG" /tmp/output.json /tests/config.json

if [ ! -f /tmp/output.json ]; then
    echo "ERROR: parser did not produce output.json"
    cat "$STDOUT_LOG" | tail -50
    exit 1
fi
cp /tmp/output.json /logs/verifier/output.json
cp -f "$STDOUT_LOG" /logs/verifier/test-cmd-stdout.txt 2>/dev/null || true
cp -f "$STDERR_LOG" /logs/verifier/test-cmd-stderr.txt 2>/dev/null || true

python3 - <<'PY_SCORE'
import json
import sys


def _coerce(value):
    if isinstance(value, list):
        return value
    if isinstance(value, str):
        try:
            return json.loads(value)
        except json.JSONDecodeError:
            return []
    return []


def _matches(target, candidates):
    """Suffix-tolerant match.

    Count `target` as matched if it is exactly equal to any candidate, OR if
    any candidate ends with '/' + target, OR target ends with '/' + candidate.
    Handles path-prefix mismatches such as pytest emitting
    'tests/foo.py::test_x' while FAIL_TO_PASS lists 'foo.py::test_x'.
    """
    if target in candidates:
        return True
    for c in candidates:
        if c.endswith('/' + target) or target.endswith('/' + c):
            return True
    return False


with open('/tmp/output.json', 'r') as f:
    results = json.load(f)
with open('/tests/config.json', 'r') as f:
    config = json.load(f)

fail_to_pass = list(_coerce(config.get('fail_to_pass') or config.get('FAIL_TO_PASS') or []))
pass_to_pass = list(_coerce(config.get('pass_to_pass') or config.get('PASS_TO_PASS') or []))
passed_tests = {t.get('name', '') for t in results.get('tests', []) if t.get('status') == 'PASSED'}

fail_to_pass_passed = sum(1 for f in fail_to_pass if _matches(f, passed_tests))
pass_to_pass_passed = sum(1 for p in pass_to_pass if _matches(p, passed_tests))

success = (fail_to_pass_passed == len(fail_to_pass)) and (pass_to_pass_passed == len(pass_to_pass))
total_required = len(fail_to_pass) + len(pass_to_pass)
total_required_passed = fail_to_pass_passed + pass_to_pass_passed

print(f"Required tests: {total_required}")
print(f"Passed tests: {len(passed_tests)}")
print(f"Required tests that passed: {total_required_passed}")

reward_payload = {
    "fail_to_pass": len(fail_to_pass),
    "pass_to_pass": len(pass_to_pass),
    "score": 1.0 if success else 0.0,
    "resolved": bool(success),
}
with open('/logs/verifier/reward.json', 'w') as f:
    json.dump(reward_payload, f, indent=2)

print("RESULT:", "PASSED" if success else "FAILED")
sys.exit(0 if success else 1)
PY_SCORE

EVAL_EXIT=$?
exit "$EVAL_EXIT"

