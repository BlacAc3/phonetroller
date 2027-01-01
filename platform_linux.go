package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// Linux: virtual devices through /dev/uinput, described as the kernel describes the real ones.

const padNames = true // games and browsers can see the name of a controller

const (
	evSyn, evKey, evAbs = 0, 1, 3

	uiDevCreate  = 0x5501
	uiDevDestroy = 0x5502
	uiDevSetup   = 0x405c5503
	uiAbsSetup   = 0x401c5504
	uiSetEvBit   = 0x40045564
	uiSetKeyBit  = 0x40045565
	uiSetAbsBit  = 0x40045567
)

var keyCodes = [keyCount]uint16{105, 106, 103, 108, 30, 32, 17, 31, 57, 42, 19, 46, 28, 1}

type inputEvent struct {
	time      syscall.Timeval
	typ, code uint16
	value     int32
}

type absInfo struct{ value, min, max, fuzz, flat, resolution int32 }

type absAxis struct {
	code uint16
	_    uint16
	info absInfo
}

type deviceID struct{ bus, vendor, product, version uint16 }

// uinput is one virtual device.
type uinput struct{ file *os.File }

func (u uinput) ioctl(request, arg uintptr) error {
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, u.file.Fd(), request, arg); err != 0 {
		return err
	}
	return nil
}

func (u uinput) ioctlWith(request uintptr, data unsafe.Pointer) error {
	if _, _, err := syscall.Syscall(syscall.SYS_IOCTL, u.file.Fd(), request, uintptr(data)); err != 0 {
		return err
	}
	return nil
}

func newUinput(name string, id deviceID, keys []uint16, axes []absAxis) (uinput, error) {
	file, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0)
	if err != nil {
		return uinput{}, err
	}
	u := uinput{file}
	fail := func(err error) (uinput, error) {
		file.Close()
		return uinput{}, fmt.Errorf("creating %q: %w", name, err)
	}
	if err := u.ioctl(uiSetEvBit, evKey); err != nil {
		return fail(err)
	}
	for _, k := range keys {
		if err := u.ioctl(uiSetKeyBit, uintptr(k)); err != nil {
			return fail(err)
		}
	}
	if len(axes) > 0 {
		if err := u.ioctl(uiSetEvBit, evAbs); err != nil {
			return fail(err)
		}
	}
	for i := range axes {
		if err := u.ioctl(uiSetAbsBit, uintptr(axes[i].code)); err != nil {
			return fail(err)
		}
		if err := u.ioctlWith(uiAbsSetup, unsafe.Pointer(&axes[i])); err != nil {
			return fail(err)
		}
	}
	setup := struct {
		id      deviceID
		name    [80]byte
		effects uint32
	}{id: id}
	copy(setup.name[:79], name)
	if err := u.ioctlWith(uiDevSetup, unsafe.Pointer(&setup)); err != nil {
		return fail(err)
	}
	if err := u.ioctl(uiDevCreate, 0); err != nil {
		return fail(err)
	}
	return u, nil
}

// send writes the events and the report that ends them in one go.
func (u uinput) send(events []inputEvent) {
	if len(events) == 0 {
		return
	}
	events = append(events, inputEvent{typ: evSyn})
	size := len(events) * int(unsafe.Sizeof(events[0]))
	u.file.Write(unsafe.Slice((*byte)(unsafe.Pointer(&events[0])), size))
}

func (u uinput) close() {
	u.ioctl(uiDevDestroy, 0)
	u.file.Close()
}

type linuxKeyboard struct {
	uinput
	held uint32
}

func newKeyboard(player int) (keyboard, error) {
	name := "Phonetroller Keyboard"
	if player > 1 {
		name = fmt.Sprintf("%s %d", name, player)
	}
	u, err := newUinput(name, deviceID{3, 1, 1, 1}, keyCodes[:], nil)
	if err != nil {
		return nil, err
	}
	return &linuxKeyboard{uinput: u}, nil
}

func (k *linuxKeyboard) set(held uint32) {
	var events []inputEvent
	for i, code := range keyCodes {
		if bit := uint32(1) << i; (held^k.held)&bit != 0 {
			events = append(events, inputEvent{typ: evKey, code: code, value: int32(b2i(held&bit != 0))})
		}
	}
	k.held = held
	k.send(events)
}

// Button codes in the order of padButtons. The kernel's Xbox driver calls X "north" and
// Y "west"; games expect exactly that.
var xboxButtons = []uint16{0x130, 0x131, 0x133, 0x134, 0x136, 0x137, 0x13d, 0x13e, 0x13a, 0x13b, 0x13c}
var ps4Buttons = []uint16{0x130, 0x131, 0x134, 0x133, 0x136, 0x137, 0x13d, 0x13e, 0x13a, 0x13b, 0x13c}

