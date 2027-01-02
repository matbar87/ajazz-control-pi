"""Atrapy urządzeń i serwerów dla modułów ze sklepu; uruchamia je fakes.py.

WebSocket obsługuje biblioteka websockets, a MQTT serwer amqtt, więc nasz własny
klient w module rozmawia z obcym programem.
"""
import asyncio, base64, hashlib, hmac, json, logging, os, re, socket, threading, time
import urllib.parse


def start(F, zc, tls):
    global fakes, Web, STATE, note
    fakes, Web, STATE, note = F, F.Web, F.STATE, F.note
    logging.getLogger("amqtt").setLevel(logging.ERROR); logging.getLogger("websockets").setLevel(logging.CRITICAL)
    wol()
    shelly(zc); wled(zc); hue(tls); adblock(); internet(); midea(); tuya_qr(); ewelink()
    threading.Thread(target=lambda: asyncio.run(aio(tls)), daemon=True).start()
    while not STATE.get("aio"): time.sleep(0.05)


def service(zc, typ, name, ip, port, props=None):
    info = fakes.ServiceInfo(typ + ".local.", f"{name}.{typ}.local.", port, properties=props or {}, server=name + ".local.", addresses=[socket.inet_aton(ip)])
    threading.Thread(target=zc.register_service, args=(info,), daemon=True).start()  # rozgłaszanie trwa, a jest ich kilka


def wol():
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind(("0.0.0.0", 9))
    def loop():
        while True:
            b, _ = s.recvfrom(1024)
            if len(b) == 102 and b[:6] == b"\xff" * 6 and b[6:] == b[6:12] * 16:
                mac = b[6:12].hex(); note("wol", mac)
                if mac == "aabbccdd0001": STATE["lg"]["power"] = "Active"; STATE["lg"]["up"] = True
                if mac == "aabbccdd0002": STATE["samsung"].update(power="on", up=True)
            else: note("wol zły pakiet", b[:20].hex())
    threading.Thread(target=loop, daemon=True).start()


# ---- Shelly i Tasmota ----
def shelly(zc):
    one = STATE["shelly1"] = {"on": False, "bri": 40, "light": True}
    two = STATE["shelly2"] = {"on": True, "pos": 30, "state": "stopped", "light": False, "bri": 70, "cal": True}
    tas = STATE["tasmota"] = {"on": True, "dim": 55}
    PASS = "tajne-haslo"

    class One(Web):
        def do_GET(self):
            u = urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
            if u.path == "/shelly": return self.reply({"type": "SHSW-PM", "mac": "AABBCC000001", "auth": True, "fw": "x", "num_outputs": 1})
            if self.headers.get("Authorization") != "Basic " + base64.b64encode(f"admin:{PASS}".encode()).decode():
                self.send_response(401); self.send_header("WWW-Authenticate", 'Basic realm="Shelly"'); self.send_header("Content-Length", "0"); self.end_headers(); return
            if u.path == "/settings": return self.reply({"name": "Lampka nocna", "mode": "relay", "relays": [{"name": None}], "lights": [{"name": "Kinkiet"}]})
            if u.path == "/status": return self.reply({"relays": [{"ison": one["on"]}], "meters": [{"power": 12.34 if one["on"] else 0}], "lights": [{"ison": one["light"], "brightness": one["bri"], "mode": "white"}], "ext_temperature": {"0": {"tC": -3.25}}})
            note("shelly1", self.path)
            if u.path == "/relay/0": one["on"] = q["turn"] == "on"; return self.reply({"ison": one["on"]})
            if u.path == "/light/0": one["light"] = q["turn"] == "on"; one["bri"] = int(q.get("brightness", one["bri"])); return self.reply({"ison": one["light"]})
            self.reply({}, 404)

    class Two(Web):
        def do_GET(self):
            u = urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
            if u.path == "/shelly": return self.reply({"name": "Salon", "id": "shellyplus-1", "mac": "AABBCC000002", "gen": 2, "auth_en": True})
            nonce = "5f3a"
            h = lambda s: hashlib.sha256(s.encode()).hexdigest()
            a = dict(re.findall(r'(\w+)="?([^",]+)"?', self.headers.get("Authorization", "")))
            want = h(":".join([h(f"admin:shellyplus-1:{PASS}"), nonce, a.get("nc", ""), a.get("cnonce", ""), "auth", h("GET:" + self.path)]))
            if a.get("response") != want or a.get("uri") != self.path or a.get("username") != "admin":
                self.send_response(401); self.send_header("WWW-Authenticate", f'Digest qop="auth", realm="shellyplus-1", nonce="{nonce}", algorithm=SHA-256'); self.send_header("Content-Length", "0"); self.end_headers(); return
            m = u.path.removeprefix("/rpc/")
            if m == "Shelly.GetConfig": return self.reply({"sys": {"device": {"name": "Salon"}}, "switch:0": {"id": 0, "name": "Gniazdko"}, "cover:0": {"id": 0, "name": "Roleta"}, "light:0": {"id": 0, "name": None}})
            if m == "Shelly.GetStatus": return self.reply({"sys": {}, "wifi": {}, "switch:0": {"id": 0, "output": two["on"], "apower": 101.6}, "cover:0": {"id": 0, "state": two["state"], "current_pos": two["pos"] if two["cal"] else None, "pos_control": two["cal"]}, "light:0": {"id": 0, "output": two["light"], "brightness": two["bri"]}, "temperature:100": {"id": 100, "tC": 21.37}, "humidity:100": {"id": 100, "rh": 45.4}})
            note("shelly2", m, json.dumps(q)); assert q["id"] == "0"
            if m == "Switch.Set": two["on"] = q["on"] == "true"
            elif m == "Light.Set": two["light"] = q["on"] == "true"; two["bri"] = int(q.get("brightness", two["bri"]))
            elif m == "Cover.GoToPosition": two["pos"] = int(q["pos"])
            elif m == "Cover.Open": two["pos"] = 100
            elif m == "Cover.Close": two["pos"] = 0
            elif m == "Cover.Stop": two["state"] = "stopped"
            else: return self.reply({"code": 404}, 404)
            self.reply({"was_on": False})

    class Tas(Web):
        def do_GET(self):
            u = urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
            if u.path != "/cm": return self.reply("<html>Not Found</html>", 404, "text/html")
            if (q.get("user"), q.get("password")) != ("admin", PASS): return self.reply({"WARNING": "Need user=<username>&password=<password>"})
            c = q["cmnd"]
            st = {"DeviceName": "Tasmota kuchnia", "FriendlyName": ["Czajnik", "Blat"], "Power": 1}
            sts = {"POWER1": "ON" if tas["on"] else "OFF", "POWER2": "ON", "Dimmer": tas["dim"]}
            sns = {"Time": "x", "SI7021": {"Temperature": 23.45, "Humidity": 51.0}, "TempUnit": "C"}
            if c == "Status": return self.reply({"Status": st})
            if c == "Status 0": return self.reply({"Status": st, "StatusNET": {"Mac": "AA:BB:CC:00:00:03"}, "StatusSTS": sts, "StatusSNS": sns})
            if c == "Status 11": return self.reply({"StatusSTS": sts})
            if c == "Status 10": return self.reply({"StatusSNS": sns})
            note("tasmota", c); n, v = c.split(" ")
            if n == "POWER1": tas["on"] = v == "ON"
            elif n == "Dimmer": tas["dim"] = int(v)
            self.reply({n: v})

    fakes.serve("127.0.0.61", 80, One); fakes.serve("127.0.0.62", 80, Two); fakes.serve("127.0.0.63", 80, Tas)
    service(zc, "_http._tcp", "shelly1pm-AABBCC000001", "127.0.0.61", 80); service(zc, "_shelly._tcp", "shellyplus-1", "127.0.0.62", 80, {"gen": "2"})


