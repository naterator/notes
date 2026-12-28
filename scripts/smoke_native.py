"""Exercise a native binary against a temporary Git remote and, on Unix, a PTY."""

from __future__ import annotations

import json
import os
import re
import subprocess
import sys
import tempfile
import time
from pathlib import Path

HAS_PTY = os.name == "posix"

if HAS_PTY:
    import errno
    import fcntl
    import pty
    import select
    import signal
    import struct
    import termios

SETTINGS_HOME = "Settings · Esc close".encode()


def focus_markers(label: str) -> tuple[bytes, ...]:
    # Match the opening brace because an editor title may have a status suffix.
    # Published verification also accepts tags recorded before the marker changed.
    return ("{" + label).encode(), f"> {label}".encode(), f"{label} [FOCUS]".encode()


def has_marker(output: bytes | bytearray, marker: bytes | tuple[bytes, ...]) -> bool:
    if isinstance(marker, bytes):
        return marker in output
    return any(option in output for option in marker)


def terminal_output(argv: list[str], env: dict, timeout: float = 10.0) -> bytes:
    master, slave = pty.openpty()
    proc = None
    output = bytearray()
    deadline = time.monotonic() + timeout
    try:
        try:
            proc = subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=slave, stderr=slave, env=env)
        finally:
            os.close(slave)
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                break
            ready, _, _ = select.select([master], [], [], min(0.2, remaining))
            if not ready:
                # A direct child that has exited may leave the PTY slave open
                # briefly. Its output is already drained; do not wait for an
                # EOF that an unrelated quiet descendant may never produce.
                if proc.poll() is not None:
                    break
                continue
            try:
                chunk = os.read(master, 65536)
            except OSError as exc:
                if exc.errno == errno.EIO:
                    break
                raise
            if not chunk:
                break
            output.extend(chunk)
        try:
            returncode = proc.wait(timeout=max(0.0, deadline - time.monotonic()))
        except subprocess.TimeoutExpired as exc:
            raise RuntimeError(
                f"terminal command timed out after {timeout:g}s: {output[-600:]!r}"
            ) from exc
        if returncode != 0:
            raise RuntimeError(f"terminal command failed: {output[-600:]!r}")
    finally:
        try:
            if proc is not None and proc.poll() is None:
                proc.kill()
                proc.wait()
        finally:
            os.close(master)
    return bytes(output).replace(b"\r\n", b"\n")


def check_terminal_output_deadline(env: dict) -> None:
    started = time.monotonic()
    try:
        terminal_output(["/bin/sh", "-c", 'printf "child=%s\\n" "$$"; exec sleep 30'], env, timeout=0.5)
    except RuntimeError as exc:
        child = re.search(r"child=(\d+)", str(exc))
        if "timed out" not in str(exc) or child is None or time.monotonic() - started > 5:
            raise RuntimeError("quiet terminal child missed the read deadline") from exc
        try:
            os.waitpid(int(child[1]), os.WNOHANG)
        except ChildProcessError:
            return
        raise RuntimeError("timed-out terminal child was not reaped") from exc
    raise RuntimeError("quiet terminal child unexpectedly exited before its timeout")


