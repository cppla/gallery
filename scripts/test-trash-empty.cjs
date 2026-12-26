// Browser checks use only the lifecycle runner's generated, disposable data root.
const fs=require('node:fs/promises'), path=require('node:path'), assert=require('node:assert/strict');

async function testTrashEmpty({page,data,api,record,until,report}) {
  const empty=page.locator('#trash-empty'), refresh=page.locator('#trash-refresh');
  const trash=page.getByRole('region',{name:'回收站',exact:true});
  const names=['批量清空一.JFIF','批量清空二.jpg','批量清空目录','确认前新增.txt'];
  const items=names.map((name,index)=>({path:name,is_dir:index===2}));
  let requests=0, release, held=false, phase='reject';
  const countRequest=request=>{if(new URL(request.url()).pathname==='/api/trash_empty')requests++;};
  page.on('request',countRequest);
  try {
    await page.locator('#trash-button').click();
    await until(async()=>await refresh.isEnabled(),'empty recycle bin loaded');
    assert.equal(await empty.isDisabled(),true);
    assert.equal(await page.locator('.trash-entry').count(),0);
    record('empty recycle bin disables the bulk deletion button');

    await fs.writeFile(path.join(data,names[0]),'first original');
    await fs.writeFile(path.join(data,names[1]),'second original');
    await fs.mkdir(path.join(data,names[2],'nested'),{recursive:true});
    await fs.writeFile(path.join(data,names[2],'nested','保留原字节.txt'),'nested original');
    assert.equal((await api('delete',{items:items.slice(0,3)})).status,200);
    await fs.writeFile(path.join(data,names[0]),'unrelated same-name replacement');
    await refresh.click();
    await until(async()=>await page.locator('.trash-entry').count()===3&&await empty.isEnabled(),'bulk fixtures listed');
    const folder=trash.locator('.file-card.is-folder').filter({hasText:names[2]});
    await folder.waitFor();
    const glyph=name=>trash.getByRole('article',{name,exact:true}).locator('.file-preview svg path').getAttribute('d');
    assert.equal(await glyph(names[0]),await glyph(names[1]),'JFIF must use the same photo icon as JPEG without MIME metadata');
    const search=trash.locator('#trash-search');
    await search.fill(names[2]);
    assert.deepEqual(await trash.locator('.trash-path').allTextContents(),[names[2]]);
    await trash.getByRole('button',{name:'清除搜索'}).click();
    assert.ok(await search.evaluate(input=>input===document.activeElement&&!input.value));
    assert.equal(await trash.locator('.trash-entry').count(),3);
    const list=trash.locator('#trash-list');
    const wasList=await list.evaluate(el=>el.classList.contains('layout-list'));
    await trash.locator('#trash-layout').click();
    assert.equal(await list.evaluate(el=>el.classList.contains('layout-list')),!wasList);
    assert.equal(await folder.isVisible(),true);
    const direction=trash.locator('#trash-sort-direction');
    const originalDirection=await direction.getAttribute('aria-description');
    assert.match(originalDirection,/^(升序|降序)$/);
    await direction.click();
    assert.equal(await direction.getAttribute('aria-description'),originalDirection==='升序'?'降序':'升序');
    record('recycled folders use the file card layout and stay accessible after searching and switching views');

    for(const width of [390,320]) {
      await page.setViewportSize({width,height:844});
      await page.waitForFunction(()=>getComputedStyle(document.querySelector('#main')).marginLeft==='0px'&&document.querySelector('#sidebar').getBoundingClientRect().right<=0);
      assert.ok(await trash.evaluate(el=>el.scrollWidth<=el.clientWidth),`${width}px recycle bin overflows`);
      for(const button of [empty,refresh,folder.getByRole('button',{name:'恢复',exact:true}),folder.getByRole('button',{name:'永久删除',exact:true})]) {
        const bounds=await button.boundingBox();
        assert.ok(bounds&&bounds.x>=0&&bounds.x+bounds.width<=width,`${width}px: ${await button.textContent()} is outside the viewport`);
      }
      await page.screenshot({path:path.join(report,`lifecycle-ui-trash-empty-${width}.png`),fullPage:true,animations:'disabled'});
    }
    await page.setViewportSize({width:1440,height:1000});
    await page.screenshot({path:path.join(report,'lifecycle-ui-trash-empty-desktop.png'),fullPage:true,animations:'disabled'});
    record('recycle bin actions fit desktop and 390/320px mobile workspaces');

    await empty.click();
    await page.locator('#form-dialog[open]').waitFor();
    assert.deepEqual((await page.locator('#dialog-content li').allTextContents()).sort(),names.slice(0,3).sort());
    await fs.writeFile(path.join(data,names[3]),'newly recycled original');
    assert.equal((await api('delete',{items:[items[3]]})).status,200);
    const stale=page.waitForResponse(response=>new URL(response.url()).pathname==='/api/trash_empty');
    await page.locator('#dialog-submit').click();
    assert.equal((await stale).status(),409);
    await until(async()=>await empty.isEnabled()&&await trash.locator('.trash-entry').count()===4,'stale confirmation refresh');
    record('emptying a changed recycle bin preserves every record and requires a fresh confirmation');
    const before=(await api('trash_list',{})).body.items;
    assert.equal(before.length,4);
    await empty.click();
    await page.locator('#form-dialog[open]').waitFor();
    assert.equal(await page.locator('#dialog-title').innerText(),'清空回收站');
    assert.equal(await page.locator('#dialog-submit').innerText(),'永久清空');
    assert.deepEqual((await page.locator('#dialog-content li').allTextContents()).sort(),[...names].sort());
    assert.match(await page.locator('#dialog-content').innerText(),/无法恢复|不可恢复/);
    await page.screenshot({path:path.join(report,'lifecycle-ui-trash-empty-confirm.png'),fullPage:true});
    await page.locator('#dialog-cancel').click();
    await until(async()=>await empty.isEnabled(),'bulk cancellation unlocks actions');
    assert.ok(await empty.evaluate(button=>button===document.activeElement));
    assert.equal(requests,1);
    assert.equal((await api('trash_list',{})).body.items.length,4);
    for(const entry of before) {
      const payload=path.join(data,'.gallery-trash',entry.id,'payload');
      if(entry.path===names[2])assert.equal(await fs.readFile(path.join(payload,'nested','保留原字节.txt'),'utf8'),'nested original');
      else assert.equal(await fs.readFile(payload,'utf8'),entry.path===names[0]?'first original':entry.path===names[1]?'second original':'newly recycled original');
    }
    record('bulk confirmation refreshes its itemized list and cancellation preserves every payload');

    await page.route('**/api/trash_empty',async route=>{
      if(phase==='reject') {
        await route.fulfill({status:503,contentType:'application/json',body:JSON.stringify({success:false,error:'Controlled empty rejection',deleted:0})});
      } else if(phase==='partial') {
        const entry=(await api('trash_list',{})).body.items[0];
        assert.equal((await api('trash_delete',{id:entry.id})).status,200);
        await route.fulfill({status:400,contentType:'application/json',body:JSON.stringify({success:false,error:'Controlled partial empty failure',deleted:1})});
      } else {
        held=true;
        await new Promise(resolve=>{release=resolve;});
        await route.continue();
      }
    });
    const confirm=async()=>{
      await empty.click();
      await page.locator('#form-dialog[open]').waitFor();
      await page.locator('#dialog-submit').click();
    };
    await confirm();
    await until(async()=>await empty.isEnabled()&&(await page.locator('.toast.error').allTextContents()).some(text=>text.includes('Controlled empty rejection')),'bulk rejection and retry');
    assert.equal(await page.locator('.trash-entry').count(),4);
    assert.equal(requests,2);
    assert.equal((await api('trash_list',{})).body.items.length,4);
    record('rejected bulk deletion reports its error and enables retry without losing records');

    phase='partial';
    await confirm();
    await until(async()=>await empty.isEnabled()&&await page.locator('.trash-entry').count()===3&&(await page.locator('.toast.error').allTextContents()).some(text=>text.includes('Controlled partial empty failure')),'partial bulk failure refresh');
    assert.equal(requests,3);
    const remaining=(await api('trash_list',{})).body.items;
    assert.deepEqual((await page.locator('.trash-path').allTextContents()).sort(),remaining.map(entry=>entry.path).sort());
    record('simulated partial bulk failure refreshes the actual remaining records before retry');

    phase='success';
    await confirm();
    await until(()=>held,'bulk deletion held in flight');
    assert.equal(requests,4);
    assert.equal(await empty.isDisabled(),true);
    assert.equal(await refresh.isDisabled(),true);
    assert.equal(await page.locator('.trash-actions button:enabled').count(),0);
    await empty.evaluate(button=>{
      button.click();
      button.dispatchEvent(new MouseEvent('click',{bubbles:true}));
      button.dispatchEvent(new MouseEvent('click',{bubbles:true}));
    });
    assert.equal(await page.locator('#form-dialog').evaluate(dialog=>dialog.open),false);
    const response=page.waitForResponse(result=>new URL(result.url()).pathname==='/api/trash_empty');
    release();release=null;
    const completed=await response;
    assert.equal(completed.status(),200);
    assert.deepEqual(await completed.json(),{success:true,deleted:3});
    await until(async()=>await page.locator('.trash-entry').count()===0&&await refresh.isEnabled(),'bulk deletion completes and refreshes');
    assert.equal(requests,4);
    assert.equal(await empty.isDisabled(),true);
    assert.match(await page.locator('#trash-list').innerText(),/回收站是空的/);
    assert.equal((await api('trash_list',{})).body.items.length,0);
    for(const entry of before)assert.equal(await fs.stat(path.join(data,'.gallery-trash',entry.id)).catch(()=>null),null);
    assert.equal(await fs.readFile(path.join(data,names[0]),'utf8'),'unrelated same-name replacement');
    assert.equal(await fs.readFile(path.join(data,'回收测试.txt'),'utf8'),'new same-name file');
    record('one bulk request removes all remaining file and folder payloads, blocks repeats, and preserves live files');
    await testSelectedTrashItems({page,data,api,record,until,trash,refresh});

    const album='另一窗口恢复的相册';
    await fs.mkdir(path.join(data,album));
    assert.equal((await api('delete',{items:[{path:album,is_dir:true}]})).status,200);
    await page.locator('#breadcrumbs').getByRole('button',{name:'文件空间',exact:true}).click();
    const files=page.locator('#files');
    const albumCard=files.getByRole('article',{name:album,exact:true});
    await until(async()=>await files.isVisible()&&!(await files.getAttribute('aria-busy')),'album listing cached before restore');
    assert.equal(await albumCard.count(),0);
    await page.locator('#trash-button').click();
    const recycled=trash.getByRole('article',{name:album,exact:true});
    await recycled.waitFor();
    assert.equal((await api('trash_restore',{id:await recycled.getAttribute('data-id')})).status,200);
    await refresh.click();
    await until(async()=>await trash.locator('.trash-empty-state').isVisible()&&await refresh.isEnabled(),'external restore reconciled in trash');
    await page.goBack();
    await until(async()=>await files.isVisible()&&!(await files.getAttribute('aria-busy')),'album listing after returning from trash');
    assert.equal(await albumCard.count(),1,'the restored album must also be back in the file listing');
    await page.locator('#directory-tree .tree-open').filter({hasText:album}).waitFor();
    record('returning from the recycle bin shows an album restored by another client in the file listing and tree');
  } finally {
    if(release)release();
    await page.unroute('**/api/trash_empty');
    page.off('request',countRequest);
  }
}

