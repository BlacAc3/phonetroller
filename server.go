package main

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	maxPlayers = 4                      // as many controllers as Windows games can tell apart
	failsafe   = 350 * time.Millisecond // release everything if the phone goes quiet this long
)

//go:embed web
var web embed.FS

// player is one phone and the devices it plays with. The devices stay plugged in if the
// phone drops out.
type player struct {
	number int
	out    *output
	phone  *websocket.Conn
	id     string
	state  state
	seen   time.Time
}

func (p *player) live() bool { return p.phone != nil && time.Since(p.seen) < failsafe }

func (p *player) update(s state) {
	p.state, p.seen = s, time.Now()
	if isKeys(s.mode) {
		p.out.press(s)
	} else { // do not wait for the next frame
		p.out.apply(s, true)
	}
}

func (p *player) frame() {
	if p.live() {
		p.out.apply(p.state, true)
	} else {
		p.out.apply(neutral(p.state.mode, p.state.pad), false)
	}
}

func (p *player) release() {
	p.state, p.seen = neutral(p.state.mode, p.state.pad), time.Time{}
	p.frame()
}

func (p *player) String() string {
	if p.out.name != "" {
		return fmt.Sprintf("Player %d (%s)", p.number, p.out.name)
	}
	return fmt.Sprintf("Player %d", p.number)
}

type server struct {
	token string
	make  devices
	beat  float64 // seconds per screen frame

	mu      sync.Mutex // guards everything below, including all devices
	players []*player
	link    string // the Wi-Fi address other phones can join at
	closed  bool
}

func newServer(make devices, beat float64, token string) (*server, error) {
	s := &server{token: token, make: make, beat: beat}
	return s, s.addPlayer()
}

func (s *server) addPlayer() error {
	number := len(s.players) + 1
	out, err := newOutput(s.make, s.beat, number)
	if err != nil {
		return err
	}
	s.players = append(s.players, &player{number: number, out: out, state: neutral("arrows", "xbox")})
	return nil
}

// seat gives a phone its old place back, else the first empty one, else a new controller.
func (s *server) seat(id string) *player {
	for _, p := range s.players {
		if p.id == id {
			return p
		}
	}
	for _, p := range s.players {
		if p.phone == nil {
			return p
		}
	}
	if len(s.players) == maxPlayers {
		return nil
	}
	if err := s.addPlayer(); err != nil {
		say("No controller for the next player: %v", err)
		return nil
	}
	return s.players[len(s.players)-1]
}

func (s *server) playerOf(phone *websocket.Conn) *player {
	for _, p := range s.players {
		if p.phone == phone {
			return p
		}
	}
	return nil
}

// move changes a phone's player number, swapping with whoever has it. A controller's name
// belongs to its phone, so it moves too.
func (s *server) move(p *player, number int) {
	for len(s.players) < number {
		if err := s.addPlayer(); err != nil {
			say("No controller for player %d: %v", number, err)
			return
		}
	}
	other := s.players[number-1]
	if other == p {
		return
	}
	p.release()
	other.release()
	p.phone, other.phone = other.phone, p.phone
	p.id, other.id = other.id, p.id
	mine, theirs := p.out.name, other.out.name
	p.out.plug(p.out.kind, theirs)
	other.out.plug(other.out.kind, mine)
}

func (s *server) setLink(link string) {
	s.mu.Lock()
	s.link = link
	s.mu.Unlock()
}

// ---- Web

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	file := func(name, kind string) http.HandlerFunc {
		data, err := web.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		// The page says whether this system can show a controller's name.
		text := strings.Replace(string(data), "{{OS}}", runtime.GOOS, 1)
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", kind)
			w.Header().Set("Cache-Control", "no-store")
			io.WriteString(w, text)
		}
	}
	mux.HandleFunc("GET /{$}", file("phone.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /track", file("track.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /pad.js", file("pad.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("GET /join.svg", s.private(s.joinCode))
	mux.HandleFunc("GET /watch", s.private(s.watch))
	mux.HandleFunc("GET /ws", s.private(s.socket))
	return mux
}

func (s *server) private(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("k")), []byte(s.token)) != 1 {
			http.Error(w, "Wrong or missing key. Scan the QR code again.", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *server) httpServer() *http.Server {
	return &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
}

func (s *server) serveTLS(dir, ip string, port int) (stop func(), err error) {
	pair, err := certificate(dir, ip)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", fmt.Sprintf("%s:%d", ip, port))
	if err != nil {
		return nil, err
	}
	// HTTP/1.1 only, which is what WebSockets need.
	secure := tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{pair}, NextProtos: []string{"http/1.1"}})
	h := s.httpServer()
	go h.Serve(secure)
	return func() { h.Close() }, nil
}

// joinCode is the QR code for the next player, to show on a phone that is already in.
func (s *server) joinCode(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	link := s.link
	s.mu.Unlock()
	svg, err := svgQR(link)
	if link == "" || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, svg)
}

