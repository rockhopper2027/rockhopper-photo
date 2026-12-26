from pathlib import Path
import ctypes as C
import json
import math
import os
import statistics as ST
import subprocess as SP
import sys
import time

BASE = Path(__file__).parent
ENV = dict(os.environ, DISPLAY=":93", GDK_BACKEND="x11", MYGO_GPU="0", GDK_SCALE="1",
           XDG_CONFIG_HOME=str(BASE / "config"), XDG_CACHE_HOME=str(BASE / "xdg-cache"),
           XDG_DATA_HOME=str(BASE / "xdg-data"))
ENV.pop("WAYLAND_DISPLAY", None)
os.environ["DISPLAY"] = ":93"

x = C.CDLL("libX11.so.6")
t = C.CDLL("libXtst.so.6")
P, I, U, L = C.c_void_p, C.c_int, C.c_uint, C.c_ulong

def bind(lib, name, args, ret):
    f = getattr(lib, name)
    f.argtypes, f.restype = args, ret
    return f

opendisplay = bind(x,"XOpenDisplay",[C.c_char_p],P)
display = opendisplay(b":93")
assert display
root = bind(x,"XDefaultRootWindow",[P],L)(display)
get_image = bind(x,"XGetImage",[P,L,I,I,U,U,L,I],P)
get_pixel = bind(x,"XGetPixel",[P,I,I],L)
destroy = bind(x,"XDestroyImage",[P],I)
flush = bind(x,"XFlush",[P],I)
sync = bind(x,"XSync",[P,I],I)
keysym = bind(x,"XStringToKeysym",[C.c_char_p],L)
keycode = bind(x,"XKeysymToKeycode",[P,L],C.c_ubyte)
focus = bind(x,"XSetInputFocus",[P,L,I,L],I)
motion = bind(t,"XTestFakeMotionEvent",[P,I,I,I,L],I)
button = bind(t,"XTestFakeButtonEvent",[P,U,I,L],I)
keyevent = bind(t,"XTestFakeKeyEvent",[P,U,I,L],I)
RED, GREEN = 0xd52242, 0x22bf42

def sample(points):
    x0, y0 = min(p[0] for p in points), min(p[1] for p in points)
    w, h = max(p[0] for p in points)-x0+1, max(p[1] for p in points)-y0+1
    img = get_image(display, root, x0, y0, w, h, (1<<64)-1, 2)
    assert img
    try:
        return tuple(get_pixel(img, xx-x0, yy-y0)&0xffffff for xx,yy in points)
    finally:
        destroy(img)

def similar(p, q, tolerance=9):
    return max(abs((p>>shift & 255)-(q>>shift & 255)) for shift in [0,8,16])<=tolerance

def click(xx, yy, count=1):
    motion(display,-1,xx,yy,0)
    for n in range(count):
        button(display,1,1,0)
        button(display,1,0,0)
        flush(display)
        if n+1<count:
            time.sleep(0.025)

def press(key):
    code=keycode(display,keysym(key.encode()))
    keyevent(display,code,1,0)
    keyevent(display,code,0,0)
    flush(display)

def wheel(direction):
    button(display,direction,1,0)
    button(display,direction,0,0)
    flush(display)

def wait_for(check, timeout=5, delay=.002):
    start=time.monotonic()
    while time.monotonic()-start<timeout:
        if check():
            return time.monotonic()
        time.sleep(delay)
    raise RuntimeError(f"Timed out at {time.monotonic()-start:.2f}s")

def start_app():
    log = open(BASE/"measured-app.log","ab")
    start=time.monotonic()
    proc = SP.Popen([str(BASE/"autophoto"),"-data",str(BASE/"library")],env=ENV,stdout=log,stderr=log)
    log.close()
    return proc,start

def stop_app(proc):
    proc.terminate()
    proc.wait(timeout=4)
    sync(display,0)
    time.sleep(.05)

def memory(proc):
    path=Path(f"/proc/{proc.pid}/status")
    values=dict(line.split(":",1) for line in path.read_text().splitlines())
    return {k:int(values[k].split()[0]) for k in ("VmRSS","VmHWM","RssAnon","RssFile")}

def font_memory(proc):
    path=Path(f"/proc/{proc.pid}/smaps_rollup")
    text=path.read_text()
    return {k:int(line.split()[1]) for line in text.splitlines() if (k:=line.split(':')[0]) in ('Pss','Pss_Anon','Pss_File','Pss_Shmem')}

def set_focus():
    r=SP.check_output(["xwininfo","-root","-tree"],env=ENV,text=True)
    wins=[line.split()[0] for line in r.splitlines() if '"Auto Photo":' in line]
    assert len(wins)==1, wins
    focus(display,int(wins[0],16),1,0)
    sync(display,0)

POINTS=[(xx,yy) for yy in [314,510,705] for xx in [383,600,820,1038,1255]]
VIEW=[(720,480)]
SCROLL_POINTS=[(368,y) for y in range(252,795,6)]
PHOTO_FIRST=(383,314)

def draw_matches(ref):
    return all(similar(p,q,0) for p,q in zip(sample(POINTS),ref))

def elapsed(fn, check):
    start=time.monotonic()
    fn()
    return (wait_for(check)-start)*1000

def summarize(samples):
    sorted_samples=sorted(samples)
    return dict(n=len(samples),min=sorted_samples[0],p50=ST.median(sorted_samples),
                p95=sorted_samples[math.ceil(.95*len(sorted_samples))-1],max=sorted_samples[-1])

