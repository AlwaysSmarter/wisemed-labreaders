const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
let JSDOM;try{({JSDOM}=require('jsdom'));}catch{}
const source=fs.readFileSync(__dirname+'/app.js','utf8');
function extract(name){
 const start=source.indexOf('function '+name+'(');
 assert.ok(start>=0);
 return source.slice(source.slice(start-6,start)==='async '?start-6:start,source.indexOf('\n}',start)+2);
}
for(const remote of [false,true])test('WSS settings and WSM diagnostics are separate: remote='+remote,{skip:!JSDOM&&'Install jsdom for DOM tests'},()=>{
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8'));
 const document=dom.window.document,window=dom.window;
 window.WSM_REMOTE=remote;
 const actions=[];
 const scope=vm.createContext({document,window,isSIUIMode:()=>false,state:{session:{user_type:0}},
 renderWSSReconnectButtons(){},wssBusy:(button,action)=>action(),wssControl:async action=>actions.push(action),wssDebug(){},
 FormData:window.FormData});
 vm.runInContext(['wssScopeOptions','syncWSSAuthFields','renderWSSPanel'].map(extract).join('\n'),scope);
 scope.renderWSSPanel();
 const settings=document.querySelector('#settings-panel-wss'),debug=document.querySelector('#wsm-debug-panel');
 assert.ok(settings.querySelector('#wss-settings-form'));
 for(const id of ['wss-register','wss-time-sync']) assert.equal(settings.querySelector('#'+id).hidden,remote);
 assert.equal(settings.querySelectorAll('[data-wss-action]').length,0);
 assert.equal(settings.querySelector('#wss-local-status'),null);
 assert.equal(settings.querySelector('#wss-trace'),null);
 assert.equal(debug.querySelector('#wss-settings-form'),null);
 for(const id of ['wss-local-status','wss-peers','wss-bridge-form','wss-response','wss-trace']) assert.ok(debug.querySelector('#'+id),id);
 for(const panel of [settings,debug]){
  assert.equal(panel.querySelectorAll('[data-wss-control]').length,2);
  panel.querySelector('[data-wss-control="reconnect"]').click();
  assert.equal(panel.querySelector('[data-wss-control="disconnect"]').hidden,remote);
 }
 assert.deepEqual(actions,['reconnect','reconnect']);
 assert.equal(debug.querySelector('#wss-relay-debug').hidden,remote);
 scope.renderWSSPanel();
 assert.equal(document.querySelectorAll('#wss-settings-form').length,1);
 assert.equal(document.querySelectorAll('#wss-trace').length,1);
 // Label toggles the checkbox; information control does not.
 const checkbox=settings.querySelector('[data-wss-scope]');
 const label=checkbox.closest('label');
 label.click();assert.equal(checkbox.checked,true);
 settings.querySelector('.wss-permission-info summary').click();
 assert.equal(checkbox.checked,true);
});

test('Reconnect loader spans POST, retries and both panels until a new connection or disconnect', {skip:!JSDOM},async()=>{
 const dom=new JSDOM('<button data-wss-control="reconnect">Reconectare</button><button data-wss-control="reconnect">Reconectare</button><button data-wss-control="disconnect">Deconectare</button>');
 const document=dom.window.document;
 const state={wss:{snapshot:{status:{enabled:true,connected:true,connection_id:'old'}}}};
 let finish;let requests=0;
 const scope=vm.createContext({document,window:dom.window,state,
  api:async()=>{requests++;await new Promise(resolve=>{finish=resolve;});},
  loadWSSStatus:async()=>{},wssNotice(){}});
 vm.runInContext(['setButtonLoading','wssReconnectBusy','renderWSSReconnectButtons','updateWSSReconnect','wssControl'].map(extract).join('\n'),scope);
 const buttons=[...document.querySelectorAll('[data-wss-control="reconnect"]')];
 const pending=scope.wssControl('reconnect');
 assert.ok(buttons.every(b=>b.disabled&&b.getAttribute('aria-busy')==='true'));
 assert.equal(document.querySelector('[data-wss-control="disconnect"]').disabled,false);
 await scope.wssControl('reconnect');assert.equal(requests,1);
 finish();await pending;
 scope.updateWSSReconnect(state.wss.snapshot.status); // old connection is not success
 assert.ok(buttons.every(b=>b.disabled));
 state.wss.snapshot.status={enabled:true,connected:false,phase:'disconnected',retry_in_seconds:30};
 scope.updateWSSReconnect(state.wss.snapshot.status);
 assert.ok(buttons.every(b=>b.disabled));
 state.wss.snapshot.status={enabled:true,connected:true,connection_id:'new'};
 scope.updateWSSReconnect(state.wss.snapshot.status);
 assert.ok(buttons.every(b=>!b.disabled&&!b.hasAttribute('aria-busy')));
 const again=scope.wssControl('reconnect');finish();await again;
 const disconnect=scope.wssControl('disconnect');finish();await disconnect;
 assert.ok(buttons.every(b=>!b.disabled&&!b.hasAttribute('aria-busy')));
});