const btnL2, btnR2 = 0x138, 0x139

type linuxPad struct {
	uinput
	ps4  bool
	last map[uint32]int32
}

func newPad(kind, name string) (pad, error) {
	ps4 := kind == "ps4"
	id, keys := deviceID{3, 0x045e, 0x028e, 0x110}, xboxButtons
	stick := absInfo{min: -32768, max: 32767, fuzz: 16, flat: 128}
	if ps4 {
		// The top bit of the version marks the kernel's own PS4 button layout.
		id, keys = deviceID{3, 0x054c, 0x09cc, 0x8111}, append([]uint16{btnL2, btnR2}, ps4Buttons...)
		stick = absInfo{value: 128, max: 255}
	}
	trigger, hat := absInfo{max: 255}, absInfo{min: -1, max: 1}
	u, err := newUinput(name, id, keys, []absAxis{
		{code: 0, info: stick}, {code: 1, info: stick}, {code: 2, info: trigger}, {code: 3, info: stick},
		{code: 4, info: stick}, {code: 5, info: trigger}, {code: 16, info: hat}, {code: 17, info: hat}})
	if err != nil {
		return nil, err
	}
	return &linuxPad{uinput: u, ps4: ps4, last: map[uint32]int32{}}, nil
}

func (p *linuxPad) set(s padState) {
	var events []inputEvent
	put := func(typ, code uint16, value int) {
		slot := uint32(typ)<<16 | uint32(code)
		if p.last[slot] != int32(value) {
			p.last[slot] = int32(value)
			events = append(events, inputEvent{typ: typ, code: code, value: int32(value)})
		}
	}
	stick, buttons := func(v float64) int { return round(v * 32767) }, xboxButtons
	if p.ps4 {
		stick, buttons = ps4Stick, ps4Buttons
		put(evKey, btnL2, b2i(s.brake > 0.1)) // L2 and R2 also click
		put(evKey, btnR2, b2i(s.gas > 0.1))
	}
	put(evAbs, 0, stick(s.lx))
	put(evAbs, 1, stick(s.ly))
	put(evAbs, 3, stick(s.rx))
	put(evAbs, 4, stick(s.ry))
	put(evAbs, 2, round(s.brake*255))
	put(evAbs, 5, round(s.gas*255))
	put(evAbs, 16, axis(s.buttons, bLeft, bRight))
	put(evAbs, 17, axis(s.buttons, bUp, bDown))
	for i, code := range buttons {
		put(evKey, code, b2i(s.buttons&(1<<i) != 0))
	}
	p.send(events)
}

// ---- The rest of the system

func prepareSystem() {}

// refreshRate asks the desktop how often the screen redraws, or returns 0.
func refreshRate() float64 {
	out, err := run("hyprctl", "monitors", "-j")
	var monitors []struct {
		RefreshRate float64 `json:"refreshRate"`
		Focused     bool    `json:"focused"`
	}
	if err != nil || json.Unmarshal([]byte(out), &monitors) != nil {
		return 0
	}
	for _, m := range monitors {
		if m.Focused {
			return m.RefreshRate
		}
	}
	return 0
}

func dataDir() string {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "phonetroller")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local/share/phonetroller")
}

func isWireless(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name + "/wireless")
	return err == nil
}

func openBrowser(url string) { exec.Command("xdg-open", url).Start() }

// ---- One-time setup

const (
	rulesFile  = "/etc/udev/rules.d/60-phonetroller.rules"
	moduleFile = "/etc/modules-load.d/phonetroller.conf"
	rule       = `KERNEL=="uinput", SUBSYSTEM=="misc", TAG+="uaccess", OPTIONS+="static_node=uinput"` + "\n"
)

// missing says what setup would fix, or returns "". It runs without administrator rights.
func missing(port int) string {
	var list []string
	if file, err := os.OpenFile("/dev/uinput", os.O_WRONLY, 0); err == nil {
		file.Close()
	} else {
		list = append(list, "permission to create virtual controllers")
	}
	if !firewallAsked(port) && len(firewallCommands(port)) > 0 {
		list = append(list, "a way through your firewall for the phones")
	}
	return strings.Join(list, " and ")
}

