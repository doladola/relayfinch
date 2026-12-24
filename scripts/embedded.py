"""Download, verify and unpack the official embeddable Python runtime."""
from __future__ import annotations

import hashlib
from pathlib import Path
import shutil
import urllib.request
import zipfile

VERSION = "3.14.11"
ARCHIVE_NAME = f"python-{VERSION}-embed-amd64.zip"
URL = f"https://www.python.org/ftp/python/{VERSION}/{ARCHIVE_NAME}"
SHA256 = "52b9775fe08eb7344068fb2ea161482cd78fdccbbe921603271cd60aaaec5964"


def digest(path):
    with Path(path).open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def verify(path):
    path = Path(path)
    try:
        actual = digest(path)
    except OSError as exc:
        raise SystemExit(f"Missing embedded Python archive: {path}") from exc
    if actual != SHA256:
        raise SystemExit(f"Embedded Python archive SHA-256 mismatch: {path}")
    return path


def download(destination):
    destination = Path(destination)
    with urllib.request.urlopen(URL, timeout=120) as source, destination.open("xb") as target:
        shutil.copyfileobj(source, target)
    try:
        return verify(destination)
    except BaseException:
        destination.unlink(missing_ok=True)
        raise


def _safe_parts(name):
    normalized = name.replace("\\", "/")
    if (not normalized or normalized.startswith("/")
            or (len(normalized) >= 2 and normalized[1] == ":")):
        raise ValueError(f"Unsafe archive member: {name}")
    parts = normalized.rstrip("/").split("/")
    if any(part in ("", ".", "..") or ":" in part for part in parts):
        raise ValueError(f"Unsafe archive member: {name}")
    return parts


def extract(archive, destination):
    archive = Path(archive)
    destination = Path(destination)
    if destination.exists():
        raise ValueError(f"Destination already exists: {destination}")
    try:
        with zipfile.ZipFile(archive) as package:
            entries = package.infolist()
            if not entries:
                raise ValueError(f"Archive is empty: {archive}")
            validated = []
            for entry in entries:
                parts = _safe_parts(entry.filename)
                if not entry.is_dir() and ((entry.external_attr >> 16) & 0o170000) == 0o120000:
                    raise ValueError(f"Archive contains a link: {entry.filename}")
                validated.append((entry, parts, entry.is_dir()))
            destination.mkdir(parents=True)
            for entry, parts, directory in validated:
                target = destination.joinpath(*parts)
                if directory:
                    target.mkdir(parents=True, exist_ok=True)
                    continue
                target.parent.mkdir(parents=True, exist_ok=True)
                with package.open(entry) as source, target.open("wb") as output:
                    shutil.copyfileobj(source, output)
                if target.stat().st_size != entry.file_size:
                    raise ValueError(f"Incomplete extraction for {entry.filename}")
    except ValueError:
        shutil.rmtree(destination, ignore_errors=True)
        raise
    except (OSError, RuntimeError, zipfile.BadZipFile) as exc:
        shutil.rmtree(destination, ignore_errors=True)
        raise ValueError(f"Invalid ZIP archive {archive}: {exc}") from exc
    return destination


def unpack(archive, destination):
    archive = verify(archive)
    destination = Path(destination)
    try:
        extract(archive, destination)
    except ValueError as exc:
        raise SystemExit(f"Invalid embedded Python archive {archive}: {exc}") from exc
    if not (destination / "python.exe").is_file():
        shutil.rmtree(destination, ignore_errors=True)
        raise SystemExit(f"Embedded Python archive is missing python.exe: {archive}")
    return destination
