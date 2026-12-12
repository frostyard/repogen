#!/bin/bash
# Regression: make test-integration-quick must fail before the suite when the
# Docker CLI is missing or its daemon is unusable, rather than pass with a skip.
# It drives the real target with controlled PATHs, so it needs no Docker.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
make_bin="$(command -v make)"
go_bin="${GO:-$(command -v go)}"
tmp=$(mktemp -d)
held_output_pid_file="$tmp/held-output-child.pid"
cleanup_held_output() {
    if [[ -f "$held_output_pid_file" ]]; then
        kill "$(cat "$held_output_pid_file")" 2>/dev/null || true
        rm -f "$held_output_pid_file"
    fi
}
cleanup() {
    cleanup_held_output
    rm -rf "$tmp"
}
trap cleanup EXIT

PASS=0
FAIL=0
pass() { printf 'ok - %s\n' "$1"; PASS=$((PASS + 1)); }
fail() { printf 'not ok - %s\n' "$1" >&2; FAIL=$((FAIL + 1)); }

# The held-output case bounds the target with `timeout 20s`, so a supported
# timeout (one that accepts "20s" and exits 124 on expiry) must exist before
# any probe runs. Without it a hung target would hang this test, and a missing
# command would surface as a misleading Docker diagnostic. Stock macOS has no
# such command; GNU coreutils provides it (on macOS often as gtimeout).
timeout_ok=0
if command -v timeout >/dev/null 2>&1; then
    timeout_status=0
    if timeout 1s true >/dev/null 2>&1; then
        timeout 0.1s sleep 5 >/dev/null 2>&1 || timeout_status=$?
        (( timeout_status == 124 )) && timeout_ok=1
    fi
fi
if (( timeout_ok == 0 )); then
    echo "integration-quick-docker-test: a GNU coreutils-compatible 'timeout' command is required to bound the probe cases (on macOS: brew install coreutils and put it on PATH, e.g. as 'timeout' or via gnubin); 'timeout' is missing or does not exit 124 on expiry" >&2
    exit 1
fi

# recipe_body prints a target's recipe lines. It matches the target header even
# when prerequisites follow the colon, and exits at the next target header.
recipe_body() {
    awk -v target="$1" '
        printing && /^[^[:space:]]/ { exit }
        printing { print; next }
        /^[^[:space:]]/ {
            name = $1
            sub(/:.*/, "", name)
            if (name == target) {
                printing = 1
            }
        }
    ' "$root/Makefile"
}

body_has_content() { grep -q '[^[:space:]]' <<<"$1"; }

# The quick recipe must bypass Go's test cache so the Docker probe and suite run
# every time; canonical integration stays cacheable. An absent or empty recipe
# body fails the assertion instead of passing vacuously.
quick_body="$(recipe_body test-integration-quick)"
if ! body_has_content "$quick_body"; then
    fail 'quick recipe body is missing or empty'
elif grep -Fq -- '-count=1' <<<"$quick_body"; then
    pass 'quick recipe passes -count=1'
else
    fail 'quick recipe does not pass -count=1'
fi
canonical_body="$(recipe_body test-integration)"
if ! body_has_content "$canonical_body"; then
    fail 'canonical test-integration recipe body is missing or empty'
elif grep -Fq -- '-count=1' <<<"$canonical_body"; then
    fail 'canonical test-integration recipe must not pass -count=1'
else
    pass 'canonical test-integration recipe stays cacheable'
fi

expect_quick_failure() { # name path expected-diagnostic
    local name=$1 path=$2 expected=$3 log="$tmp/$1.log"
    if env PATH="$path" GO="$go_bin" CGO_ENABLED=0 "$make_bin" -C "$root" test-integration-quick >"$log" 2>&1; then
        fail "$name: quick target unexpectedly passed"
        return
    fi
    if ! grep -Fq 'Docker is required for make test-integration-quick' "$log"; then
        fail "$name: missing required-Docker diagnostic"
        return
    fi
    if ! grep -Fq "$expected" "$log"; then
        fail "$name: missing diagnostic '$expected'"
        return
    fi
    pass "$name: quick target fails with '$expected'"
}

