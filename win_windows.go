package main

import (
    "fmt"
    "os"
    "os/exec"
    "path/filepath"
    "unsafe"

    "golang.org/x/sys/windows"
)

var (
    modShell32          = windows.NewLazySystemDLL("shell32.dll")
    procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

const (
    seeMaskNoCloseProcess = 0x00000040
    seeMaskNoAsync        = 0x00000100
)

type shellExecuteInfoW struct {
    cbSize       uint32
    fMask        uint32
    hwnd         windows.Handle
    lpVerb       *uint16
    lpFile       *uint16
    lpParameters *uint16
    lpDirectory  *uint16
    nShow        int32
    hInstApp     windows.Handle
    lpIDList     uintptr
    lpClass      *uint16
    hkeyClass    windows.Handle
    dwHotKey     uint32
    hIcon        windows.Handle
    hProcess     windows.Handle
}

func openFolderInExplorer(dir string) {
    _ = os.MkdirAll(dir, 0755)
    _ = exec.Command("explorer", dir).Start()
}

func openFileWithShell(path string) {
    if _, err := os.Stat(path); err != nil {
        return
    }
    verbPtr, _ := windows.UTF16PtrFromString("open")
    pathPtr, _ := windows.UTF16PtrFromString(path)
    _ = windows.ShellExecute(0, verbPtr, pathPtr, nil, nil, windows.SW_SHOWNORMAL)
}

func runElevatedFirewallRule(exe string) error {
    cwd := filepath.Dir(exe)
    args := fmt.Sprintf(
        `/c netsh advfirewall firewall delete rule name="TetraDrop" >nul 2>&1 & netsh advfirewall firewall delete rule name=all program="%s" >nul 2>&1 & netsh advfirewall firewall add rule name="TetraDrop" dir=in action=allow program="%s" enable=yes profile=any`,
        exe, exe,
    )

    verbPtr, _ := windows.UTF16PtrFromString("runas")
    cmdPtr, _ := windows.UTF16PtrFromString("cmd.exe")
    argsPtr, _ := windows.UTF16PtrFromString(args)
    cwdPtr, _ := windows.UTF16PtrFromString(cwd)

    sei := shellExecuteInfoW{
        cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
        fMask:        seeMaskNoCloseProcess | seeMaskNoAsync,
        lpVerb:       verbPtr,
        lpFile:       cmdPtr,
        lpParameters: argsPtr,
        lpDirectory:  cwdPtr,
        nShow:        windows.SW_HIDE,
    }

    ret, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
    if ret == 0 {
        return callErr
    }
    if sei.hProcess != 0 {
        defer windows.CloseHandle(sei.hProcess)
        waitRes, waitErr := windows.WaitForSingleObject(sei.hProcess, 60000)
        if waitErr != nil {
            return waitErr
        }
        if waitRes == uint32(windows.WAIT_TIMEOUT) {
            return fmt.Errorf("превышено время ожидания настройки брандмауэра")
        }
        var exitCode uint32
        if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
            return err
        }
        if exitCode != 0 {
            return fmt.Errorf("netsh завершился с кодом %d", exitCode)
        }
    }
    return nil
}