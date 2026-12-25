#!/usr/bin/env python3
"""Pack public-domain map data into the small offline files the web console uses.

Sources (both public domain):
  Natural Earth 1:50m  ne_50m_coastline, ne_50m_admin_0_boundary_lines_land
  OurAirports          airports.csv

Usage: python3 -I build.py <download dir> <server/web/static/geo>

*.bin layout, little endian: repeated [uint16 n][n * (int16 lon*100, int16 lat*100)].
"""
import csv, json, os, struct, sys

src, out = sys.argv[1], sys.argv[2]


def lines(path):
    for f in json.load(open(path))["features"]:
        g = f["geometry"]
        if not g:
            continue
        yield from ([g["coordinates"]] if g["type"] == "LineString" else g["coordinates"])


def pack(name, dest):
    buf, pts = bytearray(), 0
    for ln in lines(os.path.join(src, name)):
        q = []
        for lon, lat, *_ in ln:
            p = (round(lon * 100), round(lat * 100))
            if not q or q[-1] != p:
                q.append(p)
        for i in range(0, len(q) - 1, 60000):
            part = q[i:i + 60001]
            buf += struct.pack("<H", len(part))
            for p in part:
                buf += struct.pack("<hh", *p)
            pts += len(part)
    open(os.path.join(out, dest), "wb").write(buf)
    print(dest, pts, "points", len(buf), "bytes")


pack("ne_50m_coastline.geojson", "coast.bin")
pack("ne_50m_admin_0_boundary_lines_land.geojson", "borders.bin")

rows = []
with open(os.path.join(src, "airports.csv"), encoding="utf-8") as fh:
    for r in csv.DictReader(fh):
        big = r["type"] == "large_airport"
        if not r["iata_code"] or not (big or (r["type"] == "medium_airport" and r["scheduled_service"] == "yes")):
            continue
        rows.append([r["icao_code"] or r["ident"], r["iata_code"], r["municipality"] or r["name"],
                     round(float(r["latitude_deg"]), 3), round(float(r["longitude_deg"]), 3), 1 if big else 0])
rows.sort()
p = os.path.join(out, "airports.json")
json.dump(rows, open(p, "w", encoding="utf-8"), ensure_ascii=False, separators=(",", ":"))
print("airports.json", len(rows), "airports", os.path.getsize(p), "bytes")
