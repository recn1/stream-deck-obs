package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

var xdotoolKeys = map[string]string{
	"ctrl": "ctrl", "control": "ctrl", "shift": "shift", "alt": "alt",
	"win": "super", "meta": "super", "enter": "Return", "space": "space",
	"tab": "Tab", "esc": "Escape", "escape": "Escape", "backspace": "BackSpace",
	"delete": "Delete", "insert": "Insert", "home": "Home", "end": "End",
	"pageup": "Prior", "pagedown": "Next",
	"up": "Up", "down": "Down", "left": "Left", "right": "Right",
	"capslock": "Caps_Lock", "numlock": "Num_Lock", "scrolllock": "Scroll_Lock",
	"printscreen": "Print", "pause": "Pause",
	"playpause": "XF86AudioPlay", "stopmedia": "XF86AudioStop",
	"volumedown": "XF86AudioLowerVolume", "volumeup": "XF86AudioRaiseVolume",
	"volumemute": "XF86AudioMute", "nexttrack": "XF86AudioNext", "prevtrack": "XF86AudioPrev",
	"minus": "minus", "plus": "plus", "comma": "comma", "period": "period",
	"slash": "slash", "backslash": "backslash", "semicolon": "semicolon",
	"apostrophe": "apostrophe", "bracketleft": "bracketleft", "bracketright": "bracketright",
	"grave": "grave",
}

func sendKeysPlatform(keys []string) error {
	mapped := make([]string, 0, len(keys))
	for _, key := range keys {
		k := strings.ToLower(strings.TrimSpace(key))
		if name, ok := xdotoolKeys[k]; ok {
			mapped = append(mapped, name)
		} else if len([]rune(k)) == 1 || (len(k) > 1 && k[0] == 'f') || strings.HasPrefix(k, "num") {
			name := k
			if strings.HasPrefix(k, "num") && len(k) == 4 {
				name = "KP_" + k[3:]
			} else if len(k) > 1 && k[0] == 'f' {
				name = strings.ToUpper(k)
			}
			mapped = append(mapped, name)
		} else {
			return fmt.Errorf("Ismeretlen billentyű: %s", key)
		}
	}
	combo := strings.Join(mapped, "+")
	if path, err := exec.LookPath("xdotool"); err == nil {
		cmd := exec.Command(path, "key", "--clearmodifiers", combo)
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("Az xdotool nem tudta elküldeni a billentyűt: %w", err)
		}
		return nil
	}
	if path, err := exec.LookPath("ydotool"); err == nil {
		// Az ydotool key szintaxisa eltero; egyszeru kombinacioknal a
		// xdotool az ajanlott. Itt csak jelezzuk a hianyt, nem talalgatunk.
		_ = path
	}
	return errors.New("Linuxon a hotkey gombokhoz xdotool szükséges (X11), vagy használd az OBS gombokat")
}

var linuxShellCandidates = map[string][][]string{
	"notepad":  {{"gnome-text-editor"}, {"gedit"}, {"kate"}, {"mousepad"}, {"xed"}},
	"calc":     {{"gnome-calculator"}, {"kcalc"}, {"galculator"}, {"qalculate-gtk"}},
	"explorer": {{"xdg-open", ""}}, // ures = sajat mappa, lent helyettesitjuk
	"taskmgr":  {{"gnome-system-monitor"}, {"plasma-systemmonitor"}, {"ksysguard"}, {"xfce4-taskmanager"}},
	"control":  {{"gnome-control-center"}, {"systemsettings"}, {"xfce4-settings-manager"}},
	"snipping": {{"gnome-screenshot", "-i"}, {"spectacle", "-r"}, {"xfce4-screenshooter", "-r"}},
}

func runShellPlatform(cmdKey string) error {
	candidates, ok := linuxShellCandidates[cmdKey]
	if !ok {
		return errors.New("Nem engedélyezett program")
	}
	for _, candidate := range candidates {
		path, err := exec.LookPath(candidate[0])
		if err != nil {
			continue
		}
		args := append([]string{}, candidate[1:]...)
		for i, arg := range args {
			if arg == "" {
				home, _ := os.UserHomeDir()
				args[i] = home
			}
		}
		cmd := exec.Command(path, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
	}
	return fmt.Errorf("Nem található megfelelő Linux program ehhez: %s", cmdKey)
}

func openURLPlatform(rawURL string) error {
	path, err := exec.LookPath("xdg-open")
	if err != nil {
		return errors.New("Az xdg-open nem található")
	}
	cmd := exec.Command(path, rawURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

func openAppWindow(rawURL string) error {
	for _, browser := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "microsoft-edge"} {
		path, err := exec.LookPath(browser)
		if err != nil {
			continue
		}
		profile := filepath.Join(executableDir(), ".browser-profile")
		cmd := exec.Command(path,
			"--app="+rawURL,
			"--window-size=980,580",
			"--user-data-dir="+profile,
			"--no-first-run",
		)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err == nil {
			return nil
		}
	}
	return openURLPlatform(rawURL)
}

func runAppWindow(rawURL string) error {
	// Linuxon nincs beepitett WebView fuggoseg nelkul; app-ablakot
	// nyitunk, es varunk a leallitasra (Ctrl+C vagy --stop), kulonben
	// a szerver azonnal leallna az ablak megnyitasa utan.
	if err := openAppWindow(rawURL); err != nil {
		return err
	}
	waitForSignal()
	return nil
}

func showErrorPlatform(message string) {
	fmt.Fprintln(os.Stderr, message)
}

func userDataDir() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "stream-deck-obs")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "stream-deck-obs")
}

// startOBSPlatform megkeresi es elinditja az OBS Studio-t.
func startOBSPlatform(customPath string) error {
	var cmd *exec.Cmd
	if strings.TrimSpace(customPath) != "" {
		cmd = exec.Command(customPath)
	} else if path, err := exec.LookPath("obs"); err == nil {
		cmd = exec.Command(path)
	} else if path, err := exec.LookPath("flatpak"); err == nil {
		cmd = exec.Command(path, "run", "com.obsproject.Studio")
	} else {
		return errors.New("az OBS nem található; telepítsd, vagy add meg az útvonalát a Beállításokban")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
