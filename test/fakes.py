"""Atrapy urządzeń i serwerów do testów modułów.

Kodowanie wiadomości pochodzi z niezależnych bibliotek (tinytuya, pychromecast),
więc błąd w naszym module nie ukryje się za takim samym błędem w atrapie.
Sterowanie: GET http://127.0.0.1:9900/state, POST /set {"dev": {...}}.
"""
import base64, hashlib, hmac, json, os, socket, ssl, struct, subprocess, sys, tempfile, threading, time
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from Crypto.Cipher import AES
from Crypto.Util.Padding import pad, unpad
from tinytuya.core.crypto_helper import AESCipher
from tinytuya.core.message_helper import TuyaMessage, pack_message, parse_header, unpack_message
from tinytuya.core import header as H
from tinytuya.core.udp_helper import udpkey
from pychromecast.generated import cast_channel_pb2 as pb
from zeroconf import ServiceInfo, Zeroconf

STATE = {"calls": []}
LOCK = threading.RLock()
note = lambda *a: (STATE["calls"].append(" ".join(map(str, a))), STATE["calls"].__delitem__(slice(0, -200)))


def serve(ip, port, handler, tls=None):
    class S(ThreadingHTTPServer):
        daemon_threads, allow_reuse_address = True, True
    s = S((ip, port), handler)
    if tls:
        s.socket = tls.wrap_socket(s.socket, server_side=True)
    threading.Thread(target=s.serve_forever, daemon=True).start()


