<script setup lang="ts">
import {computed,nextTick,ref,watch} from 'vue'
import {marked} from 'marked'
import DOMPurify from 'dompurify'
import {copy} from '../../../api/platformV1'
const props=defineProps<{source:string,format:string,line?:number}>()
const emit=defineEmits<{locate:[number]}>()
const book=ref<HTMLElement>()
const sections=computed(()=>{
  const text=props.source.replace(/\r\n?/g,'\n')
  if(props.format==='txt')return text.split('\n').map((line,i)=>({start:i+1,end:i+1,raw:line,html:'',type:'text',label:'',level:0}))
  let current=1
  return marked.lexer(text).map(t=>{
    const start=current
    current+=(t.raw.match(/\n/g)||[]).length
    const end=current-(t.raw.endsWith('\n')?1:0)
    const html=DOMPurify.sanitize(marked.parser([t]),{
      ALLOWED_TAGS:['p','hr','br','em','strong','blockquote','code','pre','del','ol','ul','li','table','thead','tbody','tr','td','th','h1','h2','h3','h4','h5','h6','kbd','sub','sup'],
      ALLOWED_ATTR:[],ALLOW_DATA_ATTR:false,ALLOW_ARIA_ATTR:false
    })
    return {start,end,raw:t.type==='code'?t.text:t.raw,html,type:t.type,label:t.type==='heading'?t.text:'',level:t.type==='heading'?t.depth:0}
  })
})
const outline=computed(()=>sections.value.filter(s=>s.label))
function jump(line:number){book.value?.querySelector('[data-start="'+line+'"]')?.scrollIntoView({block:'center'})}
watch(()=>[props.source,props.line],async()=>{
 await nextTick()
 if(props.line)jump(sections.value.find(s=>s.start<=props.line!&&s.end>=props.line!)?.start||props.line)
},{immediate:true})
</script>
<template>
<div class="reader">
 <article ref="book">
  <div class="section" v-for="(s,i) in sections" :key="i" :data-start="s.start" :class="{focus:line&&s.start<=line&&s.end>=line,txt:s.type==='text'}">
   <button v-if="s.type==='code'" class="link copy" type="button" @click="copy(s.raw)">复制代码</button>
   <span v-if="s.type==='text'">{{s.raw||' '}}</span>
   <div v-else v-html="s.html"></div>
   <button class="anchor link" type="button" :title="'定位第 '+s.start+' 行'" @click="emit('locate',s.start)">#</button>
  </div>
 </article>
 <nav v-if="outline.length"><b>页内大纲</b><button class="link" type="button" v-for="s in outline" :key="s.start" :style="{paddingLeft:(s.level-1)*11+'px'}" @click="jump(s.start)">{{s.label}}</button></nav>
</div>
</template>
<style scoped>
.reader{display:flex;gap:25px;align-items:start}
article{min-width:0;flex:1;overflow-wrap:anywhere;font-size:15px;line-height:1.92;color:var(--text)}
.section{position:relative;padding-left:16px}.section.focus{background:var(--soft);border-left:3px solid var(--primary)}
.txt{white-space:pre-wrap;font:14px/1.7 Consolas,monospace}
.anchor{opacity:0;position:absolute;left:0;top:0;padding:2px}.section:hover .anchor,.anchor:focus{opacity:1}
nav{width:160px;position:sticky;top:15px;border-left:1px solid var(--edge);padding-left:10px;max-height:60vh;overflow:auto}
nav button{display:block;text-align:left;width:100%;color:var(--text);font-size:13px;overflow-wrap:anywhere;white-space:normal}
article :deep(pre){padding:18px;background:var(--tint);border-radius:8px;overflow:auto}
article :deep(blockquote){margin:14px 0;padding:8px 18px;border-left:4px solid var(--primary);background:var(--tint)}
article :deep(h1),article :deep(h2),article :deep(h3){margin:1.3em 0 .6em}
article :deep(p){margin:10px 0}article :deep(code){font-size:13px;font-family:Consolas,monospace}
article :deep(table){display:block;max-width:100%;overflow:auto}
.copy{float:right;position:relative;z-index:1}
@media(max-width:1050px){nav{display:none}}
</style>
