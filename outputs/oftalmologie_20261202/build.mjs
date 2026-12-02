import fs from 'node:fs/promises';
import {Workbook, SpreadsheetFile} from '@oai/artifact-tool';
const dir=new URL('.',import.meta.url).pathname;
const d=JSON.parse(await fs.readFile('/tmp/ophthal_source.json','utf8'));
const date='2026-10-01';
const active=x=>(x.validFrom||'')<=date && (x.validTo||'9999-12-31')>=date;
const groups=new Set(d.OphthalGroups.filter(active).map(x=>x.serviceGroup));
const services=d.ClinicService.filter(x=>active(x)&&(groups.has(x.serviceGroup)||['1A','1C','6.03','7.06'].includes(x.code)));
const wb=Workbook.create();
const definitions=[['Oftalmologie',services.filter(x=>x.isConnectedService!=='true'&& !['6.03','7.06'].includes(x.code)), 'Consultații și proceduri; grupe legate explicit de OFTALMOLOGIE + consultațiile generale 1A/1C.'],['Servicii generale',services.filter(x=>['6.03','7.06'].includes(x.code)), 'Servicii fără serviceGroup în XML; includerea aici nu confirmă eligibilitatea contractuală.'],['Conexe - verificare',services.filter(x=>x.isConnectedService==='true'), 'Asociere tehnică prin grupa C; denumirile vizează chirurgie pediatrică/oncologică. Necesită verificare contractuală.']];
const counts=[];
for(const [name,ss,note] of definitions){
 const sh=wb.worksheets.add(name); sh.showGridLines=false;
 const rows=[];
 ss.sort((a,b)=>(a.isExam==='true'?0:1)-(b.isExam==='true'?0:1)||a.code.localeCompare(b.code,'ro',{numeric:true}));
 for(const s of ss){
  const packs=d.ClinSrvMedPack.filter(p=>p.service===s.code&&active(p)).sort((a,b)=>a.medSrvPack.localeCompare(b.medSrvPack));
  if(!packs.length)throw Error('Missing points '+s.code);
  for(const p of packs) rows.push([s.code,s.name,s.isExam==='true'?'Consultație':s.isConnectedService==='true'?'Conex':'Procedură',s.serviceGroup||'Fără grupă',p.medSrvPack,Number(p.points||0),Number(p.pointsSrg||0),Number(p.valueLei||0)]);
 }
 const end=9+rows.length;
 sh.getRange(`A1:I${end}`).format.font={name:'Helvetica Neue',size:10};
 sh.getRange('A:A').format.columnWidth=2.83203125;
 for(const [col,width] of Object.entries({B:13,C:82,D:16,E:19,F:15,G:14,H:17,I:14}))sh.getRange(`${col}:${col}`).format.columnWidth=width;
 sh.getRange('B2:I2').merge(); sh.getRange('B2').values=[['Servicii CNAS · Oftalmologie']]; sh.getRange('B2:I2').format.font={name:'Helvetica Neue',size:14,bold:true}; sh.getRange('B2:I2').format.borders={bottom:{style:'thin',color:'#A6A6A6'}};
 sh.getRange('B3:I3').merge(); sh.getRange('B3').values=[[name]];
 const notes=[`Sursă: NomenclatoareClinice_20261001.xml; înregistrări valabile la 01.10.2026. ${ss.length} coduri distincte.`,note,'Punctajele sunt reproduse din XML: points și pointsSrg sunt alternative, nu se însumează. Fără majorări calculate.','BAZA și MINIMAL sunt pe rânduri distincte. Asocierea din nomenclator nu înlocuiește personalizarea contractului.'];
 notes.forEach((v,i)=>{sh.getRange(`B${5+i}:I${5+i}`).merge();sh.getRange(`B${5+i}`).values=[[v]];sh.getRange(`B${5+i}:I${5+i}`).format.wrapText=true;sh.getRange(`B${5+i}:I${5+i}`).format.rowHeight=28;});
 sh.getRange('B9:I9').values=[['Cod','Denumire serviciu','Tip','Grupă','Pachet','Puncte (points)','Puncte (pointsSrg)','Valoare lei']];
 sh.getRange(`B10:I${end}`).values=rows;
 sh.tables.add(`B9:I${end}`,true,'T'+name.replace(/[^A-Za-z]/g,''));
 sh.getRange('B9:I9').format.fill='#F2F2F2';sh.getRange('B9:I9').format.font={name:'Helvetica Neue',size:10,bold:true,color:'#000000'};
 sh.getRange('B9:I9').format.horizontalAlignment='center';sh.getRange('B9:I9').format.wrapText=true;sh.getRange('B9:I9').format.rowHeight=30;
 sh.getRange(`B10:I${end}`).format.rowHeight=30; sh.getRange(`B10:I${end}`).format.verticalAlignment='center';sh.getRange(`C10:C${end}`).format.wrapText=true;
 sh.getRange(`G10:I${end}`).setNumberFormat('0.##');
 sh.freezePanes.freezeRows(9);
 counts.push({sheet:name,codes:ss.length,rows:rows.length});
}
wb.recalculate();
await (await SpreadsheetFile.exportXlsx(wb)).save(dir+'Servicii_Oftalmologie_CNAS_20261001.xlsx');
for(const [name] of definitions){const img=await wb.render({sheetName:name,range:'B2:I'+(name==='Servicii generale'?11:16),scale:1,format:'png'});await fs.writeFile(dir+name.replaceAll(' ','_')+'.png',new Uint8Array(await img.arrayBuffer()));}
console.log(JSON.stringify(counts));
