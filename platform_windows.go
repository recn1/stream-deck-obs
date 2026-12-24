package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2"
)

var (
	user32DLL         = syscall.NewLazyDLL("user32.dll")
	procSendInput     = user32DLL.NewProc("SendInput")
	procVkKeyScanW    = user32DLL.NewProc("VkKeyScanW")
	procMessageBoxW   = user32DLL.NewProc("MessageBoxW")
	shell32DLL        = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32DLL.NewProc("ShellExecuteW")
)

const (
	inputKeyboard     = 1
	keyEventFKeyUp    = 0x0002
	keyEventFExtended = 0x0001
)

type keyboardInput struct {
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type mouseInput struct {
	Dx        int32
	Dy        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type hardwareInput struct {
	Msg    uint32
	ParamL uint16
	ParamH uint16
}

type inputUnion struct {
	// A legnagyobb tag merete: MOUSEINPUT.
	Data [32]byte
}

type winInput struct {
	Type uint32
	_    uint32 // igazitas 64 biten
	U    inputUnion
}

func makeKeyInput(vk uint16, up bool) winInput {
	flags := uint32(0)
	if up {
		flags |= keyEventFKeyUp
	}
	if extendedVKs[vk] {
		flags |= keyEventFExtended
	}
	ki := keyboardInput{Vk: vk, Flags: flags}
	inp := winInput{Type: inputKeyboard}
	copy(inp.U.Data[:], (*[unsafe.Sizeof(ki)]byte)(unsafe.Pointer(&ki))[:])
	return inp
}

var vkMap = buildVKMap()
var extendedVKs = map[uint16]bool{
	0x21: true, 0x22: true, 0x23: true, 0x24: true, 0x25: true, 0x26: true,
	0x27: true, 0x28: true, 0x2C: true, 0x2D: true, 0x2E: true, 0x5B: true,
	0x5C: true, 0xAD: true, 0xAE: true, 0xAF: true, 0xB0: true, 0xB1: true,
	0xB2: true, 0xB3: true,
}

func buildVKMap() map[string]uint16 {
	m := map[string]uint16{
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
	}
	for c := 'a'; c <= 'z'; c++ {
		m[string(c)] = uint16(c - 32)
	}
	for c := '0'; c <= '9'; c++ {
		m[string(c)] = uint16(c)
		m[fmt.Sprintf("num%c", c)] = uint16(0x60 + c - '0')
	}
	for i := 1; i <= 24; i++ {
		m[fmt.Sprintf("f%d", i)] = uint16(0x6F + i)
	}
	return m
}

func resolveVKSequence(keys []string) ([]uint16, error) {
	sequence := []uint16{}
	for _, keyName := range keys {
		key := strings.ToLower(strings.TrimSpace(keyName))
		if vk, ok := vkMap[key]; ok {
			sequence = append(sequence, vk)
			continue
		}
		runes := []rune(key)
		if len(runes) == 1 {
			ret, _, _ := procVkKeyScanW.Call(uintptr(runes[0]))
			scanned := int16(ret)
			if scanned == -1 {
				return nil, fmt.Errorf("Ismeretlen billentyű: %s", keyName)
			}
			modifiers := byte(scanned >> 8)
			for _, pair := range []struct {
				bit byte
				vk  uint16
			}{{1, vkMap["shift"]}, {2, vkMap["ctrl"]}, {4, vkMap["alt"]}} {
				if modifiers&pair.bit != 0 {
					found := false
					for _, existing := range sequence {
						if existing == pair.vk {
							found = true
						}
					}
					if !found {
						sequence = append(sequence, pair.vk)
					}
				}
			}
			sequence = append(sequence, uint16(byte(scanned)))
			continue
		}
		return nil, fmt.Errorf("Ismeretlen billentyű: %s", keyName)
	}
	return sequence, nil
}

func sendOneKey(vk uint16, up bool) error {
	inp := makeKeyInput(vk, up)
	ret, _, callErr := procSendInput.Call(
		1,
		uintptr(unsafe.Pointer(&inp)),
		unsafe.Sizeof(inp),
	)
	if ret != 1 {
		return fmt.Errorf("SendInput hiba (vk=%#x): %v", vk, callErr)
	}
	return nil
}

func sendKeysPlatform(keys []string) error {
	vks, err := resolveVKSequence(keys)
	if err != nil {
		return err
	}
	pressed := []uint16{}
	defer func() {
		for i := len(pressed) - 1; i >= 0; i-- {
			_ = sendOneKey(pressed[i], true)
			time.Sleep(10 * time.Millisecond)
		}
	}()
	for _, vk := range vks {
		if err := sendOneKey(vk, false); err != nil {
			return err
		}
		pressed = append(pressed, vk)
		time.Sleep(15 * time.Millisecond)
	}
	return nil
}

var windowsShellCommands = map[string][]string{
	"notepad":  {"notepad.exe"},
	"calc":     {"calc.exe"},
	"explorer": {"explorer.exe"},
	"taskmgr":  {"taskmgr.exe"},
	"control":  {"control.exe"},
	"snipping": {"SnippingTool.exe"},
}

func runShellPlatform(cmdKey string) error {
	command, ok := windowsShellCommands[cmdKey]
	if !ok {
		return errors.New("Nem engedélyezett program")
	}
	cmd := exec.Command(command[0], command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Start()
}

func openURLPlatform(rawURL string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(rawURL)
	ret, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0, 0, 1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return fmt.Errorf("Nem sikerült megnyitni: %v", callErr)
	}
	return nil
}

func findBrowserApp() string {
	candidates := []string{}
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"),
			filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"),
		)
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func openAppWindow(rawURL string) error {
	if browser := findBrowserApp(); browser != "" {
		profile := filepath.Join(executableDir(), ".browser-profile")
		cmd := exec.Command(browser,
			"--app="+rawURL,
			"--window-size=980,580",
			"--user-data-dir="+profile,
			"--no-first-run",
		)
		if err := cmd.Start(); err == nil {
			return nil
		}
	}
	return openURLPlatform(rawURL)
}

func runAppWindow(rawURL string) error {
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Stream Deck OBS",
			Width:  980,
			Height: 580,
			IconId: 1,
			Center: true,
		},
	})
	if w == nil {
		return errors.New("a WebView2 futtatókörnyezet nem érhető el")
	}
	defer w.Destroy()
	w.SetSize(720, 440, webview2.HintMin)
	w.Navigate(rawURL)
	w.Run()
	return nil
}

