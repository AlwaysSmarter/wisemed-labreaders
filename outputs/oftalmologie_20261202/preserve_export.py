import zipfile,pathlib,copy,json,re
from lxml import etree as E
import openpyxl
out=pathlib.Path(__file__).parent
source=pathlib.Path('/Users/raduichim/Downloads/export_excel_.0.38106700 1796164598.xlsx')
dest=out/'Preturi_WiseMED_mapare_CNAS.xlsx'
ns={'m':'http://schemas.openxmlformats.org/spreadsheetml/2006/main'}
qn=lambda s:'{'+ns['m']+'}'+s
with zipfile.ZipFile(source) as src,zipfile.ZipFile(out/'mapped_artifact.xlsx') as authored:
 original=E.fromstring(src.read('xl/worksheets/sheet1.xml'))
 edited=E.fromstring(authored.read('xl/worksheets/sheet1.xml'))
 strings=[]
 if 'xl/sharedStrings.xml' in authored.namelist():
  strings=[''.join(si.itertext()) for si in E.fromstring(authored.read('xl/sharedStrings.xml'))]
 ac={c.get('r'):c for c in edited.findall('.//m:sheetData/m:row/m:c',ns)}
 rows={int(r.get('r')):r for r in original.findall('m:sheetData/m:row',ns)}
 for rn in range(2,204):
  row=rows[rn]
  for col in ['C','D','R','U','Z']:
   ref=f'{col}{rn}';cell=next((c for c in row if c.get('r')==ref),None);new=ac.get(ref)
   if cell is None:
    cell=E.Element(qn('c'),r=ref)
    for i,c in enumerate(row):
     if openpyxl.utils.cell.coordinate_from_string(c.get('r')) and openpyxl.utils.column_index_from_string(re.sub('[0-9]','',c.get('r')))>openpyxl.utils.column_index_from_string(col):row.insert(i,cell);break
    else:row.append(cell)
   for child in list(cell):
    if child.tag in [qn('v'),qn('is'),qn('f')]:cell.remove(child)
   cell.attrib.pop('t',None)
   if new is not None:
    typ=new.get('t')
    if typ=='s':
     cell.set('t','inlineStr');i=E.SubElement(cell,qn('is'));E.SubElement(i,qn('t')).text=strings[int(new.find(qn('v')).text)]
    else:
     if typ:cell.set('t',typ)
     for child in new:
      if child.tag in [qn('v'),qn('is'),qn('f')]:cell.append(copy.deepcopy(child))
 data=E.tostring(original,encoding='UTF-8',xml_declaration=True,standalone=True)
 with zipfile.ZipFile(dest,'w',zipfile.ZIP_DEFLATED) as z:
  for item in src.infolist():z.writestr(item,data if item.filename=='xl/worksheets/sheet1.xml' else src.read(item.filename))
with zipfile.ZipFile(source) as a,zipfile.ZipFile(dest) as b:
 changed=[n for n in a.namelist() if a.read(n)!=b.read(n)]
 assert changed==['xl/worksheets/sheet1.xml'],changed
before=openpyxl.load_workbook(source);after=openpyxl.load_workbook(dest)
assert before.sheetnames==after.sheetnames
records=json.load(open(out/'mapping.json'))
expected={x['row']:x for x in records}
changes=0
for sa,sb in zip(before,after):
 assert (sa.max_row,sa.max_column)==(sb.max_row,sb.max_column)
 for row in sa:
  for a in row:
   b=sb[a.coordinate];within=sa.title=='Preturi WiseMED' and a.row>=2 and a.column_letter in ['C','D','R','U','Z']
   if not within:assert a.value==b.value,(sa.title,a.coordinate,a.value,b.value)
   assert a.style_id==b.style_id,(sa.title,a.coordinate,'style')
   if a.value!=b.value:changes+=1
s=after['Preturi WiseMED']
for rn,m in expected.items():
 assert s[f'C{rn}'].value=='CAS'
 assert s[f'D{rn}'].value is None and s[f'R{rn}'].value is None
 assert s[f'U{rn}'].value==m['points']
 assert s[f'Z{rn}'].value==m['code']
 assert m['code'] is None or s[f'Z{rn}'].data_type=='s'
print(json.dumps({'changed_package_parts':changed,'changed_cells':changes,'untouched_sheets':12,'rows':len(records),'mapped':sum(m['code'] is not None for m in records),'output':str(dest)},ensure_ascii=False))
