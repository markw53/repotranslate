"""Test-log parsers for programmatic-oracle environments.

Single source of truth for the parser library used by bughunt / repotranslate
verifiers. Ported from SWE-rebench-V2.

Each parser takes a single ``str`` (the combined stdout+stderr of the test
run) and returns a ``dict[str, str]`` mapping test id -> status, where status
is one of the ``TestStatus`` enum values.

Parsers cover 12 families:

  * pytest (``parse_log_pytest``)
  * jest   (``parse_log_jest``)
  * vitest (``parse_log_vitest``)
  * gotest (``parse_log_gotest`` -- with ``parse_log_go`` as quiet alias)
  * cargo  (``parse_log_cargo``)
  * googletest (``parse_log_googletest``)
  * cpp / CTest (``parse_log_cpp``)
  * bash / TAP (``parse_log_bash``)
  * junit XML (``parse_log_junit``) -- structured XML + regex fallback,
    worst-status-merge across same testname.
  * java auto-detect (``parse_log_java_auto``)
  * csharp / dotnet test / xunit (``parse_log_csharp``)
  * maven (``parse_log_maven``)

Also exposes:

  * ``PARSERS``: dict mapping name -> parser callable.
  * ``get_parser(name)``: return the parser callable for the given name,
    falling back to ``parse_log_pytest``.
  * ``_strip_noise``: ANSI + C0 control-character cleanup (export so unit
    tests can exercise it directly).

CLI ``main()`` matches the legacy heredoc interface so already-deployed
test.sh files keep working unchanged:

    python3 /tests/log_parsers.py STDOUT_LOG STDERR_LOG OUTPUT_JSON [CONFIG_JSON]
"""

from __future__ import annotations

import json
import re
import sys
import xml.etree.ElementTree as ET
from enum import Enum
from pathlib import Path


class TestStatus(str, Enum):
    PASSED = "PASSED"
    FAILED = "FAILED"
    SKIPPED = "SKIPPED"
    ERROR = "ERROR"


# Prevent pytest from auto-collecting TestStatus as a test class (it's a
# str-Enum, not a test container). The attribute is read by pytest's
# collector during discovery.
TestStatus.__test__ = False  # type: ignore[attr-defined]


# ---------------------------------------------------------------------------
# noise stripping
# ---------------------------------------------------------------------------

# ANSI escape sequences (CSI, OSC, etc.) -- strip before regex matching so a
# colorized "PASSED" doesn't slip past anchored patterns.
_ANSI_RE = re.compile(r"\x1B(?:[@-Z\\-_]|\[[0-?]*[ -/]*[@-~])")
# C0 control characters except \t (\x09), \n (\x0a), \r (\x0d).
_C0_RE = re.compile(r"[\x00-\x08\x0b\x0c\x0e-\x1f]")


def _strip_noise(text: str) -> str:
    """Remove ANSI escape sequences and C0 control chars (keep \t \n \r)."""
    if not text:
        return text
    cleaned = _ANSI_RE.sub("", text)
    cleaned = _C0_RE.sub("", cleaned)
    return cleaned


# ---------------------------------------------------------------------------
# pytest
# ---------------------------------------------------------------------------

_PYTEST_NAME_FIRST = re.compile(
    r"^(?P<name>\S+::\S+)\s+(?P<status>PASSED|FAILED|SKIPPED|ERROR|XPASS|XFAIL)\b"
)
_PYTEST_STATUS_FIRST_PREFIXES = (
    TestStatus.PASSED.value,
    TestStatus.FAILED.value,
    TestStatus.SKIPPED.value,
    TestStatus.ERROR.value,
    "XPASS",
    "XFAIL",
)
_PYTEST_STATUS_FIRST = re.compile(
    r"^(?P<status>PASSED|FAILED|SKIPPED|ERROR|XPASS|XFAIL)\s+(?P<name>\S+::\S+)"
)
_PYTEST_XDIST = re.compile(
    r"\[gw\d+\][^\n]*?(?P<status>PASSED|FAILED|SKIPPED|ERROR|XPASS|XFAIL)\s+(?P<name>\S+::\S+)"
)

