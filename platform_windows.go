package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

// Windows: keys through SendInput, controllers through the ViGEmBus driver.
// Layouts and codes are from ViGEmBus's published headers (BusShared.h, Common.h).

const padNames = false // Windows shows its own name for a controller, whatever we choose

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	setupapi = syscall.NewLazyDLL("setupapi.dll")
	winmm    = syscall.NewLazyDLL("winmm.dll")

	sendInput          = user32.NewProc("SendInput")
	getDC              = user32.NewProc("GetDC")
	releaseDC          = user32.NewProc("ReleaseDC")
	getDeviceCaps      = gdi32.NewProc("GetDeviceCaps")
	setConsoleMode     = kernel32.NewProc("SetConsoleMode")
	setConsoleOutputCP = kernel32.NewProc("SetConsoleOutputCP")
	timeBeginPeriod    = winmm.NewProc("timeBeginPeriod")
	getClassDevs       = setupapi.NewProc("SetupDiGetClassDevsW")
	enumInterfaces     = setupapi.NewProc("SetupDiEnumDeviceInterfaces")
	interfaceDetail    = setupapi.NewProc("SetupDiGetDeviceInterfaceDetailW")
	destroyInfoList    = setupapi.NewProc("SetupDiDestroyDeviceInfoList")
)

// ---- Keyboard. Windows has a single one, so phones share it: a key stays down until
// everyone who holds it has let go.

const extended = 0x100

// Scan codes, because games read those rather than letters.
var scanCodes = [keyCount]uint16{extended | 0x4b, extended | 0x4d, extended | 0x48, extended | 0x50,
	0x1e, 0x20, 0x11, 0x1f, 0x39, 0x2a, 0x13, 0x2e, 0x1c, 0x01}

type keyInput struct {
	typ   uint32
	_     uint32
	vk    uint16
	scan  uint16
	flags uint32
	time  uint32
	_     uint32
	extra uintptr
	_     [8]byte // the union also has to fit a mouse event
}

var shared struct {
	sync.Mutex
	holders [keyCount]int
}

type windowsKeyboard struct{ held uint32 }

func newKeyboard(int) (keyboard, error) { return &windowsKeyboard{}, nil }

func (k *windowsKeyboard) set(held uint32) {
	shared.Lock()
	defer shared.Unlock()
	var inputs []keyInput
	for i, code := range scanCodes {
		bit := uint32(1) << i
		if (held^k.held)&bit == 0 {
			continue
		}
		const extendedKey, keyUp, scanCode = 1, 2, 8
		flags := uint32(scanCode)
		if code&extended != 0 {
			flags |= extendedKey
		}
		if held&bit != 0 {
			shared.holders[i]++
			if shared.holders[i] > 1 {
				continue
			}
		} else {
			shared.holders[i]--
			if shared.holders[i] > 0 {
				continue
			}
			flags |= keyUp
		}
		inputs = append(inputs, keyInput{typ: 1, scan: code & 0xff, flags: flags})
	}
	k.held = held
	if len(inputs) > 0 {
		sendInput.Call(uintptr(len(inputs)), uintptr(unsafe.Pointer(&inputs[0])), unsafe.Sizeof(inputs[0]))
	}
}

func (k *windowsKeyboard) close() { k.set(0) }

// ---- Controllers

const (
	vigemPlugin      = 0x2AA004
	vigemUnplug      = 0x2AA008
	vigemVersion     = 0x2AA00C
	vigemReady       = 0x2AA010
	vigemXusbReport  = 0x2AA808
	vigemDs4Report   = 0x2AA80C
	vigemMaxSerial   = 64
	typeXbox360      = 0
	typeDualShock4   = 2
	errInvalidParam  = syscall.Errno(87)
	digcfPresent     = 0x02
	digcfInterface   = 0x10
	invalidHandleVal = ^uintptr(0)
)

var vigemInterface = syscall.GUID{Data1: 0x96E42B22, Data2: 0xF5E9, Data3: 0x42F8,
	Data4: [8]byte{0xB0, 0x43, 0xED, 0x0F, 0x93, 0x2F, 0x01, 0x4F}}

var errNoDriver = errors.New("the ViGEmBus controller driver is not installed")

