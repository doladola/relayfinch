"""RelayFinch Windows installer with status, install, rollback, adopt and confirm commands."""
from __future__ import annotations

import argparse
import contextlib
import json
import os
import re
import secrets
import shutil
import sqlite3
import stat
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
if HERE.name == "scripts" and not (HERE / "BUILD.json").exists() and (HERE.parent / "go.mod").is_file():
    sys.path.append(str(HERE.parent))

import build_plugin
import recover

RELEASE_ROOT = HERE
BUILD_FILE = "BUILD.json"
MARKET_DIR = "market"
VERSION_RE = re.compile(r"\d+\.\d+\.\d+")
DIGEST_RE = re.compile(r"[0-9a-f]{64}")
CLI_NAME = "codex.exe" if os.name == "nt" else "codex"


class SetupError(Exception):
    """An actionable installer error shown to the user in Chinese."""


@dataclass(frozen=True)
class ReleaseInfo:
    root: Path
    market: Path
    version: str
    digest: str


def _local_absolute(path: object) -> bool:
    text = str(path)
    if not os.path.isabs(text):
        return False
    if os.name != "nt":
        return True
    drive, _ = os.path.splitdrive(text)
    return len(drive) == 2 and drive[1] == ":" and drive[0].isalpha()


def _norm(path: object) -> str:
    return os.path.normcase(os.path.realpath(str(path)))


def _within(parent: object, child: object) -> bool:
    parent_text = _norm(parent)
    child_text = _norm(child)
    if parent_text == child_text:
        return True
    return child_text.startswith(parent_text.rstrip("\\/") + os.sep)


def _home_from_env(env: dict[str, str]) -> Path | None:
    candidates: list[str | None] = []
    if os.name == "nt":
        candidates.extend((env.get("USERPROFILE"), env.get("HOME")))
        drive, homepath = env.get("HOMEDRIVE"), env.get("HOMEPATH")
        if drive and homepath:
            candidates.append(drive + homepath)
    else:
        candidates.append(env.get("HOME"))
    for value in candidates:
        if value and _local_absolute(value):
            return Path(value)
    return None


def _validate_codex_file(path: Path, cwd: Path, label: str = CLI_NAME) -> tuple[Path | None, str | None]:
    if not _local_absolute(path):
        return None, f"{label} 不是本地绝对路径"
    if path.name.casefold() != CLI_NAME.casefold():
        return None, f"{label} 文件名必须是 {CLI_NAME}"
    if _within(cwd, path):
        return None, f"{label} 位于当前工作区，不能从当前目录选择"
    try:
        resolved = path.resolve(strict=True)
    except (OSError, RuntimeError):
        return None, f"{label} 不存在或无法访问"
    if not _local_absolute(resolved):
        return None, f"{label} 解析后不是本地绝对路径"
    if os.name == "nt" and resolved.suffix.casefold() != ".exe":
        return None, f"{label} 不是原生 .exe"
    if _within(cwd, resolved) or _within(HERE, resolved):
        return None, f"{label} 实际指向当前工作区，已拒绝"
    try:
        info = resolved.stat()
    except OSError:
        return None, f"{label} 无法读取"
    if "windowsapps" in (part.lower() for part in resolved.parts) and "microsoft" in (part.lower() for part in resolved.parts):
        return None, "跳过 Windows 商店占位入口"
    if not stat.S_ISREG(info.st_mode):
        return None, f"{label} 不是普通文件"
    if info.st_size <= 0:
        return None, f"{label} 为空文件，不可用"
    return resolved, None


def _trusted_dir(raw: str, cwd: Path) -> Path | None:
    value = raw.strip().strip('"')
    if not value or not _local_absolute(value):
        return None
    directory = Path(value)
    if _within(cwd, directory):
        return None
    return directory


