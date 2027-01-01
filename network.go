package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// run starts a helper program and returns what it prints, giving up after 15 seconds.
func run(name string, args ...string) (string, error) { return runFor(15*time.Second, name, args...) }

func runFor(limit time.Duration, name string, args ...string) (string, error) {
	ctx := context.Background()
	if limit > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, limit)
		defer cancel()
	}
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func has(program string) bool {
	_, err := exec.LookPath(program)
	return err == nil
}

// phoneAddress is the connection a phone can reach: this computer's own hotspot on
// Windows, then Wi-Fi, then whatever leads to the internet.
func phoneAddress() (name, ip string, ok bool) {
	const windowsHotspot = "192.168.137.1"
	interfaces, err := net.Interfaces()
	if err != nil {
		return "", "", false
	}
	type found struct{ name, ip string }
	var all []found
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := i.Addrs()
		for _, a := range addresses {
			if n, isIP := a.(*net.IPNet); isIP && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				all = append(all, found{i.Name, n.IP.String()})
				break
			}
		}
	}
	routed := routedAddress()
	for _, test := range []func(found) bool{
		func(f found) bool { return f.ip == windowsHotspot },
		func(f found) bool { return isWireless(f.name) },
		func(f found) bool { return f.ip == routed },
	} {
		for _, f := range all {
			if test(f) {
				return f.name, f.ip, true
			}
		}
	}
	return "", "", false
}

// routedAddress is this computer's address on the way to the internet. Nothing is sent.
func routedAddress() string {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return ""
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func token(dir string) (string, error) {
	path := filepath.Join(dir, "key")
	if saved, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(saved))) >= 12 {
		return strings.TrimSpace(string(saved)), nil
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	key := base64.RawURLEncoding.EncodeToString(random)
	return key, os.WriteFile(path, []byte(key), 0o600)
}

// certificate: phones only share motion sensors with HTTPS pages, so make one here.
func certificate(dir, ip string) (tls.Certificate, error) {
	crt, key := filepath.Join(dir, ip+".crt"), filepath.Join(dir, ip+".key")
	if info, err := os.Stat(crt); err == nil && time.Since(info.ModTime()) < 300*24*time.Hour {
		if pair, err := tls.LoadX509KeyPair(crt, key); err == nil {
			return pair, nil
		}
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Phonetroller"}, IPAddresses: []net.IP{net.ParseIP(ip)},
		NotBefore: time.Now().Add(-24 * time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &private.PublicKey, private)
	if err != nil {
		return tls.Certificate{}, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return tls.Certificate{}, err
	}
	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	if err := os.WriteFile(key, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(crt, crtPEM, 0o644); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(crtPEM, keyPEM)
}

// watchUSB links any Android phone that gets plugged in, as often as it is replugged.
func watchUSB(port int, url string) {
	if !has("adb") {
		say("USB is off: it needs Google's adb tool (Android platform-tools).")
		return
	}
	known := map[string]string{}
	for ; ; time.Sleep(2 * time.Second) {
		out, _ := run("adb", "devices")
		phones := map[string]string{}
		for lines := bufio.NewScanner(strings.NewReader(out)); lines.Scan(); {
			if serial, status, ok := strings.Cut(strings.TrimSpace(lines.Text()), "\t"); ok {
				phones[serial] = status
			}
		}
		for serial, status := range phones {
			if known[serial] == status {
				continue
			}
			switch status {
			case "device":
				tcp := "tcp:" + strconv.Itoa(port)
				if _, err := run("adb", "-s", serial, "reverse", tcp, tcp); err != nil {
					phones[serial] = "retry"
					continue
				}
				run("adb", "-s", serial, "shell", "am", "start", "-a", "android.intent.action.VIEW", "-d", "'"+url+"'")
				say("USB phone linked. If the page did not open on it, go to:\n  %s", url)
			case "unauthorized":
				say("USB phone found: tap Allow on its USB debugging prompt.")
			}
		}
		known = phones
	}
}

// watchWiFi serves on the current Wi-Fi address, moving along when the network changes.
func (s *server) watchWiFi(dir string, port int) {
	var current string
	var stop func()
	waiting := false
	for ; ; time.Sleep(2 * time.Second) {
		name, ip, ok := phoneAddress()
		if ip != current {
			if stop != nil {
				stop()
				stop = nil
				s.setLink("")
			}
			current = ip
			if ok {
				var err error
				if stop, err = s.serveTLS(dir, ip, port); err != nil {
					say("Wi-Fi link failed, trying again: %v", err)
					current, stop = "", nil
				} else {
					link := fmt.Sprintf("https://%s:%d/?k=%s", ip, port, s.token)
					s.setLink(link)
					say("%sWi-Fi / hotspot: scan with the phone, or open\n  %s\n"+
						"The browser warns about the certificate because this PC made it: Advanced > Proceed.\n%s",
						terminalQR(link), link, firewallHint(name, port))
				}
			}
		}
		if !ok && !waiting {
			say("No Wi-Fi yet. Connect to the phone's hotspot and the QR code will appear.")
		}
		waiting = !ok
	}
}
