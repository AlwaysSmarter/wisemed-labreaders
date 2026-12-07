#!/usr/bin/env python3
"""One-time conversion of extracted RPT definitions to portable layout data (no SAP at runtime)."""
import argparse,hashlib,json,re,xml.etree.ElementTree as ET
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
def xml(path):
 r=ET.parse(path).getroot()
 for n in r.iter():n.tag=n.tag.split('}')[-1]
 return r
LISTS={'Areas','Sections','Objects','Paragraphs','Elements','ConditionFormulas','TabStops','Links'}
def convert(n):
 if n.tag in LISTS:return [convert(c) for c in n]
 if not len(n):
  t=n.text or ''
  if t in ('true','false'):return t=='true'
  if re.fullmatch(r'-?\d+(\.\d+)?',t) and n.tag not in ('Text','Name','DataSource','ObjectName','Value'):return float(t) if '.' in t else int(t)
  return t
 return {c.tag:convert(c) for c in n}
def data(p):
 r=xml(p);formulas={};fields={};special={}
 for n in r.iter('Field'):
  typ=n.attrib.get('{http://www.w3.org/2001/XMLSchema-instance}type','');name=n.findtext('Name')
  if typ.endswith('FormulaField'):formulas[name]={'text':n.findtext('Text',''),'type':n.findtext('Type')}
  elif typ.endswith('DBField'):fields[n.findtext('TableAlias')+'.'+name]=n.findtext('Type')
  elif typ.endswith('SpecialField'):special[name]=convert(n)
 return dict(formulas=formulas,fields=fields,special=special,groups=convert(r.find('Groups')) if r.find('Groups') is not None else {},recordFilter=r.findtext('RecordFilter/Text',''))
def main():
 ap=argparse.ArgumentParser();ap.add_argument('--definitions',default=str(ROOT/'tmp/cnas-html/definitions'));ap.add_argument('--rpt',default='/Users/raduichim/Downloads/Reports');a=ap.parse_args();d=Path(a.definitions)
 out=ROOT/'readersv3/modules/siui/assets/reports';reports={}
 for p in sorted(Path(a.rpt).glob('*.rpt')):
  stem=p.stem;r=convert(xml(d/(stem+'.xml')));r.update(data(d/(stem+'.data.xml')));r['print']=convert(xml(d/(stem+'.print.xml')));r['id']=stem;r['source_sha256']=hashlib.sha256(p.read_bytes()).hexdigest();r['subreports']={}
  for sp in d.glob(stem+'--*.xml'):
   if '.data.' in sp.name:continue
   sub=convert(xml(sp));sub.update(data(sp.with_suffix('.data.xml')));r['subreports'][sp.stem.split('--',1)[1]]=sub
  db=xml(d/(stem+'.database.xml'))
  for table in db.findall('.//Table'):
   alias=table.findtext('Alias') or table.findtext('Name')
   for f in table.findall('.//Field'):
    if f.findtext('Name'):r['fields'][alias+'.'+f.findtext('Name')]=f.findtext('Type')
  reports[stem]=r
 (out/'reports.json').write_text(json.dumps(reports,ensure_ascii=False,separators=(',',':')))
 print(len(reports),'reports;',sum(len(s['Objects']) for r in reports.values() for a in r['Areas'] for s in a['Sections']),'main objects')
if __name__=='__main__':main()