class Web(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    def log_message(self, *a): pass
    def body(self): return self.rfile.read(int(self.headers.get("Content-Length") or 0))
    def reply(self, data=b"", code=200, ctype="application/json"):
        if not isinstance(data, bytes):
            data = (data if isinstance(data, str) else json.dumps(data)).encode()
        self.send_response(code); self.send_header("Content-Type", ctype); self.send_header("Content-Length", str(len(data)))
        self.end_headers(); self.wfile.write(data)
    def do_PUT(self): self.do_POST()
    def do_DELETE(self): self.do_POST()


# ---- Tuya ----
class Tuya:
    def __init__(self, ip, gid, key, ver, dps):
        self.ip, self.id, self.key, self.ver, self.dps, self.up, self.conns = ip, gid, key.encode(), ver, dps, True, []
        STATE[gid] = dps
        s = socket.create_server((ip, 6668)); self.srv = s
        threading.Thread(target=self.accept, daemon=True).start()
        threading.Thread(target=self.beacon, daemon=True).start()

    def beacon(self):
        u = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); n = 0
        while True:
            msg = json.dumps({"ip": self.ip, "gwId": self.id, "active": 2, "ability": 0, "mode": 0, "encrypt": self.ver > 3.1, "productKey": "x", "version": str(self.ver)}).encode()
            if self.ver == 3.1:
                u.sendto(pack_message(TuyaMessage(n, 0, 0, b"\0\0\0\0" + msg, 0, True, H.PREFIX_55AA_VALUE)), ("127.0.0.1", 6666))
            elif self.ver >= 3.5:
                u.sendto(pack_message(TuyaMessage(n, 0x13, 0, msg, 0, True, H.PREFIX_6699_VALUE, True), udpkey), ("127.0.0.1", 6667))
            else:
                u.sendto(pack_message(TuyaMessage(n, 0x13, 0, b"\0\0\0\0" + AESCipher(udpkey).encrypt(msg, False), 0, True, H.PREFIX_55AA_VALUE)), ("127.0.0.1", 6667))
            n += 1; time.sleep(1.5)

    def accept(self):
        while True:
            c, _ = self.srv.accept()
            if not self.up: c.close(); continue
            threading.Thread(target=self.session, args=(c,), daemon=True).start()

    def session(self, c):
        s = {"key": self.key, "c": c, "seq": 1}; self.conns.append(s)
        try:
            buf = b""
            while True:
                d = c.recv(4096)
                if not d: return
                buf += d
                while len(buf) >= 18:
                    h = parse_header(buf)
                    if len(buf) < h.total_length: break
                    raw, buf = buf[:h.total_length], buf[h.total_length:]
                    m = unpack_message(raw, hmac_key=s["key"] if self.ver >= 3.4 else None, header=h, no_retcode=True)
                    if not m.crc_good: note("tuya zła suma", self.id); return
                    self.handle(s, m)
        except Exception as e: note("tuya błąd", self.id, repr(e))
        finally: self.conns.remove(s); c.close()

    def send(self, s, cmd, payload, code=True):
        ver = str(self.ver).encode() + b"\0" * 12
        if self.ver >= 3.5:
            if cmd == 8: payload = ver + payload
            raw = pack_message(TuyaMessage(s["seq"], cmd, 0 if code else None, payload, 0, True, H.PREFIX_6699_VALUE, True), s["key"])
        else:
            if self.ver >= 3.4: payload = AESCipher(s["key"]).encrypt((ver if cmd == 8 else b"") + payload, False)
            elif self.ver == 3.3: payload = (ver if cmd == 8 else b"") + AESCipher(s["key"]).encrypt(payload, False)
            elif cmd == 8: payload = b"3.1" + b"0" * 16 + AESCipher(s["key"]).encrypt(payload)
            raw = pack_message(TuyaMessage(s["seq"], cmd, 0, (b"\0\0\0\0" if code else b"") + payload, 0, True, H.PREFIX_55AA_VALUE), s["key"] if self.ver >= 3.4 else None)
        s["seq"] += 1; s["c"].sendall(raw)

    def handle(self, s, m):
        p = m.payload; plain = m.cmd in (3, 4, 5, 9, 10, 16, 18)
        if self.ver == 3.4: p = AESCipher(s["key"]).decrypt(p, False, decode_text=False)
        elif self.ver == 3.3:
            if not plain: assert p[:3] == b"3.3"; p = p[15:]
            p = AESCipher(s["key"]).decrypt(p, False, decode_text=False)
        elif self.ver == 3.1 and m.cmd == 7:
            sig, p = p[3:19], p[19:]
            assert hashlib.md5(b"data=" + p + b"||lpv=3.1||" + s["key"]).hexdigest()[8:24].encode() == sig
            p = AESCipher(s["key"]).decrypt(p, True, decode_text=False)
        if self.ver >= 3.4 and not plain: assert p[:3] == str(self.ver).encode(), p; p = p[15:]
        if m.cmd == 3:
            s["ln"] = p; s["rn"] = os.urandom(16)
            return self.send(s, 4, s["rn"] + hmac.new(self.key, p, hashlib.sha256).digest())
        if m.cmd == 5:
            assert p == hmac.new(self.key, s["rn"], hashlib.sha256).digest(), "zły HMAC"
            x = bytes(a ^ b for a, b in zip(s["ln"], s["rn"]))
            s["key"] = AESCipher(self.key).encrypt(x, False, pad=False) if self.ver == 3.4 else AESCipher(self.key).encrypt(x, use_base64=False, pad=False, iv=s["ln"][:12])[12:28]
            return
        if m.cmd == 9: return self.send(s, 9, b"")
        if m.cmd in (10, 16): return self.send(s, m.cmd, json.dumps({"dps": self.dps}).encode())
        if m.cmd == 18: return self.send(s, 18, b"")
        j = json.loads(p); dps = j["data"]["dps"] if "data" in j else j["dps"]
        note("tuya", self.id, json.dumps(dps)); self.send(s, m.cmd, b"")
        self.change(dps)

    def change(self, dps):
        self.dps.update(dps)
        t = int(time.time())
        msg = {"protocol": 4, "t": t, "data": {"dps": dps}} if self.ver >= 3.4 else {"devId": self.id, "dps": dps, "t": t}
        for s in list(self.conns): self.send(s, 8, json.dumps(msg).encode(), code=False)


