// Phonetroller turns phones into tilt steering wheels and game controllers for this computer.
//
// A phone opens a web page served from here and streams its tilt and touches over a
// WebSocket; this program replays them as a virtual keyboard, Xbox 360 or PS4 controller.
package main

import (
	"bufio"
	_ "embed"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

var version = "dev"

//go:embed THIRD-PARTY.txt
var thirdParty string

const usage = `Phonetroller: use phones as tilt steering wheels and game controllers.

  phonetroller           start, then scan the code with a phone
  phonetroller setup     one-time permissions (asks for an administrator)
  phonetroller check     test the virtual controller

Options, before the command:
`

func main() {
	usb := flag.Bool("usb", false, "USB only (default: USB and Wi-Fi together)")
	wifi := flag.Bool("wifi", false, "Wi-Fi only")
	track := flag.Bool("track", false, "also open the test track in your browser")
	port := flag.Int("port", 8765, "Wi-Fi port; USB uses the next one up")
	fps := flag.Float64("fps", 0, "screen refresh rate (default: detected, else 60)")
	dry := flag.Bool("dry-run", false, "show input without pressing anything")
	licenses := flag.Bool("licenses", false, "show the licences of the parts Phonetroller is built from")
	showVersion := flag.Bool("version", false, "show the version")
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage)
		flag.PrintDefaults()
	}
	flag.Parse()
	prepareSystem()

	var err error
	switch {
	case *showVersion:
		fmt.Println("phonetroller", version)
	case *licenses:
		fmt.Print(thirdParty)
	case *port < 1 || *port > 65534:
		err = fmt.Errorf("--port must be between 1 and 65534")
	case flag.NArg() > 1 || (flag.NArg() == 1 && flag.Arg(0) != "setup" && flag.Arg(0) != "check"):
		flag.Usage()
		os.Exit(2)
	case flag.Arg(0) == "setup":
		err = setup(*port)
	case flag.Arg(0) == "check":
		err = check(*port)
	default:
		err = start(options{*usb, *wifi, *track, *dry, *port, *fps})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nPhonetroller stopped:", err)
		if runtime.GOOS == "windows" {
			pause() // a double-clicked window would vanish with the message
		}
		os.Exit(1)
	}
}

type options struct {
	usb, wifi, track, dry bool
	port                  int
	fps                   float64
}

func start(o options) error {
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := token(dir)
	if err != nil {
		return err
	}
	// Plain HTTP is reachable only from this computer, and a phone on USB.
	local, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", o.port+1))
	if err != nil {
		return fmt.Errorf("port %d is taken. Is Phonetroller or TiltWheel already running? (%w)", o.port+1, err)
	}
	make := dryDevices
	if !o.dry {
		offerSetup(o.port)
		make = workingDevices()
	}
	if o.fps == 0 {
		o.fps = refreshRate()
	}
	if o.fps < 50 || o.fps > 360 {
		o.fps = 60
	}
	s, err := newServer(make, 1/o.fps, key)
	if err != nil {
		return fmt.Errorf("cannot create virtual devices: %w. Try: phonetroller setup", err)
	}
	defer s.close()

	stop := newSignal()
	page := fmt.Sprintf("http://localhost:%d", o.port+1)
	say("Test track (on this PC): %s/track?k=%s\nClick on the game so it has focus. Ctrl+C here stops Phonetroller.", page, key)
	go s.httpServer().Serve(local)
	go s.drive()
	if !o.wifi {
		go watchUSB(o.port+1, page+"/?k="+key)
	}
	if !o.usb {
		go s.watchWiFi(dir, o.port)
	}
	if o.track {
		openBrowser(page + "/track?k=" + key)
	}
	if isTerminal(os.Stdout) {
		go showMeters(s)
	}
	<-stop
	s.close()
	say("Stopped.")
	return nil
}

func newSignal() chan os.Signal {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM) // on Windows, SIGTERM is also the window closing
	return stop
}

// offerSetup asks before changing anything on the computer.
func offerSetup(port int) {
	need := missing(port)
	if need == "" || !isTerminal(os.Stdin) {
		return
	}
	fmt.Printf("Phonetroller still needs %s.\n%s\n\nSet it up now? [Y/n] ", need, setupSteps(port))
	reply, err := stdin.ReadString('\n')
	if reply = strings.ToLower(strings.TrimSpace(reply)); err != nil || (reply != "" && reply[0] != 'y') {
		if err == nil {
			rememberFirewall(port)
			fmt.Println("Skipped. To do it later, run: phonetroller setup")
		}
		return
	}
	if err := setup(port); err != nil {
		fmt.Println("Setup did not finish:", err)
	}
}

// workingDevices falls back to keys only where the controller driver is missing (Windows).
func workingDevices() devices {
	d := realDevices
	if runtime.GOOS != "windows" {
		return d
	}
	if p, err := d.pad("xbox", "Phonetroller Gamepad"); err == nil {
		p.close()
	} else {
		say("Only the keyboard modes will work: %v.", err)
		d.pad = dryDevices.pad
	}
	return d
}

// ---- The console

var (
	stdin   = bufio.NewReader(os.Stdin)
	console sync.Mutex
)

func say(format string, args ...any) {
	console.Lock()
	defer console.Unlock()
	fmt.Printf("\n"+format+"\n", args...)
}

func showMeters(s *server) {
	for range time.Tick(100 * time.Millisecond) {
		if line := s.meters(); line != "" {
			console.Lock()
			fmt.Print("\r" + line + "\033[K")
			console.Unlock()
		}
	}
}

func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func pause() {
	if isTerminal(os.Stdin) {
		fmt.Print("\nPress Enter to close.")
		stdin.ReadString('\n')
	}
}

func sleepMs(n int) { time.Sleep(time.Duration(n) * time.Millisecond) }