async function testSelectedTrashItems({page,data,api,record,until,trash,refresh}) {
  const note='笔记.verylongfileextensionforanarchive';
  const paths=['来源甲/'+note,'来源乙/'+note,'整本相册'];
  const items=paths.map((path,index)=>({path,is_dir:index===2}));
  const nested=path.join(data,paths[2],'照片.txt');
  for(const [index,name] of paths.slice(0,2).entries()) {
    const filename=path.join(data,name);
    await fs.mkdir(path.dirname(filename));
    await fs.writeFile(filename,'notes '+index);
  }
  await fs.mkdir(path.dirname(nested));
  await fs.writeFile(nested,'original album contents');
  const recycle=async selected=>{
    assert.equal((await api('delete',{items:selected})).status,200);
    await refresh.click();
    await until(async()=>await trash.locator('.trash-entry').count()===3&&await refresh.isEnabled(),'selection fixtures loaded');
  };
  const checkbox=name=>trash.getByRole('checkbox',{name:'选择 '+name,exact:true});
  await recycle(items);
  const list=trash.locator('#trash-list');
  const wasGrid=await list.evaluate(el=>el.classList.contains('layout-grid'));
  if(wasGrid)await trash.locator('#trash-layout').click();
  const search=trash.locator('#trash-search'), headings=trash.locator('#trash-headings');
  const byName=headings.locator('[data-sort="name"]');
  await byName.click();
  assert.equal(await byName.getAttribute('data-direction'),'asc');
  await search.fill('不存在的来源');
  assert.equal(await list.locator('.trash-empty-state h2').innerText(),'没有找到匹配的文件');
  assert.equal(await headings.isHidden(),true);
  for(const [query,expected] of [['/'+paths[0],paths[0]],[paths[1],paths[1]]]) {
    await search.fill(query);
    assert.deepEqual(await list.locator('.trash-path').allTextContents(),[expected]);
    assert.equal(await byName.isVisible(),true);
    assert.equal(await byName.getAttribute('data-direction'),'asc');
  }
  await search.fill('');
  await trash.locator('#trash-layout').click();
  assert.equal(await list.evaluate(el=>el.classList.contains('layout-grid')),true);
  assert.equal(await headings.isHidden(),true);
  await trash.locator('#trash-layout').click();
  assert.equal(await byName.isVisible(),true);
  record('recycle bin search accepts both original path forms and restores sorted headings only for nonempty lists');
  await page.setViewportSize({width:320,height:720});
  await page.waitForFunction(()=>getComputedStyle(document.querySelector('#main')).marginLeft==='0px');
  const entry=trash.getByRole('article',{name:note,exact:true}).filter({hasText:paths[0]});
  assert.ok((await entry.locator('.file-details').boundingBox()).width>=100);
  assert.ok(await entry.evaluate(el=>el.scrollWidth<=el.clientWidth));
  await page.setViewportSize({width:1440,height:1000});
  record('long extensions leave room for the original path in a 320px recycle bin list');
  await fs.writeFile(path.join(data,paths[1]),'live replacement');
  await checkbox(paths[0]).check();
  await checkbox(paths[1]).check();
  await checkbox(paths[2]).check();
  const toolbar=trash.locator('#trash-selection-toolbar');
  const selectedIDs=await trash.locator('.trash-entry input:checked').evaluateAll(nodes=>nodes.map(node=>node.dataset.trashId).sort());
  await search.fill('来源甲');
  const restores=[];
  const countRestore=request=>{if(new URL(request.url()).pathname==='/api/trash_restore')restores.push(request.postDataJSON());};
  page.on('request',countRestore);
  try {
    await toolbar.getByRole('button',{name:'恢复所选',exact:true}).click();
    await until(async()=>await trash.locator('.trash-entry').count()===0&&await refresh.isEnabled(),'selected files and folders restored');
  } finally {
    page.off('request',countRestore);
  }
  assert.equal(restores.length,1);
  assert.deepEqual(restores[0].ids.sort(),selectedIDs);
  const review=trash.getByRole('button',{name:'查看未恢复项',exact:true});
  await review.click();
  assert.equal(await search.inputValue(),'来源甲');
  assert.deepEqual(await trash.locator('.trash-path').allTextContents(),[paths[1]]);
  assert.equal(await fs.readFile(path.join(data,paths[0]),'utf8'),'notes 0');
  assert.equal(await fs.readFile(nested,'utf8'),'original album contents');
  assert.equal(await checkbox(paths[1]).isChecked(),true);
  const keepBoth=trash.getByRole('button',{name:'保留两份并恢复',exact:true});
  assert.equal(await keepBoth.evaluate(button=>button===document.activeElement),true);
  await trash.getByRole('button',{name:'返回搜索结果',exact:true}).click();
  assert.equal(await search.inputValue(),'来源甲');
  assert.equal(await list.locator('.trash-entry').count(),0);
  await review.click();
  await refresh.click();
  await keepBoth.waitFor();
  await search.fill('');
  assert.equal(await review.isHidden(),true);
  assert.equal(await checkbox(paths[1]).isChecked(),true);
  record('hidden restore failures are reachable without losing the search or the selected item');
  assert.equal(await fs.readFile(path.join(data,paths[1]),'utf8'),'live replacement');
  await page.route('**/api/trash_list',route=>route.fulfill({status:503,json:{error:'Controlled refresh failure'}}),{times:1});
  await refresh.click();
  await until(async()=>await toolbar.isHidden()&&await refresh.isEnabled(),'failed listing hides unavailable actions');
  assert.equal(await headings.isHidden(),true);
  await refresh.press('Delete');
  assert.equal(await page.locator('#form-dialog[open]').count(),0);
  assert.equal(await trash.locator('#trash-empty').isDisabled(),true);
  await refresh.click();
  await checkbox(paths[1]).waitFor();
  assert.equal(await byName.isVisible(),true);
  assert.equal(await byName.getAttribute('data-direction'),'asc');
  assert.equal(await checkbox(paths[1]).isChecked(),true);
  assert.equal(await trash.getByRole('button',{name:'保留两份并恢复',exact:true}).isVisible(),true);
  record('batch restore returns the file and folder while retaining a conflicting selection and its live replacement');

  const scope=await page.evaluate(()=>globalThis.__GALLERY__.upload_scope);
  let sentScope;
  await page.route('**/api/trash_list',route=>{
    const headers=route.request().headers();
    sentScope=headers['x-gallery-scope'];
    return route.continue({headers:{...headers,'x-gallery-scope':'a previous library'}});
  },{times:1});
  await refresh.click();
  await trash.locator('#trash-summary').getByRole('link',{name:'重新打开文件空间'}).waitFor();
  assert.equal(sentScope,scope);
  assert.equal(await trash.locator('.trash-entry').count(),0);
  assert.equal(await toolbar.isHidden(),true);
  assert.equal(await trash.locator('#trash-empty').isDisabled(),true);
  await refresh.click();
  await checkbox(paths[1]).waitFor();
  assert.equal(await checkbox(paths[1]).isChecked(),false);
  record('a changed library clears the recycle bin and its selection and offers to reopen the current account');

  await recycle([items[0],items[2]]);
  const selectedPaths=paths.slice(0,2).sort();
  await search.fill('来源');
  assert.deepEqual((await trash.locator('.trash-path').allTextContents()).sort(),selectedPaths);
  await checkbox(paths[0]).check();
  await toolbar.locator('#trash-select-all').check();
  await search.press('Escape');
  assert.ok(await search.evaluate(input=>!input.value&&input===document.activeElement));
  assert.equal(await trash.locator('.trash-entry input:checked').count(),2);
  await search.fill(paths[2]);
  assert.equal(await checkbox(paths[2]).isChecked(),false);
  assert.match(await toolbar.locator('#trash-selection-hidden').innerText(),/2/);
  await toolbar.getByRole('button',{name:'永久删除所选',exact:true}).click();
  await page.locator('#form-dialog[open]').waitFor();
  assert.deepEqual((await page.locator('#dialog-content li').allTextContents()).sort(),selectedPaths);
  await page.locator('#dialog-submit').click();
  await until(async()=>await trash.locator('.trash-entry').count()===1&&await refresh.isEnabled(),'permanently deleted selection');
  const remaining=(await api('trash_list',{})).body.items;
  assert.deepEqual(remaining.map(entry=>entry.path),[paths[2]]);
  assert.equal(await fs.readFile(path.join(data,'.gallery-trash',remaining[0].id,'payload','照片.txt'),'utf8'),'original album contents');
  record('select-all uses the current search, confirms full paths, and only deletes the chosen records');

  const matches=Array.from({length:101},(_,i)=>({...remaining[0],id:i.toString(16).padStart(64,'0'),path:'分页-'+i+'.txt',is_dir:false}));
  let listed=matches;
  await page.route('**/api/trash_list',route=>route.fulfill({json:{items:listed,bytes:listed.length,max_bytes:0}}));
  try {
    await search.fill('分页');
    await refresh.click();
    const cards=trash.locator('.trash-entry');
    await until(async()=>await cards.count()===100&&await refresh.isEnabled(),'first page of recycle bin loaded');
    await cards.first().getByRole('checkbox').check();
    await toolbar.locator('#trash-select-all').check();
    assert.match(await toolbar.locator('#trash-selection-count').innerText(),/101/);
    assert.equal(await toolbar.locator('#trash-selection-hidden').isHidden(),true);
    await trash.locator('#trash-more').press('Enter');
    assert.equal(await cards.locator('input:checked').count(),101);
    assert.ok(await cards.last().getByRole('checkbox').evaluate(check=>check===document.activeElement));
    record('select-all includes matches beyond the first page and marks newly loaded cards as selected');

    const requests=[], replacement={...matches[0],id:'f'.repeat(64)};
    let retry=false;
    await page.route('**/api/trash_delete',async route=>{
      const {ids}=route.request().postDataJSON();
      requests.push(ids);
      if (!retry) {
        // Three of the first batch committed before the connection broke.
        const removed=new Set(ids.slice(0,3));
        listed=[...matches.filter(entry=>!removed.has(entry.id)),replacement];
        return route.abort('failed');
      }
      if (ids.length>50) return route.fulfill({status:413,json:{error:'Request exceeds the configured limit'}});
      const removed=new Set(ids);
      listed=listed.filter(entry=>!removed.has(entry.id));
      return route.fulfill({json:{success:true,results:Object.fromEntries(ids.map(id=>[id,{success:true}]))}});
    });
    const confirmSelection=async()=>{
      await toolbar.getByRole('button',{name:'永久删除所选',exact:true}).click();
      await page.locator('#dialog-submit').click();
    };
    await confirmSelection();
    await until(async()=>await cards.count()===99&&await refresh.isEnabled(),'partial batch reconciled');
    assert.equal(requests.length,1);
    assert.deepEqual(requests[0],matches.slice(0,100).map(entry=>entry.id));
    const survivors=matches.slice(3).map(entry=>entry.id);
    assert.deepEqual(await cards.locator('input:checked').evaluateAll(nodes=>nodes.map(node=>node.dataset.trashId).sort()),survivors);
    assert.equal(await cards.locator('[data-trash-id="'+replacement.id+'"]').isChecked(),false);
    retry=true;
    await confirmSelection();
    await until(async()=>await cards.count()===1&&await refresh.isEnabled(),'explicit batch retry completed');
    assert.deepEqual(requests.slice(1),[survivors,survivors.slice(0,49),survivors.slice(49)]);
    assert.equal(await cards.first().getAttribute('data-id'),replacement.id);
    record('a lost batch reply stops further requests and retry sends only surviving selections in batches within the request limit');
  } finally {
    await page.unroute('**/api/trash_delete');
    await page.unroute('**/api/trash_list');
  }
  await search.fill('');
  await refresh.click();
  const restoredAlbum=trash.getByRole('article',{name:paths[2],exact:true});
  const restore=restoredAlbum.getByRole('button',{name:'恢复',exact:true});
  await restore.waitFor();
  assert.equal((await api('trash_restore',{id:remaining[0].id})).status,200);
  await restore.click();
  await until(async()=>await trash.locator('.trash-entry').count()===0&&await refresh.isEnabled(),'stale restore refresh');
  assert.equal(await list.locator('.trash-empty-state h2').innerText(),'回收站是空的');
  assert.equal(await headings.isHidden(),true);
  if(wasGrid)await trash.locator('#trash-layout').click();
  assert.equal(await fs.readFile(nested,'utf8'),'original album contents');
  record('restoring a record already consumed by another client refreshes the stale card');

  const name='重复删除的记录.txt', item={path:name,is_dir:false};
  await fs.writeFile(path.join(data,name),'first version');
  assert.equal((await api('delete',{items:[item]})).status,200);
  await refresh.click();
  await checkbox(name).waitFor();
  await page.route('**/api/trash_empty',async route=>{
    assert.equal((await route.fetch()).status(),200);
    await fs.writeFile(path.join(data,name),'second version');
    assert.equal((await api('delete',{items:[item]})).status,200);
    await route.fulfill({status:502,json:{error:'Upstream reply lost'}});
  },{times:1});
  await trash.locator('#trash-empty').click();
  await page.locator('#dialog-submit').click();
  const receipt=trash.locator('#trash-receipt');
  await until(async()=>await refresh.isEnabled()&&await receipt.isVisible()&&
    (await receipt.innerText()).includes('确认清单中的项目已不在当前回收站列表中'),'lost empty reply reconciled by ID');
  assert.deepEqual(await trash.locator('.trash-path').allTextContents(),[name]);
  record('a lost clear response is reconciled by record ID and preserves a newer deletion of the same path');

  let release,appliedStatus;
  const heldReply=new Promise(resolve=>{release=resolve;});
  await page.route('**/api/trash_restore',async route=>{
    const result=await route.fetch();
    appliedStatus=result.status();
    await heldReply;
    await route.fulfill({response:result});
  },{times:1});
  let listRequests=0;
  const countListing=request=>{if(new URL(request.url()).pathname==='/api/trash_list')listRequests++;};
  page.on('request',countListing);
  try {
    await trash.getByRole('button',{name:'恢复',exact:true}).click();
    await until(()=>appliedStatus!==undefined,'restore applied before navigation');
    assert.equal(appliedStatus,200);
    await page.locator('#breadcrumbs').getByRole('button',{name:'文件空间',exact:true}).click();
    await page.locator('#folder-view').waitFor();
    await page.locator('#trash-button').click();
    await trash.waitFor();
    release();
    await until(async()=>await trash.locator('.trash-empty-state').isVisible()&&await refresh.isEnabled(),'reopened bin after delayed restore');
    assert.equal(listRequests,1);
    assert.equal(await receipt.isHidden(),true);
    assert.equal(await fs.readFile(path.join(data,name),'utf8'),'second version');
    record('returning during a pending restore reloads the new visit once and keeps its receipt independent');
  } finally {
    release();
    page.off('request',countListing);
  }

  await testUnsupportedKeepBoth({page,data,api,record,until,trash,refresh});
}

