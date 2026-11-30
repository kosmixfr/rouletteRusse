package main

import (
	"fmt"
	"math"
	"math/rand/v2"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	tableRadius = 2.2
	tableHeight = 1.0
	seatDist    = 3.0
	revealAt    = 1.4 // seconds of suspense before the hammer falls
)

var playerColors = []rl.Color{
	rl.NewColor(200, 60, 60, 255), rl.NewColor(60, 120, 210, 255), rl.NewColor(70, 170, 90, 255),
	rl.NewColor(210, 170, 50, 255), rl.NewColor(150, 80, 190, 255), rl.NewColor(50, 180, 180, 255),
}

type particle struct {
	pos, vel rl.Vector3
	life     float32
}

type shotAnim struct {
	shooter  int
	bang     bool
	t        float32
	revealed bool
}

type Game struct {
	c        *Client
	room     string
	hosting  bool // the central server runs on this PC
	srvPort  string
	myID     int
	hardcore bool
	spin     bool

	players  []PlayerInfo
	phase    string
	turn     int
	winner   int
	chambers int

	shot         *shotAnim
	dying        map[int]float32 // player id -> time since the shot (fall animation)
	parts        []particle
	flash        float32
	shake        float32
	recoil       float32
	hammer       float32
	drum         float32
	gunPos       rl.Vector3
	gunYaw       float32
	gunRoll      float32
	restYaw      float32
	lookYaw      float32 // mouse look (captured cursor), radians
	lookPitch    float32
	disconnected bool
	time         float32
	status       string
	lost         bool
	lostT        float32
	offAfter     int // frames to draw before powering off (hardcore loser)
	offErr       string
	quit         bool

	sClick, sBang, sTick, sBeat rl.Sound
}

func NewGame(c *Client, hardcore bool) *Game {
	g := &Game{c: c, hardcore: hardcore, dying: map[int]float32{}, phase: "lobby",
		gunPos: rl.NewVector3(0, tableHeight+0.08, 0), gunRoll: 90}
	g.sClick = genSound(0.09, func(t float32) float32 {
		return (rand.Float32()*2-1)*expf(-t*260) + sinf(2*math.Pi*2400*t)*expf(-t*120)*0.5
	})
	g.sBang = genSound(1.2, func(t float32) float32 {
		return (rand.Float32()*2-1)*expf(-t*7)*0.9 + sinf(2*math.Pi*55*t)*expf(-t*5)
	})
	g.sTick = genSound(0.03, func(t float32) float32 {
		return sinf(2*math.Pi*1700*t) * expf(-t*180) * 0.4
	})
	g.sBeat = genSound(0.25, func(t float32) float32 {
		return sinf(2*math.Pi*48*t) * expf(-t*18) * 0.9
	})
	return g
}

func (g *Game) player(id int) *PlayerInfo {
	for i := range g.players {
		if g.players[i].ID == id {
			return &g.players[i]
		}
	}
	return nil
}

func (g *Game) me() *PlayerInfo { return g.player(g.myID) }

func (g *Game) isHost() bool {
	for _, p := range g.players {
		if !p.Gone {
			return p.ID == g.myID
		}
	}
	return false
}

// ------------------------------------------------------------ network

func (g *Game) handle(m Msg) {
	switch m.T {
	case "welcome":
		g.myID = m.ID
		g.spin = m.Spin
	case "error":
		g.status = m.Text
	case "disconnected":
		g.disconnected = true
		if !g.lost {
			g.status = "Connexion perdue avec le serveur - ÉCHAP pour revenir au menu"
		}
	case "state":
		wasPhase := g.phase
		g.players = m.Players
		if m.Room != "" {
			g.room = m.Room
		}
		g.phase = m.Phase
		g.turn = m.Turn
		g.winner = m.Winner
		g.spin = m.Spin
		g.chambers = m.Chambers
		if g.shot != nil && g.shot.t >= revealAt {
			g.shot = nil
		}
		if m.Phase == "playing" && wasPhase != "playing" { // new round: everybody stands up
			g.dying = map[int]float32{}
			g.parts = nil
		}
		for _, p := range g.players {
			if !p.Alive && m.Phase != "lobby" {
				if _, ok := g.dying[p.ID]; !ok {
					g.dying[p.ID] = 10 // already down
				}
			}
		}
	case "shot":
		g.shot = &shotAnim{shooter: m.Shooter, bang: m.Bang}
		g.chambers = m.Chambers
		g.hammer = 0
	}
}

// ------------------------------------------------------------ geometry

func (g *Game) seatAngle(seat int) float64 {
	n := len(g.players)
	if n == 0 {
		n = 1
	}
	// rotate the table so that my seat is always in front of the camera
	mySeat := 0
	if me := g.me(); me != nil {
		mySeat = me.Seat
	}
	return math.Pi/2 + 2*math.Pi*float64(seat-mySeat)/float64(n)
}

