"""Verify a statically linked Notes Linux release binary and smoke Git sync."""

from __future__ import annotations

import argparse
import json
import os
import struct
import subprocess
import tempfile
from pathlib import Path


MACHINES = {"amd64": 62, "arm64": 183}
PT_DYNAMIC = 2
PT_INTERP = 3


def fail(message: str) -> None:
    raise SystemExit(message)


def check_elf(path: Path, arch: str) -> None:
    data = path.read_bytes()
    if data[:4] != b"\x7fELF":
        fail(f"{path} is not an ELF binary")
    header_size = 64
    if len(data) < header_size:
        fail(f"{path} has a truncated ELF64 header")
    if data[4] != 2:
        fail(f"{path} is not an ELF64 binary (class={data[4]})")
    if data[5] != 1:
        fail(f"{path} is not little-endian ELF (data encoding={data[5]})")
    if data[6] != 1:
        fail(f"{path} has an unsupported ELF version {data[6]}")
    endian = "<"
    machine = struct.unpack_from(endian + "H", data, 18)[0]
    version = struct.unpack_from(endian + "I", data, 20)[0]
    phoff = struct.unpack_from(endian + "Q", data, 32)[0]
    ehsize = struct.unpack_from(endian + "H", data, 52)[0]
    phentsize = struct.unpack_from(endian + "H", data, 54)[0]
    phnum = struct.unpack_from(endian + "H", data, 56)[0]
    if version != 1:
        fail(f"{path} has an unsupported ELF header version {version}")
    if ehsize != header_size:
        fail(f"{path} has an invalid ELF header size {ehsize}")
    if machine != MACHINES[arch]:
        fail(f"{path} is not an ELF {arch} binary (machine={machine})")
    if phoff < header_size or phnum == 0 or phentsize < 56:
        fail(f"{path} has an invalid ELF program-header table")
    table_end = phoff + phentsize * phnum
    if table_end < phoff or table_end > len(data):
        fail(f"{path} has truncated program headers")
    for index in range(phnum):
        entry = phoff + index * phentsize
        p_type = struct.unpack_from(endian + "I", data, entry)[0]
        if p_type == PT_DYNAMIC:
            fail(f"{path} has a dynamic ELF segment; Linux assets must not have DT_NEEDED dependencies")
        if p_type == PT_INTERP:
            fail(f"{path} has a dynamic ELF interpreter; build Linux assets with CGO_ENABLED=0")


def run(*args: str, env: dict[str, str]) -> bytes:
    result = subprocess.run(args, env=env, check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    return result.stdout


def smoke_git(binary: Path) -> None:
    with tempfile.TemporaryDirectory(prefix="notes-linux-smoke-") as directory:
        base = Path(directory)
        config = base / "config.toml"
        config.write_text("[git]\nauto_sync = false\n", encoding="utf-8")
        repo = base / "repo"
        remote = base / "remote.git"
        env = os.environ.copy()
        env.update(
            {
                "HOME": str(base / "home"),
                "XDG_CONFIG_HOME": str(base / "config-home"),
                "XDG_STATE_HOME": str(base / "state"),
                "GIT_CONFIG_NOSYSTEM": "1",
                "GIT_CONFIG_GLOBAL": os.devnull,
                "NO_COLOR": "1",
            }
        )
        (base / "home").mkdir()
        run(str(binary), "--config", str(config), "--repo", str(repo), "init", env=env)
        run("git", "init", "--bare", "-b", "main", str(remote), env=env)
        run("git", "-C", str(repo), "remote", "add", "origin", str(remote), env=env)
        run("git", "-C", str(repo), "config", "user.name", "Notes Linux smoke", env=env)
        run("git", "-C", str(repo), "config", "user.email", "notes-linux-smoke@example.invalid", env=env)
        note = run(
            str(binary),
            "--config",
            str(config),
            "--repo",
            str(repo),
            "new",
            "Linux compatibility",
            "--path",
            "smoke.md",
            env=env,
        ).decode().strip()
        if note != str(repo / "smoke.md") or not (repo / "smoke.md").is_file():
            fail(f"Notes created an unexpected smoke path: {note!r}")
        run(str(binary), "--config", str(config), "--repo", str(repo), "sync", env=env)
        content = run("git", "--git-dir", str(remote), "show", "main:smoke.md", env=env).decode()
        if "# Linux compatibility" not in content:
            fail("Git sync smoke did not publish the Linux note")


def smoke_update(binary: Path) -> None:
    env = os.environ.copy()
    env["NO_COLOR"] = "1"
    try:
        result = subprocess.run(
            (str(binary), "update", "--check"),
            env=env,
            check=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            timeout=30,
            text=True,
        )
    except subprocess.TimeoutExpired as error:
        fail(f"updater HTTPS smoke timed out: {error}")
    if "current:" not in result.stdout or "latest:" not in result.stdout:
        fail(f"updater check returned unexpected output: {result.stdout!r}")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--arch", choices=sorted(MACHINES), required=True)
    parser.add_argument("--update-check", action="store_true")
    args = parser.parse_args()
    args.binary = args.binary.resolve()
    if not args.binary.is_file() or not os.access(args.binary, os.X_OK):
        fail(f"binary is missing or not executable: {args.binary}")
    check_elf(args.binary, args.arch)
    version = json.loads(run(str(args.binary), "version", "--json", env=os.environ.copy()))
    if version.get("version") is None:
        fail(f"version output has no version: {version!r}")
    smoke_git(args.binary)
    if args.update_check:
        smoke_update(args.binary)
    print(f"verified static linux/{args.arch} binary and Git sync")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
