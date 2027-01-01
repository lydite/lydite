#!/usr/bin/env python3
"""Run the built lydite on a Gradle fixture and assert what it must answer.

usage: assert-gradle-fixture.py <fixture-dir> <lydite-binary>

The fixture is copied into a repository of its own, with a bare origin, and put
through four changes to its main branch: a tested function (the test and coverage
rows pass), an untested one (the tests pass and the coverage gates fail), a
failing assertion (the test row fails), and a test that never returns, which is
interrupted. After each run, no Gradle or Kotlin process may be left.

A Gradle daemon leads a session of its own, so it is outside the process group
lydite kills on cancel, and ends itself when it loses its client. Processes are
therefore given EXIT_GRACE to end, and every one still alive when lydite exits is
printed with its group and session.
"""

import json
import os
import shutil
import signal
import subprocess
import sys
import tempfile
import time

EXIT_GRACE = 30
# Long enough for a cold run to download Gradle, the plugins and the Android
# artifacts.
RUN_TIMEOUT = 1200

GRADLE_PROCESSES = (
    "org.gradle.launcher.daemon",
    "GradleWorkerMain",
    "GradleWrapperMain",
    "gradle-wrapper.jar",
    "KotlinCompileDaemon",
)

TESTED = """
fun double(n: Int): Int = n * 2
"""

TESTED_TEST = """package probe

import kotlin.test.Test
import kotlin.test.assertEquals

class DoubleTest {
    @Test
    fun `doubles`() {
        assertEquals(4, double(2))
    }
}
"""

UNTESTED = """
fun grade(n: Int): String {
    if (n > 90) return "a"
    if (n > 80) return "b"
    if (n > 70) return "c"
    if (n > 60) return "d"
    if (n > 50) return "e"
    return "f"
}
"""

HANGING_TEST = """package probe

import java.io.File
import kotlin.test.Test

class HangingTest {
    @Test
    fun `never returns`() {
        File("hanging").writeText("started")
        Thread.sleep(3_600_000)
    }
}
"""


def gradle_processes():
    """The live Gradle and Kotlin daemon processes, as {pid: description}."""
    found = {}
    for entry in os.listdir("/proc"):
        if not entry.isdigit():
            continue
        try:
            with open(f"/proc/{entry}/cmdline", "rb") as fh:
                cmdline = fh.read().decode(errors="replace").replace("\0", " ")
            marker = next((m for m in GRADLE_PROCESSES if m in cmdline), None)
            if marker is None:
                continue
            pid = int(entry)
            found[pid] = f"pid {pid} pgid {os.getpgid(pid)} sid {os.getsid(pid)}: {marker}"
        except (FileNotFoundError, ProcessLookupError):
            continue
    return found


def assert_nothing_left(before, state):
    def left():
        return {p: d for p, d in gradle_processes().items() if p not in before}

    remaining = left()
    for description in remaining.values():
        print(f"{state}: alive when lydite exited: {description}")
    started = time.monotonic()
    deadline = started + EXIT_GRACE
    while remaining and time.monotonic() < deadline:
        time.sleep(0.2)
        remaining = left()
    if remaining:
        sys.exit(f"{state}: still running {EXIT_GRACE}s after lydite exited: {list(remaining.values())}")
    print(f"{state}: no Gradle or Kotlin process left after {time.monotonic() - started:.1f}s")


def git(repo, *args):
    subprocess.run(
        ["git", "-C", repo, "-c", "user.name=ci", "-c", "user.email=ci@lydite.invalid", *args],
        check=True,
    )


def command(lydite, repo):
    return [lydite, "test", "--dir", repo, "--gate-coverage", "--json"]


def run(lydite, repo, state):
    before = gradle_processes()
    done = subprocess.run(command(lydite, repo), capture_output=True, text=True, timeout=RUN_TIMEOUT)
    print(f"--- {state}: exit {done.returncode}\n{done.stdout}\n{done.stderr}", flush=True)
    assert_nothing_left(before, state)
    rows = {row["label"]: row for row in json.loads(done.stdout)["rows"]}
    return done.returncode, rows


def expect(state, rows, label, status):
    got = rows.get(label, {}).get("status")
    if got != status:
        sys.exit(f"{state}: row {label} is {got}, want {status}; rows: {sorted(rows)}")


