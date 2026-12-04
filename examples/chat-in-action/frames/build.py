#!/usr/bin/env python3
"""Rebuild this example's demo GIF from the frame sources beside this file.

    python3 frames/build.py            (from this example's directory)

Frames are TEXT: `gopi tool text2img` renders each one, `gopi tool gif`
composes them. Both verbs are gopi's own (pure Go: no ffmpeg, no ImageMagick,
no Node), so the artifact is rebuildable by anyone who has the binary.

WHY THE TEXT IS IN THE TREE
    This film used to exist only as captured pixels, so the host name and the
    peer alias baked into its header row could only be painted over by hand and
    nothing could verify the repair. As text, the sanitisation is a property of
    the source: no absolute home path and no host or peer name appears in it.
    The home directory is written <home-dir>, the host <hostname>, the peer
    <peer> — every one of them is a fixed-width stand-in, so the columns of a
    substituted line land where the capture had them.

THE GROUND IS REBUILT, NOT PHOTOGRAPHED
    The shipped film is a dark-ground screen. text2img always paints ink on
    WHITE paper, so each rendered page is mapped onto the film's own ground
    afterwards (GROUND_HEX / INK_HEX below): white becomes the ground, black
    becomes the ink, and the antialiased greys in between become the same
    blend. That mapping is the only pixel operation in this file, and it is
    reversible arithmetic — not a redraw — so a rebuild produces the same
    picture the recipe describes.

CANVAS
    The shipped film is 500x256 with no caption band, so the render geometry
    (size/cols/lh/lines/margin) and the pad-to-canvas step are pinned to that
    shape and the dimensions the README states stay true after a rebuild.
    Pillow is used only for the ground mapping and the pad; text2img and gif
    do the drawing.
"""
import os
import subprocess

from PIL import Image

FONT = '/usr/share/fonts/truetype/dejavu/DejaVuSansMono.ttf'
SIZE, LH, LINES, MARGIN, COLS = 10, 20, 12, 8, 80

# Shipped geometry: the canvas the frames are padded to, and the film's own
# delay in centiseconds (README: 3000 ms per frame).
CANVAS_W, CANVAS_H = 500, 256
DELAY_CS = 300

# The film's ground and ink. The ground is the dark the shipped capture was
# taken on; the ink is the near-white its text was painted with.
GROUND_HEX = '#101822'
INK_HEX = '#f9f9f9'


def rgb(h):
    h = h.lstrip('#')
    return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4))


def to_ground(png):
    """Map text2img's ink-on-white page onto the film's ink-on-ground."""
    im = Image.open(png).convert('L')
    ground, ink = rgb(GROUND_HEX), rgb(INK_HEX)
    # src 0 (black ink) .. 255 (white paper) -> blend ink .. ground
    lut = []
    for ch in range(3):
        lut += [int(round(ink[ch] + (ground[ch] - ink[ch]) * (v / 255.0)))
                for v in range(256)]
    out = Image.new('RGB', im.size)
    out.paste(im.convert('RGB'))
    return out.point(lut)


def render(txt, png, W, H):
    if os.path.exists(png):
        os.remove(png)
    r = subprocess.run(['gopi', 'tool', 'text2img', txt, png,
                        '--size', str(SIZE), '--cols', str(COLS),
                        '--lh', str(LH), '--lines', str(LINES),
                        '--margin', str(MARGIN), '--font', FONT],
                       capture_output=True, text=True)
    if not os.path.exists(png):
        raise SystemExit('text2img failed for %s\n%s%s' % (txt, r.stdout, r.stderr))
    im = to_ground(png)
    if im.size != (W, H):
        if im.width > W or im.height > H:
            raise SystemExit('%s renders %dx%d, the shipped canvas is %dx%d'
                             % (txt, im.width, im.height, W, H))
        c = Image.new('RGB', (W, H), rgb(GROUND_HEX))
        c.paste(im, (0, 0))
        c.save(png)
    return Image.open(png).size


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    srcs = sorted(f for f in os.listdir(here) if f[0] == 'f' and f.endswith('.txt'))
    if not srcs:
        raise SystemExit('no frame sources beside %s' % __file__)
    pngs = []
    for s in srcs:
        txt = os.path.join(here, s)
        png = txt[:-4] + '.png'
        print('  %-9s %s' % (s, render(txt, png, CANVAS_W, CANVAS_H)))
        pngs.append(png)
    out = os.path.join(os.path.dirname(here), 'chat-in-action.gif')
    cmd = ['gopi', 'tool', 'gif', '--frames', ','.join(pngs), '--out', out,
           '--delay', str(DELAY_CS)]
    r = subprocess.run(cmd, capture_output=True, text=True)
    print((r.stdout or r.stderr).strip())
    if r.returncode != 0:
        raise SystemExit('gopi tool gif failed')
    g = Image.open(out)
    print('%s -> %dx%d, %d frames, %d B'
          % (out, g.width, g.height, getattr(g, 'n_frames', 1), os.path.getsize(out)))


if __name__ == '__main__':
    main()
