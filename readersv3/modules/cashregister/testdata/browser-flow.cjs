const {chromium}=require('playwright');
const assert=require('node:assert/strict');
(async()=>{
 const browser=await chromium.launch({executablePath:process.env.CHROME_PATH||'/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',headless:true});
 try{
 const page=await browser.newPage({viewport:{width:1440,height:1000}});const errors=[];page.on('pageerror',e=>errors.push(e.message));
 await page.goto(process.env.CASH_TEST_URL+'/cash-register/');
 await page.locator('[data-role="discovered"] option[value="COM4"]').waitFor({state:'attached'});
 assert.equal(await page.locator('[data-role="configuration"]').isVisible(),false);
 await page.selectOption('[data-role="discovered"]','COM4');await page.click('[data-action="add"]');
 await page.waitForFunction(()=>document.querySelector('[data-role="active"]').value==='casa-COM4'&&document.querySelector('[data-role="message"]').textContent.includes('a fost salvată'));
 assert.equal(await page.locator('[data-role="active"] option:checked').textContent(),'Casă COM4 / COM4');
 assert.equal(await page.locator('[data-role="discovered"] option[value="COM4"]').isDisabled(),true);
 await page.fill('[name="name"]','Recepție');await page.check('[name="enabled"]');await page.click('button[type="submit"]');
 await page.waitForFunction(()=>document.querySelector('.cash-action-feedback.error')?.textContent.includes('parola operatorului'));
 assert.equal(await page.locator('[data-role="configuration"] .cash-action-feedback.error').isVisible(),true);
 await page.fill('[name="password"]','1234');await page.click('button[type="submit"]');
 await page.waitForFunction(()=>document.querySelector('[data-role="message"]').textContent==='Setările casei au fost salvate.');
 await page.reload();await page.waitForFunction(()=>document.querySelector('[name="name"]')?.value==='Recepție');
 assert.equal(await page.inputValue('[name="password"]'),'');assert.equal(await page.isChecked('[name="enabled"]'),true);
 await page.selectOption('[data-role="discovered"]','COM5');await page.click('[data-action="add"]');
 await page.waitForFunction(()=>document.querySelector('[data-role="active"]').value==='casa-COM5');
 await page.click('[data-action="debug-tab"]');
 assert.equal(await page.locator('[data-role="target"] option:checked').textContent(),'Casă COM5 / COM5');
 let statusPath='';await page.route('**/devices/*/status',route=>{statusPath=new URL(route.request().url()).pathname;return route.fulfill({json:{state:'test fixture'}})});
 await page.click('[data-action="status"]');await page.waitForFunction(()=>document.querySelector('[data-role="response"]').textContent.includes('test fixture'));
 assert.equal(statusPath,'/api/cash-register/devices/casa-COM5/status');
 await page.selectOption('[data-role="target"]','casa-COM4');await page.click('[data-action="status"]');
 await page.waitForTimeout(100);assert.equal(statusPath,'/api/cash-register/devices/casa-COM4/status');assert.equal(await page.inputValue('[data-role="active"]'),'casa-COM4');
 await page.click('[data-action="settings-tab"]');await page.selectOption('[data-role="active"]','casa-COM4');
 await page.waitForFunction(()=>document.querySelector('[name="name"]').value==='Recepție');
 await page.evaluate(()=>window.scrollTo(0,0));
 if(process.env.CASH_UI_SCREENSHOT)await page.screenshot({path:process.env.CASH_UI_SCREENSHOT,fullPage:true});
 await page.setViewportSize({width:390,height:844});
 assert.equal(await page.evaluate(()=>document.documentElement.scrollWidth<=window.innerWidth),true);
 await page.click('[data-action="debug-tab"]');assert.equal(await page.locator('#debug').isVisible(),true);
 assert.deepEqual(errors,[]);console.log('PASS real browser + Go API: create, visible validation, save, reload, two COM profiles, Debug routing');
 }finally{await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
