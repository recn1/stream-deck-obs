package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const version = "1.5.1"

// Ingyenes verzió korlátai; a Pro verzió ezeket oldja majd fel.
const (
	freeMaxPages   = 4
	freeMaxButtons = 32
)

//go:embed web/index.html
var indexHTML []byte

//go:embed web/pairing.html
var pairingHTML []byte

//go:embed stream_config.example.json
var defaultConfigJSON []byte

type ServerConfig struct {
	Port     int  `json:"port"`
	AllowLAN bool `json:"allow_lan"`
}

type OBSConfig struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Enabled   bool   `json:"enabled"`
	AutoStart bool   `json:"auto_start"`
	Path      string `json:"path,omitempty"`
}

type Button struct {
	Label     string   `json:"label"`
	Color     string   `json:"color"`
	Icon      string   `json:"icon,omitempty"`
	IconColor string   `json:"icon_color,omitempty"`
	IconImage string   `json:"icon_image,omitempty"`
	Mode      string   `json:"mode"`
	Confirm   bool     `json:"confirm,omitempty"`
	ObsAction string   `json:"obs_action,omitempty"`
	Scene     string   `json:"scene,omitempty"`
	InputName string   `json:"input_name,omitempty"`
	Keys      []string `json:"keys,omitempty"`
	CmdKey    string   `json:"cmd_key,omitempty"`
	URL       string   `json:"url,omitempty"`
	Method    string   `json:"method,omitempty"`
	SecretRef string   `json:"secret_ref,omitempty"`
}

type Page struct {
	Title   string            `json:"title"`
	Buttons map[string]Button `json:"buttons"`
}

type Theme struct {
	Preset     string `json:"preset"`
	Background string `json:"background"`
	Stage      string `json:"stage"`
	Tile       string `json:"tile"`
	Accent     string `json:"accent"`
	Text       string `json:"text"`
	Radius     int    `json:"radius"`
	IconSize   int    `json:"icon_size"`
	LabelSize  int    `json:"label_size"`
}

func defaultTheme() Theme {
	return Theme{
		Preset: "premium", Background: "#02090b", Stage: "#04141a", Tile: "#0a2027",
		Accent: "#d4af6a", Text: "#f2ead8", Radius: 14, IconSize: 36, LabelSize: 19,
	}
}

type Config struct {
	Version    int             `json:"version"`
	Cols       int             `json:"cols"`
	Rows       int             `json:"rows"`
	ActivePage string          `json:"active_page"`
	Language   string          `json:"language"`
	Server     ServerConfig    `json:"server"`
	OBS        OBSConfig       `json:"obs"`
	Theme      Theme           `json:"theme"`
	Pages      map[string]Page `json:"pages"`
}

type App struct {
	dir             string
	configPath      string
	secretsPath     string
	obsSecretsPath  string
	runtimePath     string
	logger          *log.Logger
	mu              sync.RWMutex
	cfg             *Config
	cfgMtime        time.Time
	cfgErr          string
	lastPressMu     sync.Mutex
	lastPress       map[string]time.Time
	server          *http.Server
	port            int
	tokenMu         sync.Mutex
	cachedToken     string
	pairMu          sync.Mutex
	pairCode        string
	pairCodeExpiry  time.Time
	pairAttempts    int
	shutdownFunc    func()
	sendKeysFunc    func([]string) error
	shellFunc       func(string) error
	openURLFunc     func(string) error
	obsRequestsFunc func(string, int, []obsRequest, bool) ([]map[string]any, error)
}

func newApp(dir string) *App {
	return &App{
		dir:            dir,
		configPath:     filepath.Join(dir, "stream_config.json"),
		secretsPath:    filepath.Join(dir, "secrets.json"),
		obsSecretsPath: filepath.Join(dir, "obs_secrets.json"),
		runtimePath:    filepath.Join(dir, ".stream_deck_runtime.json"),
		logger:         log.New(io.Discard, "", log.LstdFlags),
		lastPress:      map[string]time.Time{},
		sendKeysFunc:   sendKeysPlatform,
		shellFunc:      runShellPlatform,
		openURLFunc:    openURLPlatform,
		obsRequestsFunc: func(host string, port int, reqs []obsRequest, partial bool) ([]map[string]any, error) {
			return obsRequests(host, port, reqs, partial, loadSecretsFrom(dir))
		},
	}
}

func (a *App) setupLogger(console bool) {
	writers := []io.Writer{}
	logDir := filepath.Join(a.dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err == nil {
		if f, err := os.OpenFile(filepath.Join(logDir, "stream_deck.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			writers = append(writers, f)
		}
	}
	if console {
		writers = append(writers, os.Stderr)
	}
	if len(writers) == 0 {
		writers = append(writers, io.Discard)
	}
	a.logger = log.New(io.MultiWriter(writers...), "", log.LstdFlags)
}

// ---------------------------------------------------------------------------
// Konfiguracio
// ---------------------------------------------------------------------------

var (
	obsActions   = map[string]bool{"stream_toggle": true, "record_toggle": true, "replay_save": true, "scene": true, "mute_toggle": true}
	shellKeys    = map[string]bool{"notepad": true, "calc": true, "explorer": true, "taskmgr": true, "control": true, "snipping": true}
	colorRe      = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	colorShortRe = regexp.MustCompile(`^#[0-9a-fA-F]{3}$`)
	secretRefRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	pageIDRe     = regexp.MustCompile(`[^a-z0-9_-]`)
	knownKeys    = buildKnownKeys()
)

func buildKnownKeys() map[string]bool {
	keys := map[string]bool{}
	for _, k := range []string{
		"ctrl", "control", "shift", "alt", "win", "meta", "enter", "space", "tab", "esc", "escape",
		"backspace", "delete", "insert", "home", "end", "pageup", "pagedown", "up", "down", "left", "right",
		"capslock", "numlock", "scrolllock", "printscreen", "pause", "playpause", "stopmedia",
		"volumedown", "volumeup", "volumemute", "nexttrack", "prevtrack",
		"minus", "plus", "comma", "period", "slash", "backslash", "semicolon", "apostrophe",
		"bracketleft", "bracketright", "grave",
	} {
		keys[k] = true
	}
	for c := 'a'; c <= 'z'; c++ {
		keys[string(c)] = true
	}
	for c := '0'; c <= '9'; c++ {
		keys[string(c)] = true
		keys[fmt.Sprintf("num%c", c)] = true
	}
	for i := 1; i <= 24; i++ {
		keys[fmt.Sprintf("f%d", i)] = true
	}
	return keys
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func asBool(v any, def bool) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "true", "yes", "igen", "on":
			return true
		case "0", "false", "no", "nem", "off":
			return false
		}
		return def
	case nil:
		return def
	default:
		return true
	}
}

func clampInt(v any, def, min, max int, field string) (int, error) {
	if v == nil {
		return def, nil
	}
	var n int
	switch x := v.(type) {
	case float64:
		n = int(x)
	case int:
		n = x
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, fmt.Errorf("Hibás szám: %s", field)
		}
		n = parsed
	default:
		return 0, fmt.Errorf("Hibás szám: %s", field)
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n, nil
}

func cleanColorOr(v any, fallback string) string {
	c := strings.ToLower(strings.TrimSpace(asString(v)))
	if colorShortRe.MatchString(c) {
		c = "#" + string([]byte{c[1], c[1], c[2], c[2], c[3], c[3]})
	}
	if !colorRe.MatchString(c) {
		return fallback
	}
	return c
}

var iconImageRe = regexp.MustCompile(`^data:image/(png|jpeg|webp|gif|svg\+xml);base64,[A-Za-z0-9+/=]+$`)

var supportedLanguages = map[string]bool{
	"auto": true, "hu": true, "en": true, "de": true, "pl": true,
	"zh": true, "ru": true, "es": true, "fr": true, "pt": true,
	"it": true, "ja": true, "ko": true,
}

func sanitizeLanguage(raw any) string {
	language := strings.ToLower(strings.TrimSpace(asString(raw)))
	if supportedLanguages[language] {
		return language
	}
	return "auto"
}

