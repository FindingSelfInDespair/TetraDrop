package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	stdruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gogpu/systray"
	qrcode "github.com/skip2/go-qrcode"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

//go:embed mobile.html
var mobilePageHTML string

type NetOption struct {
	Name      string `json:"name"`
	IP        string `json:"ip"`
	IsVirtual bool   `json:"isVirtual"`
}

type SharedItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	IsDir     bool   `json:"isDir"`
	FileCount int    `json:"fileCount"`
	Category  string `json:"category"`
	Ext       string `json:"ext"`
}

type ReceivedFile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	ReceivedAt string `json:"receivedAt"`
	Category   string `json:"category"`
	Ext        string `json:"ext"`
}

type ChatMessage struct {
	ID     string `json:"id"`
	Sender string `json:"sender"`
	Device string `json:"device"`
	Text   string `json:"text"`
	Time   string `json:"time"`
}

type ClientInfo struct {
	IP     string `json:"ip"`
	Device string `json:"device"`
	SeenAt time.Time
}

type PersistedConfig struct {
	SaveDir        string `json:"saveDir"`
	Token          string `json:"token"`
	PersistToken   bool   `json:"persistToken"`
	RequireToken   bool   `json:"requireToken"`
	MinimizeToTray bool   `json:"minimizeToTray"`
	SoundEnabled   bool   `json:"soundEnabled"`
}

type AppState struct {
	URL            string         `json:"url"`
	LocalBaseURL   string         `json:"localBaseURL"`
	LocalKey       string         `json:"localKey"`
	QRBase64       string         `json:"qrBase64"`
	SelectedIP     string         `json:"selectedIP"`
	Port           int            `json:"port"`
	Token          string         `json:"token"`
	RequireToken   bool           `json:"requireToken"`
	PersistToken   bool           `json:"persistToken"`
	MinimizeToTray bool           `json:"minimizeToTray"`
	SoundEnabled   bool           `json:"soundEnabled"`
	SaveDir        string         `json:"saveDir"`
	VPNDetected    bool           `json:"vpnDetected"`
	Networks       []NetOption    `json:"networks"`
	Shared         []SharedItem   `json:"shared"`
	Received       []ReceivedFile `json:"received"`
	Messages       []ChatMessage  `json:"messages"`
	ConnectedCount int            `json:"connectedCount"`
	ConnectedLabel string         `json:"connectedLabel"`
}

type TransferProgressEvent struct {
	Direction string  `json:"direction"`
	FileName  string  `json:"fileName"`
	Percent   int     `json:"percent"`
	Bytes     int64   `json:"bytes"`
	SpeedMBs  float64 `json:"speedMBs"`
}

type App struct {
	ctx         context.Context
	mu          sync.RWMutex
	trayIconPNG []byte
	tray        *systray.SystemTray
	quitting    bool

	server   *http.Server
	port     int
	localKey string

	cfg        PersistedConfig
	configPath string
	selectedIP string
	pcName     string

	shared   []SharedItem
	received []ReceivedFile
	messages []ChatMessage
	clients  map[string]ClientInfo
}

func NewApp(trayIcon []byte) *App {
	home, _ := os.UserHomeDir()
	defaultSave := filepath.Join(home, "Downloads", "TetraDrop")

	appData, _ := os.UserConfigDir()
	cfgDir := filepath.Join(appData, "TetraDrop")
	_ = os.MkdirAll(cfgDir, 0755)
	cfgPath := filepath.Join(cfgDir, "config.json")

	host, _ := os.Hostname()
	if host == "" {
		host = "Windows PC"
	}

	cfg := PersistedConfig{
		SaveDir:        defaultSave,
		Token:          randomToken(6),
		PersistToken:   true,
		RequireToken:   true,
		MinimizeToTray: true,
		SoundEnabled:   true,
	}

	if raw, err := os.ReadFile(cfgPath); err == nil {
		var loaded PersistedConfig
		if json.Unmarshal(raw, &loaded) == nil {
			if loaded.SaveDir != "" {
				cfg.SaveDir = loaded.SaveDir
			}
			cfg.PersistToken = loaded.PersistToken
			cfg.RequireToken = loaded.RequireToken
			cfg.MinimizeToTray = loaded.MinimizeToTray
			cfg.SoundEnabled = loaded.SoundEnabled
			if loaded.PersistToken && loaded.Token != "" {
				cfg.Token = loaded.Token
			}
		}
	}

	app := &App{
		trayIconPNG: trayIcon,
		localKey:    randomToken(12),
		cfg:         cfg,
		configPath:  cfgPath,
		pcName:      host,
		clients:     make(map[string]ClientInfo),
	}
	app.saveConfigLocked()
	return app
}

