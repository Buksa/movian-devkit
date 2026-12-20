"""Linux GDB-embedded bridge for mdev's owned launch; never attaches."""
import gdb
import json
import os
import stat
import time

PROTOCOL = "mdev-wedge-v1"
STATE = os.environ["MDEV_GDB_STATE"]
SESSION = os.environ["MDEV_GDB_SESSION"]
_SUPERVISOR = os.getppid()
_HOLD_LIMIT = 30.0
_stop = (None, None)
_pending = None
_processed = set()


def _proc(pid):
    with open("/proc/%d/stat" % pid, encoding="utf-8") as stream:
        data = stream.read(8192)
    with open("/proc/%d/status" % pid, encoding="utf-8") as stream:
        tracer = next(int(line.split()[1]) for line in stream
                      if line.startswith("TracerPid:"))
    fields = data[data.rfind(")") + 2:].split()
    return fields[19], tracer


def _atomic(name, text, exclusive=False):
    final = os.path.join(STATE, name)
    temporary = final + ".tmp"
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
    fd = os.open(temporary, flags, 0o600)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as stream:
            stream.write(text)
        if exclusive:
            os.link(temporary, final, follow_symlinks=False)
        else:
            os.replace(temporary, final)
    finally:
        try:
            os.unlink(temporary)
        except FileNotFoundError:
            pass


def _record_stop(event):
    global _stop
    sig = getattr(event, "stop_signal", None)
    sender = None
    if sig == "SIGSTOP":
        try:
            sender = int(gdb.parse_and_eval("$_siginfo._sifields._kill.si_pid"))
        except (gdb.error, ValueError):
            pass
    _stop = (sig, sender)


def _record_continue(_event):
    global _pending
    if _pending is not None:
        response, _pending = _pending, None
        response["released"] = True
        try:
            _atomic("wedge-response.json", json.dumps(response) + "\n")
        except OSError as err:
            gdb.write("mdev wedge response: %s\n" % err, gdb.STDERR)


def _request(pid, sender, allow_expired=False):
    root = os.lstat(STATE)
    if (os.path.realpath(STATE) != STATE or not stat.S_ISDIR(root.st_mode)
            or root.st_uid != os.geteuid() or root.st_mode & 0o077):
        return None
    path = os.path.join(STATE, "wedge-request.json")
    fd = os.open(path, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW)
    with os.fdopen(fd, "r", encoding="utf-8") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid() or info.st_size > 8192:
            return None
        req = json.loads(stream.read(8193))
    rid = req.get("request_id")
    gpid = os.getpid()
    if not (isinstance(rid, str) and len(rid) == 32
            and all(c in "0123456789abcdef" for c in rid)
            and rid not in _processed and len(_processed) < 1024
            and req.get("protocol") == PROTOCOL
            and req.get("session_id") == SESSION
            and req.get("gdb_pid") == gpid
            and req.get("inferior_pid") == pid
            and sender and req.get("sender_pid") == sender and sender > 1
            and req.get("dump_name") == "wedge-" + rid + ".txt"):
        return None
    now = time.time_ns()
    created, expiry = req.get("created_ns"), req.get("expires_ns")
    if not (isinstance(created, int) and isinstance(expiry, int)
            and created <= now and (allow_expired or now <= expiry)
            and 0 < expiry - created <= 8_000_000_000):
        return None
    start, tracer = _proc(pid)
    if (tracer != gpid or start != req.get("inferior_start")
            or _proc(gpid)[0] != req.get("gdb_start")
            or _proc(sender)[0] != req.get("sender_start")):
        return None
    return req