func sanitizeTheme(raw any) Theme {
	theme := defaultTheme()
	m := asMap(raw)
	if m == nil {
		return theme
	}
	preset := strings.ToLower(strings.TrimSpace(asString(m["preset"])))
	switch preset {
	case "dark", "neon", "ocean", "sunset", "light", "custom":
		theme.Preset = preset
	}
	theme.Background = cleanColorOr(m["background"], theme.Background)
	theme.Stage = cleanColorOr(m["stage"], theme.Stage)
	theme.Tile = cleanColorOr(m["tile"], theme.Tile)
	theme.Accent = cleanColorOr(m["accent"], theme.Accent)
	theme.Text = cleanColorOr(m["text"], theme.Text)
	if radius, err := clampInt(m["radius"], theme.Radius, 0, 32, "theme.radius"); err == nil {
		theme.Radius = radius
	}
	if size, err := clampInt(m["icon_size"], theme.IconSize, 24, 56, "theme.icon_size"); err == nil {
		theme.IconSize = size
	}
	if size, err := clampInt(m["label_size"], theme.LabelSize, 14, 28, "theme.label_size"); err == nil {
		theme.LabelSize = size
	}
	return theme
}

func cleanColor(v any) string {
	c := strings.ToLower(strings.TrimSpace(asString(v)))
	if colorShortRe.MatchString(c) {
		c = "#" + string([]byte{c[1], c[1], c[2], c[2], c[3], c[3]})
	}
	if !colorRe.MatchString(c) {
		return "#3e63dd"
	}
	return c
}

func cleanURL(v any, field string) (string, error) {
	raw := strings.TrimSpace(asString(v))
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("Hibás %s: csak http:// vagy https:// cím adható meg", field)
	}
	if len(raw) > 500 {
		raw = raw[:500]
	}
	return raw, nil
}

func cleanKeys(v any) ([]string, error) {
	var raw []string
	switch x := v.(type) {
	case string:
		for _, p := range strings.Split(x, "+") {
			if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
				raw = append(raw, p)
			}
		}
	case []any:
		for _, p := range x {
			if s := strings.ToLower(strings.TrimSpace(asString(p))); s != "" {
				raw = append(raw, s)
			}
		}
	case []string:
		for _, p := range x {
			if s := strings.ToLower(strings.TrimSpace(p)); s != "" {
				raw = append(raw, s)
			}
		}
	}
	seen := map[string]bool{}
	keys := []string{}
	for _, k := range raw {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("Hotkey módban legalább egy billentyű kell")
	}
	if len(keys) > 6 {
		return nil, errors.New("Legfeljebb 6 billentyű lehet egy kombinációban")
	}
	for _, k := range keys {
		if !knownKeys[k] && len([]rune(k)) != 1 {
			return nil, fmt.Errorf("Ismeretlen billentyű: %s", k)
		}
	}
	return keys, nil
}

func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func sanitizeButton(raw any, idx int) (Button, error) {
	m := asMap(raw)
	if m == nil {
		return Button{}, fmt.Errorf("A(z) %d. gomb beállítása hibás", idx+1)
	}
	mode := strings.ToLower(strings.TrimSpace(asString(m["mode"])))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(asString(m["type"])))
	}
	switch mode {
	case "hotkey", "media":
		mode = "keys"
	case "shell_ref":
		mode = "shell"
	case "api_ref", "api":
		mode = "webhook"
	case "":
		mode = "keys"
	}
	if mode != "obs" && mode != "keys" && mode != "shell" && mode != "url" && mode != "webhook" {
		return Button{}, fmt.Errorf("Ismeretlen gombmód: %s", mode)
	}
	label := truncate(strings.TrimSpace(asString(m["label"])), 32)
	if label == "" {
		label = fmt.Sprintf("GOMB %d", idx+1)
	}
	icon := strings.ToLower(strings.TrimSpace(asString(m["icon"])))
	if icon != "" && icon != "auto" {
		if _, ok := buttonIcons[icon]; !ok {
			icon = ""
		}
	}
	iconColor := ""
	if strings.TrimSpace(asString(m["icon_color"])) != "" {
		iconColor = cleanColor(m["icon_color"])
	}
	iconImage := strings.TrimSpace(asString(m["icon_image"]))
	if len(iconImage) > 300000 || (iconImage != "" && !iconImageRe.MatchString(iconImage)) {
		iconImage = ""
	}
	b := Button{Label: label, Color: cleanColor(m["color"]), Mode: mode, Icon: icon, IconColor: iconColor, IconImage: iconImage}
	switch mode {
	case "obs":
		action := strings.TrimSpace(asString(m["obs_action"]))
		if action == "" {
			action = "stream_toggle"
		}
		if !obsActions[action] {
			return Button{}, fmt.Errorf("Ismeretlen OBS művelet: %s", action)
		}
		b.ObsAction = action
		if action == "scene" {
			b.Scene = truncate(strings.TrimSpace(asString(m["scene"])), 80)
			if b.Scene == "" {
				return Button{}, fmt.Errorf("Hiányzik az OBS jelenet neve: %s", label)
			}
		}
		if action == "mute_toggle" {
			b.InputName = truncate(strings.TrimSpace(asString(m["input_name"])), 80)
			if b.InputName == "" {
				b.InputName = "Mic/Aux"
			}
		}
	case "keys":
		keys, err := cleanKeys(m["keys"])
		if err != nil {
			return Button{}, err
		}
		b.Keys = keys
	case "shell":
		b.CmdKey = strings.ToLower(strings.TrimSpace(asString(m["cmd_key"])))
		if !shellKeys[b.CmdKey] {
			return Button{}, fmt.Errorf("Nem engedélyezett program: %s", b.CmdKey)
		}
	case "url":
		u, err := cleanURL(m["url"], "webcím")
		if err != nil {
			return Button{}, err
		}
		b.URL = u
	case "webhook":
		u, err := cleanURL(m["url"], "webhook cím")
		if err != nil {
			return Button{}, err
		}
		b.URL = u
		b.Method = strings.ToUpper(strings.TrimSpace(asString(m["method"])))
		if b.Method == "" {
			b.Method = "POST"
		}
		if b.Method != "GET" && b.Method != "POST" {
			return Button{}, errors.New("A webhook csak GET vagy POST lehet")
		}
		b.SecretRef = strings.TrimSpace(asString(m["secret_ref"]))
		if b.SecretRef != "" && !secretRefRe.MatchString(b.SecretRef) {
			return Button{}, errors.New("Hibás secret_ref név")
		}
	}
	defaultConfirm := (mode == "obs" && (b.ObsAction == "stream_toggle" || b.ObsAction == "record_toggle")) ||
		(mode == "keys" && len(b.Keys) == 2 && b.Keys[0] == "win" && b.Keys[1] == "l")
	b.Confirm = asBool(m["confirm"], defaultConfirm)
	return b, nil
}