func (a *App) saveConfigLocked() {
	data, err := json.MarshalIndent(a.cfg, "", "  ")
	if err == nil {
		_ = os.WriteFile(a.configPath, data, 0644)
	}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.startHTTPServer()
	a.startTray()

	runtime.OnFileDrop(ctx, func(x, y int, paths []string) {
		a.AddSharedPaths(paths)
	})

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if a.pruneExpiredClients() {
					runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
				}
			}
		}
	}()
}

func (a *App) onBeforeClose(ctx context.Context) bool {
	a.mu.RLock()
	quitting := a.quitting
	minTray := a.cfg.MinimizeToTray
	a.mu.RUnlock()

	if !quitting && minTray && a.tray != nil {
		runtime.WindowHide(ctx)
		return true
	}
	return false
}

func (a *App) shutdown(ctx context.Context) {
	if a.tray != nil {
		a.tray.Remove()
	}
	if a.server != nil {
		shutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_ = a.server.Shutdown(shutCtx)
	}

	a.mu.RLock()
	dir := a.cfg.SaveDir
	a.mu.RUnlock()
	if dir != "" && strings.EqualFold(filepath.Base(dir), "TetraDrop") {
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = os.Remove(dir)
		}
	}
}

func (a *App) startTray() {
	if len(a.trayIconPNG) == 0 {
		return
	}
	go func() {
		stdruntime.LockOSThread()
		defer stdruntime.UnlockOSThread()

		tray := systray.New()
		menu := systray.NewMenu()
		menu.Add("Открыть TetraDrop", func() {
			if a.ctx != nil {
				runtime.WindowShow(a.ctx)
				runtime.WindowUnminimise(a.ctx)
			}
		})
		menu.Add("Открыть папку приёма", func() {
			a.OpenSaveFolder()
		})
		menu.AddSeparator()
		menu.Add("Выход", func() {
			a.mu.Lock()
			a.quitting = true
			a.mu.Unlock()
			tray.Remove()
			if a.ctx != nil {
				runtime.Quit(a.ctx)
			}
		})

		tray.SetIcon(a.trayIconPNG).
			SetTooltip("TetraDrop — обмен файлами по Wi-Fi").
			SetMenu(menu)
		tray.OnClick(func() {
			if a.ctx != nil {
				runtime.WindowShow(a.ctx)
				runtime.WindowUnminimise(a.ctx)
			}
		})
		tray.Show()

		a.mu.Lock()
		a.tray = tray
		a.mu.Unlock()

		_ = tray.Run()
	}()
}

func (a *App) SetWindowTheme(theme string) {
	if theme == "light" {
		runtime.WindowSetLightTheme(a.ctx)
	} else {
		runtime.WindowSetDarkTheme(a.ctx)
	}
}

func (a *App) OpenURL(target string) {
	runtime.BrowserOpenURL(a.ctx, target)
}

func (a *App) OpenSaveFolder() {
	a.mu.RLock()
	dir := a.cfg.SaveDir
	a.mu.RUnlock()
	_ = os.MkdirAll(dir, 0755)
	_ = exec.Command("explorer", dir).Start()
}

func (a *App) OpenFileInSystem(path string) {
	if _, err := os.Stat(path); err == nil {
		_ = exec.Command("cmd", "/c", "start", "", path).Start()
	}
}

func (a *App) FixFirewall() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cwd := filepath.Dir(exe)
	args := fmt.Sprintf(`/c netsh advfirewall firewall delete rule name="TetraDrop" >nul 2>&1 & netsh advfirewall firewall add rule name="TetraDrop" dir=in action=allow program="%s" enable=yes profile=any`, exe)

	verbPtr, _ := windows.UTF16PtrFromString("runas")
	cmdPtr, _ := windows.UTF16PtrFromString("cmd.exe")
	argsPtr, _ := windows.UTF16PtrFromString(args)
	cwdPtr, _ := windows.UTF16PtrFromString(cwd)

	err = windows.ShellExecute(0, verbPtr, cmdPtr, argsPtr, cwdPtr, windows.SW_HIDE)
	if err != nil {
		return err
	}
	a.log("Правило для TetraDrop добавлено в Брандмауэр Windows", "ok")
	return nil
}

