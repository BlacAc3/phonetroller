package main

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

// The steering must do exactly what the original Python version did, frame by frame.
func TestSteeringMatchesOriginal(t *testing.T) {
	raw, err := os.ReadFile("testdata/steering.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Hands, Gas, Brake []float64
		Runs              []struct {
			FPS       float64
			Angle     []float64
			Gas, Tilt string
			Keys      map[string]string
		}
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	for _, run := range want.Runs {
		frame := 1 / run.FPS
		var w wheel
		angles := make([]float64, len(want.Hands))
		gas, tilt := newPedalKey(frame), newPedalKey(frame)
		var gasKeys, tiltKeys strings.Builder
		for i, hands := range want.Hands {
			angles[i] = w.step(hands, want.Gas[i], want.Brake[i], frame)
			if math.Abs(angles[i]-run.Angle[i]) > 1e-9 {
				t.Fatalf("%v fps, frame %d: angle %v, want %v", run.FPS, i, angles[i], run.Angle[i])
			}
			gas.press(want.Gas[i], true)
			gasKeys.WriteByte("01"[gas.step()])
			tilt.press(want.Gas[i], false)
			tiltKeys.WriteByte("01"[tilt.step()])
		}
		if gasKeys.String() != run.Gas || tiltKeys.String() != run.Tilt {
			t.Errorf("%v fps: pedal keys differ", run.FPS)
		}
		if len(run.Keys) != len(gameNames) {
			t.Fatalf("expected %d games, found %d", len(gameNames), len(run.Keys))
		}
		for game, keys := range run.Keys {
			d := newKeyDriver(game, frame)
			for i, angle := range angles {
				if got := "L.R"[d.step(angle)+1]; got != keys[i] {
					t.Fatalf("%v fps, %s, frame %d: key %c, want %c", run.FPS, game, i, got, keys[i])
				}
			}
		}
	}
}

func BenchmarkKeyDriver(b *testing.B) {
	d := newKeyDriver("medium", 1.0/60)
	for i := 0; b.Loop(); i++ {
		d.step(math.Sin(float64(i) / 50))
	}
}
