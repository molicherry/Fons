"""A private, volatile NBD test disk for the networkless F3 guest."""

import errno
import socket
import struct
import threading


def receive(conn, count):
    body = conn.recv(count, socket.MSG_WAITALL)
    if len(body) != count:
        raise EOFError
    return body


def unpack(conn, layout):
    return struct.unpack(layout, receive(conn, struct.calcsize(layout)))


def require(condition):
    if not condition:
        raise ValueError("invalid guest disk request")


# Fixed newstyle, a single nameless export, simple replies. Advertise only
# flush and force-unit-access. Reject extensions such as structured replies.
def negotiate(conn, size):
    options = 0x49484156454F5054
    flags = 1 | 4 | 8
    conn.sendall(struct.pack(">8sQH", b"NBDMAGIC", options, 3))
    client, = unpack(conn, ">I")
    require(client in (1, 3))
    for _ in range(16):
        magic, option, length = unpack(conn, ">QII")
        require(magic == options and length <= 4096)
        receive(conn, length)

        def reply(kind, payload=b""):
            conn.sendall(struct.pack(">QIII", 0x3E889045565A9, option, kind, len(payload)) + payload)

        if option == 1:  # EXPORT_NAME
            conn.sendall(struct.pack(">QH", size, flags) + (b"" if client == 3 else bytes(124)))
            return
        if option in (6, 7):  # INFO / GO
            reply(3, struct.pack(">HQH", 0, size, flags))
            reply(1)
            if option == 7:
                return
        else:
            reply(0x80000001)
    raise ValueError("excessive guest negotiation")


class Disk:
    """One VM boot. Only the caller-owned stable image survives a cut."""

    def __init__(self, path, stable, canary=None):
        require(canary is None or (len(canary) == 4096 and any(canary)))
        self.path = path
        self.stable = stable
        self.live = stable.copy()
        self.canary = canary
        self.cut = None
        self.dirty = []
        self.writes = self.flushes = self.fua = self.refused = 0
        self.fail = threading.Event()
        self.stopping = threading.Event()
        self.error = None
        self.worker = threading.Thread(target=self.serve, daemon=True)

    def __enter__(self):
        self.listener = socket.socket(socket.AF_UNIX)
        self.listener.bind(str(self.path))
        self.listener.listen(1)
        self.listener.settimeout(0.25)
        self.worker.start()
        return self

    def __exit__(self, *_):
        self.stopping.set()
        self.worker.join(timeout=5)
        self.listener.close()
        self.path.unlink()
        if self.worker.is_alive():
            raise RuntimeError("guest disk did not close")
        if self.error:
            raise self.error

    def serve(self):
        try:
            while not self.stopping.is_set():
                try:
                    conn, _ = self.listener.accept()
                    break
                except TimeoutError:
                    continue
            else:
                return
            with conn:
                negotiate(conn, len(self.live))
                while self.request(conn):
                    if self.cut is not None:
                        # The direct write has been acknowledged. Do not
                        # service even a queued flush while the controller
                        # receives the guest's serial signal and kills it.
                        self.stopping.wait()
                        return
        except (EOFError, ConnectionError):
            # The VM is terminated without a disk disconnect.
            pass
        except Exception as exc:
            self.error = exc

    def request(self, conn):
        magic, flags, op, handle, offset, size = unpack(conn, ">IHHQQI")
        require(magic == 0x25609513 and flags in (0, 1))
        require(offset + size <= len(self.live))
        region = slice(offset, offset + size)
        error, data = 0, b""
        if op == 2:  # disconnect
            return False
        if op == 0:
            data = self.live[region]
        elif op == 1:
            block = receive(conn, size)
            self.writes += 1
            if self.fail.is_set():
                error = errno.EIO
                self.refused += 1
            else:
                self.live[region] = block
                if flags & 1:
                    self.stable[region] = block
                    self.fua += 1
                else:
                    self.dirty.append(region)
                    if self.canary is not None:
                        index = block.find(self.canary)
                        if index >= 0:
                            at = offset + index
                            require(at % 4096 == 0 and self.stable[at:at + 4096] == bytes(4096))
                            self.cut = dict(writes=self.writes, flushes=self.flushes)
        elif op == 3:
            self.flushes += 1
            for pending in self.dirty:
                self.stable[pending] = self.live[pending]
            self.dirty.clear()
        else:
            raise ValueError(f"unexpected guest operation {op}")
        conn.sendall(struct.pack(">IIQ", 0x67446698, error, handle) + data)
        return True

    def counts(self):
        return dict(writes=self.writes, flushes=self.flushes, fua=self.fua,
                    refused=self.refused, volatile=self.live != self.stable, canary=self.cut)
