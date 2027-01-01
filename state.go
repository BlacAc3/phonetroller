package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Keys the program can press. Nothing a phone sends can reach any other key.
const (
	keyLeft = iota
	keyRight
	keyUp
	keyDown
	keyA
	keyD
	keyW
	keyS
	keySpace
	keyShift
	keyR
	keyC
	keyEnter
	keyEsc
	keyCount
)

// Gamepad buttons by position, so one phone message fits both pads. south is A / cross.
var padButtons = []string{"south", "east", "west", "north", "l1", "r1", "l3", "r3",
	"select", "start", "home", "up", "down", "left", "right"}

const (
	bSouth uint32 = 1 << iota
	bEast
	bWest
	bNorth
	bL1
	bR1
	bL3
	bR3
	bSelect
	bStart
	bHome
	bUp
	bDown
	bLeft
	bRight
)

// Driving mode's own buttons: name -> keyboard key, or gamepad button.
var driveButtons = []struct {
	name string
	key  int
	pad  uint32
}{
	{"handbrake", keySpace, bSouth},
	{"boost", keyShift, bEast},
	{"reset", keyR, bNorth},
	{"camera", keyC, bWest},
	{"enter", keyEnter, bStart},
	{"pause", keyEsc, bSelect},
}

// Keyboard driving modes: left, right, accelerate, brake.
var layouts = map[string][4]int{
	"arrows": {keyLeft, keyRight, keyUp, keyDown},
	"wasd":   {keyA, keyD, keyW, keyS},
}

var modes = []string{"arrows", "wasd", "gamepad", "xbox", "ps4"}

func isKeys(mode string) bool { return mode == "arrows" || mode == "wasd" }
func isPad(mode string) bool  { return mode == "xbox" || mode == "ps4" }

// padState is everything a gamepad shows.
type padState struct {
	lx, ly, rx, ry float64 // -1..1, down is positive
	gas, brake     float64 // right and left trigger
	buttons        uint32
}

// state is what a phone is asking for. buttons are driveButtons (by index) in the
// driving modes and padButtons in the two controller modes.
type state struct {
	mode, pad, game      string
	steer, gas, brake    float64
	ly, rx, ry           float64
	touchGas, touchBrake bool // pressed by finger, which carries a pressure
	buttons              uint32
	t                    float64
}

func neutral(mode, pad string) state { return state{mode: mode, pad: pad, game: "snappy"} }

// padState is the whole controller in Xbox and PS4 mode, the driving part otherwise.
func (s state) padState() padState {
	switch {
	case isPad(s.mode):
		return padState{s.steer, s.ly, s.rx, s.ry, s.gas, s.brake, s.buttons}
	case s.mode != "gamepad":
		return padState{}
	}
	p := padState{s.steer, s.ly, s.rx, s.ry, s.gas, s.brake, 0}
	for i, b := range driveButtons {
		if s.buttons&(1<<i) != 0 {
			p.buttons |= b.pad
		}
	}
	return p
}

// message is anything a phone can send: what it is asking for, or a change of player
// number or controller name.
type message struct {
	state  *state
	player int
	name   *string
}

func parse(raw []byte) (message, bool) {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil || in == nil {
		return message{}, false
	}
	mode, _ := in["mode"].(string)
	if !slices.Contains(modes, mode) {
		if n, ok := in["player"].(float64); ok && n == math.Trunc(n) && n >= 1 && n <= maxPlayers {
			return message{player: int(n)}, true
		}
		if name, ok := in["name"].(string); ok {
			name = cleanName(name)
			return message{name: &name}, true
		}
		return message{}, false
	}
	number := func(key string, low, high float64) float64 {
		v, _ := in[key].(float64)
		return limit(v, low, high)
	}
	has := func(key string) func(string) bool {
		list, _ := in[key].([]any)
		return func(name string) bool {
			return slices.ContainsFunc(list, func(v any) bool { s, ok := v.(string); return ok && s == name })
		}
	}
	s := neutral(mode, "xbox")
	if pad, _ := in["pad"].(string); isPad(pad) {
		s.pad = pad
	}
	if game, _ := in["game"].(string); slices.Contains(gameNames, game) {
		s.game = game
	}
	s.steer, s.gas, s.brake = number("steer", -1, 1), number("gas", 0, 1), number("brake", 0, 1)
	s.ly, s.rx, s.ry = number("ly", -1, 1), number("rx", -1, 1), number("ry", -1, 1)
	s.t = number("t", 0, 1e15)
	touch, pressed := has("touch"), has("buttons")
	s.touchGas, s.touchBrake = touch("gas"), touch("brake")
	if isPad(mode) {
		for i, name := range padButtons {
			if pressed(name) {
				s.buttons |= 1 << i
			}
		}
	} else {
		for i, b := range driveButtons {
			if pressed(b.name) {
				s.buttons |= 1 << i
			}
		}
	}
	return message{state: &s}, true
}

// cleanName makes a phone's controller name safe to show and short enough for the
// system, which allows 79 bytes.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == utf8.RuneError || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	runes := []rune(name)
	if len(runes) > 30 {
		runes = runes[:30]
	}
	for len(string(runes)) > 79 {
		runes = runes[:len(runes)-1]
	}
	return strings.TrimSpace(string(runes))
}
