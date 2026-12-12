//go:build windows

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/walk"
	. "github.com/lxn/walk/declarative"
	"github.com/lxn/win"
)

// Painel do PC (1.7.0): uma BARRA compacta (300×56) sempre no topo, que não
// rouba o foco do que a loja está digitando, e um PAINEL lateral (380 px)
// que abre ao clicar na barra, com o resumo do dia e os pedidos de hoje.

// 1.7.3: ícone = Menuzinho (mascote do AgenteMenu)
//go:embed assets/menuzinho96.png
var doraPNG []byte

var procCreateRoundRectRgn = syscall.NewLazyDLL("gdi32.dll").NewProc("CreateRoundRectRgn")
var procSetWindowRgn = syscall.NewLazyDLL("user32.dll").NewProc("SetWindowRgn")

func setRoundRegion(hwnd win.HWND, w, h, r int) {
	rgn, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(w+1), uintptr(h+1), uintptr(r), uintptr(r))
	procSetWindowRgn.Call(uintptr(hwnd), rgn, 1)
}

// Paleta (uso no PC: barra escura e discreta; cor forte só quando há pedido).
var (
	colDark     = walk.RGB(0x1F, 0x23, 0x29)
	colDark2    = walk.RGB(0x2B, 0x30, 0x38)
	colMuted    = walk.RGB(0xA8, 0xB0, 0xBA)
	colBody     = walk.RGB(0xF3, 0xF4, 0xF6)
	colCard     = walk.RGB(0xFF, 0xFF, 0xFF)
	colLine     = walk.RGB(0xE3, 0xE6, 0xEA)
	colText     = walk.RGB(0x14, 0x18, 0x1F)
	colText2    = walk.RGB(0x5B, 0x64, 0x70)
	colBrand    = walk.RGB(0xFF, 0x6A, 0x00) // laranja AgenteMenu
	colBrandBg  = walk.RGB(0xFF, 0xF1, 0xE6)
	colYellow   = walk.RGB(0xF2, 0xA9, 0x00) // pedido criado
	colOK       = walk.RGB(0x0A, 0x9D, 0x4E) // pago / conectado
	colErr      = walk.RGB(0xD3, 0x2F, 0x2F) // problema
	colAlarm    = walk.RGB(0xE5, 0x39, 0x35) // pisca do alarme
	colWait     = walk.RGB(0x8A, 0x8A, 0x8A)
	colLink     = walk.RGB(0x11, 0x63, 0xC9)
	colWhite    = walk.RGB(0xFF, 0xFF, 0xFF)
	colBlueSoft = walk.RGB(0xE8, 0xF1, 0xFD)
)

const (
	barW, barH       = 300, 56
	panelW           = 380
	stageHoldMinutes = 10
)

type hitArea struct {
	r  walk.Rectangle
	fn func()
}

// UI guarda o estado e as duas janelas. Todo acesso ao estado acontece na
// thread de UI (via Synchronize).
type UI struct {
	owner *walk.MainWindow

	barMW *walk.MainWindow
	barCW *walk.CustomWidget
	panMW *walk.MainWindow
	panCW *walk.CustomWidget

	dora *walk.Bitmap

	fTitle, fBig, fNorm, fBold, fSmall, fKPI *walk.Font

	// estado
	panel      *PanelData
	health     string
	status     string
	stage      string
	alertCode  string
	alertCount int
	stageTimer *time.Timer
	alarming   bool
	flashOn    bool
	flashStop  chan struct{}
	notice     string // aviso curto no rodapé do painel (ex.: reimpressão pedida)
	noticeAt   time.Time

	panelOpen bool
	scroll    int
	listH     int
	barHits   []hitArea
	panHits   []hitArea

	dragX, dragY int
	dragged      bool
	down         bool

	// ações
	onSilence   func()
	onConfigure func()
	onTestPrint func()
	onTestAlarm func()
	onReprint   func(pedidoID int, codigo string)
	onOpenURL   func(url string)
	onQuit      func()
}

