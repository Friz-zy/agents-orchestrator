#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$repo_root"

for required in \
    Dockerfile.sandbox-all \
    Dockerfile.sandbox-min \
    scripts/entrypoint-agents.sh \
    scripts/entrypoint-sandbox.sh \
    docker-compose.yml \
    .dockerignore \
    Makefile; do
    test -f "$required" || {
        printf 'missing sandbox file: %s\n' "$required" >&2
        exit 1
    }
done

test ! -e docker-entrypoint.sh || {
    printf '%s\n' 'root docker-entrypoint.sh must be removed after role split' >&2
    exit 1
}

sh -n scripts/entrypoint-agents.sh
bash -n scripts/entrypoint-agents.sh
sh -n scripts/entrypoint-sandbox.sh
bash -n scripts/entrypoint-sandbox.sh

if command -v shellcheck >/dev/null 2>&1; then
    shellcheck scripts/entrypoint-agents.sh scripts/entrypoint-sandbox.sh scripts/sandbox-static-check.sh
else
    printf '%s\n' 'sandbox-static: ShellCheck unavailable; sh/bash syntax is still checked' >&2
fi

python3 - "$repo_root" <<'PY'
from __future__ import annotations

import re
import shlex
import shutil
import subprocess
import sys
from pathlib import Path

root = Path(sys.argv[1])


def fail(message: str) -> None:
    raise SystemExit(message)


def require(text: str, marker: str, source: str) -> None:
    if marker not in text:
        fail(f"{marker!r} missing in {source}")


def dockerfile_instruction_blocks(
    text: str, instruction: str
) -> list[tuple[int, int, str]]:
    """Return logical Dockerfile instructions with absolute text offsets."""

    lines = text.splitlines()
    line_offsets: list[int] = []
    offset = 0
    for line in text.splitlines(keepends=True):
        line_offsets.append(offset)
        offset += len(line)

    instruction_pattern = re.compile(
        rf"^\s*{re.escape(instruction)}(?:\s|$)", flags=re.IGNORECASE
    )
    blocks: list[tuple[int, int, str]] = []
    index = 0
    while index < len(lines):
        if not instruction_pattern.match(lines[index]):
            index += 1
            continue

        end = index + 1
        while end < len(lines):
            previous = lines[end - 1]
            if not previous.strip() or previous.lstrip().startswith("#"):
                end += 1
                continue
            if previous.rstrip().endswith("\\"):
                end += 1
                continue
            break
        start_offset = line_offsets[index]
        end_offset = line_offsets[end] if end < len(lines) else len(text)
        blocks.append((start_offset, end_offset, text[start_offset:end_offset]))
        index = end
    return blocks


def mask_shell_comments(text: str) -> str:
    """Mask shell comments while preserving every character offset."""

    masked = list(text)
    quote: str | None = None
    word_start = True
    index = 0
    while index < len(text):
        character = text[index]
        if quote == "'":
            if character == "'":
                quote = None
            index += 1
            continue
        if quote == '"':
            if character == '"':
                quote = None
                index += 1
                continue
            if character == "\\" and index + 1 < len(text):
                index += 2
                continue
            index += 1
            continue

        if character in "'\"":
            quote = character
            word_start = False
            index += 1
        elif character == "\\":
            if index + 1 < len(text) and text[index + 1] in "\r\n":
                # A continued newline is removed by the shell and does not
                # itself start a new word.
                index += (
                    3
                    if text[index + 1] == "\r"
                    and index + 2 < len(text)
                    and text[index + 2] == "\n"
                    else 2
                )
            else:
                word_start = False
                index += 2 if index + 1 < len(text) else 1
        elif character.isspace():
            word_start = True
            index += 1
        elif character in ";&|<>()":
            word_start = True
            index += 1
        elif character == "#" and word_start:
            while index < len(text) and text[index] not in "\r\n":
                masked[index] = " "
                index += 1
            word_start = True
        else:
            word_start = False
            index += 1
    return "".join(masked)


HEREDOC_PATTERN = re.compile(
    r"<<(?P<strip>-?)[ \t]*(?P<quote>['\"]?)"
    r"(?P<delimiter>[A-Za-z_][A-Za-z0-9_-]*)(?P=quote)"
)


def heredoc_markers(line: str) -> list[tuple[str, bool]]:
    """Return shell heredoc delimiters outside quoted strings."""

    markers: list[tuple[str, bool]] = []
    quote: str | None = None
    index = 0
    while index < len(line):
        character = line[index]
        if quote is not None:
            if character == quote:
                quote = None
            elif character == "\\" and index + 1 < len(line):
                index += 2
                continue
            index += 1
            continue
        if character in "'\"":
            quote = character
            index += 1
            continue
        if character == "\\" and index + 1 < len(line):
            index += 2
            continue
        if line.startswith("<<<", index):
            index += 3
            continue
        if line.startswith("<<", index):
            match = HEREDOC_PATTERN.match(line, index)
            if match is None:
                raise ValueError("unsupported Dockerfile heredoc delimiter")
            markers.append((match.group("delimiter"), bool(match.group("strip"))))
            index = match.end()
            continue
        index += 1
    return markers


def mask_dockerfile_heredocs(text: str) -> tuple[str, list[tuple[int, int]]]:
    """Mask heredoc bodies and return their physical ranges."""

    masked = list(text)
    body_ranges: list[tuple[int, int]] = []
    pending: list[tuple[str, bool]] = []
    offset = 0

    def mask_range(start: int, end: int) -> None:
        for position in range(start, end):
            if masked[position] not in "\r\n":
                masked[position] = " "

    for line in text.splitlines(keepends=True):
        start = offset
        end = offset + len(line)
        if pending:
            delimiter, strip_tabs = pending[0]
            content = line.rstrip("\r\n")
            comparable = content.lstrip("\t") if strip_tabs else content
            if comparable == delimiter:
                mask_range(start, end)
                pending.pop(0)
            else:
                body_ranges.append((start, end))
                mask_range(start, end)
            offset = end
            continue

        active_line = mask_shell_comments(line)
        pending.extend(heredoc_markers(active_line))
        offset = end

    if pending:
        raise ValueError("unterminated Dockerfile heredoc")
    return "".join(masked), body_ranges


def shell_tokens(run_text: str) -> list[tuple[str, int, int, bool]]:
    """Tokenize the small shell grammar used for npm policy inspection."""

    text = mask_shell_comments(run_text)
    tokens: list[tuple[str, int, int, bool]] = []
    value: list[str] = []
    token_start: int | None = None
    quote: str | None = None
    index = 0

    def flush(end: int) -> None:
        nonlocal value, token_start
        if token_start is not None:
            tokens.append(("".join(value), token_start, end, False))
            value = []
            token_start = None

    while index < len(text):
        character = text[index]
        if quote == "'":
            if character == "'":
                quote = None
            else:
                value.append(character)
            index += 1
            continue
        if quote == '"':
            if character == '"':
                quote = None
                index += 1
                continue
            if character == "\\" and index + 1 < len(text):
                if token_start is None:
                    token_start = index
                value.append(text[index + 1])
                index += 2
                continue
            value.append(character)
            index += 1
            continue

        if character.isspace():
            flush(index)
            index += 1
            continue
        if character == "\\":
            if index + 1 >= len(text):
                raise ValueError("unsupported dangling shell escape")
            if text[index + 1] in "\r\n":
                index += (
                    3
                    if text[index + 1] == "\r"
                    and index + 2 < len(text)
                    and text[index + 2] == "\n"
                    else 2
                )
                continue
            if token_start is None:
                token_start = index
            value.append(text[index + 1])
            index += 2
            continue
        if character in "'\"":
            if token_start is None:
                token_start = index
            quote = character
            index += 1
            continue
        if character in ";&|<>":
            flush(index)
            start = index
            while index < len(text) and text[index] in ";&|<>":
                index += 1
            tokens.append((text[start:index], start, index, True))
            continue
        if token_start is None:
            token_start = index
        value.append(character)
        index += 1

    if quote is not None:
        raise ValueError("unterminated shell quote")
    flush(len(text))
    return tokens


def shell_command_segments(run_text: str) -> list[list[tuple[str, int, int, bool]]]:
    """Split tokenized RUN text at command operators."""

    tokens = shell_tokens(run_text)
    if tokens and tokens[0][0].lower() == "run":
        tokens = tokens[1:]
    segments: list[list[tuple[str, int, int, bool]]] = []
    current: list[tuple[str, int, int, bool]] = []
    separators = {"&&", "||", ";", "|", "&"}
    for token in tokens:
        if token[3] and token[0] in separators:
            if current:
                segments.append(current)
                current = []
        else:
            current.append(token)
    if current:
        segments.append(current)
    return segments


