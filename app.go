package main

import (
    "context"
    _ "embed"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "net/http"
    "os"
    "path/filepath"
    stdruntime "runtime"
    "strings"
    "sync"
    "time"

    "github.com/gogpu/systray"
    qrcode "github.com/skip2/go-qrcode"
    "github.com/wailsapp/wails/v2/pkg/runtime"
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

type LogEntry struct {
    Time  string `json:"time"`
    Text  string `json:"text"`
    Level string `json:"level"`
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
    Logs           []LogEntry     `json:"logs"`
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

    cachedNets    []NetOption
    cachedVPN     bool
    cachedQRURL   string
    cachedQRB64   string
    thumbs        *thumbCache

    shared     []SharedItem
    received   []ReceivedFile
    messages   []ChatMessage
    logs       []LogEntry
    clients    map[string]ClientInfo
    sseClients map[chan struct{}]struct{}

    notifyMu    sync.Mutex
    notifyCount int
    notifyLast  string
    notifyTimer *time.Timer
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
        Token:          randomToken(12),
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

    nets, vpn := scanNetworks()

    app := &App{
        trayIconPNG: trayIcon,
        localKey:    randomToken(16),
        cfg:         cfg,
        configPath:  cfgPath,
        pcName:      host,
        cachedNets:  nets,
        cachedVPN:   vpn,
        thumbs:      newThumbCache(),
        clients:     make(map[string]ClientInfo),
        sseClients:  make(map[chan struct{}]struct{}),
    }
    app.saveConfigLocked()
    app.log("TetraDrop 1.0.1 запущен", "info")
    return app
}

func (a *App) saveConfigLocked() {
    toSave := a.cfg
    if !toSave.PersistToken {
        toSave.Token = ""
    }
    data, err := json.MarshalIndent(toSave, "", "  ")
    if err == nil {
        _ = os.WriteFile(a.configPath, data, 0644)
    }
}

func (a *App) startup(ctx context.Context) {
    a.ctx = ctx
    a.startHTTPServer()
    a.startTray()

    go func() {
        ticker := time.NewTicker(4 * time.Second)
        defer ticker.Stop()
        for {
            select {
            case <-ctx.Done():
                return
            case <-ticker.C:
                if a.pruneExpiredClients() {
                    a.emitStateUpdated()
                }
            }
        }
    }()
}

func (a *App) showMainWindow() {
    if a.ctx != nil {
        runtime.WindowShow(a.ctx)
        runtime.WindowUnminimise(a.ctx)
    }
}

func (a *App) onBeforeClose(ctx context.Context) bool {
    a.mu.RLock()
    quitting := a.quitting
    minTray := a.cfg.MinimizeToTray
    tray := a.tray
    a.mu.RUnlock()

    if !quitting && minTray && tray != nil {
        runtime.WindowHide(ctx)
        return true
    }
    return false
}

func (a *App) shutdown(ctx context.Context) {
    a.mu.RLock()
    tray := a.tray
    dir := a.cfg.SaveDir
    a.mu.RUnlock()

    if tray != nil {
        tray.Remove()
    }
    if a.server != nil {
        shutCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
        defer cancel()
        _ = a.server.Shutdown(shutCtx)
    }

    _ = os.RemoveAll(filepath.Join(os.TempDir(), "TetraDrop_Clipboard"))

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
            a.showMainWindow()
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
            a.showMainWindow()
        })
        tray.Show()

        a.mu.Lock()
        a.tray = tray
        a.mu.Unlock()

        _ = tray.Run()
    }()
}

func (a *App) SetWindowTheme(theme string) {
    if a.ctx == nil {
        return
    }
    if theme == "light" {
        runtime.WindowSetLightTheme(a.ctx)
    } else {
        runtime.WindowSetDarkTheme(a.ctx)
    }
}

func (a *App) OpenURL(target string) {
    if a.ctx != nil {
        runtime.BrowserOpenURL(a.ctx, target)
    }
}

func (a *App) OpenSaveFolder() {
    a.mu.RLock()
    dir := a.cfg.SaveDir
    a.mu.RUnlock()
    openFolderInExplorer(dir)
}

func (a *App) OpenFileInSystem(path string) {
    openFileWithShell(path)
}

func (a *App) FixFirewall() error {
    exe, err := os.Executable()
    if err != nil {
        return err
    }
    if err := runElevatedFirewallRule(exe); err != nil {
        a.log("Не удалось настроить брандмауэр: "+err.Error(), "err")
        return err
    }
    a.log("Правило для TetraDrop добавлено в Брандмауэр Windows", "ok")
    return nil
}