# ---- WLED ----
def wled(zc):
    s = STATE["wled"] = {"on": True, "bri": 128, "ps": -1}
    class H(Web):
        def do_GET(self):
            if self.path == "/json/si": return self.reply({"state": s, "info": {"name": "Półka", "mac": "aabbcc000004", "fs": {"pmt": 1700000000}, "ver": "0.15.0"}})
            if self.path == "/presets.json": return self.reply({"0": {}, "1": {"n": "Zachód", "on": True}, "2": {"n": "Kino"}, "7": {"n": "Impreza"}})
            self.reply("", 404)
        def do_POST(self):
            j = json.loads(self.body()); note("wled", json.dumps(j)); assert self.path == "/json/state"
            s.update({k: v for k, v in j.items() if k in s}); self.reply(dict(s) if j.get("v") else {"success": True})
    fakes.serve("127.0.0.64", 80, H); service(zc, "_wled._tcp", "wled-polka", "127.0.0.64", 80, {"mac": "aabbcc000004"})


# ---- Philips Hue ----
def hue(tls):
    s = STATE["hue"] = {"button": False, "key": "klucz-hue-1", "on": True, "bri": 127, "ct": 300, "scene": ""}
    err = lambda t, d: [{"error": {"type": t, "address": "/", "description": d}}]
    class H(Web):
        def do_GET(self):
            p = self.path.split("/")[2:]
            if p[0] != s["key"]: return self.reply(err(1, "unauthorized user"))
            light = {"on": s["on"], "bri": s["bri"], "ct": s["ct"], "reachable": True}
            self.reply({"lights": {"1": {"name": "Sufit", "state": light}, "2": {"name": "Garaż", "state": {"on": False, "reachable": False}}},
                "groups": {"5": {"name": "Salon", "type": "Room", "lights": ["1"], "state": {"any_on": s["on"], "all_on": s["on"]}, "action": light}, "6": {"name": "Rozrywka", "type": "Entertainment", "lights": ["1"], "state": {"any_on": True}, "action": {}}},
                "scenes": {"abc": {"name": "Relaks", "type": "GroupScene", "group": "5"}, "def": {"name": "Stara", "type": "LightScene"}},
                "sensors": {"9": {"name": "Czujnik w holu", "type": "ZLLTemperature", "state": {"temperature": 2145}, "config": {"reachable": True}}, "1": {"type": "Daylight", "name": "D", "state": {}, "config": {}}}}[p[1]])
        def do_POST(self):
            j = json.loads(self.body()); p = self.path.split("/")[2:]
            if self.command == "POST":
                assert re.fullmatch(r".{1,20}#.{1,19}", j["devicetype"])
                return self.reply([{"success": {"username": s["key"]}}] if s["button"] else err(101, "link button not pressed"))
            if p[0] != s["key"]: return self.reply(err(1, "unauthorized user"))
            note("hue", "/".join(p[1:]), json.dumps(j)); assert not ("on" in j and j["on"] is False and len(j) > 1)
            s.update({k: v for k, v in j.items() if k in s}); self.reply([{"success": {}}])
    fakes.serve("127.0.0.65", 443, H, tls)


# ---- Pi-hole i AdGuard Home ----
def adblock():
    p6 = STATE["pihole"] = {"on": True, "until": 0, "logins": 0}; ag = STATE["adguard"] = {"on": True, "until": 0}
    def tick(d):
        if d["until"] and time.time() > d["until"]: d.update(on=True, until=0)
        return max(0, d["until"] - time.time()) if d["until"] else None
    class P(Web):
        def do_GET(self):
            u = urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query, keep_blank_values=True)); left = tick(p6)
            if u.path == "/admin/api.php":
                if q.get("auth") != "token5": return self.reply([])
                if "disable" in q: p6.update(on=False, until=time.time() + int(q["disable"]) if q["disable"] else 0); note("pihole5 disable", q["disable"]); return self.reply({"status": "disabled"})
                if "enable" in q: p6.update(on=True, until=0); return self.reply({"status": "enabled"})
                return self.reply({"status": "enabled" if p6["on"] else "disabled", "ads_blocked_today": 1234, "ads_percentage_today": 17.6})
            if self.headers.get("X-FTL-SID") != "sid=/+1": return self.reply({"error": {"key": "unauthorized"}}, 401)
            if u.path == "/api/dns/blocking": return self.reply({"blocking": "enabled" if p6["on"] else "disabled", "timer": left})
            if u.path == "/api/stats/summary": return self.reply({"queries": {"total": 1000, "blocked": 236, "percent_blocked": 23.6}})
            self.reply({}, 404)
        def do_POST(self):
            j = json.loads(self.body())
            if self.path == "/api/auth":
                p6["logins"] += 1; ok = j["password"] == "haslo6"
                return self.reply({"session": {"valid": ok, "sid": "sid=/+1" if ok else None, "csrf": "c", "validity": 300}}, 200 if ok else 401)
            if self.headers.get("X-FTL-SID") != "sid=/+1": return self.reply({}, 401)
            note("pihole6", json.dumps(j)); p6.update(on=j["blocking"], until=time.time() + j["timer"] if j["timer"] else 0); self.reply({"blocking": "enabled" if p6["on"] else "disabled", "timer": j["timer"]})
    class A(Web):
        def ok(self): return self.headers.get("Authorization") == "Basic " + base64.b64encode("admin:żółć".encode()).decode()
        def do_GET(self):
            if not self.ok(): return self.reply("Forbidden", 401, "text/plain")
            left = tick(ag)
            if self.path == "/control/status": return self.reply({"protection_enabled": ag["on"], "protection_disabled_duration": int((left or 0) * 1000), "running": True})
            self.reply({"num_dns_queries": 200, "num_blocked_filtering": 50})
        def do_POST(self):
            j = json.loads(self.body()); assert self.path == "/control/protection" and self.ok()
            note("adguard", json.dumps(j)); ag.update(on=j["enabled"], until=time.time() + j["duration"] / 1000 if j.get("duration") else 0); self.reply("OK\n", 200, "text/plain")
    fakes.serve("127.0.0.66", 80, P); fakes.serve("127.0.0.67", 80, A)


