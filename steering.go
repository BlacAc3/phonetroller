package main

import "math"

// Turns the phone's angle into steering that behaves like a real wheel, in two stages.
//
// wheel: hands -> road wheels, as in a car. A little play in the column, the weight of
// the wheel, a ratio that is gentle near the centre and quick towards the lock, and a
// calmer centre as speed rises.
//
// keyDriver: road wheels -> left/right keys. A game does not read a key as an angle;
// holding it winds an internal wheel on, and releasing lets it unwind. keyDriver keeps a
// running copy of that internal wheel, tries the possible key sequences on the copy and
// plays the one that keeps the car turning as the real wheel would.
//
// testdata/steering.json holds the output of the original Python version, which this
// must reproduce exactly.

const (
	play           = 0.012 // free play in the steering column, fraction of full turn
	turnIn         = 150.0 // wheel stiffness in rad/s: how closely it follows the hands
	returning      = 200.0 // stiffer on the way back: tyres help pull the wheel straight
	centreSlow     = 0.80  // sensitivity at the centre when parked
	centreFast     = 0.50  // and flat out
	characteristic = 0.5   // speed (fraction of top) where half of that calming applies
	carLag         = 0.15  // seconds a car takes to answer the wheel
	searchDepth    = 4     // how many key presses or gaps to look ahead

	// Shortest press or gap in seconds, rounded up to whole screen frames. Shorter is
	// smoother, but a game must draw a frame within that time to notice it.
	fine   = 0.016
	steady = 0.033

	maxDoubt = 0.20 // re-sync when the game's wheel may be this far from our copy
	slip     = 0.3  // typical frames gained or lost per key change
)

// gameKind is how a game winds its wheel while a key is held: easing towards full turn
// with a time constant, or at a fixed rate (units per second held, and released).
type gameKind struct {
	ramp      bool
	lag       float64
	on, off   float64
	finePress bool
}

var gameNames = []string{"snappy", "fine", "medium", "slow"}

var games = map[string]gameKind{
	"snappy": {lag: 0.02},
	"fine":   {lag: 0.02, finePress: true},
	"medium": {ramp: true, on: 4.8, off: 4.8},
	"slow":   {ramp: true, on: 2.0, off: 1.0},
}

func limit(v, low, high float64) float64 { return math.Max(low, math.Min(high, v)) }

// wind says where the game's own wheel (-1..1) ends up after dt with this key held.
func (g gameKind) wind(wheel float64, key int, dt float64) float64 {
	if !g.ramp {
		return wheel + (float64(key)-wheel)*(1-math.Exp(-dt/g.lag))
	}
	if key != 0 {
		return limit(wheel+float64(key)*g.on*dt, -1, 1)
	}
	step := g.off * dt
	if math.Abs(wheel) <= step {
		return 0
	}
	return wheel - math.Copysign(step, wheel)
}

type wheel struct{ rim, angle, rate, speed float64 }

// step takes hands (-1..1 of full turn) and returns the road wheel angle, -1..1.
func (w *wheel) step(hands, gas, brake, dt float64) float64 {
	// Estimated speed, as a fraction of top speed, from the pedals alone.
	w.speed += (0.45*gas - 1.2*brake - 0.10 - 0.35*(w.speed*w.speed)) * dt
	w.speed = limit(w.speed, 0, 1)
	// Column play: the rim moves only once the slack is taken up.
	w.rim = math.Max(hands-play, math.Min(hands+play, w.rim))
	if math.Abs(hands) <= play {
		w.rim = 0
	}
	// Critically damped, so it has weight but never overshoots.
	stiff := turnIn
	if math.Abs(w.rim) < math.Abs(w.angle) {
		stiff = returning
	}
	gap, decay := w.angle-w.rim, math.Exp(-stiff*dt)
	push := w.rate + stiff*gap
	w.angle = w.rim + (gap+push*dt)*decay
	w.rate = (w.rate - stiff*push*dt) * decay
	// Aim slightly ahead to cancel most of the delay the weight adds.
	ahead := limit((w.angle+w.rate/stiff)/(1-play), -1, 1)
	// Variable ratio. Full turn always gives full lock, at any speed.
	calm := w.speed * w.speed / (w.speed*w.speed + characteristic*characteristic)
	centre := centreSlow + (centreFast-centreSlow)*calm
	return ahead * (centre + (1-centre)*ahead*ahead)
}

// pedalKey is a gas or brake key. A key is only on or off, so a part-pressed pedal
// becomes taps whose share of time down equals the pressure. Every frame the pressure
// owed is added up and the key follows it.
type pedalKey struct {
	hold, age   int
	key         int
	level, owed float64
}

func framesFor(seconds, frame float64) int {
	return max(1, int(math.Ceil(seconds/frame-0.05)))
}

func newPedalKey(frame float64) *pedalKey { return &pedalKey{hold: framesFor(steady, frame)} }

