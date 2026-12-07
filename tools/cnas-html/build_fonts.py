#!/usr/bin/env python3
"""Embed editable-embedding fonts in standalone report documents; no runtime font lookup."""
import base64,json,io
from pathlib import Path
from fontTools.ttLib import TTFont
ROOT=Path(__file__).resolve().parents[2];assets=ROOT/'readersv3/modules/siui/assets/reports';reports=json.loads((assets/'reports.json').read_text());required=set()
def visit(x):
 if isinstance(x,dict):
  if 'Font'in x and isinstance(x['Font'],dict):
   f=x['Font'];required.add((f['Name'],bool(f['Bold']),bool(f['Italic'])))
  for v in x.values():visit(v)
 elif isinstance(x,list):
  for v in x:visit(v)
visit(reports);fonts={};metrics={}
for name,bold,italic in sorted(required):
 suffix=' Bold Italic' if bold and italic else ' Bold' if bold else ' Italic' if italic else ''
 p=Path('/System/Library/Fonts/Supplemental')/(name+suffix+'.ttf')
 if name=='Consolas':p=Path('/Applications/Microsoft Word.app/Contents/Resources/DFonts')/('Consolaz.ttf'if bold and italic else 'Consolab.ttf'if bold else 'Consolai.ttf'if italic else 'Consola.ttf')
 f=TTFont(p)
 if f['OS/2'].fsType&0x2:raise ValueError('Restricted embedding font: '+str(p))
 f.flavor='woff2';buf=io.BytesIO();f.save(buf)
 key=name+'|'+('700'if bold else '400')+'|'+('italic'if italic else 'normal')
 h=f['hhea'];metrics[key]=(h.ascent-h.descent+h.lineGap)/f['head'].unitsPerEm
 fonts[key]='@font-face{font-family:"'+name+'";font-weight:'+('700'if bold else '400')+';font-style:'+('italic'if italic else 'normal')+';src:url(data:font/woff2;base64,'+base64.b64encode(buf.getvalue()).decode()+') format("woff2");font-display:block}'
(assets/'font-metrics.js').write_text('globalThis.CnasFontMetrics='+json.dumps(metrics,separators=(',',':'))+';\n')
(assets/'fonts.json').write_text(json.dumps(fonts,separators=(',',':')));print(len(fonts),'embedded font faces')