# ---- internet: radio, GIOŚ, odjazdy ----
def internet():
    air = STATE["air"] = {"index": "Zły"}; dep = STATE["departures"] = {"v6": False, "status": 200}
    class Stream(Web):
        def do_GET(self): self.reply(b"ID3muzyka", ctype="audio/mpeg")
    fakes.serve("127.0.0.68", 80, Stream)
    def radio(h, u, q):
        if h.headers["Host"].startswith("all."): return h.reply("", 503)
        note("radio", u.path, q.get("countrycode", ""))
        if u.path.startswith("/json/url/"): return h.reply({"ok": True})
        st = lambda name, codec, url, **k: {"name": name, "codec": codec, "url": "http://x/" + url, "url_resolved": "http://127.0.0.68/" + url, "bitrate": 128, "hls": 0, "stationuuid": "uuid-" + url, **k}
        if q["name"].lower() == "trójka" and q.get("countrycode") == "PL": return h.reply([st("Trójka HLS", "AAC", "t.m3u8", hls=1), st("Trójka Extra", "MP3", "te"), st(" Trójka ", "AAC+", "t")])
        if q["name"] == "zet": return h.reply([st("Radio  ZET", "MP3", "z", countrycode="PL"), st("radio zet", "AAC", "z2", countrycode="PL")] if "countrycode" in q else [st("Zeta", "MP3", "ze", countrycode="IT")])
        if q["name"] == "Zeta" and "countrycode" not in q: return h.reply([st("Zeta Rock", "MP3", "zr"), st("Zeta", "MP3", "ze", countrycode="IT")])
        if q["name"] == "FIP" and "countrycode" not in q: return h.reply([st("FIP", "MP3", "fip")])
        h.reply([])
    fakes.HOSTS["radio"] = radio
    def gios(h, u, q):
        p = u.path.removeprefix("/pjp-api/v1/rest")
        stn = lambda i, n, la, lo: {"Identyfikator stacji": i, "Kod stacji": "x", "Nazwa stacji": n, "WGS84 φ N": str(la), "WGS84 λ E": str(lo)}
        if p == "/station/findAll":
            assert q["size"] == "500"
            return h.reply({"Lista stacji pomiarowych": [[stn(1, "Gdańsk, ul. Leczkowa", 54.38, 18.62), stn(2, "Kraków, ul. Awaria", 50.061, 19.941)], [stn(3, "Kraków, Aleja Krasińskiego", 50.057, 19.926)]][int(q["page"])], "totalPages": 2})
        if p == "/aqindex/getIndex/2": return h.reply({"AqIndex": {"Identyfikator stacji pomiarowej": 2, "Status indeksu ogólnego dla stacji pomiarowej": False, "Nazwa kategorii indeksu": None}})
        if p == "/station/sensors/2": return h.reply({"Lista stanowisk pomiarowych dla podanej stacji": []})
        if p in ("/aqindex/getIndex/3", "/aqindex/getIndex/1"): return h.reply({"AqIndex": {"Status indeksu ogólnego dla stacji pomiarowej": True, "Nazwa kategorii indeksu": air["index"], "Nazwa kategorii indeksu dla wskażnika PM10": "Umiarkowany"}})
        if p.startswith("/station/sensors/"): return h.reply({"Lista stanowisk pomiarowych dla podanej stacji": [{"Identyfikator stanowiska": 30, "Wskaźnik": "pył zawieszony PM10", "Wskaźnik - wzór": "PM10"}, {"Identyfikator stanowiska": 31, "Wskaźnik": "pył zawieszony PM10", "Wskaźnik - wzór": "PM10"}, {"Identyfikator stanowiska": 32, "Wskaźnik": "pył zawieszony PM2.5", "Wskaźnik - wzór": "PM2.5"}]})
        if p == "/data/getData/30": return h.reply({"error_code": "API-ERR-100003"}, 400)
        if p == "/data/getData/31": return h.reply({"Lista danych pomiarowych": [{"Wartość": None}, {"Wartość": 61.6}]})
        if p == "/data/getData/32": return h.reply({"Lista danych pomiarowych": [{"Wartość": 0}]})
        h.reply({}, 404)
    fakes.HOSTS["api.gios.gov.pl"] = gios
    def transitous(h, u, q):
        note("transitous", u.path, h.headers.get("User-Agent"))
        if dep["status"] != 200: return h.reply({}, dep["status"])
        if u.path == "/api/v1/geocode":
            assert q["type"] == "STOP"
            return h.reply([] if q["text"] == "Nigdzie" else [{"type": "STOP", "id": "de_1", "name": "Rondo", "country": "DE", "areas": []}, {"type": "STOP", "id": "pl_kr:7", "name": "Rondo Matecznego", "country": "PL", "areas": [{"name": "Kraków", "default": True}]}])
        if u.path == "/api/v6/stoptimes" and not dep["v6"]: return h.reply({}, 404)
        assert q["stopId"] == "pl_kr:7"
        iso = lambda s: time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + s))
        t = lambda line, to, s, late=0, **k: {"place": {"name": "x", "departure": iso(s + late), "scheduledDeparture": iso(s)}, "routeShortName": line, "headsign": to, "realTime": late > 0, "cancelled": False, "tripCancelled": False, "mode": "TRAM", **k}
        h.reply({"stopTimes": [t("8", "Borek Fałęcki", 60), t("10", "Łagiewniki", 200), t("8", "Borek Fałęcki", 300, cancelled=True), t("8", "Borek Fałęcki", 480, 120), t("18", "Borek Fałęcki", 500), t("8", "Borek Fałęcki", 7200)], "place": {}})
    fakes.HOSTS["api.transitous.org"] = transitous


