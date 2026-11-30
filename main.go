package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	rl "github.com/gen2brain/raylib-go/raylib"
)

type screen int

const (
	scrMenu    screen = iota // pseudo + server address
	scrBrowser               // room list
	scrGame
)

type app struct {
	cfg       Config
	saveCfg   bool // false for bots / tests: never touch the real config
	scr       screen
	focus     int // menu: 0 name, 1 server
	confirmHC bool
	warnFirst bool // first launch: hardcore is ON by default, say it loud
	err       string
	pending   int // 1 connect, 2 host + connect (done next frame so the button press is drawn)

	srv      *Server // central server started from this PC, if any
	srvPort  string
	c        *Client
	myID     int
	rooms    []RoomInfo
	roomName string
	g        *Game
	capture  bool // capture the mouse in game
}

func main() {
	name := flag.String("name", "", "pseudo (sinon celui sauvegardé)")
	join := flag.String("join", "", "adresse du serveur central (ip:port)")
	room := flag.String("room", "", "salle à rejoindre (bots)")
	serverOnly := flag.Bool("server", false, "lancer seulement le serveur central (sans fenêtre)")
	host := flag.Bool("host", false, "lancer le serveur central ici et s'y connecter")
	port := flag.String("port", "7777", "port du serveur central")
	nospin := flag.Bool("nospin", false, "barillet classique pour les salles créées")
	bot := flag.Bool("bot", false, "test : rejoint, lance et tire automatiquement (jamais en hardcore)")
	windowed := flag.Bool("windowed", false, "fenêtré au lieu du plein écran")
	shot := flag.String("screenshot", "", "test : capture d'écran après 6 s puis quitte")
	flag.Parse()

	if *serverOnly {
		if _, err := StartServer(":" + *port); err != nil {
			log.Fatal(err)
		}
		log.Printf("serveur central de roulette russe sur le port %s (adresses : %s)", *port, strings.Join(localIPs(), ", "))
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM) // SIGTERM : docker stop
		<-sig
		return
	}

	a := &app{srvPort: *port}
	var known bool
	a.cfg, known = loadConfig()
	a.saveCfg = !*bot && *shot == ""
	if *bot {
		// bots are for tests: never hardcore, never saved
		a.cfg = defaultConfig()
		a.cfg.Hardcore = false
		a.cfg.Warned = true
	}
	if *name != "" {
		a.cfg.Name = *name
	}
	if *join != "" {
		a.cfg.Server = *join
	}
	if *nospin {
		a.cfg.Spin = false
	}
	if *room != "" {
		a.cfg.Room = *room
	}
	a.roomName = a.cfg.Room
	if a.roomName == "" {
		a.roomName = "Salle de " + a.cfg.Name
	}
	a.warnFirst = a.saveCfg && (!known || !a.cfg.Warned)
	fullscreen := !*windowed && !*bot && *shot == ""
	a.capture = !*bot && *shot == ""

	rl.SetConfigFlags(rl.FlagMsaa4xHint | rl.FlagWindowResizable | rl.FlagVsyncHint)
	rl.InitWindow(1280, 720, "Roulette russe")
	rl.SetExitKey(0)
	rl.InitAudioDevice()
	defer rl.CloseWindow()
	rl.SetTargetFPS(60)
	if fullscreen {
		toggleFullscreen()
	}

	if *host || *join != "" {
		a.connect(*host)
	}

	var t, botT float32
	shotDone := false
	for !rl.WindowShouldClose() {
		dt := rl.GetFrameTime()
		t += dt
		if rl.IsKeyPressed(rl.KeyF11) {
			toggleFullscreen()
		}
		rl.BeginDrawing()
		quit := false
		switch a.scr {
		case scrMenu:
			quit = a.updateMenu()
			a.drawMenu()
		case scrBrowser:
			a.updateBrowser()
			if *bot && a.scr == scrBrowser {
				botT += dt
				if botT > 0.5 {
					botT = 0
					a.c.Send(Msg{T: "join", Room: a.roomName, Spin: a.cfg.Spin})
				}
			}
			if a.scr == scrBrowser {
				a.drawBrowser()
			} else {
				rl.ClearBackground(colBg)
			}
		case scrGame:
			g := a.g
			g.Update(dt)
			if *bot && g.shot == nil {
				botT += dt
				if botT > 1.2 {
					botT = 0
					if g.isHost() && g.phase == "lobby" && len(g.players) >= 2 {
						g.c.Send(Msg{T: "start"})
					}
					if g.phase == "playing" && g.turn == g.myID {
						g.c.Send(Msg{T: "pull"})
					}
				}
			}
			g.Draw()
		}
		rl.EndDrawing()
		if a.g != nil {
			a.g.AfterFrame()
			if a.g.quit {
				a.leaveGame()
			}
		}
		if quit {
			break
		}
		if *shot != "" && t > 6 && !shotDone {
			shotDone = true
			rl.TakeScreenshot(*shot)
			break
		}
	}
	a.disconnect()
	if a.srv != nil {
		a.srv.Close()
	}
}

