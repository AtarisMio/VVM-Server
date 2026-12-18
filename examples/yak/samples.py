"""Exercise the Yak client contract with generated fixtures or a local server."""
import argparse
import json
import os
import struct
import subprocess
import sys
import tempfile
from contextlib import ExitStack
from email import policy
from email.parser import BytesParser
from pathlib import Path

HERE = Path(__file__).resolve().parent
DEMO = HERE.parents[1] / "demo"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def generate():
    # An overlay compiles the actual demo store without modifying its sources.
    with tempfile.TemporaryDirectory() as d:
        overlay = Path(d) / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {
            str(DEMO / "yak_samples_test.go"): str(HERE / "fixture_test.go.txt")}}))
        env = dict(os.environ, VVM_FIXTURE_DIR=str(HERE), GOWORK="off",
                   GOPROXY="off", GOTOOLCHAIN="local")
        subprocess.run(["go", "test", "-overlay", str(overlay), "-count=1",
                        "-run", "^TestYakSamples$", "."], cwd=DEMO, env=env, check=True)


def check_files():
    rows = json.loads((HERE / "expected.json").read_text(encoding="utf-8"))
    require([r["box"] for r in rows] == ["6002", "6003"], "mailboxes")
    require(rows[0]["caller"] == rows[1]["caller"] and rows[0]["uid"] == rows[1]["uid"] == 1,
            "same sender and UID, different mailboxes")
    for r in rows:
        message = BytesParser(policy=policy.default).parsebytes((HERE / (r["box"]+".eml")).read_bytes())
        require(message["Message-Context"] == "voice-message" and
                message.get_content_type() == "multipart/mixed", "message context")
        require(message["From"].addresses[0].username == r["caller"] and
                message["To"].addresses[0].username == r["box"], "wrong sender or destination")
        parts = list(message.iter_parts())
        require(len(parts) == (2 if r["transcript"] else 1), "wrong number of parts")
        audio = parts[0]
        require(audio.get_content_type() == "audio/wav" and audio.get_param("codec") == "g711u",
                "expected mu-law WAVE")
        wav = audio.get_payload(decode=True)
        require(wav[:4] == b"RIFF" and wav[8:12] == b"WAVE" and
                struct.unpack_from("<HHI", wav, 20) == (7, 1, 8000), "WAVE format")
        data = wav.index(b"data", 36)
        size, = struct.unpack_from("<I", wav, data+4)
        require(size == r["milliseconds"]*8 == len(wav)-data-8 and len(set(wav[data+8:])) > 4,
                "duration or signal mismatch")
        require(int(message["Content-Duration"]) == (size+7999)//8000, "duration header")
        if r["transcript"]:
            text = parts[1]
            require(text.get_content_type() == "text/plain" and text.get_content() == r["transcript"] and
                    text["X-Transcription"] == "Source-ID=" + text["Content-ID"], "transcript link")
    print("PASS  offline: two separate UID 1 records, audio+text and audio-only")


def check_live():
    # The only web request injects a synthetic call. Retrieval is all IMAP, no MWI.
    sys.path.insert(0, str(DEMO))
    import verify as lab
    with lab.demo() as cfg, ExitStack() as stack:
        clients = {}
        for name in ("phone", "tablet"):
            dev = cfg["devices"][name]
            ctx = lab.context(cfg["ca"], dev)
            c = stack.enter_context(lab.imap(cfg["imap"], ctx))
            lab.command(c.login(dev["box"], dev["password"]))
            lab.command(c.select("INBOX"))
            clients[name] = c
            if name == "phone":
                lab.request(cfg["api"], ctx, "/api/boxes/6002/demo", "POST", 201)
        a, b = clients["phone"], clients["tablet"]
        require(a.response("UIDVALIDITY")[1] == b.response("UIDVALIDITY")[1] != [None],
                "UIDVALIDITY")
        require(lab.search(b, "UNDELETED") == [b"1"], "missed notification recovery")
        row = lab.command(b.uid("FETCH", b"1", "(UID FLAGS INTERNALDATE RFC822.SIZE)"))[0]
        require(all(x in row for x in (b"UID 1", b"INTERNALDATE", b"RFC822.SIZE", b"FLAGS")),
                "metadata")
        hdr, raw = lab.command(b.uid("FETCH", b"1", "(UID FLAGS BODY.PEEK[])"))[0]
        require(b"BODY[]" in hdr and b"Message-Context: voice-message" in raw and
                lab.search(a, "UNSEEN") == [b"1"], "PEEK")
        lab.command(a.uid("STORE", b"1", "+FLAGS.SILENT", r"(\Seen)"))
        require(lab.search(b, "SEEN") == [b"1"], "seen")
        lab.command(b.uid("STORE", b"1", "-FLAGS.SILENT", r"(\Seen)"))
        require(lab.search(a, "UNSEEN") == [b"1"], "unseen")
        lab.command(b.uid("STORE", b"1", "+FLAGS.SILENT", r"(\Deleted)"))
        require(not lab.search(a, "UNDELETED") and lab.search(a, "ALL") == [b"1"],
                "deletion visibility")
        lab.command(b.uid("STORE", b"1", "-FLAGS.SILENT", r"(\Deleted)"))
        require(lab.search(a, "UNDELETED") == [b"1"], "restore")
    print("PASS  live: IMAPS without MWI, metadata/PEEK, two-way seen and soft delete/undo")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--generate", action="store_true", help="regenerate synthetic fixtures in this directory")
    p.add_argument("--live", action="store_true", help="start an isolated loopback test instance")
    opts = p.parse_args()
    try:
        if opts.generate:
            generate()
        check_files()
        if opts.live:
            check_live()
    except Exception as exc:
        sys.exit("FAIL  " + type(exc).__name__ + " at line " + str(__import__("traceback").extract_tb(exc.__traceback__)[-1].lineno))
