"""Independent native Windows client for the one-frame management protocol."""
import ctypes as ct
from ctypes import wintypes as w
import os
from pathlib import Path
import struct
import time

kernel = ct.WinDLL('kernel32', use_last_error=True)


def api(library, name, result, *arguments):
    fn = getattr(library, name)
    fn.restype = result
    fn.argtypes = arguments
    return fn


create = api(kernel, 'CreateFileW', w.HANDLE, w.LPCWSTR, w.DWORD, w.DWORD, w.LPVOID, w.DWORD, w.DWORD, w.HANDLE)
server = api(kernel, 'GetNamedPipeServerProcessId', w.BOOL, w.HANDLE, w.LPDWORD)
peek = api(kernel, 'PeekNamedPipe', w.BOOL, w.HANDLE, w.LPVOID, w.DWORD, w.LPDWORD, w.LPDWORD, w.LPDWORD)
close = api(kernel, 'CloseHandle', w.BOOL, w.HANDLE)
read = api(kernel, 'ReadFile', w.BOOL, w.HANDLE, w.LPVOID, w.DWORD, w.LPDWORD, w.LPVOID)
write = api(kernel, 'WriteFile', w.BOOL, w.HANDLE, w.LPCVOID, w.DWORD, w.LPDWORD, w.LPVOID)


def require(ok):
    if not ok:
        raise ct.WinError(ct.get_last_error())


def check_native():
    arch = api(kernel, 'IsWow64Process2', w.BOOL, w.HANDLE, ct.POINTER(w.WORD), ct.POINTER(w.WORD))
    machine, native = w.WORD(), w.WORD()
    require(arch(w.HANDLE(-1), ct.byref(machine), ct.byref(native)))
    return machine.value == 0 and native.value == 0x8664 and ct.sizeof(ct.c_void_p) == 8


def volume_role(path):
    """Describe an existing fixed NTFS directory without publishing its location."""
    drive = api(kernel, 'GetDriveTypeW', w.UINT, w.LPCWSTR)
    volume = api(kernel, 'GetVolumeInformationW', w.BOOL, w.LPCWSTR, w.LPWSTR, w.DWORD,
                 *([ct.POINTER(w.DWORD)] * 3), w.LPWSTR, w.DWORD)
    fs = ct.create_unicode_buffer(32)
    require(volume(path.anchor, None, 0, None, None, None, fs, len(fs)))
    if drive(path.anchor) != 3 or fs.value != 'NTFS' or not path.is_dir():
        raise ValueError('fixed local NTFS directory required')
    return dict(filesystem=fs.value, system=path.drive.lower() == os.environ['SystemDrive'].lower(),
                runner=path.drive.lower() == Path(os.environ['RUNNER_TEMP']).drive.lower())


def exchange(address, pid, frame, timeout, timings=None):
    started = time.perf_counter()
    deadline = started + timeout
    sample = timings if timings is not None else {}
    phase_start = started

    def observe(phase):
        nonlocal phase_start
        now = time.perf_counter()
        sample[phase] = (now - phase_start) * 1000
        if now >= deadline:
            raise TimeoutError(f'named pipe {phase} timeout, milliseconds {sample}')
        phase_start = now

    # Retain one deadline across connection, write and both response reads.
    while True:
        # OPEN_EXISTING with identification-only security QoS.
        handle = create(address, 0xC0000000, 0, None, 3, 0x110000, None)
        if handle != w.HANDLE(-1).value:
            break
        if ct.get_last_error() != 231:  # ERROR_PIPE_BUSY
            require(False)
        if time.perf_counter() >= deadline:
            observe('connect')
        time.sleep(.002)

    def receive(length):
        data = bytearray()
        while len(data) < length:
            if time.perf_counter() >= deadline:
                observe('response')
            available = w.DWORD()
            require(peek(handle, None, 0, None, ct.byref(available), None))
            if not available.value:
                time.sleep(.001)
                continue
            buf = ct.create_string_buffer(min(available.value, length - len(data)))
            require(read(handle, buf, len(buf), ct.byref(count), None))
            if not count.value:
                raise EOFError('truncated response')
            data.extend(buf.raw[:count.value])
        return bytes(data)

    try:
        actual, count = w.DWORD(), w.DWORD()
        require(server(handle, ct.byref(actual)))
        if actual.value != pid:
            raise RuntimeError('named pipe belongs to a different process')
        observe('connect')
        require(write(handle, frame, len(frame), ct.byref(count), None))
        if count.value != len(frame):
            raise IOError('short frame write')
        observe('write')
        length, = struct.unpack('!I', receive(4))
        if not 0 < length <= 1048576:
            raise ValueError('response frame size')
        body = receive(length)
        observe('response')
        return body
    finally:
        close(handle)


