#!/usr/bin/env python3
"""Stream Deck OBS - PC-n es tableten azonos felületű, helyi vezérlő.

A program Windowson konzolablak nélkül indítható a StreamDeck.vbs fájllal.
A tablet ugyanazt a rögzített 960x540-es felületet kapja, mint a PC-s ablak;
csak a teljes felület skálázódik a képernyőhöz, a design nem valtozik.
"""

from __future__ import annotations

import argparse
import base64
import copy
import ctypes
import hashlib
import hmac
import json
import logging
import os
import re
import secrets as secrets_module
import socket
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid
import webbrowser
from functools import wraps
from logging.handlers import RotatingFileHandler
from pathlib import Path
from typing import Any, Callable
from urllib.parse import urlparse

from flask import Flask, Response, jsonify, redirect, request

VERSION = "1.0.0"
STAGE_WIDTH = 960
STAGE_HEIGHT = 540

if getattr(sys, "frozen", False):
    APP_DIR = Path(sys.executable).resolve().parent
else:
    APP_DIR = Path(__file__).resolve().parent

CONFIG_PATH = APP_DIR / "stream_config.json"
SECRETS_PATH = APP_DIR / "secrets.json"
OBS_SECRETS_PATH = APP_DIR / "obs_secrets.json"  # régi verzió kompatibilitás
RUNTIME_PATH = APP_DIR / ".stream_deck_runtime.json"
LOG_DIR = APP_DIR / "logs"

app = Flask(__name__)
app.config["MAX_CONTENT_LENGTH"] = 256 * 1024

logger = logging.getLogger("stream_deck")
_lock = threading.RLock()
_config_cache: dict[str, Any] | None = None
_config_mtime: float | None = None
_config_error: str | None = None
_last_press: dict[str, float] = {}
_server = None
_server_thread: threading.Thread | None = None
_server_port: int | None = None


DEFAULT_CONFIG: dict[str, Any] = {
    "version": 2,
    "cols": 4,
    "rows": 2,
    "active_page": "live",
    "server": {"port": 5000, "allow_lan": True},
    "obs": {"host": "127.0.0.1", "port": 4455, "enabled": True},
    "pages": {
        "live": {
            "title": "Stream",
            "buttons": {
                "0": {"label": "LIVE START/STOP", "color": "#dc2626", "mode": "obs", "obs_action": "stream_toggle", "confirm": True},
                "1": {"label": "REC START/STOP", "color": "#ea580c", "mode": "obs", "obs_action": "record_toggle", "confirm": True},
                "2": {"label": "OBS: JÁTÉK", "color": "#3e63dd", "mode": "obs", "obs_action": "scene", "scene": "Játék"},
                "3": {"label": "OBS: CHAT", "color": "#30a46c", "mode": "obs", "obs_action": "scene", "scene": "Chat"},
                "4": {"label": "MIC NÉMÍT", "color": "#e5484d", "mode": "obs", "obs_action": "mute_toggle", "input_name": "Mic/Aux"},
                "5": {"label": "REPLAY MENTÉS", "color": "#f59e0b", "mode": "obs", "obs_action": "replay_save"},
                "6": {"label": "HANGERŐ -", "color": "#52525b", "mode": "keys", "keys": ["volumedown"]},
                "7": {"label": "HANGERŐ +", "color": "#52525b", "mode": "keys", "keys": ["volumeup"]},
            },
        },
        "media": {
            "title": "Audio",
            "buttons": {
                "0": {"label": "MÉDIA PLAY", "color": "#8b5cf6", "mode": "keys", "keys": ["playpause"]},
                "1": {"label": "ELŐZŐ", "color": "#6366f1", "mode": "keys", "keys": ["prevtrack"]},
                "2": {"label": "KÖVETKEZŐ", "color": "#6366f1", "mode": "keys", "keys": ["nexttrack"]},
                "3": {"label": "NÉMÍTÁS", "color": "#e5484d", "mode": "keys", "keys": ["volumemute"]},
                "4": {"label": "KLIP (ALT+F10)", "color": "#f59e0b", "mode": "keys", "keys": ["alt", "f10"]},
                "5": {"label": "OBS: BRB", "color": "#eab308", "mode": "obs", "obs_action": "scene", "scene": "BRB"},
                "6": {"label": "HANGERŐ -", "color": "#52525b", "mode": "keys", "keys": ["volumedown"]},
                "7": {"label": "HANGERŐ +", "color": "#52525b", "mode": "keys", "keys": ["volumeup"]},
            },
        },
        "quick": {
            "title": "Gyorsgombok",
            "buttons": {
                "0": {"label": "MIC NÉMÍT", "color": "#e5484d", "mode": "keys", "keys": ["ctrl", "shift", "m"]},
                "1": {"label": "OBS: JÁTÉK", "color": "#3e63dd", "mode": "keys", "keys": ["ctrl", "alt", "1"]},
                "2": {"label": "OBS: CHAT", "color": "#30a46c", "mode": "keys", "keys": ["ctrl", "alt", "2"]},
                "3": {"label": "KLIP MENTÉS", "color": "#f59e0b", "mode": "keys", "keys": ["alt", "f10"]},
                "4": {"label": "MÉDIA PLAY", "color": "#8b5cf6", "mode": "keys", "keys": ["playpause"]},
                "5": {"label": "HANGERŐ -", "color": "#52525b", "mode": "keys", "keys": ["volumedown"]},
                "6": {"label": "HANGERŐ +", "color": "#52525b", "mode": "keys", "keys": ["volumeup"]},
                "7": {"label": "ZÁROLÁS", "color": "#27272a", "mode": "keys", "keys": ["win", "l"], "confirm": True},
            },
        },
        "tools": {
            "title": "Eszközök",
            "buttons": {
                "0": {"label": "JEGYZETTÖMB", "color": "#0ea5e9", "mode": "shell", "cmd_key": "notepad"},
                "1": {"label": "SZÁMOLÓGÉP", "color": "#10b981", "mode": "shell", "cmd_key": "calc"},
                "2": {"label": "INTÉZŐ", "color": "#eab308", "mode": "shell", "cmd_key": "explorer"},
                "3": {"label": "WEBHOOK", "color": "#ec4899", "mode": "webhook", "url": "http://127.0.0.1:8123/api/events/deck", "method": "POST", "secret_ref": "ha_main"},
                "4": {"label": "GITHUB", "color": "#6366f1", "mode": "url", "url": "https://github.com"},
                "5": {"label": "NÉMÍTÁS", "color": "#71717a", "mode": "keys", "keys": ["volumemute"]},
                "6": {"label": "KÖVETKEZŐ", "color": "#71717a", "mode": "keys", "keys": ["nexttrack"]},
                "7": {"label": "ELŐZŐ", "color": "#71717a", "mode": "keys", "keys": ["prevtrack"]},
            },
        },
    },
}

OBS_ACTIONS = {"stream_toggle", "record_toggle", "replay_save", "scene", "mute_toggle"}
SHELL_COMMANDS: dict[str, list[str]] = {
    "notepad": ["notepad.exe"],
    "calc": ["calc.exe"],
    "explorer": ["explorer.exe"],
    "taskmgr": ["taskmgr.exe"],
    "control": ["control.exe"],
    "snipping": ["SnippingTool.exe"],
}
SHELL_LABELS = {
    "notepad": "Jegyzettömb",
    "calc": "Számológép",
    "explorer": "Fájlkezelő",
    "taskmgr": "Feladatkezelő",
    "control": "Vezérlőpult",
    "snipping": "Képmetsző",
}

VK_MAP: dict[str, int] = {
    "ctrl": 0x11, "control": 0x11, "shift": 0x10, "alt": 0x12,
    "win": 0x5B, "meta": 0x5B, "enter": 0x0D, "space": 0x20,
    "tab": 0x09, "esc": 0x1B, "escape": 0x1B, "backspace": 0x08,
    "delete": 0x2E, "insert": 0x2D, "home": 0x24, "end": 0x23,
    "pageup": 0x21, "pagedown": 0x22,
    "up": 0x26, "down": 0x28, "left": 0x25, "right": 0x27,
    "capslock": 0x14, "numlock": 0x90, "scrolllock": 0x91,
    "printscreen": 0x2C, "pause": 0x13,
    "playpause": 0xB3, "stopmedia": 0xB2,
    "volumedown": 0xAE, "volumeup": 0xAF, "volumemute": 0xAD,
    "nexttrack": 0xB0, "prevtrack": 0xB1,
    "minus": 0xBD, "plus": 0xBB, "comma": 0xBC, "period": 0xBE,
    "slash": 0xBF, "backslash": 0xDC, "semicolon": 0xBA,
    "apostrophe": 0xDE, "bracketleft": 0xDB, "bracketright": 0xDD,
    "grave": 0xC0,
    **{chr(c): c - 32 for c in range(ord("a"), ord("z") + 1)},
    **{chr(c): c for c in range(ord("0"), ord("9") + 1)},
    **{f"f{i}": 0x6F + i for i in range(1, 25)},
    **{f"num{i}": 0x60 + i for i in range(10)},
}
EXTENDED_VKS = {
    0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2C, 0x2D, 0x2E,
    0x5B, 0x5C, 0xAD, 0xAE, 0xAF, 0xB0, 0xB1, 0xB2, 0xB3,
}
KNOWN_KEYS = set(VK_MAP)


# ---------------------------------------------------------------------------
# Általános segédek, naplózás, titkok
# ---------------------------------------------------------------------------

def setup_logging(console: bool = False) -> None:
    if logger.handlers:
        return
    logger.setLevel(logging.INFO)
    formatter = logging.Formatter("%(asctime)s %(levelname)s %(message)s")
    try:
        LOG_DIR.mkdir(parents=True, exist_ok=True)
        handler = RotatingFileHandler(
            LOG_DIR / "stream_deck.log", maxBytes=512_000, backupCount=3, encoding="utf-8"
        )
        handler.setFormatter(formatter)
        logger.addHandler(handler)
    except OSError:
        pass
    if console:
        stream = logging.StreamHandler()
        stream.setFormatter(formatter)
        logger.addHandler(stream)
    logger.propagate = False


def _atomic_write_json(path: Path, data: dict[str, Any], private: bool = False) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_name(path.name + ".tmp")
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(data, f, indent=2, ensure_ascii=False)
        f.write("\n")
    os.replace(tmp, path)
    if private:
        try:
            os.chmod(path, 0o600)
        except OSError:
            pass