_PYTEST_STATUS_NORMALIZE = {
    "PASSED": TestStatus.PASSED.value,
    "FAILED": TestStatus.FAILED.value,
    "SKIPPED": TestStatus.SKIPPED.value,
    "ERROR": TestStatus.ERROR.value,
    "XPASS": TestStatus.PASSED.value,
    "XFAIL": TestStatus.SKIPPED.value,
}


def parse_log_pytest(log: str) -> dict[str, str]:
    """Parse pytest verbose output. Handles xdist [gw0] prefixes."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        stripped = line.strip()
        if not stripped:
            continue
        # xdist worker prefix: scan anywhere on the line.
        m = _PYTEST_XDIST.search(stripped)
        if m:
            out[m.group("name")] = _PYTEST_STATUS_NORMALIZE[m.group("status")]
            continue
        # name first: tests/x.py::test_a PASSED
        m = _PYTEST_NAME_FIRST.match(stripped)
        if m:
            out[m.group("name")] = _PYTEST_STATUS_NORMALIZE[m.group("status")]
            continue
        # status first: PASSED tests/x.py::test_a
        if any(stripped.startswith(p) for p in _PYTEST_STATUS_FIRST_PREFIXES):
            if stripped.startswith(TestStatus.FAILED.value):
                m = _PYTEST_STATUS_FIRST.match(stripped)
                if m:
                    out[m.group("name")] = _PYTEST_STATUS_NORMALIZE[m.group("status")]
                    continue
            m = _PYTEST_STATUS_FIRST.match(stripped)
            if m:
                out[m.group("name")] = _PYTEST_STATUS_NORMALIZE[m.group("status")]
                continue
    return out


# ---------------------------------------------------------------------------
# jest / vitest
# ---------------------------------------------------------------------------

# Jest verbose: "  ✓ test name (5 ms)" / "  ✕ test name (3 ms)" / "  ○ skipped"
# Failure glyphs: ✕ (U+2715), × (U+00D7), ✗ (U+2717). Pass: ✓ (U+2713). Skip: ○ (U+25CB).
_JEST_LINE = re.compile(
    r"^\s*(?P<sym>[✓✕✗×○])\s+(?P<name>.+?)"
    r"(?:\s+\(\s*\d+(?:\.\d+)?\s*m?s\s*\))?\s*$"
)
_JEST_STATUS = {
    "✓": TestStatus.PASSED.value,  # ✓
    "✕": TestStatus.FAILED.value,  # ✕
    "✗": TestStatus.FAILED.value,  # ✗
    "×": TestStatus.FAILED.value,  # ×
    "○": TestStatus.SKIPPED.value,  # ○
}


def parse_log_jest(log: str) -> dict[str, str]:
    """Parse jest verbose output. Status glyphs ✓ ✕ ✗ ○."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _JEST_LINE.match(line)
        if not m:
            continue
        name = m.group("name").strip()
        if not name:
            continue
        out[name] = _JEST_STATUS.get(m.group("sym"), TestStatus.FAILED.value)
    return out


# Vitest mirrors jest glyphs but emits hierarchical names like
# ``src/foo.test.ts > suite > test_a 5ms`` (no parentheses around the duration).
_VITEST_LINE = re.compile(
    r"^\s*(?P<sym>[✓✕✗×○])\s+(?P<name>.+?)(?:\s+\d+(?:\.\d+)?\s*m?s)?\s*$"
)


def parse_log_vitest(log: str) -> dict[str, str]:
    """Parse vitest output. Hierarchical names: ``src/foo > skipped test``."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _VITEST_LINE.match(line)
        if not m:
            continue
        name = m.group("name").strip()
        if not name:
            continue
        out[name] = _JEST_STATUS.get(m.group("sym"), TestStatus.FAILED.value)
    return out


# ---------------------------------------------------------------------------
# gotest
# ---------------------------------------------------------------------------

_GO_TEST_LINE = re.compile(r"^\s*---\s+(?P<status>PASS|FAIL|SKIP):\s+(?P<name>\S+)")
_GO_STATUS = {
    "PASS": TestStatus.PASSED.value,
    "FAIL": TestStatus.FAILED.value,
    "SKIP": TestStatus.SKIPPED.value,
}


def parse_log_gotest(log: str) -> dict[str, str]:
    """Parse `go test -v` output. Subtests via TestX/sub land too."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _GO_TEST_LINE.match(line)
        if not m:
            continue
        out[m.group("name")] = _GO_STATUS[m.group("status")]
    return out