func toggleFullscreen() {
	if !rl.IsWindowFullscreen() {
		m := rl.GetCurrentMonitor()
		rl.SetWindowSize(rl.GetMonitorWidth(m), rl.GetMonitorHeight(m))
		rl.ToggleFullscreen()
	} else {
		rl.ToggleFullscreen()
		rl.SetWindowSize(1280, 720)
	}
}

func (a *app) save() {
	if a.saveCfg {
		if err := a.cfg.save(); err != nil {
			a.err = "Impossible de sauvegarder les réglages : " + err.Error()
		}
	}
}

// connect opens the connection to the central server (optionally started here first).
func (a *app) connect(hosting bool) {
	a.err = ""
	addr := strings.TrimSpace(a.cfg.Server)
	if hosting {
		if a.srv == nil {
			srv, err := StartServer(":" + a.srvPort)
			if err != nil {
				a.err = "Impossible de lancer le serveur : " + err.Error()
				return
			}
			a.srv = srv
		}
		addr = "127.0.0.1:" + a.srvPort
	} else if !strings.Contains(addr, ":") {
		addr += ":7777"
	}
	c, err := Dial(addr, a.cfg.Name, a.cfg.Hardcore)
	if err != nil {
		a.err = "Connexion impossible : " + err.Error()
		return
	}
	a.c = c
	a.rooms = nil
	a.scr = scrBrowser
	a.save()
}

func (a *app) disconnect() {
	a.g = nil
	if a.c != nil {
		a.c.Close()
		a.c = nil
	}
	rl.EnableCursor()
}

func (a *app) enterGame(room string, spin bool) {
	a.g = NewGame(a.c, a.cfg.Hardcore)
	a.g.room = room
	a.g.spin = spin
	a.g.myID = a.myID
	a.g.hosting = a.srv != nil
	a.g.srvPort = a.srvPort
	a.scr = scrGame
	if a.capture {
		rl.DisableCursor()
	}
	a.cfg.Room = room
	a.roomName = room
	a.save()
}

func (a *app) leaveGame() {
	g := a.g
	a.g = nil
	rl.EnableCursor()
	if g.disconnected {
		a.disconnect()
		a.scr = scrMenu
		a.err = "Connexion perdue avec le serveur"
		return
	}
	a.c.Send(Msg{T: "leave"})
	a.c.Send(Msg{T: "rooms"})
	a.scr = scrBrowser
}

// ------------------------------------------------------------ menu

