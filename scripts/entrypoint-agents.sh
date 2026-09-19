#!/bin/sh
set -eu

# Control-plane entrypoint.  Sandbox lifecycle, AgentAPI, and nested Podman
# policy belong to entrypoint-sandbox.sh and must not be reachable through this
# image's command dispatch.

data_dir="${ORCHESTRATOR_DATA_DIR:-/data}"
port="${ORCHESTRATOR_PORT:-8080}"
address="${ORCHESTRATOR_ADDR:-0.0.0.0}"

mkdir -p "$data_dir"

# Initialize only when the data directory is completely empty.  The directory
# is an image-local control-plane volume, never a sandbox workspace mount.
if [ -z "$(find "$data_dir" -mindepth 1 -maxdepth 1 -print -quit)" ]; then
    printf '%s\n' "Initializing Agents Orchestrator data directory: $data_dir"
    agents init --data-dir "$data_dir"
fi

# Every supplied argument remains one argv element.  No command string is
# evaluated by a shell; the application receives the same dispatch contract in
# containers as it does on the host.
if [ "$#" -gt 0 ]; then
    case "$1" in
        agents|/usr/local/bin/agents|/*)
            exec "$@"
            ;;
        *)
            exec agents "$@" --data-dir "$data_dir"
            ;;
    esac
fi

exec agents serve \
    --addr "${address}:${port}" \
    --data-dir "$data_dir"