func sanitizeConfig(raw any) (Config, error) {
	m := asMap(raw)
	if m == nil {
		return Config{}, errors.New("A konfiguráció gyökerének objektumnak kell lennie")
	}
	cols, err := clampInt(m["cols"], 4, 2, 6, "cols")
	if err != nil {
		return Config{}, err
	}
	rows, err := clampInt(m["rows"], 2, 1, 4, "rows")
	if err != nil {
		return Config{}, err
	}
	serverRaw := asMap(m["server"])
	serverPort, err := clampInt(serverRaw["port"], 5000, 1024, 65535, "server.port")
	if err != nil {
		return Config{}, err
	}
	obsRaw := asMap(m["obs"])
	obsHost := strings.TrimSpace(asString(obsRaw["host"]))
	if obsHost == "" {
		obsHost = "127.0.0.1"
	}
	if strings.ContainsAny(obsHost, " \t\r\n") || strings.Contains(obsHost, "://") {
		return Config{}, errors.New("Hibás OBS host")
	}
	obsPort, err := clampInt(obsRaw["port"], 4455, 1, 65535, "obs.port")
	if err != nil {
		return Config{}, err
	}
	rawPages := asMap(m["pages"])
	if len(rawPages) == 0 {
		return Config{}, errors.New("Legalább egy oldal szükséges")
	}
	if len(rawPages) > 8 {
		return Config{}, errors.New("Legfeljebb 8 oldal lehet")
	}
	// Determinisztikus sorrend a JSON objektum kulcsaibol.
	pageIDs := make([]string, 0, len(rawPages))
	for id := range rawPages {
		pageIDs = append(pageIDs, id)
	}
	sort.Strings(pageIDs)
	// Az alap oldalak sorrendjet megorizzuk, ha jelen vannak.
	preferred := []string{"live", "media", "quick", "tools"}
	ordered := []string{}
	for _, id := range preferred {
		if _, ok := rawPages[id]; ok {
			ordered = append(ordered, id)
		}
	}
	for _, id := range pageIDs {
		found := false
		for _, p := range preferred {
			if id == p {
				found = true
			}
		}
		if !found {
			ordered = append(ordered, id)
		}
	}

	pages := map[string]Page{}
	slotCount := cols * rows
	for _, pidRaw := range ordered {
		pid := truncate(pageIDRe.ReplaceAllString(strings.ToLower(pidRaw), ""), 24)
		if pid == "" {
			return Config{}, errors.New("Hibás oldalazonosító")
		}
		if _, exists := pages[pid]; exists {
			return Config{}, fmt.Errorf("Ismétlődő oldalazonosító: %s", pid)
		}
		pageRaw := asMap(rawPages[pidRaw])
		if pageRaw == nil {
			return Config{}, fmt.Errorf("Hibás oldal: %s", pid)
		}
		title := truncate(strings.TrimSpace(asString(pageRaw["title"])), 24)
		if title == "" {
			title = pid
		}
		buttons := map[string]Button{}
		switch rawButtons := pageRaw["buttons"].(type) {
		case map[string]any:
			for key, rawButton := range rawButtons {
				idx, convErr := strconv.Atoi(key)
				if convErr != nil {
					return Config{}, fmt.Errorf("Hibás gombpozíció: %s", key)
				}
				if idx < 0 || idx >= slotCount {
					return Config{}, fmt.Errorf("A gombpozíció kívül esik a rácson: %d", idx)
				}
				if rawButton == nil {
					continue
				}
				button, err := sanitizeButton(rawButton, idx)
				if err != nil {
					return Config{}, err
				}
				buttons[strconv.Itoa(idx)] = button
			}
		case []any:
			for idx, rawButton := range rawButtons {
				if idx >= slotCount {
					return Config{}, fmt.Errorf("A gombpozíció kívül esik a rácson: %d", idx)
				}
				if rawButton == nil {
					continue
				}
				button, err := sanitizeButton(rawButton, idx)
				if err != nil {
					return Config{}, err
				}
				buttons[strconv.Itoa(idx)] = button
			}
		case nil:
		default:
			return Config{}, fmt.Errorf("Hibás gombok az oldalon: %s", title)
		}
		pages[pid] = Page{Title: title, Buttons: buttons}
	}
	active := asString(m["active_page"])
	if _, ok := pages[active]; !ok {
		active = ordered[0]
		// ordered nyers azonositokat tartalmaz; tisztitottat keresunk.
		active = truncate(pageIDRe.ReplaceAllString(strings.ToLower(active), ""), 24)
		if _, ok := pages[active]; !ok {
			for id := range pages {
				active = id
				break
			}
		}
	}
	return Config{
		Version: 2, Cols: cols, Rows: rows, ActivePage: active,
		Server: ServerConfig{Port: serverPort, AllowLAN: asBool(serverRaw["allow_lan"], true)},
		OBS: OBSConfig{
			Host: truncate(obsHost, 255), Port: obsPort,
			Enabled:   asBool(obsRaw["enabled"], true),
			AutoStart: asBool(obsRaw["auto_start"], true),
			Path:      truncate(strings.TrimSpace(asString(obsRaw["path"])), 500),
		},
		Language: sanitizeLanguage(m["language"]),
		Theme:    sanitizeTheme(m["theme"]),
		Pages:    pages,
	}, nil
}

func defaultConfig() Config {
	var raw any
	if err := json.Unmarshal(defaultConfigJSON, &raw); err != nil {
		panic(err)
	}
	cfg, err := sanitizeConfig(raw)
	if err != nil {
		panic(err)
	}
	return cfg
}

func atomicWriteJSON(path string, data any, private bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp := path + ".tmp"
	perm := os.FileMode(0o644)
	if private {
		perm = 0o600
	}
	if err := os.WriteFile(tmp, encoded, perm); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if private {
		_ = os.Chmod(path, 0o600)
	}
	return nil
}

func readJSONFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	var raw any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	m := asMap(raw)
	if m == nil {
		return nil, fmt.Errorf("%s: a gyökérnek objektumnak kell lennie", filepath.Base(path))
	}
	return m, nil
}

func countButtons(cfg Config) int {
	n := 0
	for _, page := range cfg.Pages {
		n += len(page.Buttons)
	}
	return n
}

// validateFreeLimits az ingyenes korlátokat érvényesíti mentéskor.
// A már meglévő (korábban létrehozott) tartalom megmarad: csak a limit
// fölé növelés és az új Pro funkciók bevezetése tilos.
func validateFreeLimits(old, next Config) error {
	if len(next.Pages) > freeMaxPages && len(next.Pages) > len(old.Pages) {
		return errors.New("Pro funkció: az ingyenes verzió legfeljebb 4 oldalt tartalmaz")
	}
	if countButtons(next) > freeMaxButtons && countButtons(next) > countButtons(old) {
		return errors.New("Pro funkció: az ingyenes verzió legfeljebb 32 gombot tartalmaz")
	}
	if next.Theme.Preset == "custom" {
		oldCustom := old.Theme.Preset == "custom" &&
			old.Theme.Background == next.Theme.Background &&
			old.Theme.Stage == next.Theme.Stage &&
			old.Theme.Tile == next.Theme.Tile &&
			old.Theme.Accent == next.Theme.Accent &&
			old.Theme.Text == next.Theme.Text
		if !oldCustom {
			return errors.New("Pro funkció: az egyedi design színek a Pro verzióban érhetők el")
		}
	}
	oldImages := map[string]bool{}
	oldWebhooks := map[string]bool{}
	for pid, page := range old.Pages {
		for slot, b := range page.Buttons {
			if b.IconImage != "" {
				oldImages[b.IconImage] = true
			}
			if b.Mode == "webhook" {
				oldWebhooks[pid+"/"+slot+"/"+b.URL+"/"+b.Method+"/"+b.SecretRef] = true
			}
		}
	}
	for pid, page := range next.Pages {
		for slot, b := range page.Buttons {
			if b.IconImage != "" && !oldImages[b.IconImage] {
				return errors.New("Pro funkció: a saját ikonképek a Pro verzióban érhetők el")
			}
			if b.Mode == "webhook" && !oldWebhooks[pid+"/"+slot+"/"+b.URL+"/"+b.Method+"/"+b.SecretRef] {
				return errors.New("Pro funkció: a webhook gombok a Pro verzióban érhetők el")
			}
		}
	}
	return nil
}