def _read_json_file(path: Path) -> dict[str, Any]:
    with open(path, "r", encoding="utf-8-sig") as f:
        data = json.load(f)
    if not isinstance(data, dict):
        raise ValueError(f"{path.name}: a gyökérnek objektumnak kell lennie")
    return data


def load_secrets() -> dict[str, str]:
    """Titkok betöltése értékek naplózása nélkül.

    Az új formátum a secrets.json. A regi obs_secrets.json obs_password
    mezőjét is elfogadjuk, hogy a korábbi beállítás ne vesszen el.
    """
    result: dict[str, str] = {}
    if SECRETS_PATH.exists():
        try:
            for key, value in _read_json_file(SECRETS_PATH).items():
                if isinstance(value, str):
                    result[str(key)] = value
        except Exception as exc:
            logger.warning("A secrets.json nem olvasható: %s", exc)
    if not result.get("obs_password") and OBS_SECRETS_PATH.exists():
        try:
            old = _read_json_file(OBS_SECRETS_PATH)
            if isinstance(old.get("obs_password"), str):
                result["obs_password"] = old["obs_password"]
        except Exception as exc:
            logger.warning("Az obs_secrets.json nem olvasható: %s", exc)
    return result


def ensure_admin_token() -> str:
    """Első indításkor párosítási tokent generál, meglévő titkot nem ír felül."""
    with _lock:
        secrets = load_secrets()
        token = secrets.get("admin_token", "").strip()
        if token:
            return token
        token = secrets_module.token_urlsafe(24)
        # Csak a secrets.json saját mezőit írjuk vissza. Ha a fájl hibás,
        # előbb készül róla biztonsági másolat, nem tűnik el nyomtalanul.
        existing: dict[str, Any] = {}
        if SECRETS_PATH.exists():
            try:
                existing = _read_json_file(SECRETS_PATH)
            except Exception:
                backup = SECRETS_PATH.with_name(
                    f"secrets.invalid-{time.strftime('%Y%m%d-%H%M%S')}.json"
                )
                try:
                    os.replace(SECRETS_PATH, backup)
                    logger.warning("Hibás secrets.json biztonsági másolata: %s", backup.name)
                except OSError:
                    existing = {}
        existing["admin_token"] = token
        existing.setdefault("obs_password", secrets.get("obs_password", ""))
        existing.setdefault("ha_main", secrets.get("ha_main", ""))
        _atomic_write_json(SECRETS_PATH, existing, private=True)
        return token


def get_local_ip() -> str:
    sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        sock.connect(("8.8.8.8", 80))
        return str(sock.getsockname()[0])
    except OSError:
        return "127.0.0.1"
    finally:
        sock.close()


# ---------------------------------------------------------------------------
# Konfiguráció ellenőrzése és migrációja
# ---------------------------------------------------------------------------

def _clamp_int(value: Any, default: int, minimum: int, maximum: int, field: str) -> int:
    try:
        number = int(value)
    except (TypeError, ValueError):
        raise ValueError(f"Hibás szám: {field}") from None
    return max(minimum, min(maximum, number))


def _as_bool(value: Any, default: bool = False) -> bool:
    if isinstance(value, bool):
        return value
    if isinstance(value, str):
        return value.strip().lower() in {"1", "true", "yes", "igen", "on"}
    if value is None:
        return default
    return bool(value)


def _clean_color(value: Any) -> str:
    color = str(value or "#3e63dd").strip().lower()
    if re.fullmatch(r"#[0-9a-f]{3}", color):
        color = "#" + "".join(ch * 2 for ch in color[1:])
    if not re.fullmatch(r"#[0-9a-f]{6}", color):
        return "#3e63dd"
    return color


def _clean_url(value: Any, field: str = "URL") -> str:
    url = str(value or "").strip()
    parsed = urlparse(url)
    if parsed.scheme not in {"http", "https"} or not parsed.netloc:
        raise ValueError(f"Hibás {field}: csak http:// vagy https:// cím adható meg")
    if any(ch.isspace() for ch in url):
        raise ValueError(f"Hibás {field}: szóköz nem lehet benne")
    return url[:500]


def _clean_keys(value: Any) -> list[str]:
    if isinstance(value, str):
        raw_keys = [part.strip().lower() for part in value.split("+") if part.strip()]
    elif isinstance(value, list):
        raw_keys = [str(part).strip().lower() for part in value if str(part).strip()]
    else:
        raw_keys = []
    keys: list[str] = []
    for key in raw_keys:
        if key not in keys:
            keys.append(key)
    if not keys:
        raise ValueError("Hotkey módban legalább egy billentyű kell")
    if len(keys) > 6:
        raise ValueError("Legfeljebb 6 billentyű lehet egy kombinációban")
    unknown = [key for key in keys if key not in KNOWN_KEYS and len(key) != 1]
    if unknown:
        raise ValueError(f"Ismeretlen billentyű: {', '.join(unknown)}")
    return keys


def _sanitize_button(raw: Any, idx: int) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise ValueError(f"A(z) {idx + 1}. gomb beállítása hibás")
    mode = str(raw.get("mode") or raw.get("type") or "keys").strip().lower()
    mode = {
        "hotkey": "keys",
        "media": "keys",
        "shell_ref": "shell",
        "api_ref": "webhook",
        "api": "webhook",
    }.get(mode, mode)
    if mode not in {"obs", "keys", "shell", "url", "webhook"}:
        raise ValueError(f"Ismeretlen gombmód: {mode}")

    label = str(raw.get("label") or f"GOMB {idx + 1}").strip()[:32] or f"GOMB {idx + 1}"
    out: dict[str, Any] = {
        "label": label,
        "color": _clean_color(raw.get("color")),
        "mode": mode,
    }

    if mode == "obs":
        action = str(raw.get("obs_action") or "stream_toggle").strip()
        if action not in OBS_ACTIONS:
            raise ValueError(f"Ismeretlen OBS művelet: {action}")
        out["obs_action"] = action
        if action == "scene":
            scene = str(raw.get("scene") or "").strip()[:80]
            if not scene:
                raise ValueError(f"Hiányzik az OBS jelenet neve: {label}")
            out["scene"] = scene
        elif action == "mute_toggle":
            out["input_name"] = str(raw.get("input_name") or "Mic/Aux").strip()[:80] or "Mic/Aux"
    elif mode == "keys":
        out["keys"] = _clean_keys(raw.get("keys"))
    elif mode == "shell":
        cmd_key = str(raw.get("cmd_key") or "").strip().lower()
        if cmd_key not in SHELL_COMMANDS:
            raise ValueError(f"Nem engedélyezett program: {cmd_key or '(üres)'}")
        out["cmd_key"] = cmd_key
    elif mode == "url":
        out["url"] = _clean_url(raw.get("url"), "webcím")
    elif mode == "webhook":
        out["url"] = _clean_url(raw.get("url"), "webhook cím")
        method = str(raw.get("method") or "POST").strip().upper()
        if method not in {"GET", "POST"}:
            raise ValueError("A webhook csak GET vagy POST lehet")
        out["method"] = method
        secret_ref = str(raw.get("secret_ref") or "").strip()
        if secret_ref and not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", secret_ref):
            raise ValueError("Hibás secret_ref nev")
        if secret_ref:
            out["secret_ref"] = secret_ref

    default_confirm = (
        (mode == "obs" and out.get("obs_action") in {"stream_toggle", "record_toggle"})
        or (mode == "keys" and out.get("keys") == ["win", "l"])
    )
    if _as_bool(raw.get("confirm"), default_confirm):
        out["confirm"] = True
    return out


def _sanitize_config(raw: Any) -> dict[str, Any]:
    if not isinstance(raw, dict):
        raise ValueError("A konfiguráció gyökerének objektumnak kell lennie")
    cols = _clamp_int(raw.get("cols", 4), 4, 2, 6, "cols")
    rows = _clamp_int(raw.get("rows", 2), 2, 1, 4, "rows")
    slot_count = cols * rows

    server_raw = raw.get("server") if isinstance(raw.get("server"), dict) else {}
    server_cfg = {
        "port": _clamp_int(server_raw.get("port", 5000), 5000, 1024, 65535, "server.port"),
        "allow_lan": _as_bool(server_raw.get("allow_lan"), True),
    }

    obs_raw = raw.get("obs") if isinstance(raw.get("obs"), dict) else {}
    obs_host = str(obs_raw.get("host") or "127.0.0.1").strip()
    if not obs_host or any(ch.isspace() for ch in obs_host) or "://" in obs_host:
        raise ValueError("Hibás OBS host")
    obs_cfg = {
        "host": obs_host[:255],
        "port": _clamp_int(obs_raw.get("port", 4455), 4455, 1, 65535, "obs.port"),
        "enabled": _as_bool(obs_raw.get("enabled"), True),
    }

    raw_pages = raw.get("pages")
    if not isinstance(raw_pages, dict) or not raw_pages:
        raise ValueError("Legalább egy oldal szükséges")
    if len(raw_pages) > 8:
        raise ValueError("Legfeljebb 8 oldal lehet")

    pages: dict[str, Any] = {}
    for pid_raw, page_raw in raw_pages.items():
        pid = re.sub(r"[^a-z0-9_-]", "", str(pid_raw).lower())[:24]
        if not pid:
            raise ValueError("Hibás oldalazonosító")
        if pid in pages:
            raise ValueError(f"Ismétlődő oldalazonosító: {pid}")
        if not isinstance(page_raw, dict):
            raise ValueError(f"Hibás oldal: {pid}")
        title = str(page_raw.get("title") or pid).strip()[:24] or pid
        raw_buttons = page_raw.get("buttons") or {}
        items: list[tuple[Any, Any]]
        if isinstance(raw_buttons, list):
            items = list(enumerate(raw_buttons))
        elif isinstance(raw_buttons, dict):
            items = list(raw_buttons.items())
        else:
            raise ValueError(f"Hibás gombok az oldalon: {title}")
        buttons: dict[str, Any] = {}
        for key, button in items:
            try:
                idx = int(key)
            except (TypeError, ValueError):
                raise ValueError(f"Hibás gombpozicio: {key}") from None
            if not 0 <= idx < slot_count:
                raise ValueError(f"A gombpozíció kívül esik a rácson: {idx}")
            if button is None:
                continue
            buttons[str(idx)] = _sanitize_button(button, idx)
        pages[pid] = {"title": title, "buttons": buttons}

    active_page = str(raw.get("active_page") or next(iter(pages)))
    if active_page not in pages:
        active_page = next(iter(pages))
    return {
        "version": 2,
        "cols": cols,
        "rows": rows,
        "active_page": active_page,
        "server": server_cfg,
        "obs": obs_cfg,
        "pages": pages,
    }