def interrupted(lydite, repo, marker):
    state = "interrupted"
    before = gradle_processes()
    with tempfile.TemporaryFile("w+") as out:
        proc = subprocess.Popen(command(lydite, repo), stdout=out, stderr=subprocess.STDOUT)
        deadline = time.monotonic() + RUN_TIMEOUT
        while not os.path.exists(marker):
            if proc.poll() is not None or time.monotonic() > deadline:
                proc.kill()
                out.seek(0)
                sys.exit(f"{state}: the hanging test never started:\n{out.read()}")
            time.sleep(0.5)
        running = {p: d for p, d in gradle_processes().items() if p not in before}
        for description in running.values():
            print(f"{state}: running: {description} (lydite's group is {os.getpgid(proc.pid)})")
        if not running:
            sys.exit(f"{state}: no Gradle process is visible while a test runs, so none can be asserted gone")
        proc.send_signal(signal.SIGINT)
        code = proc.wait(timeout=60)
        out.seek(0)
        print(f"--- {state}: exit {code}\n{out.read()}", flush=True)
    assert_nothing_left(before, state)
    if code == 0:
        sys.exit(f"{state}: an interrupted run exited 0")


def main(fixture, lydite):
    lydite = os.path.abspath(lydite)
    with tempfile.TemporaryDirectory() as tmp:
        repo, origin = os.path.join(tmp, "repo"), os.path.join(tmp, "origin.git")
        shutil.copytree(fixture, repo, ignore=shutil.ignore_patterns("build", ".gradle", ".kotlin"))
        module = "app" if os.path.isdir(os.path.join(repo, "app")) else "."
        source = os.path.join(repo, module, "src/main/kotlin/probe/Calculator.kt")
        tests = os.path.join(repo, module, "src/test/kotlin/probe")
        name = os.path.basename(os.path.normpath(fixture))

        subprocess.run(["git", "init", "--quiet", "--bare", "--initial-branch=main", origin], check=True)
        git(repo, "init", "--quiet", "--initial-branch=main")
        git(repo, "add", "-A")
        git(repo, "commit", "--quiet", "-m", "base")
        git(repo, "remote", "add", "origin", origin)
        git(repo, "push", "--quiet", "origin", "main")

        git(repo, "switch", "--quiet", "-c", "tested")
        with open(source, "a", encoding="utf-8") as fh:
            fh.write(TESTED)
        with open(os.path.join(tests, "DoubleTest.kt"), "w", encoding="utf-8") as fh:
            fh.write(TESTED_TEST)
        git(repo, "add", "-A")
        git(repo, "commit", "--quiet", "-m", "tested")
        code, rows = run(lydite, repo, "tested")
        for label in (f"test({name})", f"coverage({name})", f"patch({name})"):
            expect("tested", rows, label, "pass")
        if code != 0:
            sys.exit(f"tested: exit {code}, want 0")

        git(repo, "switch", "--quiet", "-c", "untested", "main")
        with open(source, "a", encoding="utf-8") as fh:
            fh.write(UNTESTED)
        git(repo, "commit", "--quiet", "-am", "untested")
        code, rows = run(lydite, repo, "untested")
        expect("untested", rows, f"test({name})", "pass")
        expect("untested", rows, f"coverage({name})", "fail")
        expect("untested", rows, f"patch({name})", "fail")
        if code != 1:
            sys.exit(f"untested: exit {code}, want 1")

        git(repo, "switch", "--quiet", "-c", "failing", "main")
        with open(source, encoding="utf-8") as fh:
            text = fh.read()
        with open(source, "w", encoding="utf-8") as fh:
            fh.write(text.replace('"not positive"', '"negative"'))
        git(repo, "commit", "--quiet", "-am", "failing")
        code, rows = run(lydite, repo, "failing")
        expect("failing", rows, f"test({name})", "fail")
        if code != 1:
            sys.exit(f"failing: exit {code}, want 1")

        git(repo, "switch", "--quiet", "-c", "hanging", "main")
        with open(os.path.join(tests, "HangingTest.kt"), "w", encoding="utf-8") as fh:
            fh.write(HANGING_TEST)
        git(repo, "add", "-A")
        git(repo, "commit", "--quiet", "-m", "hanging")
        interrupted(lydite, repo, os.path.join(repo, module, "hanging"))


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    main(sys.argv[1], sys.argv[2])
