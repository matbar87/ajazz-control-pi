# Licencje

*[English version](../LICENSES.md)*

Sam KlikarOS jest dostępny na licencji [Apache 2.0](../../LICENSE). Możesz go używać, zmieniać i sprzedawać, także w zamkniętych produktach,
jeśli zachowasz tekst licencji, informacje o prawach autorskich i plik [`NOTICE`](../../NOTICE) z nazwiskiem autora oraz oznaczysz zmienione pliki.

Obraz systemu zawiera też cudze programy. Dokładne wersje i adresy źródeł są w `os/versions.sh`, sposób budowania w `os/build.sh`
i `os/deps.sh`. Teksty licencji oprogramowania układów są też na karcie SD, w katalogu `licencje`.

| Składnik | Licencja | Źródło |
|---|---|---|
| Linux dla Raspberry Pi | GPL-2.0 | [raspberrypi/linux](https://github.com/raspberrypi/linux), wersja z pliku `extra/git_hash` w [raspberrypi/firmware](https://github.com/raspberrypi/firmware) |
| BusyBox | GPL-2.0 | [busybox.net](https://busybox.net) |
| libnl | LGPL-2.1 | [thom311/libnl](https://github.com/thom311/libnl) |
| wpa_supplicant | BSD-3-Clause | [w1.fi](https://w1.fi) |
| musl (dołącza go kompilator zig) | MIT | [musl.libc.org](https://musl.libc.org) |
| Pliki startowe Raspberry Pi | licencja Broadcom, tylko dla urządzeń Raspberry Pi | [raspberrypi/firmware](https://github.com/raspberrypi/firmware) |
| Oprogramowanie Wi-Fi | licencje Cypress i Synaptics | [RPi-Distro/firmware-nonfree](https://github.com/RPi-Distro/firmware-nonfree) |
| Oprogramowanie Bluetooth | licencje Cypress i Synaptics | [RPi-Distro/bluez-firmware](https://github.com/RPi-Distro/bluez-firmware) |
| wireless-regdb | ISC | [wireless-regdb](https://git.kernel.org/pub/scm/linux/kernel/git/wens/wireless-regdb.git) |
| Go, golang.org/x | BSD-3-Clause | [go.dev](https://go.dev) |
| goja, regexp2, sourcemap, pprof | MIT, MIT, BSD-2-Clause, Apache-2.0 | [dop251/goja](https://github.com/dop251/goja) |
| rsc.io/qr (kody QR) | BSD-3-Clause | [rsc/qr](https://github.com/rsc/qr) |
| Czcionka Barlow Semi Condensed | OFL-1.1 | [jpt/barlow](https://github.com/jpt/barlow) |

Sposób porozumiewania się z urządzeniami sprawdzałem w projektach: opendeck-akp03, opendeck-akp153, mirajazz i ajazz-akp03e (panele), w sterowniku fbtft z Linuksa i nakładkach device tree Waveshare (ekrany GPIO), tinytuya i tuya-device-sharing-sdk (Tuya),
SonoffLAN (Sonoff), SoCo (Sonos), pychromecast (Chromecast), greeclimate (Sinclair), msmart-ng, midea-beautiful-air i midea-cloud-control (Midea), python-miio, hass-xiaomi-miot
i Xiaomi-cloud-tokens-extractor (Xiaomi), gvigroux/hon, vjt/peppina i pyhOn (hOn). Kod w tym repozytorium jest napisany od nowa.
