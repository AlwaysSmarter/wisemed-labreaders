#!/usr/bin/env python3
"""Build the embedded vector background from the supplied SABLON_PE.pdf.

Build-time tool only: pip install pymupdf==1.28.2. The bridge needs no Python.
The original has an empty AcroForm tree, not usable form fields. Normalize its
rotation, remove replacement regions and export static vectors. No example
patient PDF or original PDF objects/metadata are copied into the application.
The seven-row body is rendered dynamically within the original table bounds.
"""
import argparse
import hashlib
import json
from pathlib import Path
import pymupdf

parser = argparse.ArgumentParser()
parser.add_argument('source', type=Path)
parser.add_argument('--output', type=Path, default=Path(__file__).resolve().parents[1] / 'modules/siui/assets/prescription')
args = parser.parse_args()
doc = pymupdf.open(args.source)
if len(doc) != 1 or list(doc[0].widgets() or []):
    raise SystemExit('Expected the single-page blank template with no field widgets')
page = doc[0]
page.remove_rotation()
if tuple(page.rect) != (0, 0, 842, 595):
    raise SystemExit('Unexpected template dimensions')
# Coordinates are PDF points, from the top left of each copy. Horizontal offset
# 401 is measured in the supplied PDF; never scale the two copies independently.
regions = [
    (26,37,245,49.7), (26,56,245,67.3), (26,65,245,76.3),
    (26,74,245,85.3), (26,83,245,94.3),
    (169,92,246,101.9), (175,100.2,246,109.9),
    (197,142,255,153.3), (96,153,254,164.4), (96,162,254,173.4),
    (71,196,254,207.4), (86,244,245,255.4),
    (26,406.5,245,418), (24,527,417,560.5),
    (52,231,417,240.2),
]
for offset in (0,401):
    for x0,y0,x1,y1 in regions:
        # A thin strip through the glyph centers removes the intended line without
        # touching tall font boxes from the adjacent lines (only 9pt apart).
        if y1-y0 < 20:
            middle=(y0+y1)/2
            rect=pymupdf.Rect(x0+offset,middle-0.2,x1+offset,middle+0.2)
        else:
            rect=pymupdf.Rect(x0+offset,y0,x1+offset,y1)
        page.add_redact_annot(rect, fill=(1,1,1))
# Citizenship letters are preprinted in two boxes; remove only their glyphs,
# preserving the vector box outlines. The runtime fills the supplied country.
for block in page.get_text('dict')['blocks']:
    for line in block.get('lines',[]):
        for span in line['spans']:
            x0,y0,x1,y1=span['bbox']
            if span['text'].strip() in ('R','O') and 209<y0<220 and (217<x0<255 or 618<x0<656):
                middle=(y0+y1)/2
                page.add_redact_annot(pymupdf.Rect(x0,middle-0.1,x1,middle+0.1),fill=(1,1,1))
page.apply_redactions(images=0, graphics=0)
# Remove the old ten-row body visually and semantically. The generated body uses
# the same header/columns, seven equal rows, and sufficient height for two lines.
for offset in (0,401):
    rect=pymupdf.Rect(23.7+offset,276.2,417.3+offset,376.5)
    page.add_redact_annot(rect, fill=(1,1,1))
page.apply_redactions(images=0, graphics=0)
svg=page.get_svg_image(text_as_path=True)
args.output.mkdir(parents=True,exist_ok=True)
(args.output/'background.svg').write_text(svg)
(args.output/'template.json').write_text(json.dumps({
    'source':'SABLON_PE.pdf', 'source_sha256':hashlib.sha256(args.source.read_bytes()).hexdigest(),
    'page_points':[842,595], 'copies':2, 'copy_offset_points':401,
    'maximum_medications':7, 'background':'background.svg',
    'generator':'readersv3/scripts/prepare-prescription-template.py',
    'pymupdf_version':pymupdf.VersionBind,
},indent=2)+'\n')
print('Prepared vector prescription template:',len(svg),'bytes')
