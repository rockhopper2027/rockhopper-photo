#!/usr/bin/env -S python3 -B
"""Exercise a cold 10,000-file import through the desktop on Xvfb :96."""

import argparse
import ctypes as C
from contextlib import closing, suppress
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import statistics
import subprocess
import tempfile
import time

from fixtures import PALETTE, manifest, prepare

DISPLAY = ":96"
CC0_RAW_SHA256 = "250784580ea527442c09004417bb0eead484f2bf3ee8f9121a776ac65bb50d0f"
FIRST = (383, 314)
FIRST_SCREEN = [(x, y) for y in (314, 510, 705) for x in (383, 600, 820, 1038, 1255)]
PAGE_LABEL = [(x, y) for x in range(1190, 1226, 2) for y in range(159, 172, 2)]
SCROLL_PIXELS = [(370, y) for y in range(254, 791, 6)]


def wait_for(check, seconds=12):
    start = time.monotonic()
    while time.monotonic() - start < seconds:
        if check():
            return time.monotonic()
        time.sleep(0.006)
    raise RuntimeError(f"Observation not reached within {seconds}s")


def color_near(pixel, rgb, tolerance=15):
    channels = (pixel >> 16 & 255, pixel >> 8 & 255, pixel & 255)
    return max(abs(a-b) for a, b in zip(channels, rgb)) <= tolerance


class Display:
    def __init__(self):
        xlib = C.CDLL("libX11.so.6")
        xtest = C.CDLL("libXtst.so.6")
        pointer, integer, uint, long = C.c_void_p, C.c_int, C.c_uint, C.c_ulong

        def bind(lib, name, args, result):
            f = getattr(lib, name)
            f.argtypes, f.restype = args, result
            return f

        self.handle = bind(xlib, "XOpenDisplay", [C.c_char_p], pointer)(DISPLAY.encode())
        if not self.handle:
            raise RuntimeError(f"Cannot open {DISPLAY}")
        self.root = bind(xlib, "XDefaultRootWindow", [pointer], long)(self.handle)
        self.image = bind(xlib, "XGetImage",
                          [pointer, long, integer, integer, uint, uint, long, integer], pointer)
        self.pixel = bind(xlib, "XGetPixel", [pointer, integer, integer], long)
        self.destroy = bind(xlib, "XDestroyImage", [pointer], integer)
        self.flush = bind(xlib, "XFlush", [pointer], integer)
        self.close = bind(xlib, "XCloseDisplay", [pointer], integer)
        self.focus = bind(xlib, "XSetInputFocus", [pointer, long, integer, long], integer)
        self.motion = bind(xtest, "XTestFakeMotionEvent", [pointer, integer, integer, integer, long], integer)
        self.button = bind(xtest, "XTestFakeButtonEvent", [pointer, uint, integer, long], integer)

    def sample(self, points):
        x0 = min(x for x, _ in points)
        y0 = min(y for _, y in points)
        width = max(x for x, _ in points) - x0 + 1
        height = max(y for _, y in points) - y0 + 1
        pixmap = self.image(self.handle, self.root, x0, y0, width, height, 2**64-1, 2)
        if not pixmap:
            raise RuntimeError("X11 image readback failed")
        try:
            return tuple(self.pixel(pixmap, x-x0, y-y0) & 0xffffff for x, y in points)
        finally:
            self.destroy(pixmap)

    def click(self, x, y):
        self.motion(self.handle, -1, x, y, 0)
        self.wheel(1)

    def wheel(self, button):
        self.button(self.handle, button, 1, 0)
        self.button(self.handle, button, 0, 0)
        self.flush(self.handle)

    def position_scroll(self):
        self.motion(self.handle, -1, 700, 530, 0)
        self.flush(self.handle)

    def front(self, env):
        text = subprocess.check_output(["xwininfo", "-root", "-tree"], env=env, text=True)
        windows = [line.split()[0] for line in text.splitlines() if '"Auto Photo":' in line]
        if len(windows) != 1:
            raise RuntimeError("Expected one Auto Photo window")
        self.focus(self.handle, int(windows[0], 16), 1, 0)
        self.flush(self.handle)


def inspect_index(db, sql, arguments=()):
    """Read the app's SQLite output without modifying it."""
    with closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True, timeout=0.2)) as con:
        return con.execute(sql, arguments).fetchall()


def count(db):
    if db.exists():
        try:
            return inspect_index(db, "SELECT count(*) FROM catalog_photos")[0][0]
        except sqlite3.OperationalError:
            pass
    return 0


