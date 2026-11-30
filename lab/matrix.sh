#!/bin/sh
# Runs every call of $EXPECTED (expected-fake.txt by default) on each lab image and compares VDSTATUS and VDCAUSE.
# usage: matrix.sh <connector-binary> <socket-dir> <demo-dir> <out-dir> [version ...]
set -u
here=$(cd "$(dirname "$0")" && pwd)
bin=$1 sock=$2 demo=$3 out=$4
shift 4
[ $# -gt 0 ] || set -- $(docker images vd-lab-asterisk --format '{{.Tag}}' | sort -V)
expected=${EXPECTED:-$here/expected-fake.txt}
calls=$(cut -d' ' -f1 "$expected")
failed=0
for v in "$@"; do
  got=$("$here/run.sh" "$v" "$bin" "$sock" "$demo" "$out" $calls 2>&1 \
    | sed -nE 's#^Local/([^@]+)@[^|]*\|([^|]*)\|([^|]*)\|.*#\1 \2 \3#p' | sort)
  if [ "$got" = "$(sort "$expected")" ]; then
    echo "PASS $v"
  else
    echo "FAIL $v"
    printf '%s\n' "$got" | diff "$expected" - | sed 's/^/     /'
    failed=$((failed + 1))
  fi
done
exit $failed
