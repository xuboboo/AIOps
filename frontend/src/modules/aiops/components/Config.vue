<script setup lang="ts">
import {computed,ref,onMounted} from 'vue'
import {RotateCcw,ShieldCheck,FlaskConical,Save,RefreshCw} from '@lucide/vue'
import {api,post,put,base,safe,can,auth,notify,stamp,type Row} from '../../../api/platformV1'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Empty from '../../../components/platform/Empty.vue'
import Modal from '../../../components/platform/Modal.vue'
const {page}=defineProps<{page:string}>()
const usage=page==='usage',root=base('aiops')
const group=ref(''),busy=ref(false),error=ref(false)
const groups=computed(()=>(auth.user?.groups||[]).filter(g=>(usage?['stats']:['configure','settings','evaluate']).some(p=>can('aiops.group.'+p,g.id))))
const allowed=(p:string)=>!!group.value&&can('aiops.group.'+p,group.value)
const config=ref<Row>(),stats=ref<Row>(),preview=ref<Row>(),reports=ref<Row[]>([]),sample=ref(''),rollback=ref(0)
const url=()=>root+'settings?group='+group.value
const metrics:Row={requests:'保留期内的调查',insufficient:'证据不足',degraded:'降级返回',blocked:'模型阻断',median_ms:'耗时中位数（ms）',p95_ms:'P95 耗时（ms）'}
const cases:Row={known:'已知异常',normal:'正常负载',insufficient:'数据不足',isolation:'授权隔离',late:'迟到数据',reopen:'故障复发'}
const fields=[['minutes','调查窗口（分钟）',1,720],['max_targets','目标上限',1,100],['max_queries','来源查询预算',4,64],['timeout_seconds','超时（秒）',2,25],['retention_days','保留天数',1,365],['max_models','模型解读额度（每次调查）',0,3]] as const
const localModels=computed(()=>(config.value?.models||[]).filter((m:Row)=>m.local))
async function load(){
 if(!group.value)return
 busy.value=true
 stats.value=config.value=preview.value=undefined;sample.value='';reports.value=[]
 error.value=!await safe(async()=>{
  if(usage)stats.value=await api(root+'usage?group='+group.value)
  else{
   if(allowed('settings'))config.value=await api(url())
   if(allowed('evaluate'))reports.value=(await api(root+'evaluations?group='+group.value)).items
  }
 })
 busy.value=false
}
async function submit(){
 if(!config.value)return
 const policy=config.value.policy
 const model=config.value.models?.find((v:Row)=>v.model_id===policy.model_id)
 policy.model_version=model?.version||0
 busy.value=true
 const ok=await safe(async()=>{await put(url(),{revision:config.value?.revision,rollback:rollback.value,policy})},'策略已保存，新的调查将使用新版本')
 rollback.value=0
 if(ok)await load()
 busy.value=false
}
async function classify(){
 preview.value=undefined
 await safe(async()=>{preview.value=await post(root+'preview',{group_id:group.value,sample:sample.value})})
 sample.value=''
}
async function evaluate(){
 busy.value=true
 await safe(async()=>{reports.value.unshift(await post(root+'evaluate',{group_id:group.value}))})
 busy.value=false
}
onMounted(()=>{group.value=groups.value[0]?.id||'';load()})
</script>
<template>
<PageHeader :title="usage?'AI 使用统计':'AI 设置'" :description="usage?'只统计当前工作组，未知费用单独标记':'管理只读调查预算、降级条件和离线评测'">
 <select v-if="groups.length" v-model="group" aria-label="工作组" :disabled="busy" @change="load"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select>
 <button :disabled="busy||!group" @click="load"><RefreshCw/>刷新</button>