test('enrollment saves requested identity/scopes and time sync shows fallback commands', {skip:!JSDOM}, async()=>{
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8'));
 const document=dom.window.document,window=dom.window,calls=[];let pending;
 const scope=vm.createContext({document,window,isSIUIMode:()=>false,state:{session:{user_type:0}},FormData:window.FormData,
 renderWSSReconnectButtons(){},wssDebug(){},wssNotice(){},loadWSSStatus:async()=>{},wssControl:async()=>{},
 wssBusy:(_button,action)=>(pending=action()),
 api:async(path,options)=>{calls.push([path,JSON.parse(options.body)]);return path.endsWith('time-sync')?{data:{ok:false,os:'windows',output:'access denied',commands:'PowerShell ca Administrator: w32tm /resync'}}:{data:{key_id:'key-991',equipment_id:'991'}};}});
 vm.runInContext(['wssScopeOptions','syncWSSAuthFields','renderWSSPanel'].map(extract).join('\n'),scope);scope.renderWSSPanel();
 const form=document.querySelector('#wss-settings-form');form.elements.url.value='wss://wsm.example/ws';assert.equal(form.elements.client_id,undefined);assert.ok(document.querySelector('#wss-client-identity'));form.querySelector('[data-wss-scope]').checked=true;
 document.querySelector('#wss-register').click();await pending;
 assert.equal(calls[0][0],'/api/wss/settings');assert.equal(calls[0][1].client_id,undefined);assert.equal(calls[0][1].scopes,'route:reply');assert.equal(calls[1][0],'/api/wss/register');
 assert.match(document.querySelector('#wss-setup-result').textContent,/key 991 activate/);
 document.querySelector('#wss-time-sync').click();await pending;
 assert.equal(calls[2][0],'/api/wss/time-sync');assert.match(document.querySelector('#wss-setup-result').textContent,/access denied/);assert.match(document.querySelector('#wss-setup-result').textContent,/Administrator/);
});

test('SIUI stamp is editable with a saved key and is sent before enrollment',{skip:!JSDOM},async()=>{
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8')),document=dom.window.document,window=dom.window,calls=[];let pending;
 const scope=vm.createContext({document,window,isSIUIMode:()=>true,state:{session:{user_type:0}},FormData:window.FormData,
 renderWSSReconnectButtons(){},wssDebug(){},wssNotice(){},loadWSSStatus:async()=>{},wssControl:async()=>{},wssBusy:(_button,action)=>(pending=action()),
 api:async(path,options)=>{calls.push([path,JSON.parse(options.body)]);return {data:{key_id:'key-a',equipment_id:'991'}};}});
 vm.runInContext(['wssScopeOptions','syncWSSAuthFields','renderWSSPanel'].map(extract).join('\n'),scope);scope.renderWSSPanel();
 const form=document.querySelector('#wss-settings-form');assert.equal(form.elements.client_id.disabled,false);form.elements.client_id.value='B69134';form.elements.url.value='wss://wsm.example/ws';form.elements.device_secret.placeholder='Cheie salvată';form.querySelector('[data-wss-scope]').checked=true;
 document.querySelector('#wss-register').click();await pending;
 assert.equal(calls[0][1].client_id,'B69134');assert.equal(form.elements.client_id.disabled,false);
});

