import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {Layers,sameGesture,popupResult,measureGeometry,savePage,candidatesOf,selection} from './model.mjs';
const spec=JSON.parse(readFileSync(new URL('../../../docs/testing/touch-keyboard/2026-12-13/yime-touch-keyboard-cn-phase1-contract.json',import.meta.url),'utf8'));
const k=spec.keys.find(x=>x.id==='CN.SOUND.M06');
test('three actions remain distinct and locks cover all six transitions',()=>{
 const l=new Layers(spec);
 assert.deepEqual([l.pick(),l.pick(new Set(['Shift'])),l.pick(new Set(['AltGr']))].map(x=>k.layers[x].action),[{kind:'encode',value:'M06'},{kind:'encode',value:'R18'},{kind:'literal',value:'%'}]);
 assert.equal(l.pick(new Set(['Shift','AltGr'])),'reject');
 const a=new Set(['AltGr']),p=new Set();
 l.lock(p);assert.equal(l.pick(a),'topLeft');
 l.lock(a);assert.equal(l.pick(p),'bottomRight');
 l.lock(a);assert.equal(l.state,'unlocked');
 l.lock(a);l.lock(p);assert.equal(l.state,'shiftLock');
 l.lock(p);assert.equal(l.state,'unlocked');
});
test('held modifier consumed once, latches and clearing do not leave stale modifiers',()=>{
 const l=new Layers(spec);l.down(1,'Shift');assert.equal(l.pick(),'topLeft');l.use();l.up(1,true);
 assert.equal(l.pick(),'bottomLeft');
 l.down(2,'AltGr');l.up(2,true);assert.equal(l.pick(),'bottomRight');
 l.reset();assert.equal(l.pick(),'bottomLeft');
});
test('popup commits only an eligible option and a live stamp',()=>{
 assert.equal(popupResult(['。'],-1),null);assert.equal(popupResult(['。'],0),'。');
 assert.equal(sameGesture({stamp:2},3),false);
});
test('drag is not selection and an identical glyph on a different page is not the same target',()=>{
 const a={page:0,id:'one',text:'你'},b={page:1,id:'two',text:'你'};
 assert.equal(selection(true,a,a),null);assert.equal(selection(false,a,b),null);assert.equal(selection(false,a,a),a);
 const pages=new Map();savePage(pages,{page_number:1,candidates:[b]});savePage(pages,{candidates:[a]});
 assert.deepEqual(candidatesOf(pages),[a,b]);
});
test('width fit never changes calibrated vertical geometry',()=>{
 const x=measureGeometry(1360,1.08,true),y=measureGeometry(1900,1.08,true);
 assert.ok(y.width>x.width);assert.equal(x.height,y.height);assert.equal(x.uy,y.uy);
});