# ---- Tuya: konto przez kod QR ----
def tuya_qr():
    """Szyfry i podpisy liczy oficjalna biblioteka tuya-device-sharing-sdk."""
    from tuya_sharing import customerapi as C
    q = STATE["tuyaqr"] = {"scanned": False, "expired": False}
    def login(h, u, p):
        assert p["clientid"].startswith("HA_"); note("tuya qr", h.command)
        if p["usercode"] != "KOD123": return h.reply({"success": False, "code": "E0020007", "msg": "user code error"})
        if h.command == "POST": assert p["schema"] == "haauthorize"; return h.reply({"success": True, "result": {"qrcode": "tok-1"}})
        assert u.path.endswith("/tokens/tok-1")
        if not q["scanned"]: return h.reply({"success": False, "code": "E0020003", "msg": "token not scanned"})
        h.reply({"success": True, "t": int(time.time() * 1000), "result": {"access_token": "AT", "refresh_token": "RT", "uid": "u", "expire_time": q["life"], "terminal_id": "term", "endpoint": "https://apigw.tuyaeu.com", "username": "x"}})
    far = STATE["tuyafar"] = {"bfchmura66ffffff": {"switch_1": False, "cur_power": 123, "countdown_1": 0}, "bfzarowkaggggggg": {"switch_led": True, "work_mode": "white", "bright_value": 140}, "sub2": {"switch_1": True}, "sub1": {"doorcontact_state": True, "battery_percentage": 80, "temper_alarm": False, "presence_state": "peaceful"},
           "sub3": {"va_temperature": 215, "va_humidity": 48, "battery_state": "low"}, "bfroletahhhhhhhh": {"control": "stop", "percent_control": 30, "percent_state": 30, "control_back_mode": "forward"},
           "bftermostatiiiii": {"switch": True, "temp_set": 210, "temp_current": 195, "mode": "auto", "child_lock": False, "fault": 2, "window_check": True},
           "bflicznikjjjjjjj": {"switch": True, "phase_a": "CSkAAfQAAHM=", "forward_energy_total": 123456, "leakage_current": 3, "alarm_set_1": "AAA=", "cycle_length": 7, "add_ele": 5}}
    I = lambda u, lo, hi, s=0, d=1: ("Integer", json.dumps({"unit": u, "min": lo, "max": hi, "scale": s, "step": d})); E = lambda *r: ("Enum", json.dumps({"range": r})); B = ("Boolean", "{}")
    spec = { # kod: (typ, zakres, numer punktu danych, czy da się zmieniać)
        "bfgniazdko33aaaa": {"switch_1": (B, 1, 1), "countdown_1": (I("s", 0, 86400), 9, 1), "add_ele": (I("kW·h", 0, 50000, 3, 100), 17, 0), "cur_current": (I("mA", 0, 30000), 18, 0), "cur_power": (I("W", 0, 50000, 1), 19, 0), "cur_voltage": (I("V", 0, 5000, 1), 20, 0),
                             "relay_status": (E("power_off", "power_on", "last"), 38, 1), "child_lock": (B, 41, 1), "light_mode": (E("relay", "pos", "none"), 0, 1), "fault": (("Bitmap", json.dumps({"label": ["ov_cr", "ov_vol"]})), 26, 0), "cycle_time": (("String", "{}"), 42, 1)},
        "sub1": {"doorcontact_state": (B, 1, 0), "battery_percentage": (I("%", 0, 100), 2, 0), "temper_alarm": (B, 4, 0), "presence_state": (E("none", "presence", "peaceful", "small_move"), 5, 0)}, "sub3": {"va_temperature": (I("℃", -200, 600, 1), 1, 0), "va_humidity": (I("%", 0, 100), 2, 0), "battery_state": (E("low", "middle", "high"), 3, 0)},
        "bfroletahhhhhhhh": {"control": (E("open", "stop", "close", "continue"), 1, 1), "percent_control": (I("%", 0, 100), 2, 1), "percent_state": (I("%", 0, 100), 3, 0), "control_back_mode": (E("forward", "back"), 5, 1)},
        "bftermostatiiiii": {"switch": (B, 1, 1), "temp_set": (I("℃", 50, 350, 1, 5), 16, 1), "temp_current": (I("℃", 0, 500, 1), 24, 0), "mode": (E("auto", "manual", "eco"), 2, 1), "child_lock": (B, 40, 1), "fault": (("Bitmap", json.dumps({"label": ["E1", "E2"]})), 45, 0), "window_check": (B, 8, 1)},
        "bflicznikjjjjjjj": {"switch": (B, 16, 1), "phase_a": (("Raw", "{}"), 6, 0), "forward_energy_total": (I("kW·h", 0, 99999999, 2), 1, 0), "leakage_current": (I("mA", 0, 1000), 15, 0), "alarm_set_1": (("Raw", "{}"), 17, 1), "cycle_length": (I("", 0, 50), 101, 1), "add_ele": (I("kW·h", 0, 50000, 3, 100), 0, 0)},
        "bflampa34bbbbbbb": {"switch_led": (B, 20, 1), "work_mode": (E("white", "colour"), 21, 1), "bright_value_v2": (I("", 10, 1000), 22, 1), "temp_value_v2": (I("", 0, 1000), 23, 1), "colour_data_v2": (("Json", "{}"), 24, 1)}}
    far["bfgniazdko33aaaa"] = {"light_mode": "relay", "switch_1": False}
    names = {"bfgniazdko33aaaa": ("Lampka biurko", "cz"), "bflampa34bbbbbbb": ("Lampa salon", "dj"), "bflistwa35cccccc": ("Listwa TV", "pc"), "20031eccccdddddd": ("Stare gniazdko", "cz"), "bfsciemniaczeeee": ("Ściemniacz", "tgq"),
             "bfchmura66ffffff": ("Choinka", "cz"), "bfzarowkaggggggg": ("Stara żarówka", "dj"), "sub1": ("Czujnik", "mcs"), "sub2": ("Gniazdko Zigbee", "cz"), "sub3": ("Termometr", "wsdcg"), "bfroletahhhhhhhh": ("Roleta", "cl"), "bftermostatiiiii": ("Termostat", "wk"), "bflicznikjjjjjjj": ("Licznik", "dlq")}
    def item(i):
        d = {"id": i, "name": names[i][0], "category": names[i][1], "local_key": fakes.TUYA[i].key.decode() if i in fakes.TUYA else "y" * 16, "sub": i.startswith("sub"), "online": i not in q.get("off", []), "status": [{"code": k, "value": v} for k, v in far.get(i, {}).items()]}
        return d
    q["rt"], q["at"], q["life"] = "RT", "AT", 7200
    def apigw(h, u, p):
        H = h.headers; rid = H["X-requestId"]; hk = hashlib.md5((rid + q["rt"]).encode()).hexdigest(); sec = C._secret_generating(rid, "", hk)
        body = json.loads(h.sent)["encdata"] if h.command == "POST" else ""; enc = p.get("encdata", "")
        if q.get("gone") or H["X-sign"] != C._restful_sign(hk, enc, body, {k: H.get(k, "") for k in ("X-appKey", "X-requestId", "X-sid", "X-time", "X-token")}): return h.reply({"success": False, "code": "1004", "msg": "sign invalid"})
        arg = json.loads(C._aex_gcm_decrypt(enc or body, sec)) if enc or body else {}; note("tuya konto", h.command, u.path, json.dumps(arg))
        out = lambda o: h.reply({"success": True, "t": 1, "result": str(C._aes_gcm_encrypt(json.dumps(o), sec), "utf8")})
        if u.path == "/v1.0/m/life/users/homes": return out([{"ownerId": 11, "name": "Dom"}, {"ownerId": 12, "name": "Działka"}])
        if u.path == "/v1.0/m/token/terminal/expire": q["expired"] = arg == {"accessToken": q["at"], "terminalId": "term"}; return out(True)
        if u.path == "/v1.0/m/token/" + q["rt"]:
            res = {"expireTime": 7200, "uid": "u", "accessToken": "AT2", "refreshToken": "RT2"}; out(res); q["rt"], q["at"] = "RT2", "AT2"; return
        if u.path == "/v1.0/m/life/ha/devices/detail" and not set(arg["devIds"].split(",")) <= set(names) - {q.get("deny")}: return h.reply({"success": False, "code": "1106", "msg": "permission deny"})
        if u.path == "/v1.0/m/life/ha/devices/detail": return out([item(i) for i in arg["devIds"].split(",")])
        if "specifications" in u.path or u.path.endswith(("/status", "/dp-report-types")):
            i = u.path.split("/")[-2]; s = spec.get(i, {})
            if i == "sub2": return h.reply({"success": False, "code": "1106", "msg": "permission deny"})
            if u.path == f"/v1.1/m/life/{i}/specifications":
                f = lambda w: [{"code": k, "name": k, "desc": "", "type": x[0][0], "values": x[0][1]} for k, x in s.items() if x[2] or not w]
                return out({"category": names[i][1], "functions": f(1), "status": f(0)})
            if u.path == f"/v1.0/m/life/ha/{i}/dp-report-types": return out([{"dp_code": "add_ele", "report_type": "sum"}] if "add_ele" in s else [])
            assert u.path == f"/v1.0/m/life/devices/{i}/status"
            m = {"off": "power_off", "on": "power_on", "memory": "last"}
            return out({"productKey": "p", "dpStatusRelationDTOS": [{"dpId": x[1], "statusCode": k, "supportLocal": True, "statusFormat": json.dumps({k: "$"}), "valueType": x[0][0], "valueDesc": x[0][1],
                "valueConvert": "enum" if k == "relay_status" else "default", "enumMappingMap": {a: {"code": k, "value": b} for a, b in m.items()} if k == "relay_status" else {}} for k, x in s.items() if x[1]]})
        if u.path.startswith("/v1.1/m/thing/"):
            i = u.path.split("/")[4]
            for c in arg["commands"]: assert c["code"] in far[i] and spec.get(i, {c["code"]: (0, 0, 1)})[c["code"]][2], c; far[i][c["code"]] = c["value"]
            if arg["commands"][0]["code"] == "percent_control": far[i]["percent_state"] = far[i]["percent_control"]
            return out(True)
        assert u.path == "/v1.0/m/life/ha/home/devices"
        out([] if arg["homeId"] == "12" else [item(i) for i in names])
    fakes.HOSTS["apigw.iotbing.com"] = login; fakes.HOSTS["apigw.tuyaeu.com"] = apigw


