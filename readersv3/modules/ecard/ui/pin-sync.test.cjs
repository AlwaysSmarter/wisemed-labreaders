const {JSDOM}=require('jsdom'),{test}=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs');
const html=fs.readFileSync(__dirname+'/index.html','utf8');
async function setup(mode){
 let items=[{job:'external',request_id:'first',challenge:'secret',mode,prompt:'Introduceți PIN-ul'}];const calls=[];
 const dom=new JSDOM(html,{url:'http://localhost/ecard/',runScripts:'dangerously',beforeParse(w){
 w.HTMLDialogElement.prototype.showModal=function(){this.open=true};w.HTMLDialogElement.prototype.close=function(){this.open=false};
 w.fetch=async(url,o={})=>{const path=url.replace('/api/ecard/','');calls.push({path,body:o.body&&JSON.parse(o.body)});let data={items:[],cursor:0};
 if(path==='settings')data={sdk_order:['2.0.0.4'],um_port:443};if(path==='health')data={shared_pin_requests:true,available_sdks:['2.0.0.4']};
 if(path==='pin-requests')data={items:items.map(p=>({...p}))};if(path==='pin-requests/external/pin'){items=[];data={ok:true};}
 return {ok:true,status:200,json:async()=>data};};}});
 await new Promise(r=>setImmediate(r));return {dom,calls,$:id=>dom.window.document.getElementById(id),setItems:v=>items=v};
}
test('debug sees another client software PIN, submits to its job and closes on resolved state',async()=>{
 const x=await setup('software');try{assert.equal(x.$('pindialog').open,true);x.$('pinvalue').value='1234';await x.$('pinform').onsubmit({preventDefault(){}});
 assert.equal(x.calls.find(c=>c.path.endsWith('/pin')).body.request_id,'first');assert.equal(x.$('pinvalue').value,'');assert.equal(x.$('pindialog').open,false);
 }finally{x.dom.window.close();}
});
test('debug keypad prompt contains no software input and closes without cancelling when another client completes',async()=>{
 const x=await setup('keypad');try{assert.equal(x.$('pindialog').open,true);assert.equal(x.$('pinvalue').hidden,true);x.setItems([]);await x.dom.window.syncSharedPIN();assert.equal(x.$('pindialog').open,false);assert.equal(x.calls.filter(c=>c.path.endsWith('/cancel')).length,0);
 }finally{x.dom.window.close();}
});