TUYA = {}
def tuya():
    for i, (gid, key, ver, dps) in enumerate([
            ("bfgniazdko33aaaa", "0123456789abcdef", 3.3, {"1": False, "9": 0, "18": 512, "19": 1234, "20": 2301}),
            ("bflampa34bbbbbbb", "k<y'34&%$#@!x+)7", 3.4, {"20": True, "21": "white", "22": 505, "23": 0}),
            ("bflistwa35cccccc", "Zażółćgęśl"[:0] + "q[8u$Fv-3.5;lKey", 3.5, {"1": True, "2": False, "3": True, "9": 0}),
            ("20031eccccdddddd", "aaaabbbbccccdddd", 3.1, {"1": False, "2": 0})]):
        TUYA[gid] = Tuya(f"127.0.0.{11 + i}", gid, key, ver, dps)


# ---- Sonoff ----
SONOFF_KEY = "11111111-2222-3333-4444-555555555555"
class Sonoff:
    def __init__(self, zc, ip, did, key, data):
        self.zc, self.ip, self.id, self.key, self.data, self.info = zc, ip, did, key, data, None
        STATE["sonoff-" + did] = data
        dev = self
        class HD(Web):
            def do_POST(self):
                j = json.loads(self.body()); d = j["data"]
                if dev.key:
                    assert j["encrypt"] is True
                    d = json.loads(unpad(dev.cipher(base64.b64decode(j["iv"])).decrypt(base64.b64decode(d)), 16))
                note("sonoff", self.path, json.dumps(d))
                if self.path == "/zeroconf/switches":
                    for x in d["switches"]: dev.data["switches"][x["outlet"]]["switch"] = x["switch"]
                else: dev.data["switch"] = d["switch"]
                self.reply({"seq": 1, "error": 0}); dev.publish()
        serve(ip, 8081, HD); self.publish()
    def cipher(self, iv): return AES.new(hashlib.md5(self.key.encode()).digest(), AES.MODE_CBC, iv=iv)
    def publish(self):
        txt, raw = {"txtvers": "1", "id": self.id, "type": "strip" if "switches" in self.data else "plug", "seq": str(int(time.time()))}, json.dumps(self.data)
        if self.key:
            iv = os.urandom(16); raw = base64.b64encode(self.cipher(iv).encrypt(pad(raw.encode(), 16))).decode()
            txt.update(encrypt="true", iv=base64.b64encode(iv).decode())
        for i in range(0, len(raw), 240): txt[f"data{i // 240 + 1}"] = raw[i:i + 240]
        n = ServiceInfo("_ewelink._tcp.local.", f"eWeLink_{self.id}._ewelink._tcp.local.", 8081, properties=txt, server=f"eWeLink_{self.id}.local.", addresses=[socket.inet_aton(self.ip)])
        self.zc.update_service(n) if self.info else self.zc.register_service(n)
        self.info = n