# ---------------------------------------------------------------------------
# cargo
# ---------------------------------------------------------------------------

_CARGO_LINE = re.compile(
    r"^test\s+(?P<name>[\w:]+)\s+\.\.\.\s+(?P<status>ok|FAILED|ignored)\s*$"
)
_CARGO_STATUS = {
    "ok": TestStatus.PASSED.value,
    "FAILED": TestStatus.FAILED.value,
    "ignored": TestStatus.SKIPPED.value,
}


def parse_log_cargo(log: str) -> dict[str, str]:
    """Parse `cargo test` output."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _CARGO_LINE.match(line.strip())
        if not m:
            continue
        out[m.group("name")] = _CARGO_STATUS[m.group("status")]
    return out


# ---------------------------------------------------------------------------
# googletest (gtest)
# ---------------------------------------------------------------------------

_GTEST_OK = re.compile(r"^\[\s+OK\s+\]\s+(?P<name>\S+)")
_GTEST_FAIL = re.compile(r"^\[\s+FAILED\s+\]\s+(?P<name>\S+)")
_GTEST_SKIP = re.compile(r"^\[\s+SKIPPED\s+\]\s+(?P<name>\S+)")


def parse_log_googletest(log: str) -> dict[str, str]:
    """Parse Google Test output: ``[       OK ] Suite.Test (1 ms)``."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        s = line.strip()
        m = _GTEST_OK.match(s)
        if m:
            out[m.group("name")] = TestStatus.PASSED.value
            continue
        m = _GTEST_FAIL.match(s)
        if m:
            # gtest emits a [FAILED] line for both per-test failure AND a final
            # rollup. Don't overwrite a previous PASSED with FAILED unless we
            # haven't seen this test yet -- but per-test FAILED *should* win
            # over an earlier OK in pathological re-run cases. Last-wins.
            out[m.group("name")] = TestStatus.FAILED.value
            continue
        m = _GTEST_SKIP.match(s)
        if m:
            out[m.group("name")] = TestStatus.SKIPPED.value
    return out


# ---------------------------------------------------------------------------
# cpp / CTest
# ---------------------------------------------------------------------------

# CTest summary line:
#   1/3 Test #1: TestName ......................   Passed    0.01 sec
_CTEST_LINE = re.compile(
    r"^\s*\d+/\d+\s+Test\s+#\d+:\s+(?P<name>\S+)\s+\.+\s+(?P<status>Passed|Failed|Skipped|Timeout|\*\*\*Failed)\b"
)
_CTEST_STATUS = {
    "Passed": TestStatus.PASSED.value,
    "Failed": TestStatus.FAILED.value,
    "***Failed": TestStatus.FAILED.value,
    "Timeout": TestStatus.FAILED.value,
    "Skipped": TestStatus.SKIPPED.value,
}


