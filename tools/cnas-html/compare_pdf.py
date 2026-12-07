#!/usr/bin/env python3
"""Compare unique text anchors in same-fixture reference and HTML PDFs (not certification)."""
from pathlib import Path
from collections import defaultdict
import json,statistics
import pdfplumber
ROOT=Path(__file__).resolve().parents[2];out=ROOT/'outputs/cnas-html-20261207'
def words(path):
 d=defaultdict(list)
 with pdfplumber.open(path) as pdf:
  sizes=[(p.width,p.height)for p in pdf.pages]
  for i,p in enumerate(pdf.pages):
   for w in p.extract_words():
    if len(w['text'])>4 and w['text'].isascii() and not any(c.isdigit() for c in w['text']):d[w['text']].append((i,w['x0'],w['top']))
 return d,sizes
results=[]
for p in sorted((ROOT/'tmp/cnas-html/reference').glob('*.pdf')):
 q=out/(p.stem+'.sample.pdf')
 if not q.exists():continue
 a,sa=words(p);b,sb=words(q);pairs=[]
 for k,aa in a.items():
  bb=b.get(k,[])
  if len(aa)==len(bb)==1:pairs.append({'text':k,'page_reference':aa[0][0]+1,'page_html':bb[0][0]+1,'dx_pt':round(bb[0][1]-aa[0][1],3),'dy_pt':round(bb[0][2]-aa[0][2],3)})
 same=[v for v in pairs if v['page_reference']==v['page_html']]
 result={'report':p.stem,'reference_pages':len(sa),'html_pages':len(sb),'page_sizes_reference':sa,'page_sizes_html':sb,'anchors':len(pairs),'anchors_wrong_page':len(pairs)-len(same),'median_abs_dx_pt':round(statistics.median(abs(v['dx_pt'])for v in same),3)if same else None,'median_abs_dy_pt':round(statistics.median(abs(v['dy_pt'])for v in same),3)if same else None,'largest_differences':sorted(pairs,key=lambda v:abs(v['dy_pt'])+abs(v['dx_pt']),reverse=True)[:12]}
 results.append(result);print(result['report'],result['reference_pages'],result['html_pages'],result['anchors'],result['anchors_wrong_page'],result['median_abs_dx_pt'],result['median_abs_dy_pt'])
(out/'comparison.json').write_text(json.dumps(results,indent=2,ensure_ascii=False))
