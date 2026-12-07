#!/usr/bin/env python3
"""Build the offline gallery and ZIP after both preview runs and comparison finish."""
from pathlib import Path
import json,html,hashlib,zipfile,shutil
ROOT=Path(__file__).resolve().parents[2];out=ROOT/'outputs/cnas-html-20261207';assets=ROOT/'readersv3/modules/siui/assets/reports'
reports=json.loads((assets/'reports.json').read_text());blank={Path(r['name']).stem:r for r in json.loads((out/'validation.json').read_text())};sample={Path(r['name']).stem:r for r in json.loads((out/'sample-validation.json').read_text())}
assert len(blank)==len(sample)==len(reports)==22
for r in [*blank.values(),*sample.values()]:assert not r.get('error') and not r['errors'],r
cards=[];manifest=[]
for name,r in reports.items():
 objects=[o for a in r['Areas']for s in a['Sections']for o in s['Objects']];overlay=all(o['Kind']=='Field'for o in objects);pages=blank[name]['result']['pages'];samplePages=sample[name]['result']['pages'];suffix='.sample'if overlay else '';kind='Date pentru formular pretipărit'if overlay else 'Formular cu texte și grafică'
 links=' · '.join(f'<a href="{name}.page-{i+1}.png">{i+1}</a>'for i in range(pages));sampleLinks=' · '.join(f'<a href="{name}.sample.page-{i+1}.png">{i+1}</a>'for i in range(samplePages))
 cards.append(f'<article><a href="{name}.html'+('?sample=1'if overlay else '')+f'"><img loading="lazy" src="{name}{suffix}.page-1.png" alt="{html.escape(name)}"></a><div class="info"><h2>{name}</h2><p>{kind} · {pages} pagini</p><p><a href="{name}.html">Șablon HTML gol</a> · <a href="{name}.html?sample=1">Șablon cu date de test</a></p><p><a href="{name}.static.html">HTML static gol</a> · <a href="{name}.sample.static.html">HTML static test</a></p><p><a href="{name}.pdf">PDF gol</a> · <a href="{name}.sample.pdf">PDF cu date de test</a></p><p>PNG gol: {links}</p><p>PNG test: {sampleLinks}</p></div></article>')
 manifest.append({'report':name,'source_sha256':r['source_sha256'],'html_sha256':hashlib.sha256((out/(name+'.html')).read_bytes()).hexdigest(),'source_objects':len(objects),'source_subreports':len(r['subreports']),'kind':'preprinted_overlay'if overlay else 'form','blank_pages':pages,'sample_pages':samplePages,'source_page_twips':r['print']})
(out/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2))
(out/'index.html').write_text('''<!doctype html><html lang="ro"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>22 șabloane CNAS — HTML</title><style>body{margin:0;background:#eef2f5;color:#182c3a;font:15px/1.5 Arial,sans-serif}header,main{max-width:1320px;margin:auto;padding:28px}h1{font-size:30px;margin:0 0 12px}header p{max-width:1100px}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(280px,1fr));gap:22px}article{background:white;border:1px solid #d5dfe6;border-radius:8px;overflow:hidden}article img{width:100%;height:330px;object-fit:contain;background:#fff;display:block}.info{padding:16px;border-top:1px solid #d5dfe6}h2{font-size:15px;overflow-wrap:anywhere;margin:0}a{color:#125684}p{margin:9px 0}.note{background:#fff3dc;padding:14px;border-left:4px solid #bd8621}</style></head><body><header><h1>Cele 22 de șabloane CNAS în HTML</h1><p>Documente autonome cu fonturi incluse, reconstruite din definițiile RPT. Se deschid local, fără Crystal Reports, Java, CDN sau conexiune la rețea. PDF-urile și PNG-urile de mai jos provin din HTML.</p><p class="note">8 șabloane conțin doar câmpurile pentru hârtie pretipărită. În varianta goală apar albe; miniaturile lor folosesc date sintetice. Fundalurile care lipsesc din RPT nu au fost inventate. Datele de test nu sunt valide pentru emitere.</p><p>La tipărire: scară 100%, fără adaptare la pagină și fără antet/subsol de browser. Conversia și comparația tehnică nu constituie certificare juridică sau declarație de identitate pixel cu pixel.</p><p><a href="README.md">Detalii și integrare</a> · <a href="comparison.json">Comparație cu exportul RPT</a> · <a href="manifest.json">Surse și amprente SHA-256</a></p></header><main class="grid">'''+''.join(cards)+'</main></body></html>')
shutil.copyfile(ROOT/'tools/cnas-html/README.md',out/'README.md')
# Ignore temporary sheets and prior archives. Every native page gets both variants.
files=[out/'index.html',out/'README.md',out/'manifest.json',out/'comparison.json',out/'validation.json',out/'sample-validation.json']
for row in manifest:
 name=row['report'];files.extend([out/(name+'.html'),out/(name+'.fixture.json'),out/(name+'.static.html'),out/(name+'.sample.static.html'),out/(name+'.pdf'),out/(name+'.sample.pdf')]);files.extend(out/(name+f'.page-{i+1}.png')for i in range(row['blank_pages']));files.extend(out/(name+f'.sample.page-{i+1}.png')for i in range(row['sample_pages']))
zipPath=out/'cnas-22-html-preview.zip'
with zipfile.ZipFile(zipPath,'w',zipfile.ZIP_DEFLATED)as z:
 for p in files:z.write(p,p.name)
with zipfile.ZipFile(zipPath)as z:assert z.testzip()is None
print(len(files),'files;',sum(r['blank_pages']for r in manifest),'blank pages;',zipPath.stat().st_size,'bytes;',zipPath)
