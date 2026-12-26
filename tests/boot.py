#!/usr/bin/env python3
"""Starts a finished image in QEMU and uses it the way a new owner would.

    python3 tests/boot.py dist/linsder-1.0.0-pc-x86_64.iso
    python3 tests/boot.py --uefi dist/linsder-1.0.0-pc-x86_64.iso
    python3 tests/boot.py dist/linsder-1.0.0-raspberrypi.img.gz
    python3 tests/boot.py --uboot dist/linsder-1.0.0-arm64-boards.img.gz

First start: the password is shown on the console (PCs) or was written into linsder.conf (cards).
Sign in, set a position, change the password, check every decoder, switch off.
Second start: the new password and the position must still be there.
"""
import argparse
import gzip
import http.cookiejar
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

NEW_PASSWORD = "chosen-by-the-owner"
CARD_PASSWORD = "written-on-the-card"
TOOLS = ["linsder-cli", "readsb", "satdump", "acarsdec", "decode_ft8", "js8decode", "wefaxdecode", "navtexdecode", "rttydecode", "cwdecode", "rtl_fm", "rtl_sdr", "rtl_biast", "direwolf", "cloudflared"]


def say(text):
    print(f"[{time.monotonic() - T0:6.0f}s] {text}", flush=True)


class Failed(Exception):
    pass


def run(*cmd):
    return subprocess.run(cmd, check=True, capture_output=True, text=True).stdout


def first(paths):
    for p in paths:
        if os.path.exists(p):
            return p
    raise Failed("none of these exist: " + ", ".join(paths))


def partition(img, number):
    """Start of an MBR partition in bytes."""
    with open(img, "rb") as f:
        f.seek(446 + 16 * (number - 1))
        entry = f.read(16)
    start = int.from_bytes(entry[8:12], "little")
    if not start:
        raise Failed(f"partition {number} is missing")
    return start * 512


