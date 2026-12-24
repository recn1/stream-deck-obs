package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	app := newApp(dir)
	cfg := defaultConfig()
	if err := atomicWriteJSON(app.configPath, cfg, false); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteJSON(app.secretsPath, map[string]any{
		"admin_token": "test-token", "obs_password": "obs-secret", "ha_main": "ha-secret",
	}, true); err != nil {
		t.Fatal(err)
	}
	return app
}

func TestDefaultConfigMergedPages(t *testing.T) {
	cfg := defaultConfig()
	for _, page := range []string{"live", "media", "quick", "tools"} {
		if _, ok := cfg.Pages[page]; !ok {
			t.Fatalf("hianyzik az oldal: %s", page)
		}
	}
	if cfg.Pages["tools"].Buttons["0"].Mode != "shell" {
		t.Fatal("tools/0 nem shell")
	}
	if cfg.Pages["tools"].Buttons["3"].Mode != "webhook" {
		t.Fatal("tools/3 nem webhook")
	}
	if !cfg.Pages["live"].Buttons["0"].Confirm {
		t.Fatal("LIVE gombnak meg kell erositest kerni")
	}
}

func TestLegacyMigration(t *testing.T) {
	raw := map[string]any{
		"cols": 4.0, "rows": 2.0, "active_page": "main",
		"pages": map[string]any{
			"main": map[string]any{
				"title": "Főoldal",
				"buttons": map[string]any{
					"0": map[string]any{"label": "MIC", "color": "#e5484d", "type": "hotkey", "keys": []any{"ctrl", "shift", "m"}},
					"1": map[string]any{"label": "JEGYZET", "color": "#0ea5e9", "type": "shell_ref", "cmd_key": "notepad"},
					"2": map[string]any{"label": "WEBHOOK", "color": "#ec4899", "type": "api_ref", "url": "http://127.0.0.1:8123/api/events/deck", "method": "POST", "secret_ref": "ha_main"},
					"3": map[string]any{"label": "GITHUB", "color": "#6366f1", "type": "url", "url": "https://github.com"},
					"4": map[string]any{"label": "NEXT", "color": "#71717a", "type": "media", "keys": "nexttrack"},
				},
			},
		},
	}
	cfg, err := sanitizeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	modes := []string{}
	for i := 0; i < 5; i++ {
		modes = append(modes, cfg.Pages["main"].Buttons[fmt.Sprint(i)].Mode)
	}
	if strings.Join(modes, ",") != "keys,shell,webhook,url,keys" {
		t.Fatalf("rossz modok: %v", modes)
	}
}

func TestInvalidButtonsRejected(t *testing.T) {
	buttons := []map[string]any{
		{"label": "X", "mode": "shell", "cmd_key": "powershell"},
		{"label": "X", "mode": "url", "url": "javascript:alert(1)"},
		{"label": "X", "mode": "keys", "keys": []any{"ctrl", "unknownkey"}},
		{"label": "X", "mode": "obs", "obs_action": "scene", "scene": ""},
		{"label": "X", "mode": "webhook", "url": "ftp://example.com"},
	}
	for _, button := range buttons {
		raw := map[string]any{
			"pages": map[string]any{
				"main": map[string]any{"title": "Main", "buttons": map[string]any{"0": button}},
			},
		}
		if _, err := sanitizeConfig(raw); err == nil {
			t.Fatalf("el kellett volna utasitani: %v", button)
		}
	}
}

func TestTokenGenerationPreservesSecrets(t *testing.T) {
	app := testApp(t)
	if err := atomicWriteJSON(app.secretsPath, map[string]any{
		"admin_token": "", "obs_password": "keep", "ha_main": "also-keep",
	}, true); err != nil {
		t.Fatal(err)
	}
	token := app.ensureAdminToken()
	if len(token) < 24 {
		t.Fatalf("rovid token: %d", len(token))
	}
	secrets := app.loadSecrets()
	if secrets["obs_password"] != "keep" || secrets["ha_main"] != "also-keep" {
		t.Fatalf("titkok elvesztek: %v", secrets)
	}
	if app.ensureAdminToken() != token {
		t.Fatal("a token ujrageneralodott")
	}
}

