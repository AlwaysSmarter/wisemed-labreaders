import fs from 'node:fs/promises';
import {FileBlob,SpreadsheetFile} from '@oai/artifact-tool';
const dir=new URL('.',import.meta.url).pathname;
const wb=await SpreadsheetFile.importXlsx(await FileBlob.load('/Users/raduichim/Downloads/export_excel_.0.38106700 1796164598.xlsx'));
const sh=wb.worksheets.getItem('Preturi WiseMED');
if(process.argv.includes('--preview')){
 for(const [suffix,range] of [['left','A1:E8'],['right','R1:Z8']]){const p=await wb.render({sheetName:sh.name,range,scale:1,format:'png'});await fs.writeFile(dir+'before_'+suffix+'.png',new Uint8Array(await p.arrayBuffer()));}
 console.log((await wb.inspect({kind:'sheet',include:'id,name',maxChars:1500})).ndjson);
}else{
 const mapping=JSON.parse(await fs.readFile(dir+'mapping.json','utf8'));
 sh.getRange('C2:C203').values=[['CAS']];
 for(const col of ['D','R','U','Z'])sh.getRange(`${col}2:${col}203`).clear({applyTo:'contents'});
 for(const m of mapping.filter(x=>x.code)){sh.getRange('U'+m.row).values=[[m.points]];sh.getRange('Z'+m.row).values=[[m.code]];}
 wb.recalculate();
 for(const [suffix,range] of [['left','B94:E110'],['right','R94:Z110']]){const p=await wb.render({sheetName:sh.name,range,scale:1,format:'png'});await fs.writeFile(dir+'after_'+suffix+'.png',new Uint8Array(await p.arrayBuffer()));}
 await (await SpreadsheetFile.exportXlsx(wb)).save(dir+'mapped_artifact.xlsx');
 console.log((await wb.inspect({kind:'table',range:"'Preturi WiseMED'!U94:Z110",tableMaxRows:17,tableMaxCols:6,maxChars:2000})).ndjson);
}
