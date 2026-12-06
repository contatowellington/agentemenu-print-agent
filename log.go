package main

import (
	"log"
	"os"
	"path/filepath"
)

// logFilePath retorna o caminho do arquivo de log.
func logFilePath() string {
	return filepath.Join(configDir(), "agent.log")
}

// setupLog grava o log em arquivo (app GUI não tem console). Acima de 2 MB o
// log anterior vira agent.log.1, para não crescer sem limite.
func setupLog() {
	_ = os.MkdirAll(configDir(), 0755)
	if st, err := os.Stat(logFilePath()); err == nil && st.Size() > 2<<20 {
		_ = os.Remove(logFilePath() + ".1")
		_ = os.Rename(logFilePath(), logFilePath()+".1")
	}
	f, err := os.OpenFile(logFilePath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return
	}
	log.SetOutput(f)
	log.SetFlags(log.LstdFlags)
	log.Printf("==== %s %s iniciando ====", appName, appVersion)
}
