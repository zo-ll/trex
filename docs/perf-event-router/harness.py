#!/usr/bin/env python3
"""Compare two trex binaries: memory, CPU, start, picker and notification costs.

Each scenario runs one trex under a pty of 120x40 cells, with a Rex server of
its own (rex server run --restore=false), and reads /proc and the Go GC trace
(GODEBUG=gctrace=1) of the trex process.
"""
import json, os, pty, re, select, shutil, signal, statistics, subprocess, sys, tempfile, termios, threading, time, fcntl, struct

TICK = os.sysconf("SC_CLK_TCK")
PAGE = os.sysconf("SC_PAGE_SIZE")
HERE = os.path.dirname(os.path.abspath(__file__))
LOAD = os.path.join(HERE, "load.sh")
GC = re.compile(rb"gc \d+ @[\d.]+s [\d.]+%: .*? (\d+)->(\d+)->(\d+) MB")
CONFIG = 'rex.bind("alt+s", "session.pick")\nrex.bind("alt+w", "pane.focus_waiting")\n'


def proc_usage(pid):
    """CPU seconds (user+system), RSS and peak RSS in KiB of a process."""
    with open(f"/proc/{pid}/stat") as f:
        st = f.read()
    fields = st[st.rindex(")") + 2:].split()
    cpu = (int(fields[11]) + int(fields[12])) / TICK
    rss = hwm = 0
    with open(f"/proc/{pid}/status") as f:
        for line in f:
            if line.startswith("VmRSS:"):
                rss = int(line.split()[1])
            elif line.startswith("VmHWM:"):
                hwm = int(line.split()[1])
    return cpu, rss, hwm


