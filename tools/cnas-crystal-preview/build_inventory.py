from pathlib import Path
import xml.etree.ElementTree as ET,json,re,argparse
parser=argparse.ArgumentParser();parser.add_argument('--wisemed',required=True);parser.add_argument('--output');args=parser.parse_args()
w=Path(args.wisemed).resolve();go=Path(__file__).resolve().parents[2];out=Path(args.output) if args.output else go/'outputs/cnas-audit-20261207';out.mkdir(parents=True,exist_ok=True)
NS='{http://www.w3.org/2001/XMLSchema}'
files=list((w/'libs/cnas/validation2026').glob('*Request.xsd'))+[w/'libs/cnas/siui/StructuriValidare'/x for x in ['ClinicSpecialityServicesValidateRequest.xsd','ParaclinicServicesValidateRequest.xsd']]+[w/'libs/cnas/sipe/xsd/PhysicianDrugPERequest.xsd',go/'readersv3/modules/siui/assets/schemas/validation/PEBarcode.xsd']
files+=list((go/'readersv3/modules/siui/assets/schemas/docmed').glob('*Request.xsd'))
sources=[w/'libs/cnas/CnasValidationXML.php',w/'apps/base/modules/cnas/MP_base_FiseCnasComm.php',w/'apps/base/modules/retete/MP_base_FiseRetete.php']
sourceLines={str(p.relative_to(w)):p.read_text().splitlines() for p in sources}
rows=[]
for file in files:
 roots={};types={};elems={}
 def load(p):
  p=p.resolve()
  if p in roots:return
  r=ET.parse(p).getroot();roots[p]=r
  for e in r.findall(NS+'include')+r.findall(NS+'import'):
   if e.get('schemaLocation') and (p.parent/e.get('schemaLocation')).exists():load(p.parent/e.get('schemaLocation'))
  for n in r:
   if n.tag in [NS+'complexType',NS+'simpleType'] and n.get('name'):types[n.get('name')]=n
   if n.tag==NS+'element' and n.get('name'):elems[n.get('name')]=n
 load(file)
 def children_type(t,seen):
  if t is None:return [],[]
  attrs=list(t.findall(NS+'attribute'));children=[]
  for holder in [t]+list(t.findall(NS+'complexContent'))+list(t.findall(NS+'simpleContent')):
   for e in holder:
    if e.tag in [NS+'extension',NS+'restriction']:
     base=e.get('base','').split(':')[-1]
     if base not in seen:
      a,c=children_type(types.get(base),seen|{base});attrs+=a;children+=c
     a,c=children_type(e,seen);attrs+=a;children+=c
    if e.tag in [NS+'sequence',NS+'choice',NS+'all']:
     def direct_elements(group):
      for n in group:
       if n.tag==NS+'element':yield n
       elif n.tag in [NS+'sequence',NS+'choice',NS+'all']:yield from direct_elements(n)
     children.extend(direct_elements(e))
  return attrs,children
 def walk(e,path,depth=0):
  if depth>8:return
  name=e.get('name') or e.get('ref','').split(':')[-1]
  if not name:return
  if e.get('ref'):e=elems.get(name,e)
  path=path+'/'+name
  t=e.find(NS+'complexType')
  if t is None:t=types.get(e.get('type','').split(':')[-1])
  attrs,children=children_type(t,set())
  for a in attrs:
   name=a.get('name');description=' '.join(' '.join(d.itertext()).strip() for d in a.findall('.//'+NS+'documentation'))
   mentions=[]
   for source,lines in sourceLines.items():
    for i,line in enumerate(lines,1):
     if re.search(r'(?:->'+re.escape(name)+r'\s*=|[\'\"]'+re.escape(name)+r'[\'\"]\s*=>)',line):mentions.append({'file':source,'line':i,'expression':line.strip()})
   rows.append({'schema':file.name,'scope':'DocMed transport; builder WiseMED absent or partial' if 'docmed' in str(file) else 'validation/prescription','path':path+'/@'+str(name),'required':a.get('use')=='required','type':a.get('type','inline restriction'),'description':description,'mapping_mentions':mentions,'review':'Mention is not proof of correct mapping; see narrative audit' if mentions else 'No explicit mapping found in audited builders; review applicability before submission'})
  for c in children:walk(c,path,depth+1)
 for e in ET.parse(file).getroot().findall(NS+'element'):walk(e,'')
# De-duplicate branches referenced more than once.
rows=list({(r['schema'],r['path']):r for r in rows}.values())
(out/'xsd-field-inventory.json').write_text(json.dumps({'date':'2026-12-07','note':'Static inventory of XSD request attributes including inherited types. An optional attribute can be clinically required. Source mentions are evidence for review, not certification. Unsupported branches must not be inferred from transport availability.','fields':rows},ensure_ascii=False,indent=2))
print(len(rows),'attribute paths inventoried across',len(files),'schemas')
