package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// recorder stands in for the virtual devices, so the tests run on any system.
type recorder struct {
	keys    map[int]uint32
	pads    map[string]padState // the ones plugged in, by name
	history []string
}

type testKeyboard struct {
	r      *recorder
	player int
}

func (k testKeyboard) set(held uint32) { k.r.keys[k.player] = held }
func (k testKeyboard) close()          {}

type testPad struct {
	r    *recorder
	name string
}

func (p testPad) set(s padState) { p.r.pads[p.name] = s }
func (p testPad) close() {
	delete(p.r.pads, p.name)
	p.r.history = append(p.r.history, "-"+p.name)
}

func testServer(t *testing.T) (*server, *recorder, string) {
	r := &recorder{keys: map[int]uint32{}, pads: map[string]padState{}}
	s, err := newServer(devices{
		func(player int) (keyboard, error) { return testKeyboard{r, player}, nil },
		func(kind, name string) (pad, error) {
			r.pads[name] = padState{}
			r.history = append(r.history, "+"+name)
			return testPad{r, name}, nil
		}}, 1.0/60, "secret")
	if err != nil {
		t.Fatal(err)
	}
	go s.drive()
	web := httptest.NewServer(s.handler())
	t.Cleanup(func() { s.close(); web.Close() })
	return s, r, web.URL
}

type phone struct {
	t    *testing.T
	conn *websocket.Conn
}

func join(t *testing.T, url, id string) phone {
	t.Helper()
	conn, _, err := websocket.Dial(context.Background(), fmt.Sprintf("%s/ws?k=secret&id=%s", url, id), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return phone{t, conn}
}

func (p phone) send(raw string) {
	p.t.Helper()
	if err := p.conn.Write(context.Background(), websocket.MessageText, []byte(raw)); err != nil {
		p.t.Fatal(err)
	}
}

func (p phone) read() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, raw, err := p.conn.Read(ctx)
	return raw, err
}

// say sends a state and returns the answer, so the state has been acted on.
func (p phone) say(raw string) (a answer) {
	p.t.Helper()
	p.send(raw)
	got, err := p.read()
	if err != nil || json.Unmarshal(got, &a) != nil {
		p.t.Fatal(err, string(got))
	}
	return a
}

func (s *server) look(f func()) { s.mu.Lock(); defer s.mu.Unlock(); f() }

func TestPagesAndKey(t *testing.T) {
	s, _, url := testServer(t)
	for path, want := range map[string]int{"/": 200, "/pad.js": 200, "/track": 200, "/join.svg?k=secret": 404,
		"/ws?k=wrong": 403, "/ws": 403, "/watch?k=": 403, "/join.svg": 403, "/web/phone.html": 404} {
		r, err := http.Get(url + path)
		if err != nil || r.StatusCode != want {
			t.Errorf("%s: %v, want %d", path, r.StatusCode, want)
		}
	}
	s.setLink("https://192.0.2.5:8765/?k=secret")
	if r, _ := http.Get(url + "/join.svg?k=secret"); r.StatusCode != 200 {
		t.Error("no QR code for the next player")
	}
}

func TestPlayers(t *testing.T) {
	s, r, url := testServer(t)
	one, two := join(t, url, "one"), join(t, url, "two")
	one.say(`{"mode":"xbox"}`)
	if a := two.say(`{"mode":"xbox","steer":1,"buttons":["east","nonsense"]}`); a.Player != 2 || a.Phones != 2 {
		t.Fatal(a)
	}
	s.look(func() {
		if p := r.pads["Phonetroller Gamepad 2"]; p.lx != 1 || p.buttons != bEast || r.pads["Phonetroller Gamepad"] != (padState{}) {
			t.Error(r.pads)
		}
	})
	two.send(`{"player":1}`)
	if a := two.say(`{"mode":"xbox","buttons":["south"]}`); a.Player != 1 {
		t.Error("did not become player 1", a)
	}
	two.conn.Close(websocket.StatusNormalClosure, "")
	time.Sleep(50 * time.Millisecond)
	s.look(func() {
		if r.pads["Phonetroller Gamepad"] != (padState{}) {
			t.Error("buttons left held after leaving")
		}
	})
	if a := join(t, url, "two").say(`{"mode":"xbox"}`); a.Player != 1 {
		t.Error("did not get its place back")
	}
	join(t, url, "three").say(`{"mode":"xbox"}`)
	join(t, url, "four").say(`{"mode":"xbox"}`)
	if _, err := join(t, url, "five").read(); websocket.CloseStatus(err) != 4001 {
		t.Error("fifth phone was let in:", err)
	}
	again := join(t, url, "one")
	if _, err := one.read(); websocket.CloseStatus(err) != 4000 {
		t.Error("the same phone's older tab was not closed:", err)
	}
	if a := again.say(`{"mode":"xbox"}`); a.Player != 2 || a.Phones != 4 {
		t.Error(a)
	}
}