def save_config(cfg: dict[str, Any]) -> dict[str, Any]:
    global _config_cache, _config_mtime, _config_error
    with _lock:
        clean = _sanitize_config(cfg)
        _atomic_write_json(CONFIG_PATH, clean)
        _config_cache = copy.deepcopy(clean)
        _config_mtime = CONFIG_PATH.stat().st_mtime
        _config_error = None
        return copy.deepcopy(clean)


def load_config() -> dict[str, Any]:
    global _config_cache, _config_mtime, _config_error
    with _lock:
        if not CONFIG_PATH.exists():
            return save_config(copy.deepcopy(DEFAULT_CONFIG))
        try:
            mtime = CONFIG_PATH.stat().st_mtime
        except OSError:
            return copy.deepcopy(_config_cache or DEFAULT_CONFIG)
        if _config_cache is not None and mtime == _config_mtime:
            return copy.deepcopy(_config_cache)
        try:
            clean = _sanitize_config(_read_json_file(CONFIG_PATH))
            _config_cache = clean
            _config_mtime = mtime
            _config_error = None
            return copy.deepcopy(clean)
        except Exception as exc:
            # Nem írjuk felül csendben a felhasználó fájlját alapbeállítással.
            _config_error = str(exc)
            logger.warning("Hibás stream_config.json: %s", exc)
            return copy.deepcopy(_config_cache or DEFAULT_CONFIG)


# ---------------------------------------------------------------------------
# Windows billentyűkombináció (csak Windowson töltődik be)
# ---------------------------------------------------------------------------

INPUT_KEYBOARD = 1
KEYEVENTF_KEYUP = 0x0002
KEYEVENTF_EXTENDEDKEY = 0x0001
ULONG_PTR = ctypes.c_ulonglong if ctypes.sizeof(ctypes.c_void_p) == 8 else ctypes.c_ulong


class KEYBDINPUT(ctypes.Structure):
    _fields_ = [
        ("wVk", ctypes.c_ushort), ("wScan", ctypes.c_ushort),
        ("dwFlags", ctypes.c_ulong), ("time", ctypes.c_ulong),
        ("dwExtraInfo", ULONG_PTR),
    ]


class MOUSEINPUT(ctypes.Structure):
    _fields_ = [
        ("dx", ctypes.c_long), ("dy", ctypes.c_long),
        ("mouseData", ctypes.c_ulong), ("dwFlags", ctypes.c_ulong),
        ("time", ctypes.c_ulong), ("dwExtraInfo", ULONG_PTR),
    ]


class HARDWAREINPUT(ctypes.Structure):
    _fields_ = [("uMsg", ctypes.c_ulong), ("wParamL", ctypes.c_ushort), ("wParamH", ctypes.c_ushort)]


class INPUT_UNION(ctypes.Union):
    _fields_ = [("mi", MOUSEINPUT), ("ki", KEYBDINPUT), ("hi", HARDWAREINPUT)]


class INPUT(ctypes.Structure):
    _fields_ = [("type", ctypes.c_ulong), ("u", INPUT_UNION)]


_user32 = None


def _windows_user32():
    global _user32
    if os.name != "nt":
        raise RuntimeError("A billentyűkombinációk csak Windowson működnek")
    if _user32 is None:
        user32 = ctypes.WinDLL("user32", use_last_error=True)  # type: ignore[attr-defined]
        user32.SendInput.argtypes = (ctypes.c_uint, ctypes.POINTER(INPUT), ctypes.c_int)
        user32.SendInput.restype = ctypes.c_uint
        user32.VkKeyScanW.argtypes = (ctypes.c_wchar,)
        user32.VkKeyScanW.restype = ctypes.c_short
        _user32 = user32
    return _user32


def _resolve_key_sequence(keys: list[str], user32: Any) -> list[int]:
    sequence: list[int] = []
    for key_name in keys:
        key = key_name.strip().lower()
        if key in VK_MAP:
            sequence.append(VK_MAP[key])
        elif len(key) == 1:
            scanned = int(user32.VkKeyScanW(key))
            if scanned == -1:
                raise ValueError(f"Ismeretlen billentyű: {key_name}")
            # A felső bájt jelzi a szükséges módosítókat (Shift/Ctrl/Alt).
            modifiers = (scanned >> 8) & 0xFF
            for bit, vk in ((1, VK_MAP["shift"]), (2, VK_MAP["ctrl"]), (4, VK_MAP["alt"])):
                if modifiers & bit and vk not in sequence:
                    sequence.append(vk)
            sequence.append(scanned & 0xFF)
        else:
            raise ValueError(f"Ismeretlen billentyű: {key_name}")
    return sequence


def _make_key_input(vk: int, is_up: bool) -> INPUT:
    flags = KEYEVENTF_KEYUP if is_up else 0
    if vk in EXTENDED_VKS:
        flags |= KEYEVENTF_EXTENDEDKEY
    inp = INPUT()
    inp.type = INPUT_KEYBOARD
    inp.u.ki = KEYBDINPUT(wVk=vk, wScan=0, dwFlags=flags, time=0, dwExtraInfo=0)
    return inp


def send_combo(keys: list[str]) -> None:
    user32 = _windows_user32()
    vks = _resolve_key_sequence(keys, user32)
    pressed: list[int] = []
    try:
        for vk in vks:
            arr = (INPUT * 1)(_make_key_input(vk, is_up=False))
            if user32.SendInput(1, arr, ctypes.sizeof(INPUT)) != 1:
                raise RuntimeError(f"SendInput hiba a billentyű lenyomásakor (vk={hex(vk)})")
            pressed.append(vk)
            time.sleep(0.015)
    finally:
        # Hiba esetén is felengedjük, ami lenyomva maradt.
        for vk in reversed(pressed):
            arr = (INPUT * 1)(_make_key_input(vk, is_up=True))
            user32.SendInput(1, arr, ctypes.sizeof(INPUT))
            time.sleep(0.01)


# ---------------------------------------------------------------------------
# OBS WebSocket 5.x kliens (külső függőség nélkül)
# ---------------------------------------------------------------------------

class BufferedSocket:
    """A HTTP-kézfogás után megmaradt bájtokat sem veszíti el."""

    def __init__(self, sock: socket.socket, initial: bytes = b"") -> None:
        self.sock = sock
        self.buffer = bytearray(initial)

    def recv_exact(self, count: int) -> bytes:
        while len(self.buffer) < count:
            chunk = self.sock.recv(max(4096, count - len(self.buffer)))
            if not chunk:
                raise RuntimeError("Az OBS kapcsolat bontva lett")
            self.buffer.extend(chunk)
        result = bytes(self.buffer[:count])
        del self.buffer[:count]
        return result


def _ws_send_frame(sock: socket.socket, payload: bytes, opcode: int = 0x1) -> None:
    mask = os.urandom(4)
    masked = bytes(byte ^ mask[i % 4] for i, byte in enumerate(payload))
    header = bytearray([0x80 | opcode])
    length = len(masked)
    if length < 126:
        header.append(0x80 | length)
    elif length < 65536:
        header.append(0x80 | 126)
        header.extend(length.to_bytes(2, "big"))
    else:
        header.append(0x80 | 127)
        header.extend(length.to_bytes(8, "big"))
    sock.sendall(bytes(header) + mask + masked)


def _ws_recv_message(reader: BufferedSocket) -> str:
    """Egy teljes szöveges üzenetet ad vissza, töredékeket is összerak."""
    fragments: list[bytes] = []
    fragmented = False
    for _ in range(100):
        first, second = reader.recv_exact(2)
        fin = bool(first & 0x80)
        opcode = first & 0x0F
        masked = bool(second & 0x80)
        length = second & 0x7F
        if length == 126:
            length = int.from_bytes(reader.recv_exact(2), "big")
        elif length == 127:
            length = int.from_bytes(reader.recv_exact(8), "big")
        if length > 10 * 1024 * 1024:
            raise RuntimeError("Túl nagy OBS üzenet")
        mask_key = reader.recv_exact(4) if masked else b""
        payload = reader.recv_exact(length) if length else b""
        if masked:
            payload = bytes(byte ^ mask_key[i % 4] for i, byte in enumerate(payload))

        if opcode == 0x9:  # ping -> pong, azonos tartalommal
            _ws_send_frame(reader.sock, payload, opcode=0xA)
            continue
        if opcode == 0xA:  # pong
            continue
        if opcode == 0x8:
            raise RuntimeError("Az OBS lezárta a kapcsolatot")
        if opcode in {0x1, 0x2}:
            if fragmented:
                raise RuntimeError("Hibás OBS WebSocket töredék")
            if fin:
                return payload.decode("utf-8", errors="replace")
            fragments = [payload]
            fragmented = True
            continue
        if opcode == 0x0:
            if not fragmented:
                raise RuntimeError("Váratlan OBS WebSocket folytatókeret")
            fragments.append(payload)
            if fin:
                return b"".join(fragments).decode("utf-8", errors="replace")
            continue
        raise RuntimeError(f"Ismeretlen OBS WebSocket opcode: {opcode}")
    raise RuntimeError("Túl sok OBS WebSocket keret")


def _ws_recv_json(reader: BufferedSocket) -> dict[str, Any]:
    return json.loads(_ws_recv_message(reader))


def _obs_auth_string(password: str, salt: str, challenge: str) -> str:
    secret = base64.b64encode(hashlib.sha256((password + salt).encode("utf-8")).digest())
    return base64.b64encode(
        hashlib.sha256(secret + challenge.encode("utf-8")).digest()
    ).decode("ascii")


