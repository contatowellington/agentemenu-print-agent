package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// PrintJob representa um job retornado pela API do AgenteMenu.
type PrintJob struct {
	ID           int    `json:"id"`
	CodigoPedido string `json:"codigo_pedido"`
	PaperWidth   int    `json:"paper_width"` // 58 ou 80 mm
	Copies       int    `json:"copies"`
	ReceiptText  string `json:"receipt_text"`
	Attempts     int    `json:"attempts"`
	CreatedAt    string `json:"created_at"`
	// Impressora do setor (comanda da cozinha/bar). Vazio = impressora padrão do assistente.
	Printer string `json:"printer"`
}

// AgentSettings são as configurações de alarme por estágio definidas pelo
// lojista no painel (admin/impressao.php), entregues pela API a cada consulta.
type AgentSettings struct {
	AlarmePedidoCriado int    `json:"alarme_pedido_criado"`
	AlarmePagamento    int    `json:"alarme_pagamento"`
	ImprimirQuando     string `json:"imprimir_quando"`
}

// OrderEvent é um evento do ciclo do pedido: estágio "criado" (círculo
// AMARELO) ou "pago" (círculo VERDE).
type OrderEvent struct {
	PedidoID     int    `json:"pedido_id"`
	CodigoPedido string `json:"codigo_pedido"`
	Estagio      string `json:"estagio"`
}

type jobsResponse struct {
	OK   bool       `json:"ok"`
	Jobs []PrintJob `json:"jobs"`
	// Events/Settings ausentes (nil) indicam servidor antigo — o assistente
	// cai no comportamento legado de alarmar pelos jobs da fila.
	Events   []OrderEvent   `json:"events"`
	Settings *AgentSettings `json:"settings"`
	// Servidor 06/12/2026+: painel do PC e versão publicada do assistente.
	Panel  *PanelData  `json:"panel"`
	Update *UpdateInfo `json:"update"`
}

// PanelData é o resumo do dia mostrado na barra e no painel lateral.
// Privacidade: só o primeiro nome do cliente e o bairro.
type PanelData struct {
	Loja         string       `json:"loja"`
	PainelURL    string       `json:"painel_url"`
	ImpressaoURL string       `json:"impressao_url"`
	Hoje         PanelToday   `json:"hoje"`
	Pedidos      []PanelOrder `json:"pedidos"`
	AtualizadoEm string       `json:"atualizado_em"`
}

type PanelToday struct {
	Pedidos   int    `json:"pedidos"`
	Vendido   string `json:"vendido"`
	Esperando int    `json:"esperando"`
	Fila      int    `json:"fila"`
}

type PanelOrder struct {
	ID        int    `json:"id"`
	Codigo    string `json:"codigo"`
	Hora      string `json:"hora"`
	Cliente   string `json:"cliente"`
	Tipo      string `json:"tipo"` // entrega | retirada
	Bairro    string `json:"bairro"`
	Total     string `json:"total"`
	Pagamento string `json:"pagamento"`
	Pago      bool   `json:"pago"`
	Etapa     string `json:"etapa"`
	EtapaCod  string `json:"etapa_cod"`
	Impressao string `json:"impressao"` // impresso | pendente | processando | falhou | ""
}

// UpdateInfo é a versão publicada (api/print_agent_release.json no servidor).
type UpdateInfo struct {
	Versao  string `json:"versao"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
	Tamanho int64  `json:"tamanho"`
}

type reportRequest struct {
	DeviceToken string `json:"device_token"`
	JobID       int    `json:"job_id"`
	Status      string `json:"status"`
	Error       string `json:"erro,omitempty"`
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

// fetchJobs busca jobs pendentes na fila de impressão, junto com os eventos
// do ciclo do pedido e as configurações de alarme da loja.
func fetchJobs(cfg Config) (*jobsResponse, error) {
	params := url.Values{}
	params.Set("device_token", cfg.DeviceToken)
	params.Set("limit", "10")
	params.Set("agent_version", appVersion)
	params.Set("painel", "1")

	resp, err := httpClient.Get(cfg.APIEndpoint + "?" + params.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case 401, 403:
		return nil, fmt.Errorf("código do assistente não autorizado")
	case 200:
		// ok
	default:
		return nil, fmt.Errorf("API retornou status %d", resp.StatusCode)
	}

	var result jobsResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("resposta inválida da API: %w", err)
	}
	if !result.OK {
		return nil, fmt.Errorf("API retornou ok=false")
	}

	return &result, nil
}

// reportJob notifica a API sobre o resultado da impressão.
func reportJob(cfg Config, jobID int, status, errMsg string) error {
	payload := reportRequest{
		DeviceToken: cfg.DeviceToken,
		JobID:       jobID,
		Status:      status,
		Error:       errMsg,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	resp, err := httpClient.Post(cfg.APIEndpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("report retornou status %d", resp.StatusCode)
	}

	return nil
}

// reportPrinters envia a lista de impressoras instaladas (para o painel da
// loja escolher a impressora de cada setor de preparo).
func reportPrinters(cfg Config, names []string) error {
	body, _ := json.Marshal(map[string]any{"device_token": cfg.DeviceToken, "acao": "impressoras", "impressoras": names})
	resp, err := httpClient.Post(cfg.APIEndpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// postAction pede uma ação ao servidor: "reimprimir" (pedidoID) ou "teste".
func postAction(cfg Config, acao string, pedidoID int) error {
	payload := map[string]any{"device_token": cfg.DeviceToken, "acao": acao}
	if pedidoID > 0 {
		payload["pedido_id"] = pedidoID
	}
	body, _ := json.Marshal(payload)
	resp, err := httpClient.Post(cfg.APIEndpoint, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&r)
	if resp.StatusCode != 200 || !r.OK {
		if r.Message != "" {
			return fmt.Errorf("%s", r.Message)
		}
		return fmt.Errorf("servidor respondeu %d", resp.StatusCode)
	}
	return nil
}