def shell_command_segments_with_separators(
    run_text: str,
) -> list[tuple[list[tuple[str, int, int, bool]], str | None]]:
    """Split RUN text while retaining the operator following each segment."""

    tokens = shell_tokens(run_text)
    if tokens and tokens[0][0].lower() == "run":
        tokens = tokens[1:]
    segments: list[tuple[list[tuple[str, int, int, bool]], str | None]] = []
    current: list[tuple[str, int, int, bool]] = []
    separators = {"&&", "||", ";", "|", "&"}
    for token in tokens:
        if token[3] and token[0] in separators:
            if not current:
                raise ValueError("shell operator is not attached to a command")
            segments.append((current, token[0]))
            current = []
        else:
            current.append(token)
    if current:
        segments.append((current, None))
    return segments


def mask_python_command_substitutions(run_text: str) -> str:
    """Mask the bounded Python metadata substitution before shell tokenization."""

    return re.sub(
        r"\$\(\s*python3\b.*?/tmp/agentapi-releases\.json\s+"
        r"\"\$\{agentapi_asset\}\"\s*\)",
        "$(python3)",
        run_text,
        flags=re.DOTALL,
    )


def dockerfile_env_assignments(block_text: str) -> list[tuple[str, str]]:
    """Parse the supported Dockerfile ENV assignment forms after quote removal."""

    try:
        tokens = shell_tokens(mask_shell_comments(block_text))
    except ValueError as error:
        raise ValueError(f"unsupported Dockerfile ENV quoting: {error}") from error
    if tokens and tokens[0][0].lower() == "env":
        tokens = tokens[1:]
    if not tokens:
        raise ValueError("Dockerfile ENV instruction has no assignments")
    if any(token[3] for token in tokens):
        raise ValueError("Dockerfile ENV contains an unsupported shell operator")

    values = [token[0] for token in tokens]
    if "=" not in values[0]:
        # Docker's legacy ENV form consumes the complete remainder as one value.
        if len(values) < 2:
            raise ValueError("Dockerfile ENV assignment has no value")
        return [(values[0], " ".join(values[1:]))]

    assignments: list[tuple[str, str]] = []
    for value in values:
        if "=" not in value:
            raise ValueError("Dockerfile ENV assignment is missing an equals sign")
        key, setting = value.split("=", 1)
        if not key:
            raise ValueError("Dockerfile ENV assignment has an empty key")
        assignments.append((key, setting))
    return assignments


INLINE_IGNORE_SCRIPTS_NAME = "npm_config_ignore_scripts"
INLINE_IGNORE_SCRIPTS_FALSE_ASSIGNMENT = (
    INLINE_IGNORE_SCRIPTS_NAME + "=false"
)


def inline_ignore_scripts_state(value: str) -> str:
    """Classify a literal inline npm_config_ignore_scripts shell word."""

    lowered = value.lower()
    if lowered == INLINE_IGNORE_SCRIPTS_NAME:
        return "unsupported"
    prefix = INLINE_IGNORE_SCRIPTS_NAME + "="
    if lowered.startswith(prefix):
        setting = lowered[len(prefix) :]
        if setting == "false":
            return "false"
        if setting == "true":
            return "true"
        return "unsupported"
    if lowered.startswith(INLINE_IGNORE_SCRIPTS_NAME + " ") or lowered.startswith(
        INLINE_IGNORE_SCRIPTS_NAME + "\t"
    ):
        return "unsupported"
    return "none"


def is_literal_inline_ignore_scripts_assignment(
    run_text: str, token: tuple[str, int, int, bool]
) -> bool:
    """Require the selected exception to be an unquoted assignment word."""

    value, start, end, is_operator = token
    return (
        not is_operator
        and value == INLINE_IGNORE_SCRIPTS_FALSE_ASSIGNMENT
        and run_text[start:end] == INLINE_IGNORE_SCRIPTS_FALSE_ASSIGNMENT
    )


def inline_ignore_scripts_findings(
    run_text: str,
) -> tuple[list[int], list[tuple[int, int, int]]]:
    """Find literal inline overrides and selected-install candidates."""

    false_offsets: list[int] = []
    selected: list[tuple[int, int, int]] = []
    for segment in shell_command_segments(run_text):
        for value, start, _, is_operator in segment:
            if is_operator:
                continue
            state = inline_ignore_scripts_state(value.lower())
            if state == "unsupported":
                raise ValueError("unsupported npm_config_ignore_scripts assignment")
            if state == "false":
                if not is_literal_inline_ignore_scripts_assignment(
                    run_text, (value, start, _, is_operator)
                ):
                    raise ValueError(
                        "npm_config_ignore_scripts=false must be an unquoted assignment word"
                    )
                false_offsets.append(start)

        if len(segment) < 5 or segment[0][3]:
            continue
        assignment, npm, install, global_flag, no_fund = segment[:5]
        if not is_literal_inline_ignore_scripts_assignment(run_text, assignment):
            continue
        if [token[0] for token in (npm, install, global_flag, no_fund)] != [
            "npm",
            "install",
            "--global",
            "--no-fund",
        ]:
            continue
        line_end = run_text.find("\n", no_fund[2])
        if line_end < 0:
            continue
        tail = run_text[no_fund[2] : line_end].rstrip("\r")
        if not re.fullmatch(r"[ \t]*\\[ \t]*", tail):
            continue
        selected.append((assignment[1], npm[1], line_end + 1))
    return false_offsets, selected


SHELL_WRAPPER_NAMES = {
    "ash",
    "bash",
    "dash",
    "fish",
    "ksh",
    "powershell",
    "pwsh",
    "sh",
    "zsh",
}


def _shell_executable_name(value: str) -> str:
    name = value.rsplit("/", 1)[-1].lower()
    return name[:-4] if name.endswith(".exe") else name


def _is_shell_assignment_word(value: str) -> bool:
    return re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*=.*", value) is not None


def _is_unresolved_executable(value: str) -> bool:
    return any(character in value for character in "$`")


def _is_shell_command_string_option(value: str) -> bool:
    lowered = value.lower()
    if lowered == "-c" or lowered.startswith("--command"):
        return True
    return (
        lowered.startswith("-")
        and not lowered.startswith("--")
        and "c" in lowered[1:]
    )


def _launcher_child_index(
    values: list[str], index: int
) -> tuple[int | None, bool]:
    """Find a launcher child, marking unsupported launcher syntax."""

    launcher = _shell_executable_name(values[index])
    cursor = index + 1
    while cursor < len(values):
        argument = values[cursor]
        if argument == "--":
            return (
                (cursor + 1 if cursor + 1 < len(values) else None),
                False,
            )
        if launcher == "env":
            if argument in {"-i", "--ignore-environment"}:
                cursor += 1
                continue
            if argument in {"-u", "--unset"}:
                if cursor + 1 >= len(values):
                    return None, True
                cursor += 2
                continue
            if argument.startswith("--unset="):
                cursor += 1
                continue
            if argument.startswith("-"):
                return None, True
            if _is_shell_assignment_word(argument):
                cursor += 1
                continue
            return cursor, False
        if launcher == "command":
            if argument in {"-p", "-v", "-V"}:
                cursor += 1
                continue
            if argument.startswith("-"):
                return None, True
            return cursor, False
        if launcher == "exec":
            if argument == "-a":
                if cursor + 1 >= len(values):
                    return None, True
                cursor += 2
                continue
            if argument.startswith("-"):
                return None, True
            return cursor, False
        if launcher == "busybox":
            if argument.startswith("-"):
                return None, True
            return cursor, False
        return None, False
    return None, False


def has_nested_shell_wrapper(segment: list[tuple[str, int, int, bool]]) -> bool:
    """Reject shell command-string wrappers whose contents are not parsed here."""

    values = [token[0] for token in segment if not token[3]]
    command_index = 0
    while command_index < len(values) and _is_shell_assignment_word(
        values[command_index]
    ):
        command_index += 1
    if command_index >= len(values):
        return False

    candidate_indices = [command_index]
    launcher = _shell_executable_name(values[command_index])
    if launcher in {"env", "command", "exec", "busybox"}:
        child_index, unsupported = _launcher_child_index(values, command_index)
        if unsupported:
            return True
        if child_index is not None:
            candidate_indices.append(child_index)

    for index in candidate_indices:
        executable = values[index]
        if (
            _shell_executable_name(executable) not in SHELL_WRAPPER_NAMES
            and not _is_unresolved_executable(executable)
        ):
            continue
        for argument in values[index + 1 :]:
            if argument == "--":
                break
            if _is_shell_command_string_option(argument):
                return True
    return False


