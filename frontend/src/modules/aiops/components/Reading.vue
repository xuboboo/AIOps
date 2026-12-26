<script setup lang="ts">
import {ref} from 'vue'
import {Sparkles} from '@lucide/vue'
import {base,post,safe,stamp,type Row} from '../../../api/platformV1'
const props=defineProps<{run:Row}>()
const busy=ref(false),outcome=ref<Row>(),attempts=ref<Row[]>(props.run.assist.attempts||[]),remaining=ref(props.run.assist.remaining||0),reading=ref<Row>(props.run.assist.reading)
const labels:Row={metric:'指标异常',alert:'告警'}
const directions:Row={high:'高于基线',low:'低于基线',unknown:'缺少基线',recovered:'已恢复'}
const readings:Row={check_load:'优先检查该资源自身的负载',verify_dependency:'优先核查它依赖的资源是否正常',insufficient:'现有事实不足以判断'}
const held=(o:string)=>!['filtered','policy','denied'].includes(o)
async function ask(){
 busy.value=true;outcome.value=undefined
 await safe(async()=>{
  const result=await post(base('aiops')+'runs/'+props.run.id+'/interpret',{})
  outcome.value=result
  if(result.outcome==='ok'){
   reading.value={code:result.code,evidence:result.evidence,at:new Date().toISOString(),text:result.reading}
   attempts.value=[...attempts.value,{attempt:result.attempt,outcome:'ok'}]
  }else attempts.value=[...attempts.value,{attempt:result.attempt,outcome:result.outcome}]
  if(held(result.outcome))remaining.value=Math.max(remaining.value-1,0)
 })
 busy.value=false
}
</script>
<template>
<details class="notice"><summary style="cursor:pointer">本机模型辅助解读</summary>
 <div class="stack mt" v-if="run.assist.facts.length">
  <small>确认后仅向 {{run.assist.model.model_id}} V{{run.assist.model.version}} 发送以下事实清单：资源以代号表示、证据以编号表示，不含名称、地址或指标取值。剩余额度 {{remaining}} 次。</small>
  <div class="table-wrap"><table><thead><tr><th>资源</th><th>证据</th><th>类型</th><th>状态</th></tr></thead>
   <tbody><tr v-for="f in run.assist.facts" :key="f.evidence"><td>{{f.entity}}</td><td>{{f.evidence}}</td><td>{{labels[f.kind]}}</td><td>{{directions[f.direction]}}</td></tr></tbody>
  </table></div>
  <div class="toolbar"><button :disabled="busy||!remaining" @click="ask"><Sparkles/>{{busy?'正在解读…':'确认发送事实清单'}}</button></div>
  <p v-if="reading" class="stack"><b>模型解读（{{stamp(reading.at)}}，请核实）</b><span>{{readings[reading.code]}}<template v-if="reading.evidence.length"> · 依据 {{reading.evidence.join('、')}}</template></span></p>
  <p v-if="outcome&&outcome.outcome!=='ok'" class="warning">本次解读未完成：{{outcome.reason}}</p>
  <details v-if="attempts.length"><summary>调用记录 {{attempts.length}} 次</summary>
   <div class="block-head" v-for="a in attempts" :key="a.attempt"><span>第 {{a.attempt}} 次 · {{a.outcome==='ok'?'已采用':a.outcome}}</span><small>{{a.duration_ms}} ms<template v-if="a.in_tokens"> · {{a.in_tokens}}/{{a.out_tokens}} Token</template></small></div>
  </details>
 </div>
 <p v-else class="muted">本次调查没有异常指标或告警，没有可交给模型的事实。</p>
</details>
</template>
