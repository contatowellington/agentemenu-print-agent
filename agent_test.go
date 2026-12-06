//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"1.7.1", "1.7.0", true}, {"1.7.0", "1.7.0", false}, {"1.10.0", "1.9.9", true}, {"1.6.0", "1.7.0", false}, {"2", "1.9.9", true}}
	for _, c := range cases {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%s,%s)=%v", c.a, c.b, got)
		}
	}
}

func TestMigrateEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"https://gustamenu.com.br/api/print_jobs.php":  defaultEndpoint,
		"https://borapede.com.br/api/print_jobs.php":   defaultEndpoint,
		"":                                             defaultEndpoint,
		"https://agentemenu.com.br/api/print_jobs.php": defaultEndpoint,
		"http://127.0.0.1:1/x":                         "http://127.0.0.1:1/x",
	} {
		if got := migrateEndpoint(in); got != want {
			t.Errorf("migrateEndpoint(%q)=%q", in, got)
		}
	}
}

func TestValidUpdate(t *testing.T) {
	ok := &UpdateInfo{Versao: "9.0.0", URL: "https://github.com/contatowellington/agentemenu-print-agent/releases/download/v9/a.exe", SHA256: string(make([]byte, 0)) + "0000000000000000000000000000000000000000000000000000000000000000"}
	if !validUpdate(ok) {
		t.Fatal("deveria aceitar")
	}
	bad := *ok
	bad.URL = "https://exemplo.com/a.exe"
	if validUpdate(&bad) {
		t.Fatal("não deveria aceitar URL fora do GitHub do dono")
	}
	old := *ok
	old.Versao = appVersion
	if validUpdate(&old) {
		t.Fatal("não deveria aceitar a mesma versão")
	}
}

func TestDownloadChecksSHA(t *testing.T) {
	body := []byte("conteudo do exe")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(body) }))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "a.exe")
	sum := sha256.Sum256(body)
	if err := download(srv.URL, dst, hex.EncodeToString(sum[:])); err != nil {
		t.Fatalf("download certo falhou: %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != string(body) {
		t.Fatal("conteúdo diferente")
	}
	if err := download(srv.URL, dst, "ff"+hex.EncodeToString(sum[1:])); err == nil {
		t.Fatal("SHA errado deveria falhar")
	}
}