# ---- Sonoff: konto eWeLink (OAuth według ewelink-api-next) ----
def ewelink():
    sig = lambda b: "Sign " + base64.b64encode(hmac.new(b"SEKRET", b, hashlib.sha256).digest()).decode()
    def api(h, u, p):
        H = h.headers; note("ewelink", u.path, p.get("familyid", "")); assert H["X-CK-Appid"] == "APPID"
        if u.path == "/v2/user/oauth/token":
            if H["Authorization"] != sig(h.sent if isinstance(h.sent, bytes) else h.sent.encode()): return h.reply({"error": 407, "msg": "sign error", "data": {}})
            j = json.loads(h.sent); assert j == {"redirectUrl": "http://127.0.0.1:8888/callback", "code": "KOD", "grantType": "authorization_code"}
            return h.reply({"error": 0, "msg": "", "data": {"accessToken": "EAT", "refreshToken": "ERT"}})
        if H["Authorization"] != "Bearer EAT": return h.reply({"error": 401, "msg": "token", "data": {}})
        if u.path == "/v2/family": return h.reply({"error": 0, "msg": "", "data": {"familyList": [{"id": "f1", "name": "Dom"}, {"id": "f2", "name": "Garaż"}]}})
        assert u.path == "/v2/device/thing" and p["num"] == "0"
        things = [{"itemType": 1, "itemData": {"deviceid": "1000aaaa01", "name": "Ekspres", "devicekey": fakes.SONOFF_KEY, "online": True, "params": {}}}, {"itemType": 3, "itemData": {"id": "g", "name": "Grupa"}}] if p["familyid"] == "f1" else [{"itemType": 1, "itemData": {"deviceid": "1000cccc03", "name": "Brama", "devicekey": "x"}}]
        h.reply({"error": 0, "msg": "", "data": {"thingList": things, "total": 2}})
    fakes.HOSTS["eu-apia.coolkit.cc"] = api