func (a *App) saveConfig(raw any) (Config, error) {
	clean, err := sanitizeConfig(raw)
	if err != nil {
		return Config{}, err
	}
	if err := validateFreeLimits(a.loadConfig(), clean); err != nil {
		return Config{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := atomicWriteJSON(a.configPath, clean, false); err != nil {
		return Config{}, err
	}
	a.cfg = &clean
	if info, err := os.Stat(a.configPath); err == nil {
		a.cfgMtime = info.ModTime()
	}
	a.cfgErr = ""
	return clean, nil
}

func (a *App) loadConfig() Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	info, err := os.Stat(a.configPath)
	if err != nil {
		cfg := defaultConfig()
		if writeErr := atomicWriteJSON(a.configPath, cfg, false); writeErr == nil {
			if st, err := os.Stat(a.configPath); err == nil {
				a.cfgMtime = st.ModTime()
			}
		}
		a.cfg = &cfg
		a.cfgErr = ""
		return cfg
	}
	if a.cfg != nil && info.ModTime().Equal(a.cfgMtime) {
		return *a.cfg
	}
	raw, err := readJSONFile(a.configPath)
	if err == nil {
		var clean Config
		clean, err = sanitizeConfig(raw)
		if err == nil {
			a.cfg = &clean
			a.cfgMtime = info.ModTime()
			a.cfgErr = ""
			return clean
		}
	}
	a.cfgErr = err.Error()
	a.logger.Printf("Hibás stream_config.json: %v", err)
	if a.cfg != nil {
		return *a.cfg
	}
	return defaultConfig()
}

// ---------------------------------------------------------------------------
// Titkok
// ---------------------------------------------------------------------------

func loadSecretsFrom(dir string) map[string]string {
	result := map[string]string{}
	if raw, err := readJSONFile(filepath.Join(dir, "secrets.json")); err == nil {
		for k, v := range raw {
			if s, ok := v.(string); ok {
				result[k] = s
			}
		}
	}
	if result["obs_password"] == "" {
		if raw, err := readJSONFile(filepath.Join(dir, "obs_secrets.json")); err == nil {
			if s, ok := raw["obs_password"].(string); ok {
				result["obs_password"] = s
			}
		}
	}
	return result
}

func (a *App) loadSecrets() map[string]string {
	return loadSecretsFrom(a.dir)
}

func (a *App) ensureAdminToken() string {
	a.tokenMu.Lock()
	defer a.tokenMu.Unlock()
	if a.cachedToken != "" {
		return a.cachedToken
	}
	secrets := a.loadSecrets()
	if token := strings.TrimSpace(secrets["admin_token"]); token != "" {
		a.cachedToken = token
		return token
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		panic(err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	existing := map[string]any{}
	if _, err := os.Stat(a.secretsPath); err == nil {
		if parsed, err := readJSONFile(a.secretsPath); err == nil {
			existing = parsed
		} else {
			backup := filepath.Join(a.dir, "secrets.invalid-"+time.Now().Format("20060102-150405")+".json")
			_ = os.Rename(a.secretsPath, backup)
			a.logger.Printf("Hibás secrets.json biztonsági másolata: %s", filepath.Base(backup))
		}
	}
	existing["admin_token"] = token
	if _, ok := existing["obs_password"]; !ok {
		existing["obs_password"] = secrets["obs_password"]
	}
	if _, ok := existing["ha_main"]; !ok {
		existing["ha_main"] = secrets["ha_main"]
	}
	if err := atomicWriteJSON(a.secretsPath, existing, true); err != nil {
		// Ha a mappa nem irhato, a token akkor is ugyanaz marad a futas
		// teljes ideje alatt, kulonben a parositas sosem sikerulne.
		a.logger.Printf("A secrets.json nem írható: %v", err)
	}
	a.cachedToken = token
	return token
}

// newPairingCode rovid, kezzel is konnyen beirhato kodot ad a tablethez,
// hogy ne a hosszu tokent kelljen masolni.
func (a *App) newPairingCode() string {
	raw := make([]byte, 3)
	_, _ = rand.Read(raw)
	number := (int(raw[0])<<16 | int(raw[1])<<8 | int(raw[2])) % 1000000
	code := fmt.Sprintf("%06d", number)
	a.pairMu.Lock()
	a.pairCode = code
	a.pairCodeExpiry = time.Now().Add(10 * time.Minute)
	a.pairAttempts = 0
	a.pairMu.Unlock()
	return code
}

func (a *App) checkPairingCode(code string) bool {
	a.pairMu.Lock()
	defer a.pairMu.Unlock()
	if a.pairCode == "" || time.Now().After(a.pairCodeExpiry) {
		return false
	}
	a.pairAttempts++
	if a.pairAttempts > 10 {
		a.pairCode = ""
		return false
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(a.pairCode)) == 1 {
		a.pairCode = ""
		return true
	}
	return false
}

func localIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}

// ---------------------------------------------------------------------------
// OBS WebSocket 5.x
// ---------------------------------------------------------------------------

type obsRequest struct {
	Type string
	Data map[string]any
}

func obsAuthString(password, salt, challenge string) string {
	secretHash := sha256.Sum256([]byte(password + salt))
	secret := base64.StdEncoding.EncodeToString(secretHash[:])
	authHash := sha256.Sum256([]byte(secret + challenge))
	return base64.StdEncoding.EncodeToString(authHash[:])
}

func wsWriteFrame(conn net.Conn, payload []byte, opcode byte) error {
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return err
	}
	header := []byte{0x80 | opcode}
	switch {
	case len(payload) < 126:
		header = append(header, 0x80|byte(len(payload)))
	case len(payload) < 65536:
		header = append(header, 0x80|126, byte(len(payload)>>8), byte(len(payload)))
	default:
		header = append(header, 0x80|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(payload)))
		header = append(header, size[:]...)
	}
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ mask[i%4]
	}
	if _, err := conn.Write(header); err != nil {
		return err
	}
	if _, err := conn.Write(mask); err != nil {
		return err
	}
	_, err := conn.Write(masked)
	return err
}

