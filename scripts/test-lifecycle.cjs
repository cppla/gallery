#!/usr/bin/env node
// Runs against an isolated real service; never accepts an existing data root.
const fs=require('node:fs/promises'), path=require('node:path'), os=require('node:os');
const crypto=require('node:crypto'), net=require('node:net'), assert=require('node:assert/strict');
const {spawn,spawnSync}=require('node:child_process');
const {testUploadHash}=require('./test-upload-hash.cjs');
const {testResumeAcknowledgments}=require('./test-resume-ack.cjs');
const {testTrashEmpty}=require('./test-trash-empty.cjs');
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||path.resolve('.cache/ui-test/node_modules/playwright'));
const checks=[], delay=ms=>new Promise(r=>setTimeout(r,ms));
const record=name=>{checks.push(name);console.log('PASS '+name);};
async function until(fn,label){const end=Date.now()+30000;while(!await fn()){if(Date.now()>end)throw Error('Timed out: '+label);await delay(30);}}
const uploadRow=(page,name)=>page.locator('.upload-row').filter({has:page.locator('.upload-row-name').filter({hasText:name})});
(async()=>{
 const temp=await fs.mkdtemp(path.join(os.tmpdir(),'gallery-lifecycle-ui-')), report=path.resolve('test-results');
 const binary=path.resolve(process.argv[2]||'bin/gallery');
 await fs.mkdir(report,{recursive:true});
 let browser, service, page;
 try{
  for (const check of await testUploadHash()) record(check);
  for (const check of await testResumeAcknowledgments()) record(check);
  const data=path.join(temp,'data'),state=path.join(temp,'state'); await fs.mkdir(data);await fs.mkdir(state);
  await fs.writeFile(path.join(data,'回收测试.txt'),'restore these exact bytes');
  const port=await new Promise(resolve=>{const s=net.createServer();s.listen(0,'127.0.0.1',()=>{const p=s.address().port;s.close(()=>resolve(p));});});
  const password=crypto.randomBytes(24).toString('hex'), base='http://127.0.0.1:'+port;
  const config=path.join(temp,'config.json');
  await fs.writeFile(config,JSON.stringify({root:data,state_dir:state,listen:'127.0.0.1:'+port,username:'admin',password,allow_all:true,allow_settings:false,upload_max_filesize:1073741824,max_request_bytes:1073741824}));
  const env={...process.env};for(const k of Object.keys(env))if(k.startsWith('GALLERY_'))delete env[k];
  const log=await fs.open(path.join(temp,'service.log'),'w');
  const artifactSHA256=crypto.createHash('sha256').update(await fs.readFile(binary)).digest('hex');
  const version=(await fs.readFile(path.join(__dirname,'../internal/gallery/version.txt'),'utf8')).trim();
  service=spawn(binary,['-config',config],{env,stdio:['ignore',log.fd,log.fd]});
  await log.close();
  await until(async()=>{try{return(await fetch(base+'/healthz')).ok;}catch{return false;}},'service startup');
  browser=await chromium.launch({...(process.env.PLAYWRIGHT_CHANNEL==='bundled'?{}:{channel:'chrome'}),headless:true});
  const context=await browser.newContext({viewport:{width:1440,height:1000}});page=await context.newPage();page.setDefaultTimeout(15000);
  const errors=[];page.on('pageerror',e=>errors.push(e.message));
  await page.goto(base);await page.getByLabel('用户名',{exact:true}).fill('admin');await page.getByLabel('密码',{exact:true}).fill(password);
  await page.getByRole('button',{name:'登录',exact:true}).click();await page.locator('#gallery-app').waitFor();
  const api=(action,body)=>page.evaluate(async({action,body})=>{
   const response=await fetch('/api/'+action,{method:'POST',headers:{'Content-Type':'application/json','X-Gallery-CSRF':globalThis.__GALLERY__.session_token},body:JSON.stringify(body)});
   return {status:response.status,body:await response.json()};
  },{action,body});
  assert.equal(await page.locator('#settings-button').isVisible(),false);
  const cacheStatsResponse=page.waitForResponse(response=>new URL(response.url()).pathname==='/api/cache_stats');
  await page.locator('#storage-button').click();await page.getByRole('heading',{name:'缓存占用',exact:true}).waitFor();
  const cacheStats=await (await cacheStatsResponse).json();
  assert.equal(cacheStats.max_bytes,0);assert.equal(cacheStats.enabled,true);assert.equal(cacheStats.scan_complete,true);
  assert.equal(await page.locator('.storage-stats dt').filter({hasText:/^容量上限$/}).evaluate(label=>label.nextElementSibling.textContent),'不限容量');
  await page.locator('#dialog-submit').click();record('administrator sees enabled unlimited cache statistics with web settings disabled');
  await page.locator('#about-button').click();assert.ok((await page.locator('#dialog-content').innerText()).includes('版本 '+version));assert.match(await page.locator('#dialog-content').innerText(),/提交/);await page.locator('#dialog-submit').click();record('about dialog shows build version and revision');
  await page.setViewportSize({width:320,height:720});
  await page.getByRole('article',{name:'回收测试.txt',exact:true}).locator('.file-menu-button').click();
  await page.getByRole('menuitem',{name:'删除',exact:true}).click();
  await page.locator('#dialog-submit').click();
  const deletionReceipt=page.locator('#toast-region .toast').filter({hasText:'已将 1 项移入回收站'});
  const viewTrash=deletionReceipt.getByRole('button',{name:'查看回收站',exact:true});
  assert.ok((await viewTrash.boundingBox()).height>=44);
  await viewTrash.click();
  const trash=page.getByRole('region',{name:'回收站',exact:true});
  const rootCrumb=page.locator('#breadcrumbs').getByRole('button',{name:'文件空间',exact:true});
  const recycledFile=trash.locator('.file-card .trash-path').filter({hasText:'回收测试.txt'});
  await recycledFile.waitFor();
  assert.equal(await page.getByRole('heading',{name:'回收站',level:1}).isVisible(),true);
  assert.equal(await page.locator('#folder-view').isHidden(),true);
  assert.equal(await page.locator('#trash-button').getAttribute('aria-current'),'page');
  assert.equal(new URL(page.url()).searchParams.get('trash'),'1');
  await page.reload();
  await recycledFile.waitFor();
  await page.goBack();
  await page.getByRole('heading',{name:'全部文件',level:1}).waitFor();
  await page.goForward();
  await recycledFile.waitFor();
  record('mobile deletion receipt opens the recycle bin workspace, including reload and browser history');
  await page.setViewportSize({width:1440,height:1000});
  await page.screenshot({path:path.join(report,'lifecycle-ui-trash-desktop.png'),fullPage:true,animations:'disabled'});
  await page.setViewportSize({width:390,height:844});
  // Resizing from desktop animates the main margin and sidebar transform.
  // Measure the settled mobile layout, rather than an intermediate frame.
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('#main')).marginLeft==='0px'&&document.querySelector('#sidebar').getBoundingClientRect().right<=0);
  const mobileLayout=await page.evaluate(()=>({
    viewport:innerWidth,document:document.documentElement.scrollWidth,body:document.body.scrollWidth,
    overflowing:[...document.querySelectorAll('body *')].map(element=>{
      const bounds=element.getBoundingClientRect(),style=getComputedStyle(element);
      return {tag:element.tagName,id:element.id,className:String(element.className),right:bounds.right,left:bounds.left,
        width:bounds.width,scrollWidth:element.scrollWidth,display:style.display,visibility:style.visibility,position:style.position};
    }).filter(element=>element.width>0&&element.right>innerWidth+1&&element.display!=='none'&&element.visibility!=='hidden')
  }));
  await fs.writeFile(path.join(report,'lifecycle-ui-mobile-layout.json'),JSON.stringify(mobileLayout,null,2));
  await page.screenshot({path:path.join(report,'lifecycle-ui-trash-mobile.png'),fullPage:true,animations:'disabled'});
  assert.ok(mobileLayout.document<=mobileLayout.viewport,`mobile page overflows: ${mobileLayout.document} > ${mobileLayout.viewport}`);
  assert.ok(await trash.evaluate(el=>el.scrollWidth<=el.clientWidth));
  await page.setViewportSize({width:1440,height:1000});
  await page.getByRole('button',{name:'恢复',exact:true}).click();await until(async()=>await fs.readFile(path.join(data,'回收测试.txt'),'utf8').catch(()=>null)==='restore these exact bytes','restored original');
  await until(async()=>await page.locator('.trash-entry').count()===0,'trash refreshed');record('desktop/mobile recycle bin restores exact original bytes');
  const restoredLink=trash.locator('#trash-receipt').getByRole('link',{name:'查看相册',exact:true});
  await restoredLink.click();
  await page.getByRole('article',{name:'回收测试.txt',exact:true}).waitFor();
  record('the restore receipt opens the folder containing the restored file');
  await api('delete',{items:[{path:'回收测试.txt',is_dir:false}]});await fs.writeFile(path.join(data,'回收测试.txt'),'new same-name file');
  await page.locator('#trash-button').click();
  await trash.getByRole('button',{name:'恢复',exact:true}).press('Enter');
  const keepBoth=trash.getByRole('button',{name:'保留两份并恢复',exact:true});
  await keepBoth.waitFor();
  await until(()=>keepBoth.evaluate(button=>button===document.activeElement),'focused recovery action after conflict');
  assert.equal(await fs.readFile(path.join(data,'回收测试.txt'),'utf8'),'new same-name file');assert.equal(await page.locator('.trash-entry').count(),1);record('restore conflict preserves both records and current file');
  await page.setViewportSize({width:320,height:720});
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('#main')).marginLeft==='0px');
  assert.ok(await trash.evaluate(el=>el.scrollWidth<=el.clientWidth));
  await keepBoth.press('Enter');
  await trash.getByText('已恢复至 /回收测试-2.txt',{exact:true}).waitFor();
  assert.equal(await fs.readFile(path.join(data,'回收测试-2.txt'),'utf8'),'restore these exact bytes');
  assert.equal(await fs.readFile(path.join(data,'回收测试.txt'),'utf8'),'new same-name file');
  await until(async()=>await page.locator('.trash-entry').count()===0,'kept-both record cleared');
  await until(()=>page.locator('#trash-refresh').evaluate(button=>button===document.activeElement),'focus remains in the empty recycle bin');
  record('a mobile restore conflict offers to keep both and reports the actual filename inside the recycle bin');
  await api('delete',{items:[{path:'回收测试-2.txt',is_dir:false}]});
  await fs.writeFile(path.join(data,'回收测试-2.txt'),'another replacement');
  await page.locator('#trash-refresh').click();
  await page.route('**/api/trash_delete',async route=>{
    const saved=await route.fetch();
    assert.equal(saved.status(),200);
    await route.fulfill({status:503,json:{success:false,error:'Controlled lost permanent deletion reply'}});
  },{times:1});
  await trash.getByRole('button',{name:'永久删除',exact:true}).click();
  const confirmation=page.locator('#form-dialog[open]');
  await confirmation.getByText('回收测试-2.txt',{exact:true}).waitFor();
  // Observe both sides of the lost reply. A missing submit, a failed list
  // refresh and a stale card should fail at distinct points in the test.
  const [lostDeletion,refreshedTrash]=await Promise.all([
    page.waitForResponse('**/api/trash_delete'),
    page.waitForResponse('**/api/trash_list'),
    confirmation.getByRole('button',{name:'永久删除',exact:true}).click(),
  ]);
  assert.equal(lostDeletion.status(),503);
  assert.equal(refreshedTrash.status(),200);
  assert.equal((await refreshedTrash.json()).items.length,0);
  await trash.locator('.trash-entry').waitFor({state:'detached'});
  await page.getByText('「回收测试-2.txt」已不在回收站。',{exact:true}).waitFor();
  assert.equal(await fs.readFile(path.join(data,'回收测试-2.txt'),'utf8'),'another replacement');await rootCrumb.click();record('confirmed permanent deletion reconciles a lost reply and leaves an unrelated same-name file');
  await page.setViewportSize({width:1440,height:1000});
  const album='恢复相册', child='相册中的文件.txt';
  await fs.mkdir(path.join(data,album));
  await fs.writeFile(path.join(data,album,child),'original');
  assert.equal((await api('delete',{items:[{path:album,is_dir:true}]})).status,200);
  const childCheck=page.getByRole('article',{name:child,exact:true}).getByRole('checkbox');
  for(const dir of [album,album+'-2']){
   await fs.mkdir(path.join(data,dir));
   await fs.writeFile(path.join(data,dir,child),'replacement');
   await page.goto(base+'/?dir='+encodeURIComponent(dir));
   await childCheck.check();
  }
  await page.locator('#trash-button').click();
  await trash.locator('#trash-search').fill('/'+album);
  await fs.rename(path.join(data,album+'-2'),path.join(data,'外部移走的相册'));
  await trash.getByRole('button',{name:'恢复',exact:true}).click();
  await trash.getByRole('button',{name:'保留两份并恢复',exact:true}).click();
  await restoredLink.click();
  await childCheck.waitFor();
  assert.equal(new URL(page.url()).searchParams.get('dir'),album+'-2');
  assert.equal(await childCheck.isChecked(),false);
  await page.goBack();
  await trash.locator('.trash-empty-state').waitFor();
  assert.equal(await trash.locator('#trash-search').inputValue(),'/'+album);
  await page.goto(base+'/?dir='+encodeURIComponent(album));
  assert.equal(await childCheck.isChecked(),true);
  await rootCrumb.click();
  record('a numbered restore clears stale picks only at its destination and Back keeps the recycle bin filter');
  await testTrashEmpty({page,data,api,record,until,report});
  const content=Buffer.alloc(17*1024*1024+73);for(let i=0;i<content.length;i++)content[i]=(i*31+17)&255;
  const fixture={name:'断点续传.bin',mimeType:'application/octet-stream',buffer:content};
  let initCount=0,chunkOffsets=[], failSecond=true;
  page.on('request',r=>{if(new URL(r.url()).pathname==='/api/upload_init')initCount++;});
  await page.route('**/api/upload_chunk?*',async route=>{
   const offset=Number(new URL(route.request().url()).searchParams.get('offset'));chunkOffsets.push(offset);
   if(failSecond&&offset>=8*1024*1024){failSecond=false;await route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({success:false,error:'Controlled connection failure'})});}
   else await route.continue();
  });
  await page.locator('#file-input').setInputFiles(fixture);
  await until(async()=>(await page.locator('.upload-row-status').allTextContents()).includes('失败'),'second chunk failure');
  assert.deepEqual(chunkOffsets,[0,8*1024*1024]);assert.equal(initCount,1);
  assert.equal(await fs.stat(path.join(data,fixture.name)).catch(()=>null),null);record('interrupted upload preserves acknowledged chunk without publishing partial file');
  await page.reload();await page.locator('#gallery-app').waitFor();assert.equal(await page.locator('#resume-hint').isVisible(),true);
  await page.locator('#file-input').setInputFiles(fixture);
  await until(async()=>(await page.locator('.upload-row-status').allTextContents()).includes('已完成'),'resume after refresh');
  assert.equal(initCount,1);assert.equal(chunkOffsets[2],8*1024*1024);
  assert.equal(crypto.createHash('sha256').update(await fs.readFile(path.join(data,fixture.name))).digest('hex'),crypto.createHash('sha256').update(content).digest('hex'));record('refresh and reselect resumes same session from server offset with exact content');
  let dropped=false;
  await page.route('**/api/upload_complete',async route=>{
   if(dropped)return route.continue();dropped=true;
   const response=await route.fetch();assert.equal(response.status(),200);
   await route.fulfill({status:503,contentType:'application/json',body:'{"success":false,"error":"Controlled lost completion response"}'});
  });
  const receiptFixture={...fixture,name:'完成回执.bin'};
  await page.locator('#file-input').setInputFiles(receiptFixture);
  await until(async()=>(await page.locator('.upload-row-status').allTextContents()).includes('失败'),'lost completion response');
  const before=chunkOffsets.length,initializations=initCount;
  await page.reload();await page.locator('#gallery-app').waitFor();await page.locator('#file-input').setInputFiles(receiptFixture);
  await until(async()=>(await page.locator('.upload-row-status').allTextContents()).includes('已完成'),'receipt reconciliation');
  assert.equal(chunkOffsets.length,before);assert.equal(initCount,initializations);
  assert.equal((await fs.readdir(data)).filter(n=>n.startsWith('完成回执')).length,1);record('lost completion response reconciles receipt without duplicate file or retransmission');
  await page.unroute('**/api/upload_complete');
  await page.unroute('**/api/upload_chunk?*');
  let held,holdOnce=true,release;
  await page.route('**/api/upload_chunk?*',async route=>{
    if(holdOnce && Number(new URL(route.request().url()).searchParams.get('offset'))>=8*1024*1024){
      holdOnce=false;held=route;await new Promise(r=>{release=r;});await route.abort('aborted').catch(()=>{});
    }else await route.continue();
  });
  await page.locator('#file-input').setInputFiles({...fixture,name:'暂停续传.bin'});
  await until(()=>!!held,'second chunk held');await page.locator('#upload-pause').click();release();
  await until(async()=>(await page.locator('.upload-row-status').allTextContents()).includes('等待中'),'paused chunk');
  await page.locator('#upload-pause').click();await until(async()=>(await page.locator('.upload-row-status').allTextContents()).every(x=>x==='已完成'),'pause then resume');
  assert.equal((await fs.stat(path.join(data,'暂停续传.bin'))).size,content.length);record('pause interrupts resumable transfer and continue completes from confirmed offset');
  await page.unroute('**/api/upload_chunk?*');

  // Cancel after one acknowledged chunk: remove both server payload/session and
  // the browser's saved resume record, without publishing a partial destination.
  let cancelRoute, releaseCancel, cancelledID;
  await page.route('**/api/upload_chunk?*',async route=>{
    const url=new URL(route.request().url());
    if(Number(url.searchParams.get('offset'))>=8*1024*1024){
      cancelledID=url.searchParams.get('id');cancelRoute=route;
      await new Promise(resolve=>{releaseCancel=resolve;});await route.abort('aborted').catch(()=>{});
    }else await route.continue();
  });
  const cancelledName='取消上传.bin';
  await page.locator('#file-input').setInputFiles({...fixture,name:cancelledName});
  await until(()=>!!cancelRoute,'cancel fixture reached second chunk');
  assert.equal((await api('upload_status',{id:cancelledID})).body.offset,8*1024*1024);
  const cancellation=page.waitForResponse(response=>new URL(response.url()).pathname==='/api/upload_cancel');
  await uploadRow(page,cancelledName).getByRole('button',{name:'取消上传',exact:true}).click();
  assert.equal((await cancellation).status(),200);releaseCancel();
  await until(async()=>await uploadRow(page,cancelledName).locator('.upload-row-status').innerText()==='已取消','cancelled upload row');
  assert.equal((await api('upload_status',{id:cancelledID})).status,404);
  assert.equal(await fs.stat(path.join(data,'.gallery-uploads',cancelledID)).catch(()=>null),null);
  assert.equal(await fs.stat(path.join(data,cancelledName)).catch(()=>null),null);
  await until(async()=>!await page.evaluate(id=>Object.keys(localStorage).filter(key=>key.startsWith('gallery.resume.v1.'))
    .some(key=>JSON.parse(localStorage.getItem(key)||'[]').some(record=>record.id===id)),cancelledID),'browser cancellation record removed');
  record('cancel removes acknowledged payload, resume session and browser record without publishing a file');
  await page.unroute('**/api/upload_chunk?*');

  // Matching name and size are insufficient: selecting different
  // bytes after refresh must initialize a distinct session at offset zero.
  const sameName='同名不同内容.bin';
  let originalID,changedID,wrongFileFailure=true,changedOffsets=[];
  await page.route('**/api/upload_chunk?*',async route=>{
    const url=new URL(route.request().url()),offset=Number(url.searchParams.get('offset')),id=url.searchParams.get('id');
    if(!originalID) originalID=id;
    if(id!==originalID){changedID=id;changedOffsets.push(offset);}
    if(wrongFileFailure&&id===originalID&&offset>=8*1024*1024){
      wrongFileFailure=false;await route.fulfill({status:503,contentType:'application/json',body:'{"success":false,"error":"Controlled content identity interruption"}'});
    }else await route.continue();
  });
  await page.locator('#file-input').setInputFiles({...fixture,name:sameName});
  await until(async()=>await uploadRow(page,sameName).locator('.upload-row-status').innerText()==='失败','same-name original interrupted');
  assert.equal((await api('upload_status',{id:originalID})).body.offset,8*1024*1024);
  const beforeDifferentFile=initCount;
  await page.reload();await page.locator('#gallery-app').waitFor();
  const different=Buffer.from(content);different[17]^=255;different[8*1024*1024+23]^=255;
  await page.locator('#file-input').setInputFiles({...fixture,name:sameName,buffer:different});
  await until(async()=>await uploadRow(page,sameName).locator('.upload-row-status').innerText()==='已完成','different same-name content completes');
  assert.equal(initCount,beforeDifferentFile+1);assert.notEqual(changedID,originalID);
  assert.deepEqual(changedOffsets,[0,8*1024*1024,16*1024*1024]);
  assert.equal((await api('upload_status',{id:originalID})).body.offset,8*1024*1024);
  assert.equal(crypto.createHash('sha256').update(await fs.readFile(path.join(data,sameName))).digest('hex'),crypto.createHash('sha256').update(different).digest('hex'));
  assert.equal((await api('upload_cancel',{id:originalID})).status,200);
  record('same-name same-size different content starts a new session and never appends to the original upload');
  await page.unroute('**/api/upload_chunk?*');
  const receiptFiles=await fs.readdir(path.join(data,'.gallery-uploads'));
  const receipts=await Promise.all(receiptFiles.map(id=>fs.readFile(path.join(data,'.gallery-uploads',id,'record.json'),'utf8').then(JSON.parse)));
  const completedReceipts=receipts.filter(record=>record.state==='complete');
  assert.ok(completedReceipts.length>=3);
  assert.ok(completedReceipts.every(record=>record.acknowledged===true));
  record('observed completions are acknowledged so batch uploads can reclaim receipt capacity');

  // Completion acknowledgments have a separate durable queue. Faults below
  // affect only this isolated browser/service and never rewrite server records.
  const ackFixture={name:'ack-request-loss.bin',mimeType:'application/octet-stream',buffer:Buffer.alloc(9*1024*1024,23)};
  const ackRequests=[],ackInitializations=[];
  page.on('request',request=>{
    const route=new URL(request.url()).pathname;
    if(route==='/api/upload_ack') ackRequests.push(request.postDataJSON().id);
    if(route==='/api/upload_init') ackInitializations.push(request.postDataJSON().filename);
  });
  const storageKeys=await page.evaluate(()=>({resume:'gallery.resume.v1.'+globalThis.__GALLERY__.upload_scope,
    ack:'gallery.upload-ack.v1.'+globalThis.__GALLERY__.upload_scope+'.'}));
  const pendingIDs=()=>page.evaluate(prefix=>Object.keys(localStorage).filter(key=>key.startsWith(prefix)).map(key=>key.slice(prefix.length)),storageKeys.ack);
  const savedResume=()=>page.evaluate(key=>JSON.parse(localStorage.getItem(key)||'[]'),storageKeys.resume);
  const receipt=id=>fs.readFile(path.join(data,'.gallery-uploads',id,'record.json'),'utf8').then(JSON.parse);
  const uploadAckFixture=async name=>{
    await page.locator('#file-input').setInputFiles({...ackFixture,name});
    await until(async()=>await uploadRow(page,name).locator('.upload-row-status').innerText()==='已完成','ack fixture completed: '+name);
  };
  const fileCopies=async name=>(await fs.readdir(data)).filter(filename=>filename.startsWith(name.slice(0,-4))&&filename.endsWith('.bin')).length;

  // An acknowledgment response can disappear after the server accepted it.
  // Remove that already-acknowledged receipt through the real API to exercise
  // the same 404 reconciliation used when normal admission has evicted it.
  let responseLostID;
  await page.route('**/api/upload_ack',async route=>{
    responseLostID=route.request().postDataJSON().id;
    const response=await route.fetch();assert.equal(response.status(),200);
    await route.fulfill({status:503,contentType:'application/json',body:'{"success":false,"error":"Controlled lost ack response"}'});
  });
  const responseLostName='ack-response-loss.bin';await uploadAckFixture(responseLostName);
  assert.equal((await receipt(responseLostID)).acknowledged,true);
  assert.ok((await pendingIDs()).includes(responseLostID));
  assert.ok(!(await savedResume()).some(record=>record.id===responseLostID));
  assert.equal((await api('upload_cancel',{id:responseLostID})).status,200);
  const initBeforeReload=ackInitializations.length;
  await page.unroute('**/api/upload_ack');await page.reload();await page.locator('#gallery-app').waitFor();
  await until(async()=>!(await pendingIDs()).includes(responseLostID),'404 acknowledgment reconciled');
  assert.equal(ackInitializations.length,initBeforeReload);assert.equal(await fileCopies(responseLostName),1);
  record('lost acknowledgment response and removed receipt reconcile without re-uploading the saved file');

  // A failed durable pending write must keep the original resumable record.
  // Once browser storage works again, selecting the same file reconciles the
  // known server completion instead of initializing a duplicate upload.
  await page.evaluate(prefix=>{
    const original=Storage.prototype.setItem;
    Storage.prototype.setItem=function(key,value){if(String(key).startsWith(prefix))throw new DOMException('Controlled full storage','QuotaExceededError');return original.call(this,key,value);};
  },storageKeys.ack);
  const storageFailureName='ack-storage-failure.bin';await uploadAckFixture(storageFailureName);
  const retained=(await savedResume()).find(record=>record.path===storageFailureName);assert.ok(retained);
  assert.equal((await receipt(retained.id)).state,'complete');assert.notEqual((await receipt(retained.id)).acknowledged,true);
  assert.ok(!ackRequests.includes(retained.id));
  assert.equal((await pendingIDs()).length,0);
  const beforeStorageReload=ackInitializations.length;
  await page.reload();await page.locator('#gallery-app').waitFor();
  await uploadAckFixture(storageFailureName);
  await until(async()=>(await receipt(retained.id)).acknowledged===true,'storage failure recovered');
  assert.equal(ackInitializations.length,beforeStorageReload);assert.equal(await fileCopies(storageFailureName),1);
  assert.ok(!(await savedResume()).some(record=>record.id===retained.id));
  record('pending-ack storage failure retains the resume record and reselect reconciles without a duplicate');

  // The pending receipt may be durable while removal of its old resume entry
  // fails. Do not acknowledge until both durable ordering steps succeed.
  const removalFailureName='ack-resume-removal-failure.bin';
  await page.evaluate(({key,target})=>{
    const original=Storage.prototype.setItem;
    Storage.prototype.setItem=function(name,value){
      if(name===key&&JSON.parse(localStorage.getItem(key)||'[]').some(record=>record.path===target)&&!JSON.parse(value).some(record=>record.path===target))
        throw new DOMException('Controlled storage write failure','QuotaExceededError');
      return original.call(this,name,value);
    };
  },{key:storageKeys.resume,target:removalFailureName});
  await uploadAckFixture(removalFailureName);
  const removalPending=(await savedResume()).find(record=>record.path===removalFailureName);assert.ok(removalPending);
  assert.ok((await pendingIDs()).includes(removalPending.id));assert.ok(!ackRequests.includes(removalPending.id));
  await page.reload();await page.locator('#gallery-app').waitFor();
  await until(async()=>(await receipt(removalPending.id)).acknowledged===true,'old resume removal retried before ack');
  assert.ok(!(await savedResume()).some(record=>record.id===removalPending.id));
  assert.ok(!(await pendingIDs()).includes(removalPending.id));assert.equal(await fileCopies(removalFailureName),1);
  record('failed resume-record removal keeps the completion queued until reload safely acknowledges it');

  // Scope and terminal responses are deterministic browser fixtures. Unknown
  // scopes must never send requests with the currently logged-in credentials.
  const expiredID=crypto.randomBytes(32).toString('hex'),goneID=crypto.randomBytes(32).toString('hex'),foreignID=crypto.randomBytes(32).toString('hex');
  const foreignKey='gallery.upload-ack.v1.unrelated-account-root.'+foreignID;
  await page.evaluate(({prefix,expiredID,goneID,foreignKey})=>{
    localStorage.setItem(prefix+expiredID,JSON.stringify({expires_at:Math.floor(Date.now()/1000)-1}));
    localStorage.setItem(prefix+goneID,JSON.stringify({expires_at:Math.floor(Date.now()/1000)+3600}));
    localStorage.setItem(foreignKey,JSON.stringify({expires_at:Math.floor(Date.now()/1000)+3600}));
  },{prefix:storageKeys.ack,expiredID,goneID,foreignKey});
  await page.route('**/api/upload_ack',async route=>{
    if(route.request().postDataJSON().id===goneID)await route.fulfill({status:410,contentType:'application/json',body:'{"success":false,"error":"Controlled expired receipt"}'});
    else await route.continue();
  });
  await page.reload();await page.locator('#gallery-app').waitFor();
  await until(async()=>!(await pendingIDs()).includes(goneID),'410 receipt removed');
  assert.ok(!ackRequests.includes(expiredID));assert.ok(!ackRequests.includes(foreignID));
  assert.ok(!(await pendingIDs()).includes(expiredID));
  assert.notEqual(await page.evaluate(key=>localStorage.getItem(key),foreignKey),null);
  await page.evaluate(key=>localStorage.removeItem(key),foreignKey);await page.unroute('**/api/upload_ack');
  record('expired and 410 acknowledgment entries clear while a different account/root scope stays untouched');

  // Start with an empty receipt store so the actual 256-record service limit
  // can be exercised without editing private metadata or large payloads.
  for(const id of await fs.readdir(path.join(data,'.gallery-uploads')))
    assert.equal((await api('upload_cancel',{id})).status,200);
  let requestLostID;
  await page.route('**/api/upload_ack',async route=>{
    requestLostID=route.request().postDataJSON().id;await route.abort('failed');
  });
  await uploadAckFixture(ackFixture.name);
  assert.ok((await pendingIDs()).includes(requestLostID));assert.ok(!(await savedResume()).some(record=>record.id===requestLostID));
  assert.notEqual((await receipt(requestLostID)).acknowledged,true);
  await until(()=>ackRequests.filter(id=>id===requestLostID).length===3,'bounded acknowledgment retries');
  await delay(1500);assert.equal(ackRequests.filter(id=>id===requestLostID).length,3);
  record('lost acknowledgment request keeps durable completion state and stops after three automatic attempts');
  const emptyFingerprint=crypto.createHash('sha256').digest('hex');
  const capacity=await page.evaluate(async fingerprint=>{
    const api=async(action,body)=>{const response=await fetch('/api/'+action,{method:'POST',headers:{'Content-Type':'application/json','X-Gallery-CSRF':globalThis.__GALLERY__.session_token},body:JSON.stringify(body)});return {status:response.status,body:await response.json()};};
    for(let i=0;i<255;i++){
      const initialized=await api('upload_init',{filename:'ack-capacity-'+i+'.txt',size:0,fingerprint,fingerprint_algorithm:'sha256-chunks-v1'});
      if(initialized.status!==200)throw Error('Capacity fixture init '+i+': '+initialized.status);
      const completed=await api('upload_complete',{id:initialized.body.id});
      if(completed.status!==200)throw Error('Capacity fixture completion '+i+': '+completed.status);
    }
    return api('upload_init',{filename:'ack-capacity-blocked.txt',size:0,fingerprint,fingerprint_algorithm:'sha256-chunks-v1'});
  },emptyFingerprint);
  assert.equal(capacity.status,429);assert.match(capacity.body.error,/acknowledgment or expiry/);
  await page.unroute('**/api/upload_ack');await page.reload();await page.locator('#gallery-app').waitFor();
  await until(async()=>(await receipt(requestLostID)).acknowledged===true,'reload acknowledges lost request');
  await until(async()=>!(await pendingIDs()).includes(requestLostID),'durable acknowledgment queue cleared');
  const recovered=await api('upload_init',{filename:'ack-capacity-recovered.txt',size:0,fingerprint:emptyFingerprint,fingerprint_algorithm:'sha256-chunks-v1'});
  assert.equal(recovered.status,200);assert.equal((await api('upload_cancel',{id:recovered.body.id})).status,200);
  const remaining=await Promise.all((await fs.readdir(path.join(data,'.gallery-uploads'))).map(receipt));
  assert.equal(remaining.length,255);assert.ok(remaining.every(record=>record.acknowledged!==true));
  assert.equal(await fileCopies(ackFixture.name),1);
  record('reload retries a lost acknowledgment and restores admission at 256 receipts without evicting unobserved completions');
  await page.screenshot({path:path.join(report,'lifecycle-ui-uploads.png'),fullPage:true});
  assert.deepEqual(errors,[]);record('no browser JavaScript errors');
  const fingerprint=spawnSync('python3',['-c',"import runpy;print(runpy.run_path('scripts/test-deployment.py')['source_fingerprint']())"],{encoding:'utf8'});assert.equal(fingerprint.status,0,fingerprint.stderr);
  assert.equal(crypto.createHash('sha256').update(await fs.readFile(binary)).digest('hex'),artifactSHA256,'test binary changed while the browser was running');
  await fs.writeFile(path.join(report,'lifecycle-ui.json'),JSON.stringify({status:'passed',checks,check_count:checks.length,source_sha256:fingerprint.stdout.trim(),artifact_sha256:artifactSHA256,timestamp:new Date().toISOString()},null,2));
 }catch(error){if(page)await page.screenshot({path:path.join(report,'lifecycle-ui-failure.png'),fullPage:true}).catch(()=>{});throw error;}
 finally{if(browser)await browser.close();if(service){service.kill('SIGTERM');await new Promise(resolve=>{service.once('exit',resolve);setTimeout(resolve,5000).unref();});}await fs.rm(temp,{recursive:true,force:true});}
})().catch(error=>{console.error(error);process.exitCode=1;});