def _strip_global_switches(args: list[str]) -> tuple[list[str], bool]:
    """Normalize the supported quoted/unquoted npm global switches."""

    cleaned: list[str] = []
    global_seen = False
    index = 0
    while index < len(args):
        argument = args[index]
        lowered = argument.lower()
        if lowered in {"--global", "-g"}:
            global_seen = True
            index += 1
            continue
        if lowered.startswith("--global="):
            if lowered.rsplit("=", 1)[1] not in {"true", "1"}:
                raise ValueError("unsupported npm global switch")
            global_seen = True
            index += 1
            continue
        if lowered == "--location":
            if index + 1 >= len(args) or args[index + 1].lower() != "global":
                raise ValueError("unsupported npm --location switch")
            global_seen = True
            index += 2
            continue
        if lowered.startswith("--location="):
            if lowered.rsplit("=", 1)[1] != "global":
                raise ValueError("unsupported npm --location switch")
            global_seen = True
            index += 1
            continue
        if lowered.startswith("--global") or lowered.startswith("--location"):
            raise ValueError("unsupported npm global switch")
        cleaned.append(argument)
        index += 1
    return cleaned, global_seen


def _config_key_value(args: list[str]) -> tuple[str, str]:
    """Parse the explicit two-argument or key=value config grammar."""

    if len(args) == 1 and "=" in args[0]:
        key, value = args[0].split("=", 1)
    elif len(args) == 2:
        key, value = args
    else:
        raise ValueError("unsupported npm config set arguments")
    key = key.lstrip("-").lower()
    value = value.lower()
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", key):
        raise ValueError("unsupported npm config key")
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.:/=-]*", value):
        raise ValueError("unsupported npm config value")
    return key, value


def has_global_ignore_scripts_false_mutation(run_text: str) -> bool:
    """Detect global npm config writes, rejecting unsupported spellings."""

    for segment in shell_command_segments(run_text):
        if has_nested_shell_wrapper(segment):
            raise ValueError("nested shell-wrapper command is unsupported")
        if any(
            not token[3]
            and re.search(r"\bnpm(?:\.cmd|\.exe)?\s+", token[0], re.IGNORECASE)
            for token in segment
        ):
            raise ValueError("unsupported nested npm config command")
        npm_positions = [
            index
            for index, token in enumerate(segment)
            if not token[3]
            and re.fullmatch(r"(?:[^\s]*/)?npm(?:\.cmd|\.exe)?", token[0], re.IGNORECASE)
        ]
        for npm_position in npm_positions:
            trailing = segment[npm_position + 1 :]
            if any(
                not token[3]
                and any(character in token[0] for character in "$`*?[]{}()")
                for token in trailing
            ):
                raise ValueError("unsupported shell expansion in npm command")
            if any(token[3] for token in trailing):
                raise ValueError("unsupported shell redirection in npm command")
            args = [token[0] for token in trailing]
            if not any(argument.lower() == "config" for argument in args):
                if any(
                    "ignore-scripts" in argument.lower()
                    or INLINE_IGNORE_SCRIPTS_NAME in argument.lower()
                    for argument in args
                ) and any(
                    argument.lower() in {"-g", "--global"}
                    or argument.lower().startswith(("--global", "--location"))
                    or any(character in argument for character in "$`*?[]{}()")
                    for argument in args
                ):
                    raise ValueError("unsupported npm config command")
                continue

            cleaned, global_seen = _strip_global_switches(args)
            lowered = [argument.lower() for argument in cleaned]
            if len(lowered) < 2 or lowered[0:2] != ["config", "set"]:
                if global_seen:
                    raise ValueError("unsupported global npm config command")
                continue
            if not global_seen:
                # Local config writes are outside this specific global gate.
                # Still reject a malformed ignore-scripts form rather than
                # allowing an unsupported spelling to be silently accepted.
                if any(
                    "ignore-scripts" in argument or "ignore_scripts" in argument
                    for argument in lowered
                ):
                    _config_key_value(cleaned[2:])
                continue

            key, value = _config_key_value(cleaned[2:])
            normalized_key = key.replace("_", "-").replace(".", "-")
            if normalized_key == "ignore-scripts":
                if value == "false":
                    return True
                if value != "true":
                    raise ValueError("unsupported npm ignore-scripts value")
    return False


def package_continuation_ranges(
    block_start: int, block_text: str, package_text_start: int
) -> list[tuple[int, int]]:
    """Return only the physical lines used as selected npm package arguments."""

    package_text = block_text[package_text_start:]
    if not package_text:
        return []

    # The selected exception intentionally supports only bare package names
    # (scoped or unscoped) with the floating latest tag.
    package_spec = re.compile(
        r"(?:@[A-Za-z0-9][A-Za-z0-9._~-]*/)?"
        r"[A-Za-z0-9][A-Za-z0-9._~-]*@latest$",
        flags=re.IGNORECASE,
    )
    ranges: list[tuple[int, int]] = []
    relative_offset = package_text_start
    saw_terminal_line = False
    for line in package_text.splitlines(keepends=True):
        line_without_newline = line.rstrip("\r\n")
        argument = line_without_newline.strip()
        if argument.endswith("\\"):
            argument = argument[:-1].rstrip()
            continues = True
        else:
            continues = False
        if not argument:
            raise ValueError("selected npm package continuation contains an empty line")
        if argument.startswith("#"):
            raise ValueError("selected npm package continuation contains a comment")
        if re.search(r"&&|\|\||[;&|`$<>#]", argument):
            raise ValueError(
                "selected npm package continuation contains another shell command"
            )
        if not package_spec.fullmatch(argument):
            raise ValueError(
                "selected npm package continuation is not a package specification"
            )

        ranges.append(
            (
                block_start + relative_offset,
                block_start + relative_offset + len(line),
            )
        )
        relative_offset += len(line)
        if not continues:
            saw_terminal_line = True
            break

    if not saw_terminal_line:
        raise ValueError("selected npm package continuation is unterminated")
    return ranges