func wsReadMessage(conn net.Conn, reader *bufio.Reader) (string, error) {
	var fragments []byte
	fragmented := false
	for i := 0; i < 100; i++ {
		first, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		second, err := reader.ReadByte()
		if err != nil {
			return "", err
		}
		fin := first&0x80 != 0
		opcode := first & 0x0F
		masked := second&0x80 != 0
		length := uint64(second & 0x7F)
		if length == 126 {
			var buf [2]byte
			if _, err := io.ReadFull(reader, buf[:]); err != nil {
				return "", err
			}
			length = uint64(binary.BigEndian.Uint16(buf[:]))
		} else if length == 127 {
			var buf [8]byte
			if _, err := io.ReadFull(reader, buf[:]); err != nil {
				return "", err
			}
			length = binary.BigEndian.Uint64(buf[:])
		}
		if length > 10*1024*1024 {
			return "", errors.New("Túl nagy OBS üzenet")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(reader, mask[:]); err != nil {
				return "", err
			}
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(reader, payload); err != nil {
			return "", err
		}
		if masked {
			for j := range payload {
				payload[j] ^= mask[j%4]
			}
		}
		switch opcode {
		case 0x9:
			if err := wsWriteFrame(conn, payload, 0xA); err != nil {
				return "", err
			}
		case 0xA:
			continue
		case 0x8:
			return "", errors.New("Az OBS lezárta a kapcsolatot")
		case 0x1, 0x2:
			if fragmented {
				return "", errors.New("Hibás OBS WebSocket töredék")
			}
			if fin {
				return string(payload), nil
			}
			fragments = append([]byte{}, payload...)
			fragmented = true
		case 0x0:
			if !fragmented {
				return "", errors.New("Váratlan OBS WebSocket folytatókeret")
			}
			fragments = append(fragments, payload...)
			if fin {
				return string(fragments), nil
			}
		default:
			return "", fmt.Errorf("Ismeretlen OBS WebSocket opcode: %d", opcode)
		}
	}
	return "", errors.New("Túl sok OBS WebSocket keret")
}

func wsReadJSON(conn net.Conn, reader *bufio.Reader) (map[string]any, error) {
	text, err := wsReadMessage(conn, reader)
	if err != nil {
		return nil, err
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(text), &data); err != nil {
		return nil, err
	}
	return data, nil
}

func randomID() string {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

func obsRequests(host string, port int, requests []obsRequest, allowPartial bool, secrets map[string]string) ([]map[string]any, error) {
	if len(requests) == 0 {
		return nil, nil
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) && errors.Is(opErr.Err, syscall.ECONNREFUSED) {
			return nil, errors.New("Az OBS nem fut, vagy a WebSocket szerver ki van kapcsolva")
		}
		if os.IsTimeout(err) {
			return nil, errors.New("Az OBS nem válaszolt időben")
		}
		return nil, fmt.Errorf("Az OBS nem érhető el: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	keyRaw := make([]byte, 16)
	_, _ = rand.Read(keyRaw)
	key := base64.StdEncoding.EncodeToString(keyRaw)
	handshake := fmt.Sprintf(
		"GET / HTTP/1.1\r\nHost: %s:%d\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		host, port, key,
	)
	if _, err := io.WriteString(conn, handshake); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		return nil, errors.New("Az OBS WebSocket kézfogás sikertelen")
	}
	if !strings.Contains(statusLine, " 101 ") {
		return nil, fmt.Errorf("OBS WebSocket HTTP hiba: %s", strings.TrimSpace(statusLine))
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	hello, err := wsReadJSON(conn, reader)
	if err != nil {
		return nil, err
	}
	if int(asFloat(hello["op"])) != 0 {
		return nil, fmt.Errorf("Váratlan OBS Hello (op=%v)", hello["op"])
	}
	identifyData := map[string]any{"rpcVersion": 1, "eventSubscriptions": 0}
	if auth := asMap(asMap(hello["d"])["authentication"]); auth != nil {
		password := secrets["obs_password"]
		if password == "" {
			return nil, errors.New("OBS jelszó szükséges a secrets.json fájlban")
		}
		identifyData["authentication"] = obsAuthString(password, asString(auth["salt"]), asString(auth["challenge"]))
	}
	if err := wsWriteJSON(conn, map[string]any{"op": 1, "d": identifyData}); err != nil {
		return nil, err
	}
	identified, err := wsReadJSON(conn, reader)
	if err != nil {
		return nil, err
	}
	if int(asFloat(identified["op"])) != 2 {
		return nil, errors.New("Az OBS azonosítás sikertelen (rossz jelszó?)")
	}

	ids := make([]string, len(requests))
	for i := range ids {
		ids[i] = randomID()
	}
	expectedOp := 7
	var message map[string]any
	if len(requests) == 1 {
		data := requests[0].Data
		if data == nil {
			data = map[string]any{}
		}
		message = map[string]any{"op": 6, "d": map[string]any{
			"requestType": requests[0].Type, "requestId": ids[0], "requestData": data,
		}}
	} else {
		expectedOp = 9
		items := []map[string]any{}
		for i, req := range requests {
			data := req.Data
			if data == nil {
				data = map[string]any{}
			}
			items = append(items, map[string]any{
				"requestType": req.Type, "requestId": ids[i], "requestData": data,
			})
		}
		message = map[string]any{"op": 8, "d": map[string]any{
			"requestId": randomID(), "haltOnFailure": false, "executionType": 0, "requests": items,
		}}
	}
	if err := wsWriteJSON(conn, message); err != nil {
		return nil, err
	}

	for i := 0; i < 50; i++ {
		reply, err := wsReadJSON(conn, reader)
		if err != nil {
			return nil, err
		}
		op := int(asFloat(reply["op"]))
		if op == 5 {
			continue
		}
		if op != expectedOp {
			continue
		}
		data := asMap(reply["d"])
		var results []map[string]any
		if expectedOp == 7 {
			if asString(data["requestId"]) != ids[0] {
				continue
			}
			results = []map[string]any{data}
		} else {
			if rawResults, ok := data["results"].([]any); ok {
				for _, item := range rawResults {
					if m := asMap(item); m != nil {
						results = append(results, m)
					}
				}
			}
		}
		byID := map[string]map[string]any{}
		for _, item := range results {
			byID[asString(item["requestId"])] = item
		}
		output := make([]map[string]any, 0, len(requests))
		for i, req := range requests {
			item, ok := byID[ids[i]]
			if !ok {
				if allowPartial {
					output = append(output, map[string]any{"_error": "Nincs OBS válasz"})
					continue
				}
				return nil, fmt.Errorf("Nincs OBS válasz: %s", req.Type)
			}
			status := asMap(item["requestStatus"])
			if !asBool(status["result"], false) {
				comment := asString(status["comment"])
				if comment == "" {
					comment = "ismeretlen hiba"
				}
				if allowPartial {
					output = append(output, map[string]any{"_error": req.Type + ": " + comment})
					continue
				}
				return nil, fmt.Errorf("OBS hiba (%s): %s", req.Type, comment)
			}
			responseData := asMap(item["responseData"])
			if responseData == nil {
				responseData = map[string]any{}
			}
			output = append(output, responseData)
		}
		return output, nil
	}
	return nil, errors.New("Az OBS nem válaszolt időben")
}

func wsWriteJSON(conn net.Conn, data any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return wsWriteFrame(conn, encoded, 0x1)
}

func asFloat(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return -1
}

// ---------------------------------------------------------------------------
// Gombmuveletek
// ---------------------------------------------------------------------------

func (a *App) executeOBS(button Button, cfg Config) (map[string]any, error) {
	if !cfg.OBS.Enabled {
		return nil, errors.New("Az OBS vezérlés ki van kapcsolva a beállításokban")
	}
	var req obsRequest
	switch button.ObsAction {
	case "stream_toggle":
		req = obsRequest{Type: "ToggleStream"}
	case "record_toggle":
		req = obsRequest{Type: "ToggleRecord"}
	case "replay_save":
		req = obsRequest{Type: "SaveReplayBuffer"}
	case "scene":
		req = obsRequest{Type: "SetCurrentProgramScene", Data: map[string]any{"sceneName": button.Scene}}
	case "mute_toggle":
		input := button.InputName
		if input == "" {
			input = "Mic/Aux"
		}
		req = obsRequest{Type: "ToggleInputMute", Data: map[string]any{"inputName": input}}
	default:
		return nil, fmt.Errorf("Ismeretlen OBS művelet: %s", button.ObsAction)
	}
	results, err := a.obsRequestsFunc(cfg.OBS.Host, cfg.OBS.Port, []obsRequest{req}, false)
	if err != nil {
		return nil, err
	}
	if len(results) == 0 {
		return map[string]any{}, nil
	}
	return results[0], nil
}

func (a *App) executeButton(button Button, cfg Config) (map[string]any, error) {
	switch button.Mode {
	case "obs":
		result, err := a.executeOBS(button, cfg)
		if err != nil {
			return nil, err
		}
		return map[string]any{"obs": result}, nil
	case "keys":
		if len(button.Keys) == 0 {
			return nil, errors.New("Üres billentyűkombináció")
		}
		if err := a.sendKeysFunc(button.Keys); err != nil {
			return nil, err
		}
		return map[string]any{"keys": button.Keys}, nil
	case "shell":
		if err := a.shellFunc(button.CmdKey); err != nil {
			return nil, err
		}
		return map[string]any{"shell": button.CmdKey}, nil
	case "url":
		u, err := cleanURL(button.URL, "webcím")
		if err != nil {
			return nil, err
		}
		if err := a.openURLFunc(u); err != nil {
			return nil, err
		}
		return map[string]any{"url_opened": true}, nil
	case "webhook":
		u, err := cleanURL(button.URL, "webhook cím")
		if err != nil {
			return nil, err
		}
		method := strings.ToUpper(button.Method)
		if method == "" {
			method = "POST"
		}
		var body io.Reader
		if method == "POST" {
			payload, _ := json.Marshal(map[string]any{"source": "stream-deck", "label": button.Label})
			body = bytes.NewReader(payload)
		}
		req, err := http.NewRequest(method, u, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "StreamDeckOBS/"+version)
		req.Header.Set("Accept", "application/json")
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
		}
		if button.SecretRef != "" {
			if secret := a.loadSecrets()[button.SecretRef]; secret != "" {
				req.Header.Set("Authorization", "Bearer "+secret)
			}
		}
		client := &http.Client{Timeout: 4 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("A webhook nem érhető el: %w", err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("A webhook hibával válaszolt: HTTP %d", resp.StatusCode)
		}
		return map[string]any{"webhook_status": resp.StatusCode}, nil
	default:
		return nil, fmt.Errorf("Ismeretlen gombmód: %s", button.Mode)
	}
}

// ---------------------------------------------------------------------------
// HTTP
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func isLocalRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *App) isAuthenticated(r *http.Request) bool {
	if isLocalRequest(r) {
		return true
	}
	provided := r.Header.Get("X-Deck-Token")
	if provided == "" {
		if cookie, err := r.Cookie("deck_token"); err == nil {
			provided = cookie.Value
		}
	}
	if provided == "" {
		provided = r.URL.Query().Get("token")
	}
	expected := a.ensureAdminToken()
	return provided != "" && subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) == 1
}

func (a *App) requireAuth(w http.ResponseWriter, r *http.Request) bool {
	if a.isAuthenticated(r) {
		return true
	}
	writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Párosítás szükséges"})
	return false
}

func requireClientHeader(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Deck-Client") == "stream-deck" {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "Hibás kliensfejléc"})
	return false
}

func (a *App) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "app": "stream-deck-obs", "version": version})
	})
	mux.HandleFunc("GET /{$}", a.handleIndex)
	mux.HandleFunc("POST /pair", a.handlePair)
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAuth(w, r) {
			return
		}
		cfg := a.loadConfig()
		a.mu.RLock()
		cfgErr := a.cfgErr
		a.mu.RUnlock()
		writeJSON(w, 200, map[string]any{"ok": true, "config": cfg, "config_error": cfgErr})
	})
	mux.HandleFunc("PUT /api/config", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAuth(w, r) || !requireClientHeader(w, r) {
			return
		}
		var raw any
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024))
		if err := decoder.Decode(&raw); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "Hibás JSON"})
			return
		}
		cfg, err := a.saveConfig(raw)
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "config": cfg})
	})
	mux.HandleFunc("POST /api/config/reset", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAuth(w, r) || !requireClientHeader(w, r) {
			return
		}
		var raw any
		_ = json.Unmarshal(defaultConfigJSON, &raw)
		cfg, err := a.saveConfig(raw)
		if err != nil {
			writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "config": cfg})
	})
	mux.HandleFunc("GET /api/pairing", a.handlePairing)
	mux.HandleFunc("GET /api/obs/status", a.handleOBSStatus)
	mux.HandleFunc("GET /api/obs/scenes", a.handleOBSScenes)
	mux.HandleFunc("POST /press/{page}/{slot}", a.handlePress)
	mux.HandleFunc("POST /api/press-form", a.handlePressForm)
	mux.HandleFunc("POST /api/shutdown", a.handleShutdown)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		recorder := &statusRecorder{ResponseWriter: w, status: 200}
		mux.ServeHTTP(recorder, r)
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		a.logger.Printf("Kérés: %s %s -> %d (%s)", r.Method, r.URL.Path, recorder.status, host)
	})
}