func (g *Game) seatFrame(seat int) (pos, dir, tan rl.Vector3) {
	a := g.seatAngle(seat)
	dir = rl.NewVector3(float32(math.Cos(a)), 0, float32(math.Sin(a)))
	tan = rl.NewVector3(float32(-math.Sin(a)), 0, float32(math.Cos(a)))
	pos = rl.Vector3Scale(dir, seatDist)
	return
}

func headPos(seatPos rl.Vector3) rl.Vector3 { return rl.Vector3Add(seatPos, rl.NewVector3(0, 2.35, 0)) }

// ------------------------------------------------------------ update

func (g *Game) Update(dt float32) {
	g.time += dt
	for {
		select {
		case m := <-g.c.In:
			g.handle(m)
			continue
		default:
		}
		break
	}

	g.flash = maxf(0, g.flash-dt*2.5)
	g.shake = maxf(0, g.shake-dt*1.2)
	g.recoil = maxf(0, g.recoil-dt*3)
	for id := range g.dying {
		g.dying[id] += dt
	}

	if g.lost {
		g.lostT += dt
	}

	// shot animation
	if s := g.shot; s != nil {
		prev := s.t
		s.t += dt
		if s.t < revealAt {
			speed := 900 * (1 - s.t/revealAt)
			before := int(g.drum / 60)
			g.drum += speed * dt
			if int(g.drum/60) != before {
				rl.PlaySound(g.sTick)
			}
			g.hammer = minf(1, s.t/(revealAt*0.8))
			if int(prev*2.2) != int(s.t*2.2) {
				rl.PlaySound(g.sBeat)
			}
		} else if !s.revealed {
			s.revealed = true
			g.hammer = 0
			if s.bang {
				rl.PlaySound(g.sBang)
				g.flash = 1
				g.shake = 0.5
				g.recoil = 1
				g.dying[s.shooter] = 0
				if p := g.player(s.shooter); p != nil {
					head := headPos(func() rl.Vector3 { pp, _, _ := g.seatFrame(p.Seat); return pp }())
					_, _, tan := g.seatFrame(p.Seat)
					for i := 0; i < 70; i++ {
						v := rl.Vector3Add(rl.Vector3Scale(tan, -1.5-rand.Float32()*2.5),
							rl.NewVector3(rand.Float32()*2-1, rand.Float32()*2, rand.Float32()*2-1))
						g.parts = append(g.parts, particle{pos: head, vel: v, life: 1.5 + rand.Float32()})
					}
				}
				if s.shooter == g.myID {
					g.lost = true
					g.lostT = 0
					if g.hardcore {
						g.offAfter = 2
					}
				}
			} else {
				rl.PlaySound(g.sClick)
				g.recoil = 0.15
			}
		}
	}

	// particles
	alive := g.parts[:0]
	for _, p := range g.parts {
		p.life -= dt
		p.vel.Y -= 9.8 * dt
		p.pos = rl.Vector3Add(p.pos, rl.Vector3Scale(p.vel, dt))
		if p.pos.Y < tableHeight+0.02 && rl.Vector2Length(rl.NewVector2(p.pos.X, p.pos.Z)) < tableRadius {
			p.pos.Y = tableHeight + 0.02
			p.vel = rl.Vector3{}
		} else if p.pos.Y < 0.01 {
			p.pos.Y = 0.01
			p.vel = rl.Vector3{}
		}
		if p.life > 0 || p.vel == (rl.Vector3{}) {
			alive = append(alive, p)
		}
	}
	if len(alive) > 600 {
		alive = alive[len(alive)-600:]
	}
	g.parts = alive

	// gun pose
	targetPos := rl.NewVector3(0, tableHeight+0.08, 0)
	g.restYaw += dt * 15
	targetYaw := g.restYaw
	targetRoll := float32(90)
	holder := 0
	if g.phase == "playing" {
		holder = g.turn
		if g.shot != nil {
			holder = g.shot.shooter
			if g.shot.bang && g.shot.t > revealAt+0.5 {
				holder = 0 // dropped on the table
			}
		}
	}
	if p := g.player(holder); p != nil && holder == g.myID {
		seat, dir, tan := g.seatFrame(p.Seat)
		pos, aim := g.myGunFrame(seat, dir, tan)
		targetPos = rl.Vector3Add(pos, rl.Vector3Add(rl.Vector3Scale(aim, -g.recoil*0.4), rl.NewVector3(0, g.recoil*0.25, 0)))
		targetYaw = float32(math.Atan2(float64(-aim.Z), float64(aim.X)) * 180 / math.Pi)
		targetRoll = 0
		if g.shot == nil {
			g.restYaw = targetYaw
		}
	} else if p := g.player(holder); p != nil && holder != 0 {
		seat, _, tan := g.seatFrame(p.Seat)
		head := headPos(seat)
		targetPos = rl.Vector3Add(head, rl.Vector3Add(rl.Vector3Scale(tan, 1.12), rl.NewVector3(0, -0.04, 0)))
		a := g.seatAngle(p.Seat)
		targetYaw = float32((math.Pi/2 - a) * 180 / math.Pi)
		targetRoll = 0
		// recoil: kick away from the head and up
		targetPos = rl.Vector3Add(targetPos, rl.Vector3Add(rl.Vector3Scale(tan, g.recoil*0.5), rl.NewVector3(0, g.recoil*0.3, 0)))
		if g.shot == nil {
			g.restYaw = targetYaw
		}
	}
	k := 1 - expf(-dt*6)
	g.gunPos = rl.Vector3Lerp(g.gunPos, targetPos, k)
	g.gunYaw += angleDelta(g.gunYaw, targetYaw) * k
	g.gunRoll += (targetRoll - g.gunRoll) * k

	// mouse look: the cursor is captured, I turn my head with the mouse
	if rl.IsCursorHidden() {
		d := rl.GetMouseDelta()
		g.lookYaw = maxf(-1.4, minf(1.4, g.lookYaw-d.X*0.0022))
		g.lookPitch = maxf(-0.8, minf(0.7, g.lookPitch-d.Y*0.0022))
	}

	// input
	if g.phase == "playing" && g.turn == g.myID && g.shot == nil && !g.lost {
		if rl.IsKeyPressed(rl.KeySpace) || rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			g.c.Send(Msg{T: "pull"})
		}
	}
	if (g.phase == "lobby" || g.phase == "over") && g.isHost() && rl.IsKeyPressed(rl.KeyEnter) {
		g.c.Send(Msg{T: "start"})
	}
	if rl.IsKeyPressed(rl.KeyEscape) {
		g.quit = true
	}
}