def drive_tui(
    binary: str, config: Path, repo: Path, env: dict,
    keys: tuple[bytes | tuple[bytes, bytes | tuple[bytes, ...]], ...], probe_resize: bool = False,
    command: str | None = "tui", extra_flags: tuple[str, ...] = (),
    setup_answer: bytes | None = None, start_note: str | None = "smoke.md", columns: int = 100,
) -> bytes:
    argv = [binary, "--config", str(config), "--repo", str(repo), *extra_flags]
    if command is not None:
        argv.append(command)
    if start_note is not None:
        argv.append(start_note)
    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 30, columns, 0, 0))
    proc = subprocess.Popen(
        argv,
        stdin=slave,
        stdout=slave,
        stderr=slave,
        env=env,
    )
    os.close(slave)
    output = bytearray()
    def wait_for(marker: bytes | tuple[bytes, ...]) -> None:
        deadline = time.monotonic() + 10
        while not has_marker(output, marker) and time.monotonic() < deadline:
            if select.select([master], [], [], 0.2)[0]:
                try:
                    chunk = os.read(master, 65536)
                except OSError:
                    break
                if not chunk:
                    break
                output.extend(chunk)
        if not has_marker(output, marker):
            raise RuntimeError(f"TUI did not show {marker!r}: {output[-600:]!r}")

    try:
        if setup_answer is not None:
            wait_for(b"[y/N]")
            if (repo / ".git").exists():
                raise RuntimeError("TUI initialized Git before receiving an answer")
            os.write(master, setup_answer)
        if setup_answer is None or setup_answer == b"y\n":
            # Without an explicit note the startup picker opens immediately
            # with its query focused; an explicit note starts in the editor.
            wait_for(focus_markers(start_note) if start_note else b"Search notes")
        if probe_resize:
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", 10, 70, 0, 0))
            os.kill(proc.pid, signal.SIGWINCH)
            deadline = time.monotonic() + 3
            while b"Resize terminal" not in output and time.monotonic() < deadline:
                if select.select([master], [], [], 0.1)[0]:
                    output.extend(os.read(master, 65536))
            if b"Resize terminal" not in output:
                raise RuntimeError(f"TUI did not show the small-terminal hint: {output[-800:]!r}")
            fcntl.ioctl(master, termios.TIOCSWINSZ, struct.pack("HHHH", 30, columns, 0, 0))
            os.kill(proc.pid, signal.SIGWINCH)
            time.sleep(0.2)
        for action in keys:
            key, expected = action if isinstance(action, tuple) else (action, None)
            start = len(output)
            os.write(master, key)
            # Async config reads/writes must finish before sending the next key.
            # Match fresh terminal output rather than trusting a fixed CI delay.
            until = time.monotonic() + (10 if expected else 0.15)
            matched = False
            while time.monotonic() < until:
                if select.select([master], [], [], 0.03)[0]:
                    try:
                        output.extend(os.read(master, 65536))
                    except OSError:
                        break
                if expected:
                    plain = re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", bytes(output[start:]))
                    if has_marker(plain, expected):
                        matched = True
                        break
            if expected and not matched:
                raise RuntimeError(f"TUI did not reach {expected!r} after {key!r}; tail {output[-800:]!r}")
        deadline = time.monotonic() + 8
        while proc.poll() is None and time.monotonic() < deadline:
            if select.select([master], [], [], 0.2)[0]:
                try:
                    output.extend(os.read(master, 65536))
                except OSError:
                    break
        try:
            returncode = proc.wait(timeout=max(0.2, deadline - time.monotonic()))
        except subprocess.TimeoutExpired as exc:
            raise RuntimeError(f"TUI did not quit; output tail: {output[-600:]!r}") from exc
        if returncode != 0:
            raise RuntimeError(f"TUI exited with {proc.returncode}")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
        os.close(master)
    return bytes(output)