// buttonIcons: beepitett SVG ikonok a gombokhoz (24x24, vonalas).
var buttonIcons = map[string]string{
	"live":        "<circle cx=\"12\" cy=\"12\" r=\"2.4\" fill=\"currentColor\" stroke=\"none\"/><path d=\"M7.6 7.6a6.2 6.2 0 0 0 0 8.8M16.4 7.6a6.2 6.2 0 0 1 0 8.8M5 5a10 10 0 0 0 0 14M19 5a10 10 0 0 1 0 14\"/>",
	"record":      "<circle cx=\"12\" cy=\"12\" r=\"8\"/><circle cx=\"12\" cy=\"12\" r=\"3.2\" fill=\"currentColor\" stroke=\"none\"/>",
	"replay":      "<path d=\"M3.5 12a8.5 8.5 0 1 0 2.6-6.1\"/><path d=\"M3.5 3.8v4.7h4.7\"/>",
	"scene":       "<rect x=\"3\" y=\"4\" width=\"18\" height=\"16\" rx=\"2\"/><path d=\"M3 9h18M9 9v11\"/>",
	"chat":        "<path d=\"M21 12a8 8 0 0 1-8 8H4l2.3-2.9A8 8 0 1 1 21 12z\"/><path d=\"M8.5 11h7M8.5 14h4\"/>",
	"mic":         "<rect x=\"9\" y=\"2.5\" width=\"6\" height=\"11\" rx=\"3\"/><path d=\"M5.5 11a6.5 6.5 0 0 0 13 0M12 17.5V21M8.5 21h7\"/>",
	"mic-off":     "<path d=\"M4 4l16 16\"/><path d=\"M9 5.5A3 3 0 0 1 15 5v6M15 11a3 3 0 0 1-4.7 2.4M5.5 11a6.5 6.5 0 0 0 10.6 5.1M12 17.5V21M8.5 21h7\"/>",
	"volume":      "<path d=\"M4 9.5v5h3.5L12 19V5L7.5 9.5H4z\"/><path d=\"M15.5 9a4.2 4.2 0 0 1 0 6M18 6.5a8 8 0 0 1 0 11\"/>",
	"volume-down": "<path d=\"M4 9.5v5h3.5L12 19V5L7.5 9.5H4z\"/><path d=\"M15.5 9.5a3.6 3.6 0 0 1 0 5\"/>",
	"mute":        "<path d=\"M4 9.5v5h3.5L12 19V5L7.5 9.5H4z\"/><path d=\"M15.5 9.5l5 5M20.5 9.5l-5 5\"/>",
	"gamepad":     "<rect x=\"2.5\" y=\"7\" width=\"19\" height=\"10.5\" rx=\"5\"/><path d=\"M7.5 10.5v4M5.5 12.5h4\"/><circle cx=\"16\" cy=\"11\" r=\"1\" fill=\"currentColor\" stroke=\"none\"/><circle cx=\"18.5\" cy=\"13.5\" r=\"1\" fill=\"currentColor\" stroke=\"none\"/>",
	"keyboard":    "<rect x=\"2.5\" y=\"6\" width=\"19\" height=\"12\" rx=\"2\"/><path d=\"M6 10h.01M10 10h.01M14 10h.01M18 10h.01M6 14h.01M18 14h.01M9 14h6\"/>",
	"monitor":     "<rect x=\"3\" y=\"4\" width=\"18\" height=\"12\" rx=\"2\"/><path d=\"M9 20h6M12 16v4\"/>",
	"folder":      "<path d=\"M3 7a2 2 0 0 1 2-2h4l2 2.5h8a2 2 0 0 1 2 2V17a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z\"/>",
	"calculator":  "<rect x=\"6\" y=\"3\" width=\"12\" height=\"18\" rx=\"2\"/><path d=\"M9 7h6M9 12h.01M12 12h.01M15 12h.01M9 16h.01M12 16h.01M15 16h.01\"/>",
	"note":        "<path d=\"M6 2.5h8L19 7.5V21a.5.5 0 0 1-.5.5h-12A.5.5 0 0 1 6 21z\"/><path d=\"M14 2.5v5h5M9 13h6M9 17h6\"/>",
	"globe":       "<circle cx=\"12\" cy=\"12\" r=\"9\"/><path d=\"M3 12h18M12 3a14 14 0 0 1 0 18M12 3a14 14 0 0 0 0 18\"/>",
	"zap":         "<path d=\"M13 2.5L4.5 13.5H11L9.8 21.5 18.5 10H12z\"/>",
	"play":        "<path d=\"M7 4.5l13 7.5-13 7.5z\"/>",
	"pause":       "<path d=\"M7 4.5v15M17 4.5v15\"/>",
	"skip":        "<path d=\"M5 5l9 7-9 7zM17 5v14\"/>",
	"camera":      "<path d=\"M4 8h3l2-2.5h6L17 8h3a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1z\"/><circle cx=\"12\" cy=\"14\" r=\"3.5\"/>",
	"video":       "<rect x=\"2.5\" y=\"6\" width=\"13\" height=\"12\" rx=\"2\"/><path d=\"M15.5 10.5l6-3.5v10l-6-3.5\"/>",
	"music":       "<path d=\"M9 18.5V6l11-2v11.5\"/><circle cx=\"6.5\" cy=\"18.5\" r=\"2.5\"/><circle cx=\"17.5\" cy=\"15.5\" r=\"2.5\"/>",
	"headphones":  "<path d=\"M4 15v-3a8 8 0 0 1 16 0v3\"/><rect x=\"3\" y=\"14\" width=\"4\" height=\"7\" rx=\"1.5\"/><rect x=\"17\" y=\"14\" width=\"4\" height=\"7\" rx=\"1.5\"/>",
	"settings":    "<circle cx=\"12\" cy=\"12\" r=\"3.2\"/><path d=\"M12 2.8v3M12 18.2v3M2.8 12h3M18.2 12h3M5.5 5.5l2.1 2.1M16.4 16.4l2.1 2.1M18.5 5.5l-2.1 2.1M7.6 16.4l-2.1 2.1\"/>",
	"star":        "<path d=\"M12 3l2.7 5.6 6.1.8-4.5 4.2 1.1 6L12 16.8 6.6 19.6l1.1-6L3.2 9.4l6.1-.8z\"/>",
	"heart":       "<path d=\"M12 20.5S3.5 15.5 3.5 9.3A4.6 4.6 0 0 1 12 6a4.6 4.6 0 0 1 8.5 3.3c0 6.2-8.5 11.2-8.5 11.2z\"/>",
	"clock":       "<circle cx=\"12\" cy=\"12\" r=\"9\"/><path d=\"M12 7v5l3.5 2\"/>",
	"image":       "<rect x=\"3\" y=\"4\" width=\"18\" height=\"16\" rx=\"2\"/><circle cx=\"8.5\" cy=\"9\" r=\"1.6\"/><path d=\"M21 16l-5-5-9 9\"/>",
	"plus":        "<path d=\"M12 5v14M5 12h14\"/>",
	"lock":        "<rect x=\"5\" y=\"11\" width=\"14\" height=\"9.5\" rx=\"2\"/><path d=\"M8 11V8a4 4 0 0 1 8 0v3\"/>",
	"bell":        "<path d=\"M6 16v-5a6 6 0 0 1 12 0v5l1.5 3h-15z\"/><path d=\"M10 21a2.2 2.2 0 0 0 4 0\"/>",
	"thumbs-up":   "<path d=\"M7 11v9H4v-9zM7 11l4.2-7.2c1.8 0 2.8 1.2 2.6 3L13.4 10H20a1 1 0 0 1 1 1.2l-1.2 7A2 2 0 0 1 17.8 20H7\"/>",
	"wifi":        "<path d=\"M2.5 9a15 15 0 0 1 19 0M5.5 12.5a10 10 0 0 1 13 0M8.6 16a5.5 5.5 0 0 1 6.8 0\"/><circle cx=\"12\" cy=\"19.4\" r=\"1.2\" fill=\"currentColor\" stroke=\"none\"/>",
	"scissors":    "<circle cx=\"6\" cy=\"6\" r=\"2.8\"/><circle cx=\"6\" cy=\"18\" r=\"2.8\"/><path d=\"M8.2 7.8L20 19M8.2 16.2L20 5\"/>",
	"terminal":    "<rect x=\"3\" y=\"4\" width=\"18\" height=\"16\" rx=\"2\"/><path d=\"M7 9l3.5 3L7 15M13 15.5h4.5\"/>",
}

func iconSVG(name string) string {
	inner, ok := buttonIcons[name]
	if !ok {
		inner = buttonIcons["zap"]
	}
	return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + inner + `</svg>`
}

