//go:build windows

package main

import (
	"os"

	"github.com/lxn/walk"
)

// Versão do Assistente de Impressão AgenteMenu.
const appVersion = "1.7.3"

func hasArg(a string) bool {
	for _, x := range os.Args[1:] {
		if x == a {
			return true
		}
	}
	return false
}

func main() {
	setupLog()

	if hasArg("--desinstalar") {
		uninstall()
		walk.MsgBox(nil, appName, "O Assistente de Impressão AgenteMenu foi removido deste computador.", walk.MsgBoxIconInformation)
		return
	}

	dev := os.Getenv("AGENTEMENU_DEV") == "1" // testes: não instala nem mexe no Windows
	if !dev {
		migrateLegacyConfig()
	}

	// Aberto a partir do arquivo baixado: instala na pasta do usuário e reabre de lá.
	if !dev && !hasArg("--atualizado") && !hasArg("--instalado") && ensureInstalled() {
		return
	}

	if !acquireSingleInstance(hasArg("--atualizado") || hasArg("--instalado")) {
		walk.MsgBox(nil, appName,
			"O Assistente de Impressão AgenteMenu já está aberto.\nA barra fica no canto da tela; se estiver escondida, clique no ícone da Dora perto do relógio.",
			walk.MsgBoxIconInformation)
		return
	}
	cleanupOldUpdate()
	if !dev {
		// 1.7.2: quem veio pela atualização automática também ganha o ícone na área de trabalho
		// (uma vez só: se o lojista apagar, não volta) e a versão certa em "Aplicativos instalados".
		go refreshInstall()
	}
	runApp()
}