def check_dynamic_sdk_installers(text: str, source: str) -> None:
    """Check bounded installer scaffolds, not upstream truth or arbitrary Python semantics."""

    specifications = {
        "GRADLE": {
            "curl": [
                ("https://services.gradle.org/versions/all", "/tmp/gradle-releases.json"),
                ("${gradle_checksum_url}", "/tmp/gradle-checksum"),
                ("${gradle_url}", "/tmp/gradle-bin.zip"),
            ],
            "python": ["python3 - /tmp/gradle-releases.json > /tmp/gradle-selection.tsv <<'PY'"],
            "shell": [
                "set -euo pipefail",
                "trap 'rm -f /tmp/gradle-releases.json /tmp/gradle-selection.tsv /tmp/gradle-checksum /tmp/gradle-bin.zip' EXIT",
                "CURL", "PYTHON",
                "IFS=$'\\t' read -r gradle_version gradle_url gradle_checksum_url < /tmp/gradle-selection.tsv",
                "CURL",
                "gradle_sha256=\"$(python3 -c 'import re, sys; digest = open(sys.argv[1], encoding=\"ascii\").read().strip(); re.fullmatch(\"[0-9a-fA-F]{64}\", digest) or sys.exit(\"Invalid Gradle SHA-256\"); print(digest)' /tmp/gradle-checksum)\"",
                "CURL",
                "printf '%s  %s\\n' \"${gradle_sha256}\" /tmp/gradle-bin.zip | sha256sum --check --strict",
                "unzip -q /tmp/gradle-bin.zip -d /opt",
                'ln -s "/opt/gradle-${gradle_version}" /opt/gradle',
            ],
            "markers": [
                'not isinstance(releases, list) or not releases',
                'type(release.get("final")) is not bool',
                'if release["final"] is not True:\n        continue',
                're.fullmatch(r"[0-9]+\\.[0-9]+(?:\\.[0-9]+)?", version)',
                'release.get("snapshot") is not False',
                'release.get("nightly") is not False',
                'release.get("releaseNightly") is not False',
                'release.get("rcFor") != ""',
                'release.get("milestoneFor") != ""',
                'timestamp = release.get("buildTime")',
                're.fullmatch(r"[0-9]{14}[+-][0-9]{4}", timestamp)',
                'datetime.datetime.strptime(timestamp, "%Y%m%d%H%M%S%z")',
                'if published.astimezone(datetime.timezone.utc) > cutoff:\n        continue',
                'url != f"https://services.gradle.org/distributions/gradle-{version}-bin.zip" or checksum_url != url + ".sha256"',
                'tuple(map(int, version.split(".")))',
                '_, version, url, checksum_url = max(eligible)',
                'print(version, url, checksum_url, sep="\\t")',
            ],
        },
        "DOTNET": {
            "curl": [
                ("https://builds.dotnet.microsoft.com/dotnet/release-metadata/releases-index.json", "/tmp/dotnet-index.json"),
                ("${dotnet_channel_url}", "/tmp/dotnet-releases.json"),
                ("${dotnet_url}", "/tmp/dotnet-sdk.tar.gz"),
            ],
            "python": [
                "python3 - /tmp/dotnet-index.json > /tmp/dotnet-channel-url <<'PY'",
                "python3 - /tmp/dotnet-releases.json \"${dotnet_arch}\" > /tmp/dotnet-selection.tsv <<'PY'",
            ],
            "shell": [
                "set -euo pipefail",
                "trap 'rm -f /tmp/dotnet-index.json /tmp/dotnet-channel-url /tmp/dotnet-releases.json /tmp/dotnet-selection.tsv /tmp/dotnet-sdk.tar.gz' EXIT",
                'case "${TARGETARCH}" in',
                'amd64) dotnet_arch=x64 ;;',
                'arm64) dotnet_arch=arm64 ;;',
                '*) echo "unsupported TARGETARCH: ${TARGETARCH}" >&2; exit 1 ;;',
                'esac', "CURL", "PYTHON",
                "read -r dotnet_channel_url < /tmp/dotnet-channel-url",
                "CURL", "PYTHON",
                "IFS=$'\\t' read -r dotnet_url dotnet_sha512 < /tmp/dotnet-selection.tsv",
                "CURL",
                "printf '%s  %s\\n' \"${dotnet_sha512}\" /tmp/dotnet-sdk.tar.gz | sha512sum --check --strict",
                "install -d -m 0755 /opt/dotnet",
                "tar -xzf /tmp/dotnet-sdk.tar.gz -C /opt/dotnet",
                "ln -s /opt/dotnet/dotnet /usr/local/bin/dotnet",
            ],
            "markers": [
                'index.get("releases-index") if isinstance(index, dict) else None',
                'channel.get("channel-version") == "10.0"',
                'if len(matches) != 1:',
                'url = matches[0].get("releases.json")',
                'if url not in {',
                'https://builds.dotnet.microsoft.com/dotnet/release-metadata/10.0/releases.json',
                'https://dotnetcli.blob.core.windows.net/dotnet/release-metadata/10.0/releases.json',
                'metadata.get("channel-version") != "10.0"',
                'if "-" in release_version:\n        continue',
                're.fullmatch(r"10\\.0\\.[0-9]+", release_version)',
                'date = release.get("release-date")',
                're.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}", date)',
                'datetime.datetime.strptime(date, "%Y-%m-%d").replace(tzinfo=datetime.timezone.utc) + datetime.timedelta(days=1)',
                'if published > cutoff:\n        continue',
                'sdks = release.get("sdks")',
                'sdks = [release.get("sdk")]',
                'if "-" in version:\n            continue',
                're.fullmatch(r"10\\.0\\.[0-9]+", version)',
                'file.get("rid") == f"linux-{arch}" and file.get("name") == f"dotnet-sdk-linux-{arch}.tar.gz"',
                'parsed.scheme != "https"',
                'parsed.netloc not in {"builds.dotnet.microsoft.com", "dotnetcli.blob.core.windows.net", "dotnetcli.azureedge.net"}',
                'parsed.query or parsed.fragment',
                'parsed.path != f"/dotnet/Sdk/{version}/dotnet-sdk-{version}-linux-{arch}.tar.gz"',
                're.fullmatch(r"[0-9a-fA-F]{128}", digest)',
                'tuple(map(int, version.split(".")))',
                '_, _, url, digest = max(eligible)',
                'print(url, digest, sep="\\t")',
            ],
        },
    }
    for delimiter, specification in specifications.items():
        blocks = re.findall(rf"^RUN <<'{delimiter}'\n(.*?)^{delimiter}$", text, re.MULTILINE | re.DOTALL)
        if len(blocks) != 1:
            fail(f"{source} must contain one bounded {delimiter} installer")
        body = blocks[0]
        python_blocks = re.findall(r"^(python3 [^\n]+ <<'PY')\n(.*?)^PY\n", body, re.MULTILINE | re.DOTALL)
        if [header for header, _ in python_blocks] != specification["python"]:
            fail(f"unexpected {delimiter} metadata parser invocation in {source}")
        python_source = "\n".join(code for _, code in python_blocks)
        for marker in [
            "datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=168)",
            "if not eligible:\n    sys.exit(",
            *specification["markers"],
        ]:
            require(python_source, marker, f"{source} {delimiter} metadata selection")
        for _, code in python_blocks:
            try:
                compile(code, f"{source}:{delimiter}", "exec")
            except SyntaxError as error:
                fail(f"invalid {delimiter} metadata Python: {error}")
        shell = re.sub(r"^python3 [^\n]+ <<'PY'\n.*?^PY\n", "PYTHON\n", body, flags=re.MULTILINE | re.DOTALL)
        shell = re.sub(r"\\\n\s*", " ", shell)
        shell_lines = [line.strip() for line in shell.splitlines()]
        curls = [line for line in shell_lines if line.startswith("curl ")]
        if len(curls) != len(specification["curl"]):
            fail(f"unexpected {delimiter} download count in {source}")
        for line, (url, output) in zip(curls, specification["curl"]):
            values = shlex.split(line)
            max_time = "900" if output == "/tmp/dotnet-sdk.tar.gz" else "600"
            expected = [
                "curl", "--fail", "--silent", "--show-error", "--location",
                "--retry", "3", "--retry-all-errors", "--connect-timeout", "15",
                "--max-time", max_time, "--proto", "=https", "--proto-redir",
                "=https", "--tlsv1.2", url, "--output", output,
            ]
            if values != expected:
                fail(f"unbounded or non-HTTPS {delimiter} download in {source}")
        if ["CURL" if line.startswith("curl ") else line for line in shell_lines] != specification["shell"]:
            fail(f"{delimiter} must preserve strict failure, architecture, checksum-before-extract and cleanup scaffold in {source}")