func (a *App) ChooseSaveFolder() AppState {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Выбери папку для сохранения файлов с телефона",
	})
	if err == nil && dir != "" {
		a.mu.Lock()
		a.cfg.SaveDir = dir
		a.saveConfigLocked()
		a.mu.Unlock()
		a.log("Папка сохранения изменена: "+dir, "info")
	}
	return a.GetState()
}

func (a *App) PickFilesToShare() AppState {
	paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Выбери файлы для отправки на телефон",
	})
	if err == nil && len(paths) > 0 {
		a.AddSharedPaths(paths)
	}
	return a.GetState()
}

func (a *App) PickFolderToShare() AppState {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Выбери папку для отправки на телефон (как ZIP)",
	})
	if err == nil && dir != "" {
		a.AddSharedPaths([]string{dir})
	}
	return a.GetState()
}

func (a *App) AddSharedPaths(paths []string) {
	a.mu.Lock()
	added := 0
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		exists := false
		for _, s := range a.shared {
			if s.Path == p {
				exists = true
				break
			}
		}
		if exists {
			continue
		}

		if info.IsDir() {
			totalSize, count := calcDirStats(p)
			a.shared = append(a.shared, SharedItem{
				ID:        randomToken(8),
				Name:      filepath.Base(p),
				Path:      p,
				Size:      totalSize,
				IsDir:     true,
				FileCount: count,
				Category:  "folder",
				Ext:       "ZIP",
			})
			added++
		} else {
			cat, ext := classifyFile(p)
			a.shared = append(a.shared, SharedItem{
				ID:       randomToken(8),
				Name:     filepath.Base(p),
				Path:     p,
				Size:     info.Size(),
				Category: cat,
				Ext:      ext,
			})
			added++
		}
	}
	a.mu.Unlock()

	if added > 0 {
		a.log(fmt.Sprintf("Добавлено объектов для телефона: %d", added), "ok")
		runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
	}
}

func (a *App) RemoveSharedFile(id string) AppState {
	a.mu.Lock()
	next := make([]SharedItem, 0, len(a.shared))
	for _, s := range a.shared {
		if s.ID != id {
			next = append(next, s)
		}
	}
	a.shared = next
	a.mu.Unlock()
	return a.GetState()
}

func (a *App) ClearSharedFiles() AppState {
	a.mu.Lock()
	a.shared = nil
	a.mu.Unlock()
	return a.GetState()
}

func (a *App) RenameReceivedFile(id, newName string) AppState {
	clean := sanitizeFilename(newName)
	if clean == "" || clean == "file" {
		return a.GetState()
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	for i := range a.received {
		if a.received[i].ID == id {
			oldPath := a.received[i].Path
			oldExt := filepath.Ext(oldPath)
			if filepath.Ext(clean) == "" && oldExt != "" {
				clean += oldExt
			}
			dir := filepath.Dir(oldPath)
			targetPath := filepath.Join(dir, clean)
			if targetPath == oldPath {
				break
			}
			targetPath = uniqueFilePath(dir, clean)
			if err := os.Rename(oldPath, targetPath); err == nil {
				cat, ext := classifyFile(targetPath)
				a.received[i].Path = targetPath
				a.received[i].Name = filepath.Base(targetPath)
				a.received[i].Category = cat
				a.received[i].Ext = ext
				a.log("Файл переименован в «"+a.received[i].Name+"»", "info")
			} else {
				a.log("Не удалось переименовать файл: "+err.Error(), "err")
			}
			break
		}
	}
	return a.getStateLocked()
}

func (a *App) DeleteReceivedFile(id string, fromDisk bool) AppState {
	a.mu.Lock()
	next := make([]ReceivedFile, 0, len(a.received))
	for _, r := range a.received {
		if r.ID == id {
			if fromDisk {
				if err := os.Remove(r.Path); err != nil {
					a.log("Не удалось удалить с диска: "+err.Error(), "err")
				} else {
					a.log("Файл удалён с диска: "+r.Name, "warn")
				}
			}
			continue
		}
		next = append(next, r)
	}
	a.received = next
	a.mu.Unlock()
	return a.GetState()
}

func (a *App) ReshareReceivedFile(id string) AppState {
	a.mu.RLock()
	var path string
	for _, r := range a.received {
		if r.ID == id {
			path = r.Path
			break
		}
	}
	a.mu.RUnlock()

	if path != "" {
		a.AddSharedPaths([]string{path})
	}
	return a.GetState()
}

func (a *App) SendChatMessage(txt string) AppState {
	clean := strings.TrimSpace(txt)
	if clean == "" {
		return a.GetState()
	}
	a.mu.Lock()
	a.messages = append(a.messages, ChatMessage{
		ID:     randomToken(6),
		Sender: "pc",
		Device: a.pcName,
		Text:   clean,
		Time:   time.Now().Format("15:04"),
	})
	if len(a.messages) > 30 {
		a.messages = a.messages[len(a.messages)-30:]
	}
	a.mu.Unlock()
	a.log("Сообщение отправлено на телефон", "info")
	return a.GetState()
}

func (a *App) ClearChat() AppState {
	a.mu.Lock()
	a.messages = nil
	a.mu.Unlock()
	return a.GetState()
}

func (a *App) SelectNetworkIP(ip string) AppState {
	a.mu.Lock()
	a.selectedIP = ip
	a.mu.Unlock()
	a.log("Выбран сетевой адрес: "+ip, "info")
	return a.GetState()
}

func (a *App) RegenerateToken() AppState {
	a.mu.Lock()
	a.cfg.Token = randomToken(6)
	a.saveConfigLocked()
	a.mu.Unlock()
	a.log("Токен доступа обновлён — старые QR-ссылки отключены", "warn")
	return a.GetState()
}

func (a *App) SetOptions(requireToken, persistToken, minimizeToTray, soundEnabled bool) AppState {
	a.mu.Lock()
	a.cfg.RequireToken = requireToken
	a.cfg.PersistToken = persistToken
	a.cfg.MinimizeToTray = minimizeToTray
	a.cfg.SoundEnabled = soundEnabled
	a.saveConfigLocked()
	a.mu.Unlock()
	return a.GetState()
}

func (a *App) GetState() AppState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.getStateLocked()
}

