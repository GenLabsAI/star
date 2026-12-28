import sys
from PIL import Image, ImageDraw, ImageFont
raw, out = sys.argv[1], sys.argv[2]
lines = open(raw, encoding="utf-8").read().splitlines()
cols, rows = int(lines[1]), int(lines[2])
frame = lines[-1]
cells = frame.split("|")
# cells encode bg r,g,b, fg r,g,b, ch, then 7 separators per cell
step = 8
cells = [cells[i:i+7] for i in range(0, len(cells) - (len(cells) % 7), 7)]
font = ImageFont.truetype("internal/ui/image/paintbrush/assets/FiraMono-Regular.ttf", 17)
CW, CH = 10.2, 22.2
img = Image.new("RGB", (round(cols*CW), round(rows*CH)), (0,0,0))
draw = ImageDraw.Draw(img)
for idx, c in enumerate(cells):
    if len(c) < 7: continue
    bg = tuple(int(c[i]) for i in (0,1,2)); fg = tuple(int(c[i]) for i in (3,4,5)); ch = c[6]
    x, y = idx % cols, idx // cols
    left, top = round(x*CW), round(y*CH)
    draw.rectangle([left, top, round((x+1)*CW), round((y+1)*CH)], fill=bg)
    if ch and ch != " ":
        draw.text((left, top-1), ch, font=font, fill=fg)
img.save(out)
print("rendered", out, cols, rows, "frames", len(lines)-3)