dockerfiles = [root / "Dockerfile.sandbox-all", root / "Dockerfile.sandbox-min"]
for path in dockerfiles:
    text = path.read_text(encoding="utf-8")
    source = path.name
    if source == "Dockerfile.sandbox-all":
        check_dynamic_sdk_installers(text, source)
    try:
        scan_text, heredoc_ranges = mask_dockerfile_heredocs(text)
    except ValueError as error:
        fail(f"unsupported Dockerfile heredoc in {source}: {error}")
    for heredoc_start, heredoc_end in heredoc_ranges:
        heredoc_text = text[heredoc_start:heredoc_end]
        if re.search(
            r"\bnpm(?:\.cmd|\.exe)?\b|npm_config_ignore_scripts|"
            r"ignore-scripts|(?:[:@])latest\b",
            heredoc_text,
            flags=re.IGNORECASE,
        ):
            fail(f"npm exception syntax in Dockerfile heredoc is unsupported in {source}")
    if not re.search(
        r"^# syntax=docker/dockerfile:1\.7@sha256:[0-9a-f]{64}$",
        text,
        flags=re.MULTILINE,
    ):
        fail(f"digest-pinned Dockerfile frontend syntax missing in {source}")
    env_blocks = dockerfile_instruction_blocks(scan_text, "ENV")
    try:
        env_assignments = [
            assignment
            for _, _, block_text in env_blocks
            for assignment in dockerfile_env_assignments(block_text)
        ]
    except ValueError as error:
        fail(f"unsupported Dockerfile ENV syntax in {source}: {error}")

    npm_ignore_scripts_values: list[str] = []
    for key, value in env_assignments:
        normalized_key = key.lower()
        if INLINE_IGNORE_SCRIPTS_NAME in normalized_key and normalized_key != INLINE_IGNORE_SCRIPTS_NAME:
            fail(f"unsupported npm lifecycle-script key in ENV for {source}")
        if normalized_key != INLINE_IGNORE_SCRIPTS_NAME:
            continue
        normalized_value = value.lower()
        if normalized_value not in {"true", "false"}:
            fail(f"unsupported npm lifecycle-script default in ENV for {source}")
        npm_ignore_scripts_values.append(normalized_value)

    if not npm_ignore_scripts_values:
        fail(f"npm lifecycle-script default is not enabled in ENV for {source}")
    if any(value == "false" for value in npm_ignore_scripts_values):
        fail(f"npm lifecycle-script default is disabled in ENV for {source}")
    if npm_ignore_scripts_values[-1] != "true":
        fail(f"npm lifecycle-script default is not enabled in ENV for {source}")

    run_blocks = dockerfile_instruction_blocks(scan_text, "RUN")
    inline_false_offsets: list[int] = []
    selected_candidates: list[tuple[int, int, int, int, str]] = []
    for run_start, _, run_text in run_blocks:
        try:
            if has_global_ignore_scripts_false_mutation(run_text):
                fail(f"global npm ignore-scripts=false configuration is forbidden in {source}")
            false_offsets, candidates = inline_ignore_scripts_findings(run_text)
        except ValueError as error:
            fail(f"unsupported npm shell grammar in {source}: {error}")
        inline_false_offsets.extend(run_start + offset for offset in false_offsets)
        for assignment_offset, npm_offset, package_offset in candidates:
            selected_candidates.append(
                (
                    run_start + assignment_offset,
                    run_start + npm_offset,
                    run_start,
                    package_offset,
                    run_text,
                )
            )

    selected_install_start: int | None = None
    selected_install_command_start = -1
    selected_package_ranges: list[tuple[int, int]] = []
    npm_section = ""
    if source in {"Dockerfile.sandbox-all", "Dockerfile.sandbox-min"}:
        if len(inline_false_offsets) != 1:
            fail(
                f"{source} must contain exactly one inline npm_config_ignore_scripts=false assignment"
            )
        if len(selected_candidates) != 1:
            fail(f"selected npm installation exception is missing in {source}")
        (
            selected_install_start,
            selected_install_command_start,
            run_start,
            package_offset,
            run_text,
        ) = selected_candidates[0]
        if inline_false_offsets[0] != selected_install_start:
            fail(f"selected npm installation exception is not the only inline override in {source}")
        active_run_text = mask_shell_comments(run_text)
        if active_run_text != run_text or any(
            not line.strip() for line in run_text.splitlines()
        ):
            fail(f"selected npm installation uses unsupported comments or blank lines in {source}")
        if "npm config --global set ignore-scripts true" not in active_run_text:
            fail(f"selected npm installation section missing in {source}")
        npm_section = active_run_text
        try:
            selected_package_ranges = package_continuation_ranges(
                run_start, run_text, package_offset
            )
        except ValueError as error:
            fail(f"invalid selected npm package continuation in {source}: {error}")
        if not selected_package_ranges:
            fail(f"selected npm package continuation is missing in {source}")
    else:
        if inline_false_offsets:
            fail(
                f"sandbox-min must contain zero inline npm_config_ignore_scripts=false assignments in {source}"
            )
        if selected_candidates:
            fail(f"selected npm installation exception is not allowed in {source}")
    tag_scan_text = mask_shell_comments(scan_text)
    for floating_tag in re.finditer(
        r"(?:[:@])latest\b", tag_scan_text, flags=re.IGNORECASE
    ):
        in_selected_package = any(
            package_start <= floating_tag.start() < package_end
            for package_start, package_end in selected_package_ranges
        )
        if source not in {"Dockerfile.sandbox-all", "Dockerfile.sandbox-min"} or not in_selected_package:
            fail(f"floating package/image tag in {source}")
    if re.search(r"\bcurl\b[^\n|]*\|\s*(?:ba)?sh\b", text):
        fail(f"download-and-execute pipeline in {source}")
    if source in {"Dockerfile.sandbox-all", "Dockerfile.sandbox-min"}:
        active_run_blocks = [
            (run_start, run_end, mask_shell_comments(run_text))
            for run_start, run_end, run_text in run_blocks
        ]
        agentapi_run_blocks = [
            (run_start, run_end, run_text)
            for run_start, run_end, run_text in active_run_blocks
            if "https://api.github.com/repos/coder/agentapi/releases?per_page=100" in run_text
        ]
        if len(agentapi_run_blocks) != 1:
            fail(
                "Dockerfile.sandbox-min must contain exactly one active releases-list API fetch"
            )
        agentapi_run_start, agentapi_run_end, agentapi_run = agentapi_run_blocks[0]
        if (
            selected_install_start is not None
            and agentapi_run_start <= selected_install_start < agentapi_run_end
        ):
            fail(
                "agentapi resolution must remain separate from the selected npm "
                "OpenCode exception in Dockerfile.sandbox-min"
            )
        normalized_agentapi_run = re.sub(
            r"\\[ \t]*(?:\r\n|\n)", " ", agentapi_run
        )
        if re.search(
            r"\b(?:curl|wget)\b.*\|\s*(?:env\s+)?"
            r"(?:sh|bash|dash|ash|zsh|ksh|fish|pwsh|powershell)\b",
            normalized_agentapi_run,
            flags=re.IGNORECASE | re.DOTALL,
        ):
            fail("agentapi download-and-execute pipeline in Dockerfile.sandbox-min")
        if re.search(
            r"https://github\.com/coder/agentapi/releases/download|"
            r"browser_download_url",
            normalized_agentapi_run,
            flags=re.IGNORECASE,
        ):
            fail("unverified agentapi browser download URL in Dockerfile.sandbox-min")
        if "https://api.github.com/repos/coder/agentapi/releases/latest" in normalized_agentapi_run:
            fail("Dockerfile.sandbox-min must use the releases list API for agentapi")
        if re.search(
            r"^\s*ARG\s+(?:AGENTAPI|DOTNET|GRADLE)(?:[_A-Z0-9-]*)(?:=|\s|$)",
            tag_scan_text,
            flags=re.MULTILINE | re.IGNORECASE,
        ):
            fail(f"fixed tool build arguments are forbidden in {source}")
        for obsolete_agentapi_marker in (
            "agentapi_published_epoch",
            "agentapi_evaluation_epoch",
            "agentapi_quarantine_seconds",
            "fromdateiso8601",
        ):
            if obsolete_agentapi_marker in normalized_agentapi_run:
                fail(
                    "obsolete shell agentapi age-filtering logic remains in "
                    "Dockerfile.sandbox-min"
                )

        try:
            agentapi_command_segments = shell_command_segments_with_separators(
                mask_python_command_substitutions(normalized_agentapi_run)
            )
        except ValueError as error:
            fail(f"unsupported agentapi shell grammar in Dockerfile.sandbox-min: {error}")

        esac_segment_indexes = [
            index
            for index, (segment, _) in enumerate(agentapi_command_segments)
            if any(
                not token[3] and token[0].lower() == "esac" for token in segment
            )
        ]
        if len(esac_segment_indexes) != 1:
            fail("agentapi architecture case is not structurally bounded in Dockerfile.sandbox-min")
        esac_segment_index = esac_segment_indexes[0]
        if agentapi_command_segments[esac_segment_index][1] != "&&":
            fail("agentapi success path must start after the architecture case")

        success_path = agentapi_command_segments[esac_segment_index + 1 :]
        expected_separators: list[str | None] = [
            *(["&&"] * 5),
            "|",
            "&&",
            "&&",
            None,
        ]
        if len(success_path) != len(expected_separators) or [
            separator for _, separator in success_path
        ] != expected_separators:
            fail(
                "agentapi metadata, download, verification, installation, and cleanup "
                "must remain one bounded success path"
            )

        agentapi_stage_values = [
            [token[0] for token in segment if not token[3]]
            for segment, _ in success_path
        ]
        for stage_index, (segment, _) in enumerate(success_path):
            operators = [token[0] for token in segment if token[3]]
            expected_operators = ["<<<"] if stage_index == 2 else []
            if operators != expected_operators:
                fail(
                    "agentapi success path contains an unsupported shell operator "
                    "or unbounded metadata parsing"
                )

        prerequisite_packages: list[set[str]] = []
        for prior_run_start, _, prior_run_text in run_blocks:
            if prior_run_start >= agentapi_run_start:
                continue
            try:
                prior_segments = shell_command_segments(prior_run_text)
            except ValueError as error:
                fail(f"unsupported prerequisite shell grammar in Dockerfile.sandbox-min: {error}")
            for prior_segment in prior_segments:
                prior_values = [token[0] for token in prior_segment if not token[3]]
                if len(prior_values) >= 2 and [
                    value.lower() for value in prior_values[:2]
                ] == ["dnf", "install"]:
                    prerequisite_packages.append(set(prior_values[2:]))
        if not any(
            {"python3", "curl", "coreutils"}.issubset(packages)
            for packages in prerequisite_packages
        ):
            fail(
                "Dockerfile.sandbox-min must explicitly install python3, curl, and coreutils "
                "before the agentapi resolution"
            )

        def require_curl_invocation(
            values: list[str],
            expected_url: str,
            expected_headers: set[str],
            expected_output: str,
            label: str,
        ) -> None:
            """Validate one direct, pinned curl invocation in the success path."""

            if not values or values[0].lower() != "curl":
                fail(f"{label} agentapi curl invocation is not direct")

            for flag in ("--fail", "--location", "--retry-all-errors", "--tlsv1.2"):
                if values.count(flag) != 1:
                    fail(f"{label} agentapi curl invocation must contain exactly one {flag}")

            def option_value(option: str) -> str:
                positions = [index for index, value in enumerate(values) if value == option]
                if len(positions) != 1 or positions[0] + 1 >= len(values):
                    fail(f"{label} agentapi curl invocation has an invalid {option} option")
                return values[positions[0] + 1]

            if option_value("--proto") != "=https":
                fail(f"{label} agentapi curl invocation must allow only HTTPS")
            if option_value("--proto-redir") != "=https":
                fail(f"{label} agentapi curl redirects must remain HTTPS-only")
            for timeout_option in ("--retry", "--connect-timeout", "--max-time"):
                timeout_value = option_value(timeout_option)
                if re.fullmatch(r"[1-9][0-9]*", timeout_value) is None:
                    fail(f"{label} agentapi curl {timeout_option} must be a positive integer")

            header_values: list[str] = []
            header_indexes = [
                index for index, value in enumerate(values) if value == "--header"
            ]
            if len(header_indexes) != len(expected_headers):
                fail(f"{label} agentapi curl headers are incomplete")
            for header_index in header_indexes:
                if header_index + 1 >= len(values):
                    fail(f"{label} agentapi curl header has no value")
                header_values.append(values[header_index + 1])
            if set(header_values) != expected_headers:
                fail(f"{label} agentapi curl headers are not the required API headers")

            if values.count(expected_url) != 1:
                fail(f"{label} agentapi curl URL is not the required API endpoint")
            output_indexes = [
                index for index, value in enumerate(values) if value == "--output"
            ]
            if (
                len(output_indexes) != 1
                or output_indexes[0] + 1 >= len(values)
                or values[output_indexes[0] + 1] != expected_output
            ):
                fail(f"{label} agentapi curl output path is not bounded")

        require_curl_invocation(
            agentapi_stage_values[0],
            "https://api.github.com/repos/coder/agentapi/releases?per_page=100",
            {
                "Accept: application/vnd.github+json",
                "X-GitHub-Api-Version: 2022-11-28",
            },
            "/tmp/agentapi-releases.json",
            "releases-list",
        )
        require_curl_invocation(
            agentapi_stage_values[4],
            "https://api.github.com/repos/coder/agentapi/releases/assets/${agentapi_asset_id}",
            {
                "Accept: application/octet-stream",
                "X-GitHub-Api-Version: 2022-11-28",
            },
            "/tmp/agentapi",
            "asset",
        )

        if agentapi_stage_values[0][0] != "curl" or agentapi_stage_values[4][0] != "curl":
            fail("Dockerfile.sandbox-min must contain exactly two direct agentapi curl invocations")
        if sum(
            bool(values) and values[0].lower() == "curl"
            for values in agentapi_stage_values
        ) != 2:
            fail("Dockerfile.sandbox-min must contain exactly two direct agentapi curl invocations")

        expected_simple_stages = {
            1: ["agentapi_metadata=$(python3)"],
            3: ["agentapi_sha256=${agentapi_digest#sha256:}"],
            6: ["sha256sum", "--check", "--strict"],
            7: ["install", "-m", "0755", "/tmp/agentapi", "/usr/local/bin/agentapi"],
            8: ["rm", "-f", "/tmp/agentapi-releases.json", "/tmp/agentapi"],
        }
        for stage_index, expected_values in expected_simple_stages.items():
            if agentapi_stage_values[stage_index] != expected_values:
                fail(
                    f"agentapi success path stage {stage_index} is not the required "
                    "bounded prerequisite or transfer operation"
                )
        if agentapi_stage_values[2] != [
            "IFS=$\\t",
            "read",
            "-r",
            "agentapi_tag",
            "agentapi_asset_id",
            "agentapi_digest",
            "${agentapi_metadata}",
        ]:
            fail("agentapi Python metadata fields must be parsed with a bounded tab record")
        if agentapi_stage_values[5] != [
            "printf",
            "%s  %s\\n",
            "${agentapi_sha256}",
            "/tmp/agentapi",
        ]:
            fail("agentapi digest verification must use the downloaded temporary binary")

        python_selection_matches = list(
            re.finditer(
                r"agentapi_metadata=\"\$\(\s*python3\s+-c\s+'(?P<source>.*?)'\s+"
                r"/tmp/agentapi-releases\.json\s+\"\$\{agentapi_asset\}\"\s*\)\"",
                normalized_agentapi_run,
                flags=re.DOTALL,
            )
        )
        if len(python_selection_matches) != 1:
            fail(
                "Dockerfile.sandbox-min must use exactly one bounded Python agentapi "
                "metadata selection"
            )
        python_selection_source = python_selection_matches[0].group("source")
        for python_marker in (
            "import datetime, json, re, sys",
            "datetime.datetime.now(datetime.timezone.utc)",
            "datetime.timedelta(days=7)",
            "isinstance(release, dict)",
            "release.get(\"draft\") is False",
            "release.get(\"prerelease\") is False",
            "isinstance(release.get(\"tag_name\"), str)",
            "isinstance(release.get(\"published_at\"), str)",
            "datetime.datetime.fromisoformat",
            ".tzinfo is not None",
            "eligible.sort(key=lambda item: item[1], reverse=True)",
            "release = eligible[0][0] if eligible else sys.exit(\"No eligible agentapi release is at least 7 days old\")",
            "assets = release.get(\"assets\")",
            "isinstance(assets, list)",
            "len(matches) == 1",
            "asset.get(\"id\")",
            "asset.get(\"digest\")",
            "re.fullmatch(\"sha256:[0-9a-f]{64}\", digest)",
            "sys.exit(\"Selected agentapi release has no unique architecture asset\")",
            "sys.exit(\"Selected agentapi asset ID is missing or invalid\")",
            "sys.exit(\"Selected agentapi asset SHA-256 digest is missing or invalid\")",
            "print(release[\"tag_name\"], asset_id, digest, sep=\"\\t\")",
        ):
            require(
                python_selection_source,
                python_marker,
                "Dockerfile.sandbox-min Python selection",
            )
        if not re.search(
            r"\.replace\(\"Z\",\s*\"\+00:00\"\).*?"
            r"\.astimezone\(datetime\.timezone\.utc\)\s*<=\s*cutoff",
            python_selection_source,
        ):
            fail(
                "Dockerfile.sandbox-min Python selection must enforce a seven-day UTC age "
                "cutoff"
            )

        if not re.search(
            r"case\s+\"\$\{TARGETARCH\}\"\s+in.*?"
            r"amd64\)\s+agentapi_asset=\"agentapi-linux-amd64\".*?"
            r"arm64\)\s+agentapi_asset=\"agentapi-linux-arm64\".*?"
            r"\*\).*?exit\s+1",
            normalized_agentapi_run,
            flags=re.DOTALL,
        ):
            fail(
                "Dockerfile.sandbox-min must resolve both supported agentapi architectures"
            )
    if not re.search(r"@sha256:[0-9a-f]{64}", text):
        fail(f"digest-pinned base missing in {source}")
    for marker in (
        "ARG TARGETARCH",
        "amd64)",
        "arm64)",
        "USER podman",
        "scripts/entrypoint-sandbox.sh",
        "driver = \"vfs\"",
        "graphroot = \"/home/podman/.local/share/containers/storage\"",
        "netns = \"private\"",
        "default_rootless_network_cmd = \"pasta\"",
        "SANDBOX_REFRESH_WEEK",
        "org.agents-orchestrator.sandbox.refresh-week",
        "UV_EXCLUDE_NEWER=P7D",
        "UV_NO_BUILD=true",
        "npm_config_min_release_age=7",
        "npm_config_audit=true",
        "npm_config_fund=false",
        "npm_config_ignore_scripts=true",
        "SANDBOX_READY_TIMEOUT_SECONDS=30",
        "install_weak_deps=False",
        "gpgcheck=1",
        "repo_gpgcheck=1",
        "localpkg_gpgcheck=1",
    ):
        require(text, marker, source)
    require(text, 'ENTRYPOINT ["/usr/local/bin/entrypoint-sandbox.sh"]', source)
    if "docker-entrypoint.sh" in text:
        fail(f"legacy root entrypoint reference remains in {source}")
    if re.search(r"npm\s+config[^\n]*audit\s+false|--no-audit", text):
        fail(f"npm audit is disabled in {source}")
    npm_installs = list(re.finditer(r"\bnpm\s+install\b", tag_scan_text))
    for npm_install in npm_installs:
        in_selected_exception = source in {"Dockerfile.sandbox-all", "Dockerfile.sandbox-min"} and (
            npm_install.start() == selected_install_command_start
        )
        install_line_end = tag_scan_text.find("\n", npm_install.start())
        if install_line_end < 0:
            install_line_end = len(tag_scan_text)
        install_line = tag_scan_text[npm_install.start() : install_line_end]
        if in_selected_exception:
            if selected_install_start is None or selected_install_start >= npm_install.start():
                fail(f"selected npm installation does not explicitly enable lifecycle scripts in {source}")
        elif "--ignore-scripts" not in install_line:
            fail(f"npm lifecycle scripts are not disabled in {source}")
    if source in {"Dockerfile.sandbox-all", "Dockerfile.sandbox-min"}:
        require(npm_section, "npm config --global set ignore-scripts true", source)
    if re.search(r"netns\s*=\s*['\"]host['\"]", text):
        fail(f"nested Podman host network is the image default in {source}")
    if "residual risk" not in text or "publication-age control" not in text:
        fail(f"unsupported native quarantine coverage is not documented in {source}")