func NewUI(owner *walk.MainWindow) (*UI, error) {
	u := &UI{owner: owner, health: "config", status: "Iniciando…"}

	if img, err := png.Decode(bytes.NewReader(doraPNG)); err == nil {
		u.dora, _ = walk.NewBitmapFromImageForDPI(img, 96)
	}
	u.fTitle, _ = walk.NewFont("Segoe UI Semibold", 10, 0)
	u.fBig, _ = walk.NewFont("Segoe UI", 12, walk.FontBold)
	u.fNorm, _ = walk.NewFont("Segoe UI", 9, 0)
	u.fBold, _ = walk.NewFont("Segoe UI", 9, walk.FontBold)
	u.fSmall, _ = walk.NewFont("Segoe UI", 8, 0)
	u.fKPI, _ = walk.NewFont("Segoe UI", 13, walk.FontBold)

	if err := (MainWindow{
		AssignTo: &u.barMW,
		Title:    appName,
		Size:     Size{Width: barW, Height: barH},
		Layout:   VBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{CustomWidget{AssignTo: &u.barCW, PaintMode: PaintBuffered, InvalidatesOnResize: true, Paint: u.paintBar}},
	}).Create(); err != nil {
		return nil, err
	}
	if err := (MainWindow{
		AssignTo: &u.panMW,
		Title:    appName + " — pedidos de hoje",
		Size:     Size{Width: panelW, Height: 600},
		Layout:   VBox{MarginsZero: true, SpacingZero: true},
		Children: []Widget{CustomWidget{AssignTo: &u.panCW, PaintMode: PaintBuffered, InvalidatesOnResize: true, Paint: u.paintPanel}},
	}).Create(); err != nil {
		return nil, err
	}

	popup(u.barMW.Handle())
	popup(u.panMW.Handle())
	win.ShowWindow(u.panMW.Handle(), win.SW_HIDE)
	u.placeBar()
	u.wireBar()
	u.wirePanel()
	return u, nil
}

// popup: sem borda, sempre no topo, fora da barra de tarefas e sem roubar o foco.
func popup(hwnd win.HWND) {
	win.ShowWindow(hwnd, win.SW_HIDE)
	win.SetWindowLongPtr(hwnd, win.GWL_STYLE, uintptr(win.WS_POPUP))
	win.SetWindowLongPtr(hwnd, win.GWL_EXSTYLE, uintptr(win.WS_EX_TOPMOST|win.WS_EX_TOOLWINDOW|win.WS_EX_NOACTIVATE))
}

func (u *UI) scale() float64 {
	d := u.barMW.DPI()
	if d <= 0 {
		d = 96
	}
	return float64(d) / 96
}

func (u *UI) px(v int) int { return int(float64(v)*u.scale() + 0.5) }

func workArea(hwnd win.HWND) win.RECT {
	var mi win.MONITORINFO
	mi.CbSize = uint32(unsafe.Sizeof(mi))
	if win.GetMonitorInfo(win.MonitorFromWindow(hwnd, win.MONITOR_DEFAULTTONEAREST), &mi) {
		return mi.RcWork
	}
	var r win.RECT
	win.SystemParametersInfo(0x0030 /* SPI_GETWORKAREA */, 0, unsafe.Pointer(&r), 0)
	return r
}

