#!/bin/sh
# Runs the demo calls on one lab image and prints one result line per call.
# usage: run.sh <version> <connector-binary> <socket-dir> <demo-dir> <out-dir> [call ...]
# Calls default to every WAV in the demo dir; early-hangup and silence are also known.
set -eu
v=$1 bin=$2 sock=$3 demo=$4 out=$5
shift 5
if [ $# -eq 0 ]; then
  set -- $(for f in "$demo"/*.wav; do basename "$f" .wav; done)
fi
name="vd-lab-$(echo "$v" | tr . -)"
docker rm -f "$name" >/dev/null 2>&1 || true
mkdir -p "$out/$v"; rm -f "$out/$v/vd-results"
docker run -d --name "$name" --network host \
  -v "$bin:/var/lib/asterisk/agi-bin/voicemaildetector:ro" \
  -v "$sock:/run/voicemaildetector" \
  -v "$demo:/var/lib/vd/demo:ro" \
  -v "$out/$v:/var/log/asterisk" \
  -v "$(cd "$(dirname "$0")" && pwd)/asterisk/etc/extensions.conf:/etc/asterisk/extensions.conf:ro" \
  "vd-lab-asterisk:$v" >/dev/null
for i in $(seq 30); do docker exec "$name" asterisk -rx 'core show version' >/dev/null 2>&1 && break; sleep 1; done
docker exec "$name" asterisk -rx 'core waitfullybooted' >/dev/null 2>&1 || sleep 3
for d in "$@"; do
  docker exec "$name" asterisk -rx "channel originate Local/$d@vd-callee/n extension detect@vd-dialer" >/dev/null
done
for i in $(seq 30); do [ "$(cat "$out/$v/vd-results" 2>/dev/null | wc -l)" -ge $# ] && break; sleep 1; done
docker exec "$name" asterisk -rx 'core show version' | head -1
cat "$out/$v/vd-results" 2>/dev/null || true
docker rm -f "$name" >/dev/null