def interactions(loops):
    proc,_=start_app()
    try:
        wait_for(lambda: similar(sample([PHOTO_FIRST])[0],RED))
        set_focus()
        time.sleep(.4)
        ref=sample(POINTS)
        results={"reference_hex":[hex(p) for p in ref]}
        print("FIRST SCREEN",results,flush=True)
        firstscreen=[]
        for i in range(loops):
            click(1218,102)
            wait_for(lambda: not similar(sample([PHOTO_FIRST])[0],RED))
            firstscreen.append(elapsed(lambda:click(300,102), lambda:draw_matches(ref)))
        results["cached_first_screen_ms"]=firstscreen
        click(*PHOTO_FIRST,2)
        wait_for(lambda:similar(sample(VIEW)[0],RED))
        press("Right")
        wait_for(lambda:similar(sample(VIEW)[0],GREEN))
        press("Left")
        wait_for(lambda:similar(sample(VIEW)[0],RED))
        flip=[]
        for i in range(loops):
            target=GREEN if i%2==0 else RED
            flip.append(elapsed(lambda: press("Right" if i%2==0 else "Left"),
                               lambda: similar(sample(VIEW)[0],target)))
        results["cached_flip_ms"]=flip
        press("Escape")
        wait_for(lambda:draw_matches(ref))
        motion(display,-1,700,530,0)
        flush(display)
        scroll=[]
        for i in range(loops):
            refscroll=sample(SCROLL_POINTS)
            try:
                delay=elapsed(lambda:wheel(5 if i%12<6 else 4),
                              lambda:sample(SCROLL_POINTS)!=refscroll)
                scroll.append(delay)
            except RuntimeError:
                print("scroll wheel hit limit or change not seen",i,flush=True)
        results["wheel_response_ms"]=scroll
        wheel(4)
        time.sleep(.2)
        frames=[]
        t0=time.monotonic()
        next_frame=t0
        next_wheel=t0
        last=sample(SCROLL_POINTS)
        sent=0
        while time.monotonic()-t0<3:
            now=time.monotonic()
            if now>=next_wheel:
                wheel(5)
                sent+=1
                next_wheel+=1/60
            if now>=next_frame:
                frame=sample(SCROLL_POINTS)
                if frame!=last:
                    frames.append((time.monotonic()-t0)*1000)
                    last=frame
                next_frame+=1/120
            time.sleep(.001)
        results["continuous_scroll"]={"input_events":sent,"changed_samples_ms":frames,"duration_s":3,
                                      "changed_interval_ms":[b-a for a,b in zip(frames,frames[1:])]}
        results["browse_status_kib"]=memory(proc)
        print({k:summarize(v) for k,v in results.items() if k.endswith("_ms")},flush=True)
        return results
    finally:
        stop_app(proc)

def evict_owned_pages():
    paths=[BASE/"autophoto", BASE/"library"/"library.db"]
    paths.extend((BASE/"library"/"cache").rglob("*.preview"))
    for path in paths:
        with path.open("rb") as f:
            os.posix_fadvise(f.fileno(),0,0,os.POSIX_FADV_DONTNEED)

def startups(loops,ref,cold=False):
    results=[]
    for i in range(loops):
        if cold:
            evict_owned_pages()
        proc,created=start_app()
        try:
            ready=wait_for(lambda:draw_matches(ref),timeout=8)
            results.append((ready-created)*1000)
        finally: stop_app(proc)
        if (i+1)%20==0:
            print("STARTUP",i+1,summarize(results),flush=True)
    return results

def pagination(loops,ref):
    proc,_=start_app()
    try:
        wait_for(lambda: draw_matches(ref))
        set_focus()
        label=[(x,y) for x in range(1195,1225,2) for y in range(159,171,2)]
        name=[(x,y) for x in range(285,360,3) for y in range(383,391,2)]
        def page_visible(label_before,name_before):
            return (sample(label)!=label_before and sample(name)!=name_before
                    and similar(sample([PHOTO_FIRST])[0],RED))
        for page in range(1,42):
            label_before,name_before=sample(label),sample(name)
            click(1244,167)
            wait_for(lambda:page_visible(label_before,name_before))
        SP.run(["import","-window","root",str(BASE/"final-page.png")],env=ENV,check=True)
        label_before,name_before=sample(label),sample(name)
        click(1175,167)
        wait_for(lambda:page_visible(label_before,name_before))
        samples=[]
        for i in range(loops):
            label_before=sample(label)
            name_before=sample(name)
            samples.append(elapsed(lambda:click(1244 if i%2==0 else 1175,167),
                lambda:page_visible(label_before,name_before)))
        print("PAGINATION",summarize(samples),flush=True)
        return samples
    finally: stop_app(proc)

def idle(ref):
    proc,_=start_app()
    try:
        ready=wait_for(lambda: draw_matches(ref))
        time.sleep(max(0,ready+60-time.monotonic()))
        values=[memory(proc) for _ in range(1)]
        details=font_memory(proc)
        for i in range(99):
            time.sleep(.10)
            values.append(memory(proc))
        return {"values_kib":values,"smaps_rollup_kib":details,"idle_seconds_before_first_sample":60}
    finally: stop_app(proc)

if __name__=="__main__":
    action=sys.argv[1]
    n=int(sys.argv[2]) if len(sys.argv)>2 else 100
    if action=="interactions":
        result=interactions(n)
    else:
        ref=tuple(int(p,16) for p in json.loads((BASE/"interactions.json").read_text())["reference_hex"])
        if action in ("startup","startup-cold"):
            result=startups(n,ref,action=="startup-cold")
        elif action=="pagination":
            result=pagination(n,ref)
        else:
            result=idle(ref)
    (BASE/f"{action}.json").write_text(json.dumps(result,indent=2))
