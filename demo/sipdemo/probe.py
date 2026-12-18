"""Local message-summary subscriber for the VVM lab. Python 3 standard library."""

import re
import secrets
import socket
from email.parser import BytesHeaderParser


def _check(condition, message):
    if not condition:
        raise ValueError("MWI: " + message)


class Probe:
    """Subscribe immediately. The caller consumes the first NOTIFY via expect()."""

    def __init__(self, sip: str, box: str):
        _check(re.fullmatch(r"127\.0\.0\.1:[0-9]{1,5}", sip), "invalid loopback address")
        port = int(sip.split(":")[1])
        _check(0 < port <= 65535, "invalid port")
        _check(box in ("6001", "6002", "6003"), "unknown mailbox")
        self.sock = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            self.sock.settimeout(4)
            self.sock.bind(("127.0.0.1", 0))
            self.sock.connect(("127.0.0.1", port))
            self.src = "127.0.0.1:%d" % self.sock.getsockname()[1]
            self.contact = f"sip:{box}@{self.src}"
            self.account = f"sip:{box}@{sip}"
            self.origin = f"<{self.account}>;tag={secrets.token_hex(8)}"
            self.dest = f"<{self.account}>"
            self.call_id = secrets.token_hex(12) + "@127.0.0.1"
            self.seq = 0
            self._subscribe(1, 300)
        except BaseException:
            self.sock.close()
            raise

    def _receive(self):
        data = self.sock.recv(8192)
        first, rest = data.split(b"\r\n", 1)
        head, body = rest.split(b"\r\n\r\n", 1)
        h = BytesHeaderParser().parsebytes(head + b"\r\n\r\n")
        for key in ("Via", "From", "To", "Call-ID", "CSeq", "Content-Length"):
            _check(len(h.get_all(key, [])) == 1, "invalid " + key)
        _check(h["Call-ID"] == self.call_id, "wrong Call-ID")
        _check(h["Content-Length"] == str(len(body)), "wrong content length")
        return first.decode("ascii"), h, body

    def _subscribe(self, seq, expires):
        via = f"SIP/2.0/UDP {self.src};branch=z9hG4bK{secrets.token_hex(10)}"
        req = (
            f"SUBSCRIBE {self.account} SIP/2.0\r\nVia: {via}\r\nMax-Forwards: 70\r\n"
            f"From: {self.origin}\r\nTo: {self.dest}\r\nCall-ID: {self.call_id}\r\n"
            f"CSeq: {seq} SUBSCRIBE\r\nContact: <{self.contact}>\r\n"
            f"Event: message-summary\r\nExpires: {expires}\r\nContent-Length: 0\r\n\r\n"
        )
        self.sock.send(req.encode("ascii"))
        first, h, body = self._receive()
        _check(first == "SIP/2.0 200 OK" and not body, "subscription refused")
        _check(h["Via"] == via and h["CSeq"] == f"{seq} SUBSCRIBE", "transaction mismatch")
        _check(h["From"] == self.origin and h["Expires"] == str(expires), "bad subscription")
        if seq == 1:
            _check(h["To"].startswith(self.dest + ";tag="), "missing server tag")
            self.dest = h["To"]
        else:
            _check(h["To"] == self.dest, "server tag mismatch")

    def _notify(self, ending):
        first, h, body = self._receive()
        _check(first == f"NOTIFY {self.contact} SIP/2.0", "wrong recipient")
        _check(h["From"] == self.dest and h["To"] == self.origin, "dialog mismatch")
        _check(h["CSeq"] == f"{self.seq + 1} NOTIFY", "unexpected NOTIFY sequence")
        _check(h["Event"] == "message-summary", "wrong event")
        _check(h["Content-Type"] == "application/simple-message-summary", "wrong MIME type")
        state = h.get("Subscription-State", "")
        if ending:
            _check(state.startswith("terminated;"), "subscription still active")
        else:
            _check(re.fullmatch(r"active;expires=[1-9][0-9]*", state), "inactive subscription")
        match = re.fullmatch(
            rb"Messages-Waiting: (yes|no)\r\nMessage-Account: " + re.escape(self.account.encode("ascii"))
            + rb"\r\nVoice-Message: ([0-9]+)/([0-9]+) \(0/0\)\r\n", body
        )
        _check(match, "invalid message-summary")
        counts = int(match[2]), int(match[3])
        _check((match[1] == b"yes") == (counts[0] > 0), "inconsistent waiting flag")
        headers = "".join(f"{k}: {h[k]}\r\n" for k in ("Via", "From", "To", "Call-ID", "CSeq"))
        self.sock.send(f"SIP/2.0 200 OK\r\n{headers}Content-Length: 0\r\n\r\n".encode("ascii"))
        self.seq += 1
        return counts

    def expect(self, unread: int, read: int):
        actual = self._notify(False)
        _check(actual == (unread, read), f"expected {(unread, read)}, got {actual}")

    def close(self):
        if self.sock.fileno() >= 0:
            try:
                self._subscribe(2, 0)
                self._notify(True)
            finally:
                self.sock.close()
