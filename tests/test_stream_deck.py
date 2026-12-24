import base64
import copy
import hashlib
import json
from pathlib import Path

import pytest

import stream_deck as deck

ROOT = Path(__file__).resolve().parents[1]
CLIENT_HEADERS = {"X-Deck-Client": "stream-deck"}


@pytest.fixture()
def isolated(tmp_path, monkeypatch):
    monkeypatch.setattr(deck, "CONFIG_PATH", tmp_path / "stream_config.json")
    monkeypatch.setattr(deck, "SECRETS_PATH", tmp_path / "secrets.json")
    monkeypatch.setattr(deck, "OBS_SECRETS_PATH", tmp_path / "obs_secrets.json")
    monkeypatch.setattr(deck, "RUNTIME_PATH", tmp_path / ".runtime.json")
    monkeypatch.setattr(deck, "LOG_DIR", tmp_path / "logs")
    monkeypatch.setattr(deck, "_config_cache", None)
    monkeypatch.setattr(deck, "_config_mtime", None)
    monkeypatch.setattr(deck, "_config_error", None)
    deck._last_press.clear()
    deck.save_config(copy.deepcopy(deck.DEFAULT_CONFIG))
    deck._atomic_write_json(
        deck.SECRETS_PATH,
        {"admin_token": "test-token", "obs_password": "obs-secret", "ha_main": "ha-secret"},
        private=True,
    )
    return tmp_path


@pytest.fixture()
def client(isolated):
    deck.app.config.update(TESTING=True)
    return deck.app.test_client()


def remote_client():
    return deck.app.test_client()


# ---------------------------------------------------------------------------
# Konfiguracio
# ---------------------------------------------------------------------------

def test_default_config_is_valid_and_has_merged_pages():
    cfg = deck._sanitize_config(copy.deepcopy(deck.DEFAULT_CONFIG))
    assert list(cfg["pages"]) == ["live", "media", "quick", "tools"]
    assert cfg["pages"]["tools"]["buttons"]["0"]["mode"] == "shell"
    assert cfg["pages"]["tools"]["buttons"]["3"]["mode"] == "webhook"
    assert cfg["pages"]["live"]["buttons"]["0"]["confirm"] is True


def test_legacy_deck_config_types_are_migrated():
    legacy = {
        "cols": 4,
        "rows": 2,
        "active_page": "main",
        "pages": {
            "main": {
                "title": "Főoldal",
                "buttons": {
                    "0": {"label": "MIC", "color": "#e5484d", "type": "hotkey", "keys": ["ctrl", "shift", "m"]},
                    "1": {"label": "JEGYZET", "color": "#0ea5e9", "type": "shell_ref", "cmd_key": "notepad"},
                    "2": {"label": "WEBHOOK", "color": "#ec4899", "type": "api_ref", "url": "http://127.0.0.1:8123/api/events/deck", "method": "POST", "secret_ref": "ha_main"},
                    "3": {"label": "GITHUB", "color": "#6366f1", "type": "url", "url": "https://github.com"},
                    "4": {"label": "NEXT", "color": "#71717a", "type": "media", "keys": "nexttrack"},
                },
            }
        },
    }
    cfg = deck._sanitize_config(legacy)
    buttons = cfg["pages"]["main"]["buttons"]
    assert [buttons[str(i)]["mode"] for i in range(5)] == ["keys", "shell", "webhook", "url", "keys"]
    assert buttons["4"]["keys"] == ["nexttrack"]


@pytest.mark.parametrize(
    "button",
    [
        {"label": "X", "mode": "shell", "cmd_key": "powershell"},
        {"label": "X", "mode": "url", "url": "javascript:alert(1)"},
        {"label": "X", "mode": "keys", "keys": ["ctrl", "unknownkey"]},
        {"label": "X", "mode": "obs", "obs_action": "scene", "scene": ""},
        {"label": "X", "mode": "webhook", "url": "ftp://example.com"},
    ],
)
def test_dangerous_or_invalid_buttons_are_rejected(button):
    cfg = copy.deepcopy(deck.DEFAULT_CONFIG)
    cfg["pages"] = {"main": {"title": "Main", "buttons": {"0": button}}}
    cfg["active_page"] = "main"
    with pytest.raises(ValueError):
        deck._sanitize_config(cfg)


