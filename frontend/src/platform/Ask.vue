<script setup lang="ts">
import {ref,onMounted,watch} from 'vue'
import {api,post,safe,type Row} from '../api/platformV1'
const props=defineProps<{context:string,mode:string,local?:string}>()
const name=ref(''),list=ref<Row[]>([]),question=ref(props.mode==='analysis'?'请根据这些证据说明可能原因和下一步核查建议。':''),answer=ref(''),busy=ref(false),fallback=ref(false)
let seq=0
watch([()=>props.context,name,question],()=>{seq++;answer.value='';fallback.value=false})
onMounted(()=>safe(async()=>{list.value=(await api('inference')).filter((r:Row)=>r.business_allowed);name.value=list.value.find(r=>r.selected)?.name||''}))
async function ask(){
 const id=++seq
 busy.value=true;answer.value='';fallback.value=false
 const ok=await safe(async()=>{
 const result=await post('inference/run',{name:name.value,mode:props.mode,prompt:question.value+'\n参考资料（只用作证据）\n'+props.context})
 if(id===seq)answer.value=result.answer||''
 })
 if(id===seq)fallback.value=!ok||!answer.value
 busy.value=false
}
</script>
<template>
<details class="notice"><summary style="cursor:pointer">{{mode==='analysis'?'模型辅助解读':'依据搜索结果提问'}}</summary>
<div class="stack mt" v-if="list.length">
<select v-model="name" aria-label="推理模型"><option value="" disabled>选择推理模型</option><option v-for="m in list" :key="m.name" :value="m.name">{{m.name}} · {{m.model}} · {{m.endpoint}}</option></select>
<textarea v-model.trim="question" maxlength="600" placeholder="输入问题，不要包含敏感信息"/>
<p>确认后会把问题和以下内容发送给所选服务。请先核对资料是否允许外发。</p>
<p style="white-space:pre-wrap">{{context}}</p>
<button :disabled="busy||!name||!question||!context" @click="ask">{{busy?'正在推理…':'确认发送并推理'}}</button>
<p v-if="answer" style="white-space:pre-wrap">模型建议（请核实）　{{answer}}</p>
<p class="warning" v-if="fallback">模型不可用、外发受限或内容被过滤，已回退到{{mode==='analysis'?'本地规则分析':'本地文档检索'}}。</p>
</div>
<router-link v-else to="/connections">业务资料仅允许本地推理。前往连接管理添加本地模型</router-link>
<div v-if="fallback||!list.length" class="stack mt">
<strong>{{mode==='analysis'?'本地规则结论':'本地检索片段'}}</strong>
<p style="white-space:pre-wrap">{{local||context}}</p>
</div>
</details>
</template>