func TestAuthAndPairing(t *testing.T) {
	app := testApp(t)
	handler := app.routes()

	local := httptest.NewRequest("GET", "/api/config", nil)
	local.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, local)
	if rec.Code != 200 {
		t.Fatalf("helyi config: %d", rec.Code)
	}

	remote := httptest.NewRequest("GET", "/api/config", nil)
	remote.RemoteAddr = "192.168.1.50:1234"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, remote)
	if rec.Code != 401 {
		t.Fatalf("token nelkuli tavoli: %d", rec.Code)
	}

	remote.Header.Set("X-Deck-Token", "test-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, remote)
	if rec.Code != 200 {
		t.Fatalf("tokenes tavoli: %d", rec.Code)
	}

	pairingRemote := httptest.NewRequest("GET", "/api/pairing", nil)
	pairingRemote.RemoteAddr = "192.168.1.50:1234"
	pairingRemote.Header.Set("X-Deck-Token", "test-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, pairingRemote)
	if rec.Code != 403 {
		t.Fatalf("parosito cim tavolrol: %d", rec.Code)
	}
}

func TestPressRequiresClientHeaderAndDebounces(t *testing.T) {
	app := testApp(t)
	called := 0
	app.sendKeysFunc = func(keys []string) error {
		called++
		if len(keys) != 1 || keys[0] != "volumedown" {
			t.Fatalf("rossz billentyu: %v", keys)
		}
		return nil
	}
	handler := app.routes()

	req := httptest.NewRequest("POST", "/press/media/6", strings.NewReader("{}"))
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 403 || called != 0 {
		t.Fatalf("fejlec nelkul: code=%d called=%d", rec.Code, called)
	}

	for i := 0; i < 2; i++ {
		req = httptest.NewRequest("POST", "/press/media/6", strings.NewReader("{}"))
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("X-Deck-Client", "stream-deck")
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("press %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if called != 1 {
		t.Fatalf("debounce nem mukodik, called=%d", called)
	}
}

func TestOBSStatusBatch(t *testing.T) {
	app := testApp(t)
	app.obsRequestsFunc = func(host string, port int, reqs []obsRequest, partial bool) ([]map[string]any, error) {
		if len(reqs) != 4 {
			t.Fatalf("nem batch: %d keres", len(reqs))
		}
		return []map[string]any{
			{"outputActive": true},
			{"outputActive": false},
			{"currentProgramSceneName": "Játék"},
			{"inputMuted": true},
		}, nil
	}
	req := httptest.NewRequest("GET", "/api/obs/status", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data["streaming"] != true || data["current_scene"] != "Játék" {
		t.Fatalf("rossz status: %v", data)
	}
}

func TestWebhookSendsSecretHeader(t *testing.T) {
	app := testApp(t)
	var auth string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.WriteHeader(201)
	}))
	defer server.Close()
	result, err := app.executeButton(Button{
		Label: "WEBHOOK", Mode: "webhook", URL: server.URL, Method: "POST", SecretRef: "ha_main",
	}, defaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if result["webhook_status"] != 201 || auth != "Bearer ha-secret" || body["label"] != "WEBHOOK" {
		t.Fatalf("rossz webhook: result=%v auth=%q body=%v", result, auth, body)
	}
}

func serverFrame(payload []byte, opcode byte, fin bool) []byte {
	first := opcode
	if fin {
		first |= 0x80
	}
	if len(payload) < 126 {
		return append([]byte{first, byte(len(payload))}, payload...)
	}
	return append([]byte{first, 126, byte(len(payload) >> 8), byte(len(payload))}, payload...)
}

func jsonFrame(data map[string]any) []byte {
	encoded, _ := json.Marshal(data)
	return serverFrame(encoded, 0x1, true)
}

func TestOBSWebSocketProtocol(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		// HTTP kezfogas olvasasa
		for {
			line, err := reader.ReadString('\n')
			if err != nil || line == "\r\n" {
				break
			}
		}
		hello := map[string]any{"op": 0, "d": map[string]any{
			"rpcVersion":     1,
			"authentication": map[string]any{"salt": "salt", "challenge": "challenge"},
		}}
		// Kezfogas + Hello egy csomagban: a leftover kezeleset teszteli.
		_, _ = conn.Write(append([]byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n"), jsonFrame(hello)...))
		identifyText, err := wsReadMessage(conn, reader)
		if err != nil {
			return
		}
		var identify map[string]any
		_ = json.Unmarshal([]byte(identifyText), &identify)
		auth := asMap(identify["d"])["authentication"]
		if auth != obsAuthString("obs-secret", "salt", "challenge") {
			t.Errorf("rossz OBS auth")
		}
		_, _ = conn.Write(jsonFrame(map[string]any{"op": 2, "d": map[string]any{"negotiatedRpcVersion": 1}}))
		requestText, err := wsReadMessage(conn, reader)
		if err != nil {
			return
		}
		var request map[string]any
		_ = json.Unmarshal([]byte(requestText), &request)
		requestData := asMap(request["d"])
		response, _ := json.Marshal(map[string]any{
			"op": 7,
			"d": map[string]any{
				"requestType":   requestData["requestType"],
				"requestId":     requestData["requestId"],
				"requestStatus": map[string]any{"result": true, "code": 100},
				"responseData":  map[string]any{"outputActive": true},
			},
		})
		_, _ = conn.Write(serverFrame([]byte("ping-data"), 0x9, true))
		_, _ = conn.Write(serverFrame(response[:12], 0x1, false))
		_, _ = conn.Write(serverFrame(response[12:], 0x0, true))
		// Pong fogadasa
		_, _ = wsReadMessage(conn, reader)
	}()

	results, err := obsRequests("127.0.0.1", port, []obsRequest{{Type: "GetStreamStatus"}}, false, map[string]string{"obs_password": "obs-secret"})
	if err != nil {
		t.Fatal(err)
	}
	if results[0]["outputActive"] != true {
		t.Fatalf("rossz OBS valasz: %v", results)
	}
}

func TestIdenticalStageAndNoSecretsInRepo(t *testing.T) {
	html := string(indexHTML)
	for _, needle := range []string{"width:960px;height:540px", "STAGE_W=960, STAGE_H=540", "label.textContent"} {
		if !strings.Contains(html, needle) {
			t.Fatalf("hianyzik a feluletbol: %s", needle)
		}
	}
	if strings.Contains(html, "tile.innerHTML") {
		t.Fatal("XSS-veszelyes innerHTML")
	}
	for _, name := range []string{"secrets.json", "obs_secrets.json"} {
		if _, err := os.Stat(filepath.Join(".", name)); err == nil {
			t.Fatalf("titokfajl a repoban: %s", name)
		}
	}
}

func TestPairingCodeFlow(t *testing.T) {
	app := testApp(t)
	handler := app.routes()

	// A kod csak helyben kerheto le.
	req := httptest.NewRequest("GET", "/api/pairing", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("pairing local: %d", rec.Code)
	}
	var data map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	code, _ := data["code"].(string)
	if len(code) != 6 {
		t.Fatalf("rossz kod: %q", code)
	}

	// Rossz kod nem parosit.
	form := strings.NewReader("token=000000")
	if code == "000000" {
		form = strings.NewReader("token=111111")
	}
	req = httptest.NewRequest("POST", "/pair", form)
	req.RemoteAddr = "192.168.1.50:1234"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("rossz kod: %d", rec.Code)
	}

	// Jo kod parosit es sutit ad.
	req = httptest.NewRequest("POST", "/pair", strings.NewReader("token="+code))
	req.RemoteAddr = "192.168.1.50:1234"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("jo kod: %d", rec.Code)
	}
	if !strings.Contains(rec.Header().Get("Set-Cookie"), "deck_token=test-token") {
		t.Fatalf("nincs suti: %q", rec.Header().Get("Set-Cookie"))
	}

	// A kod egyszer hasznalhato.
	req = httptest.NewRequest("POST", "/pair", strings.NewReader("token="+code))
	req.RemoteAddr = "192.168.1.50:1234"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("kod ujrafelhasznalas: %d", rec.Code)
	}
}

