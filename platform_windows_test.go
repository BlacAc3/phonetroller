package main

import (
	"testing"
	"time"
	"unsafe"
)

// Presses only Shift, so that running the tests types nothing.
func TestSharedKeyboard(t *testing.T) {
	if size := unsafe.Sizeof(keyInput{}); size != 40 {
		t.Fatal("INPUT must be 40 bytes, is", size)
	}
	keyState := user32.NewProc("GetAsyncKeyState")
	down := func() bool {
		time.Sleep(30 * time.Millisecond)
		const leftShift = 0xA0
		state, _, _ := keyState.Call(leftShift)
		return state&0x8000 != 0
	}
	one, _ := newKeyboard(1)
	two, _ := newKeyboard(2)
	one.set(1 << keyShift)
	if !down() {
		t.Skip("this session does not accept key presses")
	}
	two.set(1 << keyShift)
	one.set(0)
	if !down() {
		t.Error("released while another player still holds it")
	}
	two.close()
	if down() {
		t.Error("still held after everyone let go")
	}
}
