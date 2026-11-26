package main

import (
    "archive/zip"
    "encoding/json"
    "fmt"
    "io"
    "net"
    "net/http"
    "net/url"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "time"

    "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) startHTTPServer() {
    mux := http.NewServeMux()
    mux.HandleFunc("/", a.withAuth(a.handleIndex))
    mux.HandleFunc("/api/state", a.withAuth(a.handleAPIState))
    mux.HandleFunc("/api/events", a.withAuth(a.handleAPIEvents))
    mux.HandleFunc("/api/upload", a.withAuth(a.handleAPIUpload))
    mux.HandleFunc("/api/download", a.withAuth(a.handleAPIDownload))
    mux.HandleFunc("/api/download-all", a.withAuth(a.handleAPIDownloadAll))
    mux.HandleFunc("/api/stream", a.withAuth(a.handleAPIStream))
    mux.HandleFunc("/api/preview", a.withAuth(a.handleAPIPreview))
    mux.HandleFunc("/api/thumb", a.withAuth(a.handleAPIThumb))
    mux.HandleFunc("/api/text", a.withAuth(a.handleAPIText))
    mux.HandleFunc("/local/media", a.handleLocalMedia)
    mux.HandleFunc("/local/thumb", a.handleLocalThumb)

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

    a.server = &http.Server{
        Handler:           mux,
        ReadHeaderTimeout: 10 * time.Second,
    }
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
            fromQuery := got != ""
            if !fromQuery {
                if c, err := r.Cookie("td_sess"); err == nil {
                    got = c.Value
                }
            }
            if !constantTimeEqual(got, validToken) {
                http.Error(w, "Доступ запрещён: неверный или устаревший QR-код", http.StatusForbidden)
                return
            }
            if fromQuery {
                http.SetCookie(w, &http.Cookie{
                    Name:     "td_sess",
                    Value:    validToken,
                    Path:     "/",
                    HttpOnly: true,
                    SameSite: http.SameSiteLaxMode,
                })
            }
        }

        a.trackClient(r)
        next(w, r)
    }
}

func extractClientIP(r *http.Request) string {
    ip, _, err := net.SplitHostPort(r.RemoteAddr)
    if err != nil {
        return r.RemoteAddr
    }
    return ip
}

