#!/usr/bin/env python3
import json,html
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2];assets=ROOT/'readersv3/modules/siui/assets/reports';out=ROOT/'outputs/cnas-html-20261207';out.mkdir(exist_ok=True,parents=True)
fonts=json.loads((assets/'fonts.json').read_text());reports=json.loads((assets/'reports.json').read_text());js=(assets/'font-metrics.js').read_text()+'\n'+(assets/'formulas.js').read_text()+'\n'+(assets/'renderer.js').read_text()
def safe(v):return json.dumps(v,ensure_ascii=False,separators=(',',':')).replace('<','\\u003c').replace('>','\\u003e').replace('&','\\u0026')
for name,r in reports.items():
 fixture={k:(False if t=='xsd:boolean' else 1 if t in ['xsd:long','xsd:decimal','xsd:double','xsd:int'] else '2026-12-07T00:00:00Z' if t in ['xsd:dateTime','xsd:date'] else None if t=='blob' else '0'*32) for k,t in r['fields'].items()}
 # Source fixture is intentionally artificial, not medically valid.
 for sub in r['subreports'].values():
  for k,t in sub['fields'].items():fixture.setdefault(k,False if t=='xsd:boolean' else 1 if t in ['xsd:long','xsd:decimal'] else '2026-12-07T00:00:00Z' if t=='xsd:dateTime' else '0'*32)
 (out/(name+'.fixture.json')).write_text(json.dumps({'data':fixture,'rows':[{}]},ensure_ascii=False,indent=2))
 font_css=''.join(v for k,v in fonts.items() if '"Name": "'+k.split('|')[0]+'"' in json.dumps(r,ensure_ascii=False))
 content='<!doctype html><html lang="ro"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>'+html.escape(name)+'</title><style>'+font_css+'</style></head><body><main id="report"></main><script id="cnas-definition" type="application/json">'+safe(r)+'</script><script id="cnas-input" type="application/json">'+safe({'data':fixture,'rows':[{}]})+'</script><script>'+js+'''\n(async()=>{try{const r=JSON.parse(document.getElementById('cnas-definition').textContent);const input=JSON.parse(document.getElementById('cnas-input').textContent);await CnasReports.render(r,input.data,{target:document.getElementById('report'),rows:input.rows,blank:!new URLSearchParams(location.search).has('sample')});}catch(e){document.documentElement.dataset.reportError=e.message;document.getElementById('report').textContent=e.message;window.printError=e.message;console.error(e);}})();</script></body></html>'''
 (out/(name+'.html')).write_text(content)
links=''.join('<li><a href="'+n+'.html">'+n+'</a> · <a href="'+n+'.html?sample=1">date sintetice</a></li>'for n in reports)
(out/'index.html').write_text('<!doctype html><html lang="ro"><meta charset="utf-8"><title>Șabloane CNAS HTML</title><style>body{font:16px Arial;max-width:1100px;margin:40px auto}li{margin:12px 0}</style><h1>Cele 22 de șabloane CNAS în HTML</h1><p>Reconstrucție din obiectele RPT. Fișiere autonome, fără Crystal, Java, CDN sau conexiune la rețea. Linkul principal deschide formularul gol; datele sintetice sunt numai pentru comparație. Pentru tipărire: scară 100%, fără antet/subsol de browser.</p><ul>'+links+'</ul>')
print(out)