class Machine:
    def __init__(self, args, work):
        self.a, self.work = args, work
        name = os.path.basename(args.image)
        self.kind = "rpi" if "raspberrypi" in name else "boards" if "arm64" in name else "pc"
        self.is32 = name.endswith("-x86.iso")
        self.disk = os.path.join(work, "stick.img")
        say(f"preparing a copy of {name}")
        if name.endswith(".gz"):
            with gzip.open(args.image) as src, open(self.disk, "wb") as dst:
                shutil.copyfileobj(src, dst, 1 << 22)
        else:
            shutil.copyfile(args.image, self.disk)
        # Like a real stick that is larger than the image. QEMU wants SD cards in powers of two.
        size = 4 << 30
        while size < os.path.getsize(self.disk) + (3 << 29):
            size *= 2
        os.truncate(self.disk, size)
        self.proc, self.serial, self.log = None, None, ""
        self.port, self.ssh = args.port, args.port + 1

    def settings(self, **values):
        """Changes linsder.conf on the stick, like someone with a text editor."""
        at = f"{self.disk}@@{partition(self.disk, 3 if self.kind == 'pc' else 1)}"
        conf = os.path.join(self.work, "linsder.conf")
        text = run("mtype", "-i", at, "::linsder.conf")
        for k, v in values.items():
            text, n = re.subn(rf"(?m)^{k}=.*$", f"{k}={v}", text)
            if n != 1:
                raise Failed(f"{k} is not in linsder.conf")
        with open(conf, "w", newline="\r\n") as f:  # as Windows Notepad saves it
            f.write(text)
        run("mcopy", "-o", "-i", at, conf, "::linsder.conf")

    def take(self, path):
        out = os.path.join(self.work, os.path.basename(path))
        if not os.path.exists(out):
            run("mcopy", "-n", "-i", f"{self.disk}@@{partition(self.disk, 1)}", "::" + path, out)
        return out

    def command(self):
        a = self.a
        net = f"user,id=n,hostfwd=tcp:127.0.0.1:{self.port}-:80,hostfwd=tcp:127.0.0.1:{self.ssh}-:22"
        base = ["-display", "none", "-monitor", "none", "-no-reboot", "-serial", f"tcp:127.0.0.1:{self.port + 2},server=on,wait=off", "-netdev", net]
        kvm = os.access("/dev/kvm", os.W_OK) and not a.slow
        stick = ["-drive", f"if=none,id=stick,format=raw,file={self.disk}", "-device", "qemu-xhci", "-device", "usb-storage,drive=stick,bootindex=0"]
        if self.kind == "pc":
            # Oldest processors that should work: a 32-bit one, and a 64-bit one without extras.
            cmd = ["qemu-system-i386" if self.is32 else "qemu-system-x86_64", "-m", "1024", "-smp", "2", "-cpu", "coreduo" if self.is32 else "qemu64"]
            if kvm:
                cmd += ["-enable-kvm"]
            if a.uefi:
                fw = ["/usr/share/OVMF/OVMF32_CODE_4M.fd"] if self.is32 else ["/usr/share/OVMF/OVMF_CODE_4M.fd", "/usr/share/OVMF/OVMF_CODE.fd"]
                cmd += ["-machine", "q35", "-drive", f"if=pflash,format=raw,readonly=on,file={first(fw)}"]
            return cmd + stick + ["-device", "e1000,netdev=n"] + base
        if self.kind == "rpi":
            # QEMU has no Raspberry Pi boot loader, so do its work: read config.txt's kernel and cmdline.txt.
            with open(self.take("cmdline.txt")) as f:
                line = f.read().strip()
            return ["qemu-system-aarch64", "-M", "raspi3b", "-kernel", self.take("boot/vmlinuz-rpi"), "-initrd", self.take("boot/initramfs-rpi"),
                    "-dtb", self.take("bcm2710-rpi-3-b-plus.dtb"), "-append", line + " console=ttyAMA0,115200 dwc_otg.lpm_enable=0 dwc_otg.fiq_fsm_enable=0",
                    "-drive", f"if=sd,format=raw,file={self.disk}", "-device", "usb-net,netdev=n"] + base
        cmd = ["qemu-system-aarch64", "-M", "virt", "-cpu", "cortex-a53", "-m", "1024", "-smp", "2", "-device", "virtio-net-pci,netdev=n"]
        if a.uboot:
            return cmd + ["-bios", self.take("u-boot/qemu_arm64/u-boot.bin"), "-drive", f"if=none,id=stick,format=raw,file={self.disk}", "-device", "virtio-blk-device,drive=stick"] + base
        return cmd + ["-bios", first(["/usr/share/qemu-efi-aarch64/QEMU_EFI.fd", "/usr/share/AAVMF/AAVMF_CODE.fd"])] + stick + base

    def start(self):
        self.log = ""
        cmd = self.command()
        say("starting " + " ".join(cmd[:4]) + (" with KVM" if "-enable-kvm" in cmd else ""))
        self.proc = subprocess.Popen(cmd, stdout=subprocess.DEVNULL, stderr=open(os.path.join(self.work, "qemu.txt"), "a"))
        for _ in range(40):
            time.sleep(0.25)
            if self.proc.poll() is not None:
                raise Failed("QEMU did not start: " + open(os.path.join(self.work, "qemu.txt")).read()[-800:])
            try:
                self.serial = socket.create_connection(("127.0.0.1", self.port + 2), 2)
                break
            except OSError:
                continue
        self.serial.settimeout(1)
        threading.Thread(target=self.listen, args=(self.serial, self.proc), daemon=True).start()

    def listen(self, sock, proc):
        while proc.poll() is None:
            try:
                data = sock.recv(65536)
                if not data:
                    return
                self.log += data.decode("utf-8", "replace")
            except socket.timeout:
                continue
            except OSError:
                return

    def until(self, what, seconds, test, enter=False):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            if self.proc.poll() is not None:
                raise Failed(f"the machine stopped while waiting for: {what}")
            r = test()
            if r:
                say("ok    " + what)
                return r
            if enter:
                try:
                    self.serial.sendall(b"\r")
                except OSError:
                    pass
            time.sleep(3)
        raise Failed(f"nothing after {seconds} s: {what}")

    def off(self, web):
        web.call("POST", "/api/system/shutdown", {})
        try:
            self.proc.wait(180)
            say("ok    switches itself off")
        except subprocess.TimeoutExpired:
            if self.kind != "rpi":
                raise Failed("did not switch off within 3 minutes")
            say("note  QEMU's Raspberry Pi cannot switch off, stopping it")
        self.kill()

    def kill(self):
        if self.proc and self.proc.poll() is None:
            self.proc.kill()
            self.proc.wait()
        if self.serial:
            self.serial.close()


class Web:
    def __init__(self, port):
        self.base = f"http://127.0.0.1:{port}"
        self.open = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar())).open

    def call(self, method, path, body=None):
        req = urllib.request.Request(self.base + path, method=method, headers={"X-Linsder": "1", "Content-Type": "application/json"},
                                     data=None if body is None else json.dumps(body).encode())
        with self.open(req, timeout=60) as r:
            return json.load(r)

    def alive(self):
        try:
            return self.call("GET", "/api/session")
        except (OSError, ValueError):
            return None

    def code(self, method, path, body=None):
        try:
            self.call(method, path, body)
            return 200
        except urllib.error.HTTPError as e:
            return e.code


def shell(m, password, script):
    ask = os.path.join(m.work, "ask.sh")
    with open(ask, "w") as f:
        f.write(f"#!/bin/sh\necho '{password}'\n")
    os.chmod(ask, 0o700)
    env = dict(os.environ, SSH_ASKPASS=ask, SSH_ASKPASS_REQUIRE="force", DISPLAY=":0")
    r = subprocess.run(["ssh", "-p", str(m.ssh), "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR",
                        "-o", "PubkeyAuthentication=no", "-o", "NumberOfPasswordPrompts=1", "-o", "ConnectTimeout=60", "root@127.0.0.1", script],
                       env=env, capture_output=True, text=True, timeout=600, stdin=subprocess.DEVNULL)
    return r.returncode, r.stdout, r.stderr