# ---- Sonos ----
esc = lambda s: str(s).replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace('"', "&quot;")
ZONES = {"RINCON_A": ("127.0.0.21", "Salon"), "RINCON_B": ("127.0.0.22", "Kuchnia & jadalnia"), "RINCON_C": ("127.0.0.23", "Biuro")}
COORD = {"RINCON_A": "RINCON_A", "RINCON_B": "RINCON_A", "RINCON_C": "RINCON_C"}
def sonos():
    for u, (ip, name) in ZONES.items():
        STATE[u] = {"volume": 32, "mute": 0, "state": "PLAYING" if u == "RINCON_A" else "STOPPED", "title": "Żółta łódź & <inne>", "uri": ""}
        class HD(Web):
            uid = u
            def do_GET(self):
                ip, name = ZONES[self.uid]
                self.reply(f'<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:ZonePlayer:1</deviceType><roomName>{esc(name)}</roomName><UDN>uuid:{self.uid}</UDN></device></root>', ctype="text/xml")
            def do_POST(self):
                b = self.body().decode(); act = self.headers["SOAPACTION"].strip('"'); urn, a = act.split("#"); s = STATE[self.uid]
                import xml.etree.ElementTree as ET
                args = {e.tag: e.text or "" for e in ET.fromstring(b)[0][0]}
                out, md = {}, f'<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/"><item id="-1" parentID="-1"><dc:title>{esc(s["title"])}</dc:title></item></DIDL-Lite>'
                if a not in ("GetVolume", "GetMute", "GetTransportInfo", "GetPositionInfo", "GetZoneGroupState", "Browse"): note("sonos", self.uid, a, json.dumps(args, ensure_ascii=False))
                if a in ("Play", "Pause", "Next", "Previous") and COORD[self.uid] != self.uid:
                    return self.reply('<s:Envelope><s:Body><s:Fault><detail><UPnPError><errorCode>800</errorCode></UPnPError></detail></s:Fault></s:Body></s:Envelope>', 500)
                if a == "GetVolume": out["CurrentVolume"] = s["volume"]
                elif a == "SetVolume": s["volume"] = int(args["DesiredVolume"])
                elif a == "GetMute": out["CurrentMute"] = s["mute"]
                elif a == "SetMute": s["mute"] = int(args["DesiredMute"])
                elif a == "GetTransportInfo": out = {"CurrentTransportState": s["state"], "CurrentTransportStatus": "OK", "CurrentSpeed": 1}
                elif a == "GetPositionInfo": out = {"Track": 1, "TrackDuration": "0:03:00", "TrackMetaData": md, "TrackURI": s["uri"], "RelTime": "0:00:10"}
                elif a == "Play": s["state"] = "PLAYING"
                elif a == "Pause": s["state"] = "PAUSED_PLAYBACK"
                elif a == "SetAVTransportURI": s["uri"] = args["CurrentURI"]
                elif a == "GetZoneGroupState":
                    g = "".join(f'<ZoneGroup Coordinator="{c}" ID="{c}:1">' + "".join(f'<ZoneGroupMember UUID="{m}" Location="http://{ZONES[m][0]}:1400/xml/device_description.xml" ZoneName="{esc(ZONES[m][1])}" BootSeq="1" SoftwareVersion="79.1"/>' for m in ZONES if COORD[m] == c) + "</ZoneGroup>" for c in dict.fromkeys(COORD.values()))
                    out["ZoneGroupState"] = f"<ZoneGroupState><ZoneGroups>{g}</ZoneGroups><VanishedDevices/></ZoneGroupState>"
                elif a == "Browse":
                    it = lambda n, t, u: f'<item id="FV:2/{n}" parentID="FV:2" restricted="false"><dc:title>{esc(t)}</dc:title><res protocolInfo="x">{esc(u)}</res><upnp:class>object.itemobject.item.sonos-favorite</upnp:class><r:type>instantPlay</r:type><r:resMD>{esc(md)}</r:resMD></item>'
                    out = {"Result": '<DIDL-Lite xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:r="urn:schemas-rinconnetworks-com:metadata-1-0/" xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/">' + it(1, "Radio Trójka", "x-sonosapi-stream:s1?sid=254&flags=32") + it(2, "Poranna playlista", "x-rincon-cpcontainer:1006206cspotify%3aplaylist%3aX") + "</DIDL-Lite>", "NumberReturned": 2, "TotalMatches": 2, "UpdateID": 1}
                self.reply(f'<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:{a}Response xmlns:u="{urn}">' + "".join(f"<{k}>{esc(v)}</{k}>" for k, v in out.items()) + f"</u:{a}Response></s:Body></s:Envelope>", ctype="text/xml")
        serve(ip, 1400, HD)


