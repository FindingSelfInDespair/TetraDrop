package main

import (
    "archive/zip"
    "crypto/rand"
    "crypto/subtle"
    "encoding/base64"
    "errors"
    "fmt"
    "io"
    "io/fs"
    "net"
    "os"
    "path/filepath"
    "sort"
    "strings"
)

func randomToken(nBytes int) string {
    if nBytes <= 0 {
        nBytes = 8
    }
    b := make([]byte, nBytes)
    _, _ = rand.Read(b)
    return base64.RawURLEncoding.EncodeToString(b)
}

func constantTimeEqual(a, b string) bool {
    return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var reservedWinNames = map[string]bool{
    "CON": true, "PRN": true, "AUX": true, "NUL": true,
    "COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
    "COM6": true, "COM7": true, "COM8": true, "COM9": true,
    "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
    "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func sanitizeFilename(name string) string {
    norm := strings.ReplaceAll(name, "\\", "/")
    if idx := strings.LastIndex(norm, "/"); idx >= 0 {
        norm = norm[idx+1:]
    }

    var b strings.Builder
    b.Grow(len(norm))
    for _, r := range norm {
        if r < 32 || r == 127 {
            continue
        }
        switch r {
        case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
            b.WriteByte('_')
        default:
            b.WriteRune(r)
        }
    }

    clean := strings.TrimSpace(b.String())
    clean = strings.TrimRight(clean, ". ")
    if clean == "" || clean == "." || clean == ".." {
        return "file"
    }

    stem := clean
    if dot := strings.IndexByte(clean, '.'); dot >= 0 {
        stem = clean[:dot]
    }
    if reservedWinNames[strings.ToUpper(stem)] {
        clean = "_" + clean
    }
    return clean
}

func createUniqueFile(dir, name string) (*os.File, string, error) {
    if err := os.MkdirAll(dir, 0755); err != nil {
        return nil, "", err
    }
    ext := filepath.Ext(name)
    stem := strings.TrimSuffix(name, ext)
    for i := 0; i < 10000; i++ {
        candName := name
        if i > 0 {
            candName = fmt.Sprintf("%s_%d%s", stem, i, ext)
        }
        full := filepath.Join(dir, candName)
        f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
        if err == nil {
            return f, full, nil
        }
        if !errors.Is(err, os.ErrExist) {
            return nil, "", err
        }
    }
    return nil, "", fmt.Errorf("не удалось подобрать уникальное имя файла")
}

func uniqueFilePath(dir, name string) string {
    full := filepath.Join(dir, name)
    if _, err := os.Stat(full); os.IsNotExist(err) {
        return full
    }
    ext := filepath.Ext(name)
    stem := strings.TrimSuffix(name, ext)
    for i := 1; i < 10000; i++ {
        cand := filepath.Join(dir, fmt.Sprintf("%s_%d%s", stem, i, ext))
        if _, err := os.Stat(cand); os.IsNotExist(err) {
            return cand
        }
    }
    return full
}

func shouldDeflateInZip(path string) bool {
    switch strings.ToLower(filepath.Ext(path)) {
    case ".txt", ".md", ".log", ".json", ".csv", ".xml", ".ini", ".yaml", ".yml",
        ".py", ".go", ".js", ".ts", ".html", ".css", ".bat", ".ps1", ".sql", ".svg",
        ".doc", ".xls", ".bmp", ".wav":
        return true
    default:
        return false
    }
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
    if shouldDeflateInZip(filePath) {
        hdr.Method = zip.Deflate
    } else {
        hdr.Method = zip.Store
    }

    w, err := zw.CreateHeader(hdr)
    if err != nil {
        return err
    }
    buf := make([]byte, 128*1024)
    _, err = io.CopyBuffer(w, f, buf)
    return err
}

func addDirToZip(zw *zip.Writer, rootDir, baseName string) error {
    return filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
        if walkErr != nil {
            return nil
        }
        if d.Type()&fs.ModeSymlink != 0 {
            return nil
        }
        rel, err := filepath.Rel(rootDir, path)
        if err != nil || rel == "." {
            return nil
        }
        zipRel := filepath.ToSlash(filepath.Join(baseName, rel))
        if d.IsDir() {
            info, err := d.Info()
            if err != nil {
                return nil
            }
            hdr, err := zip.FileInfoHeader(info)
            if err != nil {
                return nil
            }
            hdr.Name = strings.TrimSuffix(zipRel, "/") + "/"
            _, _ = zw.CreateHeader(hdr)
            return nil
        }
        return addFileToZip(zw, path, zipRel)
    })
}

func calcDirStats(root string) (int64, int) {
    var total int64
    var count int
    _ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
        if err == nil && !d.IsDir() && d.Type()&fs.ModeSymlink == 0 {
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
        pi, pj := networkScore(list[i]), networkScore(list[j])
        if pi != pj {
            return pi < pj
        }
        return list[i].Name < list[j].Name
    })

    return list, vpnActive
}

func networkScore(n NetOption) int {
    score := 0
    if n.IsVirtual {
        score += 100
    }
    low := strings.ToLower(n.Name)
    switch {
    case strings.Contains(low, "wi-fi") || strings.Contains(low, "wifi") || strings.Contains(low, "wlan") || strings.Contains(low, "беспровод"):
        score += 0
    case strings.Contains(low, "ethernet"):
        score += 5
    default:
        score += 15
    }
    switch {
    case strings.HasPrefix(n.IP, "192.168."):
        score += 0
    case strings.HasPrefix(n.IP, "172."):
        score += 1
    case strings.HasPrefix(n.IP, "10."):
        score += 2
    default:
        score += 3
    }
    return score
}

func isVPNName(name string) bool {
    low := strings.ToLower(name)
    keys := []string{
        "tun", "tap", "wireguard", "amnezia", "wintun", "sing-box", "singbox",
        "clash", "mihomo", "xray", "v2ray", "nekoray", "nekobox", "hiddify",
        "outline", "openvpn", "proton", "nord", "mullvad", "warp", "cloudflare",
    }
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
    keys := []string{
        "vethernet", "vmware", "virtualbox", "wsl", "hyper-v", "radmin",
        "zerotier", "tailscale", "hamachi", "bluetooth", "npcap", "docker", "virtual",
    }
    for _, k := range keys {
        if strings.Contains(low, k) {
            return true
        }
    }
    return false
}