func (a *App) getStateLocked() AppState {
	nets, vpnDetected := scanNetworks()

	if a.selectedIP == "" && len(nets) > 0 {
		a.selectedIP = nets[0].IP
	} else if len(nets) > 0 {
		found := false
		for _, n := range nets {
			if n.IP == a.selectedIP {
				found = true
				break
			}
		}
		if !found {
			a.selectedIP = nets[0].IP
		}
	}

	ip := a.selectedIP
	if ip == "" {
		ip = "127.0.0.1"
	}

	targetURL := fmt.Sprintf("http://%s:%d/", ip, a.port)
	if a.cfg.RequireToken {
		targetURL += "?t=" + a.cfg.Token
	}

	qrDataURI := ""
	if pngBytes, err := qrcode.Encode(targetURL, qrcode.Medium, 300); err == nil {
		qrDataURI = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}

	sharedCopy := make([]SharedItem, len(a.shared))
	copy(sharedCopy, a.shared)
	receivedCopy := make([]ReceivedFile, len(a.received))
	copy(receivedCopy, a.received)
	msgCopy := make([]ChatMessage, len(a.messages))
	copy(msgCopy, a.messages)

	var labels []string
	now := time.Now()
	for _, c := range a.clients {
		if now.Sub(c.SeenAt) < 7*time.Second {
			labels = append(labels, c.Device)
		}
	}
	connLabel := ""
	if len(labels) == 1 {
		connLabel = labels[0] + " подключён"
	} else if len(labels) > 1 {
		connLabel = fmt.Sprintf("Подключено устройств: %d", len(labels))
	}

	return AppState{
		URL:            targetURL,
		LocalBaseURL:   fmt.Sprintf("http://127.0.0.1:%d", a.port),
		LocalKey:       a.localKey,
		QRBase64:       qrDataURI,
		SelectedIP:     ip,
		Port:           a.port,
		Token:          a.cfg.Token,
		RequireToken:   a.cfg.RequireToken,
		PersistToken:   a.cfg.PersistToken,
		MinimizeToTray: a.cfg.MinimizeToTray,
		SoundEnabled:   a.cfg.SoundEnabled,
		SaveDir:        a.cfg.SaveDir,
		VPNDetected:    vpnDetected,
		Networks:       nets,
		Shared:         sharedCopy,
		Received:       receivedCopy,
		Messages:       msgCopy,
		ConnectedCount: len(labels),
		ConnectedLabel: connLabel,
	}
}

