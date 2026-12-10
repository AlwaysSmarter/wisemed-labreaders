const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
let JSDOM;try{({JSDOM}=require('jsdom'))}catch{}
const source=fs.readFileSync(__dirname+'/app.js','utf8');
const formSource=fs.readFileSync(__dirname+'/docmed-forms.js','utf8');
const model=JSON.parse(fs.readFileSync(__dirname+'/../../siui/assets/treatment_form.json'));
function fn(name){const start=source.indexOf(`function ${name}(`);assert.ok(start>=0);return source.slice(source.slice(start-6,start)==='async '?start-6:start,source.indexOf('\n}',start)+2)}
for(const terminal of ['completed','unknown','failed'])test('treatment form to explicit confirmation: '+terminal,{skip:!JSDOM&&'Install jsdom to run DOM regression tests'},async()=>{
 const dom=new JSDOM('<div id="view-debug"></div>'),{window}=dom,document=window.document;
 const ops=[{name:'sendTreatmentForm',form:model,parameters:[]},{name:'confirmTreatmentForm',parameters:['formTypeCode','providerCode','stencilNo','cid','refID'].map(name=>({name,type:'string'}))}].map(op=>({...op,group:'tratament',service:'SiuiTreatmentFormWS',mutating:true}));
 const catalog={operations:[{name:'getPhysicianCatalogues',group:'general',service:'SiuiWS',parameters:[]},...ops],insurance_houses:[{code:'CAS-DJ',name:'Dolj'}],docmed_defaults:{providerCode:'123',providerInsuranceHouse:'CAS-DJ'}};
 const submitted=[],downloads=[];
 const ctx=vm.createContext({document,window,HTMLButtonElement:window.HTMLButtonElement,HTMLElement:window.HTMLElement,FormData:window.FormData,Blob,crypto:require('node:crypto').webcrypto,state:{currentView:'debug'},siuiDebugGeneration:0,api:async(path,options)=>{
  if(path.endsWith('/catalog'))return catalog;
  if(options?.method==='POST'){submitted.push({path,body:JSON.parse(options.body)});return {call:{id:'fixture'}};}
  if(path.includes('/calls/'))return {call:{status:terminal,result:submitted.length===1?{treatment:{refID:'REF-123'}}:{file:{path:'/pdf',size:10}}}};
  throw Error(path);
 },escapeHtml:s=>String(s).replaceAll('&','&amp;').replaceAll('"','&quot;').replaceAll('<','&lt;').replaceAll('>','&gt;'),downloadSIUIFile:async file=>downloads.push(file.path),downloadSIUIBlob(){},showToast(){},setTimeout,renderInvoiceDashboard(){}});
 vm.runInContext(formSource.replaceAll('export ','')+'\n'+['loadSIUIDebug','bindAsyncClick','bindAsyncSubmit','resolveActionButton','setButtonLoading','setSIUIResult'].map(fn).join('\n'),ctx);
 await ctx.loadSIUIDebug();document.querySelector('#siui-debug-tratament').click();
 const values={providerCode:'123',providerName:'Test',insuranceHouse:'CAS-DJ',contractNo:'1',contractType:'CLIN',formDate:'2026-12-10',formType:'J05AP',stencilNo:'AB123',AppID:'form-1',medicalSheetDate:'2026-12-10',pid:'1000000000000',cid:'12345678901234567890',schemaCode:'J05AP.26-G4-E',treatmentState:'0',startDate:'2026-12-10',endDate:'2027-03-04'};
 let form=document.querySelector('#siui-operation-form form');assert.equal(form.querySelector('[name=xmlForm]'),null);assert.equal(form.elements.AppKey.required,false);
 for(const [name,value]of Object.entries(values))form.elements[name].value=value;
 form.dispatchEvent(new window.Event('submit',{cancelable:true}));await new Promise(resolve=>setImmediate(resolve));
 assert.equal(submitted.length,1);assert.equal(submitted[0].body.fields.therapeuticalForm.schemaCode,'J05AP.26-G4-E');assert.ok(!submitted[0].body.parameters);
 const button=document.querySelector('#siui-download-area button');
 if(terminal==='completed'){
  assert.match(button.textContent,/Pregătește confirmarea/);button.click();
  assert.equal(submitted.length,1,'preparing must not confirm automatically');
  form=document.querySelector('#siui-operation-form form');
  for(const [name,value]of Object.entries({refID:'REF-123',formTypeCode:'J05AP',providerCode:'123',cid:values.cid,stencilNo:'AB123'}))assert.equal(form.elements[name].value,value);
  form.dispatchEvent(new window.Event('submit',{cancelable:true}));await new Promise(resolve=>setImmediate(resolve));
  assert.match(submitted[1].path,/confirmTreatmentForm$/);assert.equal(submitted[1].body.parameters.refID,'REF-123');
  document.querySelector('#siui-download-area button').click();await new Promise(resolve=>setImmediate(resolve));assert.deepEqual(downloads,['/pdf']);
 }else assert.equal(button,null,'failed/unknown transmission cannot offer confirmation');
 dom.window.close();
});
