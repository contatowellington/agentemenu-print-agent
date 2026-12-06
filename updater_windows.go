//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Atualização automática: o servidor informa a versão publicada (URL do
// GitHub + SHA-256). O assistente baixa sozinho, confere o SHA-256 e troca o
// próprio .exe. Arquivo baixado pelo próprio programa não recebe a "marca da
// internet", então o aviso azul do Windows não aparece na atualização.

var (
	updMu      sync.Mutex
	updBusy    bool
	updTriedAt = map[string]time.Time{}
)

// newerVersion: "1.7.1" > "1.7.0"?
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func validUpdate(u *UpdateInfo) bool {
	if u == nil || len(u.SHA256) != 64 || !newerVersion(u.Versao, appVersion) {
		return false
	}
	return strings.HasPrefix(u.URL, "https://github.com/contatowellington/")
}

// maybeUpdate roda em goroutine; onReady é chamado quando o novo .exe já está
// no lugar (o app deve abrir a versão nova e fechar esta).
func maybeUpdate(u *UpdateInfo, onReady func(), notify func(string)) {
	cfg, _ := loadConfig()
	if cfg.NoAutoUpdate || !validUpdate(u) {
		return
	}
	self, err := os.Executable()
	if err != nil || !samePath(self, installedExe()) {
		return // só atualiza a cópia instalada
	}
	updMu.Lock()
	if updBusy || time.Since(updTriedAt[u.Versao]) < time.Hour {
		updMu.Unlock()
		return
	}
	updBusy = true
	updTriedAt[u.Versao] = time.Now()
	updMu.Unlock()
	defer func() {
		updMu.Lock()
		updBusy = false
		updMu.Unlock()
	}()

	log.Printf("[update] baixando %s", u.Versao)
	notify("Baixando a versão " + u.Versao + "…")
	tmp := self + ".new"
	if err := download(u.URL, tmp, u.SHA256); err != nil {
		_ = os.Remove(tmp)
		log.Printf("[update] falhou: %v", err)
		notify("Atualização adiada: " + err.Error())
		return
	}
	_ = os.Remove(self + ".old")
	if err := os.Rename(self, self+".old"); err != nil {
		_ = os.Remove(tmp)
		log.Printf("[update] renomear atual: %v", err)
		return
	}
	if err := os.Rename(tmp, self); err != nil {
		_ = os.Rename(self+".old", self)
		log.Printf("[update] colocar novo: %v", err)
		return
	}
	log.Printf("[update] versão %s pronta — reiniciando", u.Versao)
	if err := exec.Command(self, "--atualizado").Start(); err != nil {
		_ = os.Rename(self, tmp)
		_ = os.Rename(self+".old", self)
		log.Printf("[update] abrir nova: %v", err)
		return
	}
	onReady()
}

func download(url, dst, wantSHA string) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("sem conexão")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download respondeu %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 60<<20))
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, wantSHA) {
		return fmt.Errorf("arquivo não confere (SHA-256)")
	}
	return nil
}

// cleanupOldUpdate apaga o .exe antigo deixado pela última atualização.
func cleanupOldUpdate() {
	if self, err := os.Executable(); err == nil {
		go func() {
			time.Sleep(5 * time.Second)
			_ = os.Remove(self + ".old")
			_ = os.Remove(self + ".new")
		}()
	}
}