func (a *App) trackClient(r *http.Request) {
    ip := extractClientIP(r)
    if ip == "127.0.0.1" || ip == "::1" {
        return
    }
    dev := parseDeviceFromUA(r.UserAgent())

    a.mu.Lock()
    _, existed := a.clients[ip]
    a.clients[ip] = ClientInfo{IP: ip, Device: dev, SeenAt: time.Now()}
    a.mu.Unlock()

    if !existed {
        a.log(fmt.Sprintf("Подключился %s (%s)", dev, ip), "ok")
        a.emitStateUpdated()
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
    sharedCopy := make([]SharedItem, len(a.shared))
    copy(sharedCopy, a.shared)
    msgCopy := make([]ChatMessage, len(a.messages))
    copy(msgCopy, a.messages)
    pcName := a.pcName
    a.mu.RUnlock()

    resp := map[string]interface{}{
        "pcName":   pcName,
        "shared":   sharedCopy,
        "messages": msgCopy,
    }

    w.Header().Set("Content-Type", "application/json; charset=utf-8")
    _ = json.NewEncoder(w).Encode(resp)
}

func (a *App) handleAPIEvents(w http.ResponseWriter, r *http.Request) {
    flusher, ok := w.(http.Flusher)
    if !ok {
        http.Error(w, "Streaming unsupported", http.StatusInternalServerError)
        return
    }

    w.Header().Set("Content-Type", "text/event-stream")
    w.Header().Set("Cache-Control", "no-cache")
    w.Header().Set("Connection", "keep-alive")
    w.Header().Set("X-Accel-Buffering", "no")

    ch := make(chan struct{}, 8)
    a.mu.Lock()
    a.sseClients[ch] = struct{}{}
    a.mu.Unlock()

    defer func() {
        a.mu.Lock()
        delete(a.sseClients, ch)
        a.mu.Unlock()
        close(ch)
    }()

    _, _ = fmt.Fprint(w, ": connected\n\n")
    flusher.Flush()

    ip := extractClientIP(r)
    dev := parseDeviceFromUA(r.UserAgent())
    pingTicker := time.NewTicker(3 * time.Second)
    defer pingTicker.Stop()

    for {
        select {
        case <-r.Context().Done():
            return
        case <-ch:
            _, _ = fmt.Fprint(w, "event: update\ndata: 1\n\n")
            flusher.Flush()
        case <-pingTicker.C:
            if ip != "127.0.0.1" && ip != "::1" {
                a.mu.Lock()
                a.clients[ip] = ClientInfo{IP: ip, Device: dev, SeenAt: time.Now()}
                a.mu.Unlock()
            }
            _, _ = fmt.Fprint(w, ": ping\n\n")
            flusher.Flush()
        }
    }
}

func (a *App) handleLocalMedia(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Access-Control-Allow-Origin", "*")
    if !constantTimeEqual(r.URL.Query().Get("k"), a.localKey) {
        http.Error(w, "Forbidden", http.StatusForbidden)
        return
    }
    path := a.findMediaPathByID(r.URL.Query().Get("id"))
    if path == "" {
        http.NotFound(w, r)
        return
    }
    serveInlineMedia(w, r, path)
}

func (a *App) handleLocalThumb(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Access-Control-Allow-Origin", "*")
    if !constantTimeEqual(r.URL.Query().Get("k"), a.localKey) {
        http.Error(w, "Forbidden", http.StatusForbidden)
        return
    }
    path := a.findMediaPathByID(r.URL.Query().Get("id"))
    if path == "" {
        http.NotFound(w, r)
        return
    }
    a.serveThumbnail(w, r, path)
}

func (a *App) handleAPIPreview(w http.ResponseWriter, r *http.Request) {
    path := a.findSharedPathByID(r.URL.Query().Get("id"), false)
    if path == "" {
        http.NotFound(w, r)
        return
    }
    serveInlineMedia(w, r, path)
}

func (a *App) handleAPIThumb(w http.ResponseWriter, r *http.Request) {
    path := a.findSharedPathByID(r.URL.Query().Get("id"), false)
    if path == "" {
        http.NotFound(w, r)
        return
    }
    a.serveThumbnail(w, r, path)
}

func (a *App) handleAPIStream(w http.ResponseWriter, r *http.Request) {
    path := a.findSharedPathByID(r.URL.Query().Get("id"), false)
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
    w        io.Writer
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
    if pw.app.ctx != nil && time.Since(pw.lastEmit) > 160*time.Millisecond {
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

type progressResponseWriter struct {
    http.ResponseWriter
    pw *progressWriter
}

func (prw *progressResponseWriter) Write(p []byte) (int, error) {
    return prw.pw.Write(p)
}

func (prw *progressResponseWriter) Flush() {
    if fl, ok := prw.ResponseWriter.(http.Flusher); ok {
        fl.Flush()
    }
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
        zipErr := addDirToZip(zw, target.Path, target.Name)
        closeErr := zw.Close()

        if zipErr != nil || closeErr != nil || r.Context().Err() != nil {
            a.emitProgress(TransferProgressEvent{Direction: "download", Percent: -1})
            return
        }
        a.emitProgress(TransferProgressEvent{Direction: "download", Percent: 100})
        return
    }

    f, err := os.Open(target.Path)
    if err != nil {
        http.NotFound(w, r)
        return
    }
    defer f.Close()

    info, err := f.Stat()
    if err != nil {
        http.NotFound(w, r)
        return
    }

    w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename*=UTF-8''%s", url.PathEscape(target.Name)))
    a.log("Телефон скачивает «"+target.Name+"»", "info")

    pw := &progressWriter{w: w, app: a, fileName: target.Name, total: info.Size(), start: time.Now(), lastEmit: time.Now()}
    prw := &progressResponseWriter{ResponseWriter: w, pw: pw}
    http.ServeContent(prw, r, target.Name, info.ModTime(), f)

    if r.Context().Err() != nil {
        a.emitProgress(TransferProgressEvent{Direction: "download", Percent: -1})
        return
    }
    a.emitProgress(TransferProgressEvent{Direction: "download", Percent: 100})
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
    var zipErr error
    for _, it := range items {
        if it.IsDir {
            zipErr = addDirToZip(zw, it.Path, it.Name)
        } else {
            zipErr = addFileToZip(zw, it.Path, it.Name)
        }
        if zipErr != nil {
            break
        }
    }
    closeErr := zw.Close()

    if zipErr != nil || closeErr != nil || r.Context().Err() != nil {
        a.emitProgress(TransferProgressEvent{Direction: "download", Percent: -1})
        return
    }
    a.emitProgress(TransferProgressEvent{Direction: "download", Percent: 100})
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

    buf := make([]byte, 256*1024)
    savedCount := 0
    var lastSavedName string
    var totalUploaded int64
    batchStart := time.Now()
    lastEmit := time.Now()

    for {
        part, err := reader.NextPart()
        if err == io.EOF {
            break
        }
        if err != nil {
            a.emitProgress(TransferProgressEvent{Direction: "upload", Percent: -1})
            http.Error(w, err.Error(), http.StatusBadRequest)
            return
        }
        if part.FileName() == "" {
            _ = part.Close()
            continue
        }

        cleanName := sanitizeFilename(part.FileName())
        outFile, dstPath, err := createUniqueFile(saveDir, cleanName)
        if err != nil {
            _ = part.Close()
            a.emitProgress(TransferProgressEvent{Direction: "upload", Percent: -1})
            http.Error(w, "Ошибка записи: "+err.Error(), http.StatusInternalServerError)
            return
        }

        var written int64
        fileStart := time.Now()

        for {
            n, readErr := part.Read(buf)
            if n > 0 {
                if _, wErr := outFile.Write(buf[:n]); wErr != nil {
                    _ = outFile.Close()
                    _ = part.Close()
                    _ = os.Remove(dstPath)
                    a.emitProgress(TransferProgressEvent{Direction: "upload", Percent: -1})
                    http.Error(w, "Ошибка диска: "+wErr.Error(), http.StatusInternalServerError)
                    return
                }
                written += int64(n)
                totalUploaded += int64(n)
                if time.Since(lastEmit) > 150*time.Millisecond {
                    lastEmit = time.Now()
                    pct := 0
                    if totalLen > 0 {
                        pct = int(float64(totalUploaded) / float64(totalLen) * 100)
                        if pct > 99 {
                            pct = 99
                        }
                    }
                    sec := time.Since(batchStart).Seconds()
                    speed := 0.0
                    if sec > 0.05 {
                        speed = float64(totalUploaded) / (1024 * 1024) / sec
                    }
                    a.emitProgress(TransferProgressEvent{
                        Direction: "upload",
                        FileName:  cleanName,
                        Percent:   pct,
                        Bytes:     totalUploaded,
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
                a.emitProgress(TransferProgressEvent{Direction: "upload", Percent: -1})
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

        sec := time.Since(fileStart).Seconds()
        speed := 0.0
        if sec > 0 {
            speed = float64(written) / (1024 * 1024) / sec
        }
        a.log(fmt.Sprintf("Получен файл «%s» (%.2f МБ, %.1f МБ/с)", rec.Name, float64(written)/(1024*1024), speed), "ok")
    }

    a.emitProgress(TransferProgressEvent{Direction: "upload", Percent: 100})
    a.emitStateUpdated()
    if savedCount > 0 {
        a.scheduleUploadNotify(savedCount, lastSavedName)
    }

    w.Header().Set("Content-Type", "application/json")
    _, _ = fmt.Fprintf(w, `{"saved":%d}`, savedCount)
}

func (a *App) handleAPIText(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
        return
    }
    r.Body = http.MaxBytesReader(w, r.Body, 128*1024)

    var payload struct {
        Text string `json:"text"`
    }
    if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
        http.Error(w, "Bad JSON", http.StatusBadRequest)
        return
    }
    txt := strings.TrimSpace(payload.Text)
    if txt == "" {
        w.WriteHeader(http.StatusOK)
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
    if len(a.messages) > 50 {
        a.messages = a.messages[len(a.messages)-50:]
    }
    a.mu.Unlock()

    a.log("Сообщение с телефона ("+dev+")", "ok")
    a.notifyMobileSubscribers()
    a.emitStateUpdated()
    a.emitNotify("chat", "Сообщение с "+dev, txt)
    w.WriteHeader(http.StatusOK)
}