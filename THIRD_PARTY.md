# Who made what

Linsder is put together by Atil Ihsan Yali, TA1CSF. Most of the work inside an image was done by other people. Thank you.

## The operating system

Linsder is built on [Alpine Linux](https://alpinelinux.org), founded and led by Natanael Copa and developed by the Alpine Linux Development Team. The images are made with Alpine's own `mkimage` scripts from the [aports](https://gitlab.alpinelinux.org/alpine/aports) repository and contain unmodified Alpine packages. Alpine Linux is a trademark of its owners. Linsder is an independent project and is not endorsed by Alpine.

Each package keeps its own licence. The main ones:

| Part | Licence |
| --- | --- |
| Linux kernel, BusyBox, apk-tools | GPL-2.0-only |
| musl, alpine-conf, Dropbear | MIT |
| OpenRC | BSD-2-Clause |
| wpa_supplicant | BSD-3-Clause |
| GRUB | GPL-3.0-or-later |
| Syslinux, chrony, U-Boot | GPL-2.0-or-later |
| Network card firmware | The makers' own licences, see [linux-firmware](https://gitlab.com/kernel-firmware/linux-firmware/-/blob/main/WHENCE) |
| Raspberry Pi boot files | [Broadcom licence](https://github.com/raspberrypi/firmware/blob/master/boot/LICENCE.broadcom), for use on a Raspberry Pi only |

## The radio programs

| Program | Used for | By | Licence |
| --- | --- | --- | --- |
| [rtl-sdr-blog](https://github.com/rtlsdrblog/rtl-sdr-blog) | The receiver driver | Osmocom, RTL-SDR Blog | GPL-2.0 |
| [readsb](https://github.com/wiedehopf/readsb) | ADS-B | Salvatore Sanfilippo, Mictronics, Matthias Wirth | GPL-3.0-or-later |
| [acarsdec](https://github.com/TLeconte/acarsdec) | ACARS | Thierry Leconte | LGPL-2.0 |
| [libacars](https://github.com/szpajder/libacars) | ACARS messages | Tomasz Lemiech | MIT |
| [Dire Wolf](https://github.com/wb2osz/direwolf) | APRS | John Langner, WB2OSZ | GPL-2.0-or-later |
| [ft8_lib](https://github.com/kgoba/ft8_lib) | FT8 | Karlis Goba, YL3JG | MIT |
| [gfsk8-modem-clean](https://github.com/jfrancis42/gfsk8-modem-clean) | JS8 | J. Francis; protocol by Jordan Sherer, KN4CRD | GPL-3.0 |
| [SatDump](https://github.com/SatDump/SatDump) | Weather satellites | Aang23 and contributors | GPL-3.0 |
| [go-satellite](https://github.com/joshuaferrara/go-satellite) | Orbit calculations | Joshua Ferrara | BSD-2-Clause |
| [Go](https://go.dev), x/crypto, x/image | The station program itself | The Go Authors | BSD-3-Clause |
| [cloudflared](https://github.com/cloudflare/cloudflared) | Optional remote access | Cloudflare | Apache-2.0 |
| [fr24feed](https://www.flightradar24.com/share-your-data) | Optional Flightradar24 ADS-B sharing (downloaded on demand on the user's station from `repo-feed.flightradar24.com`, never bundled in Linsder images) | Flightradar24 AB | Flightradar24 binary licence |

## Data

| Data | From | Terms |
| --- | --- | --- |
| Coastlines and borders | [Natural Earth](https://www.naturalearthdata.com) | Public domain |
| Meaning of coded aircraft messages | Notes and [decoder](https://github.com/airframesio/acars-decoder-typescript) of the [Airframes](https://airframes.io) project | MIT |
| Airports | [OurAirports](https://ourairports.com/data/) | Public domain |
| Satellite orbits | [CelesTrak](https://celestrak.org), Dr. T.S. Kelso | Free, with fair use |
| Typeface | [Barlow](https://github.com/jpt/barlow) by Jeremy Tribby | SIL Open Font License 1.1 |
| Space weather | [NOAA SWPC](https://www.swpc.noaa.gov) | Public domain |

## Source code

Every release on GitHub comes with an archive of the exact sources of the radio programs that are compiled for it. The sources of the Alpine packages are at Alpine's aports repository in the branch named in `build/versions.env`. The `packages.txt` file next to each image lists every package with its version. If something is missing, open an issue and it will be provided.