func TestTokenStableWhenSecretsNotWritable(t *testing.T) {
	app := testApp(t)
	// A secrets.json helye egy mappa: az iras biztosan hibazik.
	if err := os.Remove(app.secretsPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(app.secretsPath, 0o755); err != nil {
		t.Fatal(err)
	}
	first := app.ensureAdminToken()
	second := app.ensureAdminToken()
	if first == "" || first != second {
		t.Fatalf("a token nem stabil irhatatlan mappaban: %q vs %q", first, second)
	}
}

func TestIndexEmbedsInitialConfig(t *testing.T) {
	app := testApp(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("index: %d", rec.Code)
	}
	if !strings.Contains(body, "window.__INITIAL_CONFIG__={") {
		t.Fatal("a kezdo konfiguracio nincs beagyazva")
	}
	if !strings.Contains(body, "LIVE START/STOP") {
		t.Fatal("a gombok adatai hianyoznak az oldalbol")
	}
	if strings.Contains(body, "gridTemplateColumns") {
		t.Fatal("regi bongeszo-in kompatibilis grid maradt")
	}
	if !strings.Contains(body, "touchstart") {
		t.Fatal("hianyzik az erintes fallback")
	}
}

func TestIndexServerRenderedTiles(t *testing.T) {
	app := testApp(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"v" + version, "tile-form", "/api/press-form", "LIVE START/STOP"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hianyzik az oldalbol: %s", want)
		}
	}
	if strings.Contains(body, "catch(_){}") {
		t.Fatal("regi bongeszot toro szintaxis maradt")
	}
}

