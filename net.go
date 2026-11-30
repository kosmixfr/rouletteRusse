package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxPlayers   = 6
	shotDuration = 2800 * time.Millisecond // suspense + reveal, then the server resolves the turn
)

// PlayerInfo is what every client knows about a player.
type PlayerInfo struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Alive    bool   `json:"alive"`
	Seat     int    `json:"seat"`
	Hardcore bool   `json:"hardcore"`
	Gone     bool   `json:"gone"`
}

// RoomInfo is one line of the room browser.
type RoomInfo struct {
	Name    string `json:"name"`
	Players int    `json:"players"`
	Phase   string `json:"phase"`
	Spin    bool   `json:"spin"`
}

// Msg is the single message type of the protocol (one JSON object per line).
//
//	client -> server: hello{name,hardcore}, join{room,spin}, leave, start, pull
//	server -> client: welcome{id}, rooms{rooms}, joined{room,spin}, state, shot, error{text}
type Msg struct {
	T        string       `json:"t"`
	ID       int          `json:"id,omitempty"`
	Name     string       `json:"name,omitempty"`
	Hardcore bool         `json:"hardcore,omitempty"`
	Room     string       `json:"room,omitempty"`
	Rooms    []RoomInfo   `json:"rooms,omitempty"`
	Players  []PlayerInfo `json:"players,omitempty"`
	Phase    string       `json:"phase,omitempty"` // lobby | playing | over
	Turn     int          `json:"turn,omitempty"`
	Shooter  int          `json:"shooter,omitempty"`
	Bang     bool         `json:"bang,omitempty"`
	Winner   int          `json:"winner,omitempty"`
	Chambers int          `json:"chambers,omitempty"`
	Spin     bool         `json:"spin,omitempty"`
	Text     string       `json:"text,omitempty"`
}

// ---------------------------------------------------------------- central server

// sConn is one connected client. It is in at most one room at a time.
type sConn struct {
	id       int
	name     string
	hardcore bool
	conn     net.Conn
	out      chan Msg
	closed   bool
	room     *Room
}

func (c *sConn) send(m Msg) {
	if c.closed {
		return
	}
	select {
	case c.out <- m:
	default: // client too slow: drop it
		c.conn.Close()
	}
}

// Server is the central server: it accepts every player and holds all the rooms.
// A single mutex protects everything (rooms are small and few).
type Server struct {
	mu     sync.Mutex
	ln     net.Listener
	conns  map[*sConn]bool
	rooms  map[string]*Room
	nextID int
}

func StartServer(addr string) (*Server, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, conns: map[*sConn]bool{}, rooms: map[string]*Room{}, nextID: 1}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(c)
		}
	}()
	return s, nil
}

func (s *Server) Close() { s.ln.Close() }

func cleanName(name string, max int, def string) string {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > max {
		name = string(r[:max])
	}
	if name == "" {
		name = def
	}
	return name
}

