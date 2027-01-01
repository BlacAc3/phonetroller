# Phonetroller

Turn phones into tilt steering wheels and game controllers for a Windows or Linux PC.

The phone opens a web page, so there is nothing to install on it. The PC runs one small
program that turns tilts and touches into a virtual keyboard, Xbox 360 or PS4 controller. Up to
four phones can play at once.

| | |
|---|---|
| ![Start page: a steering wheel that follows the phone, the mode, and a wide Drive button](docs/start.png) | ![Driving: brake and gas pedals either side of a steering wheel](docs/driving.png) |
| Pick a mode, then Drive | Tilt to steer, swipe the pedals for pressure |
| ![Xbox controller on screen, with the left stick and A pressed](docs/xbox.png) | ![PS4 controller on screen, with the left stick and square pressed](docs/ps4.png) |
| Xbox controller | PS4 controller |

## Start

Download the file for your system from the
[latest release](https://github.com/BlacAc3/phonetroller/releases/latest).

**Linux** (64-bit, any distribution):

    chmod +x phonetroller-linux
    ./phonetroller-linux

**Windows** (64-bit, 10 or 11): open `phonetroller.exe`. It is not signed, so Windows may say it
protected your PC: choose **More info**, then **Run anyway**.

The first time, it offers to do the setup below. Then:

1. Connect the phone and the PC to the same Wi-Fi or hotspot.
2. Scan the code it shows and accept the certificate warning. The PC makes its own certificate,
   because phones only share their motion sensors with secure pages.
3. Press **Drive** (or **Play**) on the phone, then click on the game on the PC.

For a second player, open **Players** on a connected phone and scan the code there. Have
everyone join before you start the game, as many games only look for controllers then.

### What setup changes

The first launch tells you what it wants to change and asks before doing it. On Linux it shows the
exact firewall commands and then uses `sudo`, which asks for your password; on Windows, the usual
administrator prompt appears. You can say no: `phonetroller setup` does it later, and
`phonetroller check` tests the virtual controller.

| | Linux | Windows |
|---|---|---|
| Permission | whoever is logged in may create virtual devices: `/etc/udev/rules.d/60-phonetroller.rules`, `/etc/modules-load.d/phonetroller.conf` | none needed |
| Driver | none needed | installs [ViGEmBus](https://github.com/nefarius/ViGEmBus) with winget |
| Firewall | if ufw or firewalld is on, opens the ports below | allows this program on TCP port 8765 |

With ufw, and `wlan0` standing for your Wi-Fi device, setup runs:

    sudo ufw allow in on wlan0 to any port 8765 proto tcp
    sudo ufw allow in on wlan0 to any port 67 proto udp

The first lets phones open the page. The second lets them get an address when the PC is the
hotspot; without it, they never finish connecting. Both apply to every network the Wi-Fi joins,
and stay until you remove them. Rules that already exist are skipped. With firewalld, setup opens
the TCP port in the default zone and in `nm-shared`, the zone of the PC's own hotspot.

To undo it on Linux, delete the two files and remove the rules: put `delete` after `ufw` in the
commands above. On Windows, uninstall ViGEmBus and delete the "Phonetroller" inbound firewall rule.

ViGEmBus is signed and still works, but its author stopped developing it in 2023. Without it,
Windows can use only the keyboard modes.

### By USB cable

The steadiest link for an Android phone. Install Google's `adb` (`android-tools` on Arch,
Platform-Tools on Windows), turn on USB debugging in the phone's Developer options and plug it
in. The page opens by itself.

## Networks

The PC does not need its own hotspot. These all work, best first: USB, a 5 GHz home router, or
one phone's 5 GHz hotspot that the PC and the other phones join. Public Wi-Fi and some phone
hotspots keep devices apart; if a phone cannot open the page, try another of these.

To make the PC the hotspot, on Windows use **Settings, Network & internet, Mobile hotspot**. On
Linux with NetworkManager (`dnsmasq` must be installed; replace `wlan0` with your Wi-Fi device):

    nmcli device wifi hotspot ifname wlan0 con-name Hotspot ssid Phonetroller band a channel 149
    nmcli device wifi show-password
    nmcli connection down Hotspot

The first line starts it, the second shows its password, and the last stops it. Most laptops
leave their Wi-Fi network while it is on. Channel 149 is not allowed in every country; 36 is the
other usual choice. If phones cannot connect to it, run `phonetroller setup`, which lets
them through the firewall.

## Modes

- **Driving**: tilt to steer, with Gas and Brake pedals. Press a pedal, then swipe up for more
  and down for less. Your game can be played with a controller (smoothest), arrow keys or WASD.
- **Xbox** and **PS4**: every button of that controller on screen. The left stick can be your
  thumb, or tilt to steer.

Choose Xbox or PS4 before you start the game, as changing it swaps one controller for the other.
The PS4 controller has no touchpad, rumble or motion.

**Move and resize buttons** (Settings, Buttons) arranges the on-screen controller. The four
action buttons move and resize as a group until you choose **Ungroup**.

**Menu controls** shows the full controller for a game's menus while you are driving.

### Controller names

**Players, Rename** names a phone's controller. Renaming unplugs the controller from the game
and plugs it back in, so do it before you play. The name stays with the phone: it is used again
whenever that phone connects, and moves with it if it swaps player numbers.

Where it shows depends on the game. On Linux, the system and browsers show it; games that
recognise an Xbox controller often write "Xbox 360 Controller" instead. Windows never passes a
name on, so there it only shows in Phonetroller's window.

### Keys

| Phone | Arrow keys / WASD | Controller |
|---|---|---|
| Turn like a wheel | Left / right | Left stick |
| Gas, or tilt the top edge away | Up / W | Right trigger |
| Brake, or tilt it towards you | Down / S | Left trigger |
| Handbrake, Boost, Reset, Camera | Space, Shift, R, C | A, B, Y, X |
| Enter, Pause | Enter, Esc | Start, Select |

## Steering with keys

A key is only on or off, so the steering is played as a pattern of presses that turns the
game's wheels to your angle. For that, Phonetroller must know how the game winds its wheel. Hold an
arrow key in the game, watch the front wheels, and pick the match in **Settings, Game**. If
small tilts turn the car far too much, go one step back towards **Instantly**.

`phonetroller --track` opens a small driving game with one car for each of those settings, to learn
how they feel.

## If something is wrong

- **The page never loads**: run `phonetroller setup`, and check both are on the same network.
- **Nothing happens in the game**: click on the game first. On Windows, if the game runs as
  administrator, Phonetroller must too, or its keys are ignored.
- **The port is taken**: another copy is running. `--port 9000` uses a different one.

## Build

Only [Go](https://go.dev/dl) 1.24 or newer is needed, on either system, and each system can build
for the other.

    ./build.sh        # everything, into dist/
    build.bat         # on Windows, just phonetroller.exe
    go test ./...

| File | |
|---|---|
| `steering.go` | the steering model, checked against `testdata/steering.json` |
| `output.go`, `state.go` | phone messages to keys and controller movement |
| `server.go`, `network.go`, `qr.go` | web server, players, Wi-Fi and USB |
| `platform_linux.go` | uinput devices and Linux setup |
| `platform_windows.go`, `reports.go` | SendInput, ViGEmBus and Windows setup |
| `web/` | the phone page, on-screen controller and test track |

## Safety

The link contains a private key, kept in `~/.local/share/phonetroller` or
`%LocalAppData%\Phonetroller`; delete the file `key` there to get a new one. A phone can only press the keys
above and the controller's buttons, and everything is released if it goes quiet for 0.35 s.

## Licence

MIT, see [LICENSE](LICENSE). The parts it is built from have their own licences, listed in
[THIRD-PARTY.txt](THIRD-PARTY.txt) and by `phonetroller --licenses`.