def resolve_codex(codex_path: str | os.PathLike[str] | None = None, *, env: dict[str, str] | None = None,
                  cwd: str | os.PathLike[str] | None = None) -> Path:
    """Resolve one trusted native codex.exe outside the current workspace."""
    env = os.environ if env is None else env
    work = Path.cwd() if cwd is None else Path(cwd)
    work = work.resolve()
    if codex_path is not None:
        raw = Path(codex_path)
        resolved, problem = _validate_codex_file(raw, work)
        if problem:
            prefix = "指定的 codex.exe 不可用"
            if not _local_absolute(raw):
                prefix = "--codex 必须是本地绝对路径"
            raise SetupError(f"{prefix}：{problem}。请使用当前工作区之外的绝对路径，例如 C:\\Tools\\codex.exe。")
        assert resolved is not None
        return resolved

    candidates: list[Path] = []
    seen: set[str] = set()
    unusable: list[tuple[Path, str]] = []
    path_value = env.get("PATH", "")
    raw_dirs = path_value.split(os.pathsep) if path_value else []
    home = _home_from_env(env)
    if home is not None:
        raw_dirs.append(str(home / ".local" / "bin"))
    for raw in raw_dirs:
        directory = _trusted_dir(raw, work)
        if directory is None:
            continue
        candidate = directory / CLI_NAME
        if not candidate.exists():
            continue
        valid, problem = _validate_codex_file(candidate, work)
        if problem:
            unusable.append((candidate, problem))
            continue
        assert valid is not None
        key = _norm(valid)
        if key not in seen:
            seen.add(key)
            candidates.append(valid)

    if len(candidates) > 1:
        listed = "\n".join(f"  - {item}" for item in candidates)
        raise SetupError(
            "检测到多个不同的可信 codex.exe（冲突），已拒绝继续：\n"
            f"{listed}\n请使用 --codex 指定要使用的绝对路径后重试。"
        )
    if len(candidates) == 1:
        return candidates[0]

    local = env.get("LOCALAPPDATA", "")
    if not local and home is not None:
        local = str(home / "AppData" / "Local")
    if local and _local_absolute(local):
        bin_dir = Path(local) / "OpenAI" / "Codex" / "bin"
        if not _within(work, bin_dir):
            try:
                entries = sorted(bin_dir.iterdir(), key=lambda item: item.name)
            except OSError:
                entries = []
            best: Path | None = None
            best_time: int | None = None
            for entry in entries:
                if not entry.is_dir():
                    continue
                candidate = entry / CLI_NAME
                valid, problem = _validate_codex_file(candidate, work)
                if problem:
                    if candidate.exists():
                        unusable.append((candidate, problem))
                    continue
                assert valid is not None
                if not _within(bin_dir, valid):
                    continue
                modified = valid.stat().st_mtime_ns
                if best_time is None or modified > best_time:
                    best, best_time = valid, modified
            if best is not None:
                return best

    if unusable:
        details = "；".join(f"{path}（{problem}）" for path, problem in unusable[:4])
        raise SetupError(
            f"找到的 codex.exe 不可用：{details}。请安装有效的原生 Codex CLI，或使用 --codex 指定绝对路径。"
        )
    ignored = "已忽略当前工作区中的 codex.exe，不能从当前目录选择。" if (work / CLI_NAME).exists() else ""
    raise SetupError(
        "未找到可信的原生 codex.exe。" + ignored +
        "请安装 Codex，或使用 --codex 指定当前工作区之外的绝对路径（例如 C:\\Tools\\codex.exe）。"
    )