func (a *App) startHTTPServer() {
	mux := http.NewServeMux()
	mux.HandleFunc("/", a.withAuth(a.handleIndex))
	mux.HandleFunc("/api/state", a.withAuth(a.handleAPIState))
	mux.HandleFunc("/api/upload", a.withAuth(a.handleAPIUpload))
	mux.HandleFunc("/api/download", a.withAuth(a.handleAPIDownload))
	mux.HandleFunc("/api/download-all", a.withAuth(a.handleAPIDownloadAll))
	mux.HandleFunc("/api/stream", a.withAuth(a.handleAPIStream))
	mux.HandleFunc("/api/preview", a.withAuth(a.handleAPIPreview))
	mux.HandleFunc("/api/text", a.withAuth(a.handleAPIText))
	mux.HandleFunc("/local/media", a.handleLocalMedia)

	var ln net.Listener
	var err error
	for p := 8765; p <= 8785; p++ {
		ln, err = net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", p))
		if err == nil {
			a.port = p
			break
		}
	}
	if ln == nil {
		ln, err = net.Listen("tcp", "0.0.0.0:0")
		if err != nil {
			a.log("Не удалось запустить локальный сервер: "+err.Error(), "err")
			return
		}
		a.port = ln.Addr().(*net.TCPAddr).Port
	}

	a.server = &http.Server{Handler: mux}
	a.log(fmt.Sprintf("Локальный сервер запущен на порту %d", a.port), "ok")

	go func() {
		if err := a.server.Serve(ln); err != nil && err != http.ErrServerClosed {
			a.log("Сервер остановлен: "+err.Error(), "err")
		}
	}()
}

func (a *App) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		reqToken := a.cfg.RequireToken
		validToken := a.cfg.Token
		a.mu.RUnlock()

		if reqToken {
			got := r.URL.Query().Get("t")
			if got != validToken {
				http.Error(w, "Доступ запрещён: неверный или устаревший QR-код", http.StatusForbidden)
				return
			}
		}
		a.trackClient(r)
		next(w, r)
	}
}

func (a *App) trackClient(r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if ip == "127.0.0.1" || ip == "::1" {
		return
	}
	dev := parseDeviceFromUA(r.UserAgent())

	a.mu.Lock()
	_, existed := a.clients[ip]
	a.clients[ip] = ClientInfo{IP: ip, Device: dev, SeenAt: time.Now()}
	a.mu.Unlock()

	if !existed && a.ctx != nil {
		a.log(fmt.Sprintf("Подключился %s (%s)", dev, ip), "ok")
		runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
	}
}

func (a *App) pruneExpiredClients() bool {
	now := time.Now()
	a.mu.Lock()
	changed := false
	for k, c := range a.clients {
		if now.Sub(c.SeenAt) >= 7*time.Second {
			delete(a.clients, k)
			changed = true
		}
	}
	a.mu.Unlock()
	return changed
}

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(mobilePageHTML))
}

func (a *App) handleAPIState(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	resp := map[string]interface{}{
		"pcName":   a.pcName,
		"shared":   a.shared,
		"messages": a.messages,
	}
	a.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(resp)
}

func serveInlineMedia(w http.ResponseWriter, r *http.Request, path string) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".pdf":
		w.Header().Set("Content-Type", "application/pdf")
	case ".mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
	case ".wav":
		w.Header().Set("Content-Type", "audio/wav")
	case ".ogg":
		w.Header().Set("Content-Type", "audio/ogg")
	case ".m4a":
		w.Header().Set("Content-Type", "audio/mp4")
	case ".flac":
		w.Header().Set("Content-Type", "audio/flac")
	case ".txt", ".md", ".log", ".json", ".csv", ".xml", ".ini", ".yaml", ".yml", ".py", ".go", ".js", ".ts", ".css":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(filepath.Base(path))))
	http.ServeFile(w, r, path)
}

func (a *App) handleLocalMedia(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	if r.URL.Query().Get("k") != a.localKey {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	id := r.URL.Query().Get("id")
	path := a.findMediaPathByID(id)
	if path == "" {
		http.NotFound(w, r)
		return
	}
	serveInlineMedia(w, r, path)
}

func (a *App) handleAPIPreview(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	path := a.findSharedPathByID(id, false)
	if path == "" {
		http.NotFound(w, r)
		return
	}
	serveInlineMedia(w, r, path)
}

func (a *App) handleAPIStream(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	path := a.findSharedPathByID(id, false)
	if path == "" {
		http.NotFound(w, r)
		return
	}
	serveInlineMedia(w, r, path)
}

func (a *App) findMediaPathByID(id string) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, r := range a.received {
		if r.ID == id {
			return r.Path
		}
	}
	for _, s := range a.shared {
		if s.ID == id && !s.IsDir {
			return s.Path
		}
	}
	return ""
}

