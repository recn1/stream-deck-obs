# Stream Deck OBS — free, open-source Stream Deck for OBS Studio

🌐 [English](README.md) · [Magyar](docs/README.hu.md) · [Deutsch](docs/README.de.md) · [Polski](docs/README.pl.md) · [中文](docs/README.zh.md) · [Русский](docs/README.ru.md) · [Español](docs/README.es.md) · [Français](docs/README.fr.md) · [Português](docs/README.pt.md) · [Italiano](docs/README.it.md) · [日本語](docs/README.ja.md) · [한국어](docs/README.ko.md)

**Turn any tablet into a free Stream Deck for OBS Studio.** Control OBS scenes, streaming, recording, microphone and hotkeys from your PC or tablet. Windows and Linux, no Python required, MIT licensed.

The PC window and the tablet use **exactly the same 960×540 interface**: on a tablet the whole design scales proportionally to the screen, there is no separate mobile layout.

## Download

Get the latest release from the [Releases page](https://github.com/recn1/stream-deck-obs/releases/latest), unzip it, and run `StreamDeckOBS.exe` on Windows or `stream-deck-linux` on Linux. No console or PowerShell window opens.

## Features

- OBS Studio control over WebSocket 5.x:
  - start/stop streaming and recording,
  - scene switching,
  - mute microphone/sources,
  - save the Replay Buffer,
  - live status: LIVE, REC, current scene and muted sources.
- Windows hotkeys and media keys.
- Launch allow-listed Windows programs (Notepad, Calculator, File Explorer, etc.).
- Open a website on the PC.
- **12 interface languages** with automatic detection: English, Hungarian, German, Polish, Chinese, Russian, Spanish, French, Portuguese, Italian, Japanese and Korean. Switch language with one click in the header.
- **Auto-launches OBS** on startup if it is not running yet.
- **Design themes** (Dark, Neon, Ocean, Sunset, Light), corner rounding, icon and label sizes.
- **Icons on every button**: 37 built-in icons with icon colors.
- Add and delete buttons with one click in edit mode, multiple pages, row/column settings.
- OBS scenes and sources are selectable from a list while editing.
- Optional confirmation for dangerous actions.
- Tablet pairing with a 6-digit code; knowing the address on the local network is not enough.
- Log file for troubleshooting: `logs/stream_deck.log`.

## Quick start on Windows

1. Unzip the release.
2. Double-click **`StreamDeckOBS.exe`**. No Python needed, no console or PowerShell window.
3. Optionally run `Create_Desktop_Shortcut.vbs` for a desktop shortcut.
4. To stop: close the PC window, or run `Stop_StreamDeck.vbs`.

If an instance is already running, starting it again does not start a second server, it just brings the interface forward.

## Quick start on Linux

```
chmod +x stream-deck-linux
./stream-deck-linux
```

Desktop launcher: `./install_linux_desktop.sh`

On Linux the OBS, website and program-launcher buttons work. Hotkey/media buttons need `xdotool` under X11 (`sudo apt install xdotool`); under Wayland global key sending is restricted by the system, so OBS buttons are recommended there.

## Connecting a tablet

1. Put the PC and the tablet on the same Wi-Fi network.
2. Open **Settings** in the PC Stream Deck.
3. On the tablet, open the PC's address in a browser (for example `http://192.168.1.10:5000`) and enter the **6-digit pairing code** shown in Settings. The code is valid for 10 minutes.
4. Or copy the **Tablet pairing address** field and open that on the tablet.

The pairing address contains a token. Do not share it and do not put it on GitHub. The tablet then keeps the pairing in a cookie.

If the tablet cannot reach the PC, the Windows firewall is probably blocking it. Allow `StreamDeckOBS.exe` on **private networks** only, never on public networks.

In landscape the interface fills the tablet. In portrait the same design appears smaller, centered.

## OBS setup

1. OBS Studio → **Tools → WebSocket Server Settings**.
2. Enable the server. Default port: `4455`.
3. If you set a password in OBS, copy it into the `obs_password` field of `secrets.json` in the project folder.
4. Scene and source names must match exactly what OBS shows, for example `Game`, `Chat`, `BRB`, `Mic/Aux`.

`secrets.json` is created automatically on first start. Example: `secrets.example.json`. The real `secrets.json`, `obs_secrets.json` and `stream_config.json` files are excluded from GitHub uploads by `.gitignore`.

## Editing buttons

In the interface: **Edit** button → click a button → set label, color and mode → Save. Under **Settings** you can change the grid size, OBS host/port and the current page name, and create new pages. The configuration file is `stream_config.json`; `stream_config.example.json` is the sample meant for GitHub.

## Build from source

The native version is written in Go, so the Windows exe and the Linux binary come from the same source: `build_windows.bat` on Windows, `./build_linux.sh` on Linux. The Windows exe is built with the GUI subsystem (`-H=windowsgui`), so no console window opens.

On GitHub, the **Build Windows EXE and Linux** workflow can be started manually and produces both binaries as downloadable artifacts. Tests: `go vet ./...` and `go test ./... -count=1`.

## Security

- The PC interface works locally from `127.0.0.1` without a token.
- Tablets and other local-network devices need the pairing token.
- The token pairing address can only be retrieved in the PC window.
- Modifying requests also require a separate client header, so a random website cannot press buttons in the background.
- Program launching uses a fixed allow-list; arbitrary commands cannot be entered from the interface.
- Do not expose the server directly to the internet with port forwarding.

## Free vs Pro (planned)

The free version includes full OBS control, hotkeys, media keys, all 12 interface languages, preset design themes and built-in icons, with up to **4 pages and 32 buttons**.

A **Pro** version is planned later with unlimited pages/buttons, custom design colors, custom icon images and webhook/automation buttons. Existing setups keep working; Pro features are marked "coming soon" in the app.

## License

MIT license: free to use, modify and distribute. See the [LICENSE](LICENSE) file.

## Code signing policy

Free code signing provided by SignPath.io, certificate by SignPath Foundation. See [CODE_SIGNING.md](CODE_SIGNING.md). Privacy policy: [PRIVACY.md](PRIVACY.md).

> **Using a phone instead of a tablet, or want Discord / TeamSpeak / Streamlabs buttons too?** Check out [TapDeck](https://github.com/recn1/tapdeck) — my other free, open-source deck, with QR pairing and its own desktop window.
