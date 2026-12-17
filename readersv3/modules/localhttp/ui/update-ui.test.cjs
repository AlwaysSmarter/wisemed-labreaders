const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync(__dirname+'/app.js','utf8');
function fn(name) {
 const start=source.indexOf(`function ${name}(`);
 assert.ok(start>=0);
 return source.slice(source.slice(start-6,start)==='async '?start-6:start,source.indexOf('\n}',start)+2);
}
function setup(extra={}) {
 const nodes={};
 const document={getElementById(id){return nodes[id] ||= {textContent:'',hidden:false,disabled:false,removeAttribute(name){delete this[name];}};}};
 const state={session:{user_type:0},currentView:'update',updatePageGeneration:1,updatePageRequest:false};
 const ctx=vm.createContext({document,state,els:{dashboardView:{hidden:false}},setTimeout:()=>1,clearTimeout(){},renderAppUpdateStatus(){},showToast(){},...extra});
 vm.runInContext(['renderUpdatePage','stopUpdatePagePolling','mountUpdatePage','requestAppUpdate','viewFromLocation','pathForView'].map(fn).join('\n'),ctx);
 return {ctx,state,nodes};
}
test('Update is a direct route in every reader/utility mode',()=>{
 for(const mode of ['aiMode','ecardMode','formatterMode','barcodeMode','utilityMode','reader']) {
  const {ctx,state}=setup({currentUIPath:()=>'/update'});state[mode]=true;
  assert.equal(ctx.viewFromLocation(),'update');assert.equal(ctx.pathForView('update'),'/update');
 }
});
test('download progress, phases and role restrictions are visible without interpreting release notes',()=>{
 const {ctx,state,nodes}=setup();
 ctx.renderUpdatePage({state:'downloading',message:'Se descarcă',busy:true,current_version:'1',latest_version:'2',percent:42,total_bytes:10485760,received_bytes:4404019,release_notes:'<img onerror=alert(1)>',run_mode:'service'});
 assert.equal(nodes['update-progress'].hidden,false);assert.equal(nodes['update-progress'].value,42);
 assert.match(nodes['update-bytes'].textContent,/42%/);assert.equal(nodes['update-install'].disabled,true);
 assert.equal(nodes['update-release-notes'].textContent,'<img onerror=alert(1)>');
 state.session.user_type=1;ctx.renderUpdatePage({state:'up_to_date'});
 assert.equal(nodes['update-check'].disabled,true);assert.equal(nodes['update-install'].disabled,true);
 assert.equal(nodes['update-progress'].hidden,true);
});
test('unknown download size is indeterminate and disabled automation is explicit',()=>{
 const {ctx,nodes}=setup();ctx.renderUpdatePage({state:'downloading',received_bytes:524288,total_bytes:0,enabled:false});
 assert.equal(nodes['update-progress'].value,undefined);assert.match(nodes['update-bytes'].textContent,/0.5 MB/);
 assert.match(nodes['update-schedule'].textContent,/dezactivate/);
});
test('manual requests use authenticated POST and suppress duplicate clicks',async()=>{
 let resolve,calls=[];
 const {ctx,state}=setup({api:(url,opts)=>{calls.push([url,opts]);return new Promise(r=>resolve=r);}});
 const first=ctx.requestAppUpdate('install');await ctx.requestAppUpdate('install');
 assert.equal(calls.length,1);assert.equal(calls[0][0],'/api/app-update/action');assert.equal(calls[0][1].method,'POST');
 assert.deepEqual(JSON.parse(calls[0][1].body),{action:'install'});
 resolve({status:{state:'checking',busy:true}});await first;assert.equal(state.updatePageRequest,false);
});
test('leaving Update invalidates late polling responses',async()=>{
 let resolve;const {ctx,state,nodes}=setup({api:()=>new Promise(r=>resolve=r)});
 ctx.mountUpdatePage();const text=nodes['update-phase'].textContent;
 ctx.stopUpdatePagePolling();state.currentView='overview';resolve({state:'error',message:'late'});
 await new Promise(r=>setImmediate(r));assert.equal(nodes['update-phase'].textContent,text);
});
test('restart disconnect keeps polling and explains reconnection',async()=>{
 let timers=0;const {ctx,state,nodes}=setup({api:async()=>{throw new Error('offline')},setTimeout:()=>++timers});
 state.appUpdateStatus={state:'installing'};ctx.mountUpdatePage();await new Promise(r=>setImmediate(r));
 assert.match(nodes['update-phase'].textContent,/repornește/);assert.equal(timers,1);
});