def parse_log_cpp(log: str) -> dict[str, str]:
    """Parse CTest summary output."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _CTEST_LINE.match(line)
        if not m:
            continue
        out[m.group("name")] = _CTEST_STATUS.get(
            m.group("status"), TestStatus.FAILED.value
        )
    return out


# ---------------------------------------------------------------------------
# bash / TAP
# ---------------------------------------------------------------------------

# Automake-style: PASS: foo, FAIL: bar, SKIP: baz, XFAIL: ..., ERROR: ...
_BASH_AM = re.compile(r"^(?P<status>PASS|FAIL|SKIP|XFAIL|XPASS|ERROR):\s+(?P<name>\S+)")
# TAP: ok 1 - description / not ok 2 - description
_BASH_TAP_OK = re.compile(r"^ok\s+\d+(?:\s+-)?\s+(?P<name>.+?)(?:\s+#.*)?$")
_BASH_TAP_NOT = re.compile(r"^not ok\s+\d+(?:\s+-)?\s+(?P<name>.+?)(?:\s+#.*)?$")

_BASH_AM_STATUS = {
    "PASS": TestStatus.PASSED.value,
    "FAIL": TestStatus.FAILED.value,
    "SKIP": TestStatus.SKIPPED.value,
    "XFAIL": TestStatus.SKIPPED.value,
    "XPASS": TestStatus.PASSED.value,
    "ERROR": TestStatus.ERROR.value,
}


def parse_log_bash(log: str) -> dict[str, str]:
    """Parse bash test output (Automake PASS:/FAIL:/SKIP: + TAP ok/not ok)."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        s = line.strip()
        m = _BASH_AM.match(s)
        if m:
            out[m.group("name")] = _BASH_AM_STATUS[m.group("status")]
            continue
        m = _BASH_TAP_OK.match(s)
        if m:
            name = m.group("name").strip()
            if name:
                out[name] = TestStatus.PASSED.value
            continue
        m = _BASH_TAP_NOT.match(s)
        if m:
            name = m.group("name").strip()
            if name:
                out[name] = TestStatus.FAILED.value
            continue
    return out


# ---------------------------------------------------------------------------
# JUnit XML
# ---------------------------------------------------------------------------

# Worst-status order: ERROR > FAILED > SKIPPED > PASSED.
_STATUS_RANK = {
    TestStatus.PASSED.value: 0,
    TestStatus.SKIPPED.value: 1,
    TestStatus.FAILED.value: 2,
    TestStatus.ERROR.value: 3,
}


def _merge_worst(out: dict[str, str], name: str, status: str) -> None:
    prev = out.get(name)
    if prev is None or _STATUS_RANK[status] > _STATUS_RANK[prev]:
        out[name] = status


_JUNIT_TESTSUITE_BLOCK = re.compile(
    r"<testsuite[^>]*>.*?</testsuite>",
    re.DOTALL,
)
_JUNIT_TESTCASE_BLOCK = re.compile(
    r"<testcase(?P<attrs>[^/>]*?)(?:/>|>(?P<body>.*?)</testcase>)",
    re.DOTALL,
)
_JUNIT_ATTR_NAME = re.compile(r'\bname\s*=\s*(?:"(?P<v>[^"]*)"|\'(?P<v2>[^\']*)\')')
_JUNIT_ATTR_CLASS = re.compile(
    r'\bclassname\s*=\s*(?:"(?P<v>[^"]*)"|\'(?P<v2>[^\']*)\')'
)


def _junit_status_from_body(body: str) -> str:
    """Classify a <testcase>'s inner body. flakyFailure counts as PASSED."""
    if not body:
        return TestStatus.PASSED.value
    # flakyFailure -> the test ultimately passed (after retries).
    if re.search(r"<flakyFailure\b", body):
        return TestStatus.PASSED.value
    if re.search(r"<error\b", body):
        return TestStatus.ERROR.value
    if re.search(r"<failure\b", body):
        return TestStatus.FAILED.value
    if re.search(r"<skipped\b", body):
        return TestStatus.SKIPPED.value
    return TestStatus.PASSED.value


def _junit_test_name(classname: str | None, name: str | None) -> str:
    classname = (classname or "").strip()
    name = (name or "").strip()
    if classname and name:
        return f"{classname}.{name}"
    return name or classname or ""


