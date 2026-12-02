const {JSDOM}=require('jsdom'),{test}=require('node:test'),assert=require('node:assert/strict'),fs=require('fs');
async function setup({remote=false,state='completed',certificate='CARD-CERT',valid=true}={}){
 const calls=[];
 const request=async(path,method,body)=>{
  calls.push({path,method,body});
  if(path==='settings')return {sdk_order:['2.0.0.4'],um_host:'localhost',um_port:443};
  if(path==='health')return {available_sdks:['2.0.0.4']};
  if(path==='operations')return {id:'card-job'};
  if(path==='jobs/card-job/report')return {state,response:{ok:state==='completed',data:{selected_signing_certificate:certificate}},other_sdks:[]};
  if(path.includes('/results'))return {items:[],next_offset:0};
  if(path.startsWith('events?'))return {items:[],cursor:0};
  if(path==='sign/verify')return {valid,cryptographic_valid:valid,cnas_acceptance_checked:false};
  return {};
 };
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8'),{url:'http://localhost/ecard/',runScripts:'dangerously',beforeParse(w){
  if(remote)Object.defineProperty(w,'parent',{value:{wiseMEDECardRequest:async(...a)=>({ok:true,status:200,data:await request(...a)})}});
  w.fetch=async(url,o={})=>({ok:true,status:200,json:async()=>request(url.replace('/api/ecard/',''),o.method,o.body?JSON.parse(o.body):undefined)});
 }});
 await new Promise(r=>setImmediate(r));const $=id=>dom.window.document.getElementById(id);
 $('verify-text').value='exact text\n';$('verify-signature').value='CMS';$('verify-certificate').value='STALE-CERT';$('verify-key').value='STALE-KEY';$('verify-card-type').value='mai';
 return {dom,$,calls};
}
for(const remote of [false,true])test(`current card verification uses fresh selected certificate (${remote?'WSM':'local'})`,async()=>{
 const {dom,$,calls}=await setup({remote});try{
 await $('verify-card-button').onclick();
 const op=calls.find(c=>c.path==='operations').body.request;
 assert.equal(op.operation,'certificates');assert.equal(op.certificate,'mai');assert.equal(op.confirm,undefined);
 const v=calls.find(c=>c.path==='sign/verify').body;
 assert.equal(v.certificate_base64,'CARD-CERT');assert.equal(v.public_key_pem,'');assert.equal(v.text,'exact text\n');
 assert.match($('verify-result').textContent,/criptografică este corectă/);assert.match($('verify-result').textContent,/current_card/);
 assert.equal($('verify-card-button').disabled,false);
 }finally{dom.window.close();}
});
for(const options of [{state:'failed'},{state:'cancelled'},{certificate:''}])test(`certificate read fails closed ${JSON.stringify(options)}`,async()=>{
 const {dom,$,calls}=await setup(options);try{await $('verify-card-button').onclick();assert(!calls.some(c=>c.path==='sign/verify'));assert.match($('verify-result').textContent,/nu a reușit/);assert.equal($('verify-card-button').disabled,false);}finally{dom.window.close();}
});
test('invalid signature remains a failure with a successfully read card',async()=>{
 const {dom,$}=await setup({valid:false});try{await $('verify-card-button').onclick();assert.match($('verify-result').textContent,/criptografică a eșuat/);}finally{dom.window.close();}
});
test('queued certificate read preserves input and blocks duplicate operations',async()=>{
 const {dom,$,calls}=await setup({state:'queued'});try{
 await $('verify-card-button').onclick();$('verify-text').value='edited';await $('verify-card-button').onclick();
 assert.equal(calls.filter(c=>c.path==='operations').length,1);assert.equal($('start').disabled,true);
 await dom.window.finishCardVerification('card-job',{state:'completed',response:{ok:true,data:{selected_signing_certificate:'FRESH'}}});
 assert.equal(calls.find(c=>c.path==='sign/verify').body.text,'exact text\n');
 }finally{dom.window.close();}
});