root_dockerfile_text = (root / "Dockerfile").read_text(encoding="utf-8")
if not re.search(
    r"^# syntax=docker/dockerfile:1\.7@sha256:[0-9a-f]{64}$",
    root_dockerfile_text,
    flags=re.MULTILINE,
):
    fail("root Dockerfile frontend syntax is not digest pinned")
if not re.search(
    r"^FROM docker\.io/library/golang:1\.25-bookworm@sha256:[0-9a-f]{64} AS build$",
    root_dockerfile_text,
    flags=re.MULTILINE,
):
    fail("primary Go builder is not digest pinned")
for marker in ("/usr/local/bin/docker", "exec podman", "external container runtime hosts are disabled"):
    require(root_dockerfile_text, marker, "Dockerfile")
for marker in (
    "COPY --chmod=0755 scripts/entrypoint-agents.sh /usr/local/bin/entrypoint-agents.sh",
    'ENTRYPOINT ["/usr/local/bin/entrypoint-agents.sh"]',
):
    require(root_dockerfile_text, marker, "Dockerfile")
if "docker-entrypoint.sh" in root_dockerfile_text:
    fail("legacy root entrypoint reference remains in Dockerfile")


compose_path = root / "docker-compose.yml"
compose_text = compose_path.read_text(encoding="utf-8")
for pattern, label in (
    (r"/var/run/docker\.sock|/run/docker\.sock|docker\.sock", "host runtime socket"),
    (r"\$HOME|\$\{HOME", "host HOME expansion"),
    (r"privileged\s*:\s*true", "privileged service"),
):
    if re.search(pattern, compose_text, flags=re.IGNORECASE):
        fail(f"{label} present in docker-compose.yml")