# ---- Chromecast ----
class Cast:
    APPS = {"CC1AD845": "Default Media Receiver", "233637DE": "YouTube"}
    def __init__(self, zc, ip, tls):
        self.ip, self.tls = ip, tls
        self.s = STATE["cast"] = {"volume": 0.5, "muted": False, "app": None, "media": None}
        self.clients, self.n = [], 1
        srv = socket.create_server((ip, 8009))
        def loop():
            while True:
                c, _ = srv.accept(); threading.Thread(target=self.client, args=(c,), daemon=True).start()
        threading.Thread(target=loop, daemon=True).start()
        zc.register_service(ServiceInfo("_googlecast._tcp.local.", "Chromecast-abc._googlecast._tcp.local.", 8009, properties={"id": "aabbccdd00112233aabbccdd00112233", "md": "Chromecast", "fn": "TV salon", "ca": "4101", "st": "0", "ve": "05"}, server="abc.local.", addresses=[socket.inet_aton(ip)]))
    def tid(self): return "web-1"
    def rstatus(self, rid=0):
        apps = [{"appId": self.s["app"], "displayName": self.APPS[self.s["app"]], "sessionId": "ses1", "transportId": self.tid(), "statusText": "", "isIdleScreen": False, "namespaces": [{"name": "urn:x-cast:com.google.cast.media"}]}] if self.s["app"] else []
        return {"type": "RECEIVER_STATUS", "requestId": rid, "status": {"applications": apps, "volume": {"level": self.s["volume"], "muted": self.s["muted"], "controlType": "attenuation", "stepInterval": 0.05}, "isActiveInput": True}}
    def mstatus(self, rid=0): return {"type": "MEDIA_STATUS", "requestId": rid, "status": [self.s["media"]] if self.s["media"] else []}
    def send(self, f, src, dst, ns, obj):
        m = pb.CastMessage(protocol_version=0, source_id=src, destination_id=dst, namespace="urn:x-cast:com.google.cast." + ns, payload_type=0, payload_utf8=json.dumps(obj)).SerializeToString()
        with LOCK: f.sendall(struct.pack(">I", len(m)) + m)
    def cast(self, src, ns, obj):
        for f in list(self.clients):
            try: self.send(f, src, "*", ns, obj)
            except OSError: pass
    def client(self, c):
        try:
            f = self.tls.wrap_socket(c, server_side=True)
        except (ssl.SSLError, OSError): return
        self.clients.append(f); joined = set()
        rd = f.makefile("rb")
        try:
            while True:
                h = rd.read(4)
                if len(h) < 4: return
                m = pb.CastMessage(); m.ParseFromString(rd.read(struct.unpack(">I", h)[0]))
                j = json.loads(m.payload_utf8); ns = m.namespace.rsplit(".", 1)[1]; t = j["type"]; rid = j.get("requestId", 0); s = self.s
                if ns == "connection": joined.add(m.destination_id); continue
                assert m.destination_id in joined, "brak CONNECT"
                if ns == "heartbeat":
                    if t == "PING": self.send(f, m.destination_id, m.source_id, "tp.heartbeat", {"type": "PONG"})
                    continue
                if t != "GET_STATUS": note("cast", json.dumps({k: v for k, v in j.items() if k != "requestId"}))
                if ns == "receiver":
                    if t == "SET_VOLUME": s["volume"] = j["volume"].get("level", s["volume"]); s["muted"] = j["volume"].get("muted", s["muted"])
                    if t == "LAUNCH": s["app"], s["media"] = j["appId"], None; self.cast("receiver-0", "receiver", self.rstatus())
                    if t == "STOP": s["app"] = s["media"] = None; self.cast("receiver-0", "receiver", self.rstatus())
                    self.send(f, "receiver-0", m.source_id, "receiver", self.rstatus(rid))
                elif ns == "media":
                    if t == "LOAD":
                        self.n += 1; s["media"] = {"mediaSessionId": self.n, "playerState": "PLAYING", "media": j["media"], "volume": {"level": 1}, "supportedMediaCommands": 15}
                        import urllib.request
                        try: s["fetched"] = len(urllib.request.urlopen(j["media"]["contentId"], timeout=5).read())
                        except Exception as e: s["fetched"] = repr(e)
                    elif t in ("PLAY", "PAUSE"): s["media"]["playerState"] = "PLAYING" if t == "PLAY" else "PAUSED"
                    self.send(f, self.tid(), m.source_id, "media", self.mstatus(rid))
        except Exception as e: note("cast błąd", repr(e))
        finally: self.clients.remove(f); f.close()


