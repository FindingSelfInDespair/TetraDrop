package main

import (
    "bytes"
    "fmt"
    "image"
    _ "image/gif"
    "image/jpeg"
    "image/png"
    "net/http"
    "net/url"
    "os"
    "path/filepath"
    "strings"
    "sync"
)

type thumbEntry struct {
    stamp string
    ctype string
    data  []byte
}

type thumbCache struct {
    mu    sync.RWMutex
    items map[string]thumbEntry
    order []string
}

func newThumbCache() *thumbCache {
    return &thumbCache{
        items: make(map[string]thumbEntry),
    }
}

func (c *thumbCache) get(key, stamp string) (thumbEntry, bool) {
    c.mu.RLock()
    defer c.mu.RUnlock()
    ent, ok := c.items[key]
    if !ok || ent.stamp != stamp {
        return thumbEntry{}, false
    }
    return ent, true
}

func (c *thumbCache) set(key string, ent thumbEntry) {
    c.mu.Lock()
    defer c.mu.Unlock()
    if _, exists := c.items[key]; !exists {
        if len(c.order) >= 120 {
            oldest := c.order[0]
            c.order = c.order[1:]
            delete(c.items, oldest)
        }
        c.order = append(c.order, key)
    }
    c.items[key] = ent
}

func setMediaContentType(w http.ResponseWriter, ext string) {
    switch ext {
    case ".jpg", ".jpeg":
        w.Header().Set("Content-Type", "image/jpeg")
    case ".png":
        w.Header().Set("Content-Type", "image/png")
    case ".gif":
        w.Header().Set("Content-Type", "image/gif")
    case ".webp":
        w.Header().Set("Content-Type", "image/webp")
    case ".bmp":
        w.Header().Set("Content-Type", "image/bmp")
    case ".ico":
        w.Header().Set("Content-Type", "image/x-icon")
    case ".svg":
        w.Header().Set("Content-Type", "image/svg+xml")
        w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
    case ".mp4", ".m4v":
        w.Header().Set("Content-Type", "video/mp4")
    case ".webm":
        w.Header().Set("Content-Type", "video/webm")
    case ".mov":
        w.Header().Set("Content-Type", "video/quicktime")
    case ".mkv":
        w.Header().Set("Content-Type", "video/x-matroska")
    case ".avi":
        w.Header().Set("Content-Type", "video/x-msvideo")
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
    case ".aac":
        w.Header().Set("Content-Type", "audio/aac")
    case ".txt", ".md", ".log", ".json", ".csv", ".xml", ".ini", ".yaml", ".yml",
        ".py", ".go", ".js", ".ts", ".css", ".html", ".bat", ".ps1", ".sql":
        w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    }
}

func serveInlineMedia(w http.ResponseWriter, r *http.Request, path string) {
    ext := strings.ToLower(filepath.Ext(path))
    setMediaContentType(w, ext)
    w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename*=UTF-8''%s", url.PathEscape(filepath.Base(path))))
    http.ServeFile(w, r, path)
}

func (a *App) serveThumbnail(w http.ResponseWriter, r *http.Request, path string) {
    info, err := os.Stat(path)
    if err != nil {
        http.NotFound(w, r)
        return
    }

    ext := strings.ToLower(filepath.Ext(path))
    if info.Size() <= 48*1024 || (ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".gif") {
        w.Header().Set("Cache-Control", "private, max-age=300")
        serveInlineMedia(w, r, path)
        return
    }

    stamp := fmt.Sprintf("%d:%d", info.Size(), info.ModTime().UnixNano())
    if ent, ok := a.thumbs.get(path, stamp); ok {
        w.Header().Set("Content-Type", ent.ctype)
        w.Header().Set("Cache-Control", "private, max-age=300")
        _, _ = w.Write(ent.data)
        return
    }

    f, err := os.Open(path)
    if err != nil {
        http.NotFound(w, r)
        return
    }
    src, _, decErr := image.Decode(f)
    _ = f.Close()
    if decErr != nil {
        serveInlineMedia(w, r, path)
        return
    }

    scaled := downscaleImage(src, 160)
    var buf bytes.Buffer
    ctype := "image/jpeg"
    if ext == ".png" || ext == ".gif" {
        ctype = "image/png"
        if err := png.Encode(&buf, scaled); err != nil {
            serveInlineMedia(w, r, path)
            return
        }
    } else {
        if err := jpeg.Encode(&buf, scaled, &jpeg.Options{Quality: 80}); err != nil {
            serveInlineMedia(w, r, path)
            return
        }
    }

    data := buf.Bytes()
    a.thumbs.set(path, thumbEntry{stamp: stamp, ctype: ctype, data: data})
    w.Header().Set("Content-Type", ctype)
    w.Header().Set("Cache-Control", "private, max-age=300")
    _, _ = w.Write(data)
}

func downscaleImage(src image.Image, maxDim int) *image.RGBA {
    b := src.Bounds()
    sw, sh := b.Dx(), b.Dy()
    if sw <= 0 || sh <= 0 {
        return image.NewRGBA(image.Rect(0, 0, 1, 1))
    }
    nw, nh := sw, sh
    if sw > maxDim || sh > maxDim {
        if sw >= sh {
            nw = maxDim
            nh = sh * maxDim / sw
        } else {
            nh = maxDim
            nw = sw * maxDim / sh
        }
    }
    if nw < 1 {
        nw = 1
    }
    if nh < 1 {
        nh = 1
    }

    dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
    for y := 0; y < nh; y++ {
        sy := b.Min.Y + (y*sh)/nh
        for x := 0; x < nw; x++ {
            sx := b.Min.X + (x*sw)/nw
            dst.Set(x, y, src.At(sx, sy))
        }
    }
    return dst
}