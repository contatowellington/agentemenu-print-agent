//go:build windows

package main

import (
	"log"
	"strings"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
)

// runSettingsDialog exibe o formulário de configuração modal.
// Retorna (true, newCfg) se o usuário salvou, ou (false, current) se cancelou.
func runSettingsDialog(owner walk.Form, current Config) (bool, Config) {
	result := current
	saved := false

	var dlg *walk.Dialog
	var endpointEdit *walk.LineEdit
	var tokenEdit *walk.LineEdit
	var printerCombo *walk.ComboBox
	var pollEdit *walk.NumberEdit
	var startupCheck *walk.CheckBox
	var alarmCheck *walk.CheckBox
	var alarmSecondsEdit *walk.NumberEdit
	var updateCheck *walk.CheckBox

	printers := installedPrinters()

	// Índice inicial da impressora no combo
	printerIndex := 0
	for i, p := range printers {
		if p == current.Printer {
			printerIndex = i
			break
		}
	}

	err := (Dialog{
		AssignTo: &dlg,
		Title:    "AgenteMenu — Configurar o assistente",
		MinSize:  Size{Width: 540, Height: 600},
		MaxSize:  Size{Width: 540, Height: 600},
		Layout:   VBox{Margins: Margins{Left: 16, Right: 16, Top: 16, Bottom: 16}},
		Children: []Widget{

			// Cabeçalho
			Composite{
				Layout: VBox{MarginsZero: true, SpacingZero: true},
				Children: []Widget{
					Label{
						Text: "Assistente de Impressão AgenteMenu",
						Font: Font{Bold: true, PointSize: 14},
					},
					Label{
						Text: "Cole o código gerado no painel e selecione a impressora térmica.",
					},
				},
			},

			// Campos do formulário (grid 2 colunas: label | input)
			Composite{
				Layout: Grid{Columns: 2, Spacing: 6},
				Children: []Widget{
					Label{Text: "Código do Assistente Windows:"},
					LineEdit{
						AssignTo:     &tokenEdit,
						Text:         current.DeviceToken,
						PasswordMode: true,
					},

					Label{Text: "Impressora:"},
					ComboBox{
						AssignTo:     &printerCombo,
						Model:        printers,
						CurrentIndex: printerIndex,
					},

					Label{Text: "Intervalo de consulta (segundos):"},
					NumberEdit{
						AssignTo: &pollEdit,
						Value:    float64(current.NormalizedPollSeconds()),
						Decimals: 0,
						MinValue: 3,
						MaxValue: 60,
					},

					Label{Text: "Duração do alarme de teste (segundos):"},
					NumberEdit{
						AssignTo: &alarmSecondsEdit,
						Value:    float64(current.NormalizedAlarmSeconds()),
						Decimals: 0,
						MinValue: 5,
						MaxValue: 600,
					},
				},
			},

			CheckBox{
				AssignTo: &startupCheck,
				Text:     "Abrir junto com o Windows",
				Checked:  current.StartWithWindows,
			},

			CheckBox{
				AssignTo: &alarmCheck,
				Text:     "Alarme sonoro ao chegar pedido novo",
				Checked:  current.AlarmEnabled,
			},

			CheckBox{
				AssignTo: &updateCheck,
				Text:     "Atualizar sozinho quando sair versão nova (recomendado)",
				Checked:  !current.NoAutoUpdate,
			},

			Composite{
				Layout: Grid{Columns: 2, Spacing: 6, MarginsZero: true},
				Children: []Widget{
					Label{Text: "Servidor:", TextColor: walk.RGB(0x70, 0x70, 0x70)},
					LineEdit{AssignTo: &endpointEdit, Text: current.APIEndpoint},
				},
			},

			Label{
				Text:      "Versão " + appVersion + " · AgenteMenu, serviço do Grupo GustaMenu",
				TextColor: walk.RGB(0x70, 0x70, 0x70),
			},

			VSpacer{},

			// Botões de ação
			Composite{
				Layout: HBox{MarginsZero: true},
				Children: []Widget{
					HSpacer{},
					PushButton{
						Text: "Atualizar impressoras",
						OnClicked: func() {
							refreshPrinters(printerCombo)
						},
					},
					PushButton{
						Text: "Cancelar",
						OnClicked: func() {
							dlg.Cancel()
						},
					},
					PushButton{
						Text: "Salvar",
						OnClicked: func() {
							// Parte da config atual para não perder a posição da barra.
							newCfg, _ := loadConfig()
							newCfg.APIEndpoint = migrateEndpoint(strings.TrimSpace(endpointEdit.Text()))
							newCfg.DeviceToken = strings.TrimSpace(tokenEdit.Text())
							newCfg.Printer = printerCombo.Text()
							newCfg.PollSeconds = int(pollEdit.Value())
							newCfg.StartWithWindows = startupCheck.Checked()
							newCfg.AlarmEnabled = alarmCheck.Checked()
							newCfg.AlarmSeconds = int(alarmSecondsEdit.Value())
							newCfg.NoAutoUpdate = !updateCheck.Checked()
							log.Printf("[settings] Salvar clicado: token_len=%d endpoint=%q printer=%q valid=%v",
								len(newCfg.DeviceToken), newCfg.APIEndpoint, newCfg.Printer, newCfg.IsValid())
							if !newCfg.IsValid() {
								walk.MsgBox(
									dlg,
									appName,
									"Preencha o código do assistente.",
									walk.MsgBoxIconWarning,
								)
								return
							}
							// Persiste AGORA, antes de fechar o diálogo. Se o
							// fechamento do modal encerrar a thread, a config já
							// está gravada e o worker já recebeu a atualização.
							if err := saveConfig(newCfg); err != nil {
								walk.MsgBox(dlg, appName,
									"Erro ao salvar configuração:\n"+err.Error(),
									walk.MsgBoxIconWarning)
								return
							}
							setStartWithWindows(newCfg.StartWithWindows)
							if appWorker != nil {
								appWorker.UpdateConfig(newCfg)
							}
							result = newCfg
							saved = true
							dlg.Accept()
						},
					},
				},
			},
		},
	}).Create(owner)

	if err != nil {
		walk.MsgBox(owner, appName, "Erro ao abrir configurações:\n"+err.Error(), walk.MsgBoxIconWarning)
		return false, current
	}

	dlg.Run()
	return saved, result
}

// refreshPrinters atualiza a lista de impressoras no ComboBox.
func refreshPrinters(combo *walk.ComboBox) {
	current := combo.Text()
	printers := installedPrinters()
	_ = combo.SetModel(printers)
	for i, p := range printers {
		if p == current {
			_ = combo.SetCurrentIndex(i)
			return
		}
	}
	if len(printers) > 0 {
		_ = combo.SetCurrentIndex(0)
	}
}
