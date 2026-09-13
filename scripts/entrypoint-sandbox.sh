#!/bin/sh
set -eu

# Sandbox init-wrapper.  The outer container runner supplies --init, and this
# process remains the role-specific supervisor: it validates the mounts and
# runtime, starts the existing external coder/agentapi binary with an argv
# vector, waits for AgentAPI readiness, forwards termination, and reaps it.
# Agent stdout/stderr stay attached to the runner, whose streaming redactor is
# the boundary that removes injected secret values before durable persistence.
# This helper is not a VM-grade jail; the outer runtime remains in the trust
# boundary.

fail() {
    printf 'sandbox preflight failed: %s\n' "$1" >&2
    exit 78
}

is_set() {
    # printenv distinguishes an unset variable from an explicitly supplied
    # empty value without printing the value itself.
    printenv "$1" >/dev/null 2>&1
}

require_numeric_range() {
    name="$1"
    value="$2"
    minimum="$3"
    maximum="$4"

    case "$value" in
        ''|*[!0-9]*) fail "${name} must be numeric" ;;
    esac
    [ "$value" -ge "$minimum" ] && [ "$value" -le "$maximum" ] \
        || fail "${name} is outside its permitted range"
}

reject_credential_environment() {
    for name in \
        SSH_AUTH_SOCK SSH_AGENT_PID \
        AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_PROFILE AWS_SHARED_CREDENTIALS_FILE \
        AZURE_CLIENT_ID AZURE_CLIENT_SECRET AZURE_TENANT_ID AZURE_SUBSCRIPTION_ID \
        GOOGLE_APPLICATION_CREDENTIALS GOOGLE_API_KEY GOOGLE_CLOUD_PROJECT \
        GITHUB_TOKEN GH_TOKEN GH_ENTERPRISE_TOKEN \
        ANTHROPIC_API_KEY CLAUDE_CODE_OAUTH_TOKEN \
        OPENAI_API_KEY CODEX_API_KEY OPENCODE_API_KEY KILO_API_KEY \
        REGISTRY_AUTH_FILE CONTAINERS_AUTH_FILE DOCKER_CONFIG KUBECONFIG \
        GIT_CONFIG_GLOBAL GIT_ASKPASS GIT_TERMINAL_PROMPT \
        NPM_TOKEN NODE_AUTH_TOKEN NPM_CONFIG_USERCONFIG \
        PIP_INDEX_URL PIP_EXTRA_INDEX_URL UV_INDEX_URL UV_EXTRA_INDEX_URL \
        CARGO_HOME CARGO_REGISTRIES_CRATES_IO_TOKEN; do
        if is_set "$name"; then
            fail "credential-bearing environment variable ${name} is not accepted"
        fi
    done

    # Also reject conventionally secret-bearing names without printing their
    # values.  This catches provider-specific variables not known to the image.
    for name in $(env | cut -d= -f1); do
        case "$name" in
            AWS_*|AZURE_*|GOOGLE_*|GCP_*|GITHUB_*TOKEN|GH_*TOKEN|*_API_KEY|*_TOKEN|*_SECRET|*_PASSWORD|*_PRIVATE_KEY|*_CREDENTIALS|*_ACCESS_KEY|*_SESSION_TOKEN|*_AUTH_TOKEN)
                fail "credential-shaped environment variable ${name} is not accepted"
                ;;
        esac
    done
}

reject_credential_paths() {
    root="$1"
    [ -d "$root" ] || return 0

    for relative in \
        .ssh .aws .azure .kube .git-credentials .netrc .npmrc .pypirc \
        .cargo/credentials .cargo/credentials.toml \
        .config/containers/auth.json .docker/config.json \
        auth.json credentials.json; do
        path="${root}/${relative}"
        [ ! -e "$path" ] || fail "credential-bearing path is mounted: ${relative}"
    done
}

mount_options() {
    findmnt -n -o OPTIONS --target "$1" 2>/dev/null || true
}