// ------------------------------------------------------------ draw

func (g *Game) Draw() {
	if g.lost && g.hardcore {
		g.drawPowerOff()
		return
	}

	cam := g.camera()

	rl.ClearBackground(rl.NewColor(4, 3, 4, 255))
	rl.BeginMode3D(cam)
	g.drawRoom()
	for _, p := range g.players {
		g.drawPlayer(p)
	}
	g.drawRevolver()
	for _, p := range g.parts {
		rl.DrawCube(p.pos, 0.05, 0.05, 0.05, rl.NewColor(140, 0, 0, 255))
	}
	if g.flash > 0.6 && g.shot != nil {
		muzzle := g.gunLocalToWorld(rl.NewVector3(0.8, 0.05, 0))
		rl.DrawSphere(muzzle, 0.25*g.flash, rl.NewColor(255, 220, 120, 230))
	}
	g.drawLightCone()
	rl.EndMode3D()

	drawVignette(0.9)
	g.drawLabels(cam)
	g.drawHUD()

	if g.flash > 0 {
		rl.DrawRectangle(0, 0, int32(rl.GetScreenWidth()), int32(rl.GetScreenHeight()), rl.Fade(rl.NewColor(255, 240, 220, 255), g.flash*0.5))
	}
	if g.lost {
		g.drawDemoDeath()
	}
}

// camera is the first-person view from my own seat: eyes at head height, looking at the
// table, the mouse lets me glance around a little.
func (g *Game) camera() rl.Camera3D {
	seat, dir, tan := g.seatFrame(0)
	if me := g.me(); me != nil {
		seat, dir, tan = g.seatFrame(me.Seat)
	}
	in := rl.Vector3Negate(dir)
	eye := rl.Vector3Add(headPos(seat), rl.Vector3Add(rl.Vector3Scale(in, 0.12), rl.NewVector3(0, 0.08, 0)))

	// look direction: toward the table centre, offset by the mouse position
	yaw := g.lookYaw                                      // radians, positive = toward my left (+tan)
	pitch := -0.36 + g.lookPitch + 0.015*sinf(g.time*1.3) // breathing
	roll := float32(0)

	// shot at my own temple: the head jerks sideways, then slumps onto the table
	if t, ok := g.dying[g.myID]; ok {
		f := minf(1, t*2.5)
		f = 1 - (1-f)*(1-f)
		eye = rl.Vector3Add(eye, rl.Vector3Add(rl.Vector3Scale(in, f*0.9), rl.NewVector3(0, -f*1.0, 0)))
		pitch -= f * 0.6
		roll = f * 0.5
	}
	// my turn: the cold barrel tightens my focus a bit
	fov := float32(72)
	if g.gunHolder() == g.myID {
		fov -= 6 * g.hammer
	}

	cy, sy := float32(math.Cos(float64(yaw))), float32(math.Sin(float64(yaw)))
	cp, sp := float32(math.Cos(float64(pitch))), float32(math.Sin(float64(pitch)))
	horiz := rl.Vector3Add(rl.Vector3Scale(in, cy), rl.Vector3Scale(tan, sy))
	fwd := rl.Vector3Add(rl.Vector3Scale(horiz, cp), rl.NewVector3(0, sp, 0))
	right := rl.Vector3Normalize(rl.Vector3CrossProduct(fwd, rl.NewVector3(0, 1, 0)))
	up := rl.Vector3Add(rl.Vector3Scale(rl.NewVector3(0, 1, 0), float32(math.Cos(float64(roll)))), rl.Vector3Scale(right, float32(math.Sin(float64(roll)))))

	if g.shake > 0 {
		s := g.shake * 0.12
		eye = rl.Vector3Add(eye, rl.NewVector3((rand.Float32()*2-1)*s, (rand.Float32()*2-1)*s, (rand.Float32()*2-1)*s))
	}
	return rl.Camera3D{Position: eye, Target: rl.Vector3Add(eye, fwd), Up: up, Fovy: fov, Projection: rl.CameraPerspective}
}

