"""Tworzy wzorzec do testu modułu kalendarza: te same reguły rozwija niezależna biblioteka.

Uruchomienie: python test/kalendarz.py > internal/modules/testdata/kalendarz.json
"""
import datetime as D, json
from zoneinfo import ZoneInfo
import icalendar, recurring_ical_events

UTC, WAW = D.timezone.utc, ZoneInfo("Europe/Warsaw")
RULES = """FREQ=DAILY|FREQ=DAILY;INTERVAL=3|FREQ=DAILY;COUNT=400|FREQ=DAILY;COUNT=5|FREQ=DAILY;UNTIL=20270115T120000Z|FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR
FREQ=DAILY;BYMONTH=1,3|FREQ=WEEKLY|FREQ=WEEKLY;BYDAY=MO,WE,SU|FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU|FREQ=WEEKLY;INTERVAL=2;WKST=SU;BYDAY=TU,SU|FREQ=WEEKLY;INTERVAL=3;BYDAY=FR;COUNT=30
FREQ=WEEKLY;UNTIL=20270201|FREQ=MONTHLY|FREQ=MONTHLY;BYDAY=2TU|FREQ=MONTHLY;BYDAY=-1FR|FREQ=MONTHLY;BYMONTHDAY=31|FREQ=MONTHLY;BYMONTHDAY=-1|FREQ=MONTHLY;BYMONTHDAY=1,15
FREQ=MONTHLY;INTERVAL=2;BYDAY=1MO|FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1|FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13|FREQ=MONTHLY;BYDAY=SU|FREQ=YEARLY|FREQ=YEARLY;BYMONTH=1;BYDAY=3MO|FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29|FREQ=YEARLY;INTERVAL=2;BYMONTH=1,2;BYMONTHDAY=10""".replace("\n", "|").split("|")
STARTS = [D.datetime(2024, 1, 31, 7, 30), D.datetime(2025, 10, 7, 23, 45), D.datetime(2026, 12, 29, 0, 0), D.datetime(2024, 2, 29, 2, 30)]
WINDOWS = [D.datetime(2026, 12, 31, 13, tzinfo=UTC), D.datetime(2027, 3, 10, 0, tzinfo=UTC), D.datetime(2027, 10, 1, 0, tzinfo=UTC)]


def event(uid, start, extra, kind="tz", title="Test"):
    f = lambda d: {"tz": ";TZID=Europe/Warsaw:" + d.strftime("%Y%m%dT%H%M%S"), "utc": ":" + d.strftime("%Y%m%dT%H%M%SZ"), "day": ";VALUE=DATE:" + d.strftime("%Y%m%d")}[kind]
    end = start + (D.timedelta(days=1) if kind == "day" else D.timedelta(minutes=45))
    return "\r\n".join(["BEGIN:VEVENT", "UID:" + uid, "DTSTAMP:20260101T000000Z", "DTSTART" + f(start), "DTEND" + f(end), "SUMMARY:" + title] + extra + ["BEGIN:VALARM", "ACTION:DISPLAY", "TRIGGER:-PT10M", "DESCRIPTION:x", "END:VALARM", "END:VEVENT"])


def case(name, events, a):
    ics = "\r\n".join(["BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//test//PL"] + events + ["END:VCALENDAR", ""])
    b, cal, want = a + D.timedelta(days=61), icalendar.Calendar.from_ical(ics), []
    for e in recurring_ical_events.of(cal).between(a - D.timedelta(days=2), b + D.timedelta(days=2)):
        s, n = e["DTSTART"].dt, e["DTEND"].dt
        s, n = [x.astimezone(UTC) if isinstance(x, D.datetime) else D.datetime(x.year, x.month, x.day, tzinfo=WAW).astimezone(UTC) for x in (s, n)]
        if n > a and s < b: want.append([int(s.timestamp() * 1000), str(e["SUMMARY"])])
    return {"name": name, "ics": ics, "from": int(a.timestamp() * 1000), "to": int(b.timestamp() * 1000), "want": sorted(want)}


out = []
for r in RULES:
    for i, s in enumerate(STARTS):
        for kind in ("tz", "utc", "day"):
            rule = r
            if "UNTIL" in r and kind == "day": rule = r.split("T120000Z")[0]
            elif r.endswith("UNTIL=20270201"): rule = r + "T225959Z"
            out.append(case(f"{rule} {kind} {s}", [event("a", s, ["RRULE:" + rule], kind)], WINDOWS[(i + len(out)) % 3]))
s = D.datetime(2026, 11, 2, 9, 0)
ex = "EXDATE;TZID=Europe/Warsaw:20270104T090000,20270105T090000"
rid = "RECURRENCE-ID;TZID=Europe/Warsaw:20270107T090000"
out.append(case("wyjątki", [event("a", s, ["RRULE:FREQ=DAILY", ex]), event("a", D.datetime(2027, 1, 8, 15), [rid], title="Przeniesione"), event("b", D.datetime(2027, 1, 9, 10), [], title="Przecinek\\, średnik\\; i bardzo dłu\r\n gi tytuł")], WINDOWS[0]))
print(json.dumps(out, ensure_ascii=False, indent=0))