# ---- serwery w internecie ----
CLOUD = ("cid123", "tajne456")
SP = STATE["spotify"] = {"playing": True, "volume": 40, "liked": False, "device": True, "track": "Pierwszy", "refresh": "R1"}
class Internet(Web):
    def do_GET(self):
        host, u = self.headers["Host"], urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query))
        if "tuya" in host: return self.tuya(u)
        if host == "geocoding-api.open-meteo.com":
            if q["name"] == "Nigdzie": return self.reply({"generationtime_ms": 0.5})
            return self.reply({"results": [{"id": 1, "name": q["name"], "latitude": 50.06, "longitude": 19.94, "country_code": "PL", "admin1": "Małopolskie"}]})
        if host == "api.open-meteo.com":
            n = 6
            return self.reply({"timezone": "Europe/Warsaw", "current": {"time": "2026-12-31T13:00", "temperature_2m": -4.4, "apparent_temperature": -9.6, "relative_humidity_2m": 81, "weather_code": 71, "wind_speed_10m": 17.8},
                "daily": {"time": [f"2026-12-31"] + [f"2027-01-0{i}" for i in range(1, n)], "weather_code": [71, 3, 0, 61, 95, 45], "temperature_2m_max": [-1.2, 0.3, 2, 5.5, 6, 1], "temperature_2m_min": [-8, -6, -3, 0, 1, -1], "precipitation_probability_max": [70, 10, 0, 90, 60, 20]}})
        if host == "api.spotify.com": return self.spotify("GET", u, q)
        self.reply({"error": "?"}, 404)
    def do_POST(self):
        host, u = self.headers["Host"], urllib.parse.urlparse(self.path); q = dict(urllib.parse.parse_qsl(u.query)); b = self.body().decode()
        if host == "accounts.spotify.com":
            f = dict(urllib.parse.parse_qsl(b)); note("spotify token", f["grant_type"])
            if f["grant_type"] == "authorization_code":
                ch = base64.urlsafe_b64encode(hashlib.sha256(f["code_verifier"].encode()).digest()).decode().rstrip("=")
                if f["code"] != "KOD-" + ch or f["redirect_uri"] != "http://127.0.0.1:8888/callback": return self.reply({"error": "invalid_grant", "error_description": "Invalid authorization code"}, 400)
            elif f["refresh_token"] != SP["refresh"]: return self.reply({"error": "invalid_grant"}, 400)
            return self.reply({"access_token": "A", "token_type": "Bearer", "expires_in": 3600, "refresh_token": SP["refresh"]})
        if host == "api.spotify.com": return self.spotify(self.command, u, q, b)
        self.reply({"error": "?"}, 404)
    def spotify(self, m, u, q, b=""):
        if self.headers["Authorization"] != "Bearer A": return self.reply({"error": {"status": 401, "message": "bad token"}}, 401)
        p = u.path[3:]; uri = "spotify:track:" + SP["track"]
        if m != "GET": note("spotify", m, p, u.query, b)
        if p == "/me/player" and m == "GET":
            if not SP["device"]: return self.reply(b"", 204)
            return self.reply({"device": {"id": "D1", "name": "Laptop", "is_restricted": False, "supports_volume": True, "volume_percent": SP["volume"]}, "is_playing": SP["playing"], "context": None, "item": {"name": SP["track"], "uri": uri, "artists": [{"name": "Zespół"}]}})
        if p == "/me/library/contains": return self.reply([SP["liked"]])
        if p == "/me/library": assert q["uris"] == uri; SP["liked"] = m == "PUT"; return self.reply(b"")
        if p == "/me/playlists": return self.reply({"items": [{"id": "p1", "name": "Do gotowania", "uri": "spotify:playlist:p1"}, None]})
        if p == "/me/player/devices": return self.reply({"devices": [{"id": "S", "is_restricted": True}, {"id": "D1", "is_restricted": False}]})
        if p == "/me/player/play" and not SP["device"] and "device_id" not in q: return self.reply({"error": {"status": 404, "message": "x", "reason": "NO_ACTIVE_DEVICE"}}, 404)
        if p == "/me/player/play": SP["playing"] = SP["device"] = True
        elif p == "/me/player/pause": SP["playing"] = False
        elif p == "/me/player/next": SP["track"] = "Drugi"
        elif p == "/me/player/volume": SP["volume"] = int(q["volume_percent"])
        else: return self.reply({"error": {"status": 404}}, 404)
        self.reply(b"", 204)
    def tuya(self, u):
        path = u.path + ("?" + u.query if u.query else ""); h = self.headers; tok = h.get("access_token", "")
        text = CLOUD[0] + tok + h["t"] + "GET\n" + hashlib.sha256(b"").hexdigest() + "\n\n" + path
        if h["client_id"] != CLOUD[0] or h["sign"] != hmac.new(CLOUD[1].encode(), text.encode(), hashlib.sha256).hexdigest().upper(): return self.reply({"success": False, "code": 1004, "msg": "sign invalid"})
        if u.path == "/v1.0/token": return self.reply({"success": True, "t": 1, "result": {"access_token": "T", "expire_time": 7200}})
        cat = {"bfgniazdko33aaaa": ("Lampka biurko", "cz"), "bflampa34bbbbbbb": ("Lampa salon", "dj"), "bflistwa35cccccc": ("Listwa TV", "pc"), "20031eccccdddddd": ("Stare gniazdko", "cz")}
        devs = [{"id": i, "name": cat[i][0], "category": cat[i][1], "local_key": d.key.decode(), "sub": False} for i, d in TUYA.items()] + [{"id": "sub1", "name": "Czujnik", "category": "mcs", "local_key": "x" * 16, "sub": True}]
        page = devs[2:] if "last_row_key" in u.query else devs[:2]
        self.reply({"success": True, "result": {"devices": page, "has_more": page is not devs[2:] and len(page) == 2 and "last_row_key" not in u.query, "last_row_key": "abc=="}})