func defaultIcon(item Button) string {
	if item.Icon != "" && item.Icon != "auto" {
		return item.Icon
	}
	switch item.Mode {
	case "obs":
		switch item.ObsAction {
		case "stream_toggle":
			return "live"
		case "record_toggle":
			return "record"
		case "replay_save":
			return "replay"
		case "scene":
			return "scene"
		case "mute_toggle":
			return "mic-off"
		}
	case "keys":
		joined := strings.Join(item.Keys, "+")
		switch {
		case strings.Contains(joined, "volumeup"):
			return "volume"
		case strings.Contains(joined, "volumedown"):
			return "volume-down"
		case strings.Contains(joined, "volumemute"):
			return "mute"
		case strings.Contains(joined, "playpause"):
			return "play"
		case strings.Contains(joined, "nexttrack"):
			return "skip"
		case strings.Contains(joined, "win+l"):
			return "lock"
		default:
			return "keyboard"
		}
	case "shell":
		switch item.CmdKey {
		case "notepad":
			return "note"
		case "calc":
			return "calculator"
		case "explorer":
			return "folder"
		case "taskmgr":
			return "monitor"
		case "control":
			return "settings"
		case "snipping":
			return "scissors"
		}
		return "terminal"
	case "url":
		return "globe"
	case "webhook":
		return "zap"
	}
	return "star"
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// renderSSRTiles szerveroldalon is kirajzolja a gombokat, hogy tableten
// akkor is megjelenjenek es mukodjenek, ha a bongeszo JavaScriptje elakad.
func renderSSRTiles(cfg Config) string {
	page, ok := cfg.Pages[cfg.ActivePage]
	if !ok {
		return ""
	}
	var b strings.Builder
	for slot := 0; slot < cfg.Cols*cfg.Rows; slot++ {
		item, exists := page.Buttons[strconv.Itoa(slot)]
		width := fmt.Sprintf("calc(%g%% - 12px)", 100.0/float64(cfg.Cols))
		height := fmt.Sprintf("calc(%g%% - 12px)", 100.0/float64(cfg.Rows))
		if !exists {
			fmt.Fprintf(&b, `<div class="tile empty" style="width:%s;height:%s;border-top:6px solid #334155"><span class="label">Üres</span><span class="keys">Szerkesztésben tölthető</span></div>`, width, height)
			continue
		}
		color := item.Color
		if !colorRe.MatchString(color) {
			color = "#3e63dd"
		}
		subtitle := item.Mode
		switch item.Mode {
		case "obs":
			subtitle = "OBS"
		case "keys":
			subtitle = strings.Join(item.Keys, " + ")
		case "shell":
			subtitle = "Program indítása"
		case "url":
			subtitle = "Weboldal a PC-n"
		case "webhook":
			subtitle = "Webhook"
		}
		fmt.Fprintf(&b, `<form class="tile-form" method="post" action="/api/press-form" style="width:%s;height:%s">`, width, height)
		fmt.Fprintf(&b, `<input type="hidden" name="page" value="%s"><input type="hidden" name="slot" value="%d">`,
			html.EscapeString(cfg.ActivePage), slot)
		iconHTML := iconSVG(defaultIcon(item))
		if item.IconImage != "" {
			iconHTML = fmt.Sprintf(`<img class="icon-img" src="%s" alt="">`, html.EscapeString(item.IconImage))
		}
		iconColor := color
		if item.IconColor != "" {
			iconColor = item.IconColor
		}
		fmt.Fprintf(&b, `<button type="submit" class="tile" style="border-top:6px solid %s"><span class="icon" style="color:%s">%s</span><span class="label">%s</span><span class="keys">%s</span></button></form>`,
			color, iconColor, iconHTML, html.EscapeString(item.Label), html.EscapeString(subtitle))
	}
	return b.String()
}

func (a *App) handlePressForm(w http.ResponseWriter, r *http.Request) {
	if !a.isAuthenticated(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	cfg := a.loadConfig()
	page, ok := cfg.Pages[r.Form.Get("page")]
	if ok {
		if button, exists := page.Buttons[r.Form.Get("slot")]; exists && !button.Confirm {
			if _, err := a.executeButton(button, cfg); err != nil {
				a.logger.Printf("Gombhiba (form) %s/%s: %v", r.Form.Get("page"), r.Form.Get("slot"), err)
			} else {
				a.logger.Printf("Gomb (form): %s/%s (%s)", r.Form.Get("page"), r.Form.Get("slot"), button.Label)
			}
		}
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if !a.isAuthenticated(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(pairingHTML)
		return
	}
	cfg := a.loadConfig()
	if r.URL.Query().Get("token") != "" && !isLocalRequest(r) {
		http.SetCookie(w, &http.Cookie{
			Name: "deck_token", Value: a.ensureAdminToken(), Path: "/",
			MaxAge: 180 * 24 * 3600, HttpOnly: true, SameSite: http.SameSiteLaxMode,
		})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// A konfiguraciot beagyazzuk, hogy a gombok tableten akkor is
	// megjelenjenek, ha az API keres valami miatt kesik vagy hibazik.
	encoded, err := json.Marshal(cfg)
	page := bytes.Replace(indexHTML, []byte("<!--__SSR_TILES__-->"), []byte(renderSSRTiles(cfg)), 1)
	if err == nil {
		safe := bytes.ReplaceAll(encoded, []byte("</"), []byte("<\\/"))
		page = bytes.Replace(page, []byte("/*__INITIAL_CONFIG__*/null"), safe, 1)
	}
	_, _ = w.Write(page)
}

func (a *App) handlePair(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		w.WriteHeader(400)
		return
	}
	token := strings.Trim(strings.TrimSpace(r.Form.Get("token")), "\"' ")
	token = strings.ReplaceAll(token, " ", "")
	if token == "" || !(a.checkPairingCode(token) || subtle.ConstantTimeCompare([]byte(token), []byte(a.ensureAdminToken())) == 1) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write(pairingHTML)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: "deck_token", Value: a.ensureAdminToken(), Path: "/", MaxAge: 180 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *App) handlePairing(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		writeJSON(w, 403, map[string]any{"ok": false, "error": "Csak a PC-s ablakban érhető el"})
		return
	}
	cfg := a.loadConfig()
	if !cfg.Server.AllowLAN {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "A helyi hálózati elérés ki van kapcsolva"})
		return
	}
	port := a.port
	if port == 0 {
		port = cfg.Server.Port
	}
	writeJSON(w, 200, map[string]any{
		"ok":   true,
		"url":  fmt.Sprintf("http://%s:%d/?token=%s", localIP(), port, a.ensureAdminToken()),
		"code": a.newPairingCode(),
	})
}

func (a *App) handleOBSStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuth(w, r) {
		return
	}
	cfg := a.loadConfig()
	if !cfg.OBS.Enabled {
		writeJSON(w, 200, map[string]any{"connected": false, "disabled": true})
		return
	}
	muteInputs := []string{}
	seen := map[string]bool{}
	for _, page := range cfg.Pages {
		for _, button := range page.Buttons {
			if button.Mode == "obs" && button.ObsAction == "mute_toggle" {
				name := button.InputName
				if name == "" {
					name = "Mic/Aux"
				}
				if !seen[name] {
					seen[name] = true
					muteInputs = append(muteInputs, name)
				}
			}
		}
	}
	requests := []obsRequest{
		{Type: "GetStreamStatus"}, {Type: "GetRecordStatus"}, {Type: "GetCurrentProgramScene"},
	}
	for _, name := range muteInputs {
		requests = append(requests, obsRequest{Type: "GetInputMute", Data: map[string]any{"inputName": name}})
	}
	results, err := a.obsRequestsFunc(cfg.OBS.Host, cfg.OBS.Port, requests, true)
	if err != nil {
		writeJSON(w, 200, map[string]any{"connected": false, "error": err.Error()})
		return
	}
	for len(results) < 3 {
		results = append(results, map[string]any{})
	}
	muted := map[string]bool{}
	for i, name := range muteInputs {
		if i+3 < len(results) {
			if _, hasErr := results[i+3]["_error"]; !hasErr {
				muted[name] = asBool(results[i+3]["inputMuted"], false)
			}
		}
	}
	scene := asString(results[2]["currentProgramSceneName"])
	if scene == "" {
		scene = asString(results[2]["sceneName"])
	}
	writeJSON(w, 200, map[string]any{
		"connected":     true,
		"streaming":     asBool(results[0]["outputActive"], false),
		"recording":     asBool(results[1]["outputActive"], false),
		"current_scene": scene,
		"muted":         muted,
	})
}

