"""Build compact, visually distinct JPEGs for the cold-import desktop QA."""

import hashlib
import shutil
import struct
import subprocess
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

PALETTE = ((210, 35, 65), (35, 190, 65), (32, 101, 229), (238, 150, 0),
           (70, 176, 185), (156, 84, 187), (211, 78, 135))


def exif_segment():
    """Use the same capture time in all JPEGs, after the 2018 CC0 sample."""
    date = b"2026:01:01 12:00:00\x00"
    header = b"II" + struct.pack("<HI", 42, 8)
    root = struct.pack("<HHHII", 1, 0x8769, 4, 1, 26) + struct.pack("<I", 0)
    exif = struct.pack("<HHHII", 1, 0x9003, 2, len(date), 44) + struct.pack("<I", 0)
    app = b"Exif\x00\x00" + header + root + exif + date
    return b"\xff\xe1" + struct.pack(">H", len(app) + 2) + app


def encoded_series(work, orientation, count):
    w, h = (320, 240) if orientation == 0 else (240, 320)
    prefix = work / ("landscape" if orientation == 0 else "portrait")
    pattern = str(prefix) + "-%05d.jpg"
    cmd = ["ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error", "-y",
           "-f", "rawvideo", "-pixel_format", "rgb24", "-video_size", f"{w}x{h}",
           "-framerate", "30", "-i", "pipe:0", "-c:v", "mjpeg", "-threads", "1",
           "-q:v", "5", "-start_number", "0", pattern]
    with subprocess.Popen(cmd, stdin=subprocess.PIPE) as encoder:
        for i in range(count):
            serial = 2*i + orientation
            image = bytearray(bytes(PALETTE[serial % len(PALETTE)]) * (w*h))
            # Encode all fourteen index bits as big high-contrast blocks in pixels.
            # Leave the center a constant color so the desktop can detect photos.
            for bit in range(14):
                value = 236 if serial & (1 << bit) else 14
                block = bytes([value]) * 30
                x, y = 12 + (bit % 7)*18, 12 + (bit // 7)*16
                for line in range(y, y+12):
                    offset = (line*w+x)*3
                    image[offset:offset+30] = block
            encoder.stdin.write(image)
        encoder.stdin.close()
        if encoder.wait() != 0:
            raise RuntimeError("JPEG encoding failed")
    verification = subprocess.check_output([
        "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
        "-start_number", "0", "-i", pattern, "-pix_fmt", "rgb24", "-threads", "1",
        "-f", "framemd5", "pipe:1"
    ], text=True)
    hashes = [line.split(",")[-1].strip() for line in verification.splitlines()
              if line and not line.startswith("#")]
    if len(hashes) != count or len(set(hashes)) != count:
        raise RuntimeError(f"JPEG pixel verification failed for {prefix}")
    for i in range(count):
        source = Path(f"{prefix}-{i:05d}.jpg")
        data = source.read_bytes()
        if data[:2] != b"\xff\xd8":
            raise RuntimeError(f"Invalid JPEG SOI from {source}")
        final = work / "photos" / f"image-{2*i+orientation:05d}.jpg"
        final.write_bytes(data[:2] + exif_segment() + data[2:])
        source.unlink()
    return hashes


def manifest(folder):
    result = {}
    for path in sorted(folder.iterdir()):
        with path.open("rb") as stream:
            result[path.name] = hashlib.file_digest(stream, "sha256").hexdigest()
    return result


def prepare(work, raw):
    if not raw.is_file():
        raise FileNotFoundError(raw)
    folder = work / "photos"
    folder.mkdir()
    with ThreadPoolExecutor(max_workers=2) as pool:
        jpeg_left = pool.submit(encoded_series, work, 0, 5000)
        jpeg_right = pool.submit(encoded_series, work, 1, 4999)
        left, right = jpeg_left.result(), jpeg_right.result()
    unique_pixels = len(set(left + right))
    if unique_pixels != 9999:
        raise RuntimeError(f"Wanted 9999 unique JPEG rasters, got {unique_pixels}")
    copied = folder / "public.ARW"
    shutil.copyfile(raw, copied)
    copied.chmod(0o400)
    (work / "jpeg-pixels.txt").write_text(
        "".join(f"image-{2*i:05d}.jpg {h}\n" for i, h in enumerate(left)) +
        "".join(f"image-{2*i+1:05d}.jpg {h}\n" for i, h in enumerate(right)))
    original = manifest(folder)
    if len(set(original.values())) != 10000:
        raise RuntimeError("Source byte hashes are not all distinct")
    return folder, original, unique_pixels
