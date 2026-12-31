# Ajazz Control Pi: plan

Panel Ajazz AKP03E podłączony na stałe do Raspberry Pi Zero W steruje domem i pokazuje
jego stan. Konfiguracja odbywa się w przeglądarce, w sieci lokalnej.

Makiety: https://claude.ai/artifact/LFhvieLekQvCFyAFo23MuG

## 1. Najważniejsze ustalenia

| Pytanie | Odpowiedź |
|---|---|
| Czy zmieniać firmware w Ajazz? | Nie. Panel jest zwykłym urządzeniem USB HID, a otwarte sterowniki obsługują go bez programu producenta. |
| Czy Zero W wystarczy? | Pod względem pamięci tak, z dużym zapasem. Szybkość potwierdzi etap 0. Zero 2 W zostaje w rezerwie. |
| Czy da się przejąć urządzenia z Google Home? | Nie znalazłem interfejsu Google dla Linuksa. Łączymy się bezpośrednio z Tuya, Sonoff, Sonos i Chromecastem. |
| Czy system może działać z RAM-u? | Tak. Karta SD służy do startu i do zapisu ustawień. |
| Czy nieudana aktualizacja zablokuje urządzenie? | Nie powinna: są dwie kopie systemu i automatyczny powrót do poprzedniej. |

## 2. Sprzęt

### Panel AKP03E

- 6 klawiszy LCD (3 × 2), pod nimi 3 okrągłe przyciski bez ekranu.
- 3 pokrętła z obrotem i wciśnięciem: duże u góry, dwa małe pod nim.
- Obrazek klawisza ma ok. 60 × 60 px, więc mieści ikonę albo liczbę i jedno krótkie słowo.

Są dwie rewizje. Program rozpozna je po identyfikatorze USB:

| | Rewizja 1 (`0300:1002`) | Rewizja 2 (`0300:3002`) |
|---|---|---|
| Obrazek w sterowniku `opendeck-akp03` | 60 × 60, bez obrotu | 64 × 64, obrót 90° |
| Wykrywa puszczenie klawisza | nie | tak |
| Akcja „po przytrzymaniu” | niedostępna | dostępna |

Drugie źródło (`tomekceszke/ajazz-akp03e`) podaje dla rewizji 2 obrazek 60 × 60 i obrót 270°.
Rozstrzygnie to próba na Twoim egzemplarzu. Panel wymaga też okresowego sygnału
podtrzymania; `opendeck-akp03` wysyła go co 15 s.

### Połączenie i zasilanie

```
zasilacz 5 V ──► port PWR   [Pi Zero W]   port USB ──► adapter OTG ──► kabel USB ──► AKP03E
```

- Potrzebny jest adapter micro-USB OTG. Panel wpina się do portu `USB`, nie `PWR`.
- Raspberry Pi zaleca dla Zero W zasilacz 1,2 A, a prąd portu USB ogranicza tylko zasilacz,
  płytka i złącze. Poboru panelu nie znalazłem w specyfikacji, dlatego przyjmuję zasilacz 5 V / 2,5 A.
- Wi-Fi w Zero W działa tylko w paśmie 2,4 GHz. Pi musi widzieć tę samą sieć lokalną co gniazdka i głośniki.

### Ocena Zero W

Zbudowałem próbny program w Go dla ARMv6: 8 środowisk JavaScript, rysowanie 18 obrazków
95 × 95 px (więcej niż potrzebuje AKP03E) i serwer HTTP. Uruchomiłem go w emulatorze procesora ARM1176.

| Pomiar | Wynik |
|---|---|
| Pamięć programu razem z emulatorem | 42 MB z 512 MB |
| Plik programu | 16 MB, po kompresji 4 MB |

Emulator nie mierzy prawdziwej szybkości, więc czas reakcji zmierzymy na Zero W w etapie 0.
**Próg:** reakcja klawisza poniżej 100 ms, a gniazdka w sieci lokalnej poniżej 300 ms.
Jeśli Zero W go nie spełni, ten sam program zadziała na Zero 2 W; w obrazie systemu
trzeba będzie dodać jądro i sterownik Wi-Fi dla tej płytki.

## 3. System

Minimalny obraz z **Buildroot** (gotowa konfiguracja `raspberrypi0w`): jądro, Wi-Fi, program
główny i niewiele więcej. Nie ma menedżera pakietów ani środowiska graficznego.
Alternatywą jest Alpine Linux w trybie „diskless”: łatwiej go zacząć, ale trudniej wydawać jako
jeden podpisany plik.

Podział karty SD:

| Partycja | Zawartość | Zapis |
|---|---|---|
| 1 | pliki startowe i `autoboot.txt` (wybór kopii) | tylko po aktualizacji |
| 2 | system A | tylko przy aktualizacji |
| 3 | system B | tylko przy aktualizacji |
| 4 | ustawienia, moduły, klucze | przy zmianie ustawień |