func (s *Server) handle(nc net.Conn) {
	defer nc.Close()
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 4096), 64*1024)
	nc.SetReadDeadline(time.Now().Add(10 * time.Second))
	if !sc.Scan() {
		return
	}
	var hello Msg
	if json.Unmarshal(sc.Bytes(), &hello) != nil || hello.T != "hello" {
		return
	}
	nc.SetReadDeadline(time.Time{})

	s.mu.Lock()
	c := &sConn{id: s.nextID, name: cleanName(hello.Name, 16, "Anonyme"), hardcore: hello.Hardcore, conn: nc, out: make(chan Msg, 64)}
	s.nextID++
	s.conns[c] = true
	go writer(nc, c.out)
	c.send(Msg{T: "welcome", ID: c.id})
	c.send(s.roomList())
	s.mu.Unlock()

	for sc.Scan() {
		var m Msg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		s.mu.Lock()
		switch m.T {
		case "join":
			s.join(c, m.Room, m.Spin)
		case "leave":
			s.leave(c)
		case "rooms":
			c.send(s.roomList())
		case "start":
			if r := c.room; r != nil && r.isHost(c) && (r.phase == "lobby" || r.phase == "over") {
				r.start()
				s.pushRooms()
			}
		case "pull":
			if c.room != nil {
				c.room.pull(c)
			}
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	s.leave(c)
	delete(s.conns, c)
	c.closed = true
	close(c.out)
	s.mu.Unlock()
}

func (s *Server) join(c *sConn, name string, spin bool) {
	if c.room != nil {
		s.leave(c)
	}
	name = cleanName(name, 20, "Salle de "+c.name)
	r := s.rooms[strings.ToLower(name)]
	if r == nil {
		r = &Room{srv: s, name: name, phase: "lobby", spin: spin}
		s.rooms[strings.ToLower(name)] = r
	}
	if r.phase == "playing" {
		c.send(Msg{T: "error", Text: "« " + r.name + " » : partie en cours, attends la fin"})
		return
	}
	r.purgeGone()
	if r.activeCount() >= maxPlayers {
		c.send(Msg{T: "error", Text: "« " + r.name + " » : table pleine"})
		return
	}
	c.room = r
	r.members = append(r.members, &member{info: PlayerInfo{ID: c.id, Name: c.name, Alive: true, Hardcore: c.hardcore}, c: c})
	r.reseat()
	c.send(Msg{T: "joined", Room: r.name, Spin: r.spin})
	r.broadcastState()
	s.pushRooms()
}

func (s *Server) leave(c *sConn) {
	r := c.room
	if r == nil {
		return
	}
	c.room = nil
	r.disconnect(c)
	if r.activeCount() == 0 {
		delete(s.rooms, strings.ToLower(r.name))
	}
	s.pushRooms()
}

func (s *Server) roomList() Msg {
	m := Msg{T: "rooms", Rooms: []RoomInfo{}}
	for _, r := range s.rooms {
		m.Rooms = append(m.Rooms, RoomInfo{Name: r.name, Players: r.activeCount(), Phase: r.phase, Spin: r.spin})
	}
	sort.Slice(m.Rooms, func(i, j int) bool { return strings.ToLower(m.Rooms[i].Name) < strings.ToLower(m.Rooms[j].Name) })
	return m
}

// pushRooms sends the room list to everybody who is browsing (not in a room).
func (s *Server) pushRooms() {
	m := s.roomList()
	for c := range s.conns {
		if c.room == nil {
			c.send(m)
		}
	}
}

func writer(c net.Conn, out chan Msg) {
	enc := json.NewEncoder(c)
	for m := range out {
		c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if enc.Encode(m) != nil {
			c.Close()
			for range out {
			}
			return
		}
	}
}

// ---------------------------------------------------------------- room (one table)

type member struct {
	info PlayerInfo
	c    *sConn
}

type Room struct {
	srv     *Server
	name    string
	members []*member
	phase   string
	turn    int
	busy    bool
	spin    bool // spin the cylinder before every pull: constant 1/6
	bullet  int
	chamber int
	winner  int
}

func (r *Room) activeCount() int {
	n := 0
	for _, p := range r.members {
		if !p.info.Gone {
			n++
		}
	}
	return n
}

func (r *Room) isHost(c *sConn) bool {
	for _, q := range r.members {
		if !q.info.Gone {
			return q.c == c
		}
	}
	return false
}

func (r *Room) reseat() {
	for i, p := range r.members {
		p.info.Seat = i
	}
}

// purgeGone forgets the players that left (only between games).
func (r *Room) purgeGone() {
	kept := r.members[:0]
	for _, p := range r.members {
		if !p.info.Gone {
			kept = append(kept, p)
		}
	}
	r.members = kept
	r.reseat()
}

func (r *Room) broadcast(m Msg) {
	for _, p := range r.members {
		if !p.info.Gone {
			p.c.send(m)
		}
	}
}

func (r *Room) broadcastState() {
	m := Msg{T: "state", Room: r.name, Phase: r.phase, Turn: r.turn, Winner: r.winner, Spin: r.spin, Chambers: r.chambersLeft()}
	for _, p := range r.members {
		m.Players = append(m.Players, p.info)
	}
	r.broadcast(m)
}

func (r *Room) chambersLeft() int {
	if r.spin {
		return 6
	}
	return 6 - r.chamber
}

func (r *Room) reload() {
	r.bullet = rand.IntN(6)
	r.chamber = 0
}

func (r *Room) start() {
	r.purgeGone() // drop the players that left (their PC is probably off...)
	if len(r.members) < 2 {
		r.broadcastState()
		return
	}
	for _, p := range r.members {
		p.info.Alive = true
	}
	r.phase = "playing"
	r.winner = 0
	r.busy = false
	r.reload()
	r.turn = r.members[rand.IntN(len(r.members))].info.ID
	r.broadcastState()
}

func (r *Room) pull(c *sConn) {
	p := r.byID(c.id)
	if p == nil || r.phase != "playing" || r.busy || p.info.ID != r.turn || !p.info.Alive {
		return
	}
	r.busy = true
	var bang bool
	if r.spin {
		bang = rand.IntN(6) == 0
	} else {
		bang = r.chamber == r.bullet
		r.chamber++
	}
	r.broadcast(Msg{T: "shot", Shooter: p.info.ID, Bang: bang, Chambers: r.chambersLeft()})
	id := p.info.ID
	time.AfterFunc(shotDuration, func() {
		r.srv.mu.Lock()
		defer r.srv.mu.Unlock()
		r.resolve(id, bang)
	})
}

func (r *Room) resolve(shooter int, bang bool) {
	r.busy = false
	if bang {
		if p := r.byID(shooter); p != nil {
			p.info.Alive = false
		}
		r.reload()
	}
	r.advance(shooter)
	r.broadcastState()
	r.srv.pushRooms()
}

// advance passes the revolver to the next living player, or ends the game.
func (r *Room) advance(from int) {
	if r.phase != "playing" {
		return
	}
	alive := 0
	last := 0
	for _, p := range r.members {
		if p.info.Alive {
			alive++
			last = p.info.ID
		}
	}
	if alive <= 1 {
		r.phase = "over"
		r.winner = last
		r.turn = 0
		return
	}
	idx := 0
	for i, p := range r.members {
		if p.info.ID == from {
			idx = i
		}
	}
	for k := 1; k <= len(r.members); k++ {
		q := r.members[(idx+k)%len(r.members)]
		if q.info.Alive {
			r.turn = q.info.ID
			return
		}
	}
}

// prevAlive returns the living player seated just before id, so that
// advance(prevAlive(id)) keeps the turn on id.
func (r *Room) prevAlive(id int) int {
	idx := 0
	for i, p := range r.members {
		if p.info.ID == id {
			idx = i
		}
	}
	n := len(r.members)
	for k := 1; k <= n; k++ {
		q := r.members[(idx-k+n)%n]
		if q.info.Alive {
			return q.info.ID
		}
	}
	return id
}

func (r *Room) byID(id int) *member {
	for _, p := range r.members {
		if p.info.ID == id && !p.info.Gone {
			return p
		}
	}
	return nil
}

// disconnect removes c from the table (it left the room or the server).
func (r *Room) disconnect(c *sConn) {
	p := r.byID(c.id)
	if p == nil {
		return
	}
	if r.phase != "playing" {
		for i, q := range r.members {
			if q == p {
				r.members = append(r.members[:i], r.members[i+1:]...)
				break
			}
		}
		r.reseat()
		r.broadcastState()
		return
	}
	p.info.Gone = true
	p.info.Alive = false
	if !r.busy {
		if r.turn == p.info.ID {
			r.advance(p.info.ID)
		} else if cur := r.byID(r.turn); cur != nil && cur.info.Alive {
			r.advance(r.prevAlive(r.turn)) // only ends the game if one player is left
		}
	}
	r.broadcastState()
}

// ---------------------------------------------------------------- client

type Client struct {
	conn net.Conn
	In   chan Msg
	mu   sync.Mutex
	enc  *json.Encoder
	Addr string
}

func Dial(addr, name string, hardcore bool) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, In: make(chan Msg, 128), enc: json.NewEncoder(conn), Addr: addr}
	if err := c.enc.Encode(Msg{T: "hello", Name: name, Hardcore: hardcore}); err != nil {
		conn.Close()
		return nil, err
	}
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 4096), 1024*1024)
		for sc.Scan() {
			var m Msg
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				c.In <- m
			}
		}
		c.In <- Msg{T: "disconnected"}
	}()
	return c, nil
}

func (c *Client) Send(m Msg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := c.enc.Encode(m); err != nil {
		fmt.Println("send:", err)
	}
}

func (c *Client) Close() { c.conn.Close() }

func localIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && !ip.IP.IsLoopback() && ip.IP.To4() != nil {
			out = append(out, ip.IP.String())
		}
	}
	return out
}