def test_duplicate_page_ids_after_sanitizing_are_rejected():
    cfg = copy.deepcopy(deck.DEFAULT_CONFIG)
    cfg["pages"] = {
        "Main!": {"title": "A", "buttons": {}},
        "main": {"title": "B", "buttons": {}},
    }
    with pytest.raises(ValueError, match="Ismétlődő"):
        deck._sanitize_config(cfg)


def test_invalid_config_file_is_not_overwritten(isolated):
    deck.CONFIG_PATH.write_text("{hibas json", encoding="utf-8")
    deck._config_cache = None
    deck._config_mtime = None
    cfg = deck.load_config()
    assert cfg["active_page"] == "live"
    assert deck.CONFIG_PATH.read_text(encoding="utf-8") == "{hibas json"
    assert deck._config_error


def test_config_round_trip(isolated):
    cfg = deck.load_config()
    cfg["pages"]["live"]["title"] = "Élő"
    saved = deck.save_config(cfg)
    assert saved["pages"]["live"]["title"] == "Élő"
    assert json.loads(deck.CONFIG_PATH.read_text(encoding="utf-8"))["pages"]["live"]["title"] == "Élő"


# ---------------------------------------------------------------------------
# Titkok
# ---------------------------------------------------------------------------

def test_admin_token_generation_preserves_other_secrets(isolated):
    deck._atomic_write_json(
        deck.SECRETS_PATH, {"admin_token": "", "obs_password": "keep", "ha_main": "also-keep"}
    )
    token = deck.ensure_admin_token()
    assert len(token) >= 24
    data = json.loads(deck.SECRETS_PATH.read_text(encoding="utf-8"))
    assert data == {"admin_token": token, "obs_password": "keep", "ha_main": "also-keep"}
    assert deck.ensure_admin_token() == token


def test_old_obs_secrets_file_is_still_read(isolated):
    deck.SECRETS_PATH.unlink()
    deck._atomic_write_json(deck.OBS_SECRETS_PATH, {"obs_password": "old-password"})
    assert deck.load_secrets()["obs_password"] == "old-password"


# ---------------------------------------------------------------------------
# HTTP, parositas, biztonsag
# ---------------------------------------------------------------------------

def test_health_and_local_config(client):
    assert client.get("/api/health").json["app"] == "stream-deck-obs"
    response = client.get("/api/config")
    assert response.status_code == 200
    assert response.json["config"]["active_page"] == "live"


def test_remote_requires_pairing_token(client):
    remote = remote_client()
    env = {"REMOTE_ADDR": "192.168.1.50"}
    assert remote.get("/api/config", environ_base=env).status_code == 401
    assert remote.get("/", environ_base=env).status_code == 401
    ok = remote.get(
        "/api/config",
        headers={"X-Deck-Token": "test-token"},
        environ_base=env,
    )
    assert ok.status_code == 200


def test_pairing_url_only_visible_on_pc(client):
    local = client.get("/api/pairing")
    assert local.status_code == 200
    assert "token=test-token" in local.json["url"]

    remote = remote_client().get(
        "/api/pairing",
        headers={"X-Deck-Token": "test-token"},
        environ_base={"REMOTE_ADDR": "192.168.1.50"},
    )
    assert remote.status_code == 403


def test_token_link_sets_cookie_and_redirects_clean(client):
    remote = remote_client()
    response = remote.get(
        "/?token=test-token", environ_base={"REMOTE_ADDR": "192.168.1.50"}
    )
    assert response.status_code == 303
    assert response.headers["Location"].endswith("/")
    assert "deck_token=test-token" in response.headers["Set-Cookie"]
    assert remote.get("/", environ_base={"REMOTE_ADDR": "192.168.1.50"}).status_code == 200


def test_mutations_require_client_header(client, monkeypatch):
    called = []
    monkeypatch.setattr(deck, "send_combo", lambda keys: called.append(keys))
    assert client.post("/press/media/6", json={}).status_code == 403
    assert called == []
    ok = client.post("/press/media/6", json={}, headers=CLIENT_HEADERS)
    assert ok.status_code == 200
    assert called == [["volumedown"]]