def _parse_junit_xml_structured(text: str) -> dict[str, str]:
    """Parse JUnit XML using ElementTree. Returns {} on parse failure."""
    out: dict[str, str] = {}
    try:
        root = ET.fromstring(text)
    except ET.ParseError:
        return {}
    suites = [root] if root.tag == "testsuite" else list(root.iter("testsuite"))
    for suite in suites:
        for testcase in suite.iter("testcase"):
            classname = testcase.get("classname")
            name = testcase.get("name")
            full = _junit_test_name(classname, name)
            if not full:
                continue
            status = TestStatus.PASSED.value
            saw_flaky = False
            for child in testcase:
                tag = child.tag.split("}", 1)[-1]  # strip namespace
                if tag == "flakyFailure":
                    saw_flaky = True
                    break
                if tag == "error":
                    status = TestStatus.ERROR.value
                    break
                if tag == "failure":
                    status = TestStatus.FAILED.value
                elif tag == "skipped" and status == TestStatus.PASSED.value:
                    status = TestStatus.SKIPPED.value
            if saw_flaky:
                status = TestStatus.PASSED.value
            _merge_worst(out, full, status)
    return out


def _parse_junit_xml_regex(text: str) -> dict[str, str]:
    """Regex-based fallback when test tools emit partial XML on crash.

    Worst-status-merge across testname collisions. ``attrs`` are the named
    capture groups from ``_JUNIT_TESTCASE_BLOCK``: a non-greedy attribute
    capture and a non-greedy body capture.
    """
    out: dict[str, str] = {}
    fragments = _JUNIT_TESTSUITE_BLOCK.findall(text)
    if not fragments:
        fragments = [text]
    for fragment in fragments:
        for case in _JUNIT_TESTCASE_BLOCK.finditer(fragment):
            attrs = case.group("attrs") or ""
            body = case.group("body") or ""
            name_m = _JUNIT_ATTR_NAME.search(attrs)
            class_m = _JUNIT_ATTR_CLASS.search(attrs)
            full = _junit_test_name(
                (class_m.group("v") or class_m.group("v2")) if class_m else None,
                (name_m.group("v") or name_m.group("v2")) if name_m else None,
            )
            if not full:
                continue
            status = _junit_status_from_body(body)
            _merge_worst(out, full, status)
    return out


def parse_log_junit(log: str) -> dict[str, str]:
    """Parse JUnit XML; structured first, regex fallback on parse error."""
    cleaned = _strip_noise(log)
    structured = _parse_junit_xml_structured(cleaned)
    if structured:
        return structured
    # Regex fallback only over fragments NOT covered by structured parse.
    return _parse_junit_xml_regex(cleaned)


# ---------------------------------------------------------------------------
# csharp / dotnet test / xunit
# ---------------------------------------------------------------------------

# `dotnet test` verbose:
#   Passed  Foo.Bar [< 1 ms]
#   Failed  Foo.Baz [5 ms]
#   Skipped Foo.Qux [1 ms]
_CSHARP_DOTNET = re.compile(
    r"^\s*(?P<status>Passed|Failed|Skipped)\s+(?P<name>\S+(?:\.\S+)*)"
    r"(?:\s+\[[^\]]*\])?"
)
# xunit console: "    [PASS] TestClass.Method" / "    [FAIL] ..."
_CSHARP_XUNIT = re.compile(r"^\s*\[(?P<status>PASS|FAIL|SKIP)\]\s+(?P<name>\S+)")
_CSHARP_DOTNET_STATUS = {
    "Passed": TestStatus.PASSED.value,
    "Failed": TestStatus.FAILED.value,
    "Skipped": TestStatus.SKIPPED.value,
}
_CSHARP_XUNIT_STATUS = {
    "PASS": TestStatus.PASSED.value,
    "FAIL": TestStatus.FAILED.value,
    "SKIP": TestStatus.SKIPPED.value,
}


def parse_log_csharp(log: str) -> dict[str, str]:
    """Parse `dotnet test` and xunit console output.

    Examples:
        ``Passed  TestClass.Method [< 1 ms]``
        ``[FAIL] TestClass.Method``
    """
    log = _strip_noise(log)
    out: dict[str, str] = {}
    for line in log.splitlines():
        m = _CSHARP_DOTNET.match(line)
        if m:
            out[m.group("name")] = _CSHARP_DOTNET_STATUS[m.group("status")]
            continue
        m = _CSHARP_XUNIT.match(line)
        if m:
            out[m.group("name")] = _CSHARP_XUNIT_STATUS[m.group("status")]
    return out


