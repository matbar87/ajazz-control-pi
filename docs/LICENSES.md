# Licences

*[Polska wersja](pl/LICENCJE.md)*

KlikarOS itself is available under the [Apache License 2.0](../LICENSE). You may use, change and sell it, also in closed products,
as long as you keep the licence text, the copyright notices and the [`NOTICE`](../NOTICE) file that names the author, and mark the files you changed.

The system image also contains programs written by others. Exact versions and source addresses are in `os/versions.sh`, and the way they
are built is in `os/build.sh` and `os/deps.sh`. The licence texts of the chip firmware are also on the SD card, in the `licencje` directory.

| Component | Licence | Source |
|---|---|---|
| Linux for Raspberry Pi | GPL-2.0 | [raspberrypi/linux](https://github.com/raspberrypi/linux), the version from `extra/git_hash` in [raspberrypi/firmware](https://github.com/raspberrypi/firmware) |
| BusyBox | GPL-2.0 | [busybox.net](https://busybox.net) |
| libnl | LGPL-2.1 | [thom311/libnl](https://github.com/thom311/libnl) |
| wpa_supplicant | BSD-3-Clause | [w1.fi](https://w1.fi) |
| musl (added by the zig compiler) | MIT | [musl.libc.org](https://musl.libc.org) |
| Raspberry Pi boot files | Broadcom licence, for Raspberry Pi devices only | [raspberrypi/firmware](https://github.com/raspberrypi/firmware) |
| Wi-Fi firmware | Cypress and Synaptics licences | [RPi-Distro/firmware-nonfree](https://github.com/RPi-Distro/firmware-nonfree) |
| Bluetooth firmware | Cypress and Synaptics licences | [RPi-Distro/bluez-firmware](https://github.com/RPi-Distro/bluez-firmware) |
| wireless-regdb | ISC | [wireless-regdb](https://git.kernel.org/pub/scm/linux/kernel/git/wens/wireless-regdb.git) |
| Go, golang.org/x | BSD-3-Clause | [go.dev](https://go.dev) |
| goja, regexp2, sourcemap, pprof | MIT, MIT, BSD-2-Clause, Apache-2.0 | [dop251/goja](https://github.com/dop251/goja) |
| rsc.io/qr (QR codes) | BSD-3-Clause | [rsc/qr](https://github.com/rsc/qr) |
| Barlow Semi Condensed font | OFL-1.1 | [jpt/barlow](https://github.com/jpt/barlow) |

I checked how devices communicate in these projects: opendeck-akp03, opendeck-akp153, mirajazz and ajazz-akp03e (the panels), the Linux fbtft driver and the Waveshare device tree overlays (GPIO screens), tinytuya and tuya-device-sharing-sdk (Tuya),
SonoffLAN (Sonoff), SoCo (Sonos), pychromecast (Chromecast), greeclimate (Sinclair), msmart-ng, midea-beautiful-air and midea-cloud-control (Midea), python-miio,
hass-xiaomi-miot and Xiaomi-cloud-tokens-extractor (Xiaomi), gvigroux/hon, vjt/peppina and pyhOn (hOn). The code in this repository is written from scratch.
