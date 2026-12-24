#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
APP_DIR="$(pwd)"
DESKTOP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
mkdir -p "$DESKTOP_DIR"
cat > "$DESKTOP_DIR/stream-deck-obs.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Stream Deck OBS
Comment=OBS vezérlő PC-re és tabletre
Exec=$APP_DIR/stream-deck-linux
Path=$APP_DIR
Icon=$APP_DIR/assets/stream-deck.png
Terminal=false
Categories=AudioVideo;Utility;
EOF
chmod +x "$DESKTOP_DIR/stream-deck-obs.desktop" stream-deck-linux
echo "Kész: Stream Deck OBS megjelenik az alkalmazások között."
