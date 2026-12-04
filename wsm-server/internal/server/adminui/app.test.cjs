const {test}=require('node:test');const assert=require('node:assert/strict');const {parseCommand,appendOutput,CommandHistory}=require('./app.js');
test('allowlisted commands and optional reader binding',()=>{assert.throws(()=>parseCommand('add 42'));assert.deepEqual(parseCommand(' add 42 reader-1 '),{command:'add',equipment_id:'42',reader_id:'reader-1',client_id:'reader-1'});for(const command of ['help','devices','list','clear','logout'])assert.deepEqual(parseCommand(command),{command});});
test('shell syntax and unexpected arguments are rejected',()=>{for(const text of ['rm -rf /','devices; whoami','add 42 $(whoami)','add 42 reader >x','add','devices --all','add <script>','add ../secret','add '+'x'.repeat(129),''])assert.throws(()=>parseCommand(text));});
test('output never interprets attacker supplied markup',()=>{const host={children:[],append(value){this.children.push(value)}};const doc={createElement:()=>({})};appendOutput(doc,host,'<img src=x onerror=alert(1)>');assert.equal(host.children[0].textContent,'<img src=x onerror=alert(1)>');assert.equal(Object.hasOwn(host.children[0],'innerHTML'),false);});

test('key requires one safe equipment ID',()=>{assert.deepEqual(parseCommand('key 42'),{command:'key',equipment_id:'42'});assert.throws(()=>parseCommand('key'));assert.throws(()=>parseCommand('key 42 extra'));});

test('edit and delete use equipment IDs and explicit reader removal',()=>{
 assert.deepEqual(parseCommand('edit 42 horiba-yumizen-h500-reader-v3'),{command:'edit',equipment_id:'42',reader_id:'horiba-yumizen-h500-reader-v3'});
 assert.deepEqual(parseCommand('edit 42 --remove-reader'),{command:'edit',equipment_id:'42',reader_id:''});
 assert.deepEqual(parseCommand('delete 42'),{command:'delete',equipment_id:'42'});
 for(const input of ['edit 42','edit 42 r extra extra','edit 42 ../bad','edit 42 --unknown','delete','delete 42 extra'])assert.throws(()=>parseCommand(input));
});

test('permission editor accepts bounded numeric selections and explicit save',()=>{
 assert.deepEqual(parseCommand('rights 1'),{command:'rights',equipment_id:'1'});
 assert.deepEqual(parseCommand('toggle 1 7 7'),{command:'toggle',numbers:[1,7]});
 for(const command of ['save','cancel'])assert.deepEqual(parseCommand(command),{command});
 for(const command of ['toggle','toggle 0','toggle -1','toggle 1.5','toggle 9007199254740992','rights','save 1'])assert.throws(()=>parseCommand(command));
});

test('info accepts one or multiple unique permission numbers',()=>{
 assert.deepEqual(parseCommand('info 3'),{command:'info',numbers:[3]});
 assert.deepEqual(parseCommand('info 3 7 3'),{command:'info',numbers:[3,7]});
 for(const input of ['info','info 0','info -1','info 1.5','info api:invoke','info 9007199254740992'])assert.throws(()=>parseCommand(input));
});
test('info displays only requested details without changing the catalog',()=>{
 const {permissionInfo}=require('./app.js');
 const catalog=[{id:'route:reply',description:'Titlu',info:'Detalii',example:'Exemplul'},{id:'api:invoke',description:'API',info:'Detalii API',example:'Exemplu API'}];
 const before=JSON.stringify(catalog);
 assert.equal(permissionInfo(catalog,[2]),'2. api:invoke — API\n   Info: Detalii API\n   Exemplu: Exemplu API');
 assert.match(permissionInfo(catalog,[2,1]),/Exemplu API\n\n1\. route:reply/);
 assert.throws(()=>permissionInfo(catalog,[1,3]),/inexistent/);
 assert.equal(JSON.stringify(catalog),before);
});

test('command history persists across runs and restores the unfinished input',()=>{
 const {CommandHistory,historyKey}=require('./app.js');const saved=new Map();
 const storage={getItem:key=>saved.get(key),setItem:(key,value)=>saved.set(key,value)};
 const key=historyKey({tenant_id:'clinic',username:'admin'});
 const first=new CommandHistory(storage,key);first.add('rights 18');first.add('info 3 7');
 const next=new CommandHistory(storage,key);
 assert.equal(next.move(-1,'add 19'),'info 3 7');
 assert.equal(next.move(-1,'info 3 7'),'rights 18');
 assert.equal(next.move(-1,'rights 18'),'rights 18');
 assert.equal(next.move(1,'rights 18'),'info 3 7');
 assert.equal(next.move(1,'info 3 7'),'add 19');
 next.add('clear');next.add('history');next.add('logout');
 assert.deepEqual(new CommandHistory(storage,key).entries,['rights 18','info 3 7','clear','history','logout']);
 assert.deepEqual(new CommandHistory(storage,historyKey({tenant_id:'other',username:'admin'})).entries,[]);
 assert.deepEqual(new CommandHistory(storage,historyKey({tenant_id:'clinic',username:'other'})).entries,[]);
 assert.deepEqual(parseCommand('history'),{command:'history'});assert.throws(()=>parseCommand('history 1'));
});
test('history rejects invalid commands and survives unavailable or corrupt storage',()=>{
 const {CommandHistory}=require('./app.js');
 const blocked=new CommandHistory(undefined,'key');blocked.add('list');
 assert.equal(blocked.persistent,false);assert.equal(blocked.move(-1,''),'list');
 assert.throws(()=>blocked.add('password secret'));assert.deepEqual(blocked.entries,['list']);
 const corrupted=new CommandHistory({getItem:()=>'{bad json'},'key');assert.deepEqual(corrupted.entries,[]);
 const filtered=new CommandHistory({getItem:()=>JSON.stringify(['help',null,'unrecognized secret'])},'key');assert.deepEqual(filtered.entries,['help']);
});

