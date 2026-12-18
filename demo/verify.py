"""Run a fresh loopback VVM demo and exercise it over the wire. Python 3.9+."""
import http.client
import imaplib
import io
import json
import os
from pathlib import Path
import select
import socket
import ssl
import struct
import subprocess
import sys
import tempfile
import wave
from contextlib import ExitStack, closing, contextmanager
from email import policy
from email.parser import BytesParser

from sipdemo.probe import Probe


def check(ok, label):
    if not ok:
        raise Failure(label)


class Failure(Exception):
    """Only constant diagnostics may reach the terminal."""


@contextmanager
def demo():
    env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local")
    with tempfile.TemporaryDirectory(prefix="vvm-check-") as tmp:
        exe = str(Path(tmp) / "demo")
        subprocess.run(["go", "build", "-buildvcs=false", "-o", exe, "."],
                       cwd=Path(__file__).resolve().parent, check=True, timeout=120,
                       env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        with subprocess.Popen([exe, "-test-pipe"], stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as child:
            try:
                check(select.select([child.stdout], [], [], 20)[0], "startup timeout")
                wire = child.stdout.readline(65536)
                check(wire.endswith(b"\n"), "missing test configuration")
                config = json.loads(wire)
                for service in ("sip", "api", "web", "imap"):
                    host, port = config[service].split(":")
                    check(host == "127.0.0.1" and 0 < int(port) <= 65535, "non-loopback service")
                yield config
            finally:
                child.stdin.close()
                try:
                    child.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()
                    raise Failure("process did not exit after EOF")
            check(child.returncode == 0 and not child.stdout.read(1), "unexpected test output or exit")


@contextmanager
def pem_fd(value):
    # OpenSSL requires pathnames. /dev/fd reads these anonymous pipes directly.
    data = value.encode("ascii")
    check(0 < len(data) <= 4096, "unexpected PEM size")
    reader, writer = os.pipe()
    try:
        with os.fdopen(writer, "wb") as stream:
            stream.write(data)
        yield f"/dev/fd/{reader}"
    finally:
        os.close(reader)


def context(ca, device=None):
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    ctx.load_verify_locations(cadata=ca)
    if device:
        with pem_fd(device["cert"]) as cert, pem_fd(device["key"]) as key:
            ctx.load_cert_chain(cert, key)
    return ctx


def reject_anonymous(address, ctx):
    # A TLS 1.3 server can send its rejection after the client-side handshake.
    host, port = address.split(":")
    with socket.create_connection((host, int(port)), timeout=5) as sock:
        try:
            with ctx.wrap_socket(sock, server_hostname=host) as conn:
                conn.recv(1)
        except ssl.SSLError as err:
            check(err.reason == "TLSV13_ALERT_CERTIFICATE_REQUIRED", "unexpected TLS rejection")
            return
    raise Failure("missing client certificate accepted")


def request(address, ctx, path, method="GET", status=200):
    host, port = address.split(":")
    with closing(http.client.HTTPSConnection(host, int(port), timeout=25, context=ctx)) as conn:
        conn.request(method, path, b"{}" if method == "POST" else None,
                     {"X-VVM-Demo": "1", "Content-Type": "application/json"})
        with conn.getresponse() as resp:
            check(resp.status == status, "unexpected HTTP status")
            data = resp.read()
            if data and resp.headers.get_content_type() == "application/json":
                return json.loads(data)
            return data


def imap(address, ctx):
    host, port = address.split(":")
    return imaplib.IMAP4_SSL(host, int(port), ssl_context=ctx, timeout=8)


def reject_login(address, ctx, box, passwd):
    with imap(address, ctx) as client:
        try:
            client.login(box, passwd)
        except imaplib.IMAP4.error as exc:
            check("authentication failed" in str(exc), "unexpected LOGIN error")
            return
    raise Failure("unauthorized IMAP login accepted")


def command(result):
    status, data = result
    check(status == "OK", "IMAP command rejected")
    return data


def search(client, key="ALL"):
    return command(client.uid("SEARCH", None, key))[0].split()


def compare_audio(web_wav, samples):
    """Compare the browser PCM stream to the decoded IMAP G.711 attachment."""
    with wave.open(io.BytesIO(web_wav), "rb") as pcm:
        check((pcm.getnchannels(), pcm.getsampwidth(), pcm.getframerate(), pcm.getcomptype())
              == (1, 2, 8000, "NONE"), "expected mono PCM16 8 kHz playback")
        check(pcm.getnframes() == len(samples), "playback and MIME sample counts differ")
        data = pcm.readframes(len(samples))
    check(len(data) == 2 * len(samples), "truncated playback audio")
    for (value,), code in zip(struct.iter_unpack("<h", data), samples):
        # G.711 mu-law reconstruction levels. Allow half the current segment's
        # quantization step and saturate the input at the codec's clipping limit.
        u = code ^ 0xff
        segment = (u >> 4) & 7
        level = ((132 + 8 * (u & 15)) << segment) - 132
        decoded = -level if u & 128 else level
        value = min(32635, max(-32635, value))
        check(abs(value - decoded) <= (4 << segment), "playback and MIME audio differ")


def inspect_mime(raw, metadata, web_wav):
    msg = BytesParser(policy=policy.default).parsebytes(raw)
    check(msg.get_content_type() == "multipart/mixed" and msg["Message-Context"] == "voice-message",
          "unexpected message type")
    check(msg["To"].addresses[0].username == "6002", "wrong recipient")
    check(metadata["caller"].isdigit() and len(msg.get_all("From", [])) == 1
          and [a.addr_spec for a in msg["From"].addresses] == [metadata["caller"] + "@vvm.invalid"],
          "MIME sender and caller differ")
    audio, text = msg.iter_parts()
    check(audio.get_content_type() == "audio/wav" and audio.get_param("codec") == "g711u",
          "unexpected audio format")
    wav = audio.get_payload(decode=True)
    check(wav[:4] == b"RIFF" and wav[8:16] == b"WAVEfmt " and
          struct.unpack_from("<HHIIHH", wav, 20) == (7, 1, 8000, 8000, 1, 8), "invalid G.711 WAV")
    offset = wav.index(b"data", 36)
    size, = struct.unpack_from("<I", wav, offset + 4)
    samples = wav[offset + 8:offset + 8 + size]
    check(len(samples) == size and size // 8 == metadata["duration_ms"] > 0
          and len(set(samples)) > 4, "missing or silent audio")
    check(msg["Content-Duration"] == str((size + 7999) // 8000), "invalid duration")
    compare_audio(web_wav, samples)
    check(text.get_content_type() == "text/plain" and text["Content-ID"] and
          text["X-Transcription"] == "Source-ID=" + text["Content-ID"] and
          text.get_content() == metadata["transcript"] != "", "invalid transcript")


def verify(cfg):
    api, addr = cfg["api"], cfg["imap"]
    devices = cfg["devices"]
    contexts = {name: context(cfg["ca"], devices[name]) for name in ("phone", "tablet", "first", "other")}
    phone, tablet = contexts["phone"], contexts["tablet"]
    anon = context(cfg["ca"])
    reject_anonymous(addr, anon)
    reject_anonymous(api, anon)
    reject_login(addr, phone, "6003", devices["other"]["password"])
    reject_login(addr, phone, "6002", "invalid")
    request(api, phone, "/api/boxes/6003/messages", status=403)
    check(devices["phone"]["cert"] != devices["tablet"]["cert"], "shared client certificate")
    print("PASS  HTTPS and IMAPS mutual TLS, mailbox ACL, wrong password", flush=True)

    folder = "/api/boxes/6002"
    with closing(Probe(cfg["sip"], "6002")) as probe, ExitStack() as sessions:
        probe.expect(0, 0)
        result = request(api, phone, folder + "/demo", "POST", 201)
        check(result == {"box": "6002", "state": "deposited"}, "deposit failed")
        probe.expect(1, 0)
        box = request(api, tablet, folder + "/messages")
        check(box["unread"] == 1 and len(box["messages"]) == 1, "new message count")
        item = box["messages"][0]
        uid = str(item["uid"]).encode("ascii")
        path = folder + "/messages/" + uid.decode("ascii")
        check(not item["seen"] and item["demo"], "new message metadata")
        print("PASS  SIP/RTP deposit and MWI 0/0 -> 1/0", flush=True)

        clients = {}
        for name, ctx in contexts.items():
            box_id = devices[name]["box"]
            c = sessions.enter_context(imap(addr, ctx))
            command(c.login(box_id, devices[name]["password"]))
            command(c.select("INBOX"))
            if name in ("first", "other"):
                isolated = request(api, ctx, "/api/state")
                check(not search(c) and not isolated["events"] and len(isolated["boxes"]) == 1 and
                      isolated["boxes"][0]["id"] == box_id and not isolated["boxes"][0]["messages"],
                      "other mailbox was affected")
                request(api, ctx, path + "/mime", status=403)
                continue
            clients[name] = c
            check(search(c) == [uid], "unexpected IMAP UID")
            line, raw = command(c.uid("FETCH", uid, "(UID FLAGS BODY.PEEK[])"))[0]
            check(b"UID " + uid + b" " in line and search(c, "UNSEEN") == [uid],
                  "prefetch altered flags")
            inspect_mime(raw, item, request(api, ctx, path + "/audio"))
            check(request(api, ctx, path + "/mime") == raw, "IMAP and HTTPS differ")
        print("PASS  Two IMAP clients, sender, PCM/G.711 audio match, fixture transcript, mailbox isolation", flush=True)

        command(clients["phone"].uid("STORE", uid, "+FLAGS.SILENT", r"(\Seen)"))
        flags = command(clients["tablet"].uid("FETCH", uid, "(UID FLAGS)"))[0]
        check(b"\\Seen" in flags and search(clients["tablet"], "SEEN") == [uid] and
              request(api, tablet, path)["seen"] is True, "read state did not synchronize")
        probe.expect(0, 1)
        request(api, phone, "/api/device", "DELETE", 204)
        request(api, phone, "/api/state", status=403)
        request(api, phone, path + "/audio", status=403)
        reject_login(addr, phone, "6002", devices["phone"]["password"])
        denied, _ = clients["phone"].uid("FETCH", uid, "(FLAGS)")
        check(denied == "NO", "revoked session can still fetch")
        check(search(clients["tablet"]) == [uid] and request(api, tablet, path)["seen"],
              "removing phone affected the tablet")
        print("PASS  Device unbind blocks existing IMAP and new access, tablet still active", flush=True)
        request(api, tablet, path, "DELETE", 204)
        probe.expect(0, 0)
        check(not any(search(c) for n,c in clients.items() if n != "phone"), "deleted UID remains")
        request(api, tablet, path, status=404)
        print("PASS  IMAP read -> HTTPS delete and MWI 0/1 -> 0/0", flush=True)


if __name__ == "__main__":
    try:
        with demo() as config:
            verify(config)
    except Failure as error:
        sys.exit("FAIL  " + str(error))
    except Exception as error:
        # No tracebacks or exception messages carrying server-provided values.
        tb = error.__traceback__
        while tb.tb_next and tb.tb_next.tb_frame.f_code.co_filename == __file__:
            tb = tb.tb_next
        sys.exit(f"FAIL  {type(error).__name__} at verify.py line {tb.tb_lineno}")
    print("PASS  Unsubscribed and exited cleanly")