class Memory(ct.Structure):
    _fields_ = [('cb', w.DWORD), ('faults', w.DWORD), ('peak', ct.c_size_t), ('rest', ct.c_size_t * 7)]


def peak_kib(pid):
    query = api(kernel, 'K32GetProcessMemoryInfo', w.BOOL, w.HANDLE, ct.POINTER(Memory), w.DWORD)
    open_process = api(kernel, 'OpenProcess', w.HANDLE, w.DWORD, w.BOOL, w.DWORD)
    proc = open_process(0x410, False, pid)
    require(proc)
    try:
        mem = Memory(ct.sizeof(Memory))
        require(query(proc, ct.byref(mem), mem.cb))
        if mem.peak < 1024:
            raise RuntimeError('invalid peak working set')
        return (mem.peak + 1023) // 1024
    finally:
        close(proc)


class Counters(ct.Structure):
    _fields_ = [(key, ct.c_uint64) for key in ('read_ops', 'write_ops', 'other_ops',
                                               'read_bytes', 'write_bytes', 'other_bytes')]


def counters(pid):
    """Read cumulative CPU and I/O outside the command measurement interval."""
    pointer = ct.POINTER(w.FILETIME)
    system = api(kernel, 'GetSystemTimes', w.BOOL, pointer, pointer, pointer)
    process = api(kernel, 'GetProcessTimes', w.BOOL, w.HANDLE, *([pointer] * 4))
    reads = api(kernel, 'GetProcessIoCounters', w.BOOL, w.HANDLE, ct.POINTER(Counters))
    open_process = api(kernel, 'OpenProcess', w.HANDLE, w.DWORD, w.BOOL, w.DWORD)
    proc = open_process(0x1000, False, pid)  # PROCESS_QUERY_LIMITED_INFORMATION
    require(proc)

    def ticks(value):
        return value.dwHighDateTime << 32 | value.dwLowDateTime

    try:
        idle, kernel_time, user = w.FILETIME(), w.FILETIME(), w.FILETIME()
        require(system(ct.byref(idle), ct.byref(kernel_time), ct.byref(user)))
        # Windows includes the idle interval in system kernel time.
        total = ticks(kernel_time) + ticks(user)
        created, exited = w.FILETIME(), w.FILETIME()
        require(process(proc, ct.byref(created), ct.byref(exited), ct.byref(kernel_time), ct.byref(user)))
        io = Counters()
        require(reads(proc, ct.byref(io)))
        return dict(host_user=ticks(user), host_kernel=ticks(kernel_time),
                    system_busy=total - ticks(idle), system_idle=ticks(idle),
                    **{key: getattr(io, key) for key, _ in io._fields_})
    finally:
        close(proc)


def usage(before, after):
    delta = {key: after[key] - value for key, value in before.items()}
    if min(delta.values()) < 0 or delta['system_busy'] + delta['system_idle'] <= 0:
        raise RuntimeError('invalid Windows counter interval')
    return {key + '_ms': value / 10000 for key, value in delta.items() if
            key.startswith(('host_', 'system_'))} | {
        key: value for key, value in delta.items() if not key.startswith(('host_', 'system_'))}