// updateMenu returns true to quit the program.
func (a *app) updateMenu() bool {
	if a.pending != 0 {
		hosting := a.pending == 2
		a.pending = 0
		a.connect(hosting)
		return false
	}
	if a.warnFirst {
		if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyO) || rl.IsKeyPressed(rl.KeyY) {
			a.warnFirst = false
		} else if rl.IsKeyPressed(rl.KeyD) {
			a.cfg.Hardcore = false
			a.warnFirst = false
		}
		if !a.warnFirst {
			a.cfg.Warned = true
			a.save()
			for rl.GetCharPressed() > 0 { // don't type the key into the name field
			}
		}
		return false
	}
	if a.confirmHC {
		if rl.IsKeyPressed(rl.KeyY) || rl.IsKeyPressed(rl.KeyO) {
			a.cfg.Hardcore = true
			a.confirmHC = false
			a.save()
		} else if rl.IsKeyPressed(rl.KeyN) || rl.IsKeyPressed(rl.KeyEscape) {
			a.confirmHC = false
		}
		for rl.GetCharPressed() > 0 {
		}
		return false
	}
	if rl.IsKeyPressed(rl.KeyEscape) {
		a.save()
		return true
	}
	if rl.IsKeyPressed(rl.KeyTab) {
		a.focus = 1 - a.focus
	}
	if rl.IsKeyPressed(rl.KeyEnter) {
		a.pending = 1
	}
	if a.focus == 0 {
		editField(&a.cfg.Name, 16)
	} else {
		editField(&a.cfg.Server, 64)
	}
	return false
}

func editField(field *string, limit int) {
	for ch := rl.GetCharPressed(); ch > 0; ch = rl.GetCharPressed() {
		if ch >= 32 && len([]rune(*field)) < limit {
			*field += string(rune(ch))
		}
	}
	if rl.IsKeyPressed(rl.KeyBackspace) || rl.IsKeyPressedRepeat(rl.KeyBackspace) {
		if r := []rune(*field); len(r) > 0 {
			*field = string(r[:len(r)-1])
		}
	}
}

var (
	colBg     = rl.NewColor(4, 3, 4, 255)
	colText   = rl.NewColor(200, 192, 182, 255)
	colDim    = rl.NewColor(110, 104, 98, 255)
	colFaint  = rl.NewColor(80, 78, 76, 255)
	colBlood  = rl.NewColor(160, 20, 20, 255)
	colBtn    = rl.NewColor(18, 17, 20, 255)
	colBtnRed = rl.NewColor(100, 18, 18, 255)
)

func drawBackdrop(w, h int32) {
	rl.ClearBackground(colBg)
	rl.DrawCircleGradient(rl.NewVector2(float32(w/2), float32(h/2)), float32(h)*0.7, rl.NewColor(28, 12, 12, 255), colBg)
	drawVignette(0.9)
}

