const {JSDOM}=require('jsdom'),{test}=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs');
const html=fs.readFileSync(__dirname+'/index.html','utf8');
const tick=()=>new Promise(resolve=>setImmediate(resolve));
const contract={cif:'CIF-DEMO',cui:'CUI-DEMO',number:'CONTRACT-DEMO',date:'2026-01-01',house:'CAS-DEMO',provider_type:'PAR'};
const patient={cnp:'CNP-DEMO',cid:'99999999999999999999',card_number:'CARD-DEMO',last_name:'TEST',first_name:'PATIENT'};
async function open(){
 const calls=[],items=[];
 const dom=new JSDOM(html,{url:'http://localhost/ecard/',runScripts:'dangerously',beforeParse(w){
  w.confirm=()=>true;
  w.fetch=async(url,options={})=>{
   const path=url.replace('/api/ecard/',''),method=options.method||'GET',body=options.body?JSON.parse(options.body):undefined;calls.push({path,method,body});let result={};
   if(path==='settings')result={sdk_order:['2.0.0.4'],reader_name:'',um_host:'umceas.siui.ro',um_port:443};
   else if(path==='health')result={available_sdks:['2.0.0.4'],draft_scope:'test-scope'};
   else if(path.startsWith('events'))result={items:[],cursor:0};
   else if(path==='debug/profiles'){
    if(method==='POST'){const entry={...body,id:body.kind+'-1'};const n=items.findIndex(v=>v.id===entry.id);if(n>=0)items[n]=entry;else items.push(entry);result={ok:true,profile:entry};}
    else if(method==='DELETE'){items.splice(items.findIndex(v=>v.id===body.id),1);result={ok:true};}
    else result={items:JSON.parse(JSON.stringify(items))};
   }
   return {ok:true,json:async()=>result};
  };
 }});await tick();await tick();return {dom,calls,items,$:id=>dom.window.document.getElementById(id)};
}
test('debug saves and reloads every contract and patient field without executing a card operation',async()=>{
 const x=await open();try{
  for(const [key,value]of Object.entries(contract))x.$('c_'+key).value=value;
  x.$('save-contract').click();await tick();await tick();
  assert.deepEqual(x.calls.find(c=>c.method==='POST').body,{kind:'contract',contract});
  for(const key of Object.keys(contract))x.$('c_'+key).value='';
  x.$('confirm').checked=true;x.$('load-contract').click();
  for(const [key,value]of Object.entries(contract))assert.equal(x.$('c_'+key).value,value);
  assert.equal(x.$('confirm').checked,false);
  for(const [id,key]of [['cnp','cnp'],['cid','cid'],['patient-card','card_number'],['patient-last-name','last_name'],['patient-first-name','first_name']])x.$(id).value=patient[key];
  x.$('pinvalue').value='NEVER-SAVE';x.$('save-patient').click();await tick();await tick();x.$('cid').value='';x.$('patient-last-name').value='';x.$('load-patient').click();
  assert.equal(x.$('cid').value,patient.cid);assert.equal(x.$('patient-last-name').value,'TEST');
  assert.ok(!JSON.stringify(x.calls).includes('NEVER-SAVE'));
  assert.ok(!x.calls.some(c=>c.path==='operations'||c.path==='jobs'));
  x.$('delete-contract').click();await tick();await tick();assert.equal(x.$('saved-contract').options.length,1);
 }finally{x.dom.window.close();}
});
test('refresh shows API-created profiles without overwriting the form or injecting markup',async()=>{
 const x=await open();try{
  x.$('c_number').value='unsaved';x.items.push({id:'remote-1',kind:'contract',contract:{...contract,number:'<img src=x onerror=alert(1)>'}});
  x.$('refresh-profiles').click();await tick();await tick();
  assert.equal(x.$('saved-contract').options.length,2);assert.equal(x.$('c_number').value,'unsaved');assert.equal(x.$('saved-contract').querySelectorAll('img').length,0);
  x.$('saved-contract').value='remote-1';x.$('saved-contract').dispatchEvent(new x.dom.window.Event('change'));x.$('load-contract').click();assert.equal(x.$('c_number').value,'<img src=x onerror=alert(1)>');
 }finally{x.dom.window.close();}
});