def test_press_debounce_prevents_double_touch(client, monkeypatch):
    called = []
    monkeypatch.setattr(deck, "send_combo", lambda keys: called.append(keys))
    first = client.post("/press/media/6", json={}, headers=CLIENT_HEADERS)
    second = client.post("/press/media/6", json={}, headers=CLIENT_HEADERS)
    assert first.json["ok"] is True
    assert second.json.get("debounced") is True
    assert len(called) == 1


def test_empty_slot_and_invalid_config_put(client):
    assert client.post("/press/live/99", json={}, headers=CLIENT_HEADERS).status_code == 404
    bad = copy.deepcopy(deck.DEFAULT_CONFIG)
    bad["pages"]["live"]["buttons"]["0"] = {"label": "X", "mode": "shell", "cmd_key": "cmd"}
    response = client.put("/api/config", json=bad, headers=CLIENT_HEADERS)
    assert response.status_code == 400
    assert "engedélyezett" in response.json["error"]


def test_shutdown_is_local_only(client):
    remote = remote_client().post(
        "/api/shutdown",
        json={},
        headers=CLIENT_HEADERS,
        environ_base={"REMOTE_ADDR": "192.168.1.50"},
    )
    assert remote.status_code == 403


# ---------------------------------------------------------------------------
# Gombmuveletek
# ---------------------------------------------------------------------------

def test_obs_action_mapping(monkeypatch):
    calls = []
    monkeypatch.setattr(
        deck, "obs_request", lambda host, port, typ, data=None: calls.append((host, port, typ, data)) or {}
    )
    cfg = {"obs": {"host": "127.0.0.1", "port": 4455, "enabled": True}}
    deck.execute_button(
        {"mode": "obs", "obs_action": "scene", "scene": "Játék"}, cfg
    )
    deck.execute_button(
        {"mode": "obs", "obs_action": "mute_toggle", "input_name": "Mic/Aux"}, cfg
    )
    assert calls == [
        ("127.0.0.1", 4455, "SetCurrentProgramScene", {"sceneName": "Játék"}),
        ("127.0.0.1", 4455, "ToggleInputMute", {"inputName": "Mic/Aux"}),
    ]


def test_shell_url_and_webhook_actions(isolated, monkeypatch):
    popen_calls = []
    monkeypatch.setattr(deck.os, "name", "nt")
    monkeypatch.setattr(deck.subprocess, "Popen", lambda cmd, **kw: popen_calls.append(cmd))
    assert deck.execute_button({"mode": "shell", "cmd_key": "notepad"}, {}) == {"shell": "notepad"}
    assert popen_calls == [["notepad.exe"]]

    opened = []
    monkeypatch.setattr(deck.webbrowser, "open", lambda url: opened.append(url) or True)
    deck.execute_button({"mode": "url", "url": "https://github.com"}, {})
    assert opened == ["https://github.com"]

    captured = {}

    class FakeResponse:
        status = 201

        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

    def fake_urlopen(req, timeout):
        captured["url"] = req.full_url
        captured["method"] = req.get_method()
        captured["auth"] = req.get_header("Authorization")
        captured["body"] = json.loads(req.data.decode("utf-8"))
        return FakeResponse()

    monkeypatch.setattr(deck.urllib.request, "urlopen", fake_urlopen)
    result = deck.execute_button(
        {
            "label": "WEBHOOK",
            "mode": "webhook",
            "url": "http://127.0.0.1:8123/api/events/deck",
            "method": "POST",
            "secret_ref": "ha_main",
        },
        {},
    )
    assert result == {"webhook_status": 201}
    assert captured["auth"] == "Bearer ha-secret"
    assert captured["body"] == {"source": "stream-deck", "label": "WEBHOOK"}


