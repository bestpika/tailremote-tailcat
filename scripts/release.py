"""從乾淨的專案根目錄建置六份發行檔。"""

import argparse
import calendar
import hashlib
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
from pathlib import Path


def version(tag):
    match = re.fullmatch(r"v([1-9][0-9]{3})\.([1-9][0-9]{0,2})\.[1-9][0-9]*", tag)
    if not match or int(match[2]) > 365 + calendar.isleap(int(match[1])):
        raise SystemExit("標籤格式錯誤，範例：v2026.355.1")
    return tag[1:]


def package(tag):
    number = version(tag)
    name = "tailremote-tailcat"
    dest = Path("dist").resolve()
    print(dest, flush=True)
    if dest.exists() and any(dest.iterdir()):
        raise SystemExit("請先移走 dist 中的舊檔案")
    dest.mkdir(exist_ok=True)
    os.environ.update(GOTOOLCHAIN="local", CGO_ENABLED="0")
    flags = f"-s -w -X main.version={number}"
    actual = subprocess.check_output(
        ["go", "run", "-ldflags", flags, ".", "version"], text=True
    ).strip()
    if actual != number:
        raise SystemExit("執行檔版號與標籤不符")
    prefix = f"{name}-{tag}"
    subprocess.run(
        [
            "git",
            "archive",
            f"--prefix={prefix}/",
            "-o",
            dest / f"{prefix}-source.tar.gz",
            "HEAD",
        ],
        check=True,
    )
    goroot = Path(subprocess.check_output(["go", "env", "GOROOT"], text=True).strip())
    for system in ("windows", "darwin", "linux"):
        for arch in ("amd64", "arm64"):
            env = dict(os.environ, GOOS=system, GOARCH=arch)
            base = dest / f"{prefix}-{system}-{arch}"
            print(base, flush=True)
            with tempfile.TemporaryDirectory() as tmp:
                folder = Path(tmp)
                binary = folder / (name + (".exe" if system == "windows" else ""))
                subprocess.run(
                    [
                        "go",
                        "build",
                        "-mod=readonly",
                        "-trimpath",
                        "-ldflags",
                        flags,
                        "-o",
                        binary,
                        ".",
                    ],
                    env=env,
                    check=True,
                )
                binary.chmod(0o755)
                for doc in ("LICENSE", "README.md"):
                    shutil.copy(doc, folder)
                modules = subprocess.check_output(
                    [
                        "go",
                        "list",
                        "-deps",
                        "-f",
                        "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}",
                        ".",
                    ],
                    env=env,
                    text=True,
                )
                with (folder / "NOTICE.txt").open("w", encoding="utf-8") as out:
                    print(
                        "Go", (goroot / "LICENSE").read_text(encoding="utf-8"), file=out
                    )
                    for row in sorted(set(modules.splitlines()) - {""}):
                        module, ver, root = row.split(" ", 2)
                        files = [
                            f
                            for f in Path(root).iterdir()
                            if f.is_file()
                            and f.name.upper().startswith(
                                ("LICENSE", "COPYING", "NOTICE")
                            )
                        ]
                        if not files:
                            raise SystemExit(f"缺少授權：{module}")
                        print(module, ver, file=out)
                        for file in sorted(files):
                            print(file.read_text(encoding="utf-8"), file=out)
                if system == "windows":
                    shutil.make_archive(str(base), "zip", folder)
                else:
                    with tarfile.open(str(base) + ".tar.gz", "w:gz") as tar:
                        for file in folder.iterdir():
                            info = tar.gettarinfo(str(file), arcname=file.name)
                            info.mode = 0o755 if file == binary else 0o644
                            with file.open("rb") as src:
                                tar.addfile(info, src)
    files = sorted(dest.iterdir())
    with (dest / "SHA256SUMS.txt").open("w", encoding="ascii", newline="\n") as out:
        for file in files:
            with file.open("rb") as src:
                print(
                    hashlib.file_digest(src, "sha256").hexdigest(),
                    file.name,
                    file=out,
                    sep="  ",
                )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true")
    parser.add_argument("tag")
    args = parser.parse_args()
    if args.check:
        print(version(args.tag))
    else:
        package(args.tag)