def obs_requests(
    host: str,
    port: int,
    requests_list: list[tuple[str, dict[str, Any] | None]],
    allow_partial: bool = False,
    timeout: float = 3.0,
) -> list[dict[str, Any]]:
    """Egy vagy több OBS kérést küld egyetlen kapcsolaton."""
    if not requests_list:
        return []
    password = load_secrets().get("obs_password", "")
    try:
        sock = socket.create_connection((host, int(port)), timeout=timeout)
    except ConnectionRefusedError as exc:
        raise RuntimeError("Az OBS nem fut, vagy a WebSocket szerver ki van kapcsolva") from exc
    except (TimeoutError, socket.timeout) as exc:
        raise RuntimeError("Az OBS nem válaszolt időben") from exc
    except OSError as exc:
        raise RuntimeError(f"Az OBS nem érhető el: {exc.strerror or exc}") from exc
    sock.settimeout(timeout)
    try:
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        handshake = (
            f"GET / HTTP/1.1\r\nHost: {host}:{port}\r\nUpgrade: websocket\r\n"
            f"Connection: Upgrade\r\nSec-WebSocket-Key: {key}\r\n"
            "Sec-WebSocket-Version: 13\r\n\r\n"
        )
        sock.sendall(handshake.encode("ascii"))
        raw = b""
        while b"\r\n\r\n" not in raw:
            part = sock.recv(4096)
            if not part:
                raise RuntimeError("Az OBS WebSocket kézfogás sikertelen")
            raw += part
            if len(raw) > 65536:
                raise RuntimeError("Túl nagy OBS kézfogási válasz")
        header, leftover = raw.split(b"\r\n\r\n", 1)
        status_line = header.splitlines()[0].decode("latin1", errors="replace")
        if " 101 " not in f" {status_line} ":
            raise RuntimeError(f"OBS WebSocket HTTP hiba: {status_line}")
        reader = BufferedSocket(sock, leftover)

        hello = _ws_recv_json(reader)
        if hello.get("op") != 0:
            raise RuntimeError(f"Váratlan OBS Hello (op={hello.get('op')})")
        identify: dict[str, Any] = {
            "op": 1,
            "d": {"rpcVersion": 1, "eventSubscriptions": 0},
        }
        auth_info = (hello.get("d") or {}).get("authentication")
        if auth_info:
            if not password:
                raise RuntimeError("OBS jelszó szükséges a secrets.json fájlban")
            identify["d"]["authentication"] = _obs_auth_string(
                password, auth_info["salt"], auth_info["challenge"]
            )
        _ws_send_frame(sock, json.dumps(identify).encode("utf-8"))
        identified = _ws_recv_json(reader)
        if identified.get("op") != 2:
            raise RuntimeError("Az OBS azonosítás sikertelen (rossz jelszó?)")

        request_ids = [str(uuid.uuid4()) for _ in requests_list]
        if len(requests_list) == 1:
            request_type, request_data = requests_list[0]
            message = {
                "op": 6,
                "d": {
                    "requestType": request_type,
                    "requestId": request_ids[0],
                    "requestData": request_data or {},
                },
            }
            expected_op = 7
        else:
            message = {
                "op": 8,
                "d": {
                    "requestId": str(uuid.uuid4()),
                    "haltOnFailure": False,
                    "executionType": 0,
                    "requests": [
                        {
                            "requestType": request_type,
                            "requestId": request_id,
                            "requestData": request_data or {},
                        }
                        for (request_type, request_data), request_id in zip(requests_list, request_ids)
                    ],
                },
            }
            expected_op = 9
        _ws_send_frame(sock, json.dumps(message).encode("utf-8"))

        for _ in range(50):
            reply = _ws_recv_json(reader)
            if reply.get("op") == 5:  # event, nem válasz
                continue
            if reply.get("op") != expected_op:
                continue
            data = reply.get("d") or {}
            if expected_op == 7:
                if data.get("requestId") != request_ids[0]:
                    continue
                results = [data]
            else:
                results = data.get("results") or []

            by_id = {item.get("requestId"): item for item in results if isinstance(item, dict)}
            output: list[dict[str, Any]] = []
            for (request_type, _), request_id in zip(requests_list, request_ids):
                item = by_id.get(request_id)
                if item is None:
                    if allow_partial:
                        output.append({"_error": "Nincs OBS válasz"})
                        continue
                    raise RuntimeError(f"Nincs OBS válasz: {request_type}")
                status = item.get("requestStatus") or {}
                if not status.get("result"):
                    comment = status.get("comment") or "ismeretlen hiba"
                    if allow_partial:
                        output.append({"_error": f"{request_type}: {comment}"})
                        continue
                    raise RuntimeError(f"OBS hiba ({request_type}): {comment}")
                output.append(item.get("responseData") or {})
            return output
        raise RuntimeError("Az OBS nem válaszolt időben")
    finally:
        sock.close()


def obs_request(host: str, port: int, request_type: str, request_data: dict[str, Any] | None = None) -> dict[str, Any]:
    return obs_requests(host, port, [(request_type, request_data)])[0]


def execute_obs_action(button: dict[str, Any], obs_cfg: dict[str, Any]) -> dict[str, Any]:
    if not obs_cfg.get("enabled", True):
        raise RuntimeError("Az OBS vezérlés ki van kapcsolva a beállításokban")
    host = str(obs_cfg.get("host") or "127.0.0.1")
    port = int(obs_cfg.get("port") or 4455)
    action = button.get("obs_action")
    mapping: dict[str, tuple[str, dict[str, Any] | None]] = {
        "stream_toggle": ("ToggleStream", None),
        "record_toggle": ("ToggleRecord", None),
        "replay_save": ("SaveReplayBuffer", None),
        "scene": ("SetCurrentProgramScene", {"sceneName": button.get("scene", "")}),
        "mute_toggle": ("ToggleInputMute", {"inputName": button.get("input_name") or "Mic/Aux"}),
    }
    if action not in mapping:
        raise ValueError(f"Ismeretlen OBS művelet: {action}")
    request_type, request_data = mapping[str(action)]
    return obs_request(host, port, request_type, request_data)


# ---------------------------------------------------------------------------
# Gombműveletek
# ---------------------------------------------------------------------------

def execute_button(button: dict[str, Any], cfg: dict[str, Any]) -> dict[str, Any]:
    mode = button.get("mode")
    if mode == "obs":
        return {"obs": execute_obs_action(button, cfg.get("obs") or {})}
    if mode == "keys":
        keys = button.get("keys") or []
        if not keys:
            raise ValueError("Üres billentyűkombináció")
        send_combo([str(key) for key in keys])
        return {"keys": keys}
    if mode == "shell":
        cmd_key = str(button.get("cmd_key") or "")
        command = SHELL_COMMANDS.get(cmd_key)
        if not command:
            raise ValueError("Nem engedélyezett program")
        if os.name != "nt":
            raise RuntimeError("A programindító gombok Windowsra vannak beállítva")
        subprocess.Popen(command, close_fds=True)  # noqa: S603 - rögzített engedélylista
        return {"shell": cmd_key}
    if mode == "url":
        url = _clean_url(button.get("url"), "webcím")
        if not webbrowser.open(url):
            raise RuntimeError("Nem sikerült megnyitni a böngészőt")
        return {"url_opened": True}
    if mode == "webhook":
        url = _clean_url(button.get("url"), "webhook cím")
        method = str(button.get("method") or "POST").upper()
        headers = {"User-Agent": f"StreamDeckOBS/{VERSION}", "Accept": "application/json"}
        secret_ref = str(button.get("secret_ref") or "")
        if secret_ref:
            secret_value = load_secrets().get(secret_ref, "")
            if secret_value:
                headers["Authorization"] = f"Bearer {secret_value}"
        body = None
        if method == "POST":
            body = json.dumps(
                {"source": "stream-deck", "label": button.get("label", "")},
                ensure_ascii=False,
            ).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=body, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=4) as response:
                return {"webhook_status": int(response.status)}
        except urllib.error.HTTPError as exc:
            raise RuntimeError(f"A webhook hibával válaszolt: HTTP {exc.code}") from exc
    raise ValueError(f"Ismeretlen gombmód: {mode}")


# ---------------------------------------------------------------------------
# Hozzáférés-ellenőrzés
# ---------------------------------------------------------------------------

def _is_local_request() -> bool:
    return (request.remote_addr or "") in {"127.0.0.1", "::1", "localhost"}


def _provided_token() -> str:
    return (
        request.headers.get("X-Deck-Token")
        or request.cookies.get("deck_token")
        or request.args.get("token")
        or ""
    )


def _is_authenticated() -> bool:
    if _is_local_request():
        return True
    provided = _provided_token()
    expected = ensure_admin_token()
    return bool(provided) and hmac.compare_digest(provided, expected)


def require_auth(view: Callable[..., Any]) -> Callable[..., Any]:
    @wraps(view)
    def wrapper(*args: Any, **kwargs: Any):
        if not _is_authenticated():
            return jsonify({"ok": False, "error": "Párosítás szükséges"}), 401
        return view(*args, **kwargs)

    return wrapper


def require_client_header() -> Response | None:
    """Más weboldalról érkező, véletlen/kártékony POST-ok kiszűrése."""
    if request.headers.get("X-Deck-Client") != "stream-deck":
        return jsonify({"ok": False, "error": "Hibás kliensfejlec"}), 403
    return None


# ---------------------------------------------------------------------------
# Webfelület - PC-n és tableten pontosan ugyanaz a 960x540-es színpad
# ---------------------------------------------------------------------------