if re.search(r"^\s+(sandbox|sandbox-host):", compose_text, flags=re.MULTILINE):
    fail("a separate sandbox Compose service is not allowed")

try:
    import yaml  # type: ignore
except ImportError:
    fail("PyYAML is required for semantic Compose validation; status: UNVERIFIED")

try:
    document = yaml.safe_load(compose_text)
except yaml.YAMLError as error:
    fail(f"docker-compose.yml YAML parse failed; status: UNVERIFIED: {error}")

if not isinstance(document, dict) or not isinstance(document.get("services"), dict):
    fail("docker-compose.yml does not contain a services mapping")
services = document["services"]
if set(services) != {"orchestrator"}:
    fail(f"Compose must contain only the orchestrator service, got: {sorted(services)}")
orchestrator = services["orchestrator"]
if not isinstance(orchestrator, dict):
    fail("orchestrator service could not be parsed")
build = orchestrator.get("build")
if (
    not isinstance(build, dict)
    or build.get("context") != "."
    or build.get("dockerfile") != "Dockerfile"
):
    fail("orchestrator must build the control-plane image from Dockerfile")
if orchestrator.get("network_mode") != "bridge":
    fail("orchestrator must use bridge networking by default")
command = orchestrator.get("command")
if command != ["serve", "--addr", "${ORCHESTRATOR_ADDR:-0.0.0.0}:${PORT:-8080}"]:
    fail("orchestrator must start the control-plane daemon with the configured address")
if orchestrator.get("user") != "1000:1000":
    fail("orchestrator must run as the fixed non-root user 1000:1000")
if "userns_mode" in orchestrator:
    fail("orchestrator must not set userns_mode")
if orchestrator.get("read_only") is not True:
    fail("orchestrator root filesystem must be read-only")
if orchestrator.get("cap_drop") != ["ALL"]:
    fail("orchestrator must drop all capabilities")

expected_devices = ["/dev/fuse:/dev/fuse:rwm", "/dev/net/tun:/dev/net/tun:rwm"]
if orchestrator.get("devices") != expected_devices:
    fail(
        f"orchestrator devices must be {expected_devices!r}, "
        f"got: {orchestrator.get('devices')!r}"
    )

expected_capabilities = [
    "CHOWN",
    "DAC_OVERRIDE",
    "FOWNER",
    "SETGID",
    "SETUID",
    "SYS_PTRACE",
    "SYS_ADMIN",
    "NET_ADMIN",
    "MKNOD",
]
if orchestrator.get("cap_add") != expected_capabilities:
    fail(
        f"orchestrator capabilities must be {expected_capabilities!r}, "
        f"got: {orchestrator.get('cap_add')!r}"
    )

expected_security_options = [
    "no-new-privileges=false",
    "seccomp=unconfined",
    "label=disable",
    "systempaths=unconfined",
    "apparmor=unconfined",
]
if orchestrator.get("security_opt") != expected_security_options:
    fail(
        f"orchestrator security options must be {expected_security_options!r}, "
        f"got: {orchestrator.get('security_opt')!r}"
    )

if orchestrator.get("privileged") is True:
    fail("orchestrator must not run privileged")

expected_ports = [
    "127.0.0.1:${HOST_PORT:-8080}:${PORT:-8080}",
]
if orchestrator.get("ports") != expected_ports:
    fail(
        f"orchestrator port mappings must be {expected_ports!r}, "
        f"got: {orchestrator.get('ports')!r}"
    )

volumes = orchestrator.get("volumes")
if not isinstance(volumes, list):
    fail("orchestrator volumes could not be parsed")
mounts_by_target: dict[str, dict[str, object]] = {}
for mount in volumes:
    if not isinstance(mount, dict) or not isinstance(mount.get("target"), str):
        fail("orchestrator volumes must use structured mount entries")
    target = mount["target"]
    if target in mounts_by_target:
        fail(f"orchestrator has duplicate mount target: {target}")
    mounts_by_target[target] = mount

expected_targets = {"/workspace", "/data", "/home/podman/.local/share/containers"}
if set(mounts_by_target) != expected_targets:
    fail(
        "orchestrator workspace/data/Podman mounts are incomplete or unexpected: "
        f"{sorted(mounts_by_target)}"
    )