// watch tells the test track what the phone is asking for. Read only.
func (s *server) watch(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := conn.CloseRead(r.Context())
	for tick := time.NewTicker(time.Second / 60); ; <-tick.C {
		s.mu.Lock()
		p := s.players[0]
		for _, other := range s.players {
			if other.live() {
				p = other
				break
			}
		}
		now := map[string]any{"live": p.live(), "asked": math.Round(p.out.angle*1e4) / 1e4, "mode": p.state.mode, "game": p.state.game}
		s.mu.Unlock()
		if write(ctx, conn, now) != nil {
			tick.Stop()
			return
		}
	}
}

func write(ctx context.Context, conn *websocket.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, data)
}

type answer struct {
	T      float64 `json:"t"`
	Player int     `json:"player"`
	Phones int     `json:"phones"`
}

func (s *server) socket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	id := r.URL.Query().Get("id")
	if id == "" {
		id = r.RemoteAddr
	}
	s.mu.Lock()
	var p *player
	if !s.closed {
		p = s.seat(id[:min(len(id), 40)])
	}
	if p == nil {
		s.mu.Unlock()
		conn.Close(4001, "all places are taken")
		return
	}
	previous := p.phone
	p.phone, p.id = conn, id[:min(len(id), 40)]
	who := p.String()
	s.mu.Unlock()
	if previous != nil {
		go previous.Close(4000, "opened again on the same phone")
	}
	say("%s connected (%s)", who, r.RemoteAddr)

	var heard atomic.Int64 // when the phone last said anything, in Unix milliseconds
	heard.Store(time.Now().UnixMilli())
	go keepAlive(ctx, conn, &heard)
	for {
		kind, raw, err := conn.Read(ctx)
		if err != nil {
			break
		}
		heard.Store(time.Now().UnixMilli())
		if kind != websocket.MessageText {
			continue
		}
		if reply, ok := s.receive(conn, raw); ok && write(ctx, conn, reply) != nil {
			break
		}
	}

	s.mu.Lock()
	p = s.playerOf(conn)
	if p != nil {
		p.phone = nil
		p.release()
		who = p.String()
	}
	s.mu.Unlock()
	if p != nil {
		say("%s disconnected, everything released", who)
	}
}

// receive acts on one message. Only a message saying what is pressed gets an answer.
func (s *server) receive(conn *websocket.Conn, raw []byte) (answer, bool) {
	m, ok := parse(raw)
	if !ok {
		return answer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.playerOf(conn)
	switch {
	case p == nil || s.closed:
	case m.state != nil:
		p.update(*m.state)
		a := answer{T: m.state.t, Player: p.number}
		for _, other := range s.players {
			a.Phones += b2i(other.phone != nil)
		}
		return a, true
	case m.name != nil:
		p.out.plug(p.out.kind, *m.name)
	default:
		s.move(p, m.player)
	}
	return answer{}, false
}

// keepAlive notices a phone that vanished without saying so. One that is still sending is
// there, whether or not it has got round to answering a ping.
func keepAlive(ctx context.Context, conn *websocket.Conn, heard *atomic.Int64) {
	quiet := func() bool { return time.Now().UnixMilli()-heard.Load() > 2000 }
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
		if !quiet() {
			continue
		}
		ping, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		err := conn.Ping(ping)
		cancel()
		if err != nil && quiet() {
			conn.CloseNow()
			return
		}
	}
}

// drive keeps a steady beat, one step per screen frame, without drifting.
func (s *server) drive() {
	step := time.Duration(s.beat * float64(time.Second))
	for next := time.Now(); ; {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		for _, p := range s.players {
			p.frame()
		}
		s.mu.Unlock()
		next = next.Add(step)
		if time.Since(next) > 100*time.Millisecond {
			next = time.Now()
		}
		time.Sleep(time.Until(next))
	}
}

// close lets go of everything and unplugs the devices.
func (s *server) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	for _, p := range s.players {
		p.out.close()
	}
}

// meters describes every connected phone in one line.
func (s *server) meters() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var here []*player
	for _, p := range s.players {
		if p.phone != nil {
			here = append(here, p)
		}
	}
	width := 21
	if len(here) > 1 {
		width = 9
	}
	var parts []string
	for _, p := range here {
		now := p.state
		if !p.live() {
			now = neutral(now.mode, now.pad)
		}
		bar := []rune(strings.Repeat("·", width))
		bar[width/2+round(now.steer*float64(width/2))] = '█'
		text := fmt.Sprintf("%d: %s [%s]", p.number, now.mode, string(bar))
		if len(here) == 1 {
			text += fmt.Sprintf(" gas %3.0f%% brake %3.0f%%", now.gas*100, now.brake*100)
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, "  ")
}