func TestPressFormRedirects(t *testing.T) {
	app := testApp(t)
	// Ures gombhely: nem hibazik, visszairanyit.
	req := httptest.NewRequest("POST", "/api/press-form", strings.NewReader("page=stream&slot=11"))
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("press-form ures: %d", rec.Code)
	}
	// Parositatlan tableten nem hajt vegre semmit.
	req = httptest.NewRequest("POST", "/api/press-form", strings.NewReader("page=stream&slot=0"))
	req.RemoteAddr = "192.168.1.50:1234"
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	if rec.Code != 303 {
		t.Fatalf("press-form parositatlan: %d", rec.Code)
	}
}

func TestIconsAndOBSAutoStartConfig(t *testing.T) {
	cfg := defaultConfig()
	if !cfg.OBS.AutoStart {
		t.Fatal("az OBS automatikus inditasnak alapbol bekapcsolva kell lennie")
	}
	raw := map[string]any{
		"obs": map[string]any{"auto_start": false, "path": "C:/OBS/obs64.exe"},
		"pages": map[string]any{"live": map[string]any{"title": "Stream", "buttons": map[string]any{
			"0": map[string]any{"label": "Chat", "mode": "obs", "obs_action": "scene", "scene": "Chat", "icon": "chat"},
			"1": map[string]any{"label": "Rossz ikon", "mode": "keys", "keys": []any{"f13"}, "icon": "nemletezik"},
		}}},
	}
	clean, err := sanitizeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if clean.OBS.AutoStart || clean.OBS.Path != "C:/OBS/obs64.exe" {
		t.Fatalf("OBS beallitasok elvesztek: %+v", clean.OBS)
	}
	if clean.Pages["live"].Buttons["0"].Icon != "chat" {
		t.Fatal("az ikon nem maradt meg")
	}
	if clean.Pages["live"].Buttons["1"].Icon != "" {
		t.Fatal("ismeretlen ikonnak ki kell esnie")
	}
	if defaultIcon(Button{Mode: "obs", ObsAction: "stream_toggle"}) != "live" {
		t.Fatal("rossz alap ikon")
	}
}

func TestIndexHasIconsAndTabletButton(t *testing.T) {
	app := testApp(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"v" + version, `class="icon"`, "<svg", "tabletBtn", "fIcon", "sObsAutoStart"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hianyzik az oldalbol: %s", want)
		}
	}
}

func TestThemeAndCustomIconImage(t *testing.T) {
	raw := map[string]any{
		"theme": map[string]any{
			"preset": "neon", "background": "#050208", "stage": "#0d0618",
			"tile": "#1b0f33", "accent": "#a855f7", "text": "#f5f3ff",
			"radius": 24, "icon_size": 44, "label_size": 22,
		},
		"pages": map[string]any{"live": map[string]any{"title": "Stream", "buttons": map[string]any{
			"0": map[string]any{
				"label": "Saját", "mode": "keys", "keys": []any{"f13"},
				"icon": "star", "icon_color": "#ff0000",
				"icon_image": "data:image/png;base64,iVBORw0KGgo=",
			},
			"1": map[string]any{
				"label": "Rossz kép", "mode": "keys", "keys": []any{"f14"},
				"icon_image": "https://example.com/x.png",
			},
		}}},
	}
	clean, err := sanitizeConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Theme.Preset != "neon" || clean.Theme.Radius != 24 || clean.Theme.IconSize != 44 {
		t.Fatalf("tema elveszett: %+v", clean.Theme)
	}
	btn := clean.Pages["live"].Buttons["0"]
	if btn.IconColor != "#ff0000" || btn.IconImage == "" {
		t.Fatalf("sajat ikon elveszett: %+v", btn)
	}
	if clean.Pages["live"].Buttons["1"].IconImage != "" {
		t.Fatal("kulso kep URL nem engedelyezett ikonkent")
	}
}

