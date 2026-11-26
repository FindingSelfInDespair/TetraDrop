package main

import (
    "bytes"
    "image"
    "image/color"
    "image/png"
    "net/http"
    "net/http/httptest"
    "os"
    "path/filepath"
    "strings"
    "sync"
    "testing"
)

func TestRandomTokenAndConstantTime(t *testing.T) {
    t1 := randomToken(12)
    t2 := randomToken(12)
    if len(t1) < 16 {
        t.Fatalf("ожидался токен >= 16 символов, получено %d (%q)", len(t1), t1)
    }
    if strings.Contains(t1, "=") {
        t.Fatalf("токен не должен содержать '=' padding: %q", t1)
    }
    if t1 == t2 {
        t.Fatalf("токены совпали: %q", t1)
    }
    if !constantTimeEqual(t1, t1) || constantTimeEqual(t1, t2) {
        t.Fatalf("constantTimeEqual работает некорректно")
    }
}

func TestSanitizeFilename(t *testing.T) {
    cases := []struct {
        in   string
        want string
    }{
        {"../../etc/passwd", "passwd"},
        {`C:\Users\test\my&file?.txt`, "my&file_.txt"},
        {"CON.txt", "_CON.txt"},
        {"nul", "_nul"},
        {"  ..  ", "file"},
        {"photo.jpg...", "photo.jpg"},
    }
    for _, c := range cases {
        if got := sanitizeFilename(c.in); got != c.want {
            t.Errorf("sanitizeFilename(%q) = %q, want %q", c.in, got, c.want)
        }
    }
}

func TestCreateUniqueFileConcurrent(t *testing.T) {
    dir := t.TempDir()
    const n = 12
    var wg sync.WaitGroup
    paths := make(chan string, n)

    for i := 0; i < n; i++ {
        wg.Add(1)
        go func() {
            defer wg.Done()
            f, p, err := createUniqueFile(dir, "photo.jpg")
            if err != nil {
                t.Errorf("createUniqueFile error: %v", err)
                return
            }
            _ = f.Close()
            paths <- p
        }()
    }
    wg.Wait()
    close(paths)

    seen := make(map[string]bool)
    for p := range paths {
        if seen[p] {
            t.Fatalf("дублирующийся путь: %s", p)
        }
        seen[p] = true
    }
    if len(seen) != n {
        t.Fatalf("ожидалось %d файлов, создано %d", n, len(seen))
    }
}

func TestWithAuthCookieAndInvalidation(t *testing.T) {
    app := &App{
        cfg: PersistedConfig{
            RequireToken: true,
            Token:        "secret-1",
        },
        clients:    make(map[string]ClientInfo),
        sseClients: make(map[chan struct{}]struct{}),
    }
    handler := app.withAuth(func(w http.ResponseWriter, r *http.Request) {
        w.WriteHeader(http.StatusOK)
    })

    // Без токена -> 403
    req := httptest.NewRequest("GET", "/api/state", nil)
    rec := httptest.NewRecorder()
    handler(rec, req)
    if rec.Code != http.StatusForbidden {
        t.Fatalf("ожидался 403 без токена, получено %d", rec.Code)
    }

    // С токеном в query -> 200 + Set-Cookie td_sess
    req = httptest.NewRequest("GET", "/?t=secret-1", nil)
    rec = httptest.NewRecorder()
    handler(rec, req)
    if rec.Code != http.StatusOK {
        t.Fatalf("ожидался 200 с токеном, получено %d", rec.Code)
    }
    cookies := rec.Result().Cookies()
    if len(cookies) == 0 || cookies[0].Name != "td_sess" {
        t.Fatalf("ожидалась cookie td_sess")
    }

    // Последующий запрос только по cookie -> 200
    req = httptest.NewRequest("GET", "/api/state", nil)
    req.AddCookie(cookies[0])
    rec = httptest.NewRecorder()
    handler(rec, req)
    if rec.Code != http.StatusOK {
        t.Fatalf("ожидался 200 с cookie, получено %d", rec.Code)
    }

    // После сброса токена старая cookie не должна работать
    app.mu.Lock()
    app.cfg.Token = "secret-2"
    app.mu.Unlock()
    rec = httptest.NewRecorder()
    handler(rec, req)
    if rec.Code != http.StatusForbidden {
        t.Fatalf("ожидался 403 после сброса токена, получено %d", rec.Code)
    }
}

func TestDownloadRangeAndThumbnail(t *testing.T) {
    dir := t.TempDir()
    imgPath := filepath.Join(dir, "big.png")
    img := image.NewRGBA(image.Rect(0, 0, 640, 480))
    for y := 0; y < 480; y++ {
        for x := 0; x < 640; x++ {
            img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 180, A: 255})
        }
    }
    var raw bytes.Buffer
    if err := png.Encode(&raw, img); err != nil {
        t.Fatal(err)
    }
    // Раздуваем метаданные/файл > 48 КБ не нужно, если big.png уже > 48 КБ; проверим размер
    pad := bytes.Repeat([]byte{0}, 60*1024)
    content := append(raw.Bytes(), pad...)
    if err := os.WriteFile(imgPath, content, 0644); err != nil {
        t.Fatal(err)
    }

    app := &App{
        thumbs:     newThumbCache(),
        clients:    make(map[string]ClientInfo),
        sseClients: make(map[chan struct{}]struct{}),
        shared: []SharedItem{
            {ID: "img1", Name: "big.png", Path: imgPath, Size: int64(len(content)), Category: "image"},
        },
    }

    // Range запрос на скачивание
    req := httptest.NewRequest("GET", "/api/download?id=img1", nil)
    req.Header.Set("Range", "bytes=0-15")
    rec := httptest.NewRecorder()
    app.handleAPIDownload(rec, req)
    if rec.Code != http.StatusPartialContent {
        t.Fatalf("ожидался 206 Partial Content, получено %d", rec.Code)
    }
    if rec.Body.Len() != 16 {
        t.Fatalf("ожидалось 16 байт по Range, получено %d", rec.Body.Len())
    }

    // Запрос миниатюры
    reqThumb := httptest.NewRequest("GET", "/api/thumb?id=img1", nil)
    recThumb := httptest.NewRecorder()
    app.handleAPIThumb(recThumb, reqThumb)
    if recThumb.Code != http.StatusOK {
        t.Fatalf("ожидался 200 для thumb, получено %d", recThumb.Code)
    }
    dec, _, err := image.Decode(recThumb.Body)
    if err != nil {
        t.Fatalf("миниатюра не декодируется как картинка: %v", err)
    }
    if dec.Bounds().Dx() != 160 || dec.Bounds().Dy() != 120 {
        t.Fatalf("ожидался размер миниатюры 160x120, получено %dx%d", dec.Bounds().Dx(), dec.Bounds().Dy())
    }
}