func (a *App) findSharedPathByID(id string, allowDir bool) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, s := range a.shared {
		if s.ID == id && (allowDir || !s.IsDir) {
			return s.Path
		}
	}
	return ""
}

type progressWriter struct {
	w        http.ResponseWriter
	app      *App
	fileName string
	total    int64
	written  int64
	start    time.Time
	lastEmit time.Time
}

func (pw *progressWriter) Write(p []byte) (int, error) {
	n, err := pw.w.Write(p)
	pw.written += int64(n)
	if time.Since(pw.lastEmit) > 160*time.Millisecond {
		pw.lastEmit = time.Now()
		pct := 0
		if pw.total > 0 {
			pct = int(float64(pw.written) / float64(pw.total) * 100)
			if pct > 99 {
				pct = 99
			}
		}
		sec := time.Since(pw.start).Seconds()
		speed := 0.0
		if sec > 0.05 {
			speed = float64(pw.written) / (1024 * 1024) / sec
		}
		runtime.EventsEmit(pw.app.ctx, "drop:transfer-progress", TransferProgressEvent{
			Direction: "download",
			FileName:  pw.fileName,
			Percent:   pct,
			Bytes:     pw.written,
			SpeedMBs:  speed,
		})
	}
	return n, err
}

func (a *App) handleAPIDownload(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	a.mu.RLock()
	var target *SharedItem
	for _, s := range a.shared {
		if s.ID == id {
			c := s
			target = &c
			break
		}
	}
	a.mu.RUnlock()

	if target == nil {
		http.NotFound(w, r)
		return
	}

	if target.IsDir {
		zipName := target.Name + ".zip"
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(zipName)))
		a.log("Телефон скачивает папку «"+target.Name+"» как ZIP", "info")

		pw := &progressWriter{w: w, app: a, fileName: zipName, total: target.Size, start: time.Now(), lastEmit: time.Now()}
		zw := zip.NewWriter(pw)
		_ = addDirToZip(zw, target.Path, target.Name)
		_ = zw.Close()

		runtime.EventsEmit(a.ctx, "drop:transfer-progress", TransferProgressEvent{Direction: "download", Percent: 100})
		return
	}

	f, err := os.Open(target.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()

	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(target.Name)))
	w.Header().Set("Content-Length", strconv.FormatInt(target.Size, 10))
	a.log("Телефон скачивает «"+target.Name+"»", "info")

	pw := &progressWriter{w: w, app: a, fileName: target.Name, total: target.Size, start: time.Now(), lastEmit: time.Now()}
	buf := make([]byte, 256*1024)
	_, _ = io.CopyBuffer(pw, f, buf)

	runtime.EventsEmit(a.ctx, "drop:transfer-progress", TransferProgressEvent{Direction: "download", Percent: 100})
}

func (a *App) handleAPIDownloadAll(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	items := make([]SharedItem, len(a.shared))
	copy(items, a.shared)
	a.mu.RUnlock()

	if len(items) == 0 {
		http.NotFound(w, r)
		return
	}

	var totalSize int64
	for _, it := range items {
		totalSize += it.Size
	}

	zipName := "TetraDrop_Files.zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(zipName)))
	a.log("Телефон скачивает все файлы одним архивом", "info")

	pw := &progressWriter{w: w, app: a, fileName: zipName, total: totalSize, start: time.Now(), lastEmit: time.Now()}
	zw := zip.NewWriter(pw)
	for _, it := range items {
		if it.IsDir {
			_ = addDirToZip(zw, it.Path, it.Name)
		} else {
			_ = addFileToZip(zw, it.Path, it.Name)
		}
	}
	_ = zw.Close()
	runtime.EventsEmit(a.ctx, "drop:transfer-progress", TransferProgressEvent{Direction: "download", Percent: 100})
}