def check_p2_busy_autosave(binary: str, base: Path, parent_env: dict) -> None:
    """Exercise autosave while a real Git transaction holds the notebook lock."""

    root = base / "p2-busy-autosave"
    root.mkdir()
    config = root / "config.toml"
    config.write_text(
        '[git]\n'
        'auto_sync = true\n'
        'max_interval = "1s"\n'
        'timeout = "10s"\n'
        '[tui]\n'
        'autosave_delay = "500ms"\n'
        'editor_mode = "vim"\n'
    )
    repo = root / "notebook"
    remote = root / "origin.git"
    home = root / "home"
    config_home = root / "config-home"
    state_home = root / "state-home"
    home.mkdir()
    env = parent_env.copy()
    for key in ("NOTES_CONFIG", "NOTES_REPO", "NOTES_THEME", "NOTES_COLOR"):
        env.pop(key, None)
    env.update({
        "HOME": str(home),
        "USERPROFILE": str(home),
        "XDG_CONFIG_HOME": str(config_home),
        "XDG_STATE_HOME": str(state_home),
        "NO_COLOR": "1",
        "TERM": "xterm-256color",
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_CONFIG_GLOBAL": str(root / "git-config"),
    })
    (root / "git-config").write_text("[core]\n\tautocrlf = false\n")

    def git(*args: str) -> bytes:
        return subprocess.run(
            ["git", *args], check=True, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, env=env,
        ).stdout

    def notes(*args: str) -> bytes:
        return subprocess.run(
            [binary, "--config", str(config), "--repo", str(repo), *args],
            check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env,
        ).stdout

    git("init", "--bare", "-b", "main", str(remote))
    notes("init")
    note = repo / "question.md"
    note.write_bytes(b"")
    git("-C", str(repo), "remote", "add", "origin", str(remote))
    git("-C", str(repo), "config", "user.name", "Notes P2 Smoke")
    git("-C", str(repo), "config", "user.email", "notes-p2-smoke@example.invalid")
    git("-C", str(repo), "add", "question.md")
    git("-C", str(repo), "commit", "-m", "initial")
    git("-C", str(repo), "push", "-u", "origin", "main")

    hook_started = root / "hook-started"
    hook_released = root / "hook-released"
    hook_committed = root / "hook-committed"
    pre_commit = repo / ".git" / "hooks" / "pre-commit"
    pre_commit.write_text(
        "#!/bin/sh\n"
        'if [ ! -e "$NOTES_P2_HOOK_STARTED" ]; then\n'
        '  : > "$NOTES_P2_HOOK_STARTED"\n'
        "  sleep 3\n"
        '  : > "$NOTES_P2_HOOK_RELEASED"\n'
        "fi\n"
    )
    pre_commit.chmod(0o755)
    post_commit = repo / ".git" / "hooks" / "post-commit"
    post_commit.write_text('#!/bin/sh\n: > "$NOTES_P2_HOOK_COMMITTED"\n')
    post_commit.chmod(0o755)
    env.update({
        "NOTES_P2_HOOK_STARTED": str(hook_started),
        "NOTES_P2_HOOK_RELEASED": str(hook_released),
        "NOTES_P2_HOOK_COMMITTED": str(hook_committed),
    })

    master, slave = pty.openpty()
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 100, 0, 0))
    proc = subprocess.Popen(
        [binary, "--config", str(config), "--repo", str(repo), "tui", "question.md"],
        stdin=slave, stdout=slave, stderr=slave, env=env,
    )
    os.close(slave)
    output = bytearray()

    def drain(wait: float = 0.1) -> None:
        if not select.select([master], [], [], wait)[0]:
            return
        try:
            chunk = os.read(master, 65536)
        except OSError:
            return
        if chunk:
            output.extend(chunk)

    def wait_for_output(marker: bytes, timeout: float = 10) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline and not has_marker(output, marker):
            drain(0.1)
        if not has_marker(output, marker):
            raise RuntimeError(f"P2 TUI did not show {marker!r}: {output[-800:]!r}")

    def wait_for_state(path: Path, timeout: float = 10) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline and not path.exists():
            if proc.poll() is not None:
                raise RuntimeError(f"P2 TUI exited before {path.name}: {proc.returncode}; {output[-800:]!r}")
            drain(0.1)
        if not path.exists():
            raise RuntimeError(f"P2 hook did not reach {path.name}: {output[-800:]!r}")

    def wait_for_note(expected: bytes, timeout: float = 10) -> None:
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if note.exists() and note.read_bytes() == expected:
                return
            if proc.poll() is not None:
                raise RuntimeError(f"P2 TUI exited before saving the final note: {proc.returncode}; {output[-800:]!r}")
            drain(0.1)
        raise RuntimeError(f"P2 final note was not saved: {note.read_bytes()!r}; {output[-800:]!r}")

    try:
        wait_for_output(focus_markers("question.md")[0])
        os.write(master, b"i")
        wait_for_output(b"INSERT", 3)
        os.write(master, b"Draft: ")
        # Ctrl+G y queues the current edit before starting the real sync. The
        # pre-commit hook then holds the repository lock while the second
        # sentence is typed, which is the production P2 contention path.
        os.write(master, b"\x07y")
        wait_for_state(hook_started)
        # Make the autosave worker visibly reach its bounded lock wait before
        # sending the sentence. This proves the following q/x input traverses
        # the active contention path, rather than merely arriving after the
        # hook has released the lock.
        os.write(master, b"q")
        wait_for_output(b"Waiting for sync to save", 8)
        sentence = b"A quick fox x-ray."
        if hook_released.exists():
            raise RuntimeError("P2 lock hook released before the contention edit was typed")
        for char in sentence:
            os.write(master, bytes((char,)))
            time.sleep(0.01)
        expected = b"Draft: q" + sentence
        wait_for_state(hook_released, 8)
        wait_for_state(hook_committed, 8)
        wait_for_note(expected, 10)
        if note.read_bytes().count(sentence) != 1:
            raise RuntimeError(f"P2 sentence was not written exactly once: {note.read_bytes()!r}")

        # Use the Notes quit chord in Vim and Traditional layouts.
        os.write(master, b"\x07q")
        deadline = time.monotonic() + 15
        while proc.poll() is None and time.monotonic() < deadline:
            drain(0.1)
        if proc.poll() is None:
            raise RuntimeError(f"P2 TUI did not exit: {output[-800:]!r}")
        if proc.returncode != 0:
            raise RuntimeError(f"P2 TUI exited with {proc.returncode}: {output[-800:]!r}")
        recovery = state_home / "notes" / "recovery"
        if recovery.exists() and any(recovery.iterdir()):
            raise RuntimeError(f"P2 busy save left a recovery draft: {list(recovery.iterdir())!r}")
        plain = re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", bytes(output)).lower()
        if b"save-error" in plain or b"recovery draft" in plain:
            raise RuntimeError(f"P2 busy save showed a recovery path: {output[-1200:]!r}")
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait()
        os.close(master)


