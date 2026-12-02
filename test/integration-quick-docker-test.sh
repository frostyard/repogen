#!/bin/bash
# Regression: make test-integration-quick must fail before the suite when the
# Docker CLI is missing or its daemon is unusable, rather than pass with a skip.
# It drives the real target with controlled PATHs, so it needs no Docker.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
make_bin="$(command -v make)"
go_bin="${GO:-$(command -v go)}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

PASS=0
FAIL=0
pass() { printf 'ok - %s\n' "$1"; PASS=$((PASS + 1)); }
fail() { printf 'not ok - %s\n' "$1" >&2; FAIL=$((FAIL + 1)); }

recipe_body() {
    awk -v target="$1" '$0 == target ":" { printing = 1; next } printing && /^[^[:space:]]/ { exit } printing { print }' "$root/Makefile"
}

# The quick recipe must bypass Go's test cache so the Docker probe and suite run
# every time; canonical integration stays cacheable.
if grep -Fq -- '-count=1' <<<"$(recipe_body test-integration-quick)"; then
    pass 'quick recipe passes -count=1'
else
    fail 'quick recipe does not pass -count=1'
fi
if grep -Fq -- '-count=1' <<<"$(recipe_body test-integration)"; then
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
expect_quick_failure 'hung daemon' "$tmp/hung:$PATH" 'docker daemon did not answer `docker version` within 10s'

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
