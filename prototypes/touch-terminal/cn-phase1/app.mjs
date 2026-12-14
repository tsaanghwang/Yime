import {Layers,sameGesture,popupResult,measureGeometry,savePage,candidatesOf,selection} from './model.mjs';

const $=id=>document.getElementById(id);
const board=$('board'),cand=$('candidates'),popup=$('popup'),output=$('output'),mode=$('mode');
const button=(text,cls)=>{const e=document.createElement('button');e.type='button';e.textContent=text;e.className=cls;return e;};
const keyNames={settings:'设置',emoji:'表情',compactMode:'⌨',hideToTray:'⌧',voiceInput:'语音',home:'Home',end:'End',arrowLeft:'←',arrowRight:'→',arrowUp:'↑',arrowDown:'↓',selectionMode:'选区',selectAll:'全选'};
const cancelFlag=Symbol('cancel');
const penCandidateConfirmMs=60;
let penCandidateTimer=null;
document.title+=' [Pen60]';
let info,contract,codes,layers,session,epoch=0,keyStamp=0,scale=1,busy=false,ready=false,expanded=false,selecting=false,hasMore=false,loadedMin=0,loadedMax=0,gesture=null,drag=null,viewSig='',text='',anchor=0,caret=0;
let pages=new Map(),buttons=new Map(),idle=Promise.resolve();
function notice(value){$('hint').textContent=value;renderKeys();}
function call(path,body){
  return fetch(path,body===undefined?{}:{method:'POST',headers:{'Content-Type':'application/json','X-Yime-Lab-Token':info.token},body:JSON.stringify(body)})
    .then(async r=>{const v=await r.json(); if(!r.ok||v.ok===false)throw new Error(v.error||'请求失败');return v;});
}
const raw=()=>session?.state.raw_input??'';
const composing=()=>raw().length!==0;
const page=()=>session?.state.page_number??0;
function requestedCandidate(){
  if(!composing())return null;
  const bound=cand.getBoundingClientRect();
  const b=[...cand.children].find(e=>{const r=e.getBoundingClientRect();return expanded?r.bottom>bound.top&&r.top<bound.bottom:r.right>bound.left&&r.left<bound.right;});
  return b?.record??candidatesOf(pages)[0]??null;
}
function cancelPenCandidate(){
  if(penCandidateTimer!==null)clearTimeout(penCandidateTimer);
  penCandidateTimer=null;
}
function discardUI(){
  cancelPenCandidate();closeGesture();drag=null;keyStamp++;
}
function run(job){
  if(!ready||busy)return;
  const stamp=epoch;busy=true;board.setAttribute('aria-busy','true');
  idle=(async()=>{
    try{await job(stamp);if(stamp===epoch)$('hint').textContent='';}
    catch(e){if(e!==cancelFlag&&stamp===epoch)notice('操作未完成：'+e.message);}
    finally{busy=false;board.setAttribute('aria-busy','false');render();}
  })();
}
async function dispatch(type,data,stamp){
  if(stamp!==epoch)throw cancelFlag;
  const s=session;
  const result=await call('/api/event',{sessionId:s.sessionId,baseRevision:s.revision,eventId:crypto.randomUUID(),type,...data});
  if(s.sessionId===session?.sessionId)session=result;
  if(stamp!==epoch)throw cancelFlag;
  return result;
}
function setText(){const a=[...text],offset=n=>a.slice(0,n).join('').length;output.value=text;output.setSelectionRange(offset(Math.min(anchor,caret)),offset(Math.max(anchor,caret)));}
function insert(value){const a=[...text],start=Math.min(anchor,caret),end=Math.max(anchor,caret);a.splice(start,end-start,...value);text=a.join('');anchor=caret=start+[...value].length;selecting=false;setText();}
function edit(name){
  const n=[...text].length;
  if(name==='selectAll'){anchor=0;caret=n;selecting=false;}
  else if(name==='selectionMode'){selecting=!selecting;return;}
  else if(name==='backspace'||name==='delete'){
    if(anchor===caret){if(name==='backspace')anchor=Math.max(0,caret-1);else caret=Math.min(n,caret+1);}
    insert('');return;
  }else{
    const l=Math.min(anchor,caret),r=Math.max(anchor,caret);
    caret=name==='home'?0:name==='end'?n:name==='arrowLeft'?(selecting||l===r?Math.max(0,caret-1):l):(selecting||l===r?Math.min(n,caret+1):r);
    if(!selecting)anchor=caret;
  }
  setText();
}
function resetCandidates(){
  pages.clear();savePage(pages,session.state);loadedMin=loadedMax=page();hasMore=!!session.state.has_next;
  cand.scrollTop=cand.scrollLeft=0;viewSig='';keyStamp++;
}
async function goPage(target,stamp){
  while(page()!==target){
    const delta=target>page()?1:-1,p=page();
    if(delta>0&&!session.state.has_next||delta<0&&!session.state.has_previous)throw new Error('候选已更新');
    await dispatch('page',{delta},stamp);
    if(page()===p)throw new Error('候选页未移动');
  }
}
async function more(stamp,batch=4){
  if(!hasMore||!composing())return;
  await goPage(loadedMax,stamp);
  for(let i=0;i<batch&&session.state.has_next;i++){
    const p=page();await dispatch('page',{delta:1},stamp);
    if(page()===p)throw new Error('候选页未移动');
    savePage(pages,session.state);loadedMax=page();
  }
  hasMore=!!session.state.has_next;
}
function visibleTail(){
  return expanded?cand.scrollTop+cand.clientHeight>=cand.scrollHeight-16:cand.scrollLeft+cand.clientWidth>=cand.scrollWidth-25;
}
async function choose(c,stamp){
  if(!c||!composing())return;
  const code=raw();
  await goPage(c.page,stamp);
  if(raw()!==code||!session.state.candidates?.some(item=>item.id===c.id))throw new Error('候选已更新，请重新点选');
  const result=await dispatch('select',{candidateId:c.id},stamp);
  if(result.commit)insert(result.commit);
  resetCandidates();
}
function toggle(){
  expanded=!expanded;cand.scrollTop=cand.scrollLeft=0;keyStamp++;render();
  if(expanded&&hasMore)run(s=>more(s,8));
}
function chooseAction(action){
  if(!action)return;
  if(action.kind==='encode'){
    const carrier=codes[action.value];if(!carrier)return notice('音码没有匹配的实验映射');
    run(async s=>{const r=await dispatch('input',{code:carrier},s);if(r.commit)insert(r.commit);resetCandidates();});return;
  }
  if(action.kind==='literal'){
    if(composing())return notice('先确认或取消组合，再直接输入字面字符');
    insert(action.value);notice('');return;
  }
  command(action.value);
}
function command(action){
  cancelPenCandidate();
  if(action==='candidateToggle')return toggle();
  if(action==='settings'){const c=$('calibrate');c.hidden=!c.hidden;return;}
  if(action==='escape'){run(async s=>{await dispatch('clear',{},s);resetCandidates();selecting=false;});return;}
  if(action==='pageUp'||action==='pageDown'){
    const delta=action==='pageDown'?1:-1;
    const scroll=()=>expanded?cand.scrollBy(0,delta*cand.clientHeight):cand.scrollBy(delta*cand.clientWidth,0);
    if(delta>0&&visibleTail()&&hasMore){run(async s=>{await more(s);render();scroll();});}else scroll();
    return;
  }
  if(action==='space'||action==='enter'){
    if(composing()){
      const c=requestedCandidate();if(c)run(s=>choose(c,s));else notice('没有可确认的候选');
    }else{insert(action==='space'?' ':'\n');notice('');}return;
  }
  if(action==='backspace'&&composing()){
    run(async s=>{await dispatch('backspace',{},s);resetCandidates();});return;
  }
  if(composing())return notice('先确认或取消组合，再编辑正文');
  if(action==='tab'){insert('\t');return;}
  if(['backspace','delete','home','end','arrowLeft','arrowRight','selectionMode','selectAll'].includes(action))edit(action);
  render();
}
function renderKeys(){
  if(!layers)return;
  const c=requestedCandidate();const mods=layers.modifiers();const current=layers.pick(mods);
  for(const [key,el] of buttons){
    if(key.layers){
      const focus=layers.state==='unlocked'?(current??'bottomLeft'):current;
      const spans=[];
      for(const slot of ['topLeft','bottomLeft','bottomRight']){
        const span=document.createElement('span');
        span.className=(slot===focus?'active':slot==='topLeft'?'aux upper':'aux lower')+' '+slot+(layers.state!=='unlocked'&&slot!==focus?' dim':'');
        if(slot==='bottomLeft'&&slot!==focus){span.classList.remove('lower');span.classList.add(focus==='altGrLock'||focus==='bottomRight'?'lower':'upper');}
        span.style.visibility=slot!=='bottomLeft'&&focus!=='bottomLeft'&&layers.state==='unlocked'&&slot!==focus?'hidden':'';
        span.textContent=key.layers[slot].legend;spans.push(span);
      }
      el.replaceChildren(...spans);
      el.setAttribute('aria-label',focus?key.layers[focus].legend:key.id);
    }else if(key.displayRole==='status'){
      const detail=$('hint').textContent;
      const label=busy?'处理中':!ready?'未连接':detail?(detail.startsWith('操作未完成')?'未完成':'提示'):'就绪';
      const sig=label+'|'+detail;
      if(el.dataset.statusSig!==sig){
        el.dataset.statusSig=sig;
        const div=document.createElement('span');div.className='space-label';
        const short=document.createElement('span');short.textContent=label;div.append(short);
        if(detail){
          const full=document.createElement('span');full.className='status-detail';full.textContent=detail;full.title=detail;div.append(full);
          full.addEventListener('animationend',()=>full.remove(),{once:true});
        }
        el.replaceChildren(div);
      }
    }else if(key.displayRole){
      const div=document.createElement('span');div.className='space-label';
      for(const label of [raw()?('组合 '+raw().slice(-16)):'⎵',c?.text??'']){
        const span=document.createElement('span');span.textContent=label;span.title=label;div.append(span);
      }
      el.replaceChildren(div);
    }else if(key.action.value==='levelLock'){
      el.dataset.lock=layers.state;el.textContent={unlocked:'Level Lock',shiftLock:'Shift Lock',altGrLock:'AltGr Lock'}[layers.state];
    }else if(key.action.value==='candidateToggle'){
      el.textContent=expanded?'⋮⋮⋮':'⋯';el.setAttribute('aria-expanded',String(expanded));el.setAttribute('aria-label',expanded?'收起候选':'展开候选');
    }else if(key.action.value==='selectionMode'){
      el.textContent=selecting?'选区：开':'选区';el.classList.toggle('armed',selecting);
    }else{
      el.classList.toggle('armed',key.action.value.startsWith('shift')?mods.has('Shift'):key.action.value.startsWith('altGr')?mods.has('AltGr'):false);
    }
  }
  for(const el of cand.children)el.classList.toggle('current',el.record===c);
}
function render(){
  if(!layers)return;
  cand.classList.toggle('expanded',expanded);
  const all=candidatesOf(pages),sig=JSON.stringify(all);
  if(viewSig!==sig){
    const x=cand.scrollLeft,y=cand.scrollTop;viewSig=sig;
    cand.replaceChildren(...all.map(rec=>{const el=button(rec.text,'cand');el.record=rec;el.dataset.candidate=rec.id;return el;}));
    cand.scrollLeft=x;cand.scrollTop=y;
  }
  renderKeys();
  const needsFill=()=>ready&&!busy&&hasMore&&!drag&&(expanded?cand.scrollHeight<=cand.clientHeight:cand.scrollWidth<=cand.clientWidth);
  if(needsFill())queueMicrotask(()=>{if(needsFill())run(s=>more(s));});
}
function size(){
  if(!contract)return;
  const g=measureGeometry(document.documentElement.clientWidth,scale,$('fit').checked);
  board.style.setProperty('--uy',g.uy+'px');board.style.width=g.width+'px';board.style.height=g.height+'px';
  for(const [key,el] of buttons){
    const [x,y,w,h]=key.rectU;
    Object.assign(el.style,{left:(x*g.ux)+'px',top:(y*g.uy)+'px',width:(w*g.ux)+'px',height:(h*g.uy)+'px'});
  }
  for(const el of buttons.values())el.style.zIndex=el.classList.contains('toggle')?'3':'1';
  const ts=[...buttons].filter(([k])=>k.action?.value==='candidateToggle');
  const left=ts[0][0].rectU,right=ts[1][0].rectU;
  cand.style.left=(left[0]+left[2])*g.ux+'px';
  cand.style.right=(18-right[0])*g.ux+'px';
}
function closeGesture(){if(gesture)clearTimeout(gesture.timer);gesture=null;popup.hidden=true;popup.replaceChildren();}
function showPopup(g){
  if(!sameGesture(gesture,g.stamp)||gesture!==g||!g.layer?.popup?.length)return;
  g.open=true;
  popup.replaceChildren(...g.layer.popup.map((v,i)=>{const el=button(v.value,'bubble');el.dataset.option=i;return el;}));
  popup.hidden=false;
  const k=g.el.getBoundingClientRect(),r=popup.getBoundingClientRect();
  popup.style.left=Math.max(0,Math.min(innerWidth-r.width,k.left+(k.width-r.width)/2))+'px';
  popup.style.top=Math.max(0,k.top-r.height-3)+'px';
}
const hit=(el,e)=>{const r=el.getBoundingClientRect();return e.clientX>=r.left&&e.clientX<r.right&&e.clientY>=r.top&&e.clientY<r.bottom;};
const kind=key=>key.action?.value.startsWith('shift')?'Shift':key.action?.value.startsWith('altGr')?'AltGr':null;
function tap(key){
  if(!ready||busy||key.phase1==='deferred')return;
  const k=kind(key);
  if(k){layers.down(-1,k);layers.up(-1,true);renderKeys();return;}
  const m=layers.modifiers(),slot=layers.pick(m);
  layers.use();
  if(key.action?.value==='levelLock'){layers.lock(m);keyStamp++;renderKeys();return;}
  chooseAction(key.layers?.[slot]?.action??key.action);renderKeys();
}
function attachKey(key){
  const el=button(keyNames[key.action?.value]??key.legend??'','key');
  el.dataset.key=key.id;
  if(key.action?.value==='candidateToggle')el.classList.add('toggle');
  if(key.phase1==='deferred'){el.disabled=true;el.title='首版未启用';}
  el.addEventListener('click',e=>{if(e.detail===0)tap(key);});
  el.addEventListener('pointerdown',e=>{
    if(!ready||busy||e.button!==0||key.phase1==='deferred')return;
    e.preventDefault();
    const k=kind(key);
    if(k){layers.down(e.pointerId,k);el.setPointerCapture(e.pointerId);renderKeys();return;}
    if(gesture)return;
    const mods=layers.modifiers(),slot=layers.pick(mods);
    layers.use();
    const g={pointer:e.pointerId,stamp:keyStamp,key,el,mods,layer:key.layers?.[slot],open:false};
    gesture=g;
    el.setPointerCapture(e.pointerId);
    if(g.layer?.popup?.length)g.timer=setTimeout(()=>showPopup(g),420);
    renderKeys();
  });
  el.addEventListener('pointermove',e=>{
    // Before a popup is open, leaving the source key cancels the whole gesture.
    if(gesture?.pointer===e.pointerId&&!gesture.open&&!hit(el,e))closeGesture();
  });
  function end(e,tapEnded){
    const m=layers.held.has(e.pointerId);if(m){layers.up(e.pointerId,tapEnded&&hit(el,e));renderKeys();return;}
    const g=gesture;if(g?.pointer!==e.pointerId)return;
    const target=g.open&&document.elementFromPoint(e.clientX,e.clientY)?.closest('.bubble');
    const option=target?Number(target.dataset.option):-1;
    closeGesture();
    if(!tapEnded||!sameGesture(g,keyStamp)||busy)return;
    if(g.open)chooseAction(popupResult(g.layer.popup,option));
    else if(hit(el,e)){
      if(key.action?.value==='levelLock'){layers.lock(g.mods);keyStamp++;renderKeys();}
      else chooseAction(g.layer?.action??key.action);
    }
  }
  el.addEventListener('pointerup',e=>end(e,true));
  el.addEventListener('pointercancel',e=>end(e,false));
  el.addEventListener('lostpointercapture',e=>end(e,false));
  buttons.set(key,el);board.append(el);
}
// A fresh contact supersedes an unconfirmed pen tap.
document.addEventListener('pointerdown',cancelPenCandidate,true);
cand.addEventListener('pointerdown',e=>{
  if(!ready||busy||e.button!==0)return;
  e.preventDefault();
  drag={pointer:e.pointerId,x:e.clientX,y:e.clientY,left:cand.scrollLeft,top:cand.scrollTop,start:e.target.closest('.cand')?.record,stamp:keyStamp,moved:false};
  cand.setPointerCapture(e.pointerId);
});
function moveCandidateGesture(g,e){
  const dx=e.clientX-g.x,dy=e.clientY-g.y;
  if(Math.hypot(dx,dy)>7)g.moved=true;
  if(g.moved){if(expanded)cand.scrollTop=g.top-dy;else cand.scrollLeft=g.left-dx;}
}
cand.addEventListener('pointermove',e=>{
  if(drag?.pointer!==e.pointerId)return;
  moveCandidateGesture(drag,e);
});
cand.addEventListener('pointerup',e=>{
  const g=drag;if(g?.pointer!==e.pointerId)return;drag=null;
  if(!sameGesture(g,keyStamp))return;
  // The release can contain the first sample beyond the drag threshold.
  moveCandidateGesture(g,e);
  const c=document.elementFromPoint(e.clientX,e.clientY)?.closest('.cand')?.record;
  const choice=selection(g.moved,g.start,c);
  if(choice){
    if(e.pointerType!=='pen'){run(s=>choose(choice,s));return;}
    const live=session, revision=live.revision, stamp=epoch;
    penCandidateTimer=setTimeout(()=>{
      penCandidateTimer=null;
      if(epoch===stamp&&session===live&&session.revision===revision&&sameGesture(g,keyStamp)){
        run(s=>choose(choice,s));
      }
    },penCandidateConfirmMs);
  }else if(g.moved&&hasMore&&visibleTail())run(s=>more(s));
});
for(const type of ['pointercancel','lostpointercapture'])cand.addEventListener(type,()=>{drag=null;});
cand.addEventListener('scroll',()=>{renderKeys();if(!drag&&composing()&&hasMore&&visibleTail())run(s=>more(s));});
cand.addEventListener('click',e=>{
  const choice=e.target.closest('.cand')?.record;
  if(e.detail===0&&!e.pointerType&&choice){cancelPenCandidate();run(s=>choose(choice,s));}
});
async function reopen(m){
  const old=session, prior=idle, stamp=++epoch;
  ready=false;discardUI();layers.reset(); expanded=false;selecting=false;
  pages.clear();render();
  await prior;if(stamp!==epoch)return;
  if(old&&old.sessionId===session?.sessionId){
    try{await dispatch('close',{},stamp);}catch(e){if(e===cancelFlag)return;}
  }
  try{
    const next=await call('/api/session',{mode:m,layoutId:info.layoutId});
    if(stamp!==epoch)return;
    session=next;resetCandidates();ready=true;notice('');render();
  }catch(e){if(stamp===epoch)notice('连接失败：'+e.message);}
}
function cancelOnLoss(){
  if(!session||!ready)return;
  const stamp=++epoch, prior=idle;
  discardUI();layers.reset();expanded=false;selecting=false;ready=false;
  pages.clear();render();
  (async()=>{await prior;if(stamp!==epoch)return;
    try{await dispatch('clear',{},stamp);if(stamp===epoch){resetCandidates();ready=true;notice('');render();}}
    catch(e){if(stamp===epoch)notice('未连接，请重新选择编码模式');}
  })();
}
window.addEventListener('blur',cancelOnLoss);
document.addEventListener('visibilitychange',()=>{if(document.hidden)cancelOnLoss();});
window.addEventListener('resize',()=>{discardUI();size();});
$('fit').addEventListener('change',()=>{discardUI();size();});
$('cal-toggle').addEventListener('click',()=>command('settings'));
$('cal-apply').addEventListener('click',()=>{
  const measured=Number($('measure').value);if(measured<20||measured>300)return notice('请填入 20–300 mm 的实测值');
  scale=100/measured;size();notice('已按实测参考线校准本页键高');
});
mode.addEventListener('change',()=>reopen(mode.value));
window.addEventListener('keydown',e=>{
  const ac={'PageUp':'pageUp','PageDown':'pageDown','Escape':'escape'}[e.key];
  if(!ac||e.target.matches('input,select,textarea'))return;
  if(ready&&!busy){e.preventDefault();command(ac);}
});
try{
  const data=await call('/cn-phase1/model.json');
  contract=data.contract; codes=data.codes;layers=new Layers(contract);info=await call('/api/info');
  for(const k of contract.keys)attachKey(k);
  size();renderKeys();await reopen(mode.value);
}catch(e){notice('加载失败：'+e.message);}