require_mount_option() {
    path="$1"
    option="$2"
    options="$(mount_options "$path")"
    [ -n "$options" ] || fail "mount options are unavailable for ${path}"
    case ",${options}," in
        *,"${option}",*) ;;
        *) fail "${path} is missing the ${option} mount option" ;;
    esac
}

require_cgroup_limit() {
    file="$1"
    label="$2"
    [ -r "$file" ] || fail "${label} cgroup limit is unavailable"
    value="$(tr -d '[:space:]' < "$file")"
    [ -n "$value" ] && [ "$value" != max ] \
        || fail "${label} cgroup limit is unbounded"
}

check_effective_runtime() {
    nnp="$(awk '$1 == "NoNewPrivs:" {print $2}' /proc/self/status)"
    [ "$nnp" = 1 ] || fail "no-new-privileges is not enabled"

    cap_eff="$(awk '$1 == "CapEff:" {print $2}' /proc/self/status)"
    [ -n "$cap_eff" ] || fail "effective capability state is unavailable"
    case "$cap_eff" in
        0|00|00000000|0000000000000000) ;;
        *) fail "effective capabilities are not empty" ;;
    esac

    seccomp="$(awk '$1 == "Seccomp:" {print $2}' /proc/self/status)"
    case "$seccomp" in
        1|2) ;;
        *) fail "seccomp filtering is not active" ;;
    esac

    require_mount_option / ro
    require_mount_option "$CONFIG_DIR" ro
    require_mount_option "$WORKSPACE_DIR" rw
    require_mount_option "$STORE_DIR" rw
    require_mount_option "$RUNROOT_DIR" rw

    require_cgroup_limit /sys/fs/cgroup/memory.max memory
    require_cgroup_limit /sys/fs/cgroup/pids.max pids
    [ -r /sys/fs/cgroup/cpu.max ] || fail "cpu cgroup limit is unavailable"
    cpu_max="$(cat /sys/fs/cgroup/cpu.max)"
    set -- $cpu_max
    [ "${1:-}" != max ] && [ -n "${2:-}" ] \
        || fail "cpu cgroup limit is unbounded"

    for device in /dev/kvm /dev/fuse /dev/net/tun /dev/dri /dev/vhost-net; do
        [ ! -e "$device" ] || fail "host device is present: ${device}"
    done
}

check_bounded_directory() {
    path="$1"
    limit_bytes="$2"
    label="$3"
    usage_kib="$(du -sk -- "$path" 2>/dev/null | cut -f1)"
    case "$usage_kib" in
        ''|*[!0-9]*) fail "could not measure ${label}" ;;
    esac
    limit_kib=$((limit_bytes / 1024))
    [ "$usage_kib" -le "$limit_kib" ] \
        || fail "${label} exceeds its writable-size budget"
}