func (g *Game) drawRoom() {
	// floor: almost black planks
	rl.DrawPlane(rl.NewVector3(0, 0, 0), rl.NewVector2(30, 30), rl.NewColor(17, 12, 10, 255))
	for i := -7; i <= 7; i++ {
		rl.DrawCube(rl.NewVector3(float32(i)*2, 0.005, 0), 0.03, 0.01, 30, rl.NewColor(9, 6, 5, 255))
	}
	// pool of light on the floor under the table
	rl.DrawCylinder(rl.NewVector3(0, 0.008, 0), tableRadius+1.6, tableRadius+1.6, 0.002, 48, rl.NewColor(30, 22, 16, 255))
	// walls fading into the dark
	wallCol := rl.NewColor(10, 8, 9, 255)
	rl.DrawCube(rl.NewVector3(0, 4, -9), 18, 8, 0.2, wallCol)
	rl.DrawCube(rl.NewVector3(0, 4, 9), 18, 8, 0.2, wallCol)
	rl.DrawCube(rl.NewVector3(-9, 4, 0), 0.2, 8, 18, wallCol)
	rl.DrawCube(rl.NewVector3(9, 4, 0), 0.2, 8, 18, wallCol)
	// table: dark wooden rim, deep green felt, a leg
	rl.DrawCylinder(rl.NewVector3(0, tableHeight-0.12, 0), tableRadius+0.1, tableRadius+0.1, 0.12, 48, rl.NewColor(42, 22, 12, 255))
	rl.DrawCylinder(rl.NewVector3(0, tableHeight-0.01, 0), tableRadius-0.05, tableRadius-0.05, 0.02, 48, rl.NewColor(12, 46, 26, 255))
	rl.DrawCylinder(rl.NewVector3(0, tableHeight, 0), 1.2, 1.2, 0.012, 48, rl.NewColor(18, 62, 34, 255)) // brighter spot under the lamp
	rl.DrawCylinder(rl.NewVector3(0, 0, 0), 0.25, 0.35, tableHeight-0.12, 16, rl.NewColor(28, 16, 10, 255))
	rl.DrawCylinder(rl.NewVector3(0, 0, 0), 0.9, 0.9, 0.06, 24, rl.NewColor(28, 16, 10, 255))
	// hanging lamp + faint, flickering light cone
	rl.DrawCylinderEx(rl.NewVector3(0, 9, 0), rl.NewVector3(0, 5.2, 0), 0.02, 0.02, 6, rl.NewColor(8, 8, 8, 255))
	rl.DrawCylinder(rl.NewVector3(0, 4.7, 0), 0.15, 0.7, 0.5, 24, rl.NewColor(18, 22, 18, 255))
	flick := 0.85 + 0.15*sinf(g.time*23)*sinf(g.time*7.3)
	rl.DrawSphere(rl.NewVector3(0, 4.72, 0), 0.14, rl.NewColor(255, uint8(200*flick), uint8(120*flick), 255))
}

// drawLightCone is drawn last and without writing depth, so it never hides what is behind it.
func (g *Game) drawLightCone() {
	flick := 0.85 + 0.15*sinf(g.time*23)*sinf(g.time*7.3)
	rl.DrawRenderBatchActive()
	rl.DisableDepthMask()
	rl.BeginBlendMode(rl.BlendAdditive)
	c := uint8(10 * flick)
	rl.DrawCylinder(rl.NewVector3(0, tableHeight, 0), tableRadius+0.4, 0.6, 3.7, 32, rl.NewColor(c+4, c, c/2, 255))
	rl.EndBlendMode()
	rl.DrawRenderBatchActive()
	rl.EnableDepthMask()
}

// drawVignette darkens the screen edges.
func drawVignette(strength float32) {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	dark := rl.Fade(rl.Black, strength)
	clear := rl.Fade(rl.Black, 0)
	bw, bh := w/4, h/3
	rl.DrawRectangleGradientH(0, 0, bw, h, dark, clear)
	rl.DrawRectangleGradientH(w-bw, 0, bw, h, clear, dark)
	rl.DrawRectangleGradientV(0, 0, w, bh, dark, clear)
	rl.DrawRectangleGradientV(0, h-bh, w, bh, clear, dark)
}

