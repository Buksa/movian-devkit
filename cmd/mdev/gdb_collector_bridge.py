# Movian DevKit MIT-licensed GDB-side bridge. This script intentionally needs
# GDB's embedded Python API; the host launcher and CLI are implemented in Go.
# Event format interoperates with the frozen Movian C lifecycle tools at
# 6a1b1f773c3a7f7aa2cc7a54794553d35ba0812d. No host Python fallback.
import gdb
import json
import os
import re
import signal
import stat
import time

_PROTOCOL = "movian-devkit-gdb-collector-v1"
_REQUIRED = {"main_init", "app_shutdown", "shutdown_eject", "arch_exit"}
_EJECT = {"app_shutdown", "shutdown_eject", "arch_exit"}
_CAPS = {
    "prop-subscribe": 64, "callout": 64, "es-resource": 80,
    "thread-create": 80, "glw": 120, "service": 80,
}


_EVENT_BYTES = 16 << 20
_EVENT_RESERVE = 64 << 10  # room for loss markers, inferior-exited and collector-final
_THREAD_EVENT_CAP = 512
# The pinned C core's Linux traphandler handles these signals and calls _exit(8).
# A matching observed delivery is evidence of the cause, not a kernel signal exit.
_FATAL_TRAP_SIGNALS = {"SIGABRT", "SIGBUS", "SIGFPE", "SIGILL", "SIGSEGV"}
_FATAL_TRAP_EXIT = 8
_TERMINATION_LINE = re.compile(r"^Program terminated with signal (SIG[A-Z0-9]+),", re.MULTILINE)


def _text(value, limit=160):
    if value is None:
        return None
    return str(value)[:limit]


def _thread(thread=None):
    result = {"gdbId": None, "name": None, "osTid": None}
    try:
        thread = thread or gdb.selected_thread()
        if thread is not None:
            pid, lwp, tid = thread.ptid
            result.update(gdbId=thread.global_num, name=_text(thread.name),
                          osTid=lwp or tid or pid or None)
    except Exception:
        pass
    return result


def _frames():
    frames = []
    try:
        frame = gdb.newest_frame()
        for _ in range(6):
            if frame is None:
                break
            loc = frame.find_sal()
            frames.append({
                "function": _text(frame.name()),
                "file": _text(loc.symtab.filename, 256) if loc.symtab else None,
                "line": loc.line if loc.symtab else None,
                "address": int(frame.pc()),
            })
            frame = frame.older()
    except Exception:
        pass
    return frames


def _value(value):
    if value.is_optimized_out:
        return "<optimized-out>"
    t = value.type.strip_typedefs()
    if t.code in (gdb.TYPE_CODE_INT, gdb.TYPE_CODE_BOOL, gdb.TYPE_CODE_ENUM):
        return int(value)
    if t.code == gdb.TYPE_CODE_PTR:
        # Preserve identities for the resource analyzer. A bounded string is
        # useful for named thread/object parameters, but never call inferior code.
        if int(value) and str(t.target().strip_typedefs()) in ("char", "const char"):
            try:
                return value.string(length=128, errors="replace").split("\0", 1)[0]
            except Exception:
                pass
        return hex(int(value))
    return _text(value.format_string(raw=True))


def _arguments():
    args = {}
    try:
        frame = gdb.newest_frame()
        block = frame.block()
        while block is not None and block.function is None:
            block = block.superblock
        if block is not None:
            for symbol in block:
                if len(args) >= 6:
                    break
                if not symbol.is_argument:
                    continue
                name = _text(symbol.name) or "arg%d" % len(args)
                try:
                    args[name] = _value(frame.read_var(symbol))
                except Exception:
                    args[name] = "<unavailable>"
    except Exception:
        pass
    return args


def _start_ticks(pid):
    with open("/proc/%d/stat" % pid, "r", encoding="utf-8", errors="replace") as inp:
        return int(inp.read().rsplit(")", 1)[1].split()[19])


