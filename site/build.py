#!/usr/bin/env python3
"""Writes the website into a folder and fills in the newest release.

    gh api repos/OWNER/REPO/releases/latest > release.json   (leave out if there is none)
    gh release download --pattern SHA256SUMS
    python3 site/build.py OUT [release.json SHA256SUMS]
"""
import html
import json
import os
import re
import shutil
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
FONTS = os.path.join(HERE, "..", "server", "web", "static")
KINDS = [
    (r"-pc-x86_64\.iso$", "64-bit PCs", "Intel and AMD, nearly every PC since 2006. BIOS and UEFI."),
    (r"-pc-x86\.iso$", "32-bit PCs", "Older Intel and AMD processors with SSE2, such as Pentium M and early Atom."),
    (r"-raspberrypi\.img\.gz$", "Raspberry Pi", "Pi 3, 4, 5, 400, 500 and Zero 2 W."),
    (r"-arm64-boards\.img\.gz$", "Other ARM boards", "64-bit boards with UEFI or U-Boot. Some need a boot loader first, see the guide."),
]
MONTHS = "January February March April May June July August September October November December".split()


def size(n):
    return f"{n / 1e6:.0f} MB"


def main():
    out = sys.argv[1]
    release, sums = None, {}
    if len(sys.argv) > 3:
        release = json.load(open(sys.argv[2]))
        for line in open(sys.argv[3]):
            digest, name = line.split()
            sums[name.lstrip("*")] = digest
    os.makedirs(out, exist_ok=True)
    for f in ("style.css", "page.js"):
        shutil.copy(os.path.join(HERE, f), out)
    shutil.copy(os.path.join(FONTS, "icon.svg"), out)
    shutil.copytree(os.path.join(FONTS, "fonts"), os.path.join(out, "fonts"), dirs_exist_ok=True)
    shutil.copytree(os.path.join(HERE, "shots"), os.path.join(out, "shots"), dirs_exist_ok=True)

    releases = "https://github.com/nanobiolog/linsder-os/releases"
    fill = {"pc64_url": releases, "main_label": "See all versions", "tested": "", "downloads": "",
            "release_line": f'The first version is being built. It will appear here and on the <a href="{releases}">release page</a>.'}
    if release:
        rows, found = [], {}
        for pattern, title, note in KINDS:
            a = next((x for x in release["assets"] if re.search(pattern, x["name"])), None)
            if not a:
                continue
            digest = sums.get(a["name"])
            if not digest or not re.fullmatch(r"[0-9a-f]{64}", digest):
                sys.exit(f"no checksum for {a['name']}")
            found[title] = a
            url, name = html.escape(a["browser_download_url"]), html.escape(a["name"])
            rows.append(f'<tr><th scope="row">{title}<small>{note}</small></th><td><a href="{url}">{name}</a> <small>{size(a["size"])}</small>'
                        f'<div class="sum"><code>{digest}</code><button type="button" class="copy" data-sum="{digest}" aria-label="Copy the SHA-256 of {name}">Copy</button></div></td></tr>')
        if not rows:
            sys.exit("the release has no images")
        pc = found.get("64-bit PCs")
        if pc:
            fill["pc64_url"], fill["main_label"] = html.escape(pc["browser_download_url"]), f"Download for PCs, {size(pc['size'])}"
        y, m, d = release["published_at"][:10].split("-")
        version = html.escape(release["tag_name"].lstrip("v"))
        fill["release_line"] = f'Version {version} from {int(d)} {MONTHS[int(m) - 1]} {y}. The long number under each file is its SHA-256 checksum. <a href="{html.escape(release["html_url"])}">What is new</a>, <a href="{releases}">all versions</a>.'
        fill["downloads"] = "<table><tbody>" + "".join(rows) + "</tbody></table>"
        fill["tested"] = "Before a version is published, every image is started in an emulator, set up, switched off and started again. The Raspberry Pi and ARM board images have not been tried on real boards yet. If you try one, please <a href=\"https://github.com/nanobiolog/linsder-os/issues\">say how it went</a>."
    page = open(os.path.join(HERE, "index.html")).read()
    page = re.sub(r"\{\{(\w+)\}\}", lambda m: fill[m.group(1)], page)
    with open(os.path.join(out, "index.html"), "w") as f:
        f.write(page)
    print("website written to", out, "for", release["tag_name"] if release else "no release yet")


if __name__ == "__main__":
    main()