func TestIndexHasDesignControls(t *testing.T) {
	app := testApp(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"sThemePreset", "fIconImage", "addBtn", "delete-x", "THEME_PRESETS"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hianyzik az oldalbol: %s", want)
		}
	}
}

func TestLanguageConfigAndSelector(t *testing.T) {
	for _, lang := range []string{"auto", "hu", "en", "de", "pl", "zh", "ru", "es", "fr", "pt", "it", "ja", "ko"} {
		if sanitizeLanguage(lang) != lang {
			t.Fatalf("nyelv elutasitva: %s", lang)
		}
	}
	if sanitizeLanguage("xx") != "auto" {
		t.Fatal("ismeretlen nyelvnek auto-ra kell esnie")
	}
	app := testApp(t)
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	rec := httptest.NewRecorder()
	app.routes().ServeHTTP(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"langSelect", "sLanguage", "I18N_HU", "Deutsch", "Polski", "中文", "Русский", "日本語"} {
		if !strings.Contains(body, want) {
			t.Fatalf("hianyzik az oldalbol: %s", want)
		}
	}
}

func TestFreeLimits(t *testing.T) {
	old := defaultConfig()
	if len(old.Pages) > freeMaxPages || countButtons(old) > freeMaxButtons {
		t.Fatalf("alapkonfig tullepi a free limitet: %d oldal, %d gomb", len(old.Pages), countButtons(old))
	}
	if err := validateFreeLimits(old, old); err != nil {
		t.Fatalf("valtozatlan konfig elutasitva: %v", err)
	}
	// 5. oldal hozzaadasa tilos
	next := defaultConfig()
	next.Pages["extra"] = Page{Title: "Extra", Buttons: map[string]Button{}}
	if err := validateFreeLimits(old, next); err == nil {
		t.Fatal("5. oldalt engedett")
	}
	// meglevo 5 oldal grandfathered: valtozatlanul mentheto, de 6. nem
	if err := validateFreeLimits(next, next); err != nil {
		t.Fatalf("grandfathered oldalak elutasitva: %v", err)
	}
	six := next
	six.Pages = map[string]Page{}
	for k, v := range next.Pages {
		six.Pages[k] = v
	}
	six.Pages["extra2"] = Page{Title: "Extra2", Buttons: map[string]Button{}}
	if err := validateFreeLimits(next, six); err == nil {
		t.Fatal("6. oldalt engedett grandfathered felett")
	}
	// uj webhook, ikon kep es custom tema tilos
	for name, mutate := range map[string]func(*Config){
		"webhook": func(c *Config) {
			pg := c.Pages[c.ActivePage]
			pg.Buttons["0"] = Button{Label: "W", Color: "#3e63dd", Mode: "webhook", URL: "http://127.0.0.1/hook", Method: "POST"}
			c.Pages[c.ActivePage] = pg
		},
		"icon_image": func(c *Config) {
			pg := c.Pages[c.ActivePage]
			b := pg.Buttons["0"]
			b.IconImage = "data:image/png;base64,iVBORw0KGgo="
			pg.Buttons["0"] = b
			c.Pages[c.ActivePage] = pg
		},
		"custom_theme": func(c *Config) { c.Theme.Preset = "custom" },
	} {
		c := defaultConfig()
		mutate(&c)
		if err := validateFreeLimits(old, c); err == nil {
			t.Fatalf("uj Pro funkcio engedve: %s", name)
		}
		if err := validateFreeLimits(c, c); err != nil {
			t.Fatalf("meglevo Pro funkcio elutasitva (%s): %v", name, err)
		}
	}
}