def check_tree_memory(binary: str, base: Path, env: dict) -> None:
    config = base / "tree-memory.toml"
    config.write_text('[git]\nauto_sync = false\n[tui]\neditor_mode = "vim"\n')
    repo = base / "tree-memory-repo"
    argv = [binary, "--config", str(config), "--repo", str(repo)]
    subprocess.run([*argv, "init"], env=env, check=True, stdout=subprocess.PIPE)
    (repo / "project.md").write_text("# Project\n\nTags: #work/dev\n")
    (repo / "inbox.md").write_text("# Inbox\n")

    # Dismiss the startup picker into the tree, select the parent and expand
    # it with l, then select and expand the nested child the same way.
    drive_tui(binary, config, repo, env, (
        b"\x07", (b"b", b"[TREE]"), b"G", b"k", b"l",
        b"G", b"l", b"\x07", b"q",
    ), start_note=None)
    selected = subprocess.check_output([*argv, "config", "get", "tui.tree_selected"], env=env, text=True)
    expanded = subprocess.check_output([*argv, "config", "get", "tui.tree_expanded"], env=env, text=True)
    expanded_paths = {tag.strip() for tag in expanded.split(",")}
    if selected.strip() != "work/dev" or expanded_paths != {"group:all", "work", "work/dev"}:
        raise RuntimeError(f"TUI quit did not save the selected tag and expansions: {selected!r}, {expanded!r}")

    # Leave space for both the full nested label and the count in the fresh frame.
    reopened = drive_tui(binary, config, repo, env, (b"\x07", b"q"), start_note=None, columns=128)
    plain = re.sub(rb"\x1b\[[0-?]*[ -/]*[@-~]", b"", reopened).decode("utf-8", errors="replace")
    if not re.search(r"▾ #work[ \t]+\(1\)", plain) or not re.search(r"› ▾ +#work/dev[ \t]+\(1\)", plain):
        raise RuntimeError(f"TUI did not restore the expanded parent and highlighted child: {plain[-1600:]!r}")