HTML_PAGE = r"""<!doctype html>
<html lang="hu">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no,viewport-fit=cover">
<link rel="icon" href="data:,">
<title>Stream Deck OBS</title>
<style>
  :root{--bg:#07090f;--stage:#0b0d12;--bar:#121620;--tile:#171c28;--tile2:#1b2233;--border:#283042;--text:#f3f6fc;--muted:#8b9bb4;--accent:#3e63dd;--ok:#30a46c;--bad:#e5484d;--warn:#f59e0b}
  *{box-sizing:border-box;-webkit-tap-highlight-color:transparent}
  html,body{margin:0;width:100%;height:100%;overflow:hidden;background:radial-gradient(circle at 50% 35%,#16203a 0,#07090f 58%);color:var(--text);font-family:Inter,system-ui,-apple-system,"Segoe UI",sans-serif;user-select:none;-webkit-user-select:none;overscroll-behavior:none;touch-action:none}
  #viewport{position:fixed;inset:0;overflow:hidden}
  #stage{position:absolute;left:50%;top:50%;width:960px;height:540px;transform-origin:center center;background:var(--stage);border:1px solid #26314a;border-radius:18px;overflow:hidden;display:flex;flex-direction:column;box-shadow:0 24px 80px rgba(0,0,0,.55)}
  .bar{height:58px;flex:0 0 58px;display:flex;align-items:center;justify-content:space-between;gap:12px;padding:9px 14px;background:linear-gradient(180deg,#151b29,#10141f);border-bottom:1px solid var(--border)}
  .brand{display:flex;align-items:center;gap:10px;min-width:0}
  .logo{width:34px;height:34px;border-radius:9px;background:#101827;border:1px solid var(--border);display:grid;grid-template-columns:1fr 1fr;gap:3px;padding:5px}
  .logo i{border-radius:3px;background:var(--accent)} .logo i:nth-child(2){background:#e5484d}.logo i:nth-child(3){background:#30a46c}.logo i:nth-child(4){background:#f59e0b}
  .brand b{font-size:16px;letter-spacing:.02em;white-space:nowrap}.brand small{display:block;color:var(--muted);font-size:10px;font-weight:700;letter-spacing:.12em}
  .tabs,.tools{display:flex;gap:7px;align-items:center}
  .tab,.btn{height:36px;border:1px solid var(--border);background:var(--tile);color:var(--muted);border-radius:9px;padding:0 13px;font:700 13px/1 inherit;cursor:pointer;white-space:nowrap}
  .tab.active{background:var(--accent);border-color:transparent;color:#fff;box-shadow:0 6px 18px rgba(62,99,221,.35)}
  .btn{color:var(--text)} .btn.on{background:#d97706;border-color:transparent;color:#fff}
  .btn:active,.tab:active{transform:translateY(1px)}
  .wrap{flex:1;min-height:0;padding:14px}
  .grid{width:100%;height:100%;display:grid;gap:12px}
  .tile{--accent:#334155;border:1px solid var(--border);border-radius:16px;background:linear-gradient(180deg,var(--tile2),var(--tile));color:var(--text);display:flex;flex-direction:column;justify-content:center;align-items:center;gap:7px;padding:14px;position:relative;overflow:hidden;cursor:pointer;font-family:inherit;transition:transform .06s ease,filter .1s ease,border-color .15s ease,box-shadow .15s ease}
  .tile::before{content:"";position:absolute;inset:0 0 auto 0;height:6px;background:var(--accent)}
  .tile::after{content:"";position:absolute;width:120px;height:120px;border-radius:50%;background:var(--accent);opacity:.10;right:-45px;bottom:-60px}
  .tile:active,.tile.hit{transform:scale(.965);filter:brightness(1.35)}
  .tile.empty{border-style:dashed;opacity:.48;background:transparent}.tile.empty::after{display:none}
  .tile.state-on{border-color:var(--accent);box-shadow:inset 0 0 0 2px var(--accent),0 0 24px rgba(255,255,255,.08)}
  .tile.state-live{border-color:#ff4d4f;box-shadow:inset 0 0 0 2px #ff4d4f,0 0 28px rgba(229,72,77,.35)}
  .badge{position:absolute;top:13px;right:12px;z-index:2;font-size:10px;font-weight:900;letter-spacing:.08em;padding:4px 7px;border-radius:999px;background:#252d40;color:#cbd5e1}
  .badge.live{background:#dc2626;color:#fff}.badge.rec{background:#ea580c;color:#fff}.badge.muted{background:#991b1b;color:#fff}
  .label{position:relative;z-index:1;font-size:21px;line-height:1.15;font-weight:850;text-align:center;overflow-wrap:anywhere}
  .keys{position:relative;z-index:1;font-size:11px;color:var(--muted);letter-spacing:.06em;text-align:center;text-transform:uppercase}
  .foot{height:34px;flex:0 0 34px;padding:0 14px;font-size:12px;color:var(--muted);background:var(--bar);border-top:1px solid var(--border);display:flex;align-items:center;justify-content:space-between;gap:14px}
  .foot span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  .dot{display:inline-block;width:8px;height:8px;border-radius:50%;background:#64748b;margin-right:7px}.dot.ok{background:var(--ok);box-shadow:0 0 10px rgba(48,164,108,.8)}.dot.bad{background:var(--bad)}
  .modal-bg{display:none;position:absolute;inset:0;background:rgba(0,0,0,.72);align-items:center;justify-content:center;padding:18px;z-index:30}
  .modal-bg.open{display:flex}
  .modal{width:620px;max-height:504px;overflow:auto;touch-action:pan-y;background:#121620;border:1px solid var(--border);border-radius:16px;padding:18px;box-shadow:0 24px 70px rgba(0,0,0,.55)}
  .modal h2{margin:0 0 14px;font-size:19px}.modal p{color:var(--muted);line-height:1.45}
  .field{margin-bottom:11px}.field label{display:block;font-size:11px;font-weight:800;letter-spacing:.06em;text-transform:uppercase;color:var(--muted);margin-bottom:5px}
  input,select{touch-action:auto;width:100%;height:40px;padding:8px 10px;border-radius:9px;border:1px solid var(--border);background:#0b0d12;color:var(--text);font:600 14px inherit;user-select:text;-webkit-user-select:text}
  input[type=color]{padding:4px}.row{display:grid;grid-template-columns:1fr 1fr;gap:12px}.row3{display:grid;grid-template-columns:1fr 1fr 1fr;gap:12px}
  .check{display:flex;align-items:center;gap:9px;color:var(--text);font-size:14px;font-weight:650;padding:9px 0}.check input{width:20px;height:20px;accent-color:var(--accent)}
  .m-actions{display:flex;justify-content:space-between;gap:9px;margin-top:14px;flex-wrap:wrap}.m-actions .right{display:flex;gap:9px}
  .save{background:#2563eb;border-color:transparent;color:#fff}.del{background:#991b1b;border-color:transparent;color:#fff}
  .pair{display:grid;grid-template-columns:1fr auto;gap:9px}.hint{font-size:12px;color:var(--muted);line-height:1.45}
  @media (orientation:portrait){#rotate{display:block!important}}
  #rotate{display:none;position:fixed;left:50%;bottom:10px;transform:translateX(-50%);z-index:50;background:rgba(18,22,32,.92);border:1px solid var(--border);border-radius:999px;padding:7px 12px;font-size:12px;color:#dbeafe;white-space:nowrap}
</style>
</head>
<body>
<div id="viewport">
  <main id="stage" aria-label="Stream Deck">
    <header class="bar">
      <div class="brand"><div class="logo" aria-hidden="true"><i></i><i></i><i></i><i></i></div><div><b>Stream Deck</b><small>OBS VEZÉRLŐ</small></div></div>
      <nav class="tabs" id="tabs" aria-label="Oldalak"></nav>
      <div class="tools">
        <button type="button" class="btn" id="editBtn">Szerkesztés</button>
        <button type="button" class="btn" id="settingsBtn">Beállítások</button>
      </div>
    </header>
    <section class="wrap"><div class="grid" id="grid"></div></section>
    <footer class="foot"><span id="st">Betöltés…</span><span id="obsSt"><i class="dot"></i>OBS: ellenőrzés…</span></footer>

    <div class="modal-bg" id="modalBg">
      <div class="modal" role="dialog" aria-modal="true" aria-labelledby="modalTitle">
        <h2 id="modalTitle">Gomb szerkesztése</h2>
        <div class="row">
          <div class="field"><label for="fLabel">Felirat</label><input id="fLabel" maxlength="32"></div>
          <div class="field"><label for="fColor">Szín</label><input id="fColor" type="color" value="#3e63dd"></div>
        </div>
        <div class="row">
          <div class="field"><label for="fMode">Mód</label>
            <select id="fMode">
              <option value="obs">OBS WebSocket</option>
              <option value="keys">Hotkey / média</option>
              <option value="shell">Program indítása</option>
              <option value="url">Weboldal megnyitása PC-n</option>
              <option value="webhook">Webhook</option>
            </select>
          </div>
          <div class="field"><label for="fSwap">Csere másik hellyel</label><select id="fSwap"></select></div>
        </div>
        <div id="obsBox"><div class="row">
          <div class="field"><label for="fObsAction">OBS művelet</label>
            <select id="fObsAction">
              <option value="stream_toggle">Stream start/stop</option>
              <option value="record_toggle">Felvétel start/stop</option>
              <option value="replay_save">Replay Buffer mentés</option>
              <option value="scene">Jelenetváltás</option>
              <option value="mute_toggle">Forrás némítás</option>
            </select>
          </div>
          <div class="field"><label for="fTarget">Jelenet / forrás neve</label><input id="fTarget" placeholder="pl. Játék vagy Mic/Aux"></div>
        </div></div>
        <div id="keysBox" class="field" style="display:none"><label for="fKeys">Hotkey</label><input id="fKeys" placeholder="ctrl+shift+m"></div>
        <div id="shellBox" class="field" style="display:none"><label for="fShell">Program</label>
          <select id="fShell">
            <option value="notepad">Jegyzettömb</option><option value="calc">Számológép</option>
            <option value="explorer">Fájlkezelő</option><option value="taskmgr">Feladatkezelő</option>
            <option value="control">Vezérlőpult</option><option value="snipping">Képmetsző</option>
          </select>
        </div>
        <div id="urlBox" class="field" style="display:none"><label for="fUrl">Webcím</label><input id="fUrl" placeholder="https://…"></div>
        <div id="webhookBox" style="display:none">
          <div class="field"><label for="fWebhookUrl">Webhook címe</label><input id="fWebhookUrl" placeholder="http://127.0.0.1:8123/api/events/deck"></div>
          <div class="row">
            <div class="field"><label for="fWebhookMethod">Metódus</label><select id="fWebhookMethod"><option>POST</option><option>GET</option></select></div>
            <div class="field"><label for="fSecretRef">Titok neve a secrets.json-ban</label><input id="fSecretRef" placeholder="ha_main"></div>
          </div>
        </div>
        <label class="check"><input type="checkbox" id="fConfirm"> Megerősítést kérjen megnyomáskor</label>
        <div class="m-actions">
          <button type="button" class="btn del" id="delBtn">Törlés</button>
          <div class="right"><button type="button" class="btn" id="cancelBtn">Mégse</button><button type="button" class="btn save" id="saveBtn">Mentés</button></div>
        </div>
      </div>
    </div>

    <div class="modal-bg" id="settingsBg">
      <div class="modal" role="dialog" aria-modal="true">
        <h2>Beállítások</h2>
        <div class="row3">
          <div class="field"><label for="sCols">Oszlopok</label><input id="sCols" type="number" min="2" max="6"></div>
          <div class="field"><label for="sRows">Sorok</label><input id="sRows" type="number" min="1" max="4"></div>
          <div class="field"><label for="sPort">Szerverport*</label><input id="sPort" type="number" min="1024" max="65535"></div>
        </div>
        <div class="row">
          <div class="field"><label for="sObsHost">OBS host</label><input id="sObsHost"></div>
          <div class="field"><label for="sObsPort">OBS port</label><input id="sObsPort" type="number" min="1" max="65535"></div>
        </div>
        <div class="row">
          <label class="check"><input type="checkbox" id="sObsEnabled"> OBS vezérlés engedélyezve</label>
          <label class="check"><input type="checkbox" id="sAllowLan"> Tablet elérhesse a helyi hálózaton*</label>
        </div>
        <div class="field"><label for="sPageTitle">Aktuális oldal neve</label><input id="sPageTitle" maxlength="24"></div>
        <div class="field"><label for="pairUrl">Tablet párosító címe</label>
          <div class="pair"><input id="pairUrl" readonly value="Csak a PC-s ablakban jelenik meg"><button type="button" class="btn" id="copyPairBtn">Másolás</button></div>
          <div class="hint">Ezt a címet nyisd meg a tableten ugyanazon a Wi-Fi hálózaton. A cím tokent tartalmaz, ne oszd meg mással. A *-gal jelölt beállítás újraindítás után lép életbe.</div>
        </div>
        <div class="m-actions">
          <div class="right"><button type="button" class="btn" id="addPageBtn">Új oldal</button><button type="button" class="btn del" id="deletePageBtn">Oldal törlése</button><button type="button" class="btn del" id="resetBtn">Alaphelyzet</button></div>
          <div class="right"><button type="button" class="btn" id="settingsCancelBtn">Mégse</button><button type="button" class="btn save" id="settingsSaveBtn">Mentés</button></div>
        </div>
      </div>
    </div>

    <div class="modal-bg" id="confirmBg">
      <div class="modal" style="width:440px" role="alertdialog" aria-modal="true">
        <h2 id="confirmTitle">Biztosan?</h2><p id="confirmText"></p>
        <div class="m-actions"><span></span><div class="right"><button type="button" class="btn" id="confirmNo">Mégse</button><button type="button" class="btn save" id="confirmYes">Igen</button></div></div>
      </div>
    </div>
  </main>
</div>
<div id="rotate">Fordítsd fekvőbe a tabletet a teljes mérethez</div>
<script>
(function(){
"use strict";
var STAGE_W=960, STAGE_H=540;
var cfg=null, cfgJson="", editMode=false, activeSlot=null, statusHoldUntil=0;
var obsState={connected:false,streaming:false,recording:false,current_scene:"",muted:{}};
var confirmCallback=null;
var $=function(id){return document.getElementById(id)};
var stage=$("stage"),tabsEl=$("tabs"),gridEl=$("grid"),stEl=$("st"),obsStEl=$("obsSt"),editBtn=$("editBtn");

function fitStage(){
  var scale=Math.min(window.innerWidth/STAGE_W,window.innerHeight/STAGE_H);
  stage.style.transform="translate(-50%,-50%) scale("+scale+")";
}
window.addEventListener("resize",fitStage);
window.addEventListener("orientationchange",function(){setTimeout(fitStage,60)});
fitStage();
document.addEventListener("contextmenu",function(e){e.preventDefault()});

function setSt(msg,holdMs){stEl.textContent=msg;statusHoldUntil=Date.now()+(holdMs||2500)}
function req(method,url,body,cb){
  var xhr=new XMLHttpRequest();
  xhr.open(method,url,true);
  xhr.setRequestHeader("Content-Type","application/json");
  xhr.setRequestHeader("X-Deck-Client","stream-deck");
  xhr.setRequestHeader("Cache-Control","no-store");
  xhr.timeout=6000;
  xhr.onload=function(){var d={};try{d=JSON.parse(xhr.responseText||"{}")}catch(_){}cb(xhr.status>=200&&xhr.status<300,xhr.status,d)};
  xhr.onerror=function(){cb(false,0,{error:"Nincs kapcsolat a PC-vel"})};
  xhr.ontimeout=function(){cb(false,0,{error:"Időtúllépés"})};
  xhr.send(body?JSON.stringify(body):null);
}
function subtitle(item){
  if(!item)return "";
  if(item.mode==="obs"){
    if(item.obs_action==="scene")return "OBS jelenet: "+(item.scene||"");
    if(item.obs_action==="mute_toggle")return "OBS forrás: "+(item.input_name||"");
    return {stream_toggle:"OBS stream",record_toggle:"OBS felvétel",replay_save:"OBS replay"}[item.obs_action]||"OBS";
  }
  if(item.mode==="keys")return (item.keys||[]).join(" + ");
  if(item.mode==="shell")return "Program indítása";
  if(item.mode==="url")return "Weboldal a PC-n";
  if(item.mode==="webhook")return "Webhook";
  return item.mode;
}
function badgeFor(item){
  if(!item||item.mode!=="obs"||!obsState.connected)return null;
  if(item.obs_action==="stream_toggle"&&obsState.streaming)return{text:"LIVE",cls:"live"};
  if(item.obs_action==="record_toggle"&&obsState.recording)return{text:"REC",cls:"rec"};
  if(item.obs_action==="scene"&&item.scene===obsState.current_scene)return{text:"AKTÍV",cls:""};
  if(item.obs_action==="mute_toggle"&&obsState.muted[item.input_name||"Mic/Aux"])return{text:"NÉMA",cls:"muted"};
  return null;
}
function render(){
  if(!cfg)return;
  tabsEl.innerHTML="";
  Object.keys(cfg.pages).forEach(function(pid){
    var b=document.createElement("button");b.type="button";
    b.className="tab"+(pid===cfg.active_page?" active":"");
    b.textContent=cfg.pages[pid].title||pid;
    b.addEventListener("click",function(){cfg.active_page=pid;render();saveConfig();});
    tabsEl.appendChild(b);
  });
  var total=cfg.cols*cfg.rows;
  var btns=(cfg.pages[cfg.active_page]&&cfg.pages[cfg.active_page].buttons)||{};
  gridEl.style.gridTemplateColumns="repeat("+cfg.cols+",1fr)";
  gridEl.style.gridTemplateRows="repeat("+cfg.rows+",1fr)";
  gridEl.innerHTML="";
  for(var i=0;i<total;i++){(function(idx){
    var item=btns[String(idx)];
    var tile=document.createElement("button");tile.type="button";
    tile.className="tile"+(item?"":" empty");
    tile.style.setProperty("--accent",(item&&item.color)||"#334155");
    var badge=badgeFor(item);
    if(badge){tile.classList.add(badge.cls==="live"?"state-live":"state-on");
      var badgeEl=document.createElement("span");badgeEl.className="badge "+badge.cls;badgeEl.textContent=badge.text;tile.appendChild(badgeEl);}
    var label=document.createElement("span");label.className="label";label.textContent=item?item.label:(editMode?"+ Gomb":"");
    var sub=document.createElement("span");sub.className="keys";sub.textContent=subtitle(item);
    tile.appendChild(label);tile.appendChild(sub);
    tile.setAttribute("aria-label",item?item.label:"Üres hely");
    tile.addEventListener("pointerdown",function(e){
      e.preventDefault();
      if(editMode)openModal(idx);else if(item)press(idx,tile,item);
    });
    tile.addEventListener("click",function(e){
      if(e.detail===0){if(editMode)openModal(idx);else if(item)press(idx,tile,item);}
    });
    gridEl.appendChild(tile);
  })(i)}
  editBtn.classList.toggle("on",editMode);
  editBtn.textContent=editMode?"Kész":"Szerkesztés";
}
function loadConfig(initial){
  req("GET","/api/config",null,function(ok,st,d){
    if(!ok||!d.config){setSt("Hiba a betöltéskor ("+st+")",5000);return}
    var next=JSON.stringify(d.config);
    if(next!==cfgJson){cfg=d.config;cfgJson=next;render();}
    if(d.config_error)setSt("Konfigurációs hiba: "+d.config_error,7000);
    else if(initial)setSt("Kész",1800);
  });
}
function saveConfig(msg){
  req("PUT","/api/config",cfg,function(ok,st,d){
    if(ok&&d.config){cfg=d.config;cfgJson=JSON.stringify(cfg);render();if(msg)setSt(msg,2200);}
    else setSt("Mentési hiba: "+((d&&d.error)||st),6000);
  });
}
function pollObs(){
  req("GET","/api/obs/status",null,function(ok,st,d){
    if(!ok||!d.connected){
      obsState={connected:false,streaming:false,recording:false,current_scene:"",muted:{}};
      obsStEl.innerHTML='<i class="dot bad"></i>';
      obsStEl.appendChild(document.createTextNode(d&&d.disabled?"OBS: kikapcsolva":"OBS: offline"));
      render();return;
    }
    obsState=d;
    obsStEl.innerHTML='<i class="dot ok"></i>';
    obsStEl.appendChild(document.createTextNode("OBS: "+(d.streaming?"LIVE":"kész")+(d.recording?" · REC":"")+(d.current_scene?" · "+d.current_scene:"")));
    render();
  });
}
function askConfirm(title,text,cb){
  $("confirmTitle").textContent=title;$("confirmText").textContent=text;confirmCallback=cb;
  $("confirmBg").classList.add("open");
}
$("confirmNo").addEventListener("click",function(){$("confirmBg").classList.remove("open");confirmCallback=null});
$("confirmYes").addEventListener("click",function(){$("confirmBg").classList.remove("open");var cb=confirmCallback;confirmCallback=null;if(cb)cb()});

function doPress(idx,tile,item){
  tile.classList.add("hit");setTimeout(function(){tile.classList.remove("hit")},140);
  setSt("Küldés: "+item.label+"…",2500);
  req("POST","/press/"+encodeURIComponent(cfg.active_page)+"/"+idx,{},function(ok,st,d){
    setSt(ok?("Kész: "+item.label):("Hiba: "+((d&&d.error)||st)),ok?2200:6000);
    setTimeout(pollObs,350);
  });
}
function press(idx,tile,item){
  if(item.confirm)askConfirm(item.label,"Biztosan végrehajtod ezt a műveletet?",function(){doPress(idx,tile,item)});
  else doPress(idx,tile,item);
}

function toggleModeBox(){
  var mode=$("fMode").value;
  $("obsBox").style.display=mode==="obs"?"":"none";
  $("keysBox").style.display=mode==="keys"?"":"none";
  $("shellBox").style.display=mode==="shell"?"":"none";
  $("urlBox").style.display=mode==="url"?"":"none";
  $("webhookBox").style.display=mode==="webhook"?"":"none";
}
function openModal(idx){
  activeSlot=idx;
  var btns=cfg.pages[cfg.active_page].buttons;
  var item=btns[String(idx)]||{label:"",color:"#3e63dd",mode:"obs",obs_action:"stream_toggle",keys:[]};
  $("modalTitle").textContent=item.label?("Gomb: "+item.label):"Új gomb";
  $("fLabel").value=item.label||"";$("fColor").value=item.color||"#3e63dd";
  $("fMode").value=item.mode||"obs";$("fObsAction").value=item.obs_action||"stream_toggle";
  $("fTarget").value=item.scene||item.input_name||"";
  $("fKeys").value=(item.keys||[]).join("+");
  $("fShell").value=item.cmd_key||"notepad";
  $("fUrl").value=item.mode==="url"?(item.url||""):"";
  $("fWebhookUrl").value=item.mode==="webhook"?(item.url||""):"";
  $("fWebhookMethod").value=item.method||"POST";
  $("fSecretRef").value=item.secret_ref||"";
  $("fConfirm").checked=!!item.confirm;
  toggleModeBox();
  var sel=$("fSwap");sel.innerHTML="";
  var none=document.createElement("option");none.value="";none.textContent="(nincs csere)";sel.appendChild(none);
  for(var i=0;i<cfg.cols*cfg.rows;i++){if(i!==idx){var o=document.createElement("option");o.value=String(i);o.textContent="Hely "+(i+1);sel.appendChild(o);}}
  $("modalBg").classList.add("open");
}
$("fMode").addEventListener("change",toggleModeBox);
editBtn.addEventListener("click",function(){editMode=!editMode;render();setSt(editMode?"Szerkesztés: koppints egy gombra":"Szerkesztés vége",2200)});
$("cancelBtn").addEventListener("click",function(){$("modalBg").classList.remove("open")});
$("saveBtn").addEventListener("click",function(){
  var btns=cfg.pages[cfg.active_page].buttons;
  var mode=$("fMode").value;
  var obj={label:$("fLabel").value.trim()||("GOMB "+(activeSlot+1)),color:$("fColor").value,mode:mode};
  if($("fConfirm").checked)obj.confirm=true;
  if(mode==="obs"){obj.obs_action=$("fObsAction").value;var target=$("fTarget").value.trim();
    if(obj.obs_action==="scene")obj.scene=target;
    if(obj.obs_action==="mute_toggle")obj.input_name=target||"Mic/Aux";}
  else if(mode==="keys")obj.keys=$("fKeys").value.split("+").map(function(s){return s.trim().toLowerCase()}).filter(Boolean);
  else if(mode==="shell")obj.cmd_key=$("fShell").value;
  else if(mode==="url")obj.url=$("fUrl").value.trim();
  else if(mode==="webhook"){obj.url=$("fWebhookUrl").value.trim();obj.method=$("fWebhookMethod").value;var sr=$("fSecretRef").value.trim();if(sr)obj.secret_ref=sr;}
  btns[String(activeSlot)]=obj;
  var swap=$("fSwap").value;
  if(swap!==""){var tmp=btns[String(activeSlot)];
    if(btns[swap])btns[String(activeSlot)]=btns[swap];else delete btns[String(activeSlot)];
    btns[swap]=tmp;}
  $("modalBg").classList.remove("open");render();saveConfig("Gomb mentve.");
});
$("delBtn").addEventListener("click",function(){
  delete cfg.pages[cfg.active_page].buttons[String(activeSlot)];
  $("modalBg").classList.remove("open");render();saveConfig("Gomb törölve.");
});

function openSettings(){
  $("sCols").value=cfg.cols;$("sRows").value=cfg.rows;$("sPort").value=cfg.server.port;
  $("sObsHost").value=cfg.obs.host;$("sObsPort").value=cfg.obs.port;
  $("sObsEnabled").checked=!!cfg.obs.enabled;$("sAllowLan").checked=!!cfg.server.allow_lan;
  $("sPageTitle").value=cfg.pages[cfg.active_page].title;
  $("pairUrl").value="Betöltés…";
  req("GET","/api/pairing",null,function(ok,st,d){
    $("pairUrl").value=ok&&d.url?d.url:"Csak a PC-s ablakban jelenik meg";
  });
  $("settingsBg").classList.add("open");
}
$("settingsBtn").addEventListener("click",openSettings);
$("settingsCancelBtn").addEventListener("click",function(){$("settingsBg").classList.remove("open")});
$("settingsSaveBtn").addEventListener("click",function(){
  cfg.cols=parseInt($("sCols").value,10)||cfg.cols;
  cfg.rows=parseInt($("sRows").value,10)||cfg.rows;
  cfg.server.port=parseInt($("sPort").value,10)||cfg.server.port;
  cfg.server.allow_lan=$("sAllowLan").checked;
  cfg.obs.host=$("sObsHost").value.trim()||"127.0.0.1";
  cfg.obs.port=parseInt($("sObsPort").value,10)||4455;
  cfg.obs.enabled=$("sObsEnabled").checked;
  cfg.pages[cfg.active_page].title=$("sPageTitle").value.trim()||cfg.pages[cfg.active_page].title;
  $("settingsBg").classList.remove("open");render();saveConfig("Beállítások mentve.");
  setTimeout(pollObs,400);
});
$("copyPairBtn").addEventListener("click",function(){
  var input=$("pairUrl");input.focus();input.select();
  function done(){setSt("Tablet címe másolva.",2200)}
  if(navigator.clipboard&&navigator.clipboard.writeText)navigator.clipboard.writeText(input.value).then(done,function(){document.execCommand("copy");done()});
  else{document.execCommand("copy");done();}
});
$("addPageBtn").addEventListener("click",function(){
  var id="oldal"+Date.now().toString(36).slice(-6);
  cfg.pages[id]={title:"Új oldal",buttons:{}};cfg.active_page=id;
  $("settingsBg").classList.remove("open");editMode=true;render();saveConfig("Új oldal létrehozva.");
});
$("deletePageBtn").addEventListener("click",function(){
  if(Object.keys(cfg.pages).length<=1){setSt("Az utolsó oldalt nem lehet törölni.",4000);return}
  askConfirm("Oldal törlése","Biztosan törlöd az aktuális oldalt és a gombjait?",function(){
    delete cfg.pages[cfg.active_page];cfg.active_page=Object.keys(cfg.pages)[0];
    $("settingsBg").classList.remove("open");render();saveConfig("Oldal törölve.");
  });
});
$("resetBtn").addEventListener("click",function(){
  askConfirm("Alaphelyzet","Biztosan visszaállítod az alap gombokat és beállításokat?",function(){
    req("POST","/api/config/reset",{},function(ok,st,d){
      if(ok&&d.config){cfg=d.config;cfgJson=JSON.stringify(cfg);$("settingsBg").classList.remove("open");render();setSt("Alaphelyzet visszaállítva.",3000);pollObs();}
      else setSt("Hiba: "+((d&&d.error)||st),5000);
    });
  });
});

loadConfig(true);pollObs();
setInterval(pollObs,3000);
setInterval(function(){
  if(!editMode&&!document.querySelector(".modal-bg.open"))loadConfig(false);
  if(Date.now()>statusHoldUntil)stEl.textContent="Kész";
},5000);
})();
</script>
</body>
</html>
"""