def _dump(req):
    response = dict(req)
    response.update(status="error", detail="", frame_count=0, thread_count=0, released=False)
    lines, errors = [], []
    original = gdb.selected_thread()
    try:
        for thread in gdb.selected_inferior().threads()[:64]:
            try:
                thread.switch()
                lines.append("Thread %s" % thread.num)
                response["thread_count"] += 1
                frame = gdb.newest_frame()
                for index in range(24):
                    if frame is None:
                        break
                    name = str(frame.name() or "??").replace("\n", " ")[:512]
                    sal = frame.find_sal()
                    location = ""
                    if sal.symtab is not None:
                        location = " at %s:%d" % (sal.symtab.filename.replace("\n", " ")[:512], sal.line)
                    lines.append("#%d 0x%x in %s%s" % (index, frame.pc(), name, location))
                    response["frame_count"] += 1
                    frame = frame.older()
            except (gdb.error, RuntimeError) as err:
                errors.append(str(err)[:512])
    except (gdb.error, RuntimeError) as err:
        errors.append(str(err)[:512])
    finally:
        try:
            if original is not None and original.is_valid():
                original.switch()
        except gdb.error:
            pass
    if response["frame_count"] and not errors:
        response["status"] = "success"
        response["detail"] = "captured bounded debugger frames"
    elif errors:
        response["detail"] = "; ".join(errors)[:2048]
    else:
        response.update(status="no-frames", detail="debugger captured zero frames")
    try:
        _atomic(req["dump_name"], "\n".join(lines + errors) + "\n", exclusive=True)
    except OSError as err:
        response.update(status="error", detail="write dump: %s" % err,
                        frame_count=0, thread_count=0)
    emit = getattr(gdb, "_mdev_lifecycle_emit", None)
    if callable(emit):
        try:
            emit("wedge", "wedge-capture", None, {"request_id": req["request_id"],
                 "status": response["status"], "frame_count": response["frame_count"],
                 "thread_count": response["thread_count"], "detail": response["detail"],
                 "emergency_eject": getattr(gdb, "_mdev_eject_snapshot", lambda: {})()})
        except Exception as err:
            gdb.write("mdev lifecycle wedge event: %s\n" % err, gdb.STDERR)
    return response


def _hold_unrelated_stop(pid):
    # Leave the signal pending at the debugger. Only the launch supervisor
    # may clean up its pinned inferior. A terminated/zombie inferior can no
    # longer be resumed, so let GDB finish in that case.
    try:
        before = _proc(pid)
        deadline = time.monotonic() + _HOLD_LIMIT
        while before[1] == os.getpid() and _proc(pid) == before:
            if os.getppid() != _SUPERVISOR or time.monotonic() >= deadline:
                # GDB's own traced inferior only; never use its numeric PID
                # to signal some other process after an identity change.
                if gdb.selected_inferior().pid == pid and _proc(pid) == before:
                    gdb.execute("kill")
                return
            with open("/proc/%d/stat" % pid, "r", encoding="utf-8", errors="replace") as inp:
                if inp.read(8192).rsplit(")", 1)[1].split()[0] in ("Z", "X"):
                    return
            time.sleep(0.1)
    except (OSError, ValueError, IndexError, StopIteration):
        return


class MdevWedgeLoop(gdb.Command):
    def __init__(self):
        super().__init__("mdev-wedge-loop", gdb.COMMAND_DATA)

    def invoke(self, arg, from_tty):
        global _pending, _stop
        while True:
            pid = gdb.selected_inferior().pid
            if pid <= 1:
                return
            stop, sender = _stop
            req = None
            if stop == "SIGSTOP":
                try:
                    req = _request(pid, sender, allow_expired=True)
                except Exception:
                    pass
            if req is not None:
                _processed.add(req["request_id"])
                if time.time_ns() <= req["expires_ns"]:
                    _pending = _dump(req)
                else:
                    _pending = dict(req, status="error", detail="expired request; matched stop released without capture",
                                    frame_count=0, thread_count=0, released=False)
                _stop = (None, None)
                try:
                    gdb.execute("signal 0")
                except gdb.error as err:
                    if _pending is not None:
                        _pending.update(status="error", detail="release failed: %s" % err)
                        response, _pending = _pending, None
                        _atomic("wedge-response.json", json.dumps(response) + "\n")
                    return
                continue
            if stop == "SIGSTOP":
                # Never detach (which can resume a stopped inferior) or
                # suppress a stop not proven to come from this request.
                _hold_unrelated_stop(pid)
                return
            if stop and stop.startswith("SIG") and stop[3:].isalnum():
                deliver = getattr(gdb, "_mdev_deliver_signal", None)
                if callable(deliver):
                    deliver(stop)
                else:
                    gdb.execute("signal " + stop)
            return


gdb.events.stop.connect(_record_stop)
gdb.events.cont.connect(_record_continue)
MdevWedgeLoop()