func (a *App) ChooseSaveFolder() AppState {
    if a.ctx == nil {
        return a.GetState()
    }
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
    if a.ctx == nil {
        return a.GetState()
    }
    paths, err := runtime.OpenMultipleFilesDialog(a.ctx, runtime.OpenDialogOptions{
        Title: "Выбери файлы для отправки на телефон",
    })
    if err == nil && len(paths) > 0 {
        a.AddSharedPaths(paths)
    }
    return a.GetState()
}

func (a *App) PickFolderToShare() AppState {
    if a.ctx == nil {
        return a.GetState()
    }
    dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
        Title: "Выбери папку для отправки на телефон (как ZIP)",
    })
    if err == nil && dir != "" {
        a.AddSharedPaths([]string{dir})
    }
    return a.GetState()
}

func (a *App) AddClipboardImage(dataURL string) AppState {
    idx := strings.Index(dataURL, ",")
    if idx < 0 {
        return a.GetState()
    }
    header := strings.ToLower(dataURL[:idx])
    ext := ".png"
    if strings.Contains(header, "image/jpeg") || strings.Contains(header, "image/jpg") {
        ext = ".jpg"
    } else if strings.Contains(header, "image/webp") {
        ext = ".webp"
    }

    raw, err := base64.StdEncoding.DecodeString(dataURL[idx+1:])
    if err != nil || len(raw) == 0 || len(raw) > 25*1024*1024 {
        return a.GetState()
    }

    clipDir := filepath.Join(os.TempDir(), "TetraDrop_Clipboard")
    name := fmt.Sprintf("Screenshot_%s%s", time.Now().Format("15-04-05"), ext)
    f, fullPath, err := createUniqueFile(clipDir, name)
    if err != nil {
        return a.GetState()
    }
    _, wErr := f.Write(raw)
    _ = f.Close()
    if wErr != nil {
        _ = os.Remove(fullPath)
        return a.GetState()
    }

    a.AddSharedPaths([]string{fullPath})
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
        a.notifyMobileSubscribers()
        a.emitStateUpdated()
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

    a.notifyMobileSubscribers()
    return a.GetState()
}

func (a *App) ClearSharedFiles() AppState {
    a.mu.Lock()
    a.shared = nil
    a.mu.Unlock()

    a.notifyMobileSubscribers()
    return a.GetState()
}

func (a *App) RenameReceivedFile(id, newName string) AppState {
    clean := sanitizeFilename(newName)
    if clean == "" || clean == "file" {
        return a.GetState()
    }

    var logMsg, logLevel string

    a.mu.Lock()
    for i := range a.received {
        if a.received[i].ID == id {
            oldPath := a.received[i].Path
            oldExt := filepath.Ext(oldPath)
            if filepath.Ext(clean) == "" && oldExt != "" {
                clean += oldExt
            }
            dir := filepath.Dir(oldPath)
            targetPath := uniqueFilePath(dir, clean)
            if filepath.Join(dir, clean) == oldPath {
                break
            }
            if err := os.Rename(oldPath, targetPath); err == nil {
                cat, ext := classifyFile(targetPath)
                a.received[i].Path = targetPath
                a.received[i].Name = filepath.Base(targetPath)
                a.received[i].Category = cat
                a.received[i].Ext = ext
                logMsg = "Файл переименован в «" + a.received[i].Name + "»"
                logLevel = "info"
            } else {
                logMsg = "Не удалось переименовать файл: " + err.Error()
                logLevel = "err"
            }
            break
        }
    }
    a.mu.Unlock()

    if logMsg != "" {
        a.log(logMsg, logLevel)
    }
    return a.GetState()
}

func (a *App) DeleteReceivedFile(id string, fromDisk bool) AppState {
    var logMsg, logLevel string

    a.mu.Lock()
    next := make([]ReceivedFile, 0, len(a.received))
    for _, r := range a.received {
        if r.ID == id {
            if fromDisk {
                if err := os.Remove(r.Path); err != nil {
                    logMsg = "Не удалось удалить с диска: " + err.Error()
                    logLevel = "err"
                } else {
                    logMsg = "Файл удалён с диска: " + r.Name
                    logLevel = "warn"
                }
            }
            continue
        }
        next = append(next, r)
    }
    a.received = next
    a.mu.Unlock()

    if logMsg != "" {
        a.log(logMsg, logLevel)
    }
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
    if len(a.messages) > 50 {
        a.messages = a.messages[len(a.messages)-50:]
    }
    a.mu.Unlock()

    a.log("Сообщение отправлено на телефон", "info")
    a.notifyMobileSubscribers()
    return a.GetState()
}

