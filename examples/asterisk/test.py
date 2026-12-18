"""Asterisk PJSIP deposit -> SIP MWI -> IMAPS MIME -> HTTPS PCM comparison."""
from contextlib import closing
from email import policy
from email.parser import BytesParser
import json
import math
import select
import struct
import subprocess
import sys
import time

from sipdemo.probe import Probe
from verify import check, command, compare_audio, context, imap, request, search


def decode(code):
    """Reconstruct signed linear PCM from a G.711 mu-law octet."""
    u = code ^ 255
    amplitude = (((u & 15) << 3) + 132) << ((u >> 4) & 7)
    return 132 - amplitude if u & 128 else amplitude - 132


def inspect_audio(raw, playback):
    msg = BytesParser(policy=policy.default).parsebytes(raw)
    check(msg["From"].addresses[0].username == "71111" and
          msg["To"].addresses[0].username == "6002", "wrong address")
    parts = list(msg.iter_parts())
    check(len(parts) == 1, "expected audio only, no synthetic transcript")
    audio = parts[0]
    check(audio.get_content_type() == "audio/wav" and
          audio.get_param("codec") == "g711u", "unexpected audio type")
    wav = audio.get_payload(decode=True)
    check(wav[:4] == b"RIFF" and wav[8:16] == b"WAVEfmt " and
          struct.unpack_from("<HHIIHH", wav, 20) == (7, 1, 8000, 8000, 1, 8), "invalid WAV")
    offset = wav.index(b"data", 36)
    length, = struct.unpack_from("<I", wav, offset + 4)
    samples = wav[offset + 8:offset + 8 + length]
    check(len(samples) == length and 12000 <= length <= 24000, "invalid duration")
    compare_audio(playback, samples)
    pcm = [decode(x) for x in samples]
    crossings = sum(a <= 0 < b for a, b in zip(pcm, pcm[1:]))
    rms = math.sqrt(sum(x * x for x in pcm) / length)
    # Require a real tone near 440 Hz, not the cue, silence or comfort noise.
    check(rms > 300 and 700 <= crossings <= 1040 and
          abs(8000 * crossings / length - 440) < 15, "missing 440 Hz source")
    print(f"PASS  71111 -> 6002, {length} samples, {length/8000:.3f} s, "
          f"{crossings} rising zero crossings, IMAPS G.711 matches HTTPS PCM")


def test(cfg, mode):
    phone = cfg["devices"]["phone"]
    tls = context(cfg["ca"], phone)
    source = {"direct": "PJSIP/6002@vvm-test", "noanswer": "Local/6002@vvm-ingress/n"}[mode]
    with closing(Probe(cfg["sip"], "6002")) as sub, imap(cfg["imap"], tls) as im:
        command(im.login("6002", phone["password"]))
        command(im.select("INBOX"))
        check(not search(im), "test inbox not empty")
        sub.expect(0, 0)
        subprocess.run(["asterisk", "-rx", f"channel originate {source} extension sample@vvm-source"],
                       check=True, timeout=18, stdout=subprocess.DEVNULL)
        deadline = time.monotonic() + 16
        while not search(im) and time.monotonic() < deadline:
            time.sleep(0.25)
        items = search(im)
        check(len(items) == 1, "expected one message")
        sub.expect(1, 0)
        uid = items[0]
        raw = command(im.uid("FETCH", uid, "(UID FLAGS BODY.PEEK[])"))[0][1]
        playback = request(cfg["api"], tls, "/api/boxes/6002/messages/" + uid.decode() + "/audio")
        inspect_audio(raw, playback)
        check(search(im, "UNSEEN") == items, "prefetch marked the recording heard")
        command(im.uid("STORE", uid, "+FLAGS.SILENT", r"(\Seen)"))
        sub.expect(0, 1)
        print("PASS  mTLS, UID FETCH BODY.PEEK[], UID STORE, MWI 0/0 -> 1/0 -> 0/1")


def main():
    with subprocess.Popen(["/lab/vvm", "-test-pipe", "-no-web", "-sip-port", "15070"],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as child:
        try:
            check(select.select([child.stdout], [], [], 10)[0], "VVM startup timeout")
            test(json.loads(child.stdout.readline(65536)), sys.argv[1])
        finally:
            child.stdin.close()
            child.wait(timeout=6)


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        # Do not dump per-run credentials or IMAP payloads to logs.
        print("FAIL ", type(exc).__name__, file=sys.stderr)
        sys.exit(1)
