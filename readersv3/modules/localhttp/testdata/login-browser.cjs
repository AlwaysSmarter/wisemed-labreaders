// NODE_PATH=<node_modules containing playwright> node login-browser.cjs
const {chromium}=require('playwright');
const http=require('node:http'),fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict');
(async()=>{
 let authenticated=false,loginCount=0;const requests=[];
 const session=()=>({authenticated,preferences:{language:'ro'},reader:{id:'wisemed-cash-register',protocol:'cash-register',app_version:'1.0.3'},app_update:{current_version:'1.0.3'},session:{username:'test',user_type:0},wisemed:{setup_complete:true}});
 const server=http.createServer((req,res)=>{
  const url=new URL(req.url,'http://localhost');requests.push(url.pathname);
  const json=data=>{res.setHeader('Content-Type','application/json');res.end(JSON.stringify(data))};
  if(url.pathname==='/api/preferences')return json({preferences:{language:'ro'}});
  if(url.pathname==='/api/session')return json(session());
  if(url.pathname==='/api/wisemed/setup')return json({configured:true,setup_complete:true,login_only:true,settings:{unitate_medicala_id:'1'}});
  if(url.pathname==='/api/session/login'){let body='';req.on('data',c=>body+=c);req.on('end',()=>{loginCount++;const data=JSON.parse(body);assert.equal(data.username,'operator');assert.equal(data.password,'test-password');authenticated=true;json({session:session().session})});return}
  if(url.pathname.startsWith('/api/'))return json({status:{},settings:{}});
  if(url.pathname==='/cash-register/'){res.setHeader('Content-Type','text/html');res.end('<h1>Case de marcat</h1>');return}
  const file=['/settings/reader','/'].includes(url.pathname)?'index.html':url.pathname.slice(1);
  const target=path.join(__dirname,'../ui',file);
  if(!fs.existsSync(target)||file.includes('..')){res.statusCode=404;res.end();return}
  res.setHeader('Content-Type',file.endsWith('.js')?'application/javascript':file.endsWith('.css')?'text/css':'text/html');res.end(fs.readFileSync(target));
 });
 await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
 try{
 const page=await browser.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.route('https://**',route=>route.abort());
 await page.goto('http://127.0.0.1:'+server.address().port+'/settings/reader?cash_register_login=1');
 await page.waitForFunction(()=>document.querySelector('#login-app-version-link').textContent==='v1.0.3');
 await page.fill('#login-form [name="username"]','operator');await page.fill('#login-form [name="password"]','test-password');
 await page.click('#login-form button[type="submit"]');await page.waitForURL('**/cash-register/');
 assert.equal(loginCount,1);assert.deepEqual(errors,[]);assert.ok(requests.includes('/api/session'));
 console.log('PASS: full shared JavaScript loads, version v1.0.3, login submits and opens cash-register');
 }finally{await browser.close();await new Promise(resolve=>server.close(resolve))}
})().catch(e=>{console.error(e);process.exitCode=1});