def _private_open(path):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600)
    return os.fdopen(fd, "w", encoding="utf-8")


class _Collector:
    def __init__(self, state, session):
        self.state = state
        self.session = session
        self.out = _private_open(os.path.join(state, "events.jsonl"))
        self.seq = 0
        self.counts = {}
        self.suppressed = {}
        self.limited = set()
        self.errors = []
        self.probes = []
        self.unbound = []
        self.eject_stage = 0  # unobserved
        self.eject_tid = None
        self.essential = {}
        self.last_stop = None
        self.stop_serial = 0
        self.closed = False
        self.written = 0
        self.truncated = set()
        self.thread_counts = {}
        self.exit = None

    def emit(self, category, kind, symbol, extra=None):
        if self.closed:
            return
        reserved = kind in ("capture-truncated", "inferior-exited", "collector-final")
        if not reserved and "byte-limit" in self.truncated:
            return
        event = {
            "seq": self.seq + 1, "monotonicNs": time.monotonic_ns(), "sessionId": self.session,
            "category": category, "event": kind, "symbol": symbol,
            "thread": _thread(), "arguments": {}, "objects": {}, "stack": [],
        }
        event.update(extra or {})
        line = json.dumps(event, ensure_ascii=True, separators=(",", ":")) + "\n"
        limit = _EVENT_BYTES if reserved else _EVENT_BYTES - _EVENT_RESERVE
        if self.written + len(line) > limit:
            if not reserved:
                self.truncate("byte-limit", {"maxBytes": _EVENT_BYTES})
            return
        self.out.write(line)
        self.out.flush()
        # ensure_ascii=True makes each character one UTF-8 byte.
        self.written += len(line)
        self.seq += 1

    def truncate(self, reason, extra):
        if reason not in self.truncated:
            self.truncated.add(reason)
            self.emit("collector", "capture-truncated", None, {"reason": reason, **extra})

    def eject(self):
        i = self.eject_stage
        return {
            "state": ["unobserved", "not-requested", "requested", "armed", "fired"][i],
            "observed": i >= 1, "requested": i >= 2, "armed": i >= 3, "fired": i >= 4,
        }

    def track_eject(self, symbol, tid):
        if symbol == "app_shutdown" and self.eject_stage == 1:
            self.eject_stage = 2
        elif symbol == "shutdown_eject" and self.eject_stage == 2:
            self.eject_stage = 3
            self.eject_tid = tid
        elif (symbol == "arch_exit" and self.eject_stage == 3
              and self.eject_tid is not None and self.eject_tid == tid):
            self.eject_stage = 4

    def arm(self, plan):
        for p in plan["probes"]:
            symbol = p["symbol"]
            probe = None
            try:
                probe = _Probe(self, symbol, p["category"])
                if not probe.locations:
                    raise ValueError("no resolved breakpoint location")
            except Exception:
                self.unbound.append(symbol)
                if probe is not None:
                    probe.delete()
            else:
                self.probes.append(probe)
        armed = sorted({probe.symbol for probe in self.probes})
        if _EJECT.issubset(armed):
            self.eject_stage = 1
        self.emit("collector", "collector-installed", None, {
            "armed": armed, "armedCount": len(armed), "unbound": sorted(self.unbound),
            "categories": plan.get("categories") or "all",
            "mandatoryMissing": sorted(_REQUIRED.difference(armed)),
            "emergencyEject": self.eject(),
        })

    def hit(self, p):
        essential = p.symbol in _REQUIRED
        cat = p.category
        cap = _CAPS.get(cat, 400)
        count = self.counts.get(cat, 0) + 1
        self.counts[cat] = count
        thread = _thread()
        before = self.eject_stage
        if essential:
            self.track_eject(p.symbol, thread["osTid"])
            n = self.essential.get(p.symbol, 0) + 1
            self.essential[p.symbol] = n
            if n > 32 and self.eject_stage == before:
                self.suppressed[cat] = self.suppressed.get(cat, 0) + 1
                return
        if not essential and count > cap:
            self.suppressed[cat] = self.suppressed.get(cat, 0) + 1
            if cat not in self.limited:
                self.limited.add(cat)
                for probe in self.probes:
                    if probe.category == cat and probe.symbol not in _REQUIRED:
                        probe.enabled = False
                self.emit(cat, "rate-limited", p.symbol, {"cap": cap, "emitted": cap})
            return
        args = _arguments()
        extra = {"thread": thread, "arguments": args, "stack": _frames(),
                 "objects": {k: v for k, v in args.items()
                             if isinstance(v, str) and v.startswith("0x") and v != "0x0"}}
        if essential:
            extra["emergencyEject"] = self.eject()
        self.emit(cat, "enter", p.symbol, extra)

    def error(self, exc):
        if len(self.errors) < 16:
            detail = _text(exc, 512)
            self.errors.append(detail)
            self.emit("collector", "probe-error", None, {"error": detail})

    def started(self):
        pid = int(gdb.selected_inferior().pid)
        if pid <= 1:
            raise gdb.GdbError("GDB did not establish a traced inferior before main")
        ready = {
            "protocol": _PROTOCOL, "sessionId": self.session,
            "gdbPid": os.getpid(), "gdbStart": _start_ticks(os.getpid()),
            "inferiorPid": pid, "inferiorStart": _start_ticks(pid),
        }
        self.emit("collector", "inferior-started", None, ready)
        tmp = os.path.join(self.state, "ready.tmp")
        with _private_open(tmp) as file:
            json.dump(ready, file)
            file.write("\n")
        os.rename(tmp, os.path.join(self.state, "ready.json"))
        return ready

    def wait_ack(self, ready, timeout=8.0):
        # A host interrupted before validating our PID and tracer relationship
        # must not leave a running child it never owned. Remain stopped until
        # exactly this readiness record is acknowledged.
        path = os.path.join(self.state, "ready-ack.json")
        end = time.monotonic() + timeout
        while time.monotonic() < end:
            try:
                fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
                with os.fdopen(fd, "rb") as inp:
                    info = os.fstat(inp.fileno())
                    if stat.S_ISREG(info.st_mode) and info.st_mode & 0o777 == 0o600:
                        if json.loads(inp.read(4096)) == ready:
                            return True
            except (OSError, ValueError):
                pass
            time.sleep(0.025)
        return False

    def stop(self, event):
        self.stop_serial += 1
        self.last_stop = getattr(event, "stop_signal", None)
        if self.last_stop:
            sig = getattr(signal, self.last_stop, None)
            self.emit("collector", "inferior-stopped", None, {
                "signal": _text(self.last_stop),
                "signalNumber": int(sig) if isinstance(sig, signal.Signals) else None,
            })

    def exited(self, event):
        # A stop alone is not a termination. On some GDB versions ExitedEvent
        # lacks a code on signal exit and $_exitsignal isn't populated yet.
        self.exit = {
            "sessionId": self.session, "exitCode": getattr(event, "exit_code", None),
            "signal": None, "signalNumber": None,
        }
        if self.exit["exitCode"] is None:
            try:
                self.record_signal(signal.Signals(int(gdb.parse_and_eval("$_exitsignal"))))
            except Exception:
                pass

    def record_signal(self, sig):
        self.exit.update(exitCode=None, signal=sig.name, signalNumber=int(sig))

    def deliver_signal(self, name):
        # LC_ALL=C is set by the collector launcher. Match only GDB's
        # terminal notification, never its ordinary "received signal" stop.
        stopped = self.stop_serial if self.last_stop == name else None
        previous_exit = self.exit
        message = gdb.execute("signal " + name, to_string=True)
        match = _TERMINATION_LINE.search(message or "")
        if self.exit is not None and match:
            sig = getattr(signal, match.group(1), None)
            if isinstance(sig, signal.Signals):
                self.record_signal(sig)
        elif (self.exit is not None and self.exit is not previous_exit
              and stopped == self.stop_serial and name in _FATAL_TRAP_SIGNALS
              and self.exit["exitCode"] == _FATAL_TRAP_EXIT):
            self.exit.update(signal=name, signalNumber=int(getattr(signal, name)),
                             signalEvidence="delivered-fatal-stop")
        if message:
            gdb.write(message)

    def thread_event(self, kind, event):
        count = self.thread_counts.get(kind, 0)
        if count >= _THREAD_EVENT_CAP:
            self.truncate(kind + "-limit", {"maxEvents": _THREAD_EVENT_CAP})
            return
        self.thread_counts[kind] = count + 1
        self.emit("collector", kind, None, {"thread": _thread(event.inferior_thread)})

    def new_thread(self, event):
        self.thread_event("thread-started", event)

    def old_thread(self, event):
        self.thread_event("thread-exited", event)

    def close(self):
        if self.closed:
            return
        if self.exit is not None:
            self.emit("collector", "inferior-exited", None, self.exit)
            try:
                path = os.path.join(self.state, "inferior-exit.json")
                tmp = path + ".tmp"
                with _private_open(tmp) as f:
                    json.dump(self.exit, f)
                os.rename(tmp, path)
            except OSError as exc:
                self.error(exc)
        self.emit("collector", "collector-final", None, {
            "counts": self.counts, "suppressed": self.suppressed,
            "errors": self.errors, "emergencyEject": self.eject(),
            "truncated": sorted(self.truncated),
        })
        self.closed = True
        self.out.close()