class Server:
    def __init__(self):
        self.dir = tempfile.mkdtemp(prefix="perf-rex-")
        cfg = os.path.join(self.dir, "init.lua")
        with open(cfg, "w") as f:
            f.write(CONFIG)
        self.sock = os.path.join(self.dir, "s.sock")
        env = dict(os.environ, REX_CONFIG=cfg)
        for k in ("REX_SERVER", "REX_BLOCK", "REX_SESSION"):
            env.pop(k, None)
        self.proc = subprocess.Popen(["rex", "server", "run", "--listen", self.sock, "--state-dir",
                                      os.path.join(self.dir, "state"), "--restore=false"],
                                     env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for _ in range(200):
            if os.path.exists(self.sock):
                break
            time.sleep(0.05)
        self.env = dict(env, REX_SERVER="unix://" + self.sock)

    def rex(self, *args, check=True):
        r = subprocess.run(["rex", *args], env=self.env, capture_output=True, text=True, timeout=60)
        if check and r.returncode != 0:
            raise RuntimeError(f"rex {args}: {r.stderr}")
        return r.stdout.strip()

    def call(self, method, payload, session=None):
        args = ["api", "call"] + (["-s", session] if session else []) + [method, json.dumps(payload)]
        return json.loads(self.rex(*args) or "null")

    def new(self, label, cmd=None, windows=1, panes=1):
        """A session with windows of panes; each pane runs cmd or sleep."""
        command = cmd or ["sleep", "100000"]
        block = {"block": {"flavor": "com.superlogical.terminal.shell",
                           "options": {"shell": "none", "command": command}}}
        def layout(n):
            if n == 1:
                return block
            return {"split": {"direction": "horizontal", "ratio": 0.5, "before": block, "after": layout(n - 1)}}
        wins = [{"window_label": f"w{i}", "layout": layout(panes)} for i in range(windows)]
        return self.call("session.create", {"label": label, "initial_windows": wins})["session_id"]

    def destroy(self, sid):
        self.rex("kill", sid, check=False)

    def usage(self):
        return proc_usage(self.proc.pid)

    def stop(self):
        self.proc.send_signal(signal.SIGINT)
        try:
            self.proc.wait(10)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        shutil.rmtree(self.dir, ignore_errors=True)


class Trex:
    """A trex under a pty, with its output read in a thread."""

    def __init__(self, binary, server, label, env=None):
        self.out = bytearray()
        self.lock = threading.Lock()
        self.heaps = []  # live heap after each GC, MB
        master, slave = os.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
        e = dict(server.env, TERM="xterm-256color", GODEBUG="gctrace=1", TREX_HOST="")
        e.update(env or {})
        self.start = time.monotonic()
        self.proc = subprocess.Popen([binary, "-S", server.sock, label], stdin=slave, stdout=slave,
                                     stderr=slave, env=e, start_new_session=True)
        os.close(slave)
        self.master = master
        self.done = False
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        buf = b""
        while not self.done:
            r, _, _ = select.select([self.master], [], [], 0.2)
            if not r:
                continue
            try:
                b = os.read(self.master, 65536)
            except OSError:
                return
            if not b:
                return
            now = time.monotonic()
            with self.lock:
                self.out += b
                self.events.append((now, len(self.out)))
            buf = (buf + b)[-4096:]
            for m in GC.finditer(b):
                self.heaps.append(int(m.group(3)))

    events = []

    def wait_for(self, text, since=0, timeout=20):
        """The time when text appears in the output after offset since."""
        t = text.encode() if isinstance(text, str) else text
        end = time.monotonic() + timeout
        while time.monotonic() < end:
            with self.lock:
                i = self.out.find(t, since)
            if i >= 0:
                return time.monotonic()
            time.sleep(0.002)
        return None

    def mark(self):
        with self.lock:
            return len(self.out)

    def count(self, text, since=0):
        with self.lock:
            return self.out.count(text.encode(), since)

    def keys(self, b):
        os.write(self.master, b)

    def usage(self):
        return proc_usage(self.proc.pid)

    def stop(self):
        self.done = True
        self.proc.terminate()
        try:
            self.proc.wait(5)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        os.close(self.master)


def load_cmd(seconds, period):
    mode = os.environ.get("LOAD_MODE")
    if mode:
        return ["sh", os.path.join(HERE, "load2.sh"), str(seconds), str(period), mode]
    return ["sh", LOAD, str(seconds), str(period)]


def settle_heap(t, wait=1.0):
    time.sleep(wait)
    return t.heaps[-1] if t.heaps else None


# ---- scenarios ---------------------------------------------------------------

def idle(binary, others, seconds=30):
    """trex shows one quiet session; others quiet sessions exist."""
    s = Server()
    try:
        s.new("shown", panes=2)
        for i in range(others):
            s.new(f"o{i}", windows=2, panes=2)
        t = Trex(binary, s, "shown")
        t.wait_for("shown")
        time.sleep(5)
        c0, _, _ = t.usage()
        sc0, _, _ = s.usage()
        time.sleep(seconds)
        c1, rss, hwm = t.usage()
        sc1, srss, _ = s.usage()
        heap = t.heaps[-1] if t.heaps else None
        t.stop()
        return {"cpu_s": c1 - c0, "rss_kib": rss, "hwm_kib": hwm, "heap_mb": heap,
                "server_cpu_s": sc1 - sc0, "server_rss_kib": srss}
    finally:
        s.stop()


def event_load(binary, others, seconds=30, period=0.1):
    """others sessions each change a title and an OSC 7501 status every period,
    and send an OSC 9 every 10 periods."""
    s = Server()
    try:
        s.new("shown", panes=2)
        t = Trex(binary, s, "shown")
        t.wait_for("shown")
        time.sleep(3)
        c0, _, _ = t.usage()
        sc0, _, _ = s.usage()
        m = t.mark()
        for i in range(others):
            s.new(f"o{i}", cmd=load_cmd(seconds, period), windows=1, panes=1)
        time.sleep(seconds + 2)
        c1, rss, hwm = t.usage()
        sc1, srss, _ = s.usage()
        notes = t.count("\x1b]777;notify;", m)
        heap_peak = max(t.heaps) if t.heaps else None
        time.sleep(5)
        heap_end = t.heaps[-1] if t.heaps else None
        _, rss_end, _ = t.usage()
        t.stop()
        return {"cpu_s": c1 - c0, "rss_kib": rss, "hwm_kib": hwm, "rss_after_kib": rss_end,
                "heap_peak_mb": heap_peak, "heap_end_mb": heap_end, "notifications": notes,
                "server_cpu_s": sc1 - sc0, "server_rss_kib": srss}
    finally:
        s.stop()


def start(binary, others):
    """Time from spawn to the first status line, and CPU of the first 5 s."""
    s = Server()
    try:
        s.new("shown", panes=2)
        for i in range(others):
            s.new(f"o{i}", windows=2, panes=2)
        t = Trex(binary, s, "shown")
        when = t.wait_for(" shown")
        first = (when - t.start) * 1000 if when else None
        time.sleep(5)
        cpu, rss, _ = t.usage()
        t.stop()
        return {"first_frame_ms": first, "cpu_5s": cpu, "rss_kib": rss}
    finally:
        s.stop()


def picker(binary, others):
    """Time from alt+s to the session picker, the first and the second time."""
    s = Server()
    try:
        s.new("shown", panes=2)
        for i in range(others):
            s.new(f"o{i}", windows=2, panes=2)
        t = Trex(binary, s, "shown")
        t.wait_for(" shown")
        time.sleep(3)
        out = {}
        for n in ("first_ms", "second_ms"):
            m = t.mark()
            t0 = time.monotonic()
            t.keys(b"\x1bs")
            when = t.wait_for("Sessions", m)
            out[n] = (when - t0) * 1000 if when else None
            time.sleep(0.3)
            t.keys(b"\x1b")
            time.sleep(0.5)
        t.stop()
        return out
    finally:
        s.stop()


def notify_latency(binary, samples=10):
    """Time from the printf of an OSC 9 in another session to the OSC 777 of
    trex. The pane writes the wall clock time just before its printf."""
    s = Server()
    stamps = tempfile.mkdtemp(prefix="perf-stamps-")
    try:
        s.new("shown", panes=1)
        script = ("while read n; do date +%s.%N > " + stamps + "/$n; "
                  "printf '\\033]9;n%s\\033\\\\' \"$n\"; done")
        other = s.new("other", cmd=["sh", "-c", script], windows=1, panes=1)
        t = Trex(binary, s, "shown")
        t.wait_for(" shown")
        time.sleep(2)
        lat = []
        for i in range(samples):
            m = t.mark()
            s.rex("send", "-s", other, f"{i}\n")
            when = t.wait_for(f"n{i}\x1b\\", m, timeout=5)
            got = time.time() - (time.monotonic() - when) if when else None
            try:
                with open(os.path.join(stamps, str(i))) as f:
                    sent = float(f.read())
            except OSError:
                sent = None
            lat.append((got - sent) * 1000 if got and sent else None)
            time.sleep(6.5)  # stay under 5 in 30 s
        t.stop()
        return {"latency_ms": lat}
    finally:
        s.stop()
        shutil.rmtree(stamps, ignore_errors=True)


def churn(binary, cycles=300, alive=8):
    """Sessions come and go: each runs a program that reports a status. The
    live heap and RSS of trex at the start, the middle and the end."""
    s = Server()
    try:
        s.new("shown", panes=2)
        t = Trex(binary, s, "shown")
        t.wait_for(" shown")
        time.sleep(3)
        marks = {"start": (t.usage()[1], t.heaps[-1] if t.heaps else None)}
        live = []
        cmd = ["sh", "-c", "printf '\\033]7501;id=a:state=working\\033\\\\'; printf '\\033]0;agent\\007'; sleep 100000"]
        for i in range(cycles):
            live.append(s.new(f"c{i}", cmd=cmd, windows=1, panes=2))
            if len(live) > alive:
                s.destroy(live.pop(0))
            if i == cycles // 2:
                time.sleep(2)
                marks["middle"] = (t.usage()[1], t.heaps[-1] if t.heaps else None)
        for sid in live:
            s.destroy(sid)
        time.sleep(5)
        marks["end"] = (t.usage()[1], t.heaps[-1] if t.heaps else None)
        cpu = t.usage()[0]
        t.stop()
        return {"rss_kib": {k: v[0] for k, v in marks.items()},
                "heap_mb": {k: v[1] for k, v in marks.items()}, "cpu_s": cpu}
    finally:
        s.stop()


SCENARIOS = {"idle": idle, "event_load": event_load, "start": start, "picker": picker,
             "notify_latency": notify_latency, "churn": churn}

if __name__ == "__main__":
    name, binary = sys.argv[1], sys.argv[2]
    args = [float(a) if "." in a else int(a) for a in sys.argv[3:]]
    print(json.dumps(SCENARIOS[name](binary, *args)))
