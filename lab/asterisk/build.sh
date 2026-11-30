#!/bin/sh
# Builds the lab image vd-lab-asterisk:<version> for each version given, or for all of versions.txt.
set -eu
cd "$(dirname "$0")"
logs=${LOGS:-/tmp/vd-lab}
mkdir -p "$logs"
if [ $# -gt 0 ]; then
  for v in "$@"; do grep "^$v " versions.txt; done
else
  grep -v '^#' versions.txt
fi | xargs -P "${JOBS:-4}" -L 1 sh -c '
  docker build -q --build-arg VERSION="$0" --build-arg BASE="$1" --build-arg SSL="$2" -t "vd-lab-asterisk:$0" . > "'"$logs"'/$0.log" 2>&1 \
    && echo "ok   $0" || echo "FAIL $0"'