func (a *App) handleAPIUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Некорректный запрос: "+err.Error(), http.StatusBadRequest)
		return
	}

	totalLen, _ := strconv.ParseInt(r.Header.Get("Content-Length"), 10, 64)

	a.mu.RLock()
	saveDir := a.cfg.SaveDir
	a.mu.RUnlock()
	_ = os.MkdirAll(saveDir, 0755)

	buf := make([]byte, 256*1024)
	savedCount := 0
	var lastSavedName string

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if part.FileName() == "" {
			_ = part.Close()
			continue
		}

		cleanName := sanitizeFilename(part.FileName())
		dstPath := uniqueFilePath(saveDir, cleanName)

		outFile, err := os.Create(dstPath)
		if err != nil {
			_ = part.Close()
			http.Error(w, "Ошибка записи: "+err.Error(), http.StatusInternalServerError)
			return
		}

		var written int64
		start := time.Now()
		lastEmit := time.Now()

		for {
			n, readErr := part.Read(buf)
			if n > 0 {
				if _, wErr := outFile.Write(buf[:n]); wErr != nil {
					_ = outFile.Close()
					_ = part.Close()
					_ = os.Remove(dstPath)
					http.Error(w, "Ошибка диска: "+wErr.Error(), http.StatusInternalServerError)
					return
				}
				written += int64(n)
				if time.Since(lastEmit) > 150*time.Millisecond {
					lastEmit = time.Now()
					pct := 0
					if totalLen > 0 {
						pct = int(float64(written) / float64(totalLen) * 100)
						if pct > 99 {
							pct = 99
						}
					}
					sec := time.Since(start).Seconds()
					speed := 0.0
					if sec > 0.05 {
						speed = float64(written) / (1024 * 1024) / sec
					}
					runtime.EventsEmit(a.ctx, "drop:transfer-progress", TransferProgressEvent{
						Direction: "upload",
						FileName:  cleanName,
						Percent:   pct,
						Bytes:     written,
						SpeedMBs:  speed,
					})
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				_ = outFile.Close()
				_ = part.Close()
				_ = os.Remove(dstPath)
				http.Error(w, "Обрыв загрузки", http.StatusBadRequest)
				return
			}
		}

		_ = outFile.Close()
		_ = part.Close()
		savedCount++

		cat, ext := classifyFile(dstPath)
		rec := ReceivedFile{
			ID:         randomToken(8),
			Name:       filepath.Base(dstPath),
			Path:       dstPath,
			Size:       written,
			ReceivedAt: time.Now().Format("15:04:05"),
			Category:   cat,
			Ext:        ext,
		}
		lastSavedName = rec.Name

		a.mu.Lock()
		a.received = append([]ReceivedFile{rec}, a.received...)
		a.mu.Unlock()

		sec := time.Since(start).Seconds()
		speed := 0.0
		if sec > 0 {
			speed = float64(written) / (1024 * 1024) / sec
		}
		a.log(fmt.Sprintf("Получен файл «%s» (%.2f МБ, %.1f МБ/с)", rec.Name, float64(written)/(1024*1024), speed), "ok")
	}

	runtime.EventsEmit(a.ctx, "drop:transfer-progress", TransferProgressEvent{Direction: "upload", Percent: 100})
	runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
	if savedCount > 0 {
		runtime.EventsEmit(a.ctx, "drop:notify", map[string]string{
			"kind":  "file",
			"title": "Файл получен с телефона",
			"body":  lastSavedName,
		})
		if a.tray != nil {
			a.tray.ShowNotification("TetraDrop", "Получен файл: "+lastSavedName)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"saved":%d}`, savedCount)
}

func (a *App) handleAPIText(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "Bad JSON", http.StatusBadRequest)
		return
	}
	txt := strings.TrimSpace(payload.Text)
	if txt == "" {
		return
	}
	dev := parseDeviceFromUA(r.UserAgent())

	a.mu.Lock()
	a.messages = append(a.messages, ChatMessage{
		ID:     randomToken(6),
		Sender: "phone",
		Device: dev,
		Text:   txt,
		Time:   time.Now().Format("15:04"),
	})
	if len(a.messages) > 30 {
		a.messages = a.messages[len(a.messages)-30:]
	}
	a.mu.Unlock()

	a.log("Сообщение с телефона ("+dev+")", "ok")
	runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
	runtime.EventsEmit(a.ctx, "drop:notify", map[string]string{
		"kind":  "chat",
		"title": "Сообщение с " + dev,
		"body":  txt,
	})
	w.WriteHeader(http.StatusOK)
}

func (a *App) log(msg, level string) {
	if a.ctx == nil {
		return
	}
	runtime.EventsEmit(a.ctx, "drop:log", map[string]string{
		"text":  msg,
		"level": level,
	})
}

func addFileToZip(zw *zip.Writer, filePath, nameInZip string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	hdr, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	hdr.Name = filepath.ToSlash(nameInZip)
	hdr.Method = zip.Store

	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	buf := make([]byte, 128*1024)
	_, err = io.CopyBuffer(w, f, buf)
	return err
}

func addDirToZip(zw *zip.Writer, rootDir, baseName string) error {
	return filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return nil
		}
		return addFileToZip(zw, path, filepath.Join(baseName, rel))
	})
}

func calcDirStats(root string) (int64, int) {
	var total int64
	var count int
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, e := d.Info(); e == nil {
				total += info.Size()
				count++
			}
		}
		return nil
	})
	return total, count
}

func classifyFile(path string) (string, string) {
	ext := strings.ToLower(filepath.Ext(path))
	badge := strings.ToUpper(strings.TrimPrefix(ext, "."))
	if badge == "" {
		badge = "FILE"
	}
	if len(badge) > 4 {
		badge = badge[:4]
	}

	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp", ".svg", ".ico":
		return "image", badge
	case ".mp4", ".webm", ".mov", ".mkv", ".avi", ".m4v":
		return "video", badge
	case ".mp3", ".wav", ".ogg", ".flac", ".aac", ".m4a":
		return "audio", badge
	case ".pdf":
		return "pdf", "PDF"
	case ".xls", ".xlsx", ".csv", ".ods":
		return "xls", badge
	case ".doc", ".docx", ".txt", ".rtf", ".md", ".odt", ".log":
		return "doc", badge
	case ".zip", ".rar", ".7z", ".tar", ".gz":
		return "archive", badge
	case ".exe", ".msi", ".bat", ".ps1", ".py", ".go", ".js", ".ts", ".json", ".html", ".css", ".xml", ".yaml", ".yml", ".ini", ".sql":
		return "code", badge
	default:
		return "other", badge
	}
}

func parseDeviceFromUA(ua string) string {
	low := strings.ToLower(ua)
	switch {
	case strings.Contains(low, "iphone"):
		return "iPhone"
	case strings.Contains(low, "ipad"):
		return "iPad"
	case strings.Contains(low, "android"):
		return "Android"
	case strings.Contains(low, "windows"):
		return "Windows"
	case strings.Contains(low, "macintosh"):
		return "Mac"
	default:
		return "Телефон"
	}
}

func scanNetworks() ([]NetOption, bool) {
	var list []NetOption
	vpnActive := false

	ifaces, err := net.Interfaces()
	if err != nil {
		return list, false
	}

	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		virt := isVirtualOrVPN(iface.Name)
		if isVPNName(iface.Name) {
			vpnActive = true
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLinkLocalUnicast() {
				continue
			}
			list = append(list, NetOption{
				Name:      iface.Name,
				IP:        ip4.String(),
				IsVirtual: virt,
			})
		}
	}

	sort.SliceStable(list, func(i, j int) bool {
		if list[i].IsVirtual != list[j].IsVirtual {
			return !list[i].IsVirtual
		}
		i192 := strings.HasPrefix(list[i].IP, "192.168.")
		j192 := strings.HasPrefix(list[j].IP, "192.168.")
		if i192 != j192 {
			return i192
		}
		return list[i].Name < list[j].Name
	})

	return list, vpnActive
}

func isVPNName(name string) bool {
	low := strings.ToLower(name)
	keys := []string{"tun", "tap", "wireguard", "amnezia", "wintun", "sing-box", "clash", "xray", "v2ray", "nekoray", "openvpn", "proton", "nord", "mullvad", "warp"}
	for _, k := range keys {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func isVirtualOrVPN(name string) bool {
	if isVPNName(name) {
		return true
	}
	low := strings.ToLower(name)
	keys := []string{"vethernet", "vmware", "virtualbox", "wsl", "hyper-v", "radmin", "zerotier", "tailscale", "hamachi"}
	for _, k := range keys {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func randomToken(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:nBytes]
}

func sanitizeFilename(name string) string {
	base := filepath.Base(name)
	replacer := strings.NewReplacer("<", "_", ">", "_", ":", "_", "\"", "_", "/", "_", "\\", "_", "|", "_", "?", "_", "*", "_")
	clean := strings.TrimSpace(replacer.Replace(base))
	if clean == "" || clean == "." {
		return "file"
	}
	return clean
}

func uniqueFilePath(dir, name string) string {
	full := filepath.Join(dir, name)
	if _, err := os.Stat(full); os.IsNotExist(err) {
		return full
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 9999; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return full
}