test('browser provisioning and tenant commands keep secrets out of command history',()=>{
 assert.deepEqual(parseCommand('browsers'),{command:'browsers'});
 assert.deepEqual(parseCommand('browser add wisemed-web https://php.example:8443'),{command:'browser',action:'add',key_id:'wisemed-web',origin:'https://php.example:8443'});
 assert.deepEqual(parseCommand('browser edit wisemed-web https://other.example'),{command:'browser',action:'edit',key_id:'wisemed-web',origin:'https://other.example'});
 for(const action of ['key','rotate','delete','rights'])assert.deepEqual(parseCommand(`browser ${action} web`),{command:'browser',action,key_id:'web'});
 assert.deepEqual(parseCommand('tenant edit'),{command:'tenant',action:'edit'});
 assert.deepEqual(parseCommand('origin delete https://php.example'),{command:'origin',action:'delete',origin:'https://php.example'});
 for(const command of ['tenant key SECRET','browser add web http://php.example','browser add web https://php.example/path','browser add web https://user:password@php.example','browser add web https://php.example?','browser rotate web SECRET','origin add https://php.example/#x'])assert.throws(()=>parseCommand(command));
});
test('daily log commands accept dates and reject paths or invalid dates',()=>{
 assert.deepEqual(parseCommand('logs'),{command:'logs',action:'show',date:''});
 assert.deepEqual(parseCommand('logs live'),{command:'logs',action:'live',date:''});
 assert.deepEqual(parseCommand('logs 2026-10-28'),{command:'logs',action:'show',date:'2026-10-28'});
 assert.deepEqual(parseCommand('logs live 2026-10-27'),{command:'logs',action:'live',date:'2026-10-27'});
 for(const command of ['logs ../../secret','logs 2026-02-31','logs stop today','logs dates 2026-10-28'])assert.throws(()=>parseCommand(command));
});
test('client operations and subscription grammar',()=>{
 const id='a'.repeat(32);
 assert.deepEqual(parseCommand('clients list'),{command:'clients'});
 assert.deepEqual(parseCommand('message '+id+' salut lume'),{command:'message',id,message:'salut lume'});
 for(const cmd of ['kick','reconnect'])assert.deepEqual(parseCommand(cmd+' '+id),{command:cmd,id});
 assert.deepEqual(parseCommand('messages subscribe event topic:ecard'),{command:'messages',action:'subscribe',filters:['event','topic:ecard']});
 for(const bad of ['kick','kick '+id+' extra','message '+id,'clients extra','messages subscribe','messages subscribe secret','messages list extra'])assert.throws(()=>parseCommand(bad));
 const h=new CommandHistory({getItem:()=>null,setItem:()=>{}},'test');h.add('message '+id+' private');assert.deepEqual(h.entries,[]);
});

test('key state accepts only explicit admin activation or inactivation',()=>{
 assert.deepEqual(parseCommand('key 42 activate'),{command:'key-state',id:'42',state:'active'});
 assert.deepEqual(parseCommand('key web-key inactivate'),{command:'key-state',id:'web-key',state:'inactive'});
 for(const c of ['key 42 pending','key 42 activate extra','key ../bad activate'])assert.throws(()=>parseCommand(c));
});

test('application types and unique client identities',()=>{
 assert.deepEqual(parseCommand('add 30 wisemed-pias-ecard adi'),{command:'add',equipment_id:'30',reader_id:'wisemed-pias-ecard',client_id:'adi'});
 assert.deepEqual(parseCommand('edit 30 wisemed-pias-ecard adi'),{command:'edit',equipment_id:'30',reader_id:'wisemed-pias-ecard',client_id:'adi'});
 for(const input of ['add 30','add 30 type client extra','add 30 type ../bad','edit 30 type ../bad'])assert.throws(()=>parseCommand(input));
});

test('colored logs preserve literal text and append live entries safely',()=>{
 const {appendLogLines}=require('./app.js');
 const doc={createElement(){return {children:[],append(node){this.children.push(node);node.parent=this;},get firstChild(){return this.children[0];},get textContent(){return this.value??this.children.map(n=>n.textContent).join('');},set textContent(v){this.value=v;},remove(){this.parent.children.splice(this.parent.children.indexOf(this),1);}};},createTextNode(text){const node=this.createElement();node.textContent=text;return node;}};
 const host=doc.createElement();
 const line='2026/12/04 12:34:56 ws connected client_id="radu" remote_ip="2001:db8::1" equipment_name="<img onerror=alert(1)>"';
 appendLogLines(doc,host,[line]);appendLogLines(doc,host,['ws rejected reason=forbidden']);
 assert.equal(host.textContent,line+'\nws rejected reason=forbidden\n');
 const spans=host.children.flatMap(row=>row.children);
 for(const kind of ['time','ip','identity','metadata','success','error'])assert.ok(spans.some(node=>node.className==='log-'+kind),kind);
 assert.ok(spans.every(node=>!Object.hasOwn(node,'innerHTML')));
});
