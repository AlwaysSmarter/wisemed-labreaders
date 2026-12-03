const {JSDOM}=require('jsdom');
const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const html=fs.readFileSync(__dirname+'/index.html','utf8');
async function setup(remote=false,state='completed',tokenResult=false){
 const calls=[];
 async function request(path,method='GET',body){
  calls.push({path,method,body});
  if(path==='settings')return {sdk_order:['2.0.0.4'],reader_name:'',um_host:'umceas.siui.ro',um_port:443};
  if(path==='health')return {available_sdks:['2.0.0.4']};
  if((path==='jobs'||path==='operations')&&method==='POST')return {id:'job-1'};
  if(path==='jobs/job-1/report')return {state,used_sdk:'2.0.0.4',response:{ok:state==='completed',data:[],error:state==='failed'?{code:'sdk_error'}:null},other_sdks:[],events:[],errors:[]};
  if(tokenResult&&path.startsWith('jobs/job-1/results'))return {items:[{ok:true,data:{received:true,offline:false,token:'TEST-TOKEN'}}],next_offset:1};
  if(path.startsWith('jobs/job-1/results'))return path.includes('offset=20')?{items:[{id:'21',ok:true,data:'last'}],next_offset:21}:{items:Array.from({length:20},(_,i)=>({id:String(i+1),ok:true,data:i===0?'<img src=x onerror=alert(1)>':'result'})),next_offset:20};
  return {ok:true};
 }
 const dom=new JSDOM(html,{url:'http://localhost/ecard/',runScripts:'dangerously',beforeParse(w){
  if(remote)Object.defineProperty(w,'parent',{value:{wiseMEDECardRequest:async(...args)=>({ok:true,status:200,data:await request(...args)})}});
  w.fetch=async(url,o={})=>({ok:true,status:200,json:async()=>request(url.replace('/api/ecard/',''),o.method,o.body?JSON.parse(o.body):undefined)});
 }});
 await new Promise(r=>setImmediate(r));return {dom,calls,$:id=>dom.window.document.getElementById(id)};
}
for(const remote of [false,true])test(`enrollment confirmation and automatic inline results (${remote?'WSM':'local'})`,async()=>{
 const {dom,calls,$}=await setup(remote);
 try{
 $('operation').value='enroll';$('operation').onchange();
 await $('start').onclick();assert(!calls.some(c=>c.path==='operations'));assert.match($('result-status').textContent,/Bifați confirmarea/);
 $('confirm').checked=true;await $('start').onclick();
 assert.equal(calls.find(c=>c.path==='operations').body.request.confirm,true);
 assert(!calls.some(c=>c.path==='jobs/job-1/start'));
 assert(calls.some(c=>c.path==='jobs/job-1/report'));
 assert.equal($('results').children.length,20);assert.equal($('download'),null);
 assert.match($('results').textContent,/<img/);assert.equal($('results').querySelector('img'),null);
 assert.equal($('results-more').hidden,false);await $('results-more').onclick();assert.equal($('results').children.length,21);assert.equal($('results-more').hidden,true);
 assert.equal($('confirm').checked,false);assert.equal($('start').disabled,false);
 }finally{dom.window.close()}
});
test('debug enrollment checkbox sets explicit operation confirmation',async()=>{
 const {dom,calls,$}=await setup();
 try{
 $('endpoint').value=[...$('endpoint').options].find(o=>o.textContent.startsWith('Job: enroll')).value;
 $('endpoint').onchange();assert.match($('endpoint-confirm-label').textContent,/enroll/);
 await $('endpoint-send').onclick();assert(!calls.some(c=>c.path==='jobs'));
 $('endpoint-confirm').checked=true;await $('endpoint-send').onclick();
 assert.equal(calls.find(c=>c.path==='jobs').body.confirm,true);assert.match($('endpoint-response').textContent,/HTTP 200/);assert.equal($('endpoint-confirm').checked,false);
 }finally{dom.window.close()}
});
test('failed jobs display available partial results',async()=>{
 const {dom,$}=await setup(false,'failed');
 try{await $('start').onclick();assert.match($('result-status').textContent,/failed.*sdk_error/);assert.equal($('results').children.length,20)}finally{dom.window.close()}
});

for(const remote of [false,true])test(`explicit token operation (${remote?'WSM':'local'})`,async()=>{
 const {dom,calls,$}=await setup(remote,'completed',true);
 try{
 $('c_cif').value='123';$('operation').value='token';$('operation').onchange();
 assert.equal($('operation-confirmation').hidden,true);
 assert.equal($('card-fields').hidden,true);
 await $('start').onclick();
 const req=calls.find(c=>c.path==='operations').body.request;
 assert.equal(req.operation,'token');assert.equal(req.contract.cif,'123');
 assert.match($('results').textContent,/TEST-TOKEN/);
 assert(!calls.some(c=>c.path==='debug/profiles'&&c.method==='POST'));
 assert(calls.some(c=>c.path==='jobs/job-1/report'));
 assert([...$('endpoint').options].some(o=>o.textContent.startsWith('Job: token')));
 }finally{dom.window.close()}
});

test('timing summary renders durations and stages without HTML interpretation',async()=>{
 const {dom,$}=await setup();try{
 dom.window.renderTiming({total_ms:1234,queue_ms:10,successful_items:21,input_observations:1,um_request_count:1,stages:[{stage:'<img src=x>',count:21,total_ms:600,max_ms:30,failed:0}]});
 assert.match($('timing-summary').textContent,/1.234 s/);assert.match($('timing-summary').textContent,/21/);assert.equal($('timing-summary').querySelector('img'),null);
 dom.window.renderTiming(null);assert.equal($('timing-summary').textContent,'');
 }finally{dom.window.close()}
});

test('fast signing is a saved terminal setting, not a per-request switch',async()=>{
 const {dom,calls,$}=await setup();try{
 assert.equal($('fast-signing').checked,false);assert.equal($('reuse-signing-certificate'),null);
 $('fast-signing').checked=true;assert.equal($('skip-signature-verification').checked,false);$('skip-signature-verification').checked=true;await $('save').onclick();
 assert.equal(calls.find(c=>c.path==='settings'&&c.method==='PUT').body.skip_signature_verification,true);
 assert.equal(calls.find(c=>c.path==='settings'&&c.method==='PUT').body.fast_signing,true);
 $('operation').value='sign';assert.equal(dom.window.request().reuse_signing_certificate,undefined);
 }finally{dom.window.close();}
});
