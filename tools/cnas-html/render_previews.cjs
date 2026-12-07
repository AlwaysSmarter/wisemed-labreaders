const {chromium}=require(process.env.CNAS_PLAYWRIGHT||'playwright');const fs=require('fs'),path=require('path');
(async()=>{const dir=path.resolve(process.argv[2]||'outputs/cnas-html-20261207');const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});const status=[],expectedPages=JSON.parse(fs.readFileSync(path.join(__dirname,'reference-pages.json')));
 for(const name of fs.readdirSync(dir).filter(n=>n.endsWith('.html')&&n!=='index.html')){
  const page=await browser.newPage({viewport:{width:1600,height:1800},deviceScaleFactor:1.5});let errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto('file://'+path.join(dir,name)+(process.env.CNAS_SAMPLE?'?sample=1':''));await page.waitForFunction(()=>document.documentElement.dataset.reportReady||document.documentElement.dataset.reportError);
  const state=await page.evaluate(()=>({result:window.CnasReportResult,error:document.documentElement.dataset.reportError}));
  const stem=name.slice(0,-5),suffix=process.env.CNAS_SAMPLE?'.sample':'';
  for(const old of fs.readdirSync(dir)){if(old.startsWith(stem+suffix+'.page-')&&old.endsWith('.png'))fs.unlinkSync(path.join(dir,old));}
  if(!state.error){const staticHTML=await page.evaluate(()=>{const root=document.documentElement.cloneNode(true);root.querySelectorAll('script').forEach(n=>n.remove());return '<!doctype html>'+root.outerHTML});fs.writeFileSync(path.join(dir,stem+suffix+'.static.html'),staticHTML);await page.pdf({path:path.join(dir,stem+suffix+'.pdf'),printBackground:true,preferCSSPageSize:true});const pages=page.locator('.rpt-page');for(let i=0;i<await pages.count();i++)await pages.nth(i).screenshot({path:path.join(dir,stem+suffix+'.page-'+(i+1)+'.png')});}
  if(state.result&&expectedPages[stem]!==state.result.pages)errors.push('Page count differs from source reference: '+expectedPages[stem]+' vs '+state.result.pages);status.push({name,...state,errors});console.log(name,state.error||state.result.pages+' pages');await page.close();
 }
 await browser.close();fs.writeFileSync(path.join(dir,process.env.CNAS_SAMPLE?'sample-validation.json':'validation.json'),JSON.stringify(status,null,2));if(status.some(s=>s.error||s.errors.length))process.exitCode=1;
})();