func (g *Game) drawPlayer(p PlayerInfo) {
	seat, dir, tan := g.seatFrame(p.Seat)
	col := playerColors[p.Seat%len(playerColors)]
	// a bit darker: everyone sits in the shadow of the lamp
	col = rl.NewColor(uint8(int(col.R)*55/100), uint8(int(col.G)*55/100), uint8(int(col.B)*55/100), 255)
	if p.Gone && p.Alive {
		col = rl.NewColor(60, 60, 60, 255)
	}
	if p.ID == g.myID {
		g.drawMyself(seat, dir, tan, col)
		return
	}
	// chair
	chair := rl.Vector3Add(seat, rl.Vector3Scale(dir, 0.35))
	rl.DrawCube(rl.NewVector3(chair.X, 0.85, chair.Z), 0.9, 0.1, 0.9, rl.NewColor(55, 32, 18, 255))
	back := rl.Vector3Add(chair, rl.Vector3Scale(dir, 0.45))
	rl.DrawCylinderEx(rl.NewVector3(back.X, 0.85, back.Z), rl.NewVector3(back.X, 2.2, back.Z), 0.06, 0.06, 6, rl.NewColor(55, 32, 18, 255))
	for _, s := range []float32{-0.4, 0.4} {
		leg := rl.Vector3Add(chair, rl.Vector3Scale(tan, s))
		rl.DrawCylinderEx(rl.NewVector3(leg.X, 0, leg.Z), rl.NewVector3(leg.X, 0.85, leg.Z), 0.05, 0.05, 6, rl.NewColor(45, 26, 15, 255))
	}

	// body: falls forward onto the table when dead
	fall := float32(0)
	if t, ok := g.dying[p.ID]; ok {
		fall = minf(1, t*2.5)
		fall = 1 - (1-fall)*(1-fall)
	}
	rl.PushMatrix()
	rl.Translatef(seat.X, 0.9, seat.Z)
	a := g.seatAngle(p.Seat)
	// rotate around the tangent axis, toward the table (-dir)
	rl.Rotatef(fall*62, tan.X, tan.Y, tan.Z)
	rl.DrawCylinder(rl.NewVector3(0, 0, 0), 0.42, 0.5, 1.15, 16, col)
	rl.DrawSphere(rl.NewVector3(0, 1.45, 0), 0.33, skin)
	// eyes look toward the table
	in := rl.NewVector3(-float32(math.Cos(a)), 0, -float32(math.Sin(a)))
	for _, s := range []float32{-0.12, 0.12} {
		e := rl.Vector3Add(rl.NewVector3(0, 1.5, 0), rl.Vector3Add(rl.Vector3Scale(in, 0.3), rl.Vector3Scale(tan, s)))
		if fall > 0.5 {
			rl.DrawCube(e, 0.09, 0.02, 0.09, rl.Black) // x_x
		} else {
			rl.DrawSphere(e, 0.05, rl.Black)
		}
	}
	// free arm resting on the table
	sh := rl.Vector3Add(rl.NewVector3(0, 1.0, 0), rl.Vector3Scale(tan, -0.45))
	hand := rl.Vector3Add(sh, rl.Vector3Add(rl.Vector3Scale(in, 0.8), rl.NewVector3(0, -0.85, 0)))
	rl.DrawCylinderEx(sh, hand, 0.11, 0.09, 8, col)
	rl.PopMatrix()

	// arm holding the revolver
	if g.gunHolder() == p.ID && fall < 0.3 {
		shoulder := rl.Vector3Add(rl.NewVector3(seat.X, 1.95, seat.Z), rl.Vector3Scale(tan, 0.42))
		grip := g.gunLocalToWorld(rl.NewVector3(-0.12, -0.2, 0))
		elbow := rl.Vector3Add(rl.Vector3Lerp(shoulder, grip, 0.5), rl.Vector3Add(rl.Vector3Scale(tan, 0.25), rl.NewVector3(0, -0.35, 0)))
		rl.DrawCylinderEx(shoulder, elbow, 0.11, 0.1, 8, col)
		rl.DrawCylinderEx(elbow, grip, 0.1, 0.08, 8, col)
		rl.DrawSphere(grip, 0.1, skin)
	}

	// turn marker
	if g.phase == "playing" && g.turn == p.ID {
		pulse := 0.8 + 0.2*sinf(g.time*5)
		rl.DrawCircle3D(rl.NewVector3(seat.X, 0.02, seat.Z), 0.9*pulse, rl.NewVector3(1, 0, 0), 90, rl.Gold)
		rl.DrawCircle3D(rl.NewVector3(seat.X, 0.03, seat.Z), 0.85*pulse, rl.NewVector3(1, 0, 0), 90, rl.Gold)
	}
}

var skin = rl.NewColor(150, 118, 95, 255)

