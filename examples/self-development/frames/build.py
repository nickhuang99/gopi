#!/usr/bin/env python3
"""Rebuild this example's demo GIF from the frame sources beside this file.

    python3 frames/build.py            (from this example's directory)

Frames are TEXT: `gopi tool text2img` renders each one, `gopi tool gif`
composes them with its caption band. Both verbs are gopi's own (pure Go: no
ffmpeg, no ImageMagick, no Node), so the artifact is rebuildable by anyone who
has the binary.

WHY THE TEXT IS IN THE TREE
    These frames used to exist only as rendered pixels, so a private absolute
    path baked into a capture could only be painted over by hand and nothing
    could verify the repair. As text, the sanitisation is a property of the
    source: no absolute home path and no host alias appears in it. The home
    directory is written <home-dir>, which is exactly as wide as the path it
    replaces, so every column of a substituted line lands where the original
    capture had it.

The canvas size and the caption wording are pinned to the shipped artifact, so
the dimensions and the subtitle band a README states remain true after a rebuild.
Pillow is used only for the pad-to-canvas step; text2img and gif do the drawing.
"""
import os
import subprocess
import sys

from PIL import Image

FONT = '/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf'
SIZE, LH, LINES, MARGIN = 13, 20, 14, 12
CAPTION_SIZE, CAPTION_MARGIN = 16, 4   # -> the 30 px caption band

# Shipped geometry: canvas width, the --cols it was rendered at, and the
# shipped caption wording (verbatim, so the GIF reads as it always did).
CANVAS_W = 361
COLS = 45
CAPTIONS = [
    '1/4  the bug is its own',
    '2/4  the deliverable is itself',
    '3/4  the fix lands in its own tree',
    '4/4  bootstrap, closed',
]


def render(txt, png, W, H):
    if os.path.exists(png):
        os.remove(png)
    r = subprocess.run(['gopi', 'tool', 'text2img', txt, png,
                        '--size', str(SIZE), '--cols', str(COLS), '--lh', str(LH),
                        '--lines', str(LINES), '--font', FONT],
                       capture_output=True, text=True)
    if not os.path.exists(png):
        raise SystemExit('text2img failed for %s\n%s%s' % (txt, r.stdout, r.stderr))
    im = Image.open(png).convert('RGB')
    if im.size != (W, H):
        if im.width > W:
            raise SystemExit('%s renders %d px wide, the shipped canvas is %d'
                             % (txt, im.width, W))
        c = Image.new('RGB', (W, H), (255, 255, 255))
        c.paste(im, (0, 0))
        c.save(png)
    return Image.open(png).size


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    W, H = CANVAS_W, MARGIN * 2 + LINES * LH
    srcs = sorted(f for f in os.listdir(here) if f[0] == 'f' and f.endswith('.txt'))
    if len(srcs) != len(CAPTIONS):
        raise SystemExit('%d frame sources vs %d captions'
                         % (len(srcs), len(CAPTIONS)))
    pngs = []
    for s in srcs:
        txt = os.path.join(here, s)
        png = txt[:-4] + '.png'
        print('  %-9s %s' % (s, render(txt, png, W, H)))
        pngs.append(png)
    out = os.path.join(os.path.dirname(here), 'demo.gif')
    cmd = ['gopi', 'tool', 'gif', '--frames', ','.join(pngs), '--out', out,
           '--delay', '250', '--caption-size', str(CAPTION_SIZE),
           '--caption-margin', str(CAPTION_MARGIN)]
    for png, cap in zip(pngs, CAPTIONS):
        cmd += ['--caption', '%s=%s' % (png, cap)]
    r = subprocess.run(cmd, capture_output=True, text=True)
    print((r.stdout or r.stderr).strip())
    if r.returncode != 0:
        raise SystemExit('gopi tool gif failed')
    g = Image.open(out)
    print('%s -> %dx%d, %d frames, %d B'
          % (out, g.width, g.height, getattr(g, 'n_frames', 1), os.path.getsize(out)))


if __name__ == '__main__':
    main()