workspace_mount = mounts_by_target["/workspace"]
if workspace_mount.get("type") != "bind" or workspace_mount.get("source") != "${WORKSPACE:-.}":
    fail("orchestrator workspace mount must use the configured host workspace bind")
if workspace_mount.get("read_only") is not False:
    fail("orchestrator workspace mount must remain writable for session worktrees")
workspace_bind = workspace_mount.get("bind")
if not isinstance(workspace_bind, dict) or workspace_bind.get("create_host_path") is not True or workspace_bind.get("selinux") != "Z":
    fail("orchestrator workspace bind options are incomplete")

for target, source in (
    ("/data", "agents-data"),
    ("/home/podman/.local/share/containers", "podman-storage"),
):
    mount = mounts_by_target[target]
    if mount.get("type") != "volume" or mount.get("source") != source:
        fail(f"orchestrator persistent volume mount is incorrect for {target}")

environment = orchestrator.get("environment")
if not isinstance(environment, dict):
    fail("orchestrator environment could not be parsed")
expected_environment = {
    "ORCHESTRATOR_PORT": "${PORT:-8080}",
    "ORCHESTRATOR_ADDR": "${ORCHESTRATOR_ADDR:-0.0.0.0}",
    "ORCHESTRATOR_DATA_DIR": "/data",
}
for name, expected in expected_environment.items():
    if environment.get(name) != expected:
        fail(
            f"orchestrator environment {name} must be {expected!r}, "
            f"got {environment.get(name)!r}"
        )
for name in environment:
    if re.fullmatch(r"(?:AGENTAPI|SANDBOX)_[A-Z0-9_]+", name):
        fail(f"orchestrator environment contains sandbox-only variable {name}")
if re.search(r"\$\{(?:AGENTAPI|SANDBOX)_[A-Z0-9_]+", compose_text):
    fail("orchestrator Compose must not interpolate sandbox-only variables")

top_level_volumes = document.get("volumes")
if not isinstance(top_level_volumes, dict) or set(top_level_volumes) != {"agents-data", "podman-storage"}:
    fail("orchestrator Compose must declare only the agents-data and podman-storage volumes")

healthcheck = orchestrator.get("healthcheck")
expected_healthcheck = [
    "CMD-SHELL",
    "curl -fsS -o /dev/null http://127.0.0.1:${PORT:-8080}/api/v1/health",
]
if not isinstance(healthcheck, dict) or healthcheck.get("test") != expected_healthcheck:
    fail(
        "orchestrator healthcheck must use the exact loopback /api/v1/health "
        "CMD-SHELL probe"
    )
if "podman info" in " ".join(str(value) for value in healthcheck.values()):
    fail("orchestrator healthcheck must not invoke podman info")


agents_entrypoint_text = (root / "scripts/entrypoint-agents.sh").read_text(encoding="utf-8")
for marker in (
    "#!/bin/sh",
    "ORCHESTRATOR_DATA_DIR",
    "agents init --data-dir",
    "agents serve",
    'case "$1"',
    'exec agents',
):
    require(agents_entrypoint_text, marker, "scripts/entrypoint-agents.sh")
for forbidden in ("agentapi", "SANDBOX_RUNTIME", "SANDBOX_AGENT_ALLOWLIST"):
    if forbidden in agents_entrypoint_text:
        fail(f"control-plane entrypoint contains sandbox-only marker {forbidden!r}")
if re.search(r"\beval\b", agents_entrypoint_text):
    fail("control-plane entrypoint must not use eval")
if re.search(r"\b(?:sh|bash)\s+-c\b", agents_entrypoint_text):
    fail("control-plane entrypoint must not dispatch through a shell command string")

sandbox_entrypoint_text = (root / "scripts/entrypoint-sandbox.sh").read_text(encoding="utf-8")
for marker in (
    "#!/bin/sh",
    "coder-agentapi",
    "worktree-first",
    "SANDBOX_ALLOW_NON_GIT",
    "git-common-dir",
    "worktrees/*",
    "AGENTAPI_ALLOWED_ORIGINS",
    "--allowed-origins",
    "SSH_AUTH_SOCK",
    "DOCKER_HOST",
    "CONTAINER_HOST",
    "container runtime socket is present",
    "NoNewPrivs:",
    "CapEff:",
    "Seccomp:",
    "require_cgroup_limit",
    "SANDBOX_WORKSPACE_MAX_BYTES",
    "SANDBOX_STORAGE_MAX_BYTES",
    "XDG_CONFIG_HOME must be the read-only agent config mount",
    "SANDBOX_NETWORK_MODE",
    "SANDBOX_ALLOW_HOST_NETWORK",
    "AgentAPI host and container ports to match",
    "rootless",
    "agentapi server",
    '--port "${AGENTAPI_PORT:-3284}"',
    '--type "$AGENTAPI_TYPE"',
    "opencode|opencode-ai",
    "AGENTAPI_TYPE=opencode",
    "AGENT_BINARY=opencode",
    "SANDBOX_AGENT_ALLOWLIST",
    'case "$requested"',
    'command -v "$AGENT_BINARY"',
    "agentapi binary is not present in this image",
    "--port",
    '-- "$AGENT_BINARY" "$@"',
    "SANDBOX_READY_TIMEOUT_SECONDS",
    "/status",
    "trap ",
    "handle_signal",
    'wait "$child_pid"',
    'kill "-$signal"',
    "timeout --signal=TERM --kill-after=10s",
    "redact",
):
    require(sandbox_entrypoint_text, marker, "scripts/entrypoint-sandbox.sh")
if re.search(r"\beval\b", sandbox_entrypoint_text):
    fail("sandbox entrypoint must not use eval")
if re.search(r"\b(?:sh|bash)\s+-c\b", sandbox_entrypoint_text):
    fail("sandbox entrypoint must not dispatch through a shell command string")
for forbidden in ("agents serve", "ORCHESTRATOR_DATA_DIR"):
    if forbidden in sandbox_entrypoint_text:
        fail(f"sandbox entrypoint contains control-plane marker {forbidden!r}")

container_runner_text = (root / "internal/adapters/container/container.go").read_text(encoding="utf-8")
for marker in (
    "--init",
    '"--userns"',
    'SANDBOX_ALLOW_HOST_NETWORK=1',
    '"SANDBOX_AGENT_ALLOWLIST"',
    '"SANDBOX_READY_TIMEOUT_SECONDS"',
    'if r.networkMode == "host"',
    "must match container port",
):
    require(container_runner_text, marker, "internal/adapters/container/container.go")

dockerignore_text = (root / ".dockerignore").read_text(encoding="utf-8")
for marker in (
    ".npmrc",
    ".pypirc",
    ".cargo/credentials",
    ".kube",
    ".docker/config.json",
    ".config/containers/auth.json",
    "*.p12",
    "*.pfx",
):
    require(dockerignore_text, marker, ".dockerignore")

makefile_text = (root / "Makefile").read_text(encoding="utf-8")
for marker in ("sandbox-static:", "sandbox-build:", "sandbox-static"):
    require(makefile_text, marker, "Makefile")
if not re.search(r"^ci:.*sandbox-static", makefile_text, flags=re.MULTILINE):
    fail("Makefile ci target does not include sandbox-static")

# PyYAML semantic validation above is mandatory.  A Compose CLI is an
# additional normalization check when the host provides one; its absence is
# reported explicitly instead of being treated as full Compose verification.
compose_command: list[str] | None = None
if shutil.which("docker-compose"):
    compose_command = ["docker-compose"]
elif shutil.which("podman-compose"):
    compose_command = ["podman-compose"]
else:
    try:
        result = subprocess.run(
            ["docker", "compose", "version"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
    except OSError:
        result = None
    if result is not None and result.returncode == 0:
        compose_command = ["docker", "compose"]

if compose_command is not None:
    result = subprocess.run(
        [*compose_command, "-f", str(compose_path), "config", "--quiet"],
        cwd=root,
        check=False,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
    )
    if result.returncode != 0:
        fail(f"Compose config validation failed: {result.stderr.strip()}")
else:
    print("sandbox-static: Compose CLI unavailable; PyYAML semantic checks passed; Compose rendering status: UNVERIFIED")

if compose_command is not None:
    print("sandbox static checks: PASS")
else:
    print("sandbox static checks: PASS (PyYAML semantic validation; Compose CLI rendering UNVERIFIED)")
PY
