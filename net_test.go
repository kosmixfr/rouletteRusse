package main

import (
	"testing"
	"time"
)

// playRoom plays a full game in one room with the given clients and returns the winner.
func playRoom(t *testing.T, cs []*Client, room string, done chan<- string) {
	ids := map[*Client]int{}
	joined := 0
	for _, c := range cs {
		c.Send(Msg{T: "join", Room: room})
	}
	deadline := time.After(60 * time.Second)
	started := false
	for {
		for _, c := range cs {
		drain:
			for {
				select {
				case m := <-c.In:
					switch m.T {
					case "welcome":
						ids[c] = m.ID
					case "error":
						done <- room + ": error " + m.Text
						return
					case "joined":
						if m.Room != room {
							done <- "joined wrong room " + m.Room
							return
						}
						joined++
					case "state":
						if m.Room != room {
							done <- "state from another room " + m.Room
							return
						}
						if !started && len(m.Players) == len(cs) && c == cs[0] {
							started = true
							c.Send(Msg{T: "start"})
						}
						if m.Phase == "over" && c == cs[0] {
							if m.Winner == 0 {
								done <- room + ": no winner"
							} else {
								done <- ""
							}
							return
						} else if m.Phase == "playing" && m.Turn == ids[c] {
							c.Send(Msg{T: "pull"})
						}
					}
				default:
					break drain
				}
			}
		}
		select {
		case <-deadline:
			done <- room + ": timeout"
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestRooms(t *testing.T) {
	srv, err := StartServer("127.0.0.1:7799")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	dial := func(n string) *Client {
		c, err := Dial("127.0.0.1:7799", n, false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a := []*Client{dial("A"), dial("B"), dial("C")}
	b := []*Client{dial("D"), dial("E")}
	done := make(chan string, 2)
	go playRoom(t, a, "Cave", done)
	go playRoom(t, b, "Grenier", done)
	for i := 0; i < 2; i++ {
		if msg := <-done; msg != "" {
			t.Fatal(msg)
		}
	}

	// a browsing client sees both rooms
	w := dial("W")
	defer w.Close()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case m := <-w.In:
			if m.T == "rooms" {
				if len(m.Rooms) != 2 || m.Rooms[0].Name != "Cave" || m.Rooms[1].Name != "Grenier" || m.Rooms[0].Players != 3 {
					t.Fatalf("rooms = %+v", m.Rooms)
				}
				return
			}
		case <-timeout:
			t.Fatal("no room list")
		}
	}
}