check_worktree_first() {
    case "${SANDBOX_SETUP_HOOK:-worktree-first}" in
        worktree-first)
            if git -C "$WORKSPACE_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1; then
                git_root="$(git -C "$WORKSPACE_DIR" rev-parse --show-toplevel 2>/dev/null || true)"
                [ "$git_root" = "$WORKSPACE_REAL" ] \
                    || fail "the workspace mount must be the Git worktree root"

                git_dir="$(git -C "$WORKSPACE_DIR" rev-parse --absolute-git-dir 2>/dev/null || true)"
                common_dir="$(git -C "$WORKSPACE_DIR" rev-parse --git-common-dir 2>/dev/null || true)"
                git_dir_real="$(readlink -f "$git_dir" 2>/dev/null || true)"
                common_dir_real="$(readlink -f "$common_dir" 2>/dev/null || true)"
                [ -n "$git_dir_real" ] && [ -n "$common_dir_real" ] \
                    || fail "could not resolve Git worktree metadata"
                [ "$git_dir_real" != "$common_dir_real" ] \
                    || fail "worktree-first rejects the main checkout; mount a linked worktree"
                case "$git_dir_real" in
                    */worktrees/*) ;;
                    *) fail "Git metadata is not for a linked worktree" ;;
                esac
                git -C "$WORKSPACE_DIR" worktree list --porcelain >/dev/null 2>&1 \
                    || fail "worktree-first could not inspect the linked worktree"
            else
                [ "${SANDBOX_ALLOW_NON_GIT:-1}" = 1 ] \
                    || fail "non-Git workspaces are disabled"
            fi
            ;;
        non-git)
            git -C "$WORKSPACE_DIR" rev-parse --is-inside-work-tree >/dev/null 2>&1 \
                && fail "SANDBOX_SETUP_HOOK=non-git cannot bypass a Git worktree" || true
            [ "${SANDBOX_ALLOW_NON_GIT:-1}" = 1 ] \
                || fail "non-Git workspaces are disabled"
            ;;
        *)
            fail "SANDBOX_SETUP_HOOK must be worktree-first or non-git"
            ;;
    esac
}

sandbox_preflight() {
    [ "$(id -u)" -ne 0 ] || fail "the sandbox must run as a non-root user"
    [ "${HOME:-}" = /home/podman ] || fail "HOME must be the image-local /home/podman"
    [ -z "${DOCKER_HOST:-}" ] || fail "DOCKER_HOST is disabled; use nested Podman"
    [ -z "${CONTAINER_HOST:-}" ] || fail "CONTAINER_HOST is disabled; use nested Podman"

    for required in awk cat chmod curl cut date du findmnt git mkdir podman readlink timeout tr; do
        command -v "$required" >/dev/null 2>&1 \
            || fail "required sandbox utility ${required} is not present"
    done

    allowed_hosts="${AGENTAPI_ALLOWED_HOSTS:-localhost,127.0.0.1,[::1]}"
    [ "$allowed_hosts" = "localhost,127.0.0.1" ] \
        || [ "$allowed_hosts" = "localhost,127.0.0.1,[::1]" ] \
        || fail "AgentAPI host allowlist may only contain loopback hosts"
    case "$allowed_hosts" in
        *\**|*0.0.0.0*|*0:0:0:0:0:0:0:0*) fail "AgentAPI wildcard host is not accepted" ;;
    esac

    allowed_origins="${AGENTAPI_ALLOWED_ORIGINS:-http://localhost:3284,http://127.0.0.1:3284}"
    saved_ifs="$IFS"
    IFS=,
    for origin in $allowed_origins; do
        case "$origin" in
            http://localhost:*|http://127.0.0.1:*) ;;
            *) fail "AgentAPI origin allowlist is not local-only" ;;
        esac
    done
    IFS="$saved_ifs"

    require_numeric_range AGENTAPI_PORT "${AGENTAPI_PORT:-3284}" 1024 65535
    require_numeric_range AGENTAPI_HOST_PORT "${AGENTAPI_HOST_PORT:-${AGENTAPI_PORT:-3284}}" 1024 65535
    require_numeric_range SANDBOX_MAX_RUNTIME_SECONDS "${SANDBOX_MAX_RUNTIME_SECONDS:-86400}" 1 86400
    require_numeric_range SANDBOX_READY_TIMEOUT_SECONDS "${SANDBOX_READY_TIMEOUT_SECONDS:-30}" 1 300
    require_numeric_range SANDBOX_WORKSPACE_MAX_BYTES "${SANDBOX_WORKSPACE_MAX_BYTES:-8589934592}" 1048576 68719476736
    require_numeric_range SANDBOX_STORAGE_MAX_BYTES "${SANDBOX_STORAGE_MAX_BYTES:-8589934592}" 1048576 68719476736
    require_numeric_range SANDBOX_FILE_SIZE_LIMIT_BYTES "${SANDBOX_FILE_SIZE_LIMIT_BYTES:-8589934592}" 1048576 68719476736

    case "${SANDBOX_NETWORK_MODE:-bridge}" in
        bridge) ;;
        host)
            [ "${SANDBOX_ALLOW_HOST_NETWORK:-0}" = 1 ] \
                || fail "host networking is permitted only for the explicit fallback service"
            [ "${AGENTAPI_HOST_PORT:-${AGENTAPI_PORT:-3284}}" = "${AGENTAPI_PORT:-3284}" ] \
                || fail "host networking requires AgentAPI host and container ports to match"
            ;;
        *) fail "SANDBOX_NETWORK_MODE must be bridge or host" ;;
    esac

    reject_credential_environment

    for socket in \
        /var/run/docker.sock /run/docker.sock \
        /var/run/podman/podman.sock /run/podman/podman.sock \
        /run/containerd/containerd.sock /var/run/containerd/containerd.sock \
        /run/crio/crio.sock /var/run/crio/crio.sock \
        "${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/podman/podman.sock"; do
        [ ! -e "$socket" ] || fail "container runtime socket is present: ${socket}"
    done

    WORKSPACE_DIR="${SANDBOX_WORKSPACE:-/workspace}"
    CONFIG_HOME="${XDG_CONFIG_HOME:-/sandbox/config}"
    CONFIG_DIR="${AGENT_CONFIG_DIR:-$CONFIG_HOME}"
    CACHE_HOME="${XDG_CACHE_HOME:-/tmp/agent-cache}"
    DATA_HOME="${XDG_DATA_HOME:-/tmp/agent-data}"
    STATE_HOME="${XDG_STATE_HOME:-/tmp/agent-state}"
    XDG_RUNTIME_DIR_VALUE="${XDG_RUNTIME_DIR:-/tmp/agent-runtime}"
    RUNROOT_DIR="${CONTAINERS_RUNROOT:-/tmp/podman-runroot}"
    STORE_DIR="${CONTAINERS_GRAPHROOT:-/home/podman/.local/share/containers/storage}"

    for path in \
        "$WORKSPACE_DIR" "$CONFIG_DIR" "$CACHE_HOME" "$DATA_HOME" \
        "$STATE_HOME" "$XDG_RUNTIME_DIR_VALUE" "$RUNROOT_DIR" "$STORE_DIR"; do
        case "$path" in
            /*) ;;
            *) fail "sandbox paths must be absolute" ;;
        esac
    done
    [ "$CONFIG_HOME" = "$CONFIG_DIR" ] \
        || fail "XDG_CONFIG_HOME must be the read-only agent config mount"
    for path in "$CACHE_HOME" "$DATA_HOME" "$STATE_HOME" \
        "$XDG_RUNTIME_DIR_VALUE" "$RUNROOT_DIR"; do
        case "$path" in
            /tmp/*|/run/user/*) ;;
            *) fail "writable runtime directories must stay inside the bounded tmpfs" ;;
        esac
    done
    case "$STORE_DIR" in
        /home/podman/.local/share/containers/*|/tmp/*) ;;
        *) fail "Podman graphroot must be image-local or the declared storage volume" ;;
    esac

    [ -d "$WORKSPACE_DIR" ] || fail "workspace mount is missing"
    [ -d "$CONFIG_DIR" ] || fail "config mount is missing"
    [ -r "$CONFIG_DIR" ] || fail "config mount is not readable"
    [ -w "$WORKSPACE_DIR" ] || fail "workspace mount is not writable"
    WORKSPACE_REAL="$(readlink -f "$WORKSPACE_DIR" 2>/dev/null || true)"
    CONFIG_REAL="$(readlink -f "$CONFIG_DIR" 2>/dev/null || true)"
    [ -n "$WORKSPACE_REAL" ] && [ -n "$CONFIG_REAL" ] \
        || fail "workspace/config paths cannot be resolved"
    [ "$WORKSPACE_REAL" != "$CONFIG_REAL" ] \
        || fail "workspace and agent config mounts must be distinct"

    mkdir -p "$CACHE_HOME" "$DATA_HOME" "$STATE_HOME" \
        "$XDG_RUNTIME_DIR_VALUE" "$RUNROOT_DIR" "$STORE_DIR"
    chmod 0700 "$CACHE_HOME" "$DATA_HOME" "$STATE_HOME" \
        "$XDG_RUNTIME_DIR_VALUE" "$RUNROOT_DIR" "$STORE_DIR"
    [ -w "$STORE_DIR" ] || fail "Podman graphroot is not writable"

    reject_credential_paths "$CONFIG_DIR"
    reject_credential_paths "$WORKSPACE_DIR"
    check_effective_runtime
    check_bounded_directory "$WORKSPACE_DIR" "${SANDBOX_WORKSPACE_MAX_BYTES:-8589934592}" workspace
    check_bounded_directory "$STORE_DIR" "${SANDBOX_STORAGE_MAX_BYTES:-8589934592}" Podman-storage

    file_limit_blocks=$((${SANDBOX_FILE_SIZE_LIMIT_BYTES:-8589934592} / 512))
    ulimit -f "$file_limit_blocks" 2>/dev/null \
        || fail "file-size limit could not be applied"

    rootless="$(timeout 15s podman info --format '{{.Host.Security.Rootless}}' 2>/dev/null || true)"
    [ "$rootless" = true ] || fail "nested Podman is not rootless or is unavailable"

    check_worktree_first
}

agent_command() {
    requested="$1"
    case "$requested" in
        opencode|opencode-ai)
            AGENTAPI_TYPE=opencode
            AGENT_BINARY=opencode
            ;;
        kilo|kilocode)
            AGENTAPI_TYPE=opencode
            AGENT_BINARY=kilo
            ;;
        codex)
            AGENTAPI_TYPE=codex
            AGENT_BINARY=codex
            ;;
        gemini)
            AGENTAPI_TYPE=gemini
            AGENT_BINARY=gemini
            ;;
        aider)
            AGENTAPI_TYPE=aider
            AGENT_BINARY=aider
            ;;
        copilot)
            AGENTAPI_TYPE=copilot
            AGENT_BINARY=copilot
            ;;
        amp)
            AGENTAPI_TYPE=amp
            AGENT_BINARY=amp
            ;;
        qwen|qwen-code)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=qwen
            ;;
        cline)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=cline
            ;;
        cn|continue)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=cn
            ;;
        kimi|kimi-code)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=kimi
            ;;
        crush)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=crush
            ;;
        droid)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=droid
            ;;
        openhands)
            AGENTAPI_TYPE=custom
            AGENT_BINARY=openhands
            ;;
        *)
            return 1
            ;;
    esac
}

child_pid=""

forward_signal() {
    signal="$1"
    if [ -n "$child_pid" ]; then
        kill "-$signal" "$child_pid" 2>/dev/null || true
        # GNU timeout creates a private process group for the monitored
        # command.  Signal both the supervisor and that group so an agent CLI
        # cannot outlive cancellation when it forks below agentapi.
        kill "-$signal" "-$child_pid" 2>/dev/null || true
    fi
}

handle_signal() {
    signal="$1"
    forward_signal "$signal"
    sleep 1
    if [ -n "$child_pid" ] && kill -0 "$child_pid" 2>/dev/null; then
        forward_signal KILL
    fi
}

wait_child() {
    status=0
    if [ -n "$child_pid" ]; then
        wait "$child_pid" || status=$?
        child_pid=""
    fi
    return "$status"
}

terminate_child() {
    forward_signal TERM
    sleep 1
    if [ -n "$child_pid" ] && kill -0 "$child_pid" 2>/dev/null; then
        forward_signal KILL
    fi
}

wait_for_readiness() {
    ready_timeout="${SANDBOX_READY_TIMEOUT_SECONDS:-30}"
    ready_deadline=$(( $(date +%s) + ready_timeout ))
    readiness_url="http://127.0.0.1:${AGENTAPI_PORT:-3284}/status"

    while :; do
        if curl --fail --silent --show-error --max-time 2 \
            --output /dev/null "$readiness_url" 2>/dev/null; then
            return 0
        fi

        if [ -z "$child_pid" ] || ! kill -0 "$child_pid" 2>/dev/null; then
            status=0
            wait_child || status=$?
            [ "$status" -eq 0 ] && return 78
            return "$status"
        fi

        [ "$(date +%s)" -lt "$ready_deadline" ] || return 78
        sleep 1
    done
}

run_sandbox() {
    sandbox_preflight

    if [ "$#" -eq 0 ]; then
        set -- "${SANDBOX_AGENT:-opencode}"
    fi

    requested="$1"
    protocol="${SANDBOX_PROTOCOL:-coder-agentapi}"
    timeout_seconds="${SANDBOX_MAX_RUNTIME_SECONDS:-86400}"
    case "$protocol" in
        coder-agentapi)
            case " ${SANDBOX_AGENT_ALLOWLIST:-opencode} " in
                *" ${requested} "*) ;;
                *) fail "selected agent is not in the image allowlist" ;;
            esac
            agent_command "$requested" \
                || fail "selected agent is not supported by the coder/agentapi contract"
            command -v agentapi >/dev/null 2>&1 \
                || fail "agentapi binary is not present in this image"
            command -v "$AGENT_BINARY" >/dev/null 2>&1 \
                || fail "agent binary ${AGENT_BINARY} is not present in this image"
            shift
            # AgentAPI v0.12.2 is an external process contract.  Keep the
            # existing server argv and separator; do not embed a new SDK.
            # Loopback host/origin flags keep the sandbox API distinct from the
            # control-plane API while bridge/host publication remains owned by
            # the container runner.
            trap 'handle_signal TERM' TERM
            trap 'handle_signal INT' INT
            trap 'handle_signal HUP' HUP
            trap 'handle_signal QUIT' QUIT
            timeout --signal=TERM --kill-after=10s "${timeout_seconds}s" \
                agentapi server \
                --port "${AGENTAPI_PORT:-3284}" \
                --type "$AGENTAPI_TYPE" \
                --allowed-hosts "${AGENTAPI_ALLOWED_HOSTS:-localhost,127.0.0.1,[::1]}" \
                --allowed-origins "${AGENTAPI_ALLOWED_ORIGINS:-http://localhost:3284,http://127.0.0.1:3284}" \
                -- "$AGENT_BINARY" "$@" &
            child_pid=$!

            readiness_status=0
            if wait_for_readiness; then
                :
            else
                readiness_status=$?
                if [ -n "$child_pid" ]; then
                    printf '%s\n' 'sandbox AgentAPI readiness failed; stopping child' >&2
                    terminate_child
                    wait_child || true
                fi
                [ "$readiness_status" -eq 0 ] && readiness_status=78
                exit "$readiness_status"
            fi
            printf '%s\n' 'sandbox AgentAPI ready'

            run_status=0
            wait_child || run_status=$?
            exit "$run_status"
            ;;
        direct)
            # Direct execution is an explicit smoke/debug mode.  It is not the
            # default protocol and permits only local control tools.
            case " ${SANDBOX_CLI_ALLOWLIST:-opencode agentapi podman docker git bash sh} " in
                *" ${requested} "*) ;;
                *) fail "selected command is not in the image CLI allowlist" ;
            esac
            case "$requested" in
                podman|docker|git|bash|sh)
                    command -v "$requested" >/dev/null 2>&1 \
                        || fail "selected direct command is not present in this image"
                    shift
                    exec timeout --signal=TERM --kill-after=10s "${timeout_seconds}s" \
                        "$requested" "$@"
                    ;;
                *)
                    fail "direct mode only permits podman, docker, git, bash, or sh"
                    ;;
            esac
            ;;
        *)
            fail "SANDBOX_PROTOCOL must be coder-agentapi or direct"
            ;;
    esac
}

if [ "${SANDBOX_RUNTIME:-0}" = 1 ]; then
    run_sandbox "$@"
fi

fail "sandbox runtime is not enabled"