def test_obs_status_uses_one_batch(client, monkeypatch):
    calls = []

    def fake_obs_requests(host, port, requests_list, allow_partial=False):
        calls.append(requests_list)
        return [
            {"outputActive": True},
            {"outputActive": False},
            {"currentProgramSceneName": "Játék"},
            {"inputMuted": True},
        ]

    monkeypatch.setattr(deck, "obs_requests", fake_obs_requests)
    response = client.get("/api/obs/status")
    assert response.json["streaming"] is True
    assert response.json["current_scene"] == "Játék"
    assert response.json["muted"] == {"Mic/Aux": True}
    assert len(calls) == 1
    assert [item[0] for item in calls[0]] == [
        "GetStreamStatus",
        "GetRecordStatus",
        "GetCurrentProgramScene",
        "GetInputMute",
    ]


# ---------------------------------------------------------------------------
# OBS WebSocket protokoll
# ---------------------------------------------------------------------------

def server_frame(payload: bytes, opcode=0x1, fin=True):
    first = (0x80 if fin else 0) | opcode
    if len(payload) < 126:
        return bytes([first, len(payload)]) + payload
    if len(payload) < 65536:
        return bytes([first, 126]) + len(payload).to_bytes(2, "big") + payload
    return bytes([first, 127]) + len(payload).to_bytes(8, "big") + payload


def json_frame(data, opcode=0x1, fin=True):
    return server_frame(json.dumps(data).encode("utf-8"), opcode=opcode, fin=fin)


class FakeSocket:
    def __init__(self, chunks, responses):
        self.chunks = list(chunks)
        self.responses = list(responses)
        self.sent = []
        self.closed = False

    def settimeout(self, timeout):
        self.timeout = timeout

    def recv(self, size):
        if not self.chunks:
            return b""
        chunk = self.chunks.pop(0)
        if len(chunk) > size:
            self.chunks.insert(0, chunk[size:])
            return chunk[:size]
        return chunk

    def sendall(self, data):
        self.sent.append(data)
        # Az elso kuldes a HTTP kezfogas, utana identify, majd a keres.
        if len(self.sent) >= 2 and self.responses:
            self.chunks.append(self.responses.pop(0))

    def close(self):
        self.closed = True


def client_frame_payload(frame: bytes) -> bytes:
    length = frame[1] & 0x7F
    offset = 2
    if length == 126:
        length = int.from_bytes(frame[2:4], "big")
        offset = 4
    elif length == 127:
        length = int.from_bytes(frame[2:10], "big")
        offset = 10
    mask = frame[offset:offset + 4]
    payload = frame[offset + 4:offset + 4 + length]
    return bytes(byte ^ mask[i % 4] for i, byte in enumerate(payload))


def test_obs_auth_string():
    secret = base64.b64encode(hashlib.sha256(b"passwordsalt").digest())
    expected = base64.b64encode(hashlib.sha256(secret + b"challenge").digest()).decode()
    assert deck._obs_auth_string("password", "salt", "challenge") == expected


def test_obs_websocket_handshake_leftover_ping_and_fragmentation(isolated, monkeypatch):
    hello = {
        "op": 0,
        "d": {
            "obsWebSocketVersion": "5.x",
            "rpcVersion": 1,
            "authentication": {"salt": "salt", "challenge": "challenge"},
        },
    }
    identified = {"op": 2, "d": {"negotiatedRpcVersion": 1}}
    # A requestId-t a kliens generalja; a fake valaszban barmelyik ID-t
    # elfogadjuk ugy, hogy a teszt a kuldes utan nem tudja elore. Ezert
    # a valaszt a FakeSocket helyett egyedi osztaly allitja elo.
    class ObsFakeSocket(FakeSocket):
        def sendall(self, data):
            self.sent.append(data)
            if len(self.sent) == 2:  # identify
                self.chunks.append(json_frame(identified))
            elif len(self.sent) == 3:  # request
                request = json.loads(client_frame_payload(data).decode("utf-8"))
                response = {
                    "op": 7,
                    "d": {
                        "requestType": request["d"]["requestType"],
                        "requestId": request["d"]["requestId"],
                        "requestStatus": {"result": True, "code": 100},
                        "responseData": {"outputActive": True},
                    },
                }
                raw = json.dumps(response).encode("utf-8")
                self.chunks.append(server_frame(b"ping-data", opcode=0x9))
                self.chunks.append(server_frame(raw[:12], opcode=0x1, fin=False))
                self.chunks.append(server_frame(raw[12:], opcode=0x0, fin=True))

    handshake_and_hello = (
        b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"
        b"Connection: Upgrade\r\n\r\n" + json_frame(hello)
    )
    fake = ObsFakeSocket([handshake_and_hello], [])
    monkeypatch.setattr(deck.socket, "create_connection", lambda addr, timeout: fake)

    result = deck.obs_request("127.0.0.1", 4455, "GetStreamStatus")
    assert result == {"outputActive": True}
    identify = json.loads(client_frame_payload(fake.sent[1]).decode("utf-8"))
    assert identify["d"]["authentication"] == deck._obs_auth_string(
        "obs-secret", "salt", "challenge"
    )
    # A pingre pong valasz ment (opcode 0xA).
    assert any(frame[0] & 0x0F == 0xA for frame in fake.sent[3:])
    assert fake.closed is True


