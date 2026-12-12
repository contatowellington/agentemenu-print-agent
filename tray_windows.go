//go:build windows

package main

import (
	"bytes"
	"image/png"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/lxn/walk"
	"github.com/lxn/win"
)

var (
	appWindow *walk.MainWindow
	appTray   *walk.NotifyIcon
	appWorker *PrintWorker
	appUI     *UI
	appAlarm  *Alarm
)

// runApp inicializa a janela principal oculta, o ícone na bandeja, a barra
// do PC e o worker de impressão.
func runApp() {
	var err error
	appWindow, err = walk.NewMainWindow()
	if err != nil {
		log.Fatalf("mainWindow: %v", err)
	}
	// 1.7.3: ao fechar um diálogo, o walk reexibe a janela dona (SWP_SHOWWINDOW) e roda o layout dela;
	// sem layout isso dava nil pointer e fechava o assistente ao salvar o código.
	_ = appWindow.SetLayout(walk.NewVBoxLayout())
	appWindow.SetVisible(false)

	// Ícone na bandeja: o Windows às vezes recusa logo após o login/reinício — tenta de novo em vez de fechar.
	for i := 0; i < 10; i++ {
		if appTray, err = walk.NewNotifyIcon(appWindow); err == nil {
			break
		}
		log.Printf("notifyIcon (tentativa %d): %v", i+1, err)
		time.Sleep(2 * time.Second)
	}
	if err != nil {
		log.Fatalf("notifyIcon: %v", err)
	}
	defer appTray.Dispose()

	if icon := loadTrayIcon(); icon != nil {
		_ = appTray.SetIcon(icon)
	}
	_ = appTray.SetToolTip("AgenteMenu — impressão")
	_ = appTray.SetVisible(true)

	cfg, _ := loadConfig()
	appWorker = NewPrintWorker(cfg)
	appAlarm = NewAlarm()

	appUI, err = NewUI(appWindow)
	if err != nil {
		log.Printf("barra indisponível: %v", err)
	} else {
		appUI.onSilence = silenceAlarm
		appUI.onConfigure = func() { appWindow.Synchronize(openSettingsDialog) }
		appUI.onTestPrint = printTestReceipt
		appUI.onTestAlarm = testAlarm
		appUI.onReprint = reprintOrder
		appUI.onOpenURL = openURL
		appUI.onQuit = quitApp
	}

	buildTrayMenu()

	go func() {
		for status := range appWorker.StatusCh() {
			s := status
			appWindow.Synchronize(func() {
				tip := "AgenteMenu — " + s
				if r := []rune(tip); len(r) > 60 {
					tip = string(r[:60])
				}
				_ = appTray.SetToolTip(tip)
			})
			if appUI != nil {
				appUI.SetStatus(s)
			}
		}
	}()
	go func() {
		for n := range appWorker.NewOrderCh() {
			onNewOrder(n)
		}
	}()
	go func() {
		for ev := range appWorker.StageCh() {
			onStageEvent(ev)
		}
	}()
	go func() {
		for h := range appWorker.HealthCh() {
			if appUI != nil {
				appUI.SetHealth(h)
			}
		}
	}()
	go func() {
		for d := range appWorker.PanelCh() {
			if appUI != nil {
				appUI.SetPanel(d)
			}
		}
	}()
	go func() {
		for u := range appWorker.UpdateCh() {
			maybeUpdate(u, restartAfterUpdate, func(msg string) {
				if appUI != nil {
					appUI.Notice(msg)
				}
			})
		}
	}()
	// Alertas (ex.: impressora) → balão na bandeja, no máximo 1 por minuto.
	go func() {
		var last time.Time
		for msg := range appWorker.AlertCh() {
			if time.Since(last) < 60*time.Second {
				continue
			}
			last = time.Now()
			m := msg
			appWindow.Synchronize(func() {
				_ = appTray.ShowWarning("AgenteMenu — impressão", m)
			})
		}
	}()

	appWorker.Start()

	// Sem configuração: abre o formulário depois que o loop principal começar
	// (modal antes do Run() fecharia o app ao salvar).
	if !cfg.IsValid() {
		appWindow.Synchronize(openSettingsDialog)
	}

	appWindow.Run()
}

// onNewOrder: modo legado (servidor sem eventos de estágio).
func onNewOrder(n int) {
	cfg, _ := loadConfig()
	if appUI != nil {
		appUI.ShowBar()
		appUI.SetStage("criado", "", n)
		appUI.StartFlash(cfg.NormalizedAlarmSeconds())
	}
	if cfg.AlarmEnabled {
		appAlarm.Start(cfg.NormalizedAlarmSeconds())
	}
}

// onStageEvent: amarelo (criado) ou verde (pago), com alarme conforme o
// painel da loja. Toca até o lojista agir: clique na barra, Silenciar ou
// aceite do pedido no painel (estágio "aceito").
func onStageEvent(ev StageEvent) {
	if ev.Estagio == "aceito" {
		silenceAlarm()
		if appUI != nil {
			appUI.SetStage("", "", 0)
		}
		return
	}
	cfg, _ := loadConfig()
	if appUI != nil {
		appUI.ShowBar()
		appUI.SetStage(ev.Estagio, ev.Codigo, ev.Count)
		appUI.StartFlash(0)
	}
	if ev.Alarm && cfg.AlarmEnabled {
		appAlarm.Start(0)
	}
}