// myGunFrame is where my own hand holds the revolver: at my right temple, pulled a bit
// forward so that I can see it at the edge of my view.
func (g *Game) myGunFrame(seat, dir, tan rl.Vector3) (pos, aim rl.Vector3) {
	in := rl.Vector3Negate(dir)
	head := headPos(seat)
	pos = rl.Vector3Add(head, rl.Vector3Add(rl.Vector3Add(rl.Vector3Scale(tan, -0.75), rl.Vector3Scale(in, 0.85)), rl.NewVector3(0, -0.25, 0)))
	temple := rl.Vector3Add(head, rl.Vector3Add(rl.Vector3Add(rl.Vector3Scale(tan, -0.2), rl.Vector3Scale(in, 0.05)), rl.NewVector3(0, -0.25, 0)))
	return pos, rl.Vector3Normalize(rl.Vector3Subtract(temple, pos))
}

// drawMyself draws only what I can see of my own body: my hands.
func (g *Game) drawMyself(seat, dir, tan rl.Vector3, col rl.Color) {
	if _, dead := g.dying[g.myID]; dead {
		return
	}
	in := rl.Vector3Negate(dir)
	// left hand resting on the felt
	elbow := rl.Vector3Add(seat, rl.Vector3Add(rl.Vector3Add(rl.Vector3Scale(in, 0.55), rl.Vector3Scale(tan, 0.5)), rl.NewVector3(0, tableHeight+0.15, 0)))
	hand := rl.Vector3Add(seat, rl.Vector3Add(rl.Vector3Add(rl.Vector3Scale(in, 1.25), rl.Vector3Scale(tan, 0.3)), rl.NewVector3(0, tableHeight+0.06, 0)))
	rl.DrawCylinderEx(elbow, hand, 0.09, 0.075, 10, col)
	rl.DrawSphere(hand, 0.085, skin)
	// right arm up to the revolver
	if g.gunHolder() == g.myID {
		shoulder := rl.Vector3Add(headPos(seat), rl.Vector3Add(rl.Vector3Scale(tan, -0.45), rl.NewVector3(0, -0.6, 0)))
		grip := g.gunLocalToWorld(rl.NewVector3(-0.12, -0.2, 0))
		mid := rl.Vector3Add(rl.Vector3Lerp(shoulder, grip, 0.5), rl.Vector3Add(rl.Vector3Scale(tan, -0.15), rl.NewVector3(0, -0.15, 0)))
		rl.DrawCylinderEx(shoulder, mid, 0.1, 0.09, 10, col)
		rl.DrawCylinderEx(mid, grip, 0.09, 0.07, 10, col)
		rl.DrawSphere(grip, 0.085, skin)
	}
}

func (g *Game) gunHolder() int {
	if g.phase != "playing" {
		return 0
	}
	if g.shot != nil {
		if g.shot.bang && g.shot.t > revealAt+0.5 {
			return 0
		}
		return g.shot.shooter
	}
	return g.turn
}

// gunLocalToWorld applies the same transform as drawRevolver (translate, yaw, roll).
func (g *Game) gunLocalToWorld(v rl.Vector3) rl.Vector3 {
	r := float64(g.gunRoll) * math.Pi / 180
	v = rl.NewVector3(v.X, v.Y*float32(math.Cos(r))-v.Z*float32(math.Sin(r)), v.Y*float32(math.Sin(r))+v.Z*float32(math.Cos(r)))
	y := float64(g.gunYaw) * math.Pi / 180
	v = rl.NewVector3(v.X*float32(math.Cos(y))+v.Z*float32(math.Sin(y)), v.Y, -v.X*float32(math.Sin(y))+v.Z*float32(math.Cos(y)))
	return rl.Vector3Add(g.gunPos, v)
}