Cały system rozpakowuje się do RAM-u. Stany urządzeń i logi zostają w RAM-ie, dzięki czemu
karta się nie zużywa, a zanik prądu nie uszkadza systemu.

## 4. Program

Jeden plik wykonywalny w **Go**:

```
AKP03E ◄─USB─► sterownik panelu ◄─► strony i klawisze ◄─► magistrala stanów ◄─► moduły ◄─► urządzenia
                                          ▲
                              konfigurator WWW + API
```

- **Sterownik panelu** wysyła obrazki tylko wtedy, gdy się zmieniły. Model opisuje profil
  (liczba klawiszy, przycisków i pokręteł), więc można później dodać inne panele Ajazz.
- **Rysowanie** łączy ikonę, liczbę, napis i kolor zależnie od stanu: włączone, wyłączone,
  brak sieci lub własny stan modułu.
- **Magistrala stanów** przenosi zmiany w obie strony: gniazdko włączone telefonem od razu
  zmienia wygląd klawisza.
- **Konfigurator** to strona pod adresem `http://ajazz.local` z żywym podglądem panelu.

Każdy klawisz, przycisk i pokrętło ma osobne przypisanie: dla jednej strony lub dla wszystkich.
Domyślnie okrągłe przyciski to: poprzednia strona, Dom, następna strona. Duże pokrętło ustawia
głośność Sonosa, lewe Spotify, prawe jasność panelu.

## 5. Moduły i sklep

Moduł to paczka z opisem, ikonami i kodem JavaScript. Działa w odizolowanym środowisku i może
tylko to, na co pozwala jego opis:

```json
{
  "id": "weather",
  "name": "Pogoda",
  "version": "1.0.0",
  "api": 1,
  "permissions": { "http": ["api.open-meteo.com"] },
  "settings": [{ "id": "city", "type": "location", "label": "Miejscowość" }],
  "keys": [{ "id": "temperature", "label": "Temperatura", "states": ["info", "offline"] }],
  "knobs": []
}
```

JavaScript, a nie programy binarne: autor nie musi kompilować kodu dla ARMv6, a moduł nie ma
dostępu do plików ani innych modułów. Moduł, który się zawiesi, zostanie zatrzymany, a reszta działa dalej.

**Sklep** to osobne publiczne repozytorium. Nowy moduł trafia tam przez pull request, automat
sprawdza opis i uprawnienia, a potem publikuje podpisany katalog z sumami kontrolnymi.
Przed instalacją użytkownik widzi listę uprawnień.

### Moduły na start

| Moduł | Połączenie | Stan zwrotny | Czego wymaga |
|---|---|---|---|
| Sonos (Symfonisk) | lokalnie | tak | niczego |
| Chromecast | lokalnie | tak | niczego |
| Pogoda (Open-Meteo) | internet | nie dotyczy | nazwy miejscowości |
| Tuya | lokalnie | tak | konta Tuya, żeby raz pobrać klucze urządzeń |
| Sonoff | lokalnie, w razie potrzeby chmura | tak | konta eWeLink (poza trybem DIY) |
| Spotify | internet | tak, przez odpytywanie | konta Premium i własnego identyfikatora aplikacji |

Dalsze kandydatury: Asystent Google, Home Assistant, MQTT, sceny łączące kilka urządzeń.

### Ograniczenia, które wpływają na działanie

- **Google Home.** Znalezione źródła opisują Home APIs tylko dla Androida i iOS. Oficjalnej
  dokumentacji nie mogłem otworzyć z tego środowiska. Lista urządzeń z Google Home nie
  zaimportuje się więc sama; konfigurator wykryje urządzenia w sieci. Rezerwą jest moduł
  Asystent Google, który wysyła komendy tekstowe, ale nie zna stanu urządzenia.
- **Spotify na Symfonisku.** Spotify oznacza głośniki Sonos jako urządzenia, które nie przyjmują
  poleceń z jego API. Głośność i pauzę na Symfonisku obsłuży moduł Sonos, a moduł Spotify
  pozostałe głośniki, telefon i komputer.
- **Logowanie do Spotify.** Spotify nie pozwala wrócić po logowaniu na adres `http://ajazz.local`.
  Rozwiązanie: mała strona pomocnicza na GitHub Pages (HTTPS), która odsyła kod logowania do panelu.
- **Chromecast.** Sterujemy odtwarzaniem i głośnością, uruchamiamy aplikacje i wyświetlamy własne
  obrazy, np. planszę z pogodą. Wnętrza aplikacji takich jak Netflix tak sterować się nie da.

## 6. Aktualizacje z GitHuba

