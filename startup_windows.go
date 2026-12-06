//go:build windows

package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
)

const (
	errorAlreadyExists = syscall.Errno(183)
	runKey             = `Software\Microsoft\Windows\CurrentVersion\Run`
	runValue           = "AgenteMenuPrintAgent"
	legacyRunValue     = "GustaMenuPrintAgent"
	uninstallKey       = `Software\Microsoft\Windows\CurrentVersion\Uninstall\AgenteMenuPrintAgent`
	exeName            = "AgenteMenu.PrintAgent.exe"
	legacyExeName      = "GustaMenu.PrintAgent.exe"
)

var singleInstanceHandle uintptr

func tryMutex(name string) (uintptr, bool) {
	n, _ := syscall.UTF16PtrFromString(name)
	h, _, lastErr := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(n)))
	if h == 0 {
		return 0, true
	}
	if lastErr == errorAlreadyExists {
		syscall.CloseHandle(syscall.Handle(h))
		return 0, false
	}
	return h, true
}

// acquireSingleInstance garante uma única instância. Depois de uma
// atualização, a versão nova espera a antiga fechar (até 15 s).
func acquireSingleInstance(waitForOld bool) bool {
	deadline := time.Now().Add(15 * time.Second)
	for {
		if h, ok := tryMutex(`Global\AgenteMenuPrintAgent`); ok {
			singleInstanceHandle = h
			return true
		}
		if !waitForOld || time.Now().After(deadline) {
			return false
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// installDir: pasta do usuário — instalar e atualizar não pede administrador.
func installDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = userConfigBase()
	}
	return filepath.Join(base, "AgenteMenu", "PrintAgent")
}

func installedExe() string { return filepath.Join(installDir(), exeName) }

func samePath(a, b string) bool {
	ca, _ := filepath.Abs(a)
	cb, _ := filepath.Abs(b)
	return strings.EqualFold(filepath.Clean(ca), filepath.Clean(cb))
}

func hiddenCmd(name string, args ...string) *exec.Cmd {
	c := exec.Command(name, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return c
}

// stopOtherInstances fecha outras cópias do assistente (inclusive a antiga
// GustaMenu 1.6, que imprimiria em dobro) e tira a antiga do início do Windows.
func stopOtherInstances() {
	pid := os.Getpid()
	for _, name := range []string{exeName, legacyExeName} {
		_ = hiddenCmd("taskkill", "/F", "/IM", name, "/FI", "PID ne "+itoa(pid)).Run()
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		_ = k.DeleteValue(legacyRunValue)
		k.Close()
	}
}

// ensureInstalled: ao abrir o arquivo baixado (ex.: em Downloads), copia-se
// para a pasta do usuário, cria atalho no menu Iniciar e registro em
// "Aplicativos instalados", e reabre de lá. Retorna true se este processo
// deve encerrar (a cópia instalada assumiu).
func ensureInstalled() bool {
	self, err := os.Executable()
	if err != nil || samePath(self, installedExe()) {
		return false
	}
	stopOtherInstances()
	if err := os.MkdirAll(installDir(), 0755); err != nil {
		log.Printf("[install] mkdir: %v", err)
		return false
	}
	var copyErr error
	for i := 0; i < 6; i++ {
		if copyErr = copyFile(self, installedExe()); copyErr == nil {
			break
		}
		time.Sleep(700 * time.Millisecond)
	}
	if copyErr != nil {
		log.Printf("[install] copiar: %v — seguindo daqui mesmo", copyErr)
		return false
	}
	registerInstall()
	if err := exec.Command(installedExe(), "--instalado").Start(); err != nil {
		log.Printf("[install] abrir cópia instalada: %v", err)
		return false
	}
	log.Printf("[install] instalado em %s", installDir())
	return true
}

func registerInstall() {
	cfg, _ := loadConfig()
	setStartWithWindows(cfg.StartWithWindows)
	createShortcut()
	ensureDesktopShortcut()
	if k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("DisplayName", "AgenteMenu — Assistente de Impressão")
		_ = k.SetStringValue("DisplayVersion", appVersion)
		_ = k.SetStringValue("Publisher", "AgenteMenu (Grupo GustaMenu)")
		_ = k.SetStringValue("DisplayIcon", installedExe())
		_ = k.SetStringValue("InstallLocation", installDir())
		_ = k.SetStringValue("UninstallString", `"`+installedExe()+`" --desinstalar`)
		_ = k.SetDWordValue("NoModify", 1)
		_ = k.SetDWordValue("NoRepair", 1)
		k.Close()
	}
}

func shortcutPath() string {
	return filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`, "AgenteMenu Impressão.lnk")
}

// desktopShortcutPath: área de trabalho real do usuário (inclusive quando o OneDrive a redireciona).
func desktopShortcutPath() string {
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Desktop, 0)
	if err != nil || dir == "" {
		dir = filepath.Join(os.Getenv("USERPROFILE"), "Desktop")
	}
	return filepath.Join(dir, "AgenteMenu Impressão.lnk")
}

// createShortcut cria o atalho do menu Iniciar (via WScript.Shell, sem janela).
func createShortcut() {
	makeShortcut(shortcutPath())
}

func makeShortcut(lnk string) bool {
	ps := `$s=(New-Object -ComObject WScript.Shell).CreateShortcut($env:AM_LNK);$s.TargetPath=$env:AM_EXE;$s.WorkingDirectory=$env:AM_DIR;$s.IconLocation=$env:AM_EXE+',0';$s.Description='AgenteMenu - Assistente de Impressao';$s.Save()`
	c := hiddenCmd("powershell", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", ps)
	c.Env = append(os.Environ(), "AM_LNK="+lnk, "AM_EXE="+installedExe(), "AM_DIR="+installDir())
	if err := c.Run(); err != nil {
		log.Printf("[install] atalho %s: %v", lnk, err)
		return false
	}
	return true
}

// ensureDesktopShortcut põe o ícone na área de trabalho uma única vez (marca no registro);
// se o lojista apagar o ícone, o assistente respeita e não recria.
func ensureDesktopShortcut() {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if v, _, err := k.GetIntegerValue("AtalhoAreaDeTrabalho"); err == nil && v == 1 {
		return
	}
	if makeShortcut(desktopShortcutPath()) {
		_ = k.SetDWordValue("AtalhoAreaDeTrabalho", 1)
		log.Printf("[install] ícone criado na área de trabalho")
	}
}

// refreshInstall roda a cada abertura da cópia instalada: versão em "Aplicativos instalados"
// e ícone da área de trabalho para quem atualizou de uma versão anterior.
func refreshInstall() {
	self, err := os.Executable()
	if err != nil || !samePath(self, installedExe()) {
		return
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE); err == nil {
		_ = k.SetStringValue("DisplayVersion", appVersion)
		k.Close()
	}
	ensureDesktopShortcut()
}

// uninstall remove início automático, atalho e registro; apaga a pasta ao sair.
func uninstall() {
	stopOtherInstances()
	setStartWithWindows(false)
	_ = os.Remove(shortcutPath())
	_ = os.Remove(desktopShortcutPath())
	_ = registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
	_ = hiddenCmd("cmd", "/C", "timeout /T 3 /NOBREAK >NUL & rmdir /S /Q \""+installDir()+"\"").Start()
}

// setStartWithWindows liga/desliga a abertura junto com o Windows.
func setStartWithWindows(enable bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	if !enable {
		_ = k.DeleteValue(runValue)
		return
	}
	exe := installedExe()
	if _, err := os.Stat(exe); err != nil {
		exe, _ = os.Executable()
	}
	_ = k.SetStringValue(runValue, `"`+exe+`"`)
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0755); err != nil {
		return err
	}
	// Um .exe em uso não pode ser apagado, mas pode ser renomeado.
	_ = os.Remove(dst + ".old")
	_ = os.Rename(dst, dst+".old")
	return os.Rename(tmp, dst)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