func (g *Game) drawRevolver() {
	steel := rl.NewColor(70, 72, 78, 255)
	dark := rl.NewColor(35, 36, 40, 255)
	wood := rl.NewColor(110, 60, 30, 255)

	rl.PushMatrix()
	rl.Translatef(g.gunPos.X, g.gunPos.Y, g.gunPos.Z)
	rl.Rotatef(g.gunYaw, 0, 1, 0)
	rl.Rotatef(g.gunRoll, 1, 0, 0)
	// recoil tilts the muzzle up
	rl.Rotatef(g.recoil*35, 0, 0, 1)

	// frame
	rl.DrawCube(rl.NewVector3(0.08, 0.03, 0), 0.36, 0.12, 0.07, steel)
	rl.DrawCube(rl.NewVector3(0.22, 0.1, 0), 0.12, 0.05, 0.06, steel)
	// barrel
	rl.DrawCylinderEx(rl.NewVector3(0.2, 0.06, 0), rl.NewVector3(0.8, 0.06, 0), 0.035, 0.035, 12, steel)
	rl.DrawCylinderEx(rl.NewVector3(0.2, 0.015, 0), rl.NewVector3(0.55, 0.015, 0), 0.022, 0.022, 8, dark)
	rl.DrawCube(rl.NewVector3(0.77, 0.1, 0), 0.03, 0.03, 0.015, dark) // front sight
	// cylinder (drum) with 6 chambers, spins during the suspense
	rl.DrawCylinderEx(rl.NewVector3(-0.04, 0.03, 0), rl.NewVector3(0.18, 0.03, 0), 0.095, 0.095, 18, dark)
	for i := 0; i < 6; i++ {
		ang := (float64(g.drum) + float64(i)*60) * math.Pi / 180
		y := 0.03 + 0.06*float32(math.Cos(ang))
		z := 0.06 * float32(math.Sin(ang))
		rl.DrawCylinderEx(rl.NewVector3(0.181, y, z), rl.NewVector3(0.19, y, z), 0.022, 0.022, 8, rl.Black)
		rl.DrawCylinderEx(rl.NewVector3(-0.05, y, z), rl.NewVector3(-0.041, y, z), 0.022, 0.022, 8, rl.Black)
	}
	// hammer: cocks back during the suspense
	rl.PushMatrix()
	rl.Translatef(-0.1, 0.08, 0)
	rl.Rotatef(g.hammer*45, 0, 0, 1)
	rl.DrawCube(rl.NewVector3(0, 0.04, 0), 0.04, 0.09, 0.03, dark)
	rl.PopMatrix()
	// trigger + guard
	rl.DrawCube(rl.NewVector3(0.03, -0.08, 0), 0.025, 0.08, 0.02, dark)
	rl.DrawCube(rl.NewVector3(0.04, -0.13, 0), 0.16, 0.02, 0.025, steel)
	// grip
	rl.PushMatrix()
	rl.Translatef(-0.12, -0.05, 0)
	rl.Rotatef(-18, 0, 0, 1)
	rl.DrawCube(rl.NewVector3(0, -0.12, 0), 0.11, 0.26, 0.075, wood)
	rl.PopMatrix()
	rl.PopMatrix()
}

func (g *Game) drawLabels(cam rl.Camera3D) {
	fwd := rl.Vector3Subtract(cam.Target, cam.Position)
	for _, p := range g.players {
		if p.ID == g.myID {
			continue // that's me: shown in the HUD
		}
		seat, _, _ := g.seatFrame(p.Seat)
		at := rl.Vector3Add(seat, rl.NewVector3(0, 3.0, 0))
		if rl.Vector3DotProduct(rl.Vector3Subtract(at, cam.Position), fwd) <= 0 {
			continue // behind me
		}
		sp := rl.GetWorldToScreen(at, cam)
		name := p.Name
		col := rl.NewColor(200, 195, 185, 255)
		if !p.Alive && g.phase != "lobby" {
			col = rl.NewColor(200, 60, 60, 255)
			name += " - MORT"
		}
		if p.Gone {
			name += " [déco]"
		}
		textC(name, int32(sp.X), int32(sp.Y), 22, col)
		tag, tc := "démo", rl.LightGray
		if p.Hardcore {
			tag, tc = "HARDCORE", rl.NewColor(255, 80, 80, 255)
		}
		textC(tag, int32(sp.X), int32(sp.Y)+24, 16, tc)
	}
}

func (g *Game) drawHUD() {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	rl.DrawRectangle(0, 0, w, 44, rl.Fade(rl.Black, 0.85))
	rl.DrawRectangle(0, 44, w, 1, rl.NewColor(90, 15, 15, 255))
	mode := "Barillet tourné à chaque tir (1/6)"
	if !g.spin {
		mode = fmt.Sprintf("Barillet classique : %d chambre(s) restante(s)", g.chambers)
	}
	rl.DrawText("ROULETTE RUSSE", 16, 12, 22, rl.NewColor(170, 25, 25, 255))
	if w > 1000 {
		rl.DrawText(mode, 230, 14, 18, rl.NewColor(120, 115, 110, 255))
	}
	right := "mode démo"
	rc := rl.NewColor(100, 100, 100, 255)
	if g.hardcore {
		right, rc = "HARDCORE : si tu perds, ton PC s'éteint", rl.NewColor(220, 50, 50, 255)
	}
	if me := g.me(); me != nil {
		right = me.Name + "  ·  " + right
	}
	rl.DrawText(right, w-rl.MeasureText(right, 18)-16, 14, 18, rc)

	msg, sub := "", ""
	switch g.phase {
	case "lobby":
		msg = fmt.Sprintf("Salle « %s » : %d joueur(s) à table", g.room, len(g.players))
		if g.isHost() {
			if len(g.players) >= 2 {
				sub = "ENTRÉE pour lancer la partie"
			} else {
				sub = "En attente d'au moins un autre joueur..."
			}
		} else {
			sub = "En attente que le chef de salle lance la partie..."
		}
		srv := g.c.Addr
		if g.hosting {
			if ips := localIPs(); len(ips) > 0 {
				srv = ips[0] + ":" + g.srvPort
			}
		}
		sub += fmt.Sprintf("   |   Serveur %s, salle « %s »", srv, g.room)
	case "playing":
		if g.shot != nil {
			if p := g.player(g.shot.shooter); p != nil {
				if !g.shot.revealed {
					msg = p.Name + " appuie sur la détente..."
				} else if g.shot.bang {
					msg = "PAN ! " + p.Name + " est mort."
				} else {
					msg = "Clic. " + p.Name + " survit."
				}
			}
		} else if g.turn == g.myID {
			msg = "À TOI. Le revolver est contre ta tempe."
			sub = "ESPACE ou clic : appuyer sur la détente"
		} else if p := g.player(g.turn); p != nil {
			msg = "Au tour de " + p.Name
		}
	case "over":
		if p := g.player(g.winner); p != nil {
			msg = p.Name + " est le dernier survivant !"
		} else {
			msg = "Plus personne."
		}
		if g.isHost() {
			sub = "ENTRÉE pour rejouer avec les joueurs encore connectés"
		}
	}
	if g.status != "" {
		sub = g.status
	}
	rl.DrawRectangleGradientV(0, h-130, w, 40, rl.Fade(rl.Black, 0), rl.Fade(rl.Black, 0.85))
	rl.DrawRectangle(0, h-90, w, 90, rl.Fade(rl.Black, 0.85))
	textC(msg, w/2, h-80, 30, rl.NewColor(215, 208, 198, 255))
	textC(sub, w/2, h-40, 20, rl.NewColor(190, 140, 50, 255))
	rl.DrawText("ÉCHAP : quitter la salle", 12, 56, 16, rl.Fade(rl.RayWhite, 0.25))
	// small crosshair dot, first-person style
	rl.DrawCircle(w/2, h/2, 2, rl.Fade(rl.RayWhite, 0.35))
}