@contextlib.contextmanager
def codex_environment(cli: Path):
    """Pin recover.codex and child checks to one CLI using only process environment."""
    cli = Path(os.path.abspath(str(cli)))
    previous_path = os.environ.get("PATH")
    had_no_cwd = "NoDefaultCurrentDirectoryInExePath" in os.environ
    previous_no_cwd = os.environ.get("NoDefaultCurrentDirectoryInExePath")
    cli_dir = str(cli.parent)
    entries = [cli_dir]
    if previous_path:
        for part in previous_path.split(os.pathsep):
            if not part:
                continue
            value = part.strip().strip('"')
            if value and _local_absolute(value) and _norm(value) == _norm(cli_dir):
                continue
            entries.append(part)
    os.environ["PATH"] = os.pathsep.join(entries)
    os.environ["NoDefaultCurrentDirectoryInExePath"] = "1"
    try:
        found = shutil.which(CLI_NAME)
        if not found or _norm(found) != _norm(cli):
            raise SetupError(
                "Codex CLI 解析冲突：无法保证 recover.py 与离线自检使用同一个 codex.exe。"
                "请关闭占用 PATH 的程序，或使用 --codex 指定当前工作区之外的唯一原生 codex.exe。"
            )
        yield cli
    finally:
        if previous_path is None:
            os.environ.pop("PATH", None)
        else:
            os.environ["PATH"] = previous_path
        if had_no_cwd:
            os.environ["NoDefaultCurrentDirectoryInExePath"] = previous_no_cwd or ""
        else:
            os.environ.pop("NoDefaultCurrentDirectoryInExePath", None)


def inspect_release(root: str | os.PathLike[str] | None = None) -> ReleaseInfo:
    base = (Path(root) if root is not None else RELEASE_ROOT).resolve()
    manifest_path = base / BUILD_FILE
    market = base / MARKET_DIR
    if not manifest_path.is_file():
        raise SetupError(
            f"未找到发布包清单 {manifest_path}。请从解压后的 Windows 发布包目录运行 windows_setup.py。"
        )
    try:
        manifest = json.loads(manifest_path.read_text(encoding="utf8"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        raise SetupError(f"无法读取发布包清单 {manifest_path}：{exc}。请重新解压完整发布包。") from exc
    if not isinstance(manifest, dict):
        raise SetupError("BUILD.json 格式无效：顶层必须是 JSON 对象。请重新解压完整发布包。")
    version = manifest.get("version")
    digest = manifest.get("market_digest")
    if not isinstance(version, str) or not VERSION_RE.fullmatch(version):
        raise SetupError("BUILD.json 中的 version 无效。请重新解压完整发布包。")
    if not isinstance(digest, str) or not DIGEST_RE.fullmatch(digest):
        raise SetupError("BUILD.json 中的 market_digest 无效。请重新解压完整发布包。")
    if not market.is_dir():
        raise SetupError(f"未找到发布包市场目录 {market}。请重新解压完整发布包。")
    try:
        actual = recover.fingerprint(market)
    except (OSError, ValueError) as exc:
        raise SetupError(f"无法校验发布包市场目录 {market}：{exc}。请重新解压完整发布包。") from exc
    if actual != digest:
        raise SetupError(
            "发布包校验失败：market 内容与 BUILD.json 中的 market_digest 不一致，可能已损坏或被修改。"
            "请重新解压完整发布包后重试。"
        )
    package = market / recover.PACKAGE
    plugin_manifest = package / "plugin.json"
    try:
        info = json.loads(plugin_manifest.read_text(encoding="utf8"))
    except OSError as exc:
        raise SetupError(f"发布包缺少 {plugin_manifest}。请重新解压完整发布包。") from exc
    except (UnicodeError, json.JSONDecodeError) as exc:
        raise SetupError(f"发布包中的插件清单无法读取：{exc}。请重新解压完整发布包。") from exc
    if (not isinstance(info, dict) or info.get("name") != "relayfinch"
            or info.get("version") != version):
        raise SetupError("发布包插件清单与 BUILD.json 的版本不一致。请重新解压完整发布包。")
    binary = package / recover.BINARY
    if not binary.is_file() or binary.stat().st_size <= 0:
        raise SetupError(f"发布包缺少可用的原生程序 {binary}。请重新解压完整发布包。")
    return ReleaseInfo(base, market, version, digest)


def open_recovery() -> recover.Recovery:
    try:
        return recover.Recovery()
    except FileNotFoundError as exc:
        raise SetupError(
            "未找到 CODEX_HOME 目录。请先启动 Codex 或设置有效的 CODEX_HOME 环境变量后重试。"
        ) from exc
    except ValueError as exc:
        raise friendly_error(exc) from exc


def _load_state(recovery: recover.Recovery) -> dict[str, object]:
    try:
        state = recovery.load()
    except (OSError, ValueError, TypeError) as exc:
        raise SetupError(
            f"无法读取安装状态文件 {recovery.state}：{exc}。请保留现场并核对恢复目录，切勿手工编辑。"
        ) from exc
    if not isinstance(state, dict) or "stable" not in state or "pending" not in state:
        raise SetupError(f"安装状态文件 {recovery.state} 格式无效，已拒绝继续操作。")
    for name in ("stable", "pending"):
        record = state.get(name)
        if record is not None and not isinstance(record, dict):
            raise SetupError(f"安装状态文件中的 {name} 记录格式无效，已拒绝继续操作。")
    return state


def check_client(home: Path) -> None:
    # Open existing binaries for write without truncating or changing them.
    # Windows denies this for loaded images and incompatible sharing modes.
    cache = home / "plugins/cache" / recover.MARKET / "relayfinch"
    if not cache.exists():
        return
    recover.plain(cache)
    for version in cache.iterdir():
        recover.plain(version)
        binary = version / recover.BINARY
        recover.plain(binary.parent)
        recover.plain(binary)
        try:
            with binary.open("r+b"):
                pass
        except FileNotFoundError:
            continue
        except PermissionError as exc:
            raise SetupError("插件仍被客户端占用或不可写。请退出使用它的客户端后重试，不会自动关闭窗口。") from exc


def check_cli(cli: Path) -> None:
    result = subprocess.run([cli, "--version"], capture_output=True, timeout=15)
    if result.returncode or not result.stdout.strip().startswith(b"codex-cli "):
        raise SetupError("无法验证原生 Codex CLI，请用 --codex 指定可运行的 codex.exe 绝对路径。")


@contextlib.contextmanager
def switching():
    recovery = open_recovery()
    try:
        with recover.exclusive(recovery.root):
            recover.idle()
            check_client(recovery.home)
            state = _load_state(recovery)
            yield recovery, state
    except SetupError:
        raise
    except (OSError, ValueError, sqlite3.Error, subprocess.SubprocessError) as exc:
        raise friendly_error(exc) from exc


def confirmation_help():
    return (
        "重新打开目标项目，在新的 Codex 会话中发送以下请求：\n"
        f"请调用 relayfinch_probe，把本次返回的 JSON 原样通过 UTF-8 标准输入传给"
        f"「{HERE / 'RelayFinch.cmd'}」的 confirm 命令，保持项目工作目录和会话标识，并核对确认结果。"
    )


def _make_staging_dir(root: Path) -> Path:
    for _ in range(10):
        candidate = root / f"setup-{secrets.token_hex(8)}"
        try:
            if os.name == "nt":
                candidate.mkdir()
            else:
                candidate.mkdir(mode=0o700)
            return candidate
        except FileExistsError:
            continue
    raise SetupError("无法创建临时安装目录，请检查 CODEX_HOME 权限和磁盘空间。")


def _cleanup_staging(path: Path | None) -> None:
    if path is None:
        return
    try:
        shutil.rmtree(path)
    except OSError:
        pass


def _prepare_install_source(recovery: recover.Recovery, release: ReleaseInfo,
                            dispatch: bool) -> tuple[Path, Path]:
    staging = _make_staging_dir(recovery.root)
    try:
        staged = staging / "market"
        build_plugin.prepare(release.market, staged, recovery.home, dispatch)
        info = recover.inspect_market(staged, recovery.home)
        if info.get("version") != release.version or info.get("dispatch") is not dispatch:
            raise SetupError("准备后的安装包版本或启动模式与目标不一致，已拒绝切换。")
        if recover.fingerprint(release.market) != release.digest:
            raise SetupError("发布包在准备过程中发生变化，已中止；请重新解压发布包后重试。")
        return staging, staged
    except SetupError:
        _cleanup_staging(staging)
        raise
    except Exception as exc:
        _cleanup_staging(staging)
        raise friendly_error(exc) from exc


def run_install(*, dispatch=False, codex_path=None, root=None):
    release = inspect_release(root)
    with switching() as (recovery, state):
        if state["pending"]:
            raise SetupError("安装尚未确认或已中断。请检查 status，确认或执行 rollback --yes。")
        with codex_environment(resolve_codex(codex_path)) as cli:
            check_cli(cli)
            staging, staged = _prepare_install_source(recovery, release, dispatch)
            try:
                recovery.run("install", staged)
            finally:
                _cleanup_staging(staging)
    return f"已安装 {release.version}，{_mode(dispatch)}，待确认。\n" + confirmation_help()


def run_rollback(*, codex_path=None):
    with switching() as (recovery, state):
        if not (state["stable"] or state["pending"]):
            raise SetupError("没有可回退的安装。")
        with codex_environment(resolve_codex(codex_path)) as cli:
            check_cli(cli)
            recovery.run("rollback")
        if state["stable"]:
            return f"已恢复稳定版本 {state['stable']['version']}。重新打开项目后请核对版本。"
        return "已取消接管，原安装保留。" if state["pending"].get("original") else "已撤销首次安装。"


def run_adopt(*, codex_path=None):
    with switching() as (recovery, state):
        if state["pending"] or state["stable"]:
            raise SetupError("已存在恢复记录，请先检查 status。")
        current, plugin = recovery.configured()
        if not current or not plugin:
            raise SetupError("没有可接管的本地安装。")
        with codex_environment(resolve_codex(codex_path)) as cli:
            check_cli(cli)
            recovery.run("adopt", current)
    return "已备份现有安装，待确认。\n" + confirmation_help()


def run_confirm(probe):
    recovery = open_recovery()
    with recover.exclusive(recovery.root):
        recovery.run("confirm", probe=probe)
        stable = recovery.load()["stable"]
        return f"确认成功，稳定版本 {stable['version']}（{_mode(stable['dispatch'])}）。"


def _mode(dispatch: object) -> str:
    if dispatch is True:
        return "委派模式（--dispatch）"
    if dispatch is False:
        return "标准模式（未启用委派）"
    return "模式未知"


def status_text(root=None, codex_path=None):
    recovery = open_recovery()
    state = _load_state(recovery)
    stable, pending = state["stable"], state["pending"]

    def describe(item):
        return f"{item['version']} {_mode(item['dispatch'])}" if item else "无"

    lines = [f"作用域: {recovery.home} / {recover.PLUGIN}",
             f"当前（stable）: {describe(stable)}", f"待确认（pending）: {describe(pending)}"]
    try:
        release = inspect_release(root)
        lines.append(f"目标版本: {release.version}，市场校验: 通过")
    except SetupError as exc:
        lines.append(f"目标版本: 不可用，市场校验: 失败。{exc}")
    try:
        lines.append(f"原生 Codex CLI: {resolve_codex(codex_path)}")
    except SetupError as exc:
        lines.append(str(exc))
    if pending:
        step = confirmation_help() if pending.get("ready") else "切换中断，请先回滚。"
    elif not stable and recovery.configured()[0]:
        step = "现有安装未纳入管理，请先接管并确认，再升级。"
    else:
        step = "请等待任务结束，退出使用插件的客户端后再安装或回滚。升级时请选择所需模式。"
    return "\n".join(lines + ["下一步: " + step])


def friendly_error(exc: BaseException) -> SetupError:
    if isinstance(exc, SetupError):
        return exc
    text = str(exc)
    lowered = text.lower()
    rules = (
        ("active or uncertain tasks",
         "RelayFinch 仍有运行中或状态不确定的任务。请等待任务结束并退出相关会话后重试；安装器不会自动关闭 Codex 客户端。"),
        ("ledger busy or needs recovery",
         "RelayFinch 状态账本正被占用或需要恢复。请关闭占用它的任务或窗口后重试；安装器不会自动关闭 Codex 客户端。"),
        ("unsupported ledger",
         "RelayFinch 状态账本版本不受支持或已损坏，无法安全切换；请先核对状态后重试。"),
        ("confirm or roll back first",
         "存在尚未确认或已中断的安装。请先在新会话运行 confirm，或运行 rollback --yes。"),
        ("no completed installation", "没有已完成、等待确认的安装。"),
        ("no installation to restore", "没有可回滚的安装。"),
        ("adopt existing installation first",
         "检测到现有 RelayFinch 安装但尚未由安装器接管。请先运行 adopt --yes，或按现有流程处理后再安装。"),
        ("expected existing local marketplace", "未找到可接管的现有本地 RelayFinch 市场。"),
        ("installed package mismatch",
         "当前已安装的 RelayFinch 插件未启用，或缓存与现有市场不一致，无法确认或接管；请先在 Codex 中修复现有安装。"),
        ("plugin without marketplace",
         "检测到插件配置缺少对应市场，无法安全操作；请检查 CODEX_HOME/config.toml。"),
        ("unexpected marketplace",
         "检测到未纳入管理的 RelayFinch 市场配置。为避免影响其他插件，安装器已拒绝修改；请先核对 CODEX_HOME/config.toml。"),
        ("unexpected installed version",
         "安装后的版本与目标不一致，已按恢复流程处理；请检查 Codex CLI 配置。"),
        ("damaged recovery tool", "恢复工具文件校验失败；请保留现场并重新解压发布包。"),
        ("damaged backup", "稳定版本或待确认版本的备份已损坏；请保留现场并检查恢复目录。"),
        ("invalid backup", "恢复记录无效，已拒绝继续操作。"),
        ("missing package", "安装包缺少必要的 package 目录，请重新解压完整发布包。"),
        ("source changed", "安装包在复制过程中发生变化，已中止；请重新解压发布包后重试。"),
        ("unexpected link",
         "安装包或状态目录中包含符号链接/目录联接，已拒绝操作。请使用完整解压的发布包。"),
        ("unsupported platform", "当前平台或架构不受支持（仅支持 Windows x64）。"),
        ("wrong platform, launch mode or codex_home",
         "安装包与当前平台、启动模式或 CODEX_HOME 不匹配，请重新解压匹配当前用户的发布包。"),
        ("unexpected plugin", "安装包中的插件清单不符合 RelayFinch 要求，请重新解压发布包。"),
        ("build the compatibility package on its target platform",
         "发布包与当前平台或架构不匹配（仅支持 Windows x64）。"),
        ("unexpected package or missing executable",
         "发布包缺少原生 relayfinch.exe 或插件清单不正确，请重新解压发布包。"),
        ("native codex cli required", "未找到可信的原生 codex.exe，请使用 --codex 指定绝对路径。"),
        ("offline self-check failed",
         "离线自检未通过，已中止切换。请确认 codex.exe 可用且未被占用后重试。"),
        ("expected matching new-session probe",
         "确认信息不匹配。请在目标项目的新会话中重新探测并确认。"),
        ("choose a destination outside the source package",
         "CODEX_HOME 不能位于发布包目录内；请将 CODEX_HOME 指向发布包之外的目录。"),
        ("use an absolute codex_home", "CODEX_HOME 必须是绝对路径。"),
        ("absolute codex_home required", "CODEX_HOME 必须是绝对路径。"),
    )
    for needle, message in rules:
        if needle in lowered:
            return SetupError(message)
    if isinstance(exc, subprocess.TimeoutExpired):
        return SetupError("codex.exe 或离线自检超时；请关闭占用程序后重试。")
    if isinstance(exc, subprocess.CalledProcessError):
        command = str(exc.cmd)
        if "self-check" in command:
            report = exc.output or b""
            if b"socket_path_too_long" in report:
                return SetupError("自检的本地通信路径过长，尚未切换。请保留旧版并联系维护者检查用户目录长度。")
            if b"missing_codex" in report:
                return SetupError("离线自检未找到 Codex，请用 --codex 指定可运行的原生 codex.exe 绝对路径。")
            return SetupError("RelayFinch 离线自检失败，已中止切换；请确认程序完整且未被占用。")
        return SetupError(f"调用 codex.exe 失败（退出码 {exc.returncode}）。请确认 Codex CLI 可正常运行。")
    if isinstance(exc, sqlite3.Error):
        return SetupError("无法只读检查 RelayFinch 状态账本（可能被占用或损坏）；请等待任务结束后重试。")
    if isinstance(exc, OSError) and getattr(exc, "winerror", None) in (193, 216):
        return SetupError("codex.exe 无法执行（可能不是当前平台或架构的原生程序）；请使用 --codex 指定正确的原生 codex.exe。")
    if isinstance(exc, PermissionError):
        return SetupError(
            f"文件被占用或权限不足（{exc}）。请关闭占用该文件的窗口或任务后重试；安装器不会自动关闭 Codex 客户端。"
        )
    if isinstance(exc, FileNotFoundError):
        return SetupError(f"找不到所需文件或目录：{exc}。请检查路径后重试。")
    if isinstance(exc, json.JSONDecodeError):
        return SetupError("输入不是有效的 JSON。请提供真实的新会话 probe JSON。")
    if isinstance(exc, (KeyError, TypeError)):
        return SetupError(f"数据格式或确认字段无效：{exc}。请重新生成真实 probe JSON 后重试。")
    if isinstance(exc, OSError):
        return SetupError(
            f"文件操作失败：{exc}。请确认文件未被占用且具有访问权限；安装器不会自动关闭 Codex 客户端。"
        )
    return SetupError(f"操作失败：{text or type(exc).__name__}")


class ChineseArgumentParser(argparse.ArgumentParser):
    def error(self, message: str) -> None:
        self.print_usage(sys.stderr)
        self.exit(2, f"错误：命令行参数无效：{message}\n")


def _add_codex_option(parser: argparse.ArgumentParser, *, suppress: bool = False) -> None:
    kwargs: dict[str, object] = {
        "metavar": "绝对路径",
        "help": "指定可信原生 codex.exe 的绝对路径（当前工作区之外）",
    }
    if suppress:
        kwargs["default"] = argparse.SUPPRESS
    parser.add_argument("--codex", **kwargs)


def build_parser() -> argparse.ArgumentParser:
    parser = ChineseArgumentParser(
        description="RelayFinch Windows 安装器：显示状态、安装、回滚、接管并确认新会话。"
    )
    _add_codex_option(parser)
    commands = parser.add_subparsers(dest="command", metavar="命令")

    status_parser = commands.add_parser("status", help="显示当前、目标、作用域和下一步")
    _add_codex_option(status_parser, suppress=True)

    install_parser = commands.add_parser("install", help="准备并切换目标版本（需 --yes）")
    install_parser.add_argument("--dispatch", action="store_true", help="启用委派模式")
    install_parser.add_argument("--yes", action="store_true", help="确认修改 RelayFinch 市场和插件")
    _add_codex_option(install_parser, suppress=True)

    rollback_parser = commands.add_parser("rollback", help="恢复稳定版本或撤销未确认安装（需 --yes）")
    rollback_parser.add_argument("--yes", action="store_true", help="确认回滚")
    _add_codex_option(rollback_parser, suppress=True)

    adopt_parser = commands.add_parser("adopt", help="接管现有本地 RelayFinch 安装（需 --yes）")
    adopt_parser.add_argument("--yes", action="store_true", help="确认接管")
    _add_codex_option(adopt_parser, suppress=True)

    confirm_parser = commands.add_parser("confirm", help="从 stdin 读取新会话真实 probe JSON 并确认")
    _add_codex_option(confirm_parser, suppress=True)
    return parser


def run_menu(codex_path: str | None = None, *, root: str | os.PathLike[str] | None = None) -> int:
    while True:
        print(status_text(root, codex_path))
        print("\n请选择操作：")
        print("  1. 安装当前发布包（标准模式）")
        print("  2. 安装当前发布包（启用委派 --dispatch）")
        print("  3. 回滚到稳定版本 / 取消未确认安装")
        print("  4. 接管现有本地安装（adopt）")
        print("  5. 刷新状态")
        print("  0. 退出")
        try:
            choice = input("请选择 [0-5]：").strip()
        except (EOFError, KeyboardInterrupt):
            print("未执行任何操作，已退出。")
            return 0
        if choice in ("0", "q", "Q"):
            print("已退出。")
            return 0
        if choice == "5":
            continue
        if choice not in ("1", "2", "3", "4"):
            print("无效选择，请输入 0-5。")
            continue
        labels = {"1": "安装（标准模式）", "2": "安装（委派模式）", "3": "回滚/取消", "4": "接管现有安装"}
        try:
            confirmation = input(f"确认执行{labels[choice]}？输入 YES 继续：").strip()
        except (EOFError, KeyboardInterrupt):
            print("已取消，未修改任何配置。")
            return 0
        if confirmation.upper() != "YES" and confirmation != "确认":
            print("已取消，未修改任何配置。")
            continue
        try:
            if choice == "1":
                print(run_install(dispatch=False, codex_path=codex_path, root=root))
            elif choice == "2":
                print(run_install(dispatch=True, codex_path=codex_path, root=root))
            elif choice == "3":
                print(run_rollback(codex_path=codex_path))
            else:
                print(run_adopt(codex_path=codex_path))
        except Exception as exc:
            print(f"错误：{friendly_error(exc)}")


def _configure_stdio() -> None:
    for stream in (sys.stdin, sys.stdout, sys.stderr):
        try:
            if stream is not None and hasattr(stream, "reconfigure"):
                stream.reconfigure(encoding="utf-8", errors="replace")
        except (OSError, ValueError):
            pass


def main(argv: list[str] | None = None) -> int:
    _configure_stdio()
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        if args.command is None:
            return run_menu(codex_path=args.codex)
        if args.command == "status":
            print(status_text(codex_path=args.codex))
            return 0
        if args.command in ("install", "rollback", "adopt") and not args.yes:
            print(
                "错误：该操作会修改 Codex 的 RelayFinch 市场或插件配置。"
                "请确认后添加 --yes 再重试；安装器不会自动关闭 Codex 客户端。",
                file=sys.stderr,
            )
            return 2
        if args.command == "install":
            print(run_install(dispatch=args.dispatch, codex_path=args.codex))
            return 0
        if args.command == "rollback":
            print(run_rollback(codex_path=args.codex))
            return 0
        if args.command == "adopt":
            print(run_adopt(codex_path=args.codex))
            return 0
        if args.command == "confirm":
            probe = json.load(sys.stdin)
            print(run_confirm(probe))
            return 0
        raise SetupError(f"未知命令：{args.command}")
    except KeyboardInterrupt:
        print("错误：操作被中断；请运行 status 检查当前状态并按下一步处理。", file=sys.stderr)
        return 130
    except Exception as exc:
        print(f"错误：{friendly_error(exc)}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