func (a *app) drawMenu() {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	drawBackdrop(w, h)
	cx := w / 2
	top := max(20, h/2-300)
	textC("ROULETTE RUSSE", cx, top, 64, colBlood)
	textC("Une balle. Six chambres. On se passe le revolver.", cx, top+75, 20, colDim)

	y := top + 140
	field("Pseudo", a.cfg.Name, cx, y, a.focus == 0, func() { a.focus = 0 })
	field("Serveur central (ip:port)", a.cfg.Server, cx, y+80, a.focus == 1, func() { a.focus = 1 })

	by := y + 170
	if button("Se connecter", cx-310, by, 300, 50, colBtnRed) {
		a.pending = 1
	}
	if button("Lancer le serveur ici", cx+10, by, 300, 50, rl.NewColor(30, 28, 32, 255)) {
		a.pending = 2
	}

	hc := "Mode HARDCORE : ON (si je perds, mon PC s'éteint)"
	hcCol := rl.NewColor(120, 12, 12, 255)
	if !a.cfg.Hardcore {
		hc = "Mode HARDCORE : OFF (démo, rien ne se passe sur mon PC)"
		hcCol = colBtn
	}
	if button(hc, cx-310, by+70, 620, 44, hcCol) && !a.warnFirst && !a.confirmHC {
		if a.cfg.Hardcore {
			a.cfg.Hardcore = false
			a.save()
		} else {
			a.confirmHC = true
		}
	}
	if a.err != "" {
		textC(a.err, cx, by+140, 20, rl.NewColor(255, 110, 110, 255))
	}
	textC("Pseudo, serveur et mode sont gardés pour la prochaine fois.", cx, by+180, 16, colFaint)
	textC("TAB : changer de champ   ENTRÉE : se connecter   F11 : plein écran   ÉCHAP : quitter", cx, h-40, 16, colFaint)

	if a.warnFirst {
		warningBox(w, h, "MODE HARDCORE ACTIVÉ PAR DÉFAUT", []string{
			"Si la balle tombe sur toi, ce PC s'éteint IMMÉDIATEMENT,",
			"sans demander, en forçant la fermeture des applications.",
			"Tout travail non sauvegardé sera PERDU.",
			"Ça ne touche que TON PC, jamais celui des autres.",
			"",
			"ENTRÉE : je garde le hardcore      D : passer en mode démo",
		})
	} else if a.confirmHC {
		warningBox(w, h, "ATTENTION - MODE HARDCORE", []string{
			"Si la balle tombe sur toi, ce PC s'éteint IMMÉDIATEMENT,",
			"sans demander, en forçant la fermeture des applications.",
			"Tout travail non sauvegardé sera PERDU.",
			"Ça ne touche que TON PC, jamais celui des autres.",
			"",
			"O / Y : j'accepte        N / ÉCHAP : annuler",
		})
	}
}

func warningBox(w, h int32, title string, lines []string) {
	cx := w / 2
	rl.DrawRectangle(0, 0, w, h, rl.Fade(rl.Black, 0.92))
	bx, bw := cx-360, int32(720)
	rl.DrawRectangle(bx, h/2-150, bw, 300, rl.NewColor(18, 5, 5, 255))
	rl.DrawRectangleLines(bx, h/2-150, bw, 300, rl.NewColor(140, 20, 20, 255))
	textC(title, cx, h/2-130, 30, rl.Red)
	for i, l := range lines {
		col := rl.RayWhite
		if i == len(lines)-1 {
			col = rl.Gold
		}
		textC(l, cx, h/2-70+int32(i)*32, 20, col)
	}
}

// ------------------------------------------------------------ room browser

func (a *app) updateBrowser() {
	for {
		select {
		case m := <-a.c.In:
			switch m.T {
			case "welcome":
				a.myID = m.ID
			case "rooms":
				a.rooms = m.Rooms
			case "error":
				a.err = m.Text
			case "joined":
				a.err = ""
				a.enterGame(m.Room, m.Spin)
				return // the game reads the next messages
			case "disconnected":
				a.disconnect()
				a.scr = scrMenu
				a.err = "Connexion perdue avec le serveur"
				return
			}
			continue
		default:
		}
		break
	}
	if rl.IsKeyPressed(rl.KeyEscape) {
		a.disconnect()
		a.scr = scrMenu
		return
	}
	editField(&a.roomName, 20)
	if rl.IsKeyPressed(rl.KeyEnter) {
		a.c.Send(Msg{T: "join", Room: a.roomName, Spin: a.cfg.Spin})
	}
}