# ---- Klimatyzatory Midea (NetHome Plus) ----
def midea():
    """Szyfry, podpisy i odczyt stanu pochodzą z biblioteki msmart-ng, a przekazywanie poleceń przez chmurę z midea-beautiful-air."""
    from midea_beautiful.cloud import _decode_from_csv, _encode_as_csv
    from midea_beautiful.crypto import Security as Relay
    from msmart.lan import Security, _Packet
    from msmart.cloud import NetHomePlusCloud, SmartHomeCloud
    from msmart.device.AC.command import Response, crc8
    from msmart.frame import Frame
    from Crypto.Util.strxor import strxor
    sha = lambda b: hashlib.sha256(b).digest(); sec = NetHomePlusCloud._Security()
    KEYS = {}  # udpid → (token, klucz)
    ctl = STATE["mideacloud"] = {"nethome": True, "owner": True, "pass": "Haslo&1=", "n": 0, "session": "", "silent": 0, "acs": True}; ACS = {}; relay = Relay(NetHomePlusCloud.APP_KEY if hasattr(NetHomePlusCloud, "APP_KEY") else "3742e9e5842d4ad59c2db887e12449f9")

    class AC:
        def __init__(self, name, ip, ident, v, endian="little"):
            self.name, self.ip, self.id, self.v = name, ip, ident, v
            self.s = STATE[name] = {"on": False, "set": 24.0, "mode": 2, "fan": 102, "swing": 0, "turbo": False, "eco": True, "sleep": False, "display": True, "hum": 55, "up": True, "drop": 0, "logins": 0, "filter": False, "error": 0, "clean": False, "frost": False, "aux": False, "old": v == 2, "room": 47, "kwh": 1234.56, "watts": 812.5, "defrost": False,
                "props": {"9": [0], "10": [50], "67": [1], "227": [1, 0], "72": [100], "205": [0], "57": [0], "75": [0, 0, 24]}}
            self.token, self.key = sha(name.encode()) * 2, sha(b"k" + name.encode())
            KEYS[Security.udpid(ident.to_bytes(6, endian)).hex()] = (self.token.hex(), self.key.hex())
            KEYS[Security.udpid(ident.to_bytes(6, "big" if endian == "little" else "little")).hex()] = (("00" * 64), "11" * 32)
            ACS[str(ident)] = self
            if not ip: return  # w innej sieci, widać go tylko w chmurze
            u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); u.bind((ip, 6445)); threading.Thread(target=self.hello, args=(u,), daemon=True).start()
            t = socket.create_server((ip, 6444)); threading.Thread(target=self.accept, args=(t,), daemon=True).start()
        def hello(self, u):
            from msmart.const import DISCOVERY_MSG
            while True:
                b, to = u.recvfrom(1024)
                if not self.s["up"]: continue
                assert b == DISCOVERY_MSG
                ssid = b"net_ac_%04X" % (self.id & 0xFFFF)
                p = _Packet.encode(self.id, socket.inet_aton(self.ip)[::-1] + (6444).to_bytes(2, "little") + bytes(2) + b"0" * 32 + bytes([len(ssid)]) + ssid + bytes(40))
                u.sendto(b"\x83\x70\x00\x00\x20\x00\x00\x00" + p + bytes(16) if self.v == 3 else p, to)
        def accept(self, t):
            while True: c, _ = t.accept(); threading.Thread(target=self.client, args=(c,), daemon=True).start()
        def state(self, kind):
            s = self.s; w = int(s["set"]); near = 17 <= w <= 30
            b = bytes([0xC0, s["on"], (w - 16 if near else 0) | (0x10 if s["set"] % 1 else 0) | s["mode"] << 5, s["fan"], 0x7F, 0x7F, 0, 0x30 | s["swing"], 0x20 * s["turbo"], 0x10 * s["eco"] | 0x20 * s["clean"] | 8 * s["aux"], s["sleep"] | 2 * s["turbo"], 50 + 43, 50 - 7, (0 if near else w - 12) | 32 * s["filter"], 0 if s["display"] else 0x70, 0x53, s["error"], 0, 0, s["hum"], 0, 128 * s["frost"], 7])
            f = self.wrap(kind, b); r = Response.construct(bytes(f)); assert (r.power_on, r.target_temperature, r.operational_mode, r.swing_mode) == (s["on"], s["set"], s["mode"], s["swing"]), vars(r)
            return bytes(f)
        def wrap(self, kind, b): f = bytearray([0xAA, len(b) + 11, 0xAC, 0, 0, 0, 0, 0, 0, kind]) + b + bytes([crc8.calculate(b)]); f.append(Frame.checksum(f[1:])); return f
        def more(self, kind, b):
            """Zdolności modelu, ustawienia dodatkowe i dane zbiorcze; każdą odpowiedź sprawdza czytnik z msmart."""
            s = self.s; le = lambda n, k=2: n.to_bytes(k, "little"); seq = bytes([b[-3]])
            if b[0] == 0xB5:
                page = [{9: [1], 10: [1], 0x43: [1], 0x48: [2], 0x216: [2], 0x215: [1], 0x21F: [3], 0x225: [34, 60, 34, 60, 32, 60, 1]}, {0xE3: [1, 1], 0xCD: [1], 0x39: [1], 0x4B: [1], 0x217: [1], 0x21E: [1], 0x213: [1], 0x219: [1], 0x42: [0]}]
                x = page[1 if b[2] else 0]; r = bytes([0xB5, len(x)]) + b"".join(le(k) + bytes([len(v)]) + bytes(v) for k, v in x.items()) + bytes([0 if b[2] else 1]) + seq
            elif b[0] in (0xB1, 0xB0):
                n, i, out = b[1], 2, b""
                for _ in range(n):
                    k = str(b[i] | b[i + 1] << 8); i += 2
                    if b[0] == 0xB0:
                        v = list(b[i + 1:i + 1 + b[i]]); i += 1 + b[i]; note("midea ustawienie", self.id, k, v)
                        s["props"][k] = v[1:3] if k == "227" else v
                    v = s["props"][k]; out += le(int(k)) + bytes([0, len(v)]) + bytes(v)
                r = bytes([b[0], n]) + out + seq
            else:
                assert b[1:3] == b"\x21\x01"; g = b[3] & 15; d = bytearray(21); d[:4] = bytes([0xC1, 0x21, 1, 0x40 | g]); dec = lambda v, n: bytes.fromhex(f"{round(v):0{2 * n}d}")
                if g == 4: d[4:8] = dec(s["kwh"] * 100, 4); d[12:16] = dec(312, 4); d[16:19] = dec(s["watts"] * 10, 3)
                elif g == 5: d[4] = s["room"]; d[10] = s["defrost"]
                elif g == 1: d[4] = 45 if s["on"] else 0
                else: return None
                r = bytes(d)
            f = self.wrap(kind, r); x = Response.construct(bytes(f))
            if b[0] == 0xC1 and g == 4: assert (x.total_energy, x.real_time_power) == (s["kwh"], s["watts"])
            return bytes(f)
        def command(self, f):
            s = self.s; assert f[0] == 0xAA and f[1] == len(f) - 1 and f[2] == 0xAC and Frame.checksum(f[1:-1]) == f[-1] and crc8.calculate(f[10:-2]) == f[-2]; b = f[10:]
            if b[0] == 0x40:
                assert f[9] == 2 and len(b) == 27
                s.update(on=bool(b[1] & 1), set=((b[2] & 15) + 16 if not b[18] else b[18] + 12) + (.5 if b[2] & 16 else 0), mode=b[2] >> 5, fan=b[3], swing=b[7] & 15, turbo=bool(b[8] & 32), eco=bool(b[9] & 128), sleep=bool(b[10] & 1), hum=b[19], clean=bool(b[9] & 32), aux=bool(b[9] & 8), frost=bool(b[21] & 128))
                note("midea", self.id, json.dumps({k: s[k] for k in ("on", "set", "mode", "fan", "swing", "turbo", "eco", "sleep", "hum")}))
            elif b[0] != 0x41 or b[1] == 0x21:
                if s["old"] or len(b) < 6: return None
                return self.more(f[9], b)
            else:
                assert f[9] == 3
                if b[4] == 2: s["display"] = not s["display"]; note("midea wyświetlacz", self.id)
            return self.state(f[9])
        def client(self, c):
            rd = c.makefile("rb"); local = None; n = 0
            def tx(kind, d):
                nonlocal n; pad = -(len(d) + 2) % 16 if kind == 3 else 0; h = b"\x83\x70" + (len(d) + pad + (32 if kind == 3 else 0)).to_bytes(2, "big") + bytes([0x20, pad << 4 | kind]); b = n.to_bytes(2, "big") + d + bytes(pad); n += 1
                x = h + (Security.encrypt_aes_cbc(local, b) + sha(h + b) if kind == 3 else b); c.sendall(x[:9]); time.sleep(0.02); c.sendall(x[9:])  # w dwóch kawałkach
            try:
                while True:
                    h = rd.read(6)
                    if len(h) < 6 or not self.s["up"]: return
                    if h[:2] == b"\x5a\x5a": p = h + rd.read(int.from_bytes(h[4:6], "little") - 6); assert self.v == 2
                    else:
                        assert h[:2] == b"\x83\x70" and h[4] == 0x20 and self.v == 3; b = rd.read(int.from_bytes(h[2:4], "big") + 2); kind = h[5] & 15
                        if kind == 0:
                            if b[2:] != self.token: note("midea zły token", self.id); tx(15, b"ERROR"); continue
                            r = os.urandom(32); self.s["logins"] += 1; tx(1, Security.encrypt_aes_cbc(self.key, r) + sha(r)); local = strxor(r, self.key); continue
                        assert kind == 6 and local; d = Security.decrypt_aes_cbc(local, b[:-32]); assert sha(h + d) == b[-32:]; p = d[2:len(d) - (h[5] >> 4)]
                    assert int.from_bytes(p[20:28], "little") == self.id
                    if self.s["drop"]: self.s["drop"] -= 1; continue
                    x = self.command(_Packet.decode(p))
                    if x is None: continue
                    a = _Packet.encode(self.id, x); tx(3, a) if self.v == 3 else c.sendall(a)
            except Exception as e: note("midea błąd", repr(e))
            finally: c.close()
    IDS = {str(0x9A3F2A11C0B7)}
    AC("midea3", "127.0.0.53", 0x9A3F2A11C0B7, 3, "big"); AC("midea2", "127.0.0.54", 0x1122334455, 2); AC("midea4", "", 153931628735223, 3)

    def cloud(h, u, q):
        o = dict(urllib.parse.parse_qsl(h.sent, strict_parsing=True, keep_blank_values=True)); sign = o.pop("sign"); note("nethome", u.path)
        bad = lambda c, m: h.reply({"errorCode": str(c), "msg": m})
        if sec.sign(u.path, o) != sign: return bad(3000, "sign illegal")
        if o["appId"] != "1017" or len(o["stamp"]) != 14: return bad(3001, "param")
        if u.path == "/v1/user/login/id/get": return h.reply({"errorCode": "0", "result": {"loginId": "log-1"}}) if o["loginAccount"] == "jan+dom@example.com" else bad(3102, "account does not exist")
        if u.path == "/v1/user/login":
            if o["password"] != sec.encrypt_password("log-1", ctl["pass"]): return bad(3101, "password error")
            ctl["n"] += 1; ctl["session"] = f"ses-{ctl['n']}"  # nowe logowanie unieważnia poprzednie
            relay.access_token = relay.aes_encrypt_string(f"klucz-danych-{ctl['n']:03}", relay.md5appkey)
            return h.reply({"errorCode": "0", "result": {"sessionId": ctl["session"], "accessToken": relay.access_token, "userId": "7"}})
        if o["sessionId"] != ctl["session"]: return bad(3106, "invalid session")
        if u.path == "/v1/appliance/user/list/get":
            names = {"midea3": "Salon", "midea2": "Stary", "midea4": "Korytarz"}
            return h.reply({"errorCode": "0", "result": {"list": [{"id": "77", "name": "Pralka", "type": "0xDB"}] + [{"id": i, "name": names[a.name], "type": "0xAC", "onlineStatus": "1", "sn": ""} for i, a in ACS.items() if ctl["acs"]]}})
        if u.path == "/v1/appliance/transparent/send":
            assert o["funId"] == "0000"; p = _decode_from_csv(relay.aes_decrypt_string(o["order"])); a = ACS[o["applianceId"]]; f = p[40:-16]
            assert p[:2] == b"ZZ" and p[4] == len(p) and p[-16:] == bytes(16)
            if not a.s["up"]: return bad(3176, "The asyn reply does not exist")
            x = a.command(f)
            if x is None: return bad(3176, "The asyn reply does not exist")
            if ctl["silent"]: ctl["silent"] -= 1; return bad(3176, "The asyn reply does not exist")
            return h.reply({"errorCode": "0", "result": {"reply": relay.aes_encrypt_string(_encode_as_csv(p[:40] + x + bytes(16)))}})
        if not ctl["nethome"]: return bad(9999, "system error")
        if o["udpid"] not in KEYS: return bad(3004, "value is illegal")
        h.reply({"errorCode": "0", "result": tokens(o["udpid"])})
    def tokens(u): t, k = KEYS[u]; return {"tokenlist": [{"udpId": "inny", "token": "", "key": ""}, {"udpId": u, "token": t.upper(), "key": k.upper()}]}

    smart = SmartHomeCloud._Security()
    def proxy(h, u, q):
        bad = lambda c, m: h.reply({"code": str(c), "msg": m}); path = q["alias"]; o = json.loads(h.sent); note("smarthome", path)
        if smart.sign(h.sent, h.headers["random"]) != h.headers["sign"] or h.headers["secretVersion"] != "1": return bad(3000, "sign illegal")
        if path == "/mj/user/login":
            i = o["iotData"]; assert o["data"]["platform"] == 2 and i["appId"] == "1010"
            if i["password"] != smart.encrypt_password("log-2", "Haslo&1=") or i["iampwd"] != smart.encrypt_iam_password("log-2", "Haslo&1="): return bad(3102, "wrong password")
            return h.reply({"code": 0, "data": {"mdata": {"accessToken": "acc-1"}}})
        assert o["appId"] == "1010" and len(o["stamp"]) == 14 and len(o["reqId"]) == 32
        if path == "/v1/user/login/id/get": return h.reply({"code": 0, "data": {"loginId": "log-2"}}) if o["loginAccount"] in ("jan+dom@example.com", "smart@example.com") else bad(3102, "account does not exist")
        assert path == "/v1/iot/secure/getToken"
        if h.headers["accessToken"] != "acc-1": return bad(40002, "invalid token")
        if o.get("applianceCodes") not in IDS: return bad(3004, "value is illegal")
        if not ctl["owner"]: return bad(3201, "You have no permissions.")
        h.reply({"code": 0, "data": tokens(o["udpid"])}) if o["udpid"] in KEYS else bad(3004, "value is illegal")
    fakes.HOSTS["mp-prod.appsmb.com"] = proxy
    fakes.HOSTS["mapp.appsmb.com"] = cloud