func setupSteps(port int) string {
	text := "With your password, it allows whoever is logged in to create virtual controllers"
	if commands := firewallCommands(port); len(commands) > 0 {
		text += ", and\nruns these firewall commands, once:\n"
		for _, c := range commands {
			text += "\n  sudo " + strings.Join(c, " ")
		}
		text += fmt.Sprintf("\n\nTCP port %d is the page the phones open. UDP port 67 gives phones an address when this\n"+
			"computer is the hotspot. Both stay open until you remove them.", port)
		return text
	}
	return text + "."
}

func setup(port int) error {
	if os.Geteuid() != 0 {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		cmd := exec.Command("sudo", exe, "--port", fmt.Sprint(port), "setup")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
		rememberFirewall(port)
		return nil
	}
	if err := os.WriteFile(rulesFile, []byte(rule), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(moduleFile), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(moduleFile, []byte("uinput\n"), 0o644); err != nil {
		return err
	}
	run("modprobe", "uinput")
	run("udevadm", "control", "--reload")
	run("udevadm", "trigger", "--sysname-match=uinput")
	run("udevadm", "settle", "--timeout=5")
	fmt.Println("Virtual controllers: allowed for whoever is logged in at this computer.")
	for _, c := range firewallCommands(port) {
		if out, err := run(c[0], c[1:]...); err != nil {
			fmt.Printf("Firewall: this did not work (%v %s). Run it yourself:\n  sudo %s\n", err, strings.TrimSpace(out), strings.Join(c, " "))
		} else {
			fmt.Println("Firewall:", strings.Join(c, " "))
		}
	}
	return nil
}

// firewallCommands are what lets phones in, for the firewall that is on, if any. Rules that
// can be seen to exist already are left out.
func firewallCommands(port int) [][]string {
	if conf, err := os.ReadFile("/etc/ufw/ufw.conf"); err == nil && strings.Contains(string(conf), "ENABLED=yes") {
		rules, _ := os.ReadFile("/etc/ufw/user.rules") // on some systems only root may read it
		return ufwCommands(wirelessDevice(), port, string(rules))
	}
	if _, err := run("systemctl", "is-active", "--quiet", "firewalld"); err == nil {
		tcp := fmt.Sprintf("--add-port=%d/tcp", port)
		return [][]string{
			{"firewall-cmd", "--permanent", tcp},
			// NetworkManager's zone for this computer's own hotspot, which already gives out addresses
			{"firewall-cmd", "--permanent", "--zone=nm-shared", tcp},
			{"firewall-cmd", "--reload"},
		}
	}
	return nil
}

func ufwCommands(device string, port int, rules string) (commands [][]string) {
	for _, want := range []struct {
		port     int
		protocol string
	}{{port, "tcp"}, {67, "udp"}} {
		if device == "" && want.protocol == "udp" {
			continue // no Wi-Fi, so no hotspot either
		}
		number, exists := strconv.Itoa(want.port), false
		for _, line := range strings.Split(rules, "\n") {
			// ### tuple ### allow tcp 8765 0.0.0.0/0 any 0.0.0.0/0 in_wlan0
			f := strings.Fields(line)
			if len(f) >= 10 && f[1] == "tuple" && f[3] == "allow" && (f[4] == want.protocol || f[4] == "any") &&
				f[5] == number && f[6] == "0.0.0.0/0" && f[7] == "any" && f[8] == "0.0.0.0/0" &&
				(f[9] == "in" || f[9] == "in_"+device) {
				exists = true
			}
		}
		if exists {
			continue
		}
		c := []string{"ufw", "allow"}
		if device != "" {
			c = append(c, "in", "on", device)
		} else {
			c = append(c, "in")
		}
		commands = append(commands, append(c, "to", "any", "port", number, "proto", want.protocol))
	}
	return commands
}

// wirelessDevice is this computer's Wi-Fi, connected or not.
func wirelessDevice() string {
	found, _ := filepath.Glob("/sys/class/net/*/wireless")
	if len(found) == 0 {
		return ""
	}
	return filepath.Base(filepath.Dir(found[0]))
}

// The firewall question is asked once for each port, whatever the answer was.
func firewallMark(port int) string { return filepath.Join(dataDir(), fmt.Sprintf("firewall-%d", port)) }

func firewallAsked(port int) bool {
	_, err := os.Stat(firewallMark(port))
	return err == nil
}

func rememberFirewall(port int) {
	os.MkdirAll(dataDir(), 0o700)
	os.WriteFile(firewallMark(port), nil, 0o600)
}

func firewallHint() string {
	return "Page never loads? Run this once, to let phones through the firewall: phonetroller setup"
}

func check(int) error {
	p, err := newPad("xbox", "Phonetroller check")
	if err != nil {
		return err
	}
	p.close()
	fmt.Println("Virtual controllers work.")
	return nil
}