func (a *app) drawBrowser() {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	drawBackdrop(w, h)
	cx := w / 2
	top := max(20, h/2-320)
	textC("SALLES", cx, top, 48, colBlood)
	sub := "Connecté à " + a.c.Addr + " en tant que " + a.cfg.Name
	if a.srv != nil {
		if ips := localIPs(); len(ips) > 0 {
			sub = fmt.Sprintf("Serveur lancé ici : les autres se connectent à %s:%s", ips[0], a.srvPort)
		}
	}
	textC(sub, cx, top+58, 18, colDim)

	// open rooms
	ly := top + 100
	rl.DrawText("Salles ouvertes (clic pour rejoindre)", cx-310, ly, 18, colFaint)
	ly += 26
	if len(a.rooms) == 0 {
		textC("Aucune salle pour l'instant : crée la tienne ci-dessous.", cx, ly+20, 18, colFaint)
	}
	for i, r := range a.rooms {
		if i >= 6 {
			break
		}
		state := "en attente"
		switch r.Phase {
		case "playing":
			state = "partie en cours"
		case "over":
			state = "terminée"
		}
		barrel := "1/6 à chaque tir"
		if !r.Spin {
			barrel = "classique"
		}
		label := fmt.Sprintf("%s   -   %d/%d joueurs   -   %s   -   %s", r.Name, r.Players, maxPlayers, state, barrel)
		col := colBtn
		if r.Phase == "playing" || r.Players >= maxPlayers {
			col = rl.NewColor(10, 10, 12, 255)
		}
		if button(label, cx-310, ly+int32(i)*48, 620, 42, col) {
			a.c.Send(Msg{T: "join", Room: r.Name})
		}
	}

	// create
	cy := top + 440
	field("Nouvelle salle (ou nom d'une salle existante)", a.roomName, cx, cy, true, func() {})
	spinTxt := "Barillet tourné à chaque tir : 1/6"
	if !a.cfg.Spin {
		spinTxt = "Barillet classique"
	}
	if button(spinTxt, cx-310, cy+78, 300, 44, colBtn) {
		a.cfg.Spin = !a.cfg.Spin
		a.save()
	}
	if button("Créer / rejoindre", cx+10, cy+78, 300, 44, colBtnRed) {
		a.c.Send(Msg{T: "join", Room: a.roomName, Spin: a.cfg.Spin})
	}
	if a.err != "" {
		textC(a.err, cx, cy+140, 20, rl.NewColor(255, 110, 110, 255))
	}
	mode := "mode démo"
	if a.cfg.Hardcore {
		mode = "HARDCORE : si je perds, mon PC s'éteint"
	}
	textC(mode, cx, cy+172, 18, colBlood)
	textC("ENTRÉE : créer / rejoindre   ÉCHAP : se déconnecter", cx, h-40, 16, colFaint)
}

// ------------------------------------------------------------ widgets

func field(label, val string, cx, y int32, focused bool, onClick func()) {
	rl.DrawText(label, cx-310, y, 18, rl.NewColor(95, 90, 88, 255))
	r := rl.NewRectangle(float32(cx-310), float32(y+24), 620, 40)
	col := rl.NewColor(14, 13, 16, 255)
	if focused {
		col = rl.NewColor(22, 20, 24, 255)
	}
	rl.DrawRectangleRec(r, col)
	if focused {
		rl.DrawRectangleLinesEx(r, 2, rl.NewColor(130, 25, 25, 255))
	}
	cursor := ""
	if focused && int(rl.GetTime()*2)%2 == 0 {
		cursor = "_"
	}
	rl.DrawText(val+cursor, cx-300, y+33, 22, rl.RayWhite)
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(rl.GetMousePosition(), r) {
		onClick()
	}
}

func button(label string, x, y, w, h int32, col rl.Color) bool {
	r := rl.NewRectangle(float32(x), float32(y), float32(w), float32(h))
	hover := rl.CheckCollisionPointRec(rl.GetMousePosition(), r)
	if hover {
		col = rl.NewColor(uint8(min(255, int(col.R)+22)), uint8(min(255, int(col.G)+18)), uint8(min(255, int(col.B)+18)), 255)
	}
	rl.DrawRectangleRec(r, col)
	rl.DrawRectangleLinesEx(r, 1, rl.NewColor(50, 40, 40, 255))
	size := int32(20)
	for size > 12 && rl.MeasureText(label, size) > w-20 {
		size--
	}
	textC(label, x+w/2, y+h/2-size/2, size, colText)
	return hover && rl.IsMouseButtonPressed(rl.MouseButtonLeft)
}