// openBus finds and opens the driver. Every controller has its own connection, and the
// driver unplugs it when that closes, even if this program is killed.
func openBus() (syscall.Handle, error) {
	list, _, _ := getClassDevs.Call(uintptr(unsafe.Pointer(&vigemInterface)), 0, 0, digcfPresent|digcfInterface)
	if list == invalidHandleVal {
		return 0, errNoDriver
	}
	defer destroyInfoList.Call(list)
	last := error(errNoDriver)
	for i := uintptr(0); ; i++ {
		iface := struct {
			size     uint32
			class    syscall.GUID
			flags    uint32
			reserved uintptr
		}{}
		iface.size = uint32(unsafe.Sizeof(iface))
		if ok, _, _ := enumInterfaces.Call(list, 0, uintptr(unsafe.Pointer(&vigemInterface)), i, uintptr(unsafe.Pointer(&iface))); ok == 0 {
			return 0, last
		}
		detail := struct {
			size uint32
			path [1024]uint16
		}{size: 8}
		if ok, _, err := interfaceDetail.Call(list, uintptr(unsafe.Pointer(&iface)), uintptr(unsafe.Pointer(&detail)), unsafe.Sizeof(detail), 0, 0); ok == 0 {
			last = err
			continue
		}
		bus, err := syscall.CreateFile(&detail.path[0], syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			last = err
			continue
		}
		version := [2]uint32{8, 1}
		if err := control(bus, vigemVersion, unsafe.Pointer(&version), 8); err != nil {
			syscall.CloseHandle(bus)
			last = fmt.Errorf("this ViGEmBus version is not supported: %w", err)
			continue
		}
		return bus, nil
	}
}

func control(bus syscall.Handle, code uint32, data unsafe.Pointer, size uint32) error {
	var n uint32
	return syscall.DeviceIoControl(bus, code, (*byte)(data), size, nil, 0, &n, nil)
}

type windowsPad struct {
	bus    syscall.Handle
	serial uint32
	ps4    bool
	sent   bool
	last   [12]byte
}

func newPad(kind, _ string) (pad, error) {
	bus, err := openBus()
	if err != nil {
		return nil, err
	}
	p := &windowsPad{bus: bus, ps4: kind == "ps4"}
	target := struct {
		size, serial    uint32
		typ             int32
		vendor, product uint16
	}{16, 0, typeXbox360, 0x045E, 0x028E}
	if p.ps4 {
		target.typ, target.vendor, target.product = typeDualShock4, 0x054C, 0x05C4
	}
	for target.serial = 1; ; target.serial++ { // the first number nobody uses
		if err = control(bus, vigemPlugin, unsafe.Pointer(&target), target.size); err == nil {
			break
		}
		if target.serial == vigemMaxSerial {
			syscall.CloseHandle(bus)
			return nil, fmt.Errorf("plugging in a controller: %w", err)
		}
	}
	p.serial = target.serial
	ready := [2]uint32{8, p.serial}
	if err = control(bus, vigemReady, unsafe.Pointer(&ready), 8); err != nil && err != errInvalidParam { // old drivers lack this
		p.close()
		return nil, fmt.Errorf("waiting for the controller: %w", err)
	}
	p.set(padState{})
	return p, nil
}

func (p *windowsPad) set(s padState) {
	var report [12]byte
	code := uint32(vigemXusbReport)
	if p.ps4 {
		code = vigemDs4Report
		ds4 := ds4Report(s)
		copy(report[:], ds4[:])
	} else {
		report = xusbReport(s)
	}
	if p.sent && report == p.last {
		return
	}
	message := struct {
		size, serial uint32
		report       [12]byte // both kinds come to 20 bytes in all
	}{20, p.serial, report}
	if control(p.bus, code, unsafe.Pointer(&message), message.size) == nil {
		p.last, p.sent = report, true
	}
}

func (p *windowsPad) close() {
	target := [2]uint32{8, p.serial}
	control(p.bus, vigemUnplug, unsafe.Pointer(&target), 8)
	syscall.CloseHandle(p.bus)
}

// ---- The rest of the system

// prepareSystem asks for 1 ms timers and a console that can show the QR code. Selecting
// text in a console freezes the program writing to it, so that is turned off.
func prepareSystem() {
	timeBeginPeriod.Call(1)
	const utf8, vtOutput, vtInputOff = 65001, 0x0004 | 0x0001, 0x0080 | 0x0001 | 0x0002 | 0x0004
	setConsoleOutputCP.Call(utf8)
	setConsoleMode.Call(os.Stdout.Fd(), vtOutput)
	setConsoleMode.Call(os.Stdin.Fd(), vtInputOff)
}

