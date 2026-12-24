# Stream Deck OBS — ingyenes, nyílt forráskódú Stream Deck

🌐 [English](README.md) · [Magyar](README.md) · [Deutsch](docs/README.de.md) · [Polski](docs/README.pl.md) · [中文](docs/README.zh.md) · [Русский](docs/README.ru.md) · [Español](docs/README.es.md) · [Français](docs/README.fr.md) · [Português](docs/README.pt.md) · [Italiano](docs/README.it.md) · [日本語](docs/README.ja.md) · [한국어](docs/README.ko.md)

**Free and open-source Stream Deck for OBS Studio.** Turn any tablet into a stream deck: control OBS scenes, streaming, recording, microphone and hotkeys from your PC or tablet. Windows and Linux, no Python required, MIT licensed.

Helyi, magyar nyelvű Stream Deck Windows PC-hez, Linuxhoz és tablethez. Alapból natív programként fut: Windowson `StreamDeckOBS.exe`, Linuxon `stream-deck-linux`. Python nem kell hozzá. A PC-s ablak és a tablet **pontosan ugyanazt a 960×540-es felületet** használja: tableten a teljes design arányosan skálázódik a képernyőhöz, nem készül külön mobilos elrendezés.

## Mit tud?

- OBS Studio vezérlés WebSocket 5.x kapcsolaton:
  - stream és felvétel start/stop,
  - jelenetváltás,
  - mikrofon/forrás némítás,
  - Replay Buffer mentés,
  - élő állapot: LIVE, REC, aktuális jelenet és némított forrás.
- Windows hotkeyek és médigombok.
- Engedélyezett Windows programok indítása (Jegyzettömb, Számológép, Fájlkezelő stb.).
- Weboldal megnyitása a PC-n.
- Webhook hívás, opcionális Bearer titokkal.
- **12 nyelvű felület** automatikus felismeréssel: magyar, angol, német, lengyel, kínai, orosz, spanyol, francia, portugál, olasz, japán, koreai. A nyelv a fejlécben egy kattintással váltható.
- Indításkor **automatikusan megnyitja az OBS-t**, ha még nem fut.
- **Egyedi design**: témák (Sötét, Neon, Óceán, Naplemente, Világos), saját színek, lekerekítés, ikon- és feliratméret.
- **Ikonok minden gombon**: 37 beépített ikon, ikon színe, vagy **saját kép feltöltése** ikonként.
- Gombok **hozzáadása és törlése** egy kattintással szerkesztő módban, több oldal, sor/oszlop beállítás.
- OBS jelenetek és források listából választhatók szerkesztéskor.
- Veszélyes műveleteknél opcionális megerősítés.
- Tablet párosítás tokennel; a helyi hálózaton nem elég csak ismerni a címet.
- Konzol- és PowerShell-ablak nélküli indítás.
- Naplófájl hibakereséshez: `logs/stream_deck.log`.

## Gyors indítás Windowson

1. Csomagold ki a zipet.
2. Indítsd a **`StreamDeckOBS.exe`** fájlt dupla kattintással. Nem kell Python, nem nyílik konzol- vagy PowerShell-ablak.
3. Opcionálisan futtasd a `Create_Desktop_Shortcut.vbs` fájlt asztali parancsikonhoz.
4. Leállítás: zárd be a PC-s ablakot, vagy futtasd a `Stop_StreamDeck.vbs` fájlt.

Ha már fut egy példány, a második indítás nem indít még egy szervert, csak előhozza a felületet.

## Gyors indítás Linuxon

```bash
chmod +x stream-deck-linux
./stream-deck-linux
```

Asztali indítóhoz:

```bash
./install_linux_desktop.sh
```

Linuxon az OBS, webhook, weboldal és programindító gombok működnek. A hotkey/média gombokhoz X11 alatt `xdotool` szükséges:

```bash
sudo apt install xdotool
```

Wayland alatt a globális billentyűküldést a rendszer korlátozza; ilyenkor az OBS gombok ajánlottak.

## Tablet csatlakoztatása

1. A PC és a tablet legyen ugyanazon a Wi-Fi hálózaton.
2. A PC-s Stream Deckben nyisd meg a **Beállítások** részt.
3. A tableten nyisd meg a PC címét a böngészőben (például `http://192.168.1.10:5000`), és írd be a Beállításokban látható **6 jegyű párosító kódot**. A kód 10 percig érvényes.
4. Vagy másold ki a **Tablet párosító címe** mezőt, és nyisd meg azt a tableten.

A párosító cím tokent tartalmaz. Ne oszd meg mással, és ne tedd fel GitHubra. A tablet ezután sütiben őrzi a párosítást.

Ha a tablet nem éri el a PC-t, a Windows tűzfal valószínűleg kérdezett vagy blokkol. Engedélyezd a `StreamDeckOBS.exe` számára a **magánhálózati** elérést. Nyilvános hálózaton ne engedélyezd.

Fekvő tájolásban a felület kitölti a tabletet. Álló tájolásban ugyanaz a design kisebb méretben, középre igazítva jelenik meg.

## OBS beállítása

1. OBS Studio → **Eszközök → WebSocket Server Settings**.
2. Kapcsold be a szervert. Az alap port: `4455`.
3. Ha jelszót állítasz be az OBS-ben, másold a projekt mappájában lévő `secrets.json` fájl `obs_password` mezőjébe.
4. A jelenet- és forrásneveknek pontosan egyezniük kell az OBS-ben látható nevekkel, például `Játék`, `Chat`, `BRB`, `Mic/Aux`.