def test_obs_batch_partial_errors(isolated, monkeypatch):
    class BatchFakeSocket(FakeSocket):
        def sendall(self, data):
            self.sent.append(data)
            if len(self.sent) == 2:
                self.chunks.append(json_frame({"op": 2, "d": {"negotiatedRpcVersion": 1}}))
            elif len(self.sent) == 3:
                request = json.loads(client_frame_payload(data).decode("utf-8"))
                assert request["op"] == 8
                results = []
                for index, item in enumerate(request["d"]["requests"]):
                    results.append({
                        "requestType": item["requestType"],
                        "requestId": item["requestId"],
                        "requestStatus": (
                            {"result": True, "code": 100}
                            if index == 0
                            else {"result": False, "code": 600, "comment": "nincs ilyen"}
                        ),
                        "responseData": {"ok": True} if index == 0 else {},
                    })
                self.chunks.append(json_frame({"op": 9, "d": {"requestId": request["d"]["requestId"], "results": results}}))

    hello = {"op": 0, "d": {"rpcVersion": 1}}
    fake = BatchFakeSocket([
        b"HTTP/1.1 101 Switching Protocols\r\n\r\n" + json_frame(hello)
    ], [])
    monkeypatch.setattr(deck.socket, "create_connection", lambda addr, timeout: fake)
    results = deck.obs_requests(
        "127.0.0.1", 4455,
        [("GetStreamStatus", None), ("GetInputMute", {"inputName": "Nincs"})],
        allow_partial=True,
    )
    assert results[0] == {"ok": True}
    assert "nincs ilyen" in results[1]["_error"]


# ---------------------------------------------------------------------------
# Felulet es inditok
# ---------------------------------------------------------------------------

def test_pc_and_tablet_use_identical_fixed_stage():
    html = deck.HTML_PAGE
    assert "width:960px;height:540px" in html
    assert "STAGE_W=960, STAGE_H=540" in html
    assert "Math.min(window.innerWidth/STAGE_W,window.innerHeight/STAGE_H)" in html
    assert 'addEventListener("pointerdown"' in html
    assert "label.textContent=item?item.label" in html
    assert "tile.innerHTML" not in html


def test_launchers_are_console_and_powershell_free():
    vbs = (ROOT / "StreamDeck.vbs").read_text(encoding="utf-8")
    stop = (ROOT / "Stop_StreamDeck.vbs").read_text(encoding="utf-8")
    bat = (ROOT / "Start_StreamDeck.bat").read_text(encoding="utf-8")
    assert "pythonw.exe" in vbs
    assert "shell.Run command, 0, False" in vbs
    assert "powershell.exe" not in (vbs + stop + bat).lower()
    assert "pythonw.exe" in bat


def test_gitignore_protects_secrets_and_local_config():
    gitignore = (ROOT / ".gitignore").read_text(encoding="utf-8")
    for name in ("secrets.json", "obs_secrets.json", "stream_config.json", "logs/"):
        assert name in gitignore
    assert not (ROOT / "secrets.json").exists()
    assert not (ROOT / "obs_secrets.json").exists()