func silenceAlarm() {
	if appAlarm != nil {
		appAlarm.Stop()
	}
	if appUI != nil {
		appUI.StopFlash()
	}
}

func testAlarm() {
	cfg, _ := loadConfig()
	if appUI != nil {
		appUI.StartFlash(cfg.NormalizedAlarmSeconds())
	}
	appAlarm.Start(cfg.NormalizedAlarmSeconds())
}

// reprintOrder pede ao servidor para pôr o pedido de novo na fila; ele sai
// na próxima consulta (que antecipamos).
func reprintOrder(pedidoID int, codigo string) {
	go func() {
		cfg := appWorker.Config()
		if err := postAction(cfg, "reimprimir", pedidoID); err != nil {
			appUI.Notice("Não deu para reimprimir " + codigo + ": " + err.Error())
			return
		}
		appUI.Notice("Reimpressão do pedido " + codigo + " enviada para a fila")
		appWorker.Kick()
	}()
}

func quitApp() {
	silenceAlarm()
	if appTray != nil {
		_ = appTray.SetVisible(false)
	}
	if appWorker != nil {
		appWorker.Stop()
	}
	walk.App().Exit(0)
}

// restartAfterUpdate: a versão nova já foi aberta e espera esta fechar.
func restartAfterUpdate() {
	appWindow.Synchronize(func() {
		log.Printf("[update] encerrando a versão %s", appVersion)
		quitApp()
	})
}

func buildTrayMenu() {
	addAction := func(text string, handler func()) {
		a := walk.NewAction()
		_ = a.SetText(text)
		a.Triggered().Attach(handler)
		_ = appTray.ContextMenu().Actions().Add(a)
	}
	addAction("Mostrar barra e pedidos de hoje", func() {
		if appUI != nil {
			appUI.ShowBar()
			appUI.ShowPanel(true)
		}
	})
	addAction("Abrir painel da loja (navegador)", func() {
		if appUI != nil {
			appUI.openStore()
		}
	})
	addAction("Abrir Painel da Cozinha (navegador)", func() {
		if appUI != nil {
			appUI.openKitchen()
		}
	})
	addAction("Configurar…", openSettingsDialog)
	addAction("Imprimir teste", printTestReceipt)
	addAction("Silenciar alarme", silenceAlarm)
	addAction("Abrir log", openLogFile)
	_ = appTray.ContextMenu().Actions().Add(walk.NewSeparatorAction())
	addAction("Sair do assistente", quitApp)

	appTray.MouseDown().Attach(func(_, _ int, btn walk.MouseButton) {
		if btn == walk.LeftButton && appUI != nil {
			appUI.ShowBar()
			appUI.ShowPanel(true)
		}
	})
}

func openSettingsDialog() {
	current, _ := loadConfig()
	ok, newCfg := runSettingsDialog(appWindow, current)
	appWindow.SetVisible(false) // o walk reexibe a janela dona ao fechar o diálogo
	if ok {
		log.Printf("Configuração salva. Impressora: %q", newCfg.Printer)
		appWorker.Kick()
		if appUI != nil {
			appUI.ShowBar()
			appUI.Notice("Código salvo! Conectando à loja…")
		}
		_ = appTray.ShowInfo("AgenteMenu — impressão", "Código salvo. O assistente continua aberto: a barra fica no canto da tela e o ícone da Dora perto do relógio.")
	}
}

// printTestReceipt imprime direto na impressora configurada (não depende da internet).
func printTestReceipt() {
	go func() {
		cfg, _ := loadConfig()
		receipt := "AgenteMenu\r\nTESTE DE IMPRESSAO\r\n------------------------------\r\n" +
			time.Now().Format("02/01/2006 15:04") + "\r\nAssistente " + appVersion + "\r\nImpressora funcionando.\r\n\r\n\r\n"
		job := PrintJob{CodigoPedido: "TESTE", PaperWidth: 80, Copies: 1, ReceiptText: receipt}
		if err := printJob(cfg, job); err != nil {
			appWindow.Synchronize(func() {
				walk.MsgBox(appWindow, "Falha no teste", err.Error(), walk.MsgBoxIconWarning)
			})
			return
		}
		if appUI != nil {
			appUI.Notice("Teste enviado para a impressora")
		}
	}()
}

func openURL(url string) {
	if !strings.HasPrefix(url, "https://") {
		return
	}
	verb, _ := syscall.UTF16PtrFromString("open")
	u, _ := syscall.UTF16PtrFromString(url)
	win.ShellExecute(0, verb, u, nil, nil, win.SW_SHOWNORMAL)
}

func openLogFile() {
	path := logFilePath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		_ = os.WriteFile(path, nil, 0644)
	}
	_ = exec.Command("notepad.exe", path).Start()
}

// loadTrayIcon usa o rosto do Menuzinho embutido no .exe (não precisa de .ico ao lado).
func loadTrayIcon() *walk.Icon {
	img, err := png.Decode(bytes.NewReader(doraPNG))
	if err != nil {
		return nil
	}
	icon, err := walk.NewIconFromImageForDPI(img, 96)
	if err != nil {
		return nil
	}
	return icon
}