func refreshRate() float64 {
	const vRefresh = 116
	dc, _, _ := getDC.Call(0)
	if dc == 0 {
		return 0
	}
	defer releaseDC.Call(0, dc)
	rate, _, _ := getDeviceCaps.Call(dc, vRefresh)
	return float64(rate)
}

func dataDir() string {
	dir, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "Phonetroller")
}

func isWireless(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "wi-fi") || strings.Contains(name, "wlan") || strings.Contains(name, "wireless")
}

func openBrowser(url string) {
	exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}

// ---- One-time setup

const firewallRule = "Phonetroller"

func firewallOpen() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	out, err := run("netsh", "advfirewall", "firewall", "show", "rule", "name="+firewallRule, "verbose")
	return err == nil && strings.Contains(strings.ToLower(out), strings.ToLower(exe))
}

func driverInstalled() bool {
	bus, err := openBus()
	if err == nil {
		syscall.CloseHandle(bus)
	}
	return err == nil
}

func missing(int) string {
	var list []string
	if !driverInstalled() {
		list = append(list, "the virtual controller driver (ViGEmBus)")
	}
	if !firewallOpen() {
		list = append(list, "permission for phones to get through the firewall")
	}
	return strings.Join(list, " and ")
}

func setupSteps(port int) string {
	return "Windows will ask for permission. It then adds a firewall rule that lets devices on your\n" +
		fmt.Sprintf("network reach Phonetroller on port %d and, if needed, installs the ViGEmBus driver with winget.\n", port) +
		"Without the driver, only the keyboard modes work."
}

func setup(port int) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if _, err := run("net", "session"); err != nil { // fails unless running as administrator
		quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
		_, err := runFor(0, "powershell", "-NoProfile", "-Command", fmt.Sprintf(
			"Start-Process -FilePath %s -ArgumentList '--port','%d','setup' -Verb RunAs -Wait -ErrorAction Stop", quote(exe), port))
		return err
	}
	if !firewallOpen() {
		// Windows adds a blocking rule if its own prompt was ever dismissed. Clear this program's.
		run("netsh", "advfirewall", "firewall", "delete", "rule", "name=all", "program="+exe)
		_, err := run("netsh", "advfirewall", "firewall", "add", "rule", "name="+firewallRule, "dir=in", "action=allow",
			"protocol=TCP", fmt.Sprintf("localport=%d", port), "program="+exe, "profile=any")
		if err != nil {
			fmt.Println("The firewall rule could not be added:", err)
		} else {
			fmt.Println("Firewall rule added.")
		}
	}
	if !driverInstalled() {
		cmd := exec.Command("winget", "install", "--exact", "--id", "ViGEm.ViGEmBus", "--source", "winget")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil || !driverInstalled() {
			fmt.Println("\nThe driver is not ready yet. Restart the computer if its installer asked for that, or\n" +
				"install it yourself from https://github.com/nefarius/ViGEmBus/releases/latest")
			pause()
			return errNoDriver
		}
		fmt.Println("Controller driver installed.")
	}
	return nil
}

func rememberFirewall(int) {} // Windows can always tell whether the rule exists

func firewallHint() string {
	return "Page never loads? Close Phonetroller and run: phonetroller setup"
}

// check plugs in a controller, moves it, and reads it back the way games do.
func check(port int) error {
	fmt.Println("Firewall rule:    ", map[bool]string{true: "present", false: "missing (run: phonetroller setup)"}[firewallOpen()])
	xinput := syscall.NewLazyDLL("xinput1_4.dll")
	getState := xinput.NewProc("XInputGetState")
	if err := getState.Find(); err != nil {
		return err
	}
	p, err := newPad("xbox", "")
	if err != nil {
		return err
	}
	defer p.close()
	want := padState{lx: 0.5, ly: -1, gas: 1, buttons: bSouth | bUp}
	expected := xusbReport(want)
	for range 50 {
		p.set(want)
		sleepMs(50)
		for user := uintptr(0); user < 4; user++ {
			var got struct {
				packet uint32
				report [12]byte
			}
			if code, _, _ := getState.Call(user, uintptr(unsafe.Pointer(&got))); code == 0 && got.report == expected {
				fmt.Println("Virtual controller: works. Windows reads back exactly what was sent.")
				return nil
			}
		}
	}
	return errors.New("the controller was plugged in, but Windows did not read the right values back")
}
