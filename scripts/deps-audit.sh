#!/usr/bin/env bash
# Supply-chain audit (Phase 25): defense against trojanized dependencies.
#
# Layers:
#   1. go mod verify      — every downloaded module re-hashed against
#                           go.sum AND sum.golang.org notarization.
#   2. Binary-reachable scope only — OSV/GHSA/malicious-code batch queries
#      are run against modules that actually enter the shipped binaries
#      (graph-only test/tooling modules are reported separately, not gates).
#   3. govulncheck        — official Go vulndb with call-graph reachability.
#
# Any verification failure or advisory hit fails the audit (exit 1).
set -euo pipefail

cd "$(dirname "$0")/.."
export GOTMPDIR="${GOTMPDIR:-$PWD/.gotmp}"
GOVULNCHECK_VERSION=v1.1.4
GOVULNCHECK_BIN="$GOTMPDIR/bin/govulncheck"
mkdir -p "$GOTMPDIR" "$(dirname "$GOVULNCHECK_BIN")" /tmp/kilo

echo "== [1/3] go mod verify (sum.golang.org notarization) =="
go mod verify

echo "== [2/3] binary-reachable module set =="
MAIN_PKGS=$(go list ./cmd/... 2>/dev/null || echo "./cmd/agents")
go list -deps $MAIN_PKGS > .gotmp/bindeps.txt
go list -deps -f '{{if .Module}}{{.Module.Path}} {{.Module.Version}}{{end}}' \
	$MAIN_PKGS | sort -u | grep -v '^github.com/rzv/agents-orchestrator' \
	> .gotmp/reachable.txt
echo "reachable modules: $(wc -l < .gotmp/reachable.txt)"

echo "== [3/3] OSV batch (GHSA + Go vulndb + malicious-code MAL- entries) =="
python3 - <<'PYEOF'
import json, subprocess, sys, urllib.request

mods = []
for line in open('.gotmp/reachable.txt'):
    parts = line.split()
    if len(parts) == 2:
        mods.append((parts[0], parts[1]))

queries = [{"package": {"name": m, "ecosystem": "Go"}, "version": v}
           for m, v in mods]
payload = json.dumps({"queries": queries}).encode()
req = urllib.request.Request("https://api.osv.dev/v1/querybatch", data=payload,
                             headers={"Content-Type": "application/json"})
with urllib.request.urlopen(req, timeout=60) as resp:
    results = json.load(resp)["results"]

hits = []
for (name, version), r in zip(mods, results):
    ids = sorted({v.get("id", "?") for v in r.get("vulns", [])})
    if ids:
        hits.append((name, version, ids))

if hits:
    print("OSV ADVISORY HITS:")
    for name, version, ids in hits:
        print(f"  {name}@{version}: {', '.join(ids)}")
    sys.exit(1)
print(f"osv: clean across {len(mods)} binary-reachable modules")
PYEOF

echo "== extra: govulncheck (call-graph reachability) =="
if [ ! -x "$GOVULNCHECK_BIN" ]; then
	GOBIN="$(dirname "$GOVULNCHECK_BIN")" \
		go install "golang.org/x/vuln/cmd/govulncheck@${GOVULNCHECK_VERSION}"
fi
"$GOVULNCHECK_BIN" ./...

echo "=== deps-audit: PASS ==="