PAIRING_PAGE = r"""<!doctype html>
<html lang="hu"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no">
<title>Stream Deck párosítás</title>
<style>
*{box-sizing:border-box}html,body{margin:0;height:100%;background:#07090f;color:#f3f6fc;font-family:system-ui,sans-serif}
body{display:grid;place-items:center;padding:20px}.card{width:min(460px,100%);background:#121620;border:1px solid #283042;border-radius:18px;padding:24px}
h1{margin:0 0 10px;font-size:24px}p{color:#8b9bb4;line-height:1.5}input{width:100%;height:46px;border-radius:10px;border:1px solid #283042;background:#0b0d12;color:#fff;padding:0 12px;font-size:15px}
button{width:100%;height:46px;margin-top:12px;border:0;border-radius:10px;background:#3e63dd;color:#fff;font-weight:800;font-size:15px}
</style></head><body><form class="card" method="post" action="/pair">
<h1>Stream Deck párosítás</h1>
<p>A PC-s Stream Deck ablakban nyisd meg a <b>Beállítások</b> részt, és a tableten a párosító címet nyisd meg. Vagy illeszd be ide a tokent.</p>
<input name="token" autocomplete="off" placeholder="Párosító token">
<button type="submit">Csatlakozás</button>
</form></body></html>
"""