func (g *Game) drawDemoDeath() {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	a := minf(1, g.lostT*3)
	if g.lostT > 4 {
		a = maxf(0.0, 1-(g.lostT-4))
	}
	if a > 0 {
		rl.DrawRectangle(0, 0, w, h, rl.Fade(rl.Black, a))
		textC("TU ES MORT", w/2, h/2-50, 60, rl.Fade(rl.NewColor(200, 30, 30, 255), a))
		textC("(mode démo : en hardcore, ton PC se serait éteint à l'instant)", w/2, h/2+30, 20, rl.Fade(rl.LightGray, a))
	} else {
		textC("ÉLIMINÉ - spectateur", w/2, 70, 26, rl.NewColor(200, 60, 60, 255))
	}
}

func (g *Game) drawPowerOff() {
	w := int32(rl.GetScreenWidth())
	h := int32(rl.GetScreenHeight())
	if g.offErr == "" {
		rl.ClearBackground(rl.NewColor(150, 0, 0, 255))
		textC("PAN.", w/2, h/2-40, 90, rl.White)
		return
	}
	rl.ClearBackground(rl.Black)
	textC("TU ES MORT", w/2, h/2-60, 60, rl.NewColor(200, 30, 30, 255))
	textC("L'extinction a échoué : "+g.offErr, w/2, h/2+20, 20, rl.LightGray)
	textC("Tu t'en sors cette fois. ÉCHAP pour quitter.", w/2, h/2+50, 20, rl.Gray)
}

// AfterFrame runs once the frame is on screen (the red "PAN" frame is shown, then the PC goes off).
func (g *Game) AfterFrame() {
	if g.offAfter > 0 {
		g.offAfter--
		if g.offAfter == 0 {
			if err := shutdownNow(); err != nil {
				g.offErr = err.Error()
			}
		}
	}
}

// ------------------------------------------------------------ helpers

func textC(s string, x, y, size int32, col rl.Color) {
	if s == "" {
		return
	}
	tw := rl.MeasureText(s, size)
	rl.DrawText(s, x-tw/2+2, y+2, size, rl.Fade(rl.Black, float32(col.A)/255*0.8))
	rl.DrawText(s, x-tw/2, y, size, col)
}

func genSound(dur float32, f func(t float32) float32) rl.Sound {
	const sr = 44100
	n := int(dur * sr)
	data := make([]byte, n*2)
	for i := 0; i < n; i++ {
		v := f(float32(i) / sr)
		v = maxf(-1, minf(1, v))
		s := int16(v * 30000)
		data[2*i] = byte(uint16(s))
		data[2*i+1] = byte(uint16(s) >> 8)
	}
	return rl.LoadSoundFromWave(rl.NewWave(uint32(n), sr, 16, 1, data))
}

func angleDelta(from, to float32) float32 {
	d := float32(math.Mod(float64(to-from), 360))
	if d > 180 {
		d -= 360
	} else if d < -180 {
		d += 360
	}
	return d
}

func expf(x float32) float32 { return float32(math.Exp(float64(x))) }
func sinf(x float32) float32 { return float32(math.Sin(float64(x))) }
func minf(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}
func maxf(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