def verify_index(db, original):
    entries = inspect_index(db, """
        SELECT name, revision, format, width, height, available, problem, path
        FROM catalog_photos ORDER BY name
    """)
    if len(entries) != 10000 or {row[0]: row[1] for row in entries} != original:
        raise RuntimeError("Client index count or source revisions disagree with the input manifest")
    formats = {}
    for name, _, kind, width, height, online, problem, path in entries:
        if not (online and not problem and Path(path).name == name):
            raise RuntimeError(f"Unavailable or invalid media record {name}: {problem}")
        geometry = "landscape" if width > height else "portrait"
        label = f"{kind.lower()}_{geometry}"
        formats[label] = formats.get(label, 0) + 1
    expected = {"jpeg_landscape": 5000, "jpeg_portrait": 4999, "arw_landscape": 1}
    if formats != expected:
        raise RuntimeError(f"Unexpected formats or orientations {formats}")
    total, revisions = inspect_index(db, "SELECT count(*),count(DISTINCT revision) FROM catalog_photos")[0]
    return {"count": total, "unique_revisions": revisions, "formats": formats}


def cache_manifest(work):
    paths = list((work / "library" / "cache").rglob("*.preview"))
    entries = {}
    for path in paths:
        info = path.stat()
        entries[path.name] = (info.st_size, info.st_ino)
    return entries


def cache_summary(entries):
    return {"files": len(entries), "file_bytes": sum(size for size, _ in entries.values())}


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def advise_cold(folder):
    # Limit cache eviction to generated inputs in the test directory.
    for path in folder.iterdir():
        with path.open("rb") as stream:
            os.fsync(stream.fileno())
            os.posix_fadvise(stream.fileno(), 0, 0, os.POSIX_FADV_DONTNEED)


def raw_preview_ready(work):
    for file in (work / "library" / "cache").rglob("*.preview"):
        with file.open("rb") as stream:
            if json.loads(stream.readline()).get("Source") == "ARW embedded JPEG":
                return True
    return False


