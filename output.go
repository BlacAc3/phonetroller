package main

import (
	"fmt"
	"math"
)

// keyboard and pad are the virtual devices. Each platform_*.go file provides newKeyboard
// and newPad. Both send only what changed.
type keyboard interface {
	set(held uint32) // one bit per key
	close()
}

type pad interface {
	set(padState)
	close()
}

type nothing struct{}

func (nothing) close() {}

type noKeyboard struct{ nothing }
type noPad struct{ nothing }

func (noKeyboard) set(uint32) {}
func (noPad) set(padState)    {}

// devices makes the virtual devices; the tests and --dry-run swap in their own.
type devices struct {
	keyboard func(player int) (keyboard, error)
	pad      func(kind, name string) (pad, error)
}

var realDevices = devices{newKeyboard, newPad}
var dryDevices = devices{
	func(int) (keyboard, error) { return noKeyboard{}, nil },
	func(string, string) (pad, error) { return noPad{}, nil },
}

// output turns one phone's state into key presses and controller movement.
type output struct {
	make   devices
	frame  float64
	player int

	wheel      wheel
	drivers    map[string]*keyDriver
	angle      float64 // road wheel angle asked for, shown on the test track
	live       bool    // somebody is driving, in this mode and game
	mode, game string

	keyboard   keyboard
	keys       uint32
	pad        pad
	kind, name string // the pad that is plugged in, and the name its owner chose
	gas, brake *pedalKey
}

func newOutput(make devices, frame float64, player int) (*output, error) {
	o := &output{make: make, frame: frame, player: player, kind: "xbox",
		drivers: map[string]*keyDriver{}, gas: newPedalKey(frame), brake: newPedalKey(frame)}
	for _, game := range gameNames {
		o.drivers[game] = newKeyDriver(game, frame)
	}
	var err error
	if o.keyboard, err = make.keyboard(player); err != nil {
		return nil, err
	}
	if o.pad, err = make.pad(o.kind, o.padName()); err != nil {
		o.keyboard.close()
		return nil, err
	}
	return o, nil
}

func (o *output) padName() string {
	if o.name != "" {
		return o.name
	}
	name := "Phonetroller Gamepad"
	if o.kind == "ps4" {
		name = "Phonetroller PS4 Controller"
	}
	if o.player > 1 {
		name = fmt.Sprintf("%s %d", name, o.player)
	}
	return name
}

// plug swaps the pad. Only one is ever plugged in, so a game cannot pick the wrong one,
// and the old one goes first: browsers lose the new pad if the two overlap.
func (o *output) plug(kind, name string) {
	if kind == o.kind && name == o.name {
		return
	}
	replug := kind != o.kind || padNames
	o.kind, o.name = kind, name
	if !replug {
		return // this system cannot show the name, so leave the game alone
	}
	o.pad.close()
	p, err := o.make.pad(kind, o.padName())
	if err != nil {
		say("The controller could not be plugged in: %v", err)
		p = noPad{}
	}
	o.pad = p
}

// steer returns the road wheel angle (-1..1) and the steering key to hold this frame.
func (o *output) steer(s state, live bool) (float64, int) {
	if live != o.live || (live && (s.mode != o.mode || s.game != o.game)) {
		o.live, o.mode, o.game = live, s.mode, s.game // start clean: never act on a stale estimate
		o.wheel = wheel{}
		for _, d := range o.drivers {
			d.reset()
		}
	}
	if !live {
		return 0, 0
	}
	if !isKeys(s.mode) { // exact and immediate: games shape sticks themselves
		return s.steer, 0
	}
	angle := o.wheel.step(s.steer, s.gas, s.brake, o.frame)
	return angle, o.drivers[s.game].step(angle)
}

// apply advances one frame: it works out every key and axis.
func (o *output) apply(s state, live bool) {
	angle, turn := o.steer(s, live)
	o.angle = angle
	var keys uint32
	if layout, ok := layouts[s.mode]; ok {
		if turn < 0 {
			keys |= 1 << layout[0]
		} else if turn > 0 {
			keys |= 1 << layout[1]
		}
		o.gas.press(s.gas, s.touchGas)
		o.brake.press(s.brake, s.touchBrake)
		keys |= uint32(o.gas.step())<<layout[2] | uint32(o.brake.step())<<layout[3]
		keys |= buttonKeys(s)
	}
	kind := s.pad
	if isPad(s.mode) {
		kind = s.mode
	}
	o.plug(kind, o.name)
	o.setKeys(keys)
	o.pad.set(s.padState())
}

// press sends pedals and buttons straight away; steering keys stay on the frame beat.
func (o *output) press(s state) {
	layout, ok := layouts[s.mode]
	if !ok || !o.live || o.mode != s.mode {
		return // apply handles starting up and changing mode
	}
	keys := o.keys & (1<<layout[0] | 1<<layout[1])
	keys |= uint32(o.gas.press(s.gas, s.touchGas)) << layout[2]
	keys |= uint32(o.brake.press(s.brake, s.touchBrake)) << layout[3]
	o.setKeys(keys | buttonKeys(s))
}

func buttonKeys(s state) (keys uint32) {
	for i, b := range driveButtons {
		if s.buttons&(1<<i) != 0 {
			keys |= 1 << b.key
		}
	}
	return keys
}

func (o *output) setKeys(keys uint32) {
	if keys != o.keys {
		o.keys = keys
		o.keyboard.set(keys)
	}
}

func (o *output) close() {
	o.apply(neutral(o.kind, o.kind), false)
	o.keyboard.close()
	o.pad.close()
}

func round(v float64) int { return int(math.RoundToEven(v)) }