class Control(Web):
    def do_GET(self): self.reply({**STATE})
    def do_POST(self):
        for k, v in json.loads(self.body()).items():
            if k in TUYA:
                if "up" in v:
                    TUYA[k].up = v["up"]
                    if not v["up"]: [s["c"].shutdown(2) for s in list(TUYA[k].conns)]
                else: TUYA[k].change(v)
            elif k == "calls": STATE["calls"].clear()
            else: STATE[k].update(v)
        self.reply({})


if __name__ == "__main__":
    d = tempfile.mkdtemp()
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=atrapa", "-keyout", d + "/k", "-out", d + "/c"], check=True, capture_output=True)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); tls.load_cert_chain(d + "/c", d + "/k")
    zc = Zeroconf(interfaces=["127.0.0.1"])
    tuya(); sonos()
    Sonoff(zc, "127.0.0.31", "1000aaaa01", SONOFF_KEY, {"switch": "off", "startup": "off", "rssi": -50})
    Sonoff(zc, "127.0.0.32", "1000bbbb02", "", {"switches": [{"switch": "on", "outlet": 0}, {"switch": "off", "outlet": 1}]})
    Cast(zc, "127.0.0.41", tls)
    serve("127.0.0.1", 9443, Internet, tls); serve("127.0.0.1", 9900, Control)
    print("gotowe", flush=True)
    threading.Event().wait()
