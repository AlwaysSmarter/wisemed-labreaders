const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const capabilities = require('./godex-capabilities.js');
function select(value, values) { return {value,options:values.map(value=>({value})),disabled:false,title:''}; }
test('GODEX disables unsupported symbologies and restores Zebra choices', () => {
 const control=select('B1',['B1','B3','BQ','BD','BT']);
 capabilities.apply(control,'othercfg_printer_barcode','B1',true);
 assert.equal(control.value,'B3');
 assert.deepEqual(control.options.map(o=>o.disabled),[true,false,false,false,true]);
 capabilities.apply(control,'othercfg_printer_barcode','B3',false);
 assert.ok(control.options.every(o=>!o.disabled));
});
test('GODEX disables only unsupported per-type parameters', () => {
 for (const [type,key,disabled] of [['B3','g',true],['B3','e',false],['BC','e',true],['BQ','qm',false],['BQ','ec',false],['B7','ce',false],['BX','ce',true],['BX','dmq',true],['BF','nmod',false],['BR','sym',false],['BZ','pct',true]]) {
  const control=select('Y',['N','Y']);
  capabilities.apply(control,'othercfg_print_bcodeopt_'+key,type,true);
  assert.equal(control.disabled,disabled,`${type}/${key}`);
 }
 const radius={value:'4'};
 capabilities.apply(radius,'othercfg_print_tubecode_boxr','B3',true);
 assert.equal(radius.disabled,true); assert.equal(radius.value,'0');
 capabilities.apply(radius,'othercfg_print_tubecode_boxr','B3',false);
 assert.equal(radius.disabled,false);
});
test('all visible printer types are classified; every enabled type has a Go renderer',()=>{
 const source=fs.readFileSync(__dirname+'/app.js','utf8');
 const match=source.match(/const BARCODE_TYPE_OPTIONS = (\[[\s\S]*?\n\]);/);
 const all=Array.from(vm.runInNewContext(match[1]), ([code])=>code);
 assert.equal(all.length,29);
 const backend=fs.readFileSync(__dirname+'/../../barcodeprinter/ezpl_barcode.go','utf8');
 for(const type of capabilities.types) { assert.ok(all.includes(type)); assert.ok(backend.includes('"'+type+'"'),type); }
 assert.deepEqual(all.filter(t=>!capabilities.types.includes(t)),['B1','B4','B5','BB','BI','BJ','BL','BS','BT']);
});
test('settings panel applies capabilities using controls rather than label wrappers',()=>{
 const source=fs.readFileSync(__dirname+'/app.js','utf8');
 const start=source.indexOf('function applyBarcodeFieldVisibility(');
 const end=source.indexOf('\nfunction ',start+1);
 const controls=[
  {...select('godexezpl',['zebrazpl','godexezpl']),dataset:{baseKey:'bcp_type'}},
  {...select('B1',['B1','B3','BQ']),dataset:{baseKey:'othercfg_printer_barcode'}},
  {...select('Y',['N','Y']),dataset:{baseKey:'othercfg_print_bcodeopt_g'}},
  {value:'4',dataset:{baseKey:'othercfg_print_tubecode_boxr'}},
 ];
 const fields=[{dataset:{showFor:'B3'}},{dataset:{showFor:'BQ'}}];
 const panel={
  querySelector(selector){
   assert.ok(selector.includes('[data-setting-key]'));
   return controls.find(c=>selector.includes('"'+c.dataset.baseKey+'"'));
  },
  querySelectorAll(selector){return selector==='.barcode-field'?fields:controls;},
 };
 const ctx=vm.createContext({els:{settingsPanelAnalytes:panel},GodexCapabilities:capabilities,isPostaRomanaBarcodeProfile:()=>false});
 vm.runInContext(source.slice(start,end)+'; applyBarcodeFieldVisibility();',ctx);
 assert.equal(controls[1].value,'B3');assert.equal(controls[2].disabled,true);assert.equal(controls[2].value,'N');
 assert.equal(controls[3].value,'0');assert.equal(fields[0].hidden,false);assert.equal(fields[1].hidden,true);
 controls[0].value='zebrazpl';vm.runInContext('applyBarcodeFieldVisibility()',ctx);
 assert.equal(controls[2].disabled,false);assert.ok(controls[1].options.every(o=>!o.disabled));
});
