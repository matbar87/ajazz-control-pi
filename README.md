<img src="internal/web/ui/icon.svg" width="96" alt="">

# KlikarOS

*[Polska wersja](README.pl.md)*

A small operating system for the Raspberry Pi Zero W that controls your home from an Ajazz AKP03E panel: six keys with screens,
three buttons and three knobs. It boots into RAM, shows the state of your devices on the keys and is set up in a browser on your
home network. The panel's own firmware does not need to be changed.

KlikarOS is an independent project. It is not made or supported by Ajazz.

**[⬇ Download the latest release](../../releases/latest)** · [Connect the hardware](#connect-the-hardware) · [Install](#install) · [What it can do](#what-it-can-do)

## What you need

| | |
|---|---|
| **Raspberry Pi Zero W** or **Zero 2 W** | A small computer with Wi-Fi. KlikarOS is made for the slower Zero W, so the newer one is not needed. |
| **Ajazz AKP03E** | A USB panel: six keys with screens, three round buttons and three knobs that can also be pressed. Similar panels, such as the AKP03 without "E" or the AKP153E, have not been tested. |
| **micro SD card** | 1 GB or more. The system takes up little space and only writes to the card when you change something. |
| **OTG adapter** | From micro USB to a regular USB-A socket. The panel's cable plugs into it. |
| **5 V power supply** | With a micro USB plug, ideally 2.5 A. It powers the panel too. |
| **2.4 GHz Wi-Fi** | The Zero W can't see 5 GHz networks. You can use a USB network adapter instead. |

## Connect the hardware

![Power supply to the PWR port, panel through an OTG adapter to the USB port](docs/connection.svg)

Hold the Raspberry Pi with the row of pins at the top and the card slot on the left. Of the two small ports at the bottom right:

1. The **middle one, `USB`**, is for the panel: plug in the OTG adapter and the panel's cable into the adapter.
2. The **one on the right, `PWR`**, is for the power supply. Connect it last, with the card already in the slot.

The ports look the same, but only `USB` carries data. In the other one the panel lights up with its logo and nothing else happens.

## Install

1. Download `klikaros-….img.zip` from the **[latest release](../../releases/latest)**. You don't need to unpack it.
2. Install [Raspberry Pi Imager](https://www.raspberrypi.com/software/) on your computer and put the card in the reader.
   Choose your Raspberry Pi model, then *Use custom* at the bottom of the system list and the downloaded file, and finally the card.
   Skip the extra settings: they are for a different system. Writing erases everything on the card.
3. Put the card in the Raspberry Pi and connect the power. When the system has started, the first instructions appear on the keys.
4. Give it your Wi-Fi details in one of two ways:
   - **with a phone:** connect to the `KlikarOS-Setup` network. The password is shown on the keys. The page
     for choosing a network opens by itself. If it doesn't, go to `http://192.168.4.1`.
   - **on a computer:** before putting the card into the Raspberry Pi, create a file named `wifi.txt` on it:
     ```
     ssid=YourNetworkName
     password=YourWifiPassword
     ```
     The file disappears from the card after the first start.
5. Open `http://klikaros.local` on a phone or computer in the same network. If the address doesn't work, look for the IP address
   of the "klikaros" device in your router.
6. Choose English or Polish, enter the six digits shown on the keys and set your own password.
7. In the *Store* tab turn on the modules for your devices, and in *Layout* put them on the keys.

Later versions install from the *System* tab, without taking out the card.

Instead of Wi-Fi you can connect a USB network adapter. You can change the language later in the *System* tab.

**The panel shows only a logo?** Most often the cables are swapped: the panel belongs in the `USB` port and the power supply in `PWR`.
If they are right, connect your phone to the `KlikarOS-Setup` network with the password `12345678` and open `http://192.168.4.1`.
The page tells you what the system sees on USB. Enter `12345678` instead of the code from the keys as well. This password works only without
a panel and until you set your own. After that the emergency password is in the file `PASSWORD.txt` on the card.

## What it can do

- **Keys** show the state of your devices. For every state you can change the icon, text and colours, upload your own icon
  (PNG, JPG or SVG) and choose one of the icon themes.
- **Round buttons and knobs** change pages and brightness by default. You can assign something else to each of them,
  for one page or for all.
- **Subpages:** a page can have its own subpages. On such a page the left and right button switch subpages and the middle one goes back
  to the first page; you can change this for every page, or switch subpages with a key or knob.
- **Knobs** are also buttons. Turning changes the volume, brightness or temperature, seeks in a track or runs two commands:
  one to the left and one to the right, for example previous and next track. Pressing and holding do whatever you choose.
  "Ready-made sets" configure things like volume with press-to-mute in one step.
- **Anything a knob does** can also go on a key: volume up, dim the light, skip 15 seconds, next album, playlist or favourite.
- **Covers** from Sonos and Spotify: the cover of what is playing can be shown on a key. When you pick a track or album
  with a knob, it takes up four keys, next to the title and artist.
- **Screensaver:** after a minute without use it shows the date, time, weather and cover. Change its keys, delay and the brightness by day
  and at night in *Layout*, *Screensaver*. Pressing anything goes back to the last page.
- **Panel lock** under a padlock key: you see the screensaver, and the keys and knobs do nothing. Press four keys in order to unlock it,
  following numbers shown on the panel or your own code. A forgotten code is no problem, because you can also unlock the panel in the browser.
- **Setup on the panel itself:** hold the middle round button for 2 seconds, then press a key.
  On a free key you choose a module and a device. A used one can be changed, moved, deleted, or given another action and look.
  Every choice is saved right away. The bottom left key and the left button go back, and the knobs scroll through pages.
- **Control screen:** hold a device's key. The knobs then change what you see in the top row, for example
  fan speed, temperature or volume, and the other keys hold commands. "Turn off in" turns the device off after a chosen time.
  The countdown is lost when the panel is unplugged. If you assign something else to holding, you will also find this screen in the command list.
- **Your own timer:** press its key, set the minutes with a knob, press the knob, set the seconds and press again.
  Pressing the key while it runs stops it.
- **Scenes** run several commands at once.
- **Settings backup** is saved to a file. It also contains device keys, passwords and access to accounts from modules, so treat it like a password.

| Module | What it supports | What it requires |
|---|---|---|
| Tuya | Wi-Fi sockets, power strips, lights | scanning a QR code once in the Smart Life app |
| Sonoff | sockets and relays on the home network | DIY mode or a one-time eWeLink sign-in with a key from dev.ewelink.cc |
| Sonos | Sonos and IKEA Symfonisk | nothing |
| Chromecast | Google Cast TVs and screens | nothing |
| Spotify | playback control | a Premium account and your own Client ID |
| Weather | Open-Meteo | the name of a town |
| Time | stopwatch, timers, date, world clocks | nothing |
| Calendar | Google and Outlook through an iCal address | an iCal address |
| Sinclair air conditioning | air conditioners from the Gree+ and EWPE Smart apps | an air conditioner on your home Wi-Fi |
| NetHome Plus air conditioning | Sinclair, Midea and others from the NetHome Plus app | a NetHome Plus account (e-mail and password) |
| hOn washing machine | state and time left for Haier, Candy and Hoover appliances | an hOn account (e-mail and password) |
| Xiaomi | vacuum, camera (sleep, monitoring), temperature sensors, sockets | a Xiaomi account |

From the store:

| Module | What it supports | What it needs |
|---|---|---|
| Home Assistant | whatever you have in Home Assistant | an address and a token |
| Shelly and Tasmota | relays, lights, blinds, sensors | nothing, or a password if one is set |
| WLED | LED strips, brightness and presets | nothing |
| Philips Hue | lights, rooms, scenes, sensors | a press of the button on the bridge |
| MQTT and Zigbee2MQTT | Zigbee devices and your own topics | the MQTT server's address |
| LG TV, Samsung TV | power, volume, sources, apps | a confirmation on the TV screen |
| Internet radio | stations on Sonos and Chromecast speakers | the Sonos or Chromecast module |
| Computer | turning on over the network and checking if it runs | a MAC address |
| Pi-hole and AdGuard | ad blocking and pausing it | an address and a password |
| Air quality (Poland) | measurements from the Polish GIOŚ stations | the name of a town in Poland |
| Waste collection | dates from an iCal calendar or entered by hand | a schedule |
| Departures | next departures from a stop | a stop name |
| Custom addresses | your own HTTP addresses under a key | an address |

### What it can't do

- Google does not share the device list from Google Home, so the panel connects to devices directly.
- Tuya devices that the panel can't see on the home network, and sockets and lights behind a Zigbee or Bluetooth gateway, work over the internet through a Smart Life account. Sensors behind a gateway are not shown.
- The Sonoff module works only on the home network, so the device needs LAN control enabled in eWeLink.
- The hOn module uses an unofficial connection to the Haier server, so it may stop working if they change something.
- Sonos albums are the ones in your favourites in the Sonos app, and Spotify albums are the ones saved in your library.
- The Xiaomi module does not show the camera picture or send the vacuum to chosen rooms.
- The older panel revision (USB `0300:1001`–`1003`) does not report key releases, so it has no "when held" action.

## Updates

When you open the configuration, the panel checks GitHub for a newer version. You start the update with a button.
You can also turn on automatic updates at a chosen hour in *System* (3:00 to begin with). The panel waits if someone is using it or a timer
is running, and never returns by itself to a version it rolled back from.
A new version starts on trial: if it can't see the panel or the network, or doesn't start at all, the previous one comes back. Your settings stay.

## For the repository owner

Once, before the first release:

1. *Settings → Secrets and variables → Actions → New repository secret*: name `AJAZZ_KLUCZ`, value: the private key.
   The public key is in `internal/update/klucz-publiczny.txt`. Without the matching private key, installed panels
   will not accept updates, so keep a copy of it outside GitHub.
2. *Settings → General → Change visibility*: public. The panel downloads releases and the store without signing in.

Then:

- **A new system version:** add a new number and a description of the changes at the top of [`WERSJA`](WERSJA) (Polish) and [`WERSJA.en`](WERSJA.en) (English)
  and leave older ones below. After merging into `main` the release builds and publishes itself, and the previous one disappears,
  so GitHub always holds only the newest.
- **Modules in the store** publish themselves after a change in `modules/` on the `main` branch. A changed module needs a higher version number.

To build it yourself (Linux), run `os/build.sh 1.0.0`. The result is in `dist/`.

## More

- [How the system works](docs/SYSTEM.md)
- [How to write a module](docs/MODULES.md)

## Author and licence

Created by **Mateusz Barniak** · [barniak.net](https://barniak.net/) · [mateusz@barniak.net](mailto:mateusz@barniak.net)

Available under the [Apache License 2.0](LICENSE). You may use, change and share it, also commercially, as long as you keep the information about the author
from the [`NOTICE`](NOTICE) file. The image also contains [components by other authors](docs/LICENSES.md).
Product names belong to their owners and are used only to describe compatibility.