# ---- WebSocket: telewizory, MQTT ----
async def aio(tls):
    import websockets, websockets.asyncio.server as wss
    lg = STATE["lg"] = {"power": "Active", "up": True, "volume": 12, "muted": False, "app": "com.webos.app.hdmi1", "accept": True, "signed": True, "key": "klucz-lg"}
    async def lgtv(c):
        subs = {}; ok = False; info = False
        async def send(i, t, p, **k): await c.send(json.dumps({"type": t, "id": i, "payload": p, **k}))
        def state(u): return {"com.webos.service.tvpower/power/getPowerState": {"state": lg["power"], "returnValue": True}, "audio/getVolume": {"volumeStatus": {"volume": lg["volume"], "muteStatus": lg["muted"]}, "returnValue": True},
            "com.webos.applicationManager/getForegroundAppInfo": {"appId": lg["app"], "returnValue": True}, "com.webos.applicationManager/listLaunchPoints": {"launchPoints": [{"id": "netflix", "title": "Netflix"}, {"id": "com.webos.app.hdmi1", "title": "HDMI 1"}]},
            "tv/getExternalInputList": {"devices": [{"id": "HDMI_1", "label": "Konsola", "appId": "com.webos.app.hdmi1"}]}, "com.webos.media/getForegroundAppInfo": {"foregroundAppInfo": []},
            "com.webos.service.connectionmanager/getinfo": {"wifiInfo": {"macAddress": "aa:bb:cc:dd:00:01"}, "wiredInfo": {"macAddress": "n/a"}, "returnValue": True}}.get(u)
        async def push():
            for u, i in subs.items():
                if state(u): await send(i, "response", state(u))
        try:
            async for raw in c:
                m = json.loads(raw); p = m.get("payload") or {}; i = m["id"]
                if not lg["up"]: await c.close(); return
                if m["type"] == "hello": await send(i, "hello", {"deviceUUID": "lg-uuid-1", "deviceOS": "webOS"}); continue
                if m["type"] == "register":
                    man = p["manifest"]
                    if lg["signed"] is False and "signatures" in man: await send(i, "error", {}, error="403 invalid signature"); continue
                    if p.get("client-key") != lg["key"]:
                        await send(i, "response", {"pairingType": "PROMPT", "returnValue": True}); await asyncio.sleep(0.5)
                        if not lg["accept"]: await send(i, "error", {}, error="403 User rejected pairing"); continue
                    note("lg zalogowany", "signatures" in man, info); ok = True; await send(i, "registered", {"client-key": lg["key"]}); continue
                u = m["uri"].removeprefix("ssap://")
                if u == "system/getSystemInfo" and not ok: info = True; await send(i, "response", {"modelName": "OLED55C1", "returnValue": True}); continue
                if not ok: await send(i, "error", {}, error="401 insufficient permissions"); continue
                if m["type"] == "subscribe": subs[u] = i; await send(i, "response", state(u) or {"returnValue": True}); continue
                if state(u): await send(i, "response", state(u)); continue
                note("lg", u, json.dumps(p))
                if u == "audio/setVolume": lg["volume"] = p["volume"]
                elif u == "audio/setMute": lg["muted"] = p["mute"]
                elif u == "com.webos.applicationManager/launch": lg["app"] = p["id"]
                elif u == "tv/switchInput": lg["app"] = "com.webos.app.hdmi1"
                elif u == "media.controls/play": await send(i, "error", {}, error="500 Application error"); continue
                await send(i, "response", {"returnValue": True}); await push()
                if u == "system/turnOff": lg.update(power="Suspend", up=False); await c.close(); return
        except websockets.ConnectionClosed: pass

    sam = STATE["samsung"] = {"power": "on", "up": True, "token": "12345678", "volume": 21, "muted": False, "accept": True}
    async def samsung(c):
        q = dict(urllib.parse.parse_qsl(urllib.parse.urlparse(c.request.path).query)); ev = lambda e, d=None: c.send(json.dumps({"event": e, "data": d or {}}))
        assert c.request.path.startswith("/api/v2/channels/samsung.remote.control?") and base64.b64decode(q["name"]) == b"Panel Ajazz"
        if q.get("token") != sam["token"]:
            note("samsung pyta"); await asyncio.sleep(0.5)
            if not sam["accept"]: await ev("ms.channel.unauthorized"); return
            await ev("ms.channel.connect", {"token": sam["token"], "clients": []})
        else: await ev("ms.channel.connect", {"clients": []})
        try:
            async for raw in c:
                m = json.loads(raw); assert m["method"] == "ms.remote.control" and m["params"]["TypeOfRemote"] == "SendRemoteKey"
                k = m["params"]["DataOfCmd"]; note("samsung", k)
                if k == "KEY_MUTE": sam["muted"] = not sam["muted"]
                if k == "KEY_POWER": sam["power"] = "standby" if sam["power"] == "on" else "on"
        except websockets.ConnectionClosed: pass
    async def sonos(c): # własny dzwonek głośnika
        h = c.request.headers; assert h["X-Sonos-Api-Key"] and h["Sec-WebSocket-Protocol"] == "v1.api.smartspeaker.audio"
        try:
            async for raw in c:
                m, o = json.loads(raw); assert m["command"] == "loadAudioClip" and m["namespace"] == "audioClip:1"
                note("sonos dzwonek", m["playerId"], o["clipType"]); await c.send(json.dumps([{"namespace": "audioClip:1", "success": True, "type": "audioClip"}, {"id": "1", "status": "ACTIVE"}]))
        except websockets.ConnectionClosed: pass
    class Rest(Web):
        def do_GET(self):
            if not sam["up"]: self.close_connection = True; self.connection.close(); return
            if self.path == "/api/v2/": return self.reply({"device": {"duid": "uuid:sam-1", "name": "[TV] Sypialnia &amp; hol", "wifiMac": "aa:bb:cc:dd:00:02", "PowerState": sam["power"], "TokenAuthSupport": "true"}, "id": "uuid:sam-1"})
            self.reply({"id": "x", "running": False} if self.path.endswith("/3201907018807") else {"code": 404}, 200 if self.path.endswith("/3201907018807") else 404)
        def do_POST(self): self.body(); note("samsung aplikacja", self.path); self.reply({"ok": True})
    class Dmr(Web):
        def do_GET(self): self.reply('<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><controlURL>/upnp/control/RenderingControl1</controlURL></service></serviceList></device></root>', ctype="text/xml")
        def do_POST(self):
            import xml.etree.ElementTree as ET
            a = self.headers["SOAPACTION"].strip('"').split("#")[1]; el = ET.fromstring(self.body())[0][0]; arg = {e.tag: e.text for e in el}
            assert self.path == "/upnp/control/RenderingControl1" and el.tag.endswith("}" + a) and arg["InstanceID"] == "0"
            if a == "SetVolume": sam["volume"] = int(arg["DesiredVolume"])
            out = {"GetVolume": f'<CurrentVolume>{sam["volume"]}</CurrentVolume>', "GetMute": f'<CurrentMute>{int(sam["muted"])}</CurrentMute>'}.get(a, "")
            self.reply(f'<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:{a}Response xmlns:u="urn:schemas-upnp-org:service:RenderingControl:1">{out}</u:{a}Response></s:Body></s:Envelope>', ctype="text/xml")
    fakes.serve("127.0.0.70", 8001, Rest); fakes.serve("127.0.0.70", 9197, Dmr)

    from amqtt.broker import Broker
    from amqtt.client import MQTTClient
    broker = Broker({"listeners": {"default": {"type": "tcp", "bind": "127.0.0.69:1883"}}, "plugins": {"amqtt.plugins.authentication.AnonymousAuthPlugin": {"allow_anonymous": True}}})
    await broker.start()
    z = STATE["z2m"] = {"lampa": {"state": "OFF", "brightness": 127, "color_temp": 250}, "roleta": {"state": "OPEN", "position": 60}, "czujnik": {"temperature": 21.46, "humidity": 40.4, "battery": 88}, "okno": {"contact": True}}
    ex = lambda t, feats: {"type": t, "features": feats}
    st = {"name": "state", "property": "state", "access": 7, "type": "binary", "value_on": "ON", "value_off": "OFF"}
    dev = lambda i, n, e: {"ieee_address": i, "friendly_name": n, "type": "Router", "disabled": False, "definition": {"exposes": e}}
    devices = [{"ieee_address": "0x0", "friendly_name": "Coordinator", "type": "Coordinator", "definition": None},
        dev("0x1", "lampa/salon", [ex("light", [st, {"name": "brightness", "property": "brightness", "value_max": 254}, {"name": "color_temp", "property": "color_temp", "value_min": 150, "value_max": 500}])]),
        dev("0x2", "Roleta", [ex("cover", [{**st, "value_on": "OPEN", "value_off": "CLOSE", "type": "enum"}, {"name": "position", "property": "position"}])]),
        dev("0x3", "Czujnik żółty", [{"type": "numeric", "name": "temperature", "property": "temperature"}, {"type": "numeric", "name": "humidity", "property": "humidity"}, {"type": "numeric", "name": "linkquality", "property": "linkquality"}]),
        dev("0x4", "Okno", [{"type": "binary", "name": "contact", "property": "contact", "value_on": False, "value_off": True}])]
    names = {"lampa/salon": "lampa", "Roleta": "roleta", "Czujnik żółty": "czujnik", "Okno": "okno"}
    async def join():
        nonlocal cl
        cl = MQTTClient(config={"auto_reconnect": False}); await cl.connect("mqtt://127.0.0.69:1883/")
        await cl.subscribe([("zigbee2mqtt/+/set", 0), ("zigbee2mqtt/+/+/set", 0), ("zigbee2mqtt/+/+/get", 0), ("dom/pompa/ustaw", 0), ("test/odejdz", 0)])
    cl = None; await join()
    pub = lambda t, v, r=True: cl.publish("zigbee2mqtt/" + t if t[0] != "/" else t[1:], (v if isinstance(v, str) else json.dumps(v)).encode(), retain=r)
    await pub("bridge/state", {"state": "online"}); await pub("bridge/devices", devices); await pub("bridge/groups", [{"id": 3, "friendly_name": "Parter", "members": [{"ieee_address": "0x1"}], "scenes": [{"id": 1, "name": "Kolacja"}]}])
    for n, k in names.items():
        if k != "lampa": await pub(n, z[k])
    await pub("/dom/pompa/stan", {"praca": {"stan": "tak"}})
    async def z2m():
        while True:
            m = await cl.deliver_message()
            if not m: await join(); continue  # biblioteka zrywa bezczynne połączenie
            t, d = m.topic, m.data.decode(); note("mqtt", t, d)
            if t == "dom/pompa/ustaw": await pub("/dom/pompa/stan", {"praca": {"stan": d}}); continue
            n = t.removeprefix("zigbee2mqtt/").rsplit("/", 1)[0]
            if n in names:
                if t.endswith("/set"): z[names[n]].update(json.loads(d))
                await pub(n, z[names[n]])
    asyncio.create_task(z2m())
    await wss.serve(lgtv, "127.0.0.71", 3001, ssl=tls); await wss.serve(samsung, "127.0.0.70", 8002, ssl=tls); await wss.serve(sonos, "127.0.0.23", 1443, ssl=tls)
    STATE["aio"] = True
    await asyncio.Event().wait()