// press takes a new pressure from the phone. Pressing, flooring and letting go act at once.
func (p *pedalKey) press(level float64, analog bool) int {
	const off, full = 0.05, 0.95
	switch {
	case !analog: // tilt: plain on/off, with a gap so it cannot chatter
		edge := 0.25
		if p.key != 0 {
			edge = 0.15
		}
		p.level, p.key = 0, b2i(level > edge)
	case level <= off || level >= full:
		p.level, p.key = 0, b2i(level >= full)
	default:
		if p.level == 0 { // a pedal already down carries on, otherwise press now
			p.key, p.owed, p.age = 1, 0, 0
		}
		p.level = level
	}
	return p.key
}

// step runs once per screen frame and returns 1 to hold the key for the next one.
func (p *pedalKey) step() int {
	if p.level != 0 {
		p.owed += p.level - float64(p.key)
		p.age++
		if want := b2i(p.owed > 0); p.age >= p.hold && p.key != want {
			p.key, p.age = want, 0
		}
	}
	return p.key
}

// keyDriver steps once per screen frame, on a steady beat. Presses last whole frames, so
// a game that reads keys once a frame sees exactly the length intended. What still slips
// through is tracked as doubt; when that grows, the wheel is taken to a stop, centre or
// full lock, where its position is certain again.
type keyDriver struct {
	game         gameKind
	frame, block float64
	hold         int

	key, wait, age      int
	wheel, drift, doubt float64
	syncing             bool
	sync                int
	past                float64
}

func newKeyDriver(name string, frame float64) *keyDriver {
	g := games[name]
	shortest := steady
	if g.finePress {
		shortest = fine
	}
	d := &keyDriver{game: g, frame: frame, hold: framesFor(shortest, frame)}
	d.block = float64(d.hold) * frame
	d.reset()
	return d
}

func (d *keyDriver) reset() {
	d.key, d.wait, d.age = 0, 0, d.hold
	d.wheel, d.drift, d.doubt, d.past = 0, 0, 0, 0
	d.syncing, d.sync = false, 0
}

// step returns the key to hold for the next frame: -1 left, 0 none, 1 right.
func (d *keyDriver) step(target float64) int {
	before := d.key
	d.wheel = d.game.wind(d.wheel, d.key, d.frame)
	d.drift += (d.wheel - target - d.drift) * (1 - math.Exp(-d.frame/carLag))
	d.wait--
	d.age++
	if !d.game.ramp && d.age >= d.hold {
		d.wait = 0 // free to react on any frame, not only every block
	}
	if d.wait > 0 {
		return d.key
	}
	d.wait = d.hold
	switch {
	case d.game.ramp && d.resync(target):
		d.key = d.sync
	case math.Abs(target) < 0.01 && math.Abs(d.wheel) < 0.2:
		d.key = 0 // straight ahead: let go
	default:
		_, d.key = d.search(d.wheel, d.drift, d.key, target, searchDepth)
	}
	if d.key != before {
		d.age = 0
		if d.game.ramp {
			d.doubt = math.Hypot(d.doubt, slip*d.game.on*d.frame)
		}
	}
	return d.key
}

// resync runs the wheel to a stop, and a little past in case the copy is off.
func (d *keyDriver) resync(target float64) bool {
	if !d.syncing {
		if d.doubt < maxDoubt {
			return false
		}
		d.syncing, d.sync = true, 0
		rate := d.game.off
		if math.Abs(target) >= 0.5 {
			d.sync, rate = -1, d.game.on
			if target > 0 {
				d.sync = 1
			}
		}
		d.past = 2 * d.doubt / rate
	}
	if d.sync != 0 && float64(d.sync)*target < 0.3 { // the driver changed their mind
		d.syncing = false
		return false
	}
	if d.wheel == float64(d.sync) {
		d.past -= d.block
		if d.past <= 0 {
			d.doubt, d.syncing = 0, false
			return false
		}
	}
	return true
}

// search finds the cheapest first key over every key sequence of this length.
func (d *keyDriver) search(wheel, drift float64, last int, target float64, depth int) (float64, int) {
	best, first := math.Inf(1), 0
	keys, n := [3]int{}, 1
	if math.Abs(target) >= 0.01 {
		keys[n] = -1
		if target > 0 {
			keys[n] = 1
		}
		n++
	}
	// Winding the wheel back with the opposite key is quicker than letting go, but in
	// games that ease to the key it would flick the car the wrong way.
	if d.game.ramp && math.Abs(wheel) > 0.3 && math.Abs(wheel-target) > 0.25 {
		keys[n] = -1
		if target > wheel {
			keys[n] = 1
		}
		n++
	}
	for _, key := range keys[:n] {
		w := d.game.wind(wheel, key, d.block)
		dr := drift + (w-target-drift)*(d.block/carLag)
		cost := dr*dr + 0.02*((w-target)*(w-target))
		if key != last {
			cost += 0.0002
		}
		if depth > 1 {
			rest, _ := d.search(w, dr, key, target, depth-1)
			cost += rest
		}
		if cost < best {
			best, first = cost, key
		}
	}
	return best, first
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