def stop(proc):
    proc.terminate()
    try:
        proc.wait(timeout=10)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--raw", type=Path, required=True, help="path to the authorized CC0 a7m3.ARW sample")
    parser.add_argument("--xvfb", default=shutil.which("Xvfb") or "/tmp/autophoto-display/usr/bin/Xvfb")
    parser.add_argument("--repo", type=Path, default=Path(__file__).resolve().parents[2])
    args = parser.parse_args()
    raw_hash = digest(args.raw)
    if raw_hash != CC0_RAW_SHA256:
        parser.error("--raw must be the identified CC0 Sony a7m3.ARW sample")
    work = Path(tempfile.mkdtemp(prefix="autophoto-unique-"))
    print(work, flush=True)
    snapshot = work / "snapshot"
    snapshot.mkdir()
    for name in ("cmd", "internal"):
        shutil.copytree(args.repo / name, snapshot / name)
    for name in ("go.mod", "go.sum"):
        shutil.copyfile(args.repo / name, snapshot / name)
    files = sorted(p for root in [snapshot / "cmd", snapshot / "internal"] for p in root.rglob("*.go"))
    source = hashlib.sha256()
    for path in files:
        source.update(str(path.relative_to(snapshot)).encode() + b"\x00" + path.read_bytes() + b"\x00")
    executable = work / "autophoto"
    subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                    "-tags", "sqlite_fts5", "-ldflags", "-s -w", "-o", executable, "./cmd/autophoto"],
                   cwd=snapshot, check=True)
    go_build = subprocess.check_output(["go", "version", "-m", executable], text=True)
    (work / "build.txt").write_text(go_build)
    made = time.monotonic()
    folder, source_before, unique_pixels = prepare(work, args.raw)
    finding = {"fixture_prepare_s": time.monotonic()-made, "unique_jpeg_pixels": unique_pixels,
               "source_bytes": sum(p.stat().st_size for p in folder.iterdir()),
               "source_fingerprint": source.hexdigest(), "executable_bytes": executable.stat().st_size,
               "executable_sha256": digest(executable)}
    (work / "source-before.json").write_text(json.dumps(source_before, indent=2))
    env = dict(os.environ, DISPLAY=DISPLAY, GDK_BACKEND="x11", GDK_SCALE="1", MYGO_GPU="0",
               GDK_GL="disable", XDG_CONFIG_HOME=str(work / "config"),
               XDG_CACHE_HOME=str(work / "xdg-cache"), XDG_DATA_HOME=str(work / "xdg-data"))
    env.pop("WAYLAND_DISPLAY", None)
    def probe():
        return subprocess.run(["xdpyinfo"], env=env, stdout=subprocess.DEVNULL,
                              stderr=subprocess.DEVNULL).returncode == 0

    if probe() or Path("/tmp/.X11-unix/X96").exists():
        raise RuntimeError(f"{DISPLAY} is already occupied")
    with (work / "xvfb.log").open("wb") as log:
        xvfb = subprocess.Popen([args.xvfb, DISPLAY, "-screen", "0", "1440x1000x24",
                                 "-nolisten", "tcp"], env=env, stdout=log, stderr=log)
    desktop = None
    display = None
    db = work / "library" / "library.db"

    def start(import_sources):
        cmd = [executable, "-data", work / "library"]
        if import_sources:
            cmd += ["-import", folder]
        with (work / "app.log").open("ab") as log:
            return subprocess.Popen(cmd, env=env, stdout=log, stderr=log)

    def visible(page, number=15):
        expected = [PALETTE[(page*240+i) % len(PALETTE)] for i in range(number)]
        return all(color_near(p, rgb) for p, rgb in zip(display.sample(FIRST_SCREEN[:number]), expected))

    def capture(name):
        subprocess.run(["import", "-window", "root", work / name], env=env, check=True)

    try:
        wait_for(probe, 8)
        display = Display()
        if db.exists():
            raise RuntimeError("The cold import must begin without an existing database")
        advise_cold(folder)
        finding["advised_drop_of_input_file_pages"] = True
        t0 = time.monotonic()
        desktop = start(True)
        drawn, finished = None, None
        last_poll = 0
        series = []
        while drawn is None or finished is None:
            if desktop.poll() is not None or time.monotonic()-t0 > 90:
                raise RuntimeError(f"Desktop failed during import. Inspect {work / 'app.log'}")
            now = time.monotonic()
            if drawn is None and visible(0):
                drawn = now
            if finished is None and now-last_poll >= 0.04:
                last_poll = now
                observed = count(db)
                series.append([round(now-t0, 3), observed])
                if observed == 10000:
                    finished = now
            time.sleep(0.005)
        finding["cold_first_screen_s"] = drawn-t0
        finding["cold_import_10000_s"] = finished-t0
        finding["import_samples"] = series
        finding["index"] = verify_index(db, source_before)
        print("cold import", finding["cold_import_10000_s"], finding["index"], flush=True)
        # End-of-import reload can replace the earliest progress screen.
        time.sleep(0.25)
        wait_for(lambda: visible(0))
        capture("first-screen.png")
        display.front(env)
        first_cache = cache_manifest(work)
        finding["first_screen_cache"] = cache_summary(first_cache)

        scroll = []
        display.position_scroll()
        for _ in range(40):
            before = display.sample(SCROLL_PIXELS)
            t = time.monotonic()
            display.wheel(5)
            scroll.append((wait_for(lambda: display.sample(SCROLL_PIXELS) != before)-t)*1000)
        time.sleep(0.18)
        capture("scrolled.png")
        finding["scroll_down"] = {"count": len(scroll), "median_ms": statistics.median(scroll),
                                  "p95_ms": sorted(scroll)[37]}
        scroll_cache = cache_manifest(work)
        if len(scroll_cache) <= len(first_cache):
            raise RuntimeError("Scrolling distinct photos did not populate additional disk cache entries")
        finding["scrolled_cache"] = cache_summary(scroll_cache)

        pages = []
        for page in range(1, 42):
            label_before = display.sample(PAGE_LABEL)
            start_page = time.monotonic()
            display.click(1244, 167)
            pages.append((wait_for(lambda: display.sample(PAGE_LABEL) != label_before and visible(page))-start_page)*1000)
        capture("last-page.png")
        finding["paging"] = {"last_page":42, "last_page_items":160,
                            "visible_photos_checked_per_page":15,
                            "median_first_screen_ms":statistics.median(pages),
                            "p95_first_screen_ms":sorted(pages)[38]}

        # Scroll to the ARW at the bottom of the last page and confirm it appears.
        display.position_scroll()
        for _ in range(125):
            display.wheel(5)
            time.sleep(0.017)
        wait_for(lambda:raw_preview_ready(work))
        finding["raw_embedded_thumbnail_cached"] = True
        capture("last-page-bottom.png")
        source_cache = cache_manifest(work)
        if len(source_cache) <= len(scroll_cache):
            raise RuntimeError("Paging did not populate additional disk cache entries")
        finding["final_cache"] = cache_summary(source_cache)
        stop(desktop)
        # Restart from the same already-indexed workspace without indexing arguments.
        before_restart = cache_manifest(work)
        started = time.monotonic()
        desktop = start(False)
        ready = wait_for(lambda: visible(0))
        after_restart = cache_manifest(work)
        if before_restart != after_restart:
            raise RuntimeError("The cached first screen changed file inventory after restart")
        finding["cached_restart_s"] = ready-started
        finding["cached_restart_inventory_unchanged"] = True
        if verify_index(db, source_before) != finding["index"]:
            raise RuntimeError("The indexed library changed after restart")
        stop(desktop)
        desktop = None
        after = manifest(folder)
        (work / "source-after.json").write_text(json.dumps(after, indent=2))
        if after != source_before or digest(args.raw) != raw_hash:
            raise RuntimeError("Source bytes changed during the test")
        finding["unchanged_source_sha256"] = len(after)
        finding["cc0_raw_sha256"] = raw_hash
        (work / "results.json").write_text(json.dumps(finding, indent=2))
        print(json.dumps({k:v for k,v in finding.items() if k != "import_samples"}, indent=2), flush=True)
    finally:
        if desktop is not None and desktop.poll() is None:
            if display is not None:
                with suppress(OSError, subprocess.CalledProcessError):
                    capture("failure.png")
            stop(desktop)
        if display is not None:
            display.close(display.handle)
        stop(xvfb)


if __name__ == "__main__":
    main()
