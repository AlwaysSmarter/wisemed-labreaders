// Run with NODE_PATH pointing to an installation of jsdom.
const {JSDOM}=require('jsdom');
const fs=require('node:fs');
const assert=require('node:assert/strict');
(async()=>{
 const dom=new JSDOM('<main></main>',{runScripts:'outside-only',url:'http://localhost'});
 const w=dom.window;let devices=[],calls=[];
 const shared=fs.readFileSync(require('node:path').join(__dirname,'../../localhttp/ui/app.js'),'utf8');
 const start=shared.indexOf('async function mountDashboard(sessionResp) {');
 const end=shared.indexOf('  loadWSSStatus()',start);
 let destination='';
 const loginWindow={location:{search:'?cash_register_login=1',replace:p=>{destination=p}}};
 const redirect=new Function('window','sessionResp',shared.slice(start,end).replace('async function mountDashboard(sessionResp) {',''));
 redirect(loginWindow,{authenticated:true,reader:{protocol:'cash-register'}});
 assert.equal(destination,'/cash-register/');

 const api=async(path,options={})=>{
  calls.push([path,options]);
  if(path.endsWith('/models'))return [{id:'',label:'Datecs'}];
  if(path.endsWith('/ports'))return ['COM1','COM2'];
  if(path.endsWith('/operations'))return [];
  if(path.endsWith('/devices')){if(options.method==='PUT')devices=JSON.parse(options.body);return devices.map(device=>({device}))}
  if(path.endsWith('/status'))return {device:path};
  if(path.endsWith('/find'))return {id:'find1',state:'completed',port:JSON.parse(options.body).port,matches:[]};
  throw Error(path);
 };
 w.eval(fs.readFileSync(require('node:path').join(__dirname,'../ui.js'),'utf8'));
 w.mountCashRegister(w.document.querySelector('main'),api);
 const tick=()=>new Promise(r=>setImmediate(r));await tick();
 const q=s=>w.document.querySelector(s),form=q('form');
 assert.equal(q('[data-action="find"]').disabled,true);
 assert.equal(form.elements.port.options.length,3);
 form.elements.port.value='COM1';form.elements.port.onchange();
 assert.equal(form.elements.name.value,'Casă COM1');
 const save=q('[type="submit"]');form.onsubmit({preventDefault(){},submitter:save});await tick();
 assert.equal(devices.length,1);assert.equal(devices[0].port,'COM1');
 assert.equal(q('[data-role="target"]').selectedOptions[0].textContent,'Casă COM1 / COM1');
 assert.equal(q('[data-action="find"]').disabled,false);
 q('[data-action="find"]').click();await tick();
 assert.equal(JSON.parse(calls.find(([p])=>p.endsWith('/find'))[1].body).port,'COM1');
 q('[data-action="new"]').click();await tick();
 assert.equal([...form.elements.port.options].find(o=>o.value==='COM1').disabled,true);
 form.elements.port.value='COM2';form.elements.port.onchange();
 form.onsubmit({preventDefault(){},submitter:save});await tick();
 assert.equal(devices.length,2);
 const target=q('[data-role="target"]');assert.equal(target.selectedOptions[0].textContent,'Casă COM2 / COM2');
 q('[data-action="status"]').click();await tick();
 assert.ok(calls.some(([p])=>p==='/api/cash-register/devices/casa-COM2/status'));
 q('[data-role="operation"]').value='previous';target.value='casa-COM1';target.onchange();
 assert.equal(q('[data-role="operation"]').value,'');
 q('[data-action="status"]').click();await tick();
 assert.ok(calls.some(([p])=>p==='/api/cash-register/devices/casa-COM1/status'));
 console.log('PASS: COM refresh, save, assigned-port exclusion, detection and Debug routing');
 dom.window.close();
})().catch(e=>{console.error(e);process.exitCode=1});
