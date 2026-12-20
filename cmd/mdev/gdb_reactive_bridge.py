# Invoked by the owned Linux smoke debugger with exact p and expected birth.
def read(k):
    with open('/proc/%d/%s' % (p, k)) as f:
        return f.read()


def valid():
    return read('stat').rsplit(')', 1)[1].split()[19] == expected


if not valid() or not any(x.split() == ['TracerPid:', '0']
                          for x in read('status').splitlines()):
    raise gdb.GdbError('mdev inferior birth/tracer changed')
gdb.execute('attach %d' % p)
try:
    if not valid():
        raise gdb.GdbError('inferior birth changed at attach')
    gdb.execute('thread apply all bt 24')
finally:
    gdb.execute('detach')