test('certificate header switches settings scope and keeps offline profiles selectable',{skip:!JSDOM},async()=>{
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8')),document=dom.window.document,window=dom.window;
 const profiles=[{id:'CurrentUser:AA',certificate_thumbprint:'AA',certificate_store:'CurrentUser',client_id:'doctor-a'},{id:'CurrentUser:BB',certificate_thumbprint:'BB',certificate_store:'CurrentUser',client_id:'doctor-b'}];let seen=[];
 const state={session:{user_type:0},wss:{},siuiProfile:'CurrentUser:AA'};
 const scope=vm.createContext({document,window,state,Option:window.Option,isSIUIMode:()=>true,bindAsyncClick(){},api:async()=>({profiles,platform:'darwin'}),loadWSSStatus:async()=>{seen.push(state.siuiProfile)},loadSIUIPanel:async()=>{}});
 vm.runInContext(['createSIUICertificateCombo','mountSIUICertificateHeader'].map(extract).join('\n'),scope);await scope.mountSIUICertificateHeader();
 const select=document.querySelector('.topbar #siui-global-certificate');assert.ok(select);assert.equal(select.options[2].disabled,false);
 select.value='CurrentUser:BB';select.dispatchEvent(new window.Event('change'));await Promise.resolve();
 assert.equal(state.siuiProfile,'CurrentUser:BB');assert.deepEqual(seen,['CurrentUser:BB']);
});

test('certificate discovery shows owner and serial and saves only through Add token',{skip:!JSDOM},async()=>{
 const dom=new JSDOM(fs.readFileSync(__dirname+'/index.html','utf8')),document=dom.window.document,window=dom.window;
 const profiles=[{id:'CurrentUser:AA',certificate_thumbprint:'AA',certificate_store:'CurrentUser',owner:'Ana Popescu',serial_number:'001A'}];const calls=[];
 const state={session:{user_type:0},wss:{},siuiProfile:'CurrentUser:AA'};
 const scope=vm.createContext({document,window,state,Option:window.Option,isSIUIMode:()=>true,showToast(){},bindAsyncClick(button,handler){button.run=handler;},loadWSSStatus:async()=>{},loadSIUIPanel:async()=>{},
 api:async(path,options)=>{calls.push([path,options]);if(path==='/api/siui/profiles'&&options?.method==='POST'){profiles.push({id:'CurrentUser:BB',certificate_thumbprint:'BB',certificate_store:'CurrentUser',owner:'Mihai Ionescu',serial_number:'002B'});return {id:'CurrentUser:BB'};}if(path==='/api/siui/profiles')return {profiles,platform:'darwin'};if(path.includes('certificates?'))return {certificates:[{thumbprint:'BB',owner:'Mihai Ionescu',serial_number:'002B',valid:true,has_private_key:true}]};return {ok:true};}});
 vm.runInContext(['createSIUICertificateCombo','mountSIUICertificateHeader'].map(extract).join('\n'),scope);await scope.mountSIUICertificateHeader();
 const current=document.querySelector('#siui-global-certificate-trigger');assert.equal(current.querySelector('.siui-certificate-owner').textContent,'Ana Popescu');assert.equal(current.querySelector('small').textContent,'Seria: 001A');
 assert.equal(document.querySelector('#siui-add-token').disabled,true);
 await document.querySelector('#siui-global-refresh').run();
 assert.equal(calls.filter(([path,options])=>path==='/api/siui/profiles'&&options?.method==='POST').length,0);
 const candidate=document.querySelector('#siui-discovered-certificate-trigger');assert.equal(candidate.querySelector('.siui-certificate-owner').textContent,'Mihai Ionescu');assert.equal(candidate.querySelector('small').textContent,'Seria: 002B');
 candidate.dispatchEvent(new window.KeyboardEvent('keydown',{key:'ArrowDown',bubbles:true}));assert.equal(candidate.getAttribute('aria-expanded'),'true');
 document.activeElement.dispatchEvent(new window.KeyboardEvent('keydown',{key:'Escape',bubbles:true}));assert.equal(candidate.getAttribute('aria-expanded'),'false');
 await document.querySelector('#siui-add-token').run();assert.equal(state.siuiProfile,'CurrentUser:BB');assert.equal(document.querySelector('#siui-global-certificate-trigger .siui-certificate-owner').textContent,'Mihai Ionescu');
 assert.deepEqual(JSON.parse(calls.find(([path,options])=>path==='/api/siui/profiles'&&options?.method==='POST')[1].body),{certificate_store:'CurrentUser',certificate_thumbprint:'BB'});
});