# A CLI whose daemon cannot answer `docker version`.
mkdir -p "$tmp/unusable"
cat >"$tmp/unusable/docker" <<'EOF'
#!/bin/sh
echo 'Cannot connect to the Docker daemon at unix:///var/run/docker.sock. Is the docker daemon running?' >&2
exit 1
EOF
chmod +x "$tmp/unusable/docker"
expect_quick_failure 'unusable daemon' "$tmp/unusable:$PATH" 'docker daemon is not usable'

# A CLI that starts but whose daemon never answers the bounded probe.
mkdir -p "$tmp/hung"
cat >"$tmp/hung/docker" <<'EOF'
#!/bin/sh
exec sleep 30
EOF
chmod +x "$tmp/hung/docker"
expect_quick_failure 'hung daemon' "$tmp/hung:$PATH" "docker daemon did not answer \`docker version\` within 10s"

# GNU coreutils `timeout` reserves 125, 126 and 127 for its own failures, and
# the target's log then holds nothing about Docker. Name the wrapper status so
# a broken wrapper is not reported as a missing Docker diagnostic.
timeout_wrapper_meaning() {
    case "$1" in
        125) printf 'the timeout wrapper itself failed' ;;
        126) printf 'the command could not be invoked' ;;
        127) printf 'the command was not found' ;;
        *) printf 'unknown wrapper status' ;;
    esac
}

# A short-lived wrapper that exits while a child it started keeps stdout/stderr
# open. The probe must bound the pipe wait instead of blocking until the child
# exits, and must report that case distinctly. `timeout` keeps a regression from
# hanging this test until the child's sleep ends.
mkdir -p "$tmp/held-output"
cat >"$tmp/held-output/docker" <<EOF
#!/bin/sh
sleep 30 &
echo \$! > "$held_output_pid_file"
exit 0
EOF
chmod +x "$tmp/held-output/docker"
held_output_start=$(date +%s)
held_output_status=0
timeout 20s env PATH="$tmp/held-output:$PATH" GO="$go_bin" CGO_ENABLED=0 "$make_bin" -C "$root" test-integration-quick >"$tmp/held-output.log" 2>&1 || held_output_status=$?
held_output_elapsed=$(( $(date +%s) - held_output_start ))
if (( held_output_status == 0 )); then
    fail 'held-open output: quick target unexpectedly passed'
elif (( held_output_status == 124 )); then
    # A genuine outer timeout: the probe no longer bounds the pipe wait, so
    # the target hung until `timeout` stopped it. Report that directly rather
    # than as a missing Docker diagnostic, which would hide the regression.
    fail "held-open output: quick target hit the 20s outer timeout after ${held_output_elapsed}s, expected the bounded pipe wait to fail sooner"
elif (( held_output_status >= 125 && held_output_status <= 127 )); then
    # The outer `timeout` never ran the target, so its log cannot be asserted
    # on: report the exact wrapper status instead of the missing-Docker case.
    fail "held-open output: outer timeout wrapper exited ${held_output_status} ($(timeout_wrapper_meaning "$held_output_status")), so the quick target never ran and there is no Docker log to assert on"
elif ! grep -Fq 'Docker is required for make test-integration-quick' "$tmp/held-output.log"; then
    fail 'held-open output: missing required-Docker diagnostic'
elif ! grep -Fq 'docker version exited but left its output open' "$tmp/held-output.log"; then
    fail 'held-open output: missing bounded-pipe diagnostic'
elif (( held_output_elapsed > 15 )); then
    fail "held-open output: quick target took ${held_output_elapsed}s, expected the bounded pipe wait"
else
    pass "held-open output: quick target fails distinctly after ${held_output_elapsed}s"
fi
cleanup_held_output

# No docker executable anywhere on PATH. Keep only the commands this target
# and the Go tool need, so the probe cannot find a real CLI later in PATH.
mkdir -p "$tmp/no-docker"
for command in bash git sed sh; do
    ln -s "$(command -v "$command")" "$tmp/no-docker/$command"
done
ln -s "$go_bin" "$tmp/no-docker/go"
expect_quick_failure 'missing CLI' "$tmp/no-docker" 'docker CLI not found in PATH'

if (( FAIL > 0 )); then
    echo "integration-quick-docker-test: $FAIL failure(s), $PASS pass(es)" >&2
    exit 1
fi
echo "integration-quick-docker-test: $PASS pass(es)"