# ---------------------------------------------------------------------------
# maven
# ---------------------------------------------------------------------------

# Maven scoped invocation: capture the test selector from the command line,
# then attribute the [INFO] BUILD SUCCESS / FAILURE that follows it.
#
# Example transcript:
#   + mvn test -Dtest=Foo#bar
#   ...
#   [INFO] BUILD SUCCESS
_MAVEN_INVOCATION = re.compile(r"mvn\b[^\n]*-Dtest=(?P<selector>[A-Za-z0-9_$.#,*+-]+)")
_MAVEN_BUILD = re.compile(r"^\[INFO\]\s+BUILD\s+(?P<status>SUCCESS|FAILURE)\b")


def parse_log_maven(log: str) -> dict[str, str]:
    """Parse maven `mvn test -Dtest=...` invocations + BUILD SUCCESS/FAILURE."""
    log = _strip_noise(log)
    out: dict[str, str] = {}
    pending: list[str] = []
    for line in log.splitlines():
        m = _MAVEN_INVOCATION.search(line)
        if m:
            for sel in m.group("selector").split(","):
                sel = sel.strip()
                if sel:
                    pending.append(sel)
            continue
        m = _MAVEN_BUILD.match(line.strip())
        if m and pending:
            status = (
                TestStatus.PASSED.value
                if m.group("status") == "SUCCESS"
                else TestStatus.FAILED.value
            )
            for sel in pending:
                out[sel] = status
            pending = []
    return out


# ---------------------------------------------------------------------------
# java auto-detect
# ---------------------------------------------------------------------------


def parse_log_java_auto(log: str) -> dict[str, str]:
    """Auto-detect java framework (junit XML vs maven) and dispatch.

    Tries JUnit XML first; if any results, returns those. Otherwise falls
    back to maven build-status parsing.
    """
    junit = parse_log_junit(log)
    if junit:
        return junit
    return parse_log_maven(log)


# ---------------------------------------------------------------------------
# registry
# ---------------------------------------------------------------------------

PARSERS: dict[str, "object"] = {
    "parse_log_pytest": parse_log_pytest,
    "parse_log_csharp": parse_log_csharp,
    "parse_log_jest": parse_log_jest,
    "parse_log_vitest": parse_log_vitest,
    "parse_log_maven": parse_log_maven,
    "parse_log_junit": parse_log_junit,
    "parse_log_java_auto": parse_log_java_auto,
    "parse_log_gotest": parse_log_gotest,
    # Quiet alias: legacy tasks shipped before the rename used parse_log_go.
    "parse_log_go": parse_log_gotest,
    "parse_log_cargo": parse_log_cargo,
    "parse_log_googletest": parse_log_googletest,
    "parse_log_cpp": parse_log_cpp,
    "parse_log_bash": parse_log_bash,
}


def get_parser(name: str | None):
    """Return parser callable by name; default to parse_log_pytest."""
    if not name:
        return parse_log_pytest
    return PARSERS.get(name, parse_log_pytest)


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------


def main() -> None:
    if len(sys.argv) < 4:
        print(
            "usage: log_parsers <stdout_log> <stderr_log> <output_json> [config_json]",
            file=sys.stderr,
        )
        sys.exit(2)
    stdout_log, stderr_log, output_path = sys.argv[1:4]
    config_path = sys.argv[4] if len(sys.argv) > 4 else None

    parser_name = "parse_log_pytest"
    if config_path and Path(config_path).is_file():
        try:
            cfg = json.loads(Path(config_path).read_text())
            parser_name = cfg.get("log_parser") or parser_name
        except json.JSONDecodeError:
            pass

    parser = get_parser(parser_name)
    combined = ""
    for path in (stdout_log, stderr_log):
        if path and Path(path).is_file():
            combined += Path(path).read_text(errors="replace") + "\n"
    results = parser(combined)
    tests = [{"name": name, "status": status} for name, status in results.items()]
    Path(output_path).write_text(json.dumps({"tests": tests}, indent=2))


if __name__ == "__main__":
    main()
