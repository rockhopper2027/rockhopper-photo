"""Run on the current Linux desktop. No global keyboard or pointer injection."""
import argparse
from contextlib import contextmanager, nullcontext
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
TOOLS = Path.home() / ".local/share/auto-photo-qa"
CLI = Path.home() / ".local/bin/mygo-automation"


@contextmanager
def running(*args, **kwargs):
    proc = subprocess.Popen(args, **kwargs)
    try:
        yield proc
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def wait_for(proc, check, description):
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            raise RuntimeError(f"{proc.args[0]} 已退出 ({proc.returncode})")
        if result := check():
            return result
        time.sleep(0.1)
    raise TimeoutError(f"等待超时：{description}")


def mygo(proc, socket, live):
    session = f"auto-photo-{proc.pid}"

    def ctl(*args):
        return subprocess.check_output(
            [CLI, *args, "--session", session], text=True, timeout=20
        )

    def wait(text):
        ctl("wait", "--text", text, "--timeout", "15000")

    wait_for(proc, socket.is_socket, "MyGo 自动化接口")
    ctl("open", "--socket", socket)
    try:
        wait("city3.jpg")
        if live:
            print("另开终端执行以下命令。关闭测试窗口后会清理临时图库。\n"
                  f"{CLI} snapshot -i --session {session}", flush=True)
            if proc.wait() != 0:
                raise RuntimeError("测试窗口异常退出")
            return

        nodes = json.loads(ctl("snapshot", "--json"))["nodes"]
        buttons = [node for node in nodes if node["role"] == "button"
                   and node.get("label") == "本地初筛"]
        if len(buttons) != 1:
            raise RuntimeError(f"预期一个本地初筛按钮，实际找到 {len(buttons)} 个")
        ctl("press", f"id={buttons[0]['id']}")
        wait("按最终名单试色 · 0 张")
        ctl("key", "p")
        wait("按最终名单试色 · 1 张")
        evidence = ROOT / "dist/desktop-qa"
        evidence.mkdir(parents=True, exist_ok=True)
        print(ctl("screenshot", evidence / "picked.png").strip())
        ctl("key", "CmdOrCtrl+Z")
        wait("按最终名单试色 · 0 张")
        print("MyGo 通过 · 3 张样片 → 本地初筛 → P 必选 → Ctrl+Z 撤销")
    finally:
        ctl("close")


@contextmanager
def wayland_helper():
    daemon = TOOLS / "ponytail/usr/libexec/gnome-ponytail-daemon"
    if os.environ.get("XDG_SESSION_TYPE") == "wayland" and daemon.exists():
        import dbus
        bus = dbus.SessionBus()

        def ready():
            return bus.name_has_owner("org.gnome.Ponytail")

        if not ready():
            with running(daemon) as proc:
                wait_for(proc, ready, "Ponytail")
                yield
            return
    yield


def dogtail(proc):
    from dogtail import tree
    from dogtail.config import config
    from gi.repository import GLib

    config.action_delay = 0.1

    def find_app():
        for app in tree.root.children:
            try:
                if app.get_process_id() == proc.pid:
                    return app
            except GLib.Error:  # Another window may disappear during enumeration.
                continue

    app = wait_for(proc, find_app, f"AT-SPI PID {proc.pid}")

    def press(label):
        button = app.child(name=label, role_name="button")
        if not button.do_action(0):
            raise RuntimeError(f"无法操作 {label}")

    app.child(name="city1.jpg")
    press("设置")
    app.child(name="模型连接")
    press("照片库")
    app.child(name="本地初筛", role_name="button")
    print(f"Dogtail 通过 · PID {proc.pid} · city1.jpg → 设置 → 模型连接 → 照片库")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["mygo", "dogtail", "live"])
    mode = parser.parse_args().mode
    if not (os.environ.get("WAYLAND_DISPLAY") or os.environ.get("DISPLAY")):
        parser.error("请在已登录的图形桌面会话中运行")
    os.umask(0o077)
    os.environ["NO_AT_BRIDGE"] = "0"
    os.environ.pop("MYGO_AUTOMATION", None)
    if os.environ.get("XDG_SESSION_TYPE") == "wayland":
        os.environ["GDK_BACKEND"] = "wayland"

    with tempfile.TemporaryDirectory(prefix="auto-photo-qa-") as tmp:
        work = Path(tmp)
        app = work / "auto-photo"
        if mode == "dogtail" and os.environ.get("AUTOPHOTO_QA_APP"):
            app = Path(os.environ["AUTOPHOTO_QA_APP"]).resolve(strict=True)
        else:
            tags = "sqlite_fts5" if mode == "dogtail" else "sqlite_fts5,e2e"
            subprocess.run(["go", "build", "-mod=readonly", "-tags", tags,
                            "-o", app, "./cmd/autophoto"], cwd=ROOT, check=True)
        photos = work / "samples"
        photos.mkdir()
        for n in range(1, 4):
            shutil.copyfile(ROOT / f"docs/samples/city{n}.jpg", photos / f"city{n}.jpg")
        args = [app, "-data", work / "library", "-import", photos]
        socket = work / "app.sock"
        env = os.environ.copy()
        if mode != "dogtail":
            env["MYGO_AUTOMATION"] = str(socket)
        helper = wayland_helper() if mode != "mygo" else nullcontext()
        with helper, running(*args, env=env) as proc:
            print(f"Auto Photo · {mode} · PID {proc.pid} · {app}", flush=True)
            if mode == "dogtail":
                dogtail(proc)
            else:
                mygo(proc, socket, mode == "live")


if __name__ == "__main__":
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    try:
        main()
    except KeyboardInterrupt:
        raise SystemExit(130) from None