# ---------------------------------------------------------------------------
# HTTP végpontok
# ---------------------------------------------------------------------------

@app.after_request
def add_security_headers(response: Response) -> Response:
    response.headers["Cache-Control"] = "no-store"
    response.headers["X-Content-Type-Options"] = "nosniff"
    response.headers["Referrer-Policy"] = "no-referrer"
    response.headers["X-Frame-Options"] = "DENY"
    return response


@app.get("/favicon.ico")
def favicon() -> Response:
    return Response(status=204)


@app.get("/api/health")
def api_health():
    return jsonify({"ok": True, "app": "stream-deck-obs", "version": VERSION})


@app.get("/")
def index():
    if not _is_authenticated():
        return Response(PAIRING_PAGE, status=401, mimetype="text/html")
    load_config()
    response = Response(HTML_PAGE, mimetype="text/html")
    if request.args.get("token") and not _is_local_request():
        response = redirect("/", code=303)
        response.set_cookie(
            "deck_token", ensure_admin_token(), max_age=180 * 24 * 3600,
            httponly=True, samesite="Lax",
        )
    return response


@app.post("/pair")
def pair():
    token = str(request.form.get("token") or "").strip()
    if not token or not hmac.compare_digest(token, ensure_admin_token()):
        return Response(PAIRING_PAGE, status=401, mimetype="text/html")
    response = redirect("/", code=303)
    response.set_cookie(
        "deck_token", token, max_age=180 * 24 * 3600,
        httponly=True, samesite="Lax",
    )
    return response