1. Po wejściu do konfiguracji program sprawdza najnowsze wydanie i pokazuje listę zmian.
2. Po kliknięciu „Aktualizuj teraz” pobiera obraz i sprawdza podpis.
3. Zapisuje go do nieużywanej kopii (A lub B) i uruchamia **próbnie** mechanizmem `tryboot`.
4. Nowa wersja sprawdza, czy działają panel, Wi-Fi i konfigurator. Jeśli tak, zatwierdza się.
5. Jeśli nie, zwykły restart przywraca poprzednią wersję. Przy zawieszeniu restart wymusi sprzętowy watchdog.

Dokumentacja Raspberry Pi podaje, że `tryboot` działa na wszystkich modelach. Moduły
aktualizują się osobno i nie wymagają restartu.

Wydania i sklep muszą być publiczne, żeby panel pobierał je bez hasła. **To repozytorium jest
teraz prywatne.** Przed etapem 6 trzeba je upublicznić albo wydawać obrazy z osobnego publicznego.

## 7. Bezpieczeństwo

- Pierwsze wejście wymaga sześciocyfrowego kodu wyświetlonego na klawiszach, potem własnego hasła.
- Konfigurator działa tylko w sieci lokalnej. SSH jest domyślnie wyłączone.
- Klucze urządzeń i tokeny leżą na partycji ustawień i nigdy nie wracają do przeglądarki.
  Karta SD nie jest szyfrowana, więc ktoś, kto ją wyjmie, może je odczytać.
- W sieci lokalnej konfigurator używa HTTP: przeglądarki ostrzegałyby przed własnym certyfikatem.
- Aktualizacje i katalog sklepu są podpisane. Klucz prywatny nie trafia do repozytorium.

## 8. Etapy

| Etap | Wynik | Kiedy gotowe |
|---|---|---|
| 0. Próba sprzętu | mały program testowy na Raspberry Pi OS Lite | 6 obrazków stoi prosto, działają wszystkie przyciski i pokrętła, znamy rewizję, pobór prądu i czas reakcji |
| 1. Rdzeń | strony, klawisze, stany, pokrętła | panel przełącza strony i przeżywa odłączenie kabla |
| 2. Konfigurator | ekrany z makiet i symulator panelu | układ da się zmienić z telefonu, bez restartu |
| 3. Moduły bez kont | Sonos, Chromecast, Pogoda | zmiana głośności w aplikacji pojawia się na klawiszu |
| 4. Moduły z kontami | Tuya, Sonoff, Spotify | gniazdka działają po odcięciu internetu (tam, gdzie wspierają tryb lokalny) |
| 5. Własny system | obraz na kartę, start z RAM-u, konfiguracja Wi-Fi z telefonu | 50 wyłączeń zasilania bez uszkodzenia systemu |
| 6. Sklep i aktualizacje | publiczny katalog, podpisane wydania | celowo zepsuta wersja sama się wycofuje |

Etapy 1–4 mogą powstawać na symulatorze, ale etap 0 idzie pierwszy, bo rozstrzyga o wyborze płytki.

## 9. Do rozstrzygnięcia

1. Rewizja panelu: wynik `lsusb` (`0300:1002` lub `0300:3002`).
2. Czy to repozytorium ma być publiczne, czy powstanie osobne na wydania.
3. Czy masz Spotify Premium.
4. Które modele Sonoff i Tuya posiadasz. Urządzenia Tuya na Zigbee lub Bluetooth wymagają bramki
   i nie zadziałają bezpośrednio przez Wi-Fi.
5. Do sprawdzenia przed etapem 4: aktualne zasady dostępu do chmur Tuya i eWeLink dla własnych aplikacji.

## Źródła

- Protokół panelu: [opendeck-akp03](https://github.com/4ndv/opendeck-akp03),
  [mirajazz](https://github.com/4ndv/mirajazz), [ajazz-akp03e](https://github.com/tomekceszke/ajazz-akp03e)
- Wygląd panelu: [akp03-control-deck](https://github.com/trentster/akp03-control-deck)
- Raspberry Pi: [dokumentacja `tryboot`, `autoboot.txt` i zasilania](https://github.com/raspberrypi/documentation)
- Spotify: [adresy powrotne](https://developer.spotify.com/documentation/web-api/concepts/redirect_uri),
  [zmiany z lutego 2026](https://developer.spotify.com/documentation/web-api/tutorials/february-2026-migration-guide),
  [głośniki Sonos](https://community.spotify.com/t5/Spotify-for-Developers/Please-document-that-the-API-doesn-t-support-Sonos-devices/m-p/5327929/highlight/true)
- Google Home: [zapowiedź Home APIs](https://developers.googleblog.com/en/home-apis-enabling-all-developers-to-build-for-the-home/),
  [komendy przez Asystenta](https://www.home-assistant.io/integrations/google_assistant_sdk/)
- Sonoff: [protokół DIY](https://help.sonoff.tech/docs/DIY-MODE-API-PROTOCOL), [SonoffLAN](https://github.com/alexxit/sonofflan)
- Tuya: [tinytuya](https://pypi.org/project/tinytuya)