class _Probe(gdb.Breakpoint):
    def __init__(self, owner, symbol, category):
        super().__init__(symbol, internal=True)
        self.silent = True
        self.owner = owner
        self.symbol = symbol
        self.category = category

    def stop(self):
        try:
            self.owner.hit(self)
        except Exception as exc:
            try:
                self.owner.error(exc)
            except Exception:
                pass
        return False


_collector = None


class _Start(gdb.Command):
    def __init__(self):
        super().__init__("mdev-collector-start", gdb.COMMAND_RUNNING)

    def invoke(self, arg, from_tty):
        global _collector
        if arg.strip() or _collector is not None:
            raise gdb.GdbError("collector already started or unexpected arguments")
        state = os.environ["MDEV_GDB_STATE"]
        with open(os.path.join(state, "collector.json"), encoding="utf-8") as src:
            plan = json.load(src)
        _collector = c = _Collector(state, os.environ["MDEV_GDB_SESSION"])
        gdb._mdev_lifecycle_emit = c.emit
        gdb._mdev_eject_snapshot = c.eject
        gdb._mdev_deliver_signal = c.deliver_signal
        gdb.events.exited.connect(c.exited)
        gdb.events.stop.connect(c.stop)
        # Thread event support differs between GDB versions; don't invent
        # thread exits on versions which cannot observe them.
        if hasattr(gdb.events, "new_thread"):
            gdb.events.new_thread.connect(c.new_thread)
        if hasattr(gdb.events, "thread_exited"):
            gdb.events.thread_exited.connect(c.old_thread)
        c.arm(plan)
        gdb.execute("starti")
        ready = c.started()
        if not c.wait_ack(ready):
            problem = "no verified host acknowledgment; the inferior never continued from startup"
            try:
                gdb.execute("kill")
            finally:
                c.error(problem)
                c.close()
            raise gdb.GdbError(problem)
        # starti's normal internal entry trap carries no user-visible stop
        # signal. Other real signals belong to the post-run wedge controller.
        if c.last_stop is None or c.last_stop == "SIGTRAP":
            gdb.execute("continue")


class _Finish(gdb.Command):
    def __init__(self):
        super().__init__("mdev-collector-final", gdb.COMMAND_DATA)

    def invoke(self, arg, from_tty):
        if _collector is not None:
            _collector.close()


_Start()
_Finish()
