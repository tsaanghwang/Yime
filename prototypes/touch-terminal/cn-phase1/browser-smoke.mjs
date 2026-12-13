// Real-browser smoke, all input stays in the local preview. Node 22+.
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {mkdtemp,readFile,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
const origin=new URL(process.argv[2]);
if(origin.protocol!=='http:'||origin.hostname!=='127.0.0.1')throw new Error('loopback URL required');
const edge=process.env.YIME_TEST_BROWSER||'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe';
const dir=await mkdtemp(join(tmpdir(),'yime-cn-cdp-'));
const child=spawn(edge,['--headless=new','--disable-gpu','--no-first-run','--disable-background-networking','--remote-debugging-port=0','--user-data-dir='+dir,'about:blank'],{windowsHide:true,stdio:'ignore'});
let spawnError,socket,seq=0,devtools;child.on('error',e=>{spawnError=e;});
const req=new Map(),errs=[];
const sleep=t=>new Promise(r=>setTimeout(r,t));
async function until(f,label){for(let i=0;i<150;i++){if(spawnError)throw spawnError;const v=await f();if(v)return v;await sleep(50);}throw new Error(label);}
function rpc(method,params={}){
 const id=++seq;return new Promise((resolve,reject)=>{req.set(id,{resolve,reject});socket.send(JSON.stringify({id,method,params}));});
}
async function js(expression){const r=await rpc('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw new Error(r.exceptionDetails.text);return r.result.value;}
const boardReady=()=>js("document.querySelectorAll('.key').length===88 && document.querySelector('#board').getAttribute('aria-busy')!=='true' && [...document.querySelectorAll('.space-label')].at(-1).textContent==='就绪'");
const stable=()=>until(()=>js("document.querySelector('#board').getAttribute('aria-busy')!=='true'"),'board busy');
const selector=id=>'[data-key="'+id+'"]';
async function loc(sel){return js(`(()=>{const r=document.querySelector(${JSON.stringify(sel)}).getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2};})()`);}
async function down(p,pointerType='mouse'){await rpc('Input.dispatchMouseEvent',{type:'mousePressed',...p,button:'left',buttons:1,clickCount:1,pointerType});}
async function up(p,pointerType='mouse'){await rpc('Input.dispatchMouseEvent',{type:'mouseReleased',...p,button:'left',buttons:0,clickCount:1,pointerType});}
const click=async sel=>{const p=await loc(sel);await down(p);await up(p);await stable();};
const tap=id=>click(selector(id));
const text=()=>js("document.querySelector('#output').value");
const compose=()=>js("document.querySelector('[data-key=\"CN.CTL.spaceComposition\"] .space-label span').textContent");
const clear=()=>tap('CN.CTL.escape');
async function viaCarrier(carrier,data){
 for(const key of data.contract.keys)for(const [layer,entry] of Object.entries(key.layers??{})){
   if(entry.action.kind!=='encode'||data.codes[entry.action.value]!==carrier)continue;
   if(layer==='topLeft')await tap('CN.CTL.shiftLeft');
   if(layer==='bottomRight')await tap('CN.CTL.altGrLeft');
   await tap(key.id);return;
 }
 throw new Error('missing carrier '+carrier);
}
try{
 const port=await until(async()=>{try{return +((await readFile(join(dir,'DevToolsActivePort'),'utf8')).split('\n')[0]);}catch{return 0;}},'DevTools port unavailable');
 devtools='http://127.0.0.1:'+port;
 const list=await (await fetch(devtools+'/json/list')).json();
 socket=new WebSocket(list.find(t=>t.type==='page').webSocketDebuggerUrl);
 socket.addEventListener('message',e=>{const v=JSON.parse(e.data);if(v.id){const p=req.get(v.id);req.delete(v.id);if(v.error)p?.reject(new Error(JSON.stringify(v.error)));else p?.resolve(v.result);}else if(v.method==='Runtime.exceptionThrown')errs.push(v.params.exceptionDetails.text);});
 await new Promise((res,rej)=>{socket.addEventListener('open',res,{once:true});socket.addEventListener('error',rej,{once:true});});
 await rpc('Runtime.enable');
 await rpc('Emulation.setDeviceMetricsOverride',{width:1200,height:850,deviceScaleFactor:1,mobile:false});
 await rpc('Page.navigate',{url:origin.href});
 await until(async()=>{try{return await boardReady();}catch{return false;}},'phase 1 did not boot');
 const model=await (await fetch(new URL('/cn-phase1/model.json',origin))).json();
 assert.equal(await js("document.querySelectorAll('.key').length"),88);
 assert.equal(await js("document.querySelectorAll('.key:disabled').length"),9);
 const m='CN.SOUND.M06',lock='CN.CTL.levelLock';
 await tap(m);assert.equal(await compose(),'组合 '+model.codes.M06);assert.equal(await text(),'');await clear();
 await tap('CN.CTL.shiftLeft');await tap(m);assert.equal(await compose(),'组合 '+model.codes.R18);await clear();
 await tap('CN.CTL.altGrLeft');await tap(m);assert.equal(await text(),'%');
 await tap(lock);assert.equal(await js("document.querySelector('[data-key=\"CN.CTL.levelLock\"]').textContent"),'Shift Lock');
 await tap('CN.CTL.altGrRight');await tap(lock);assert.equal(await js("document.querySelector('[data-key=\"CN.CTL.levelLock\"]').textContent"),'AltGr Lock');
 const dot=model.contract.keys.find(k=>k.layers?.bottomRight.legend==='.');
 await tap(dot.id);assert.equal(await text(),'%.');
 let p=await loc(selector(dot.id));await down(p);
 await until(()=>js("!document.querySelector('#popup').hidden"),'popup does not open');
 const target=await loc('.bubble[data-option="0"]');await rpc('Input.dispatchMouseEvent',{type:'mouseMoved',...target,button:'left',buttons:1});await up(target);
 assert.equal(await text(),'%.。');
 p=await loc(selector(dot.id));await down(p);await until(()=>js("!document.querySelector('#popup').hidden"),'popup cancel did not open');await up(p);
 assert.equal(await text(),'%.。');
 await tap('CN.CTL.altGrLeft');await tap(lock);
 for(const [mode,code] of Object.entries({variable:'ni',full:'niii',shorthand:'ni'})){
  if(mode!=='variable'){await js(`(()=>{const m=document.querySelector('#mode');m.value='${mode}';m.dispatchEvent(new Event('change'));})()`);await until(boardReady,'mode did not reconnect');}
  for(const ch of code)await viaCarrier(ch,model);
  await until(()=>js("[...document.querySelectorAll('.cand')].some(x=>x.textContent==='你')"),mode+' real candidate missing');
  const before=await text();
  if(mode==='variable'){
   await tap('CN.CTL.candidateToggleRight');
   assert.deepEqual(await js("[...document.querySelectorAll('.toggle')].map(x=>x.textContent)"),['⋮⋮⋮','⋮⋮⋮']);
   await tap('CN.CTL.candidateToggleLeft');
   assert.deepEqual(await js("[...document.querySelectorAll('.toggle')].map(x=>x.textContent)"),['⋯','⋯']);
   assert.equal(await text(),before);
   const q=await loc('.cand');await down(q);const q2={x:q.x+25,y:q.y};
   await rpc('Input.dispatchMouseEvent',{type:'mouseMoved',...q2,button:'left',buttons:1});await up(q2);await stable();assert.equal(await text(),before);
   // Keep both coordinates on the same candidate; only the release crosses the drag threshold.
   await js("document.querySelector('.cand').style.minWidth='72px'");
   const pen=await loc('.cand');
   const penRelease={x:pen.x+12,y:pen.y};
   assert.equal(await js("document.elementFromPoint("+penRelease.x+","+penRelease.y+").closest('.cand')===document.querySelector('.cand')"),true);
   await down(pen,'pen');await up(penRelease,'pen');await stable();
   assert.equal(await text(),before,'pen displacement on release must not commit');
   assert.equal((await compose()).slice(-code.length),code);
   // Repeat the MSI trace ordering: small release, immediate new contact, then drag.
   const bridge=await js(`(()=>new Promise(resolve=>{
     const list=document.querySelector('#candidates'),first=list.querySelector('.cand');
     const box=first.getBoundingClientRect(),x=box.x+box.width/2,y=box.y+box.height/2;
     const capture=list.setPointerCapture;
     const send=(name,id,dx,buttons)=>first.dispatchEvent(new PointerEvent(name,{bubbles:true,pointerType:'pen',pointerId:id,button:0,buttons,clientX:x+dx,clientY:y}));
     list.setPointerCapture=()=>{};
     try{
       send('pointerdown',40,0,1);
       send('pointerup',40,4,0);
       // Both contacts in one task avoid test-runner scheduling variability.
       send('pointerdown',41,5,1);
       send('pointermove',41,21,1);
       send('pointerup',41,22,0);
     }finally{list.setPointerCapture=capture;}
     setTimeout(()=>resolve(document.querySelector('#output').value),100);
   }))()`);
   assert.equal(bridge,before,'quick pen recontact followed by a drag must not commit');
   assert.equal((await compose()).slice(-code.length),code);
   const digitKey=model.contract.keys.find(k=>k.layers?.bottomRight.legend==='1');
   await tap('CN.CTL.altGrLeft');await tap(digitKey.id);assert.equal(await text(),before);assert.equal((await compose()).slice(-code.length),code);
  }
  const i=await js("[...document.querySelectorAll('.cand')].findIndex(x=>x.textContent==='你')");
  const choice='.cand:nth-child('+(i+1)+')';
  if(mode==='variable'){
   const pen=await loc(choice);await down(pen,'pen');await up(pen,'pen');
   await until(async()=>await text()===before+'\u4f60','isolated pen tap did not commit');await stable();
  }else await click(choice);
  assert.equal(await text(),before+'你');assert.equal(await compose(),'⎵');
 }
 await rpc('Emulation.setTouchEmulationEnabled',{enabled:true,maxTouchPoints:2});
 const touchPoint=await loc(selector('CN.SOUND.M06'));
 await rpc('Input.dispatchTouchEvent',{type:'touchStart',touchPoints:[{...touchPoint,id:1}]});
 await rpc('Input.dispatchTouchEvent',{type:'touchEnd',touchPoints:[]});
 await until(async()=>await compose()==='组合 '+model.codes.M06,'synthetic touch did not input M06');
 await rpc('Emulation.setTouchEmulationEnabled',{enabled:false});
 await clear();
 await viaCarrier('n',model);
 const before=await text();
 const q=await loc('.cand');await down(q);
 await js("window.dispatchEvent(new Event('blur'))");await up(q);
 await until(boardReady,'blur reset did not recover');assert.equal(await text(),before);assert.equal(await compose(),'⎵');
 const h=await js("document.querySelector('.key[data-key=\"CN.SOUND.M06\"]').getBoundingClientRect().height");
 await rpc('Emulation.setDeviceMetricsOverride',{width:1000,height:850,deviceScaleFactor:1,mobile:false});await sleep(100);
 assert.equal(await js("document.querySelector('.key[data-key=\"CN.SOUND.M06\"]').getBoundingClientRect().height"),h);
 const confirmed=await text();
 await viaCarrier('n',model);await viaCarrier('i',model);
 await tap('CN.CTL.backspace');assert.equal(await compose(),'\u7ec4\u5408 n','combination Backspace');
 assert.equal(await text(),confirmed,'composition must not delete confirmed text');
 await clear();
 await tap('CN.CTL.backspace');assert.equal(await text(),[...confirmed].slice(0,-1).join(''),'document Backspace');
 await tap('CN.CTL.selectAll');await tap('CN.CTL.backspace');assert.equal(await text(),'','Backspace removes selection');
 console.log('PASS: one Backspace edits composition, preceding character, or selection');
 // Exercise both physical Space keys, without making any host writes.
 const compositionSpace='CN.CTL.spaceComposition',statusSpace='CN.CTL.spaceStatus';
 const spaceCandidate=()=>js("document.querySelector('[data-key=\"CN.CTL.spaceComposition\"] .space-label span:nth-child(2)').textContent");
 for(const id of [compositionSpace,statusSpace]){
  const start=await text();
  await viaCarrier('n',model);await viaCarrier('i',model);
  await until(async()=>!!await spaceCandidate(),'Space key has no live candidate label');
  const shown=await spaceCandidate();
  await tap('CN.CTL.altGrLeft');await tap(dot.id);
  assert.equal(await text(),start,'literal punctuation must not commit active composition');
  assert.equal(await spaceCandidate(),shown,'rejected literal must leave the candidate intact');
  await tap(id);
  assert.equal(await text(),start+shown,'Space must commit exactly the displayed candidate');
  assert.equal(await spaceCandidate(),'','Space must clear the old candidate label');
  await tap(id);assert.equal(await text(),start+shown+' ','idle Space must insert one space');
 }
 await viaCarrier('n',model);await viaCarrier('i',model);
 const pagingText=await text(),pagingComposition=await compose();
 // Widen fixture candidates to require scrolling even on a wide test display.
 await js("document.querySelectorAll('.cand').forEach(el=>el.style.minWidth='120px')");
 await until(()=>js("(()=>{const el=document.querySelector('#candidates');return el.scrollWidth>el.clientWidth;})()"),'candidate strip did not overflow');
 await tap('CN.CTL.pageDown');
 await until(()=>js("document.querySelector('#candidates').scrollLeft>0"),'Page Down did not scroll');
 await tap('CN.CTL.pageUp');
 await until(()=>js("document.querySelector('#candidates').scrollLeft===0"),'Page Up did not return');
 assert.equal(await text(),pagingText,'paging must not commit');
 assert.equal(await compose(),pagingComposition,'paging must not change composition');
 await clear();
 console.log('PASS: both Space keys commit the displayed candidate, clear its label, and insert one idle space; blocked punctuation and paging never commit');
 assert.deepEqual(errs,[]);
 console.log('PASS: 88 keys, locks, popup select/cancel, real three-mode candidate commits, synchronized expansion, drag/digit/stale release never commit, width fit preserves key height');
}finally{
 if(socket?.readyState===1){
  await Promise.race([rpc('Browser.close').catch(()=>{}),sleep(500)]);
  socket.close();
 }
 child.kill();await sleep(300);
 if(dir.startsWith(join(tmpdir(),'yime-cn-cdp-')))await rm(dir,{recursive:true,force:true,maxRetries:2,retryDelay:200}).catch(()=>{});
}

process.exit(0);