</PageHeader>
<Empty v-if="!groups.length||error" :error="error" title="没有可管理的工作组"/>
<div v-else class="stack">
 <p class="notice"><ShieldCheck/> 外部模型与外部追踪导出仍未放行。可在下方选择本机推理模型并设置解读额度；调查记录页会把事实清单（不含名称、地址和取值）发给本机模型。</p>
 <template v-if="stats">
  <div class="readouts"><section class="card pad" v-for="(label,k) in metrics" :key="k">
   <small>{{label}}</small><h2>{{stats[k]===null?'—':Number(stats[k].toFixed(2))}}</h2>
  </section></div>
  <section class="card pad stack">
   <h2>调用与反馈</h2>
   <div class="table-wrap"><table><thead><tr><th>调用</th><th>失败</th><th>输入 Token</th><th>输出 Token</th><th>已知费用</th><th>费用未知的调用</th><th>有帮助 / 全部反馈</th></tr></thead>
    <tbody><tr><td>{{stats.usage.calls}}</td><td>{{stats.usage.failed}}</td><td>{{stats.usage.input_tokens??'—'}}</td><td>{{stats.usage.output_tokens??'—'}}</td><td>{{stats.usage.known_cost??'—'}}</td><td>{{stats.usage.unknown_cost}}</td><td>{{stats.feedback.positive}} / {{stats.feedback.total}}</td></tr></tbody>
   </table></div>
  </section>
 </template>
 <template v-if="config">
  <form class="stack card pad" @submit.prevent="submit">
   <div class="block-head"><h2>调查策略</h2><span class="tag">V{{config.revision}}</span></div>
   <fieldset class="fields" :disabled="busy||!allowed('configure')">
    <label v-for="[k,label,min,max] in fields" :key="k">{{label}}<input type="number" v-model.number="config.policy[k]" required :min="min" :max="max"></label>
    <label>模型引用（仅本机推理）<select v-model="config.policy.model_id"><option value="">不设置</option>
     <option v-if="!localModels.length" disabled>尚未登记本机推理模型</option>
     <option v-for="m in localModels" :key="m.model_id" :value="m.model_id" :disabled="!m.healthy">{{m.name}} V{{m.version}} · 本机</option></select></label>
   </fieldset>
   <details><summary>历史不足时的兜底阈值</summary>
    <fieldset class="fields" :disabled="busy||!allowed('configure')">
     <label v-for="(v,k) in config.policy.thresholds" :key="k">{{k}} · {{v.low?'低于':'高于'}}<input type="number" step="any" min="0" required v-model.number="v.value"></label>
    </fieldset>
   </details>
   <div class="toolbar" v-if="allowed('configure')"><button class="primary" :disabled="busy"><Save/>发布新版本</button></div>
   <details v-if="config.history.length"><summary>策略历史</summary>
    <div class="block-head" v-for="r in config.history" :key="r.revision"><p>V{{r.revision}} · {{stamp(r.at)}}</p>
     <button v-if="allowed('configure')&&r.revision!==config.revision" type="button" class="link" @click="rollback=r.revision"><RotateCcw/>恢复此版</button>
    </div>
   </details>
  </form>
  <form class="card pad stack" @submit.prevent="classify">
   <h2>敏感字段预检</h2>
   <textarea v-model="sample" required placeholder="仅输入人工构造的测试样例。样本不会保存或转发。" rows="3" maxlength="12000"/>
   <div class="toolbar"><button><ShieldCheck/>检查样例</button>
    <small v-if="preview">{{preview.tags.join('、')||'无标签'}} · {{preview.reason}} · 外发 {{preview.network_requests}} 次</small>
   </div>
  </form>
 </template>
 <p v-else-if="!usage&&allowed('configure')&&!allowed('settings')" class="warning">需要读取策略权限才能查看和编辑。</p>
 <section v-if="!usage&&allowed('evaluate')" class="card pad stack">
  <div class="block-head"><h2>离线评测</h2><button @click="evaluate" :disabled="busy"><FlaskConical/>运行合成样本</button></div>
  <small>仅用于本地回归，不能作为生产放行或模型优于规则的证明。</small>
  <details v-for="(report,i) in reports" :key="report.id" :open="i===0">
   <summary>{{stamp(report.at)}} · {{report.dataset_version}} · 通过 {{report.metrics.passed}} / {{report.metrics.count}}</summary>
   <div class="stack">
    <div class="toolbar"><span class="tag" :class="{ok:v.pass}" v-for="v in report.metrics.cases" :key="v.code">{{cases[v.code]}} · {{v.pass?'通过':'未通过'}}</span></div>
    <p>可评分 {{report.metrics.score.comparable}} 条　Top-1 {{report.metrics.score.top_1??'—'}}　Top-3 {{report.metrics.score.top_3??'—'}}　MRR {{report.metrics.score.mrr??'—'}}</p>
    <small>{{report.metrics.rule_version}} · {{report.metrics.dataset_digest}}</small>
    <p class="notice">{{report.metrics.blockers.join('。')}}</p>
   </div>
  </details>
 </section>
</div>
<Modal v-if="rollback" title="恢复策略" :busy="busy" @close="rollback=0" @submit="submit">将使用 V{{rollback}} 的配置创建一个新版本。</Modal>
</template>
<style scoped>
fieldset{border:0;margin:0;padding:0;min-width:0}summary{cursor:pointer;margin-bottom:12px}.readouts{display:grid;gap:14px;grid-template-columns:repeat(auto-fit,minmax(170px,1fr))}.readouts h2{font-size:26px;margin-top:10px}small{overflow-wrap:anywhere}
</style>
