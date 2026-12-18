#!/bin/sh
# Invoked only in the ephemeral, network-isolated test container.
set -eu
cp /lab/pjsip.conf /lab/extensions.conf /etc/asterisk/
mkdir -p /run/asterisk
echo '[options]' > /etc/asterisk/asterisk.conf
printf '[modules]\nautoload=yes\n' > /etc/asterisk/modules.conf
echo '[general]' > /etc/asterisk/rtp.conf
asterisk -f -n -vvv > /tmp/service.log 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true' EXIT
for i in $(seq 1 100); do
    grep -q 'Asterisk Ready' /tmp/service.log && break
    kill -0 "$pid"
    sleep 0.25
done
grep -q 'Asterisk Ready' /tmp/service.log || { echo 'Asterisk startup timeout' >&2; exit 1; }
asterisk -V
asterisk -rx 'pjsip show endpoints' | grep -q 'vvm-test-aor/sip:127.0.0.1:15070'
python3 -B /lab/test.py "$1"
if [ "$1" = noanswer ]; then
    grep -q VVM-TEST-NOANSWER /tmp/service.log
    echo 'PASS  Asterisk took the NOANSWER route'
fi