@app.get("/api/config")
@require_auth
def api_get_config():
    return jsonify({"ok": True, "config": load_config(), "config_error": _config_error})


@app.put("/api/config")
@require_auth
def api_put_config():
    blocked = require_client_header()
    if blocked:
        return blocked
    payload = request.get_json(silent=True)
    if not isinstance(payload, dict):
        return jsonify({"ok": False, "error": "Hibás JSON"}), 400
    try:
        return jsonify({"ok": True, "config": save_config(payload)})
    except ValueError as exc:
        return jsonify({"ok": False, "error": str(exc)}), 400


@app.post("/api/config/reset")
@require_auth
def api_reset_config():
    blocked = require_client_header()
    if blocked:
        return blocked
    return jsonify({"ok": True, "config": save_config(copy.deepcopy(DEFAULT_CONFIG))})


@app.get("/api/pairing")
def api_pairing():
    # A tokent tartalmazó címet csak maga a PC láthatja.
    if not _is_local_request():
        return jsonify({"ok": False, "error": "Csak a PC-s ablakban érhető el"}), 403
    cfg = load_config()
    if not (cfg.get("server") or {}).get("allow_lan", True):
        return jsonify({"ok": False, "error": "A helyi hálózati elérés ki van kapcsolva"}), 400
    port = _server_port or int((cfg.get("server") or {}).get("port") or 5000)
    url = f"http://{get_local_ip()}:{port}/?token={ensure_admin_token()}"
    return jsonify({"ok": True, "url": url})


@app.get("/api/obs/status")
@require_auth
def api_obs_status():
    cfg = load_config()
    obs_cfg = cfg.get("obs") or {}
    if not obs_cfg.get("enabled", True):
        return jsonify({"connected": False, "disabled": True})
    host = str(obs_cfg.get("host") or "127.0.0.1")
    port = int(obs_cfg.get("port") or 4455)
    mute_inputs: list[str] = []
    for page in (cfg.get("pages") or {}).values():
        for button in (page.get("buttons") or {}).values():
            if button.get("mode") == "obs" and button.get("obs_action") == "mute_toggle":
                name = str(button.get("input_name") or "Mic/Aux")
                if name not in mute_inputs:
                    mute_inputs.append(name)
    requests_list: list[tuple[str, dict[str, Any] | None]] = [
        ("GetStreamStatus", None),
        ("GetRecordStatus", None),
        ("GetCurrentProgramScene", None),
    ] + [("GetInputMute", {"inputName": name}) for name in mute_inputs]
    try:
        results = obs_requests(host, port, requests_list, allow_partial=True)
    except Exception as exc:
        return jsonify({"connected": False, "error": str(exc)})
    stream, record, scene = results[:3]
    muted = {
        name: bool(result.get("inputMuted"))
        for name, result in zip(mute_inputs, results[3:])
        if "_error" not in result
    }
    return jsonify({
        "connected": True,
        "streaming": bool(stream.get("outputActive")),
        "recording": bool(record.get("outputActive")),
        "current_scene": scene.get("currentProgramSceneName") or scene.get("sceneName") or "",
        "muted": muted,
    })


@app.get("/api/obs/scenes")
@require_auth
def api_obs_scenes():
    cfg = load_config()
    obs_cfg = cfg.get("obs") or {}
    if not obs_cfg.get("enabled", True):
        return jsonify({"ok": False, "error": "Az OBS vezérlés ki van kapcsolva"}), 400
    try:
        scenes, inputs = obs_requests(
            str(obs_cfg.get("host") or "127.0.0.1"),
            int(obs_cfg.get("port") or 4455),
            [("GetSceneList", None), ("GetInputList", None)],
        )
        return jsonify({"ok": True, "scenes": scenes, "inputs": inputs})
    except Exception as exc:
        return jsonify({"ok": False, "error": str(exc)}), 502


@app.post("/press/<page_id>/<int:slot_idx>")
@require_auth
def press_slot(page_id: str, slot_idx: int):
    blocked = require_client_header()
    if blocked:
        return blocked
    cfg = load_config()
    button = (
        (cfg.get("pages") or {}).get(page_id, {}).get("buttons", {}).get(str(slot_idx))
    )
    if not button:
        return jsonify({"ok": False, "error": "Üres gombhely"}), 404

    # Érintéskor előforduló dupla események ellen, de a hangerőgomb
    # gyors ismételt nyomása továbbra is működik.
    debounce_key = f"{request.remote_addr}:{page_id}:{slot_idx}"
    now = time.monotonic()
    if now - _last_press.get(debounce_key, 0) < 0.15:
        return jsonify({"ok": True, "debounced": True})
    _last_press[debounce_key] = now

    try:
        result = execute_button(button, cfg)
        logger.info("Gomb: %s/%s (%s)", page_id, slot_idx, button.get("label"))
        return jsonify({"ok": True, "result": result})
    except Exception as exc:
        logger.warning("Gombhiba %s/%s: %s", page_id, slot_idx, exc)
        return jsonify({"ok": False, "error": str(exc)}), 500


@app.post("/api/shutdown")
def api_shutdown():
    if not _is_local_request():
        return jsonify({"ok": False, "error": "Csak helyben állítható le"}), 403
    blocked = require_client_header()
    if blocked:
        return blocked

    def stop_later() -> None:
        time.sleep(0.25)
        stop_server()
        os._exit(0)

    threading.Thread(target=stop_later, daemon=True).start()
    return jsonify({"ok": True})


# ---------------------------------------------------------------------------
# Szerver és indítás konzolablak nélkül
# ---------------------------------------------------------------------------

def _health_check(port: int) -> bool:
    try:
        req = urllib.request.Request(f"http://127.0.0.1:{port}/api/health")
        with urllib.request.urlopen(req, timeout=0.7) as response:
            data = json.loads(response.read().decode("utf-8"))
            return data.get("app") == "stream-deck-obs"
    except Exception:
        return False


def _port_is_free(host: str, port: int) -> bool:
    sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    try:
        sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        sock.bind((host, port))
        return True
    except OSError:
        return False
    finally:
        sock.close()


def start_server(host: str, port: int) -> None:
    global _server, _server_thread, _server_port
    if _health_check(port):
        raise RuntimeError("already-running")
    if not _port_is_free(host, port):
        raise RuntimeError(f"A(z) {port}-es port foglalt. Válassz másik portot a beállításokban.")

    try:
        from waitress import create_server

        _server = create_server(app, host=host, port=port, threads=8)
        target = _server.run
    except ImportError:
        from werkzeug.serving import make_server

        _server = make_server(host, port, app, threaded=True)
        target = _server.serve_forever

    _server_port = port
    _server_thread = threading.Thread(target=target, name="stream-deck-server", daemon=True)
    _server_thread.start()
    deadline = time.time() + 8
    while time.time() < deadline:
        if _health_check(port):
            _atomic_write_json(RUNTIME_PATH, {
                "pid": os.getpid(), "port": port, "started_at": int(time.time()),
            })
            logger.info("Stream Deck elindult: http://%s:%s", host, port)
            return
        if not _server_thread.is_alive():
            break
        time.sleep(0.08)
    raise RuntimeError("A helyi szerver nem indult el. Részletek a logs/stream_deck.log fájlban.")


def stop_server() -> None:
    global _server
    if _server is not None:
        try:
            _server.close()
        except Exception:
            pass
        _server = None
    try:
        RUNTIME_PATH.unlink(missing_ok=True)
    except OSError:
        pass


def _show_error(message: str) -> None:
    logger.error(message)
    if os.name == "nt":
        try:
            ctypes.windll.user32.MessageBoxW(0, message, "Stream Deck OBS", 0x10)  # type: ignore[attr-defined]
            return
        except Exception:
            pass
    if sys.stderr is not None:
        print(message, file=sys.stderr)


def stop_running_instance() -> bool:
    port = 5000
    try:
        if RUNTIME_PATH.exists():
            port = int(_read_json_file(RUNTIME_PATH).get("port") or port)
    except Exception:
        pass
    try:
        req = urllib.request.Request(
            f"http://127.0.0.1:{port}/api/shutdown",
            data=b"{}",
            headers={"Content-Type": "application/json", "X-Deck-Client": "stream-deck"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=2) as response:
            return response.status == 200
    except Exception:
        return False


def parse_args(argv: list[str] | None = None) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Stream Deck OBS")
    parser.add_argument("--port", type=int, default=None, help="Szerverport (alap: konfiguráció)")
    parser.add_argument("--host", default=None, help="Kötési cím (alap: konfiguráció)")
    parser.add_argument("--server-only", "--no-window", action="store_true", help="Csak szerver, ablak nélkül")
    parser.add_argument("--browser", action="store_true", help="Böngészőben nyissa meg a PC-s felületet")
    parser.add_argument("--stop", action="store_true", help="A futó példány leállítása")
    parser.add_argument("--console", action="store_true", help="Napló a konzolra is (hibakereséshez)")
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(argv)
    setup_logging(console=args.console)
    if args.stop:
        return 0 if stop_running_instance() else 1

    cfg = load_config()
    ensure_admin_token()
    server_cfg = cfg.get("server") or {}
    port = int(args.port or server_cfg.get("port") or 5000)
    host = args.host or ("0.0.0.0" if server_cfg.get("allow_lan", True) else "127.0.0.1")

    try:
        start_server(host, port)
    except RuntimeError as exc:
        if str(exc) == "already-running":
            logger.info("A Stream Deck már fut a(z) %s porton.", port)
            if args.browser:
                webbrowser.open(f"http://127.0.0.1:{port}")
            return 0
        _show_error(str(exc))
        return 1

    local_url = f"http://127.0.0.1:{port}"
    try:
        if args.server_only:
            assert _server_thread is not None
            _server_thread.join()
        elif args.browser:
            webbrowser.open(local_url)
            assert _server_thread is not None
            _server_thread.join()
        else:
            try:
                import webview
            except ImportError:
                logger.warning("A pywebview nincs telepítve, böngésző nyílik helyette.")
                webbrowser.open(local_url)
                assert _server_thread is not None
                _server_thread.join()
            else:
                webview.create_window(
                    "Stream Deck OBS", local_url,
                    width=980, height=580, min_size=(720, 440),
                    background_color="#07090f",
                )
                webview.start()
    except KeyboardInterrupt:
        pass
    finally:
        stop_server()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