func showErrorPlatform(message string) {
	text, _ := syscall.UTF16PtrFromString(message)
	title, _ := syscall.UTF16PtrFromString("Stream Deck OBS")
	_, _, _ = procMessageBoxW.Call(
		0,
		uintptr(unsafe.Pointer(text)),
		uintptr(unsafe.Pointer(title)),
		0x10, // MB_ICONERROR
	)
}

func userDataDir() string {
	if appData := os.Getenv("APPDATA"); appData != "" {
		return filepath.Join(appData, "StreamDeckOBS")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "StreamDeckOBS")
}

// startOBSPlatform megkeresi es elinditja az OBS Studio-t.
// A munkakonyvtar az OBS mappaja, ahogy az OBS igenyli.
func startOBSPlatform(customPath string) error {
	candidates := []string{}
	if strings.TrimSpace(customPath) != "" {
		candidates = append(candidates, customPath)
	}
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(base, "obs-studio", "bin", "64bit", "obs64.exe"),
			filepath.Join(base, "Programs", "obs-studio", "bin", "64bit", "obs64.exe"),
		)
	}
	candidates = append(candidates,
		`C:\Program Files\obs-studio\bin\64bit\obs64.exe`,
		`C:\Program Files (x86)\obs-studio\bin\64bit\obs64.exe`,
	)
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err != nil {
			continue
		}
		cmd := exec.Command(candidate)
		cmd.Dir = filepath.Dir(candidate)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: 0x00000008 | 0x00000200, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Process.Release()
		return nil
	}
	return errors.New("az OBS nem található a szokásos helyeken; add meg az útvonalát a Beállításokban")
}