def expect(ok, text):
    if not ok:
        raise Failed(text)
    say("ok    " + text)


def test(m, wait):
    if m.kind != "pc":
        m.settings(ADMIN_PASSWORD=CARD_PASSWORD)
    m.start()
    web = Web(m.port)
    m.until("the web page answers", wait, web.alive)
    expect(web.code("GET", "/api/status") == 401, "strangers see nothing before the owner allows it")
    if m.kind == "pc":
        found = m.until("the console shows the address and a first password", 180,
                        lambda: re.search(r"First password: ([a-z2-9]{4}-[a-z2-9]{4}-[a-z2-9]{4})", m.log), enter=True)
        password = found.group(1)
    else:
        password = CARD_PASSWORD
    expect(web.code("POST", "/api/login", {"password": "linsder"}) == 401, "there is no built-in password")
    web.call("POST", "/api/login", {"password": password})
    st = web.call("GET", "/api/status")
    say(f"      version {st['version']}, {st['sys'].get('cpu_model') or '?'}, {st['sys'].get('mem_total_mb', '?')} MB")
    expect(st["sys"]["data_persistent"], "a data partition was made on the stick")
    expect(not st["station"]["lat"] and not st["station"]["callsign"], "the station has no position and no callsign yet")
    web.call("PUT", "/api/config", {"station": {"lat": 51.4779, "lon": -0.0015, "grid": "IO91xl", "name": "Boot test"}, "time": {"zone": "Asia/Tokyo"}})
    web.call("POST", "/api/password", {"current": password, "new": NEW_PASSWORD, "ssh": True})

    say("      checking programs and drivers over SSH")
    probe = "PATH=/usr/local/sbin:/usr/local/bin:$PATH; for b in %s; do command -v $b >/dev/null || { echo \"$b absent\"; continue; }; timeout 60 $b --help >/dev/null 2>&1 </dev/null; echo \"$b $?\"; done; echo FW $(ls /lib/firmware/ | wc -l); echo FAILED $(rc-status --crashed 2>/dev/null | tr '\\n' ' '); echo UNAME $(uname -rm); echo SWAP $(grep -c zram /proc/swaps); echo OOM $(dmesg | grep -ci 'out of memory')" % " ".join(TOOLS)
    code, out, err = shell(m, NEW_PASSWORD, probe)
    expect(code == 0, "SSH accepts the new password " + err.strip()[:200])
    lines = dict(x.split(" ", 1) for x in out.strip().splitlines() if " " in x)
    print("        " + ", ".join(f"{k} {v}" for k, v in lines.items()), flush=True)
    for b in TOOLS:
        if lines.get(b) == "absent" and b == "satdump" and m.is32:
            say("note  no weather pictures on 32-bit PCs")
            continue
        # 126, 127: cannot start or a library is missing. 132, 135, 139: wrong processor or crash.
        expect(lines.get(b) not in ("absent", "126", "127", "132", "134", "135", "139", None), f"{b} starts")
    expect(int(lines["FW"]) > 5, "network card firmware is in place")
    expect(lines["SWAP"] == "1", "compressed swap is on")
    m.off(web)

    m.start()
    web = Web(m.port)
    m.until("the web page answers after switching off and on", wait, web.alive)
    expect(web.code("POST", "/api/login", {"password": password}) == 401, "the first password no longer works")
    web.call("POST", "/api/login", {"password": NEW_PASSWORD})
    st = web.call("GET", "/api/status")
    expect(abs(st["station"]["lat"] - 51.4779) < 1e-6 and st["station"]["name"] == "Boot test", "position and name were kept")
    code, _, err = shell(m, NEW_PASSWORD, "true")
    expect(code == 0, "SSH still accepts the new password " + err.strip()[:200])
    if m.kind == "pc":
        expect("First password" not in m.log, "the first password is no longer shown")


if __name__ == "__main__":
    T0 = time.monotonic()
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("image")
    p.add_argument("--uefi", action="store_true", help="PCs: start with UEFI instead of BIOS")
    p.add_argument("--uboot", action="store_true", help="ARM boards: start with U-Boot instead of UEFI")
    p.add_argument("--slow", action="store_true", help="emulate the processor instead of using KVM")
    p.add_argument("--port", type=int, default=18080)
    p.add_argument("--wait", type=int, default=600, help="seconds to wait for the web page")
    args = p.parse_args()
    work = tempfile.mkdtemp(prefix="linsder-boot-")
    machine = None
    try:
        machine = Machine(args, work)
        test(machine, args.wait)
        say("ALL PASSED")
    except (Failed, OSError, subprocess.SubprocessError, KeyError, ValueError) as e:
        say(f"FAIL  {type(e).__name__}: {e}")
        if machine:
            text = re.sub(r"First password: \S+", "First password: (hidden)", machine.log)
            print("---- last lines of the console ----\n" + text[-5000:], flush=True)
        sys.exit(1)
    finally:
        if machine:
            machine.kill()
        shutil.rmtree(work, ignore_errors=True)