async function testUnsupportedKeepBoth({page,data,api,record,until,trash,refresh}) {
  const name='挂载恢复.txt', filename=path.join(data,name);
  await fs.writeFile(filename,'original bytes');
  assert.equal((await api('delete',{items:[{path:name,is_dir:false}]})).status,200);
  await fs.writeFile(filename,'live replacement');
  await refresh.click();
  const card=trash.getByRole('article',{name,exact:true});
  const restore=card.getByRole('button',{name:'恢复',exact:true});
  await restore.click();
  const keepBoth=card.getByRole('button',{name:'保留两份并恢复',exact:true});
  await keepBoth.waitFor();
  // Simulate the server's fallbackTrashRename error on a mount without exclusive rename.
  const unsupported='当前资料盘不支持安全地保留两份。请先移走同名项目，再恢复到原位置。';
  await page.route('**/api/trash_restore',route=>{
    assert.equal(route.request().postDataJSON().conflict,'keep_both');
    return route.fulfill({status:400,json:{success:false,error:unsupported}});
  },{times:1});
  await keepBoth.click();
  await card.getByText(unsupported,{exact:true}).waitFor();
  assert.equal(await restore.isVisible(),true,'failed keep-both restore should allow an ordinary retry');
  await fs.rename(filename,filename+'.moved');
  await refresh.click();
  const retry=page.waitForRequest(request=>new URL(request.url()).pathname==='/api/trash_restore');
  await restore.click();
  assert.equal((await retry).postDataJSON().conflict,undefined);
  await until(async()=>await card.count()===0&&await refresh.isEnabled(),'ordinary restore after moving conflict');
  assert.equal(await fs.readFile(filename,'utf8'),'original bytes');
  assert.equal(await fs.readFile(filename+'.moved','utf8'),'live replacement');
  record('after a mount rejects keep-both, moving the conflicting file allows ordinary restore without leaving the bin');
}

module.exports={testTrashEmpty};