func (a *App) handleOBSScenes(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuth(w, r) {
		return
	}
	cfg := a.loadConfig()
	if !cfg.OBS.Enabled {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "Az OBS vezérlés ki van kapcsolva"})
		return
	}
	results, err := a.obsRequestsFunc(cfg.OBS.Host, cfg.OBS.Port, []obsRequest{
		{Type: "GetSceneList"}, {Type: "GetInputList"},
	}, false)
	if err != nil {
		writeJSON(w, 502, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "scenes": results[0], "inputs": results[1]})
}

func (a *App) handlePress(w http.ResponseWriter, r *http.Request) {
	if !a.requireAuth(w, r) || !requireClientHeader(w, r) {
		return
	}
	pageID := r.PathValue("page")
	slot := r.PathValue("slot")
	cfg := a.loadConfig()
	page, ok := cfg.Pages[pageID]
	if !ok {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "Ismeretlen oldal"})
		return
	}
	button, ok := page.Buttons[slot]
	if !ok {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "Üres gombhely"})
		return
	}
	debounceKey := r.RemoteAddr + ":" + pageID + ":" + slot
	now := time.Now()
	a.lastPressMu.Lock()
	if now.Sub(a.lastPress[debounceKey]) < 150*time.Millisecond {
		a.lastPressMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "debounced": true})
		return
	}
	a.lastPress[debounceKey] = now
	a.lastPressMu.Unlock()

	result, err := a.executeButton(button, cfg)
	if err != nil {
		a.logger.Printf("Gombhiba %s/%s: %v", pageID, slot, err)
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	a.logger.Printf("Gomb: %s/%s (%s)", pageID, slot, button.Label)
	writeJSON(w, 200, map[string]any{"ok": true, "result": result})
}

func (a *App) handleShutdown(w http.ResponseWriter, r *http.Request) {
	if !isLocalRequest(r) {
		writeJSON(w, 403, map[string]any{"ok": false, "error": "Csak helyben állítható le"})
		return
	}
	if !requireClientHeader(w, r) {
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
	go func() {
		time.Sleep(250 * time.Millisecond)
		if a.shutdownFunc != nil {
			a.shutdownFunc()
		} else {
			os.Exit(0)
		}
	}()
}

// ---------------------------------------------------------------------------
// Inditas
// ---------------------------------------------------------------------------

func healthCheck(port int) bool {
	client := &http.Client{Timeout: 700 * time.Millisecond}
	resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/health", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var data map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return false
	}
	return data["app"] == "stream-deck-obs"
}

func (a *App) startServer(host string, port int) (net.Listener, error) {
	listener, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	a.port = port
	a.server = &http.Server{
		Handler:           a.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() {
		if err := a.server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.logger.Printf("Szerverhiba: %v", err)
		}
	}()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if healthCheck(port) {
			_ = atomicWriteJSON(a.runtimePath, map[string]any{
				"pid": os.Getpid(), "port": port, "started_at": time.Now().Unix(),
			}, false)
			a.logger.Printf("Stream Deck elindult: http://%s:%d", host, port)
			return listener, nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	return listener, errors.New("A helyi szerver nem indult el. Részletek a logs/stream_deck.log fájlban.")
}

func (a *App) stopServer() {
	if a.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = a.server.Shutdown(ctx)
	}
	_ = os.Remove(a.runtimePath)
}

func stopRunningInstance(dir string) bool {
	port := 5000
	if raw, err := readJSONFile(filepath.Join(dir, ".stream_deck_runtime.json")); err == nil {
		if p, err := clampInt(raw["port"], 5000, 1024, 65535, "port"); err == nil {
			port = p
		}
	}
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/shutdown", port), strings.NewReader("{}"))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Deck-Client", "stream-deck")
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == 200
}

func executableDir() string {
	exe, err := os.Executable()
	if err != nil {
		wd, _ := os.Getwd()
		return wd
	}
	dir := filepath.Dir(exe)
	// Fejleszteskor (go run) a temp mappa helyett a munkakonyvtar.
	if strings.Contains(dir, "go-build") {
		if wd, err := os.Getwd(); err == nil {
			return wd
		}
	}
	return dir
}

func dirWritable(dir string) bool {
	probe := filepath.Join(dir, ".stream-deck-write-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}

func chooseDataDir(exeDir string) string {
	if dirWritable(exeDir) {
		return exeDir
	}
	fallback := userDataDir()
	if err := os.MkdirAll(fallback, 0o755); err == nil && dirWritable(fallback) {
		return fallback
	}
	return exeDir
}

// maybeStartOBS elinditja az OBS-t, ha meg nem fut (a WebSocket portja
// nem elerheto). Igy a Stream Deck inditasa egyben az OBS-t is megnyitja.
func (a *App) maybeStartOBS(cfg Config) {
	if !cfg.OBS.Enabled || !cfg.OBS.AutoStart {
		return
	}
	address := net.JoinHostPort(cfg.OBS.Host, strconv.Itoa(cfg.OBS.Port))
	conn, err := net.DialTimeout("tcp", address, 500*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		a.logger.Print("OBS már fut, nem indítom újra.")
		return
	}
	if err := startOBSPlatform(cfg.OBS.Path); err != nil {
		a.logger.Printf("OBS automatikus indítása sikertelen: %v", err)
		return
	}
	a.logger.Print("OBS automatikusan elindítva.")
}

func main() {
	var (
		portFlag    = flag.Int("port", 0, "Szerverport (alap: konfiguráció)")
		hostFlag    = flag.String("host", "", "Kötési cím (alap: konfiguráció)")
		serverOnly  = flag.Bool("server-only", false, "Csak szerver, ablak nélkül")
		noWindow    = flag.Bool("no-window", false, "Csak szerver, ablak nélkül")
		browserFlag = flag.Bool("browser", false, "Böngészőben nyissa meg a PC-s felületet")
		stopFlag    = flag.Bool("stop", false, "A futó példány leállítása")
		consoleFlag = flag.Bool("console", false, "Napló a konzolra is")
		versionFlag = flag.Bool("version", false, "Verzió")
		noOBSFlag   = flag.Bool("no-obs", false, "Ne indítsa el automatikusan az OBS-t")
	)
	flag.Parse()

	dir := chooseDataDir(executableDir())
	app := newApp(dir)
	app.setupLogger(*consoleFlag)

	if *versionFlag {
		fmt.Println("Stream Deck OBS", version)
		return
	}
	if *stopFlag {
		if stopRunningInstance(dir) {
			return
		}
		os.Exit(1)
	}

	cfg := app.loadConfig()
	_ = app.ensureAdminToken()
	port := cfg.Server.Port
	if *portFlag != 0 {
		port = *portFlag
	}
	host := *hostFlag
	if host == "" {
		if cfg.Server.AllowLAN {
			host = "0.0.0.0"
		} else {
			host = "127.0.0.1"
		}
	}
	localURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	if healthCheck(port) {
		app.logger.Printf("A Stream Deck már fut a(z) %d porton.", port)
		if !*serverOnly && !*noWindow {
			if !*noOBSFlag {
				go app.maybeStartOBS(cfg)
			}
			_ = openAppWindow(localURL)
		}
		return
	}

	if _, err := app.startServer(host, port); err != nil {
		message := err.Error()
		if strings.Contains(message, "address already in use") || strings.Contains(message, "bind") {
			message = fmt.Sprintf("A(z) %d-es port foglalt. Válassz másik portot a stream_config.json fájlban.", port)
		}
		app.logger.Print(message)
		showErrorPlatform(message)
		os.Exit(1)
	}
	defer app.stopServer()
	if !*serverOnly && !*noWindow && !*noOBSFlag {
		go app.maybeStartOBS(cfg)
	}
	app.shutdownFunc = func() {
		app.stopServer()
		os.Exit(0)
	}

	if *serverOnly || *noWindow {
		waitForSignal()
		return
	}
	if *browserFlag {
		if err := openURLPlatform(localURL); err != nil {
			app.logger.Printf("Böngésző megnyitása sikertelen: %v", err)
		}
		waitForSignal()
		return
	}

	// Windowson natív WebView2 ablak; Linuxon böngészős app-ablak.
	// Ha az ablak nem nyitható meg, a szerver akkor is fut tovább,
	// hogy tabletről elérhető maradjon.
	if err := runAppWindow(localURL); err != nil {
		app.logger.Printf("Alkalmazásablak nem nyitható meg (%v), böngésző próbálása.", err)
		if browserErr := openAppWindow(localURL); browserErr != nil {
			app.logger.Printf("Böngésző sem nyitható meg: %v", browserErr)
			showErrorPlatform("A Stream Deck elindult, de az ablak nem nyitható meg.\n\nNyisd meg böngészőben: " + localURL + "\n\nRészletek: logs/stream_deck.log")
		}
		waitForSignal()
	}
}

func waitForSignal() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	<-signals
}