func TestRename(t *testing.T) {
	s, r, url := testServer(t)
	one, two := join(t, url, "one"), join(t, url, "two")
	one.say(`{"mode":"xbox"}`)
	two.say(`{"mode":"xbox"}`)
	one.send(`{"name":"  Ada\u0000's   pad\n"}`)
	one.say(`{"mode":"xbox","buttons":["south"]}`)
	s.look(func() {
		if s.players[0].out.name != "Ada's pad" || s.players[1].out.name != "" {
			t.Error("name not taken on by that phone alone")
		}
		if !padNames {
			if len(r.history) != 2 {
				t.Error("unplugged for a name nobody can see:", r.history)
			}
			return
		}
		if got := strings.Join(r.history, " "); got != "+Phonetroller Gamepad +Phonetroller Gamepad 2 -Phonetroller Gamepad +Ada's pad" {
			t.Error(got)
		}
		if r.pads["Ada's pad"].buttons != bSouth {
			t.Error("renamed controller does not respond")
		}
	})
	before := 0
	s.look(func() { before = len(r.history) })
	one.send(`{"name":"Ada's pad"}`) // as on every reconnect
	one.say(`{"mode":"xbox"}`)
	s.look(func() {
		if len(r.history) != before {
			t.Error("unplugged although the name is the same")
		}
	})
	two.send(`{"player":1}`) // the name follows its phone
	two.say(`{"mode":"xbox"}`)
	s.look(func() {
		if s.players[0].out.name != "" || s.players[1].out.name != "Ada's pad" {
			t.Error("name did not move with its phone")
		}
	})
	for in, want := range map[string]string{strings.Repeat("é", 50): strings.Repeat("é", 30), strings.Repeat("🏁", 30): strings.Repeat("🏁", 19), " \t": ""} {
		if got := cleanName(in); got != want {
			t.Errorf("%q became %q", in, got)
		}
	}
}

func TestKeysAndFailsafe(t *testing.T) {
	s, r, url := testServer(t)
	one := join(t, url, "one")
	hold := func(raw string, d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
			one.say(raw)
		}
	}
	keys := func() (k uint32) { s.look(func() { k = r.keys[1] }); return }
	hold(`{"mode":"arrows","steer":-1,"gas":1,"buttons":["handbrake"]}`, 400*time.Millisecond)
	if k := keys(); k != 1<<keyLeft|1<<keyUp|1<<keySpace {
		t.Errorf("held %b", k)
	}
	hold(`{"mode":"wasd","steer":1,"brake":1}`, 400*time.Millisecond)
	if k := keys(); k != 1<<keyD|1<<keyS {
		t.Errorf("held %b", k)
	}
	time.Sleep(500 * time.Millisecond) // silence
	if k := keys(); k != 0 {
		t.Errorf("still held after the phone went quiet: %b", k)
	}
	for _, junk := range []string{"{", "[]", "null", `{"mode":"x"}`, `{"player":9}`, `{"player":1.5}`, `{"player":"1"}`, `{"name":5}`,
		`{"steer":1}`} {
		one.send(junk)
	}
	one.say(`{"mode":"arrows","steer":"a","gas":null,"buttons":[[1],"KEY_A"]}`)
}

func TestPS4Swap(t *testing.T) {
	s, r, url := testServer(t)
	one := join(t, url, "one")
	one.say(`{"mode":"ps4","gas":0.5}`)
	one.say(`{"mode":"gamepad","pad":"ps4","steer":1,"buttons":["camera"]}`)
	s.look(func() {
		if got := strings.Join(r.history, " "); got != "+Phonetroller Gamepad -Phonetroller Gamepad +Phonetroller PS4 Controller" {
			t.Error(got)
		}
		if p := r.pads["Phonetroller PS4 Controller"]; p.lx != 1 || p.buttons != bWest || p.gas != 0 {
			t.Error(p)
		}
	})
}

// The values ViGEmBus's own headers give, for Windows.
func TestWindowsReports(t *testing.T) {
	all := padState{lx: -1, ly: 1, rx: .5, ry: -1, gas: 1, brake: .2, buttons: bSouth | bNorth | bUp | bRight | bHome | bStart}
	if got, want := xusbReport(all), [12]byte{0x19, 0x94, 51, 255, 0x01, 0x80, 0x01, 0x80, 0x00, 0x40, 0xff, 0x7f}; got != want {
		t.Errorf("xbox % x, want % x", got, want)
	}
	if got, want := ds4Report(all), [10]byte{0, 255, 192, 0, 0xa1, 0x2c, 1, 51, 255, 0}; got != want {
		t.Errorf("ps4 % x, want % x", got, want)
	}
	if got, want := ds4Report(padState{}), [10]byte{128, 128, 128, 128, 8}; got != want {
		t.Errorf("ps4 at rest % x, want % x", got, want)
	}
}
