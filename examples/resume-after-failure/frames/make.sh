#!/usr/bin/env bash
# Regenerate this example's GIF from the ASCII frame sources beside this script.
# Run from the example's own directory:  bash frames/make.sh
# Pure Go: gopi tool text2img renders each frame, gopi tool gif composes them.
#
# THIS SCRIPT REPRODUCES THE SHIPPED GIF BYTE-FOR-BYTE. Every number below is
# load-bearing -- measure, do not "tidy" one of them:
#
#   LH=22      the shipped body's line pitch, measured off the shipped pixels
#              (text-line tops at y=57,79,101,123 ... -> 22 px apart). The
#              earlier LH=26 was wrong and 20 (the pre-7f035281 value) too.
#   LINES=19   the frame canvas is 442 px = 19*22 + 2*12 margin, and 19 is the
#              count text2img sees: these sources END WITH A NEWLINE, so a
#              18-line file is 19 lines to the renderer (measured: trailing
#              newline + --lines 19 -> 463x442, --lines 18 -> paginated into
#              f1-1.png/f1-2.png; newline stripped + --lines 19 -> 463x420,
#              i.e. 22 px short). Both halves matter, and the height assertion
#              at the bottom of this script fails if either one drifts.
#   captions   --caption-size 20 and --caption-margin 12 are `gopi tool gif`'s
#              defaults, i.e. captionRows = 1*(20+6) + 2*12 = 50 px band, and
#              442 + 50 = 492 = the shipped height exactly.
#   the SEAM   "1/4" and the words are separated by TWO spaces. One space
#              shifts every word 6 px left and the band stops matching the
#              shipped pixels; two spaces is pixel-exact.
#
# Without the caption step the output is 7.4-8.8 KB smaller than the shipped
# file at the SAME width and height -- which is what made this look like a
# "same size, different bytes" puzzle. The words are not recoverable from the
# sources: they exist only in the shipped pixels, and are pinned here verbatim.
set -euo pipefail
cd "$(dirname "$0")/.."

FONT=${FONT:-/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf}
SIZE=${SIZE:-14}; COLS=${COLS:-200}; LH=${LH:-22}; LINES=${LINES:-19}
GIF=$(basename "$PWD").gif

# The shipped caption wording, verbatim (pixel-recovered from the shipped GIF;
# the two spaces after "n/4" are part of it).
CAPTIONS=(
  "1/4  failed is an attempt, not the work"
  "2/4  status exit code is the answer"
  "3/4  level 1: resume the same row"
  "4/4  resumable != resume now"
)

# 1. render each frame from its ASCII source
frames=()
i=0
for f in frames/f[0-9].txt; do
  out="frames/$(basename "${f%.txt}").png"
  gopi tool text2img "$f" "$out" --size "$SIZE" --cols "$COLS" --lh "$LH" \
      --lines "$LINES" --font "$FONT" >/dev/null
  frames+=("$out")
  i=$((i + 1))
done
[ "$i" -eq "${#CAPTIONS[@]}" ] || {
  echo "make.sh: ${i} frame source(s) vs ${#CAPTIONS[@]} captions" >&2; exit 1; }

# 2. every frame MUST have identical pixel dimensions, or gopi tool gif refuses.
python3 - "${frames[@]}" <<'PY'
import struct, sys
dims = set()
for p in sys.argv[1:]:
    d = open(p, 'rb').read(33)
    dims.add(struct.unpack('>II', d[16:24]))
    print('%-28s %dx%d' % (p, *struct.unpack('>II', d[16:24])))
assert len(dims) == 1, 'frames disagree on size: %s' % dims
print('all frames agree:', dims.pop())
PY

# 3. compose, with the caption band. Keep the width under 500 px: gopi tool gif
#    WARNS above the ceiling but still writes the file, so a too-wide GIF looks
#    like success -- verify.
caps=()
for n in "${!frames[@]}"; do
  caps+=(--caption "${frames[$n]}=${CAPTIONS[$n]}")
done
gopi tool gif --frames "$(IFS=,; echo "${frames[*]}")" --out "$GIF" --delay 250 \
    "${caps[@]}"

python3 - "$GIF" <<'PY'
import struct, sys
p = sys.argv[1]; d = open(p, 'rb').read(16)
w, h = struct.unpack('<HH', d[6:10])
n = len(open(p, 'rb').read())
print('%s: %dx%d, %d B' % (p, w, h, n))
assert d[:6] == b'GIF89a', 'not a GIF'
assert w <= 500, 'over the 500 px phone ceiling: %d' % w
assert h == 2 * 12 + 19 * 22 + (20 + 6) + 2 * 12, (
    'height %d is not the shipped 492: LINES/LH/caption band drifted' % h)
PY
