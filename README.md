<img src="site/logo.png" alt="A penguin with headphones at a radio, with antennas behind it" width="180">

# Linsder

**An operating system that turns a computer into a radio ground station.**

Linsder is a Linux system of its own, built on Alpine Linux. You install it on a USB stick or SD card and start a PC, a Raspberry Pi or another small ARM computer from it, instead of from the system it normally uses. Plug in an RTL-SDR receiver and open the address on the screen in any browser on your network. You see aircraft, satellites, ham radio and time signals as they arrive.

Linsder loads into memory and keeps settings, pictures and logs on the stick. It does not change the computer's own disk: shut it down, remove the stick, and the computer starts its usual system again.

[Website and downloads](https://linsderos.github.io/linsder/) | [Releases](https://github.com/linsderos/linsder/releases) | [Report a problem](https://github.com/linsderos/linsder/issues)

![The aircraft page with a map, a list of flights and an emergency code](site/shots/aircraft.webp)

*From the demo mode, where all signals are invented.*

## What it does

| Signal | Frequency | What you get |
| --- | --- | --- |
| Aircraft (ADS-B) | 1090 MHz | Offline map with height, speed, trails, reception range, emergency codes, and optional Flightradar24 data sharing |
| Aircraft text (ACARS) | about 131 MHz | Messages between airliners and the ground. Long ones are joined from their parts, and most coded ones are put into plain words: positions, measured weather, requests, fault reports |
| Weather satellites | 137.9 MHz | Automatic recordings of Meteor-M2 3 and 4, with coastlines drawn over the picture |
| APRS | 144.8 or 144.39 MHz, 145.825 MHz | Positions and messages from ham stations, direct and through satellites |
| FT8 and JS8 | shortwave | Weak signals from far away. JS8 is experimental |
| Radiofax (HF WEFAX) | shortwave | Scheduled and manual marine weather charts decoded by in-repo C11 `wefaxdecode`, with slant/centering/IOC/LPM controls and optional `.wav` dumps for `fldigi` |
| NAVTEX / RTTY / CW | 518 kHz / HF | Coastal warnings, gale alerts, and synoptic text decoded by in-repo C11 decoders (`navtexdecode`, `rttydecode`, `cwdecode`), searchable and exportable as CSV/TXT |
| Winlink & GRIB vault | offline / HF packet | 100% offline archive and header inspector for GRIB1/GRIB2 and Winlink text forecasts plus passive 300-baud HF packet via Dire Wolf (zero internet downloads; two-way VARA HF / PACTOR TX requires a transceiver and modem) |
| Time signals | shortwave | Checks the station's clock by radio when there is no internet, and verifies HF broadcast schedules |

One receiver can only be in one place on the dial. Linsder therefore patrols the signals you choose and interrupts the patrol for satellite passes. You can also keep it on one signal.

The console has more to offer:

- **Satellites:** pass predictions for weather, amateur and packet radio satellites, with fresh orbits every few hours or when you ask
- **Shortwave:** space weather, a Kp forecast, band estimates, and 100% offline local RF reception reports built strictly from signals decoded by your own receiver
- **Radiofax & HF Data:** offline propagation-aware HF broadcast scheduler, WEFAX charts with live slant/centering controls, NAVTEX/RTTY/CW bulletin archive, and offline GRIB/Winlink vault
- **Activity:** live CPU, memory/zram swap, remaining storage and `/data` folder breakdown, network/disk rates, active decoder processes, and 15-minute charts
- **Sky:** sun, moon, meteor showers and eclipses for your position
- **Clock:** UTC and local time, and a comparison with atomic clocks at national laboratories
- **Tools:** antenna lengths, distances, locators and unit conversions
- **Power:** battery level and watts, planned sleep, wake-up before a satellite pass, and a guard that switches off before the battery is empty. Not every computer wakes up by its own clock: try it once with a wake-up in 2 minutes
- **Remote access:** optional, through your own Cloudflare Tunnel
- **Flightradar24 sharing:** optional, opt-in official `fr24feed` integration (downloaded on demand on your station, never bundled) plus optional LAN Beast TCP / AVR TCP output for external feeders

## Which file do I need?

| Computer | File |
| --- | --- |
| Nearly every PC since 2006, Intel or AMD | `linsder-…-pc-x86_64.iso` |
| Older 32-bit PCs with SSE2 | `linsder-…-pc-x86.iso` |
| Raspberry Pi 3, 4, 5, 400, 500, Zero 2 W | `linsder-…-raspberrypi.img.gz` |
| Other 64-bit ARM boards | `linsder-…-arm64-boards.img.gz` |

The computer needs 1 GB of memory. The PC images start with BIOS and UEFI; switch Secure Boot off. 32-bit ARM boards, such as the first Raspberry Pi, the Pi 2 and the Pi Zero, are not supported.

**How well is this tested?** Every image is started in an emulator before it is published: it is set up, switched off, started again, and checked for lost settings. The Raspberry Pi and ARM board images have not been tried on real boards yet. If you try one, please [say how it went](https://github.com/linsderos/linsder/issues).

## Getting started

You need a USB stick or SD card of 8 GB or more, an RTL-SDR receiver and an antenna. For shortwave, the receiver has to tune below 24 MHz, as the RTL-SDR Blog V4 does.

1. **Download** the file for your computer and compare its SHA-256 with the one on the [website](https://linsderos.github.io/linsder/#download) or in `SHA256SUMS`.

   ```sh
   sha256sum FILE                     # Linux
   shasum -a 256 FILE                 # macOS
   certutil -hashfile FILE SHA256     # Windows
   ```

2. **Write it to the stick.** [balenaEtcher](https://etcher.balena.io) works on every system and accepts `.gz` files as they are. In Rufus, choose *DD image mode*. This installs Linsder on the stick or card and erases everything that was on it. If you want to keep the system of a Raspberry Pi, use another card.

3. **Set up Wi-Fi if you have no cable.** Open `linsder.conf` on the finished stick with a text editor and fill in `WIFI_SSID`, `WIFI_PSK` and `WIFI_COUNTRY`. If the station has no screen, set `ADMIN_PASSWORD` too.

4. **Start the computer from the stick.** On most PCs, F12, F10 or Esc opens the start menu. Linsder now runs in place of the usual system. The screen shows an address and a first password.

5. **Open the address** and sign in. Linsder asks for your position, which the maps and satellite passes need, and for a password of your own.

### ARM boards that need a boot loader

Boards with UEFI, or with U-Boot already on board, start from the card directly. Some others look for a boot loader at a fixed place on the card. Alpine's U-Boot files are in the `u-boot` folder of the card. Write the one for your board **after** you have written the image. `/dev/sdX` is the whole card, so check the name carefully:

```sh
# Allwinner, for example Pine A64, Orange Pi Zero 3, NanoPi NEO2
sudo dd if=u-boot/BOARD/u-boot-sunxi-with-spl.bin of=/dev/sdX bs=1024 seek=8 conv=fsync

# Rockchip: ROCKPro64, Pinebook Pro, ROC-CC and ROC-PC
sudo dd if=u-boot/BOARD/u-boot-rockchip.bin of=/dev/sdX bs=32k seek=1 conv=fsync
```

## Settings on the stick

`linsder.conf` is read at every start and can be edited on any computer. Everything in it is optional, and the file explains each line.

| Setting | Meaning |
| --- | --- |
| `WIFI_SSID`, `WIFI_PSK`, `WIFI_COUNTRY`, `WIFI_BSSID` | Wi-Fi. A cable is always preferred while it has internet |
| `IP_MODE`, `STATIC_IPS` | `dhcp` is normal. `static` and `auto` use the addresses you list |
| `ADMIN_PASSWORD` | Password for the web page and SSH, at least 8 characters. It stays readable on the stick, so clear the line after the first start if others can reach it |
| `TUNNEL_TOKEN` | Token of your own Cloudflare Tunnel |

Everything else is set in the browser and kept in the `LINSDERDATA` partition, which Linsder makes in the free space of the stick at the first start.

## Sharing ADS-B data with Flightradar24

Linsder stays strictly local by default. If you want to contribute your 1090 MHz ADS-B reception to [Flightradar24](https://www.flightradar24.com/share-your-data), open **Aircraft → Flightradar24 data sharing** (or **Settings → Flightradar24 data sharing**) and follow the 5 steps:

1. **Get an account and sharing key** on [flightradar24.com/share-your-data](https://www.flightradar24.com/share-your-data). To generate a brand-new key interactively using the official wizard over SSH, run `linsder-cli fr24 signup` (it downloads `fr24feed` if needed and imports the resulting key into Linsder automatically).
2. **Install official `fr24feed`** directly from the web console (or run `linsder-cli fr24 install`). Linsder fetches the unmodified official package straight from `repo-feed.flightradar24.com`, verifies its size and SHA-256 against the official repository index, and stores it in `/data/fr24/bin/fr24feed`. Supports `x86_64`, `x86` (`i386`), and `arm64`.
3. **Enter your `fr24key` and enable sharing.** Configure MLAT (turn off if you already feed MLAT elsewhere) and leave `fr24feed`'s own `:8754` page bound to `127.0.0.1` unless you explicitly want LAN access.
4. **Pin the receiver to ADS-B (1090 MHz)** for continuous 24/7 feeding and MLAT eligibility (with one RTL-SDR, patrol mode visits ADS-B only briefly per cycle).
5. **Confirm live status** directly in Linsder (radar code `T-…`, receiver link, tracked aircraft, MLAT health) and in your Flightradar24 feed stats page.

Prefer running `fr24feed` on another Raspberry Pi or Docker host? Enable **LAN Beast TCP & AVR TCP** in the same panel to stream Beast (`30005`) and AVR raw (`30002`) packets from `readsb` with copyable `fr24feed.ini` and `docker-compose.yml` snippets.

## Safety and privacy

- There is no built-in password. Each station makes its own at the first start.
- Visitors see nothing until you allow a read-only view in the settings.
- The station contacts the internet only for optional time, satellite orbits and space weather. All fax, text bulletins, GRIB archive files, and HF digital reception reports work strictly offline over RF (grid-down ready). Nothing you receive is sent anywhere unless you explicitly opt in to Flightradar24 sharing, and there is no usage tracking.
- The web page uses plain HTTP, so keep it inside your own network. For access from outside, use a tunnel or a VPN instead of opening a port.
- Rules about listening to radio signals and passing on what you hear differ between countries. Check yours.

## If something does not work

| Problem | Try this |
| --- | --- |
| The computer ignores the stick | Switch Secure Boot off, or write the stick again in DD image mode |
| No address on the screen | Use a cable for the first start, or check `linsder.conf` |
| "No receiver" | Another USB port, and a powered hub on small boards |
| No satellite passes | Set the position under Settings |
| Forgotten password | Write a new `ADMIN_PASSWORD` into `linsder.conf` and restart |
| Settings are lost after a restart | The stick is too small for a data partition; use 8 GB or more |

Logs are under Settings, or in `/var/log/linsderd.log` over SSH as `root`.

## Building it yourself

You need Docker. Results go to `dist/`.

```sh
./build.sh            # 64-bit PCs
./build.sh x86        # 32-bit PCs
./build.sh arm64      # Raspberry Pi and ARM boards, on an ARM computer
```

To try the console without a receiver, you only need Go:

```sh
cd server
go run ./cmd/linsderd -demo -data /tmp/linsder -listen 127.0.0.1:8080     # password: demo
```

Tests:

```sh
cd server && go test ./...
docker run --rm --privileged -v "$PWD":/work:ro alpine:3.23 sh /work/tests/net-sim.sh dhcp
python3 tests/boot.py dist/linsder-…-pc-x86_64.iso     # needs QEMU and mtools
sh tests/no-private-data.sh
```

| Folder | Contents |
| --- | --- |
| `server` | The station program in Go, with the web console inside |
| `os` | Files, services and package list added to Alpine Linux, and the image layouts |
| `build` | Scripts that compile the radio programs and assemble the images |
| `config` | The settings file that ends up on the stick |
| `tools` | The JS8 decoder and the map data converter |
| `tests` | Simulated network, start test in an emulator, check for private data |
| `site` | The website |

## Credits and licence

Linsder is made by **Atil Ihsan Yali, TA1CSF**.

It is built on [Alpine Linux](https://alpinelinux.org) by Natanael Copa and the Alpine Linux developers, and uses radio programs by many others. [THIRD_PARTY.md](THIRD_PARTY.md) names them with their licences. Linsder is independent of Alpine Linux and not endorsed by it.

Linsder's own code is free software under the [GNU General Public License, version 3](LICENSE).