func (u *UI) placeBar() {
	hwnd := u.barMW.Handle()
	w, h := u.px(barW), u.px(barH)
	cfg, _ := loadConfig()
	wa := workArea(hwnd)
	x, y := int(wa.Right)-w-u.px(16), int(wa.Top)+u.px(16)
	if cfg.BarSet {
		x, y = cfg.BarX, cfg.BarY
		// Se a tela mudou (outro monitor/resolução), volta para o canto.
		if x < int(wa.Left)-w/2 || x > int(wa.Right)-w/2 || y < int(wa.Top) || y > int(wa.Bottom)-h {
			x, y = int(wa.Right)-w-u.px(16), int(wa.Top)+u.px(16)
		}
	}
	setRoundRegion(hwnd, w, h, u.px(16))
	win.SetWindowPos(hwnd, win.HWND_TOPMOST, int32(x), int32(y), int32(w), int32(h),
		win.SWP_FRAMECHANGED|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
}

func (u *UI) placePanel() {
	bh := u.barMW.Handle()
	var br win.RECT
	win.GetWindowRect(bh, &br)
	wa := workArea(bh)
	w := u.px(panelW)
	gap := u.px(8)
	// Alinha à direita da barra, sem sair da tela.
	x := int(br.Right) - w
	if x < int(wa.Left)+gap {
		x = int(wa.Left) + gap
	}
	if x+w > int(wa.Right)-gap {
		x = int(wa.Right) - gap - w
	}
	maxH := u.px(760)
	y := int(br.Bottom) + gap
	h := int(wa.Bottom) - gap - y
	if h < u.px(380) { // barra lá embaixo: abre para cima
		h = int(br.Top) - gap - int(wa.Top) - gap
		if h > maxH {
			h = maxH
		}
		y = int(br.Top) - gap - h
	} else if h > maxH {
		h = maxH
	}
	setRoundRegion(u.panMW.Handle(), w, h, u.px(14))
	win.SetWindowPos(u.panMW.Handle(), win.HWND_TOPMOST, int32(x), int32(y), int32(w), int32(h),
		win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
}

// --- entrada ---------------------------------------------------------------

func (u *UI) wireBar() {
	u.barCW.MouseDown().Attach(func(x, y int, b walk.MouseButton) {
		if b == walk.LeftButton {
			u.dragX, u.dragY, u.dragged, u.down = x, y, false, true
		}
	})
	u.barCW.MouseMove().Attach(func(x, y int, b walk.MouseButton) {
		if b != walk.LeftButton || !u.down {
			return
		}
		if !u.dragged && iabs(x-u.dragX)+iabs(y-u.dragY) < 5 {
			return
		}
		u.dragged = true
		var pt win.POINT
		win.GetCursorPos(&pt)
		win.SetWindowPos(u.barMW.Handle(), 0, pt.X-int32(u.dragX), pt.Y-int32(u.dragY), 0, 0,
			win.SWP_NOSIZE|win.SWP_NOZORDER|win.SWP_NOACTIVATE)
		if u.panelOpen {
			u.placePanel()
		}
	})
	u.barCW.MouseUp().Attach(func(x, y int, b walk.MouseButton) {
		if b != walk.LeftButton {
			return
		}
		u.down = false
		if u.dragged {
			var r win.RECT
			win.GetWindowRect(u.barMW.Handle(), &r)
			if cfg, err := loadConfig(); err == nil {
				cfg.BarX, cfg.BarY, cfg.BarSet = int(r.Left), int(r.Top), true
				_ = saveConfig(cfg)
			}
			return
		}
		for _, h := range u.barHits {
			if inRect(x, y, h.r) {
				h.fn()
				return
			}
		}
		// Clique na barra: silencia (se tocando) e abre/fecha o painel.
		if u.alarming && u.onSilence != nil {
			u.onSilence()
			u.ShowPanel(true)
			return
		}
		u.ShowPanel(!u.panelOpen)
	})

	if menu, err := walk.NewMenu(); err == nil {
		add := func(text string, h func()) {
			a := walk.NewAction()
			_ = a.SetText(text)
			a.Triggered().Attach(h)
			_ = menu.Actions().Add(a)
		}
		add("Abrir pedidos de hoje", func() { u.ShowPanel(true) })
		add("Abrir painel da loja (navegador)", func() { u.openStore() })
		add("Abrir Painel da Cozinha (navegador)", func() { u.openKitchen() })
		add("Imprimir teste", func() { u.onTestPrint() })
		add("Testar alarme", func() { u.onTestAlarm() })
		add("Silenciar alarme", func() { u.onSilence() })
		_ = menu.Actions().Add(walk.NewSeparatorAction())
		add("Configurar…", func() { u.onConfigure() })
		add("Esconder barra (volta pelo ícone perto do relógio)", func() { u.HideBar() })
		_ = menu.Actions().Add(walk.NewSeparatorAction())
		add("Sair do assistente", func() { u.onQuit() })
		u.barCW.SetContextMenu(menu)
	}
}

func (u *UI) wirePanel() {
	u.panCW.MouseUp().Attach(func(x, y int, b walk.MouseButton) {
		if b != walk.LeftButton {
			return
		}
		for _, h := range u.panHits {
			if inRect(x, y, h.r) {
				h.fn()
				return
			}
		}
	})
	u.panCW.MouseWheel().Attach(func(x, y int, b walk.MouseButton) {
		delta := int(int16(uint32(b) >> 16))
		u.scroll -= delta * u.px(70) / 120
		u.clampScroll()
		u.panCW.Invalidate()
	})
}

func (u *UI) clampScroll() {
	max := u.contentH() - u.listH
	if u.scroll > max {
		u.scroll = max
	}
	if u.scroll < 0 {
		u.scroll = 0
	}
}

func (u *UI) contentH() int {
	if u.panel == nil {
		return 0
	}
	return len(u.panel.Pedidos) * u.px(rowH+6)
}

func (u *UI) openKitchen() {
	url := "https://agentemenu.com.br/admin/cozinha.php"
	if u.panel != nil && strings.HasPrefix(u.panel.PainelURL, "https://") {
		url = strings.Replace(u.panel.PainelURL, "/admin/orders.php", "/admin/cozinha.php", 1)
	}
	u.onOpenURL(url)
}

func (u *UI) openStore() {
	url := "https://agentemenu.com.br/admin/orders.php"
	if u.panel != nil && strings.HasPrefix(u.panel.PainelURL, "https://") {
		url = u.panel.PainelURL
	}
	u.onOpenURL(url)
}

// --- pintura: barra -------------------------------------------------------

func (u *UI) paintBar(c *walk.Canvas, _ walk.Rectangle) error {
	w, h := u.px(barW), u.px(barH)
	bg, fg, fg2 := colDark, colWhite, colMuted
	switch {
	case u.alarming && u.flashOn:
		bg, fg2 = colAlarm, colWhite
	case u.stage == "criado":
		bg, fg, fg2 = colYellow, colText, walk.RGB(0x3A, 0x2E, 0x00)
	case u.stage == "pago":
		bg, fg2 = colOK, colWhite
	}
	fillRect(c, bg, walk.Rectangle{X: 0, Y: 0, Width: w, Height: h})

	if u.dora != nil {
		s := u.px(38)
		_ = c.DrawBitmapWithOpacityPixels(u.dora, walk.Rectangle{X: u.px(9), Y: (h - s) / 2, Width: s, Height: s}, 255)
	}

	title, sub := u.barTexts()
	tx := u.px(54)
	tw := w - tx - u.px(40)
	drawText(c, title, u.fTitle, fg, walk.Rectangle{X: tx, Y: u.px(8), Width: tw, Height: u.px(22)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	drawText(c, sub, u.fSmall, fg2, walk.Rectangle{X: tx, Y: u.px(29), Width: tw, Height: u.px(18)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)

	// Saúde (bolinha) + seta do painel.
	dot := u.px(10)
	hc := colOK
	switch u.health {
	case "erro":
		hc = colErr
	case "config", "":
		hc = colWait
	}
	fillEllipse(c, colWhite, walk.Rectangle{X: w - u.px(27) - 2, Y: u.px(12) - 2, Width: dot + 4, Height: dot + 4})
	fillEllipse(c, hc, walk.Rectangle{X: w - u.px(27), Y: u.px(12), Width: dot, Height: dot})
	arrow := "▾"
	if u.panelOpen {
		arrow = "▴"
	}
	drawText(c, arrow, u.fBold, fg, walk.Rectangle{X: w - u.px(34), Y: u.px(26), Width: u.px(24), Height: u.px(20)}, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
	u.barHits = nil
	return nil
}

func (u *UI) barTexts() (string, string) {
	if u.stage != "" || u.alarming {
		t := "PEDIDO NOVO"
		if u.stage == "pago" {
			t = "PAGAMENTO CONFIRMADO"
		}
		if u.alertCount > 1 {
			t += fmt.Sprintf(" (%d)", u.alertCount)
		}
		s := "Clique para ver"
		if u.alertCode != "" {
			s = "Pedido " + u.alertCode + " · clique para ver"
		}
		if u.alarming {
			s = strings.Replace(s, "clique para ver", "clique para silenciar", 1)
		}
		return t, s
	}
	switch u.health {
	case "config", "":
		return "Assistente não configurado", "Botão direito → Configurar…"
	case "erro":
		return "Atenção: " + shortStatus(u.status), "Clique para ver os detalhes"
	}
	if u.panel == nil {
		return appName + " · impressão", shortStatus(u.status)
	}
	t := fmt.Sprintf("%d pedido%s hoje · %s", u.panel.Hoje.Pedidos, plural(u.panel.Hoje.Pedidos), u.panel.Hoje.Vendido)
	s := "Impressora pronta · " + shortStatus(u.status)
	if u.panel.Hoje.Esperando > 0 {
		s = fmt.Sprintf("%d aguardando aceite", u.panel.Hoje.Esperando)
	}
	return t, s
}

// --- pintura: painel ------------------------------------------------------

const rowH = 64

func (u *UI) paintPanel(c *walk.Canvas, _ walk.Rectangle) error {
	b := u.panCW.ClientBoundsPixels()
	w, h := b.Width, b.Height
	p := u.px
	u.panHits = nil
	fillRect(c, colBody, walk.Rectangle{X: 0, Y: 0, Width: w, Height: h})

	// Cabeçalho
	hh := p(56)
	fillRect(c, colDark, walk.Rectangle{X: 0, Y: 0, Width: w, Height: hh})
	if u.dora != nil {
		_ = c.DrawBitmapWithOpacityPixels(u.dora, walk.Rectangle{X: p(12), Y: p(10), Width: p(36), Height: p(36)}, 255)
	}
	loja := "Pedidos de hoje"
	if u.panel != nil && u.panel.Loja != "" {
		loja = u.panel.Loja + " · pedidos de hoje"
	}
	drawText(c, appName, u.fTitle, colWhite, walk.Rectangle{X: p(56), Y: p(8), Width: w - p(100), Height: p(22)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine)
	drawText(c, loja, u.fSmall, colMuted, walk.Rectangle{X: p(56), Y: p(29), Width: w - p(100), Height: p(18)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	closeR := walk.Rectangle{X: w - p(44), Y: p(12), Width: p(32), Height: p(32)}
	fillRound(c, colDark2, closeR, p(8))
	drawText(c, "✕", u.fBold, colWhite, closeR, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
	u.panHits = append(u.panHits, hitArea{closeR, func() { u.ShowPanel(false) }})

	y := hh + p(12)
	m := p(12)
	inner := w - 2*m

	// Aviso de pedido novo / pagamento
	if u.stage != "" || u.alarming {
		ar := walk.Rectangle{X: m, Y: y, Width: inner, Height: p(58)}
		fillRound(c, colBrand, ar, p(12))
		fillRound(c, colBrandBg, walk.Rectangle{X: ar.X + p(2), Y: ar.Y + p(2), Width: ar.Width - p(4), Height: ar.Height - p(4)}, p(10))
		t, _ := u.barTexts()
		sub := "Aceite no painel da loja para parar o aviso"
		if u.alertCode != "" {
			sub = "Pedido " + u.alertCode + " · aceite no painel da loja"
		}
		drawText(c, t, u.fBold, colText, walk.Rectangle{X: ar.X + p(12), Y: ar.Y + p(8), Width: ar.Width - p(120), Height: p(20)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
		drawText(c, sub, u.fSmall, colText2, walk.Rectangle{X: ar.X + p(12), Y: ar.Y + p(29), Width: ar.Width - p(120), Height: p(18)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
		br := walk.Rectangle{X: ar.X + ar.Width - p(104), Y: ar.Y + p(13), Width: p(94), Height: p(32)}
		if u.alarming {
			fillRound(c, colBrand, br, p(8))
			drawText(c, "Silenciar", u.fBold, colWhite, br, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
			u.panHits = append(u.panHits, hitArea{br, func() { u.onSilence() }})
		} else {
			fillRound(c, colBrand, br, p(8))
			drawText(c, "Abrir loja", u.fBold, colWhite, br, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
			u.panHits = append(u.panHits, hitArea{br, func() { u.openStore() }})
		}
		y += p(58) + p(10)
	}

	// KPIs
	kw := (inner - 2*p(8)) / 3
	kpis := [][2]string{{"-", "Pedidos hoje"}, {"-", "Vendido hoje"}, {"-", "Para aceitar"}}
	if u.panel != nil {
		kpis[0][0] = fmt.Sprint(u.panel.Hoje.Pedidos)
		kpis[1][0] = u.panel.Hoje.Vendido
		kpis[2][0] = fmt.Sprint(u.panel.Hoje.Esperando)
	}
	for i, k := range kpis {
		r := walk.Rectangle{X: m + i*(kw+p(8)), Y: y, Width: kw, Height: p(62)}
		fillRound(c, colCard, r, p(12))
		vc := colText
		if i == 2 && u.panel != nil && u.panel.Hoje.Esperando > 0 {
			vc = colBrand
		}
		f := u.fKPI
		if i == 1 {
			f = u.fBig
		}
		drawText(c, k[0], f, vc, walk.Rectangle{X: r.X + p(8), Y: r.Y + p(8), Width: r.Width - p(16), Height: p(26)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
		drawText(c, k[1], u.fSmall, colText2, walk.Rectangle{X: r.X + p(8), Y: r.Y + p(36), Width: r.Width - p(16), Height: p(18)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	}
	y += p(62) + p(14)

	drawText(c, "Pedidos de hoje", u.fBold, colText, walk.Rectangle{X: m, Y: y, Width: inner, Height: p(20)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine)
	if u.panel != nil && u.panel.AtualizadoEm != "" {
		drawText(c, "atualizado "+u.panel.AtualizadoEm, u.fSmall, colText2, walk.Rectangle{X: m, Y: y, Width: inner, Height: p(20)}, walk.TextRight|walk.TextVCenter|walk.TextSingleLine)
	}
	y += p(26)

	footH := p(100)
	listTop, listBottom := y, h-footH
	u.listH = listBottom - listTop
	u.clampScroll()

	// Lista (recortada à área entre o título e o rodapé)
	if u.panel == nil || len(u.panel.Pedidos) == 0 {
		msg := "Nenhum pedido hoje ainda."
		if u.panel == nil {
			msg = "Carregando os pedidos…"
		}
		drawText(c, msg, u.fNorm, colText2, walk.Rectangle{X: m, Y: listTop + p(10), Width: inner, Height: p(40)}, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
	} else {
		ry := listTop - u.scroll
		for _, o := range u.panel.Pedidos {
			rh := p(rowH)
			if ry+rh > listTop && ry < listBottom {
				u.paintRow(c, o, walk.Rectangle{X: m, Y: ry, Width: inner, Height: rh}, listTop, listBottom)
			}
			ry += rh + p(6)
		}
		// Barra de rolagem fina
		if ch := u.contentH(); ch > u.listH && u.listH > 0 {
			th := u.listH * u.listH / ch
			ty := listTop + (u.listH-th)*u.scroll/(ch-u.listH)
			fillRound(c, walk.RGB(0xC3, 0xC9, 0xD1), walk.Rectangle{X: w - p(6), Y: ty, Width: p(4), Height: th}, p(4))
		}
	}

	// Rodapé
	fy := h - footH
	fillRect(c, colBody, walk.Rectangle{X: 0, Y: fy, Width: w, Height: footH}) // cobre linhas cortadas
	fillRect(c, colLine, walk.Rectangle{X: 0, Y: fy, Width: w, Height: 1})
	cfg, _ := loadConfig()
	pr := cfg.Printer
	if pr == "" {
		pr = "impressora padrão do Windows"
	}
	ps, pc := "pronta", colOK
	switch u.health {
	case "erro":
		ps, pc = shortStatus(u.status), colErr
	case "config", "":
		ps, pc = "aguardando configuração", colWait
	}
	fillEllipse(c, pc, walk.Rectangle{X: m, Y: fy + p(15), Width: p(9), Height: p(9)})
	drawText(c, pr+" · "+ps, u.fSmall, colText2, walk.Rectangle{X: m + p(16), Y: fy + p(9), Width: inner - p(16), Height: p(20)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	if u.notice != "" && time.Since(u.noticeAt) < 20*time.Second {
		drawText(c, u.notice, u.fSmall, colLink, walk.Rectangle{X: m, Y: fy + p(28), Width: inner, Height: p(18)}, walk.TextLeft|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	}
	bw := (inner - p(8)) / 2
	b1 := walk.Rectangle{X: m, Y: fy + p(52), Width: bw, Height: p(36)}
	b2 := walk.Rectangle{X: m + bw + p(8), Y: fy + p(52), Width: bw, Height: p(36)}
	fillRound(c, colBrand, b1, p(10))
	drawText(c, "Abrir painel da loja", u.fBold, colWhite, b1, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
	fillRound(c, colCard, b2, p(10))
	drawText(c, "Imprimir teste", u.fBold, colText, b2, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
	u.panHits = append(u.panHits, hitArea{b1, func() { u.openStore() }}, hitArea{b2, func() { u.onTestPrint() }})
	return nil
}

func (u *UI) paintRow(c *walk.Canvas, o PanelOrder, r walk.Rectangle, top, bottom int) {
	p := u.px
	fillRound(c, colCard, r, p(12))
	// faixa de cor da etapa
	ec := colText2
	switch o.EtapaCod {
	case "aguardando":
		ec = colBrand
	case "aceito", "preparo":
		ec = walk.RGB(0x1E, 0x6F, 0xD9)
	case "pronto", "saiu":
		ec = walk.RGB(0x7C, 0x3A, 0xED)
	case "entregue":
		ec = colOK
	case "cancelado":
		ec = colErr
	}
	fillRound(c, ec, walk.Rectangle{X: r.X, Y: r.Y, Width: p(5), Height: r.Height}, p(4))

	x := r.X + p(14)
	iw := r.Width - p(24)
	line := func(text string, f *walk.Font, col walk.Color, y, hgt int, align walk.DrawTextFormat, width int) {
		drawText(c, text, f, col, walk.Rectangle{X: x, Y: r.Y + p(y), Width: width, Height: p(hgt)}, align|walk.TextVCenter|walk.TextSingleLine|walk.TextEndEllipsis)
	}
	codigo := o.Codigo
	if codigo != "" && !strings.HasPrefix(codigo, "#") {
		codigo = "#" + codigo
	}
	line(o.Hora+"   "+codigo+"   "+o.Cliente, u.fBold, colText, 6, 20, walk.TextLeft, iw-p(90))
	line(o.Total, u.fBold, colText, 6, 20, walk.TextRight, iw)

	tipo := "Entrega"
	if o.Tipo == "retirada" {
		tipo = "Retirada"
	} else if o.Bairro != "" {
		tipo += " · " + o.Bairro
	}
	pag := o.Pagamento
	if o.Pago {
		pag += " (pago)"
	}
	line(tipo+" · "+pag, u.fSmall, colText2, 25, 17, walk.TextLeft, iw)

	imp := ""
	switch o.Impressao {
	case "impresso":
		imp = " · impresso"
	case "pendente", "processando":
		imp = " · na fila de impressão"
	case "falhou":
		imp = " · falhou a impressão"
	}
	line(o.Etapa+imp, u.fSmall, ec, 42, 17, walk.TextLeft, iw-p(84))

	if o.EtapaCod != "cancelado" {
		rr := walk.Rectangle{X: r.X + r.Width - p(88), Y: r.Y + p(40), Width: p(78), Height: p(20)}
		if rr.Y >= top && rr.Y+rr.Height <= bottom {
			fillRound(c, colBlueSoft, rr, p(6))
			drawText(c, "Reimprimir", u.fSmall, colLink, rr, walk.TextCenter|walk.TextVCenter|walk.TextSingleLine)
			id, cod := o.ID, codigo
			u.panHits = append(u.panHits, hitArea{rr, func() { u.onReprint(id, cod) }})
		}
	}
}

// --- API pública (thread-safe) -------------------------------------------

func (u *UI) sync(f func()) { u.barMW.Synchronize(f) }

func (u *UI) redraw() {
	u.barCW.Invalidate()
	if u.panelOpen {
		u.panCW.Invalidate()
	}
}

func (u *UI) ShowPanel(open bool) {
	u.sync(func() {
		u.panelOpen = open
		if open {
			u.scroll = 0
			u.placePanel()
			u.panCW.Invalidate()
		} else {
			win.ShowWindow(u.panMW.Handle(), win.SW_HIDE)
		}
		u.barCW.Invalidate()
	})
}

func (u *UI) ShowBar() {
	u.sync(func() {
		win.ShowWindow(u.barMW.Handle(), win.SW_SHOWNOACTIVATE)
		win.SetWindowPos(u.barMW.Handle(), win.HWND_TOPMOST, 0, 0, 0, 0, win.SWP_NOMOVE|win.SWP_NOSIZE|win.SWP_NOACTIVATE|win.SWP_SHOWWINDOW)
	})
}

func (u *UI) HideBar() {
	u.sync(func() {
		u.panelOpen = false
		win.ShowWindow(u.panMW.Handle(), win.SW_HIDE)
		win.ShowWindow(u.barMW.Handle(), win.SW_HIDE)
	})
}

func (u *UI) SetPanel(d *PanelData) {
	u.sync(func() {
		u.panel = d
		u.redraw()
	})
}

func (u *UI) SetStatus(s string) {
	u.sync(func() {
		u.status = s
		u.redraw()
	})
}

func (u *UI) SetHealth(h string) {
	u.sync(func() {
		u.health = h
		u.redraw()
	})
}

func (u *UI) Notice(s string) {
	u.sync(func() {
		u.notice, u.noticeAt = s, time.Now()
		if !u.panelOpen {
			u.status = s
		}
		u.redraw()
	})
}

// SetStage pinta a barra: "criado" (amarelo), "pago" (verde) ou "" (repouso).
// Volta sozinho ao repouso depois de stageHoldMinutes.
func (u *UI) SetStage(stage, codigo string, count int) {
	u.sync(func() {
		if stage == "" {
			u.stage, u.alertCode, u.alertCount = "", "", 0
		} else {
			if u.stage == "" {
				u.alertCount = 0
			}
			u.stage = stage
			if codigo != "" {
				u.alertCode = codigo
			}
			u.alertCount += count
		}
		if u.stageTimer != nil {
			u.stageTimer.Stop()
			u.stageTimer = nil
		}
		if stage != "" {
			u.stageTimer = time.AfterFunc(stageHoldMinutes*time.Minute, func() { u.SetStage("", "", 0) })
		}
		u.redraw()
	})
}

// StartFlash pisca a barra (alarme visual) até StopFlash ou maxSeconds (0 = sem limite).
func (u *UI) StartFlash(maxSeconds int) {
	u.sync(func() {
		if u.alarming {
			return
		}
		u.alarming, u.flashOn = true, true
		stop := make(chan struct{})
		u.flashStop = stop
		u.redraw()
		go u.flashLoop(stop, maxSeconds)
	})
}

func (u *UI) StopFlash() {
	u.sync(func() {
		if u.flashStop != nil {
			close(u.flashStop)
			u.flashStop = nil
		}
	})
}

func (u *UI) flashLoop(stop chan struct{}, maxSeconds int) {
	var deadline <-chan time.Time
	if maxSeconds > 0 {
		t := time.NewTimer(time.Duration(maxSeconds) * time.Second)
		defer t.Stop()
		deadline = t.C
	}
	tk := time.NewTicker(450 * time.Millisecond)
	defer tk.Stop()
	for {
		select {
		case <-stop:
			u.endFlash()
			return
		case <-deadline:
			u.endFlash()
			return
		case <-tk.C:
			u.sync(func() {
				u.flashOn = !u.flashOn
				u.barCW.Invalidate()
			})
		}
	}
}

func (u *UI) endFlash() {
	u.sync(func() {
		u.alarming, u.flashOn, u.flashStop = false, false, nil
		u.redraw()
	})
}

// --- utilitários de desenho ---------------------------------------------

func fillRect(c *walk.Canvas, col walk.Color, r walk.Rectangle) {
	if b, err := walk.NewSolidColorBrush(col); err == nil {
		_ = c.FillRectanglePixels(b, r)
		b.Dispose()
	}
}

func fillRound(c *walk.Canvas, col walk.Color, r walk.Rectangle, rad int) {
	if b, err := walk.NewSolidColorBrush(col); err == nil {
		_ = c.FillRoundedRectanglePixels(b, r, walk.Size{Width: rad, Height: rad})
		b.Dispose()
	}
}

func fillEllipse(c *walk.Canvas, col walk.Color, r walk.Rectangle) {
	if b, err := walk.NewSolidColorBrush(col); err == nil {
		_ = c.FillEllipsePixels(b, r)
		b.Dispose()
	}
}

func drawText(c *walk.Canvas, s string, f *walk.Font, col walk.Color, r walk.Rectangle, fmt walk.DrawTextFormat) {
	if f == nil || s == "" {
		return
	}
	_ = c.DrawTextPixels(s, f, col, r, fmt|walk.TextNoPrefix)
}

func inRect(x, y int, r walk.Rectangle) bool {
	return x >= r.X && x < r.X+r.Width && y >= r.Y && y < r.Y+r.Height
}

func iabs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// shortStatus encurta mensagens do worker para caber na barra.
func shortStatus(s string) string {
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if strings.HasPrefix(s, "Falha na consulta") {
		if strings.Contains(s, "não autorizado") {
			return "código do assistente inválido"
		}
		return "sem conexão com a internet/servidor"
	}
	if s == "" {
		return "tudo certo"
	}
	return s
}
