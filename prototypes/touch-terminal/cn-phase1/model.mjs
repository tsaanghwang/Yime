export class Layers {
  constructor(contract){this.map=contract.layerByState;this.transitions=contract.lockKeyTransitions;this.reset();}
  reset(){this.state='unlocked';this.latched=new Set();this.held=new Map();}
  down(id,kind){this.held.set(id,{kind,used:false});}
  up(id,tap){const m=this.held.get(id);this.held.delete(id);if(m&&tap&&!m.used){if(this.latched.has(m.kind))this.latched.delete(m.kind);else this.latched.add(m.kind);}}
  modifiers(){return new Set([...this.latched,...[...this.held.values()].map(v=>v.kind)]);}
  pick(mods=this.modifiers()){const s=mods.has('Shift'),a=mods.has('AltGr');return this.map[this.state][s?(a?'ShiftAndAltGr':'Shift'):(a?'AltGr':'plain')];}
  use(){for(const v of this.held.values())v.used=true;this.latched.clear();}
  lock(mods){this.state=this.transitions[this.state][mods.has('AltGr')?'AltGrTap':'tap'];}
}
export function sameGesture(g,stamp){return !!g&&g.stamp===stamp;}
export function popupResult(options,index){return Number.isInteger(index)&&index>=0&&index<options.length?options[index]:null;}
export function measureGeometry(width,physicalScale,fit){
  const uy=96/25.4*19.05*physicalScale;
  const ux=fit?width/18:Math.min(uy,width/18);
  return {ux,uy,width:18*ux,height:5.5*uy};
}
export function savePage(pages,state){
  const page=state.page_number??0;
  pages.set(page,(state.candidates??[]).map(candidate=>({page,id:candidate.id,text:candidate.text})));
}
export function candidatesOf(pages){return [...pages.entries()].sort((a,b)=>a[0]-b[0]).flatMap(([,v])=>v);}
export function selection(dragged,pressed,current){return !dragged&&pressed&&current&&pressed.page===current.page&&pressed.id===current.id?pressed:null;}