func (a *App) ClearChat() AppState {
    a.mu.Lock()
    a.messages = nil
    a.mu.Unlock()

    a.notifyMobileSubscribers()
    return a.GetState()
}

func (a *App) ClearLogs() {
    a.mu.Lock()
    a.logs = nil
    a.mu.Unlock()
}

func (a *App) RefreshNetworks() AppState {
    nets, vpn := scanNetworks()
    a.mu.Lock()
    a.cachedNets = nets
    a.cachedVPN = vpn
    a.mu.Unlock()
    a.log("Список сетевых адаптеров обновлён", "info")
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
    a.cfg.Token = randomToken(12)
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
    nets := a.cachedNets
    vpnDetected := a.cachedVPN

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

    if targetURL != a.cachedQRURL || a.cachedQRB64 == "" {
        if pngBytes, err := qrcode.Encode(targetURL, qrcode.Medium, 300); err == nil {
            a.cachedQRURL = targetURL
            a.cachedQRB64 = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
        }
    }

    netsCopy := make([]NetOption, len(nets))
    copy(netsCopy, nets)
    sharedCopy := make([]SharedItem, len(a.shared))
    copy(sharedCopy, a.shared)
    receivedCopy := make([]ReceivedFile, len(a.received))
    copy(receivedCopy, a.received)
    msgCopy := make([]ChatMessage, len(a.messages))
    copy(msgCopy, a.messages)
    logsCopy := make([]LogEntry, len(a.logs))
    copy(logsCopy, a.logs)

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
        QRBase64:       a.cachedQRB64,
        SelectedIP:     ip,
        Port:           a.port,
        Token:          a.cfg.Token,
        RequireToken:   a.cfg.RequireToken,
        PersistToken:   a.cfg.PersistToken,
        MinimizeToTray: a.cfg.MinimizeToTray,
        SoundEnabled:   a.cfg.SoundEnabled,
        SaveDir:        a.cfg.SaveDir,
        VPNDetected:    vpnDetected,
        Networks:       netsCopy,
        Shared:         sharedCopy,
        Received:       receivedCopy,
        Messages:       msgCopy,
        Logs:           logsCopy,
        ConnectedCount: len(labels),
        ConnectedLabel: connLabel,
    }
}

func (a *App) notifyMobileSubscribers() {
    a.mu.RLock()
    for ch := range a.sseClients {
        select {
        case ch <- struct{}{}:
        default:
        }
    }
    a.mu.RUnlock()
}

func (a *App) emitStateUpdated() {
    if a.ctx == nil {
        return
    }
    runtime.EventsEmit(a.ctx, "drop:state-updated", a.GetState())
}

func (a *App) emitProgress(ev TransferProgressEvent) {
    if a.ctx == nil {
        return
    }
    runtime.EventsEmit(a.ctx, "drop:transfer-progress", ev)
}

func (a *App) emitNotify(kind, title, body string) {
    if a.ctx == nil {
        return
    }
    runtime.EventsEmit(a.ctx, "drop:notify", map[string]string{
        "kind":  kind,
        "title": title,
        "body":  body,
    })
}

func (a *App) scheduleUploadNotify(count int, lastName string) {
    a.notifyMu.Lock()
    a.notifyCount += count
    a.notifyLast = lastName
    if a.notifyTimer != nil {
        a.notifyTimer.Stop()
    }
    a.notifyTimer = time.AfterFunc(450*time.Millisecond, func() {
        a.notifyMu.Lock()
        n := a.notifyCount
        name := a.notifyLast
        a.notifyCount = 0
        a.notifyLast = ""
        a.notifyMu.Unlock()

        if n <= 0 {
            return
        }
        body := name
        if n > 1 {
            body = fmt.Sprintf("Получено файлов: %d (последний: %s)", n, name)
        }
        a.emitNotify("file", "Файлы получены с телефона", body)
        a.mu.RLock()
        tray := a.tray
        a.mu.RUnlock()
        if tray != nil {
            tray.ShowNotification("TetraDrop", body)
        }
    })
    a.notifyMu.Unlock()
}

func (a *App) log(msg, level string) {
    entry := LogEntry{
        Time:  time.Now().Format("15:04:05"),
        Text:  msg,
        Level: level,
    }
    a.mu.Lock()
    a.logs = append(a.logs, entry)
    if len(a.logs) > 200 {
        a.logs = a.logs[len(a.logs)-200:]
    }
    a.mu.Unlock()

    if a.ctx != nil {
        runtime.EventsEmit(a.ctx, "drop:log", map[string]string{
            "time":  entry.Time,
            "text":  entry.Text,
            "level": entry.Level,
        })
    }
}