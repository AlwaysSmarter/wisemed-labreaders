// Run through TestPriceHTTPIntegration with SIUI_PRICE_BROWSER_NODE and NODE_PATH.
const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
(async()=>{
 const browser=await chromium.launch({headless:true,channel:'chrome'});
 try{
 const context=await browser.newContext({ignoreHTTPSErrors:true,acceptDownloads:true});
 const page=await context.newPage();const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.goto(process.env.PRICE_UI_URL+'/siui-data-match-prices');
 await page.locator('#file').setInputFiles(process.env.PRICE_UI_FILE);
 await page.locator('#upload-button').click();await page.locator('#setup').waitFor({state:'visible'});
 assert.equal(await page.locator('#contexts tr').count(),1);
 await page.locator('#global-points').selectOption('pointsSrg');
 await page.locator('#start').click();await page.locator('#review').waitFor({state:'visible',timeout:15000});
 assert.match(await page.locator('#summary').innerText(),/1 \/ 2/);
 assert.match(await page.locator('#matches tr').first().innerText(),/11.5 puncte/);
 await page.locator('#global-points').selectOption('points');
 await page.getByText('Varianta de punctaj a fost aplicată tuturor serviciilor.',{exact:true}).waitFor();
 assert.match(await page.locator('#matches tr').first().innerText(),/10.8 puncte/);
 assert.equal(await page.locator('#matches tr').first().locator('select').count(),1);
 const row=page.locator('#matches tr').first();assert.match(await row.innerText(),/100.0%/);
 assert.equal(await row.locator('select').first().inputValue(),'1C');
 await row.locator('select').first().selectOption('2C');await row.getByRole('button',{name:'Aplică selecția'}).click();
 await page.getByText('Selecție manuală',{exact:true}).waitFor();
 assert.match(await page.locator('#matches tr').first().innerText(),/12 puncte/);
 assert(await page.locator('#matched').isDisabled());await page.locator('#reviewed').check();
 for(const id of ['matched','missing']){const pending=page.waitForEvent('download');await page.locator('#'+id).click();const dl=await pending;const path=await dl.path();assert(fs.statSync(path).size>1000);assert.equal(dl.suggestedFilename(),'CLIN_'+id+'.xlsx')}
 await page.locator('#query').fill('nu exista');assert.match(await page.locator('#matches').innerText(),/Niciun rând/);await page.locator('#query').fill('');
 await page.reload();await page.locator('#review').waitFor({state:'visible'});assert.equal(await page.locator('#matches tr select').first().inputValue(),'2C');
 await page.locator('#specialty-filter').selectOption('NEUROLOGIE');assert.equal(await page.locator('#matches tr').count(),1);assert.match(await page.locator('#matches').innerText(),/Consultatie de neurologie/);
 await page.locator('#specialty-filter').selectOption('CARDIOLOGIE');assert.equal(await page.locator('#matches tr').count(),1);
 await page.locator('#matches tr select').selectOption('0');await page.locator('#matches tr button').click();await page.getByText('0 · IGNORĂ — păstrat nemodificat',{exact:true}).waitFor();
 const savedID=await page.evaluate(()=>sessionStorage.getItem('priceMatchJob'));await page.evaluate(()=>sessionStorage.removeItem('priceMatchJob'));await page.reload();
 await page.locator('#saved-jobs option[value="'+savedID+'"]').waitFor({state:'attached'});await page.locator('#saved-jobs').selectOption(savedID);await page.locator('#load-job').click();await page.locator('#review').waitFor({state:'visible'});
 assert.equal(await page.locator('#matches tr select').nth(1).inputValue(),'0');assert.equal(await page.locator('#matches tr select').first().inputValue(),'2C');
 await page.locator('#file').setInputFiles(process.env.PRICE_UI_FILE);await page.locator('#upload-button').click();
 await page.waitForFunction(()=>!document.getElementById('start').disabled);await page.getByRole('checkbox',{name:'Ignoră grupul Root>CARDIOLOGIE',exact:true}).check();
 await page.locator('#start').click();await page.locator('#review').waitFor({state:'visible'});assert.equal(await page.locator('#matches tr select').first().inputValue(),'0');assert.equal(await page.locator('#matches tr select').nth(1).inputValue(),'0');
 if(process.env.PRICE_UI_SCREENSHOT){await page.setViewportSize({width:1440,height:1100});await page.screenshot({path:process.env.PRICE_UI_SCREENSHOT,fullPage:true})}
 await page.setViewportSize({width:390,height:844});assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth>innerWidth),false);
 assert.deepEqual(errors,[]);console.log('PASS browser: upload, contexts, AI threshold, combobox review, original confidence, two downloads, filter, reload and mobile layout');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exit(1)});
