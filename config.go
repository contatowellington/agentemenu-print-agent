package main

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Marca e endereços do Assistente de Impressão AgenteMenu (serviço do Grupo GustaMenu).
const (
	appName         = "AgenteMenu"
	appTitle        = "Assistente de Impressão AgenteMenu"
	defaultEndpoint = "https://agentemenu.com.br/api/print_jobs.php"
)

// Config armazena as configurações do assistente de impressão.
type Config struct {
	APIEndpoint      string `json:"api_endpoint"`
	DeviceToken      string `json:"device_token"`
	Printer          string `json:"printer_name"`
	PollSeconds      int    `json:"poll_seconds"`
	StartWithWindows bool   `json:"start_with_windows"`
	// Alarme sonoro + visual ao chegar pedido novo.
	AlarmEnabled bool `json:"alarm_enabled"`
	// Duração máxima do alarme de teste/legado, em segundos.
	AlarmSeconds int `json:"alarm_seconds"`
	// Posição da barra na tela (pixels). Zero = canto superior direito.
	BarX   int  `json:"bar_x,omitempty"`
	BarY   int  `json:"bar_y,omitempty"`
	BarSet bool `json:"bar_set,omitempty"`
	// Atualização automática (padrão ligada).
	NoAutoUpdate bool `json:"no_auto_update,omitempty"`
}

// IsValid retorna true se os campos obrigatórios estão preenchidos.
func (c Config) IsValid() bool {
	return c.DeviceToken != "" && c.APIEndpoint != ""
}

// NormalizedPollSeconds retorna o intervalo de polling em segundos (mín 3, máx 60).
func (c Config) NormalizedPollSeconds() int {
	if c.PollSeconds < 3 {
		return 5
	}
	if c.PollSeconds > 60 {
		return 60
	}
	return c.PollSeconds
}

// NormalizedAlarmSeconds retorna a duração do alarme (mín 5, máx 600 segundos).
func (c Config) NormalizedAlarmSeconds() int {
	if c.AlarmSeconds < 5 {
		return 60
	}
	if c.AlarmSeconds > 600 {
		return 600
	}
	return c.AlarmSeconds
}

func userConfigBase() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return dir
}

// configDir retorna o diretório de configuração do assistente.
func configDir() string {
	if d := os.Getenv("AGENTEMENU_CONFIG_DIR"); d != "" { // só para testes
		return d
	}
	return filepath.Join(userConfigBase(), "AgenteMenu", "PrintAgent")
}

// legacyConfigDir é a pasta das versões até 1.6 (marca GustaMenu).
func legacyConfigDir() string {
	return filepath.Join(userConfigBase(), "GustaMenu", "PrintAgent")
}

// configPath retorna o caminho completo do arquivo de configuração.
func configPath() string {
	return filepath.Join(configDir(), "settings.json")
}

// defaultConfig retorna a configuração padrão.
func defaultConfig() Config {
	return Config{
		APIEndpoint:      defaultEndpoint,
		PollSeconds:      5,
		StartWithWindows: true,
		AlarmEnabled:     true,
		AlarmSeconds:     60,
	}
}

// migrateLegacyConfig copia o settings.json da pasta antiga (GustaMenu) para a
// nova (AgenteMenu) na primeira execução da 1.7 — a loja não precisa colar o
// código de novo nem escolher a impressora outra vez.
func migrateLegacyConfig() {
	if _, err := os.Stat(configPath()); err == nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(legacyConfigDir(), "settings.json"))
	if err != nil {
		return
	}
	if err := os.MkdirAll(configDir(), 0755); err != nil {
		return
	}
	if err := os.WriteFile(configPath(), data, 0600); err == nil {
		log.Printf("[config] configuração migrada da pasta GustaMenu")
	}
}

// migrateEndpoint troca os domínios antigos (borapede.com.br, gustamenu.com.br)
// pelo agentemenu.com.br — o mesmo cadastro de dispositivos vale nos dois.
func migrateEndpoint(ep string) string {
	l := strings.ToLower(ep)
	if ep == "" || strings.Contains(l, "borapede.com.br") || strings.Contains(l, "gustamenu.com.br") {
		return defaultEndpoint
	}
	return ep
}

// loadConfig lê a configuração do disco. Se não existir, retorna os defaults.
func loadConfig() (Config, error) {
	cfg := defaultConfig()

	data, err := os.ReadFile(configPath())
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("ler config: %w", err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return defaultConfig(), fmt.Errorf("config inválida: %w", err)
	}

	cfg.APIEndpoint = migrateEndpoint(cfg.APIEndpoint)
	if cfg.AlarmSeconds == 0 {
		cfg.AlarmSeconds = defaultConfig().AlarmSeconds
	}
	return cfg, nil
}

// saveConfig persiste a configuração no disco.
func saveConfig(cfg Config) error {
	if err := os.MkdirAll(configDir(), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	err = os.WriteFile(configPath(), data, 0600)
	log.Printf("[config] saveConfig token_len=%d printer=%q err=%v", len(cfg.DeviceToken), cfg.Printer, err)
	return err
}