def main() -> int:
    binary = str(Path(sys.argv[1]).resolve())
    with tempfile.TemporaryDirectory(prefix="notes-smoke-") as temp:
        base = Path(temp)
        config = base / "config.toml"
        editor = base / "editor.py"
        editor.write_text('import pathlib, sys\np = pathlib.Path(sys.argv[-1])\np.write_bytes(p.read_bytes() + b"\\nExternal editor #edited\\n")\n')
        config.write_text('editor = ' + json.dumps([sys.executable, str(editor)]) + '\n[git]\nauto_sync = false\n[tui]\neditor_mode = "vim"\n')
        repo = base / "repo"
        remote = base / "remote.git"
        env = os.environ.copy()
        for key in ("NOTES_CONFIG", "NOTES_REPO", "NOTES_THEME", "NOTES_COLOR"):
            env.pop(key, None)
        (base / "home").mkdir()
        env["HOME"] = str(base / "home")
        env["USERPROFILE"] = str(base / "home")
        env["XDG_CONFIG_HOME"] = str(base / "config-home")
        env["XDG_STATE_HOME"] = str(base / "state")
        env["NO_COLOR"] = "1"
        env["TERM"] = "xterm-256color"
        env["GIT_CONFIG_NOSYSTEM"] = "1"
        git_config = base / "git-config"
        git_config.write_text("[core]\n\tautocrlf = false\n")
        env["GIT_CONFIG_GLOBAL"] = str(git_config)

        def git(*args: str) -> bytes:
            return subprocess.run(["git", *args], check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env).stdout

        def notes(*args: str, data: bytes | None = None) -> bytes:
            return subprocess.run([binary, "--config", str(config), "--repo", str(repo), *args], input=data, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env).stdout

        def check_sync(expected: bytes) -> None:
            notes("sync")
            if expected not in git("--git-dir", str(remote), "show", "main:smoke.md"):
                raise RuntimeError("synced note did not reach origin")
            if b"Completed action" not in git("--git-dir", str(remote), "show", "main:journal/2026/09/2026-09-28.md"):
                raise RuntimeError("synced journal did not reach origin")

        pipe_repo = base / "pipe-repo"
        pipe_repo.mkdir()
        (pipe_repo / "large.md").write_bytes(b"# Large\n" + b"x" * (512 << 10))
        producer = subprocess.Popen(
            [binary, "--config", str(config), "--repo", str(pipe_repo), "show", "large.md"],
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            env=env,
        )
        producer.stdout.read(1)
        producer.stdout.close()
        pipe_error = producer.stderr.read()
        if producer.wait(timeout=10) != 0 or pipe_error:
            raise RuntimeError(f"closed-pipe output failed: {producer.returncode}, {pipe_error[:200]!r}")

        git("init", "--bare", "-b", "main", str(remote))
        if notes("init") != (str(repo) + "\n").encode():
            raise RuntimeError("init did not print the configured repository path")
        git("-C", str(repo), "remote", "add", "origin", str(remote))
        git("-C", str(repo), "config", "user.name", "Notes Smoke")
        git("-C", str(repo), "config", "user.email", "notes-smoke@example.invalid")
        version = json.loads(subprocess.run([binary, "version", "--json"], check=True, stdout=subprocess.PIPE, env=env).stdout)
        if env.get("RELEASE_TAG") and version.get("version") != env["RELEASE_TAG"]:
            raise RuntimeError(f"binary version mismatch: {version!r}")
        if env.get("RELEASE_COMMIT") and version.get("commit") != env["RELEASE_COMMIT"]:
            raise RuntimeError(f"binary commit mismatch: {version!r}")
        notes("config", "render")
        path = Path(notes("new", "Smoke", "--path", "smoke.md", "--tag", "demo").decode().strip())
        if not path.is_file() or b"# Smoke" not in notes("show", "smoke.md"):
            raise RuntimeError("note creation or show failed")
        if notes("list") != (str(path) + "\n").encode():
            raise RuntimeError("piped list output changed")
        if HAS_PTY:
            check_terminal_output_deadline(env)
            listed = terminal_output([binary, "--config", str(config), "--repo", str(repo), "l"], env)
            if listed != ("base: " + str(repo) + "/\nsmoke.md\n").encode():
                raise RuntimeError(f"interactive list output: {listed!r}")
        relative_path = "work/a spaced note.md"
        delete_path = Path(notes("new", "Delete check", "--path", relative_path).decode().strip())
        if HAS_PTY:
            listed = terminal_output([binary, "--config", str(config), "--repo", str(repo), "list", "--category", "work"], env)
            if listed != ("base: " + str(repo) + "/\n" + relative_path + "\n").encode():
                raise RuntimeError(f"nested interactive list output: {listed!r}")
            relative_path = listed.splitlines()[1].decode()
        notes("delete", relative_path, "--yes")
        if delete_path.exists():
            raise RuntimeError("delete did not accept the displayed relative note path")
        notes("journal", "add", "Completed action", "--date", "2026-09-28", "--section", "actions")
        if b"[ ] Completed action" not in notes("show", "journal/2026/09/2026-09-28.md"):
            raise RuntimeError("journal entry was not saved")
        notes("edit", "smoke.md")
        if b"External editor #edited" not in notes("show", "smoke.md"):
            raise RuntimeError("external editor change was not saved")
        if not HAS_PTY:
            markdown = b"# Portable smoke\n\nExact edit #work/project\n"
            if notes("edit", "smoke.md", "--stdin", data=markdown) or notes("show", "smoke.md") != markdown:
                raise RuntimeError("edit --stdin failed to replace exact Markdown")
            if notes("list", "--tag-prefix", "work", "--relative") != b"smoke.md\n":
                raise RuntimeError("hierarchical tag filter failed")
            notes("config", "set", "theme", "nord")
            if notes("config", "get", "theme").strip() != b"nord":
                raise RuntimeError("saved settings did not round-trip")
            check_sync(b"Exact edit #work/project")
            print("native CLI and Git smoke passed")
            return 0
        tui_config = base / "tui-config.toml"
        tui_config.write_text('[git]\nauto_sync = false\n[tui]\neditor_mode = "vim"\n')
        no_editor_env = env.copy()
        no_editor_env.pop("EDITOR", None)
        no_editor_env.pop("VISUAL", None)
        first_repo = base / "first notebook"
        drive_tui(binary, tui_config, first_repo, no_editor_env, (), setup_answer=b"\n")
        if first_repo.exists():
            raise RuntimeError("TUI created a repository after the user declined")
        first_repo.mkdir()
        first_note = first_repo / "smoke.md"
        first_note.write_bytes(b"# Existing Markdown\n")
        drive_tui(binary, tui_config, first_repo, no_editor_env, (b"\x07", b"q"), setup_answer=b"y\n")
        if git("-C", str(first_repo), "rev-parse", "--is-inside-work-tree") != b"true\n":
            raise RuntimeError("TUI did not create a local Git repository after confirmation")
        if first_note.read_bytes() != b"# Existing Markdown\n":
            raise RuntimeError("TUI setup changed Markdown already in the directory")
        startup = [binary, "--config", str(tui_config), "--repo", str(first_repo)]
        effective = json.loads(subprocess.check_output([*startup, "config", "render", "--json"], env=env))
        if "default" in effective["tui"]:  # The verifier also runs against old releases.
            if effective["tui"]["default"]:
                raise RuntimeError("TUI by default is enabled in a fresh configuration")
            subprocess.run([*startup, "config", "set", "tui.default", "true"], env=env, check=True)
            drive_tui(binary, tui_config, first_repo, env, (b"\x07", b"q"), command=None, start_note=None)
            help_output = subprocess.check_output(startup, env=env, stdin=subprocess.DEVNULL)
            if b"Available Commands" not in help_output:
                raise RuntimeError("noninteractive bare notes did not show help")
        drive_tui(binary, tui_config, repo, no_editor_env, (b"\x07", b"q"), command="edit")
        output = drive_tui(binary, config, repo, env, (b"\x07", b"e", b"A", b" via TUI", b"\x1b", b"\x07", b"s", b"\x07", b"q"))
        saved = notes("show", "smoke.md")
        if b"via TUI" not in saved:
            raise RuntimeError(f"TUI save did not persist: {saved[:150]!r}; terminal tail: {output[-600:]!r}")
        # Exercise normal-mode navigation through long, wrapped Markdown and
        # compare exact document bytes across the CLI and the editor. The
        # terminal may paint typed words in pieces as the cursor advances.
        markdown = b"# Jump\n" + ((b"wrapped " * 35) + b"\n") * 34 + b"  BOTTOM\n"
        if notes("edit", "smoke.md", "--stdin", data=markdown) or notes("show", "smoke.md") != markdown:
            raise RuntimeError("edit --stdin failed to replace exact Markdown")
        output = drive_tui(binary, config, repo, env, (
            (b"G", b"BOTTOM"), b"r", b"2", b"r", b"?", b"u", b"u",
            (b"A", b"INSERT"), b" reached", (b"\x1b", b"NORMAL"),
            b"g", (b"g", b"# Jump"), (b"A", b"INSERT"), b" via TUI",
            (b"\x1b", b"NORMAL"), b"\x07", (b"s", b"Saved smoke.md"), b"\x07", b"q",
        ))
        saved = notes("show", "smoke.md")
        if saved != markdown.replace(b"# Jump", b"# Jump via TUI").replace(b"BOTTOM", b"BOTTOM reached"):
            changed = [line for line in saved.splitlines() if line != b"wrapped " * 35]
            raise RuntimeError(f"G or gg edited the wrong logical line: {changed[:8]!r}; tail: {output[-1200:]!r}")
        if notes("find", "BOTTOM reached", "--note", "smoke.md", "--matches", "--relative") != b"smoke.md:36:  BOTTOM reached\n":
            raise RuntimeError("single-note search did not read back the TUI edit")
        if notes("list", "--untagged", "--relative") != b"smoke.md\n":
            raise RuntimeError("untagged filter failed")
        notes("tags", "set", "smoke.md", "work/project")
        if notes("list", "--tag-prefix", "work", "--relative") != b"smoke.md\n":
            raise RuntimeError("hierarchical tag filter failed")
        if json.loads(notes("tags", "--tree", "--json")) != {"journal": 1, "work": 1, "work/project": 1}:
            raise RuntimeError("hierarchical tag counts failed")
        rejected = subprocess.run(
            [binary, "--config", str(config), "--repo", str(repo), "tags", "set", "smoke.md"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env,
        )
        if rejected.returncode != 2 or b"requires --yes" not in rejected.stderr:
            raise RuntimeError("tags set removed a tag without confirmation")
        notes("tags", "set", "smoke.md", "--yes")
        if notes("tags", "--note", "smoke.md"):
            raise RuntimeError("confirmed tag removal failed")
        notes("config", "set", "tui.editor_mode", "traditional")
        output = drive_tui(binary, config, repo, env, (b"\x07", b"e", b"\x05", b" traditional", b"\x1b", b"\x07", b"s", b"\x07", b"q"))
        saved = notes("show", "smoke.md")
        if b"traditional" not in saved:
            raise RuntimeError(f"traditional TUI save did not persist: {saved[:150]!r}; terminal tail: {output[-600:]!r}")
        notes("config", "set", "tui.editor_mode", "vim")
        notes("config", "set", "theme", "catppuccin-latte")
        color_env = env.copy()
        color_env.pop("NO_COLOR", None)
        pasted = "? /: カフェ\n\t#pasted"
        output = drive_tui(
            binary,
            config,
            repo,
            color_env,
            (b"\x07", b"e", b"A", b"\x1b[200~" + pasted.encode() + b"\x1b[201~", b"\x1b", b"\x07", b"s", b"\x07", b"q"),
            probe_resize=True,
        )
        saved = notes("show", "smoke.md")
        if pasted.encode() not in saved:
            raise RuntimeError(f"Unicode bracketed paste did not persist: {saved[:150]!r}; terminal tail: {output[-600:]!r}")
        for mode in ("vim", "traditional"):
            notes("config", "set", "tui.editor_mode", mode)
            notes("config", "set", "theme", "catppuccin-mocha")
            entry = (b"i",) if mode == "vim" else ()
            output = drive_tui(binary, config, repo, color_env, entry + (
                b" settings before ", b"\x07", (b"c", b"Search settings"),
                b"theme", (b"\r", b"Preview:"), b"nord", (b"\r", SETTINGS_HOME),
                b"\x15", b"tui.autosave_delay", (b"\r", focus_markers("Value")), b"\x15", b"2s", (b"\r", SETTINGS_HOME),
                b"\x15", b"default_category", (b"\r", focus_markers("Value")), b"\x15", b"discarded", (b"\x1b", SETTINGS_HOME),
                b"\x15", b"theme", (b"\r", b"Preview:"), b"solarized", (b"\x1b", SETTINGS_HOME),
                (b"\x12", b"Remove the saved value"), (b"\r", SETTINGS_HOME),
                b"\x15", b"effective", (b"\r", b"Effective configuration"), (b"\x1b", SETTINGS_HOME), (b"\x1b", focus_markers("smoke.md")),
                b" settings after ", b"\x1b", b"\x07", b"s", b"\x07", b"q",
            ), probe_resize=True)
            rendered = json.loads(notes("config", "render", "--json"))
            if rendered["theme"] != "default" or rendered["tui"]["autosave_delay"] != "2s" or rendered["default_category"] != "misc":
                raise RuntimeError(f"settings save/cancel/reset failed: {rendered!r}; tail {output[-800:]!r}")
            if "theme =" in config.read_text():
                raise RuntimeError("theme reset materialized a default")
            saved = notes("show", "smoke.md")
            if b"settings before" not in saved or b"settings after" not in saved:
                raise RuntimeError(f"settings lost editor entry: {saved[:300]!r}; tail {output[-800:]!r}")
        notes("config", "set", "tui.editor_mode", "vim")
        output = drive_tui(binary, config, repo, color_env, (
            b"\x07", (b"c", b"Search settings"), b"theme", (b"\r", b"Preview:"), b"nord", (b"\r", SETTINGS_HOME), (b"\x1b", focus_markers("smoke.md")), b"\x07", b"q",
        ), extra_flags=("--theme", "gruvbox-dark", "--no-color"))
        if notes("config", "get", "theme").strip() != b"nord" or b"flag --theme" not in output:
            raise RuntimeError(f"settings launch override lost: {output[-800:]!r}")
        themes = [line.split("\t", 1)[0] for line in notes("config", "themes").decode().splitlines()]
        if themes[0] != "default" or not {"mocha", "frappe", "history", "terminal-native"} <= set(themes):
            raise RuntimeError(f"theme catalogue is missing expected choices: {themes!r}")
        for theme in themes:
            notes("config", "set", "theme", theme)
            drive_tui(binary, config, repo, color_env, (b"\x07", b"q"))
        check_tree_memory(binary, base, env)
        check_p2_busy_autosave(binary, base, env)
        check_sync(b"via TUI")
        if b"traditional" not in git("--git-dir", str(remote), "show", "main:smoke.md"):
            raise RuntimeError("traditional TUI edit did not reach origin")
    print("native end-to-end smoke passed")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