A `secrets.json` első indításkor automatikusan létrejön. Példa: `secrets.example.json`.

```json
{
  "admin_token": "automatikusan generált párosító token",
  "obs_password": "az OBS WebSocket jelszava, ha van",
  "ha_main": "opcionális webhook titok"
}
```

A valódi `secrets.json`, `obs_secrets.json` és `stream_config.json` fájlokat a `.gitignore` kizárja a GitHub feltöltésből.

## Gombok szerkesztése

A felületen:

1. **Szerkesztés** gomb.
2. Koppints/kattints egy gombra.
3. Állítsd be a feliratot, színt és módot.
4. Mentés.

A **Beállítások** alatt módosítható a rács mérete, az OBS host/port, az aktuális oldal neve, és új oldal is létrehozható.

A konfiguráció fájlja: `stream_config.json`. A GitHubra szánt minta: `stream_config.example.json`.

## Build forrásból

A natív változat Go nyelven készült, ezért ugyanabból a forrásból készül a Windows exe és a Linux bináris.

Windows exe:

```bat
build_windows.bat
```

Linux bináris:

```bash
./build_linux.sh
```

A Windows exe GUI alrendszerrel készül (`-H=windowsgui`), tehát indításkor nem nyílik konzolablak. A `stream_config.json` és `secrets.json` a program mellett marad, így továbbra is szerkeszthető.

GitHubon a **Build Windows EXE and Linux** workflow kézzel indítható, és letölthető artifactként elkészíti mindkét binárist.

## Fejlesztés és tesztek

```bash
go vet ./...
go test ./... -count=1
```

Csak szerver, ablak nélkül:

```bash
./stream-deck-linux --server-only
# Windowson: StreamDeckOBS.exe --server-only
```

Böngészős PC-felület:

```bash
./stream-deck-linux --browser
```

Leállítás parancssorból:

```bash
./stream-deck-linux --stop
```

A régi Python változat (`stream_deck.py`) megmaradt tartaléknak, de az alapértelmezett és ajánlott indítás a natív exe/bináris.

## Biztonság

- A PC-s felület helyben, `127.0.0.1`-ről token nélkül működik.
- Tabletről és más helyi hálózati eszközről párosító token kell.
- A tokenes párosító cím csak a PC-s ablakban kérhető le.
- Módosító kéréseknél külön kliensfejléc is szükséges, így egy véletlen weboldal nem tud gombot nyomni a háttérben.
- Programindításnál csak rögzített engedélylista használható, tetszőleges parancs nem adható meg a felületről.
- A webhook titka nem kerül vissza a böngészőbe és nem íródik naplóba.
- Ne tedd ki a szervert közvetlenül az internetre porttovábbítással.

## Fájlok

| Fájl | Szerep |
|---|---|
| `StreamDeckOBS.exe` | Windows program, dupla kattintással indul |
| `stream-deck-linux` | Linux program |
| `main.go`, `platform_*.go` | A natív alkalmazás forrása |
| `stream_deck.py` | Régi Python tartalék változat |
| `StreamDeck.vbs` | Konzol nélküli indítás |
| `Stop_StreamDeck.vbs` | Leállítás ablak nélkül |
| `build_windows.bat` / `build_linux.sh` | Build forrásból (csak fejlesztéshez) |
| `Create_Desktop_Shortcut.vbs` | Asztali parancsikon |
| `stream_config.example.json` | GitHubra tehető minta-konfiguráció |
| `secrets.example.json` | Titkok mintája, valódi értékek nélkül |
| `tests/` | Automatikus tesztek |
| `.github/workflows/` | GitHub Actions tesztek és Windows exe build |

## Hibakeresés

- **Nem indul:** nézd meg a `logs/stream_deck.log` fájlt. Windowson a WebView2 futtatókörnyezet hiánya esetén a program böngészős app-ablakra vált; ha az sem nyílik, a hibaüzenet megadja a helyi címet.
- **Port foglalt:** a Beállításokban válassz másik szerverportot, majd indítsd újra.
- **OBS offline:** ellenőrizd, hogy az OBS fut, a WebSocket szerver be van kapcsolva, a port `4455`, és a jelszó egyezik.
- **Tablet nem csatlakozik:** azonos Wi-Fi, Windows tűzfal magánhálózati engedély, és a PC-s Beállításokból másolt párosító cím kell.
- **Hotkey nem működik:** egyes játékok rendszergazdaként futnak; ilyenkor a Stream Decket is rendszergazdaként kell indítani, különben a Windows blokkolhatja a billentyűküldést.

## Licenc

MIT licenc: ingyen használható, módosítható és terjeszthető. Részletek a [LICENSE](LICENSE) fájlban.

## Free vs Pro (planned)

The free version includes full OBS control, hotkeys, media keys, all 12 interface languages, preset design themes and built-in icons, with up to **4 pages and 32 buttons**.

A **Pro** version is planned later with unlimited pages/buttons, custom design colors, custom icon images and webhook/automation buttons. Existing setups keep working; Pro features are marked "coming soon" in the app.

Az ingyenes verzió legfeljebb 4 oldalt és 32 gombot tartalmaz, előre elkészített témákkal és beépített ikonokkal. A Pro verzió később korlátlan oldalt/gombot, egyedi designt, saját ikonképeket és webhook gombokat ad majd.

## Code signing policy

Free code signing provided by SignPath.io, certificate by SignPath Foundation. See [CODE_SIGNING.md](CODE_SIGNING.md). Privacy policy: [PRIVACY.md](PRIVACY.md).
