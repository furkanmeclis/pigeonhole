#!/bin/bash
# Renders every scenario in both languages, two videos at a time, then makes the light posters
# that the pages load before anyone presses play.
cd "$(dirname "$0")" || exit 1
mkdir -p .cache/render
for id in ${ONLY:-developers sales shops support agencies}; do for lang in tr en; do echo "$id $lang"; done; done |
  xargs -P "${JOBS:-2}" -L 1 bash -c 'node render.mjs "$0" "$1" > ".cache/render/$0-$1.log" 2>&1; tail -n 1 ".cache/render/$0-$1.log"'
for id in ${ONLY:-developers sales shops support agencies}; do for lang in tr en; do
  cwebp -quiet -q 80 -resize 1600 0 "../public/videos/$id-$lang.jpg" -o "../public/videos/$id-$lang.webp"
done; done
