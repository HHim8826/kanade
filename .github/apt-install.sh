#!/bin/bash
# apt-install.sh PACKAGE…: installs packages on a CI runner. The mirror sometimes stands still (once
# for 44 minutes): the downloads are given two minutes and begun again, and only then installed.
set -eu
get() {
  sudo timeout 60 apt-get update -qq && sudo timeout 120 apt-get install -y -qq --download-only "$@"
}
for try in 1 2 3; do
  if get "$@"; then
    exec sudo apt-get install -y -qq "$@"
  fi
  echo "The packages did not come (try $try)"
done
exit 1
