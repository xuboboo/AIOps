<script setup lang="ts">
import {computed,ref,onMounted} from 'vue'
import {useRoute} from 'vue-router'
import {phases,states} from './taskLabels'
import {Search,Plus,ArrowUpRight,MessagesSquare,NotebookPen,Trash2,Waypoints,History} from '@lucide/vue'
import {api,post,put,remove,base,safe,notify,query,createGroups,stamp,short,all,type Row} from '../../../api/platformV1'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Empty from '../../../components/platform/Empty.vue'
import Pager from '../../../components/platform/Pager.vue'
import Modal from '../../../components/platform/Modal.vue'
import Report from './Report.vue'
const {page}=defineProps<{page:string}>()
const route=useRoute(),root=base('aiops'),groups=computed(()=>createGroups('aiops.group.analyze'))
const titles:Row={assistant:'AI 运维助手',analysis:'智能分析',records:'分析记录'}
const hints:Row={assistant:'先确认业务和环境，再依据当前权限逐项查证',analysis:'指定资产与时间范围，比较指标和故障轮次',records:'复查个人历史、证据来源和分析版本'}
const filter=ref(''),group=ref(''),source=ref(''),busy=ref(false),failed=ref(false)
const data=ref<Row>({items:[],page:1,page_size:10,total:0}),run=ref<Row>(),title=ref(''),dialog=ref(''),chosen=ref<Row>({})
const question=ref(''),business=ref(''),choices=ref<Row[]>([]),found=ref(false),minutes=ref(0),cutoff=ref('')
const mode=ref('business'),assets=ref<Row[]>([]),target=ref(''),follow=ref(''),scope=ref<Row>({})
const scopes:Row={business:'业务',resource:'资产',metric:'指标',alert:'故障轮次',build:'失败构建',job:'作业报告'}
const statuses:Row={insufficient:'证据不足',baseline:'规则分析',degraded:'已降级'}
const current=computed(()=>choices.value.find(v=>v.business_id===business.value))
const enabled=computed(()=>mode.value==='business'?!!current.value:mode.value==='resource'?!!target.value:!!scope.value.id)
const records=page==='records'
let seq=0
async function list(n=1){
 if(!group.value)return
 const id=++seq
 failed.value=!await safe(async()=>{
  const out=await api(root+'runs?'+query({group:group.value,q:filter.value,source:source.value,threads:records?undefined:1,page:n,page_size:records?15:8}))
  if(id===seq)data.value=out
 })
}
function clearMatches(){choices.value=[];business.value='';found.value=false}
async function change(){
 clearMatches();target.value='';scope.value={};assets.value=[]
 if(mode.value==='resource')await safe(async()=>{
   assets.value=(await all(base('asset')+'resources?'+query({group:group.value}))).filter(v=>v.group_id===group.value&&v.state==='active')
 })
}
async function fresh(){
 run.value=undefined;question.value='';follow.value='';cutoff.value='';minutes.value=0
 mode.value=page==='analysis'?'resource':'business';await change()
}
async function reset(){
 data.value.items=[];data.value.total=0
 await fresh();await list()
}
async function resolve(browse=false){
 busy.value=true;clearMatches()
 await safe(async()=>{
  const out=await post(root+'resolve',{group_id:group.value,question:browse?'':question.value})
  choices.value=out.items;found.value=true
 })
 busy.value=false
}
async function view(id:string){
 busy.value=true;run.value=undefined;follow.value=''
 await safe(async()=>{run.value=await api(root+'runs/'+id)})
 busy.value=false
}
async function begin(parent=false,again=false){
 if(busy.value)return
 busy.value=true
 const body:Row={group_id:group.value,question:parent?follow.value:question.value,confirmed:true}
 if(parent&&run.value){
  body.parent_id=run.value.id
  body.minutes=run.value.scope.minutes
  if(again||!body.question)body.question=run.value.scope.intent
 }else{
  body.minutes=minutes.value
  if(mode.value==='business'){body.business_id=business.value;body.environment=current.value?.environment}
  if(mode.value==='resource')body.target_id=target.value
  if(mode.value==='metric'){body.monitor_id=scope.value.id;body.metric=scope.value.metric}
  if(mode.value==='build')body.build_id=scope.value.id
  if(mode.value==='job')body.job_id=scope.value.id
  if(mode.value==='alert'){body.incident_id=scope.value.id;body.episode_id=scope.value.episode}
 }
 await safe(async()=>{
  if(!parent&&cutoff.value)body.analysis_cutoff=new Date(cutoff.value).toISOString()
  const result=await post(root+'runs',body)
  await view(result.id);await list()
 })
 busy.value=false
}
function edit(v:Row,key:string){chosen.value=v;title.value=v.name;dialog.value=key}
async function save(){
 const path=root+'conversations/'+chosen.value.conversation
 busy.value=true
 await safe(async()=>{
  if(dialog.value==='rename')await put(path,{name:title.value})
  else{await remove(path);if(run.value?.conversation===chosen.value.conversation)await fresh()}
  dialog.value='';await list()
 })
 busy.value=false
}
onMounted(async()=>{
 group.value=groups.value[0]?.id||''
 if(!group.value)return
 await fresh()
 const q=route.query
 if(q.build||q.job){
  await safe(async()=>{
   const id=String(q.build||q.job)
   const path=q.build?base('delivery')+'builds/':base('automation')+'jobs/'
   const row=await api(path+encodeURIComponent(id)+'/analysis')
   if(!groups.value.some(g=>g.id===row.group_id)){notify('缺少该组的分析权限','error');return}
   group.value=row.group_id;mode.value=q.build?'build':'job'
   await change()
   question.value=q.build?'请排查这次构建失败的原因。':'请解读本次作业的检查结果。'
   scope.value={id,...row}
  })
 }else if(q.incident||q.monitor||q.business||q.target){
  await safe(async()=>{
   const origin=q.incident?'alert':q.monitor?'observability':'asset'
   const id=String(q.incident||q.monitor||q.business||q.target)
   const row=await api(base(origin)+(q.incident?'incidents/':q.monitor?'monitors/':q.business?'businesses/':'resources/')+encodeURIComponent(id)+(q.incident?'?'+query({episode_id:q.episode}):''))
   if(!groups.value.some(g=>g.id===row.group_id)){notify('缺少该组的分析权限','error');return}
   group.value=row.group_id
   mode.value=q.incident?'alert':q.monitor?'metric':q.business?'business':'resource'
   await change()
   if(q.business){await resolve(true);business.value=id}
   if(q.target)target.value=id
   scope.value={id,episode:q.episode,metric:q.metric,name:row.name}
  })
 }
 await list()
 if(route.query.run)await view(encodeURIComponent(String(route.query.run)))
})
</script>
<template>
<PageHeader :title="titles[page]" :description="hints[page]">
 <select v-model="group" aria-label="工作组" v-if="groups.length" :disabled="busy" @change="reset"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select>
 <button v-if="!records" :disabled="busy" @click="fresh"><Plus/>新调查</button>
</PageHeader>
<Empty v-if="!groups.length" title="暂无授权的工作组" hint="需要组内分析权限和来源对象的读取权限。"/>
<div v-else class="work" :class="{records}">
 <section class="card stack pad history">
  <div class="block-head"><h2>{{records?'我的分析记录':'近期会话'}}</h2><History/></div>
  <form class="toolbar" @submit.prevent="list()">
   <div class="input-wrap"><Search/><input v-model.trim="filter" placeholder="搜索会话" type="search" @search="list()"></div>
   <select v-if="records" v-model="source" @change="list()" aria-label="分析来源"><option value="">全部来源</option><option v-for="(label,k) in scopes" :key="k" :value="k">{{label}}</option></select>
   <button v-if="records">查询</button>
  </form>
  <Empty v-if="failed" error/>
  <p v-else-if="!data.total" class="muted">暂无可见记录</p>
  <div v-else-if="records" class="table-wrap">
   <table><thead><tr><th>会话</th><th>来源</th><th>截止时间</th><th>版本</th><th>状态</th><th>操作</th></tr></thead>
    <tbody><tr v-for="v in data.items" :key="v.id">
     <td>{{v.name}}<small>{{short(v.id)}}</small></td><td>{{scopes[v.source]}} · {{v.scope.environment}}</td><td>{{stamp(v.analysis_cutoff)}}</td>
     <td>{{v.rule_version}} · 策略 V{{v.policy_version}}</td><td>{{statuses[v.status]}}</td>
     <td><button class="link" @click="view(v.id)">复查<ArrowUpRight/></button>
      <button class="icon" title="删除会话" @click="edit(v,'delete')"><Trash2/></button></td>
    </tr></tbody>
   </table>
  </div>
  <template v-else>
   <div v-for="v in data.items" :key="v.id" class="thread" :class="{selected:v.id===run?.id}">
    <button class="open" :disabled="busy" @click="view(v.id)"><b>{{v.name}}</b><small>{{scopes[v.source]}} · {{stamp(v.at)}}</small></button>
    <button class="icon" title="修改标题" @click="edit(v,'rename')"><NotebookPen/></button>
    <button class="icon" title="删除会话" @click="edit(v,'delete')"><Trash2/></button>
   </div>
  </template>
  <Pager v-if="data.total>data.page_size" :page="data.page" :size="data.page_size" :total="data.total" @change="list"/>
 </section>
 <div v-if="!records||run" class="stack">
  <section class="card pad stack" v-if="!records&&!run">
   <div class="block-head"><h2><Waypoints/> 今天要排查什么？</h2><span class="tag">只读 · 本地规则</span></div>
   <textarea v-model.trim="question" rows="4" maxlength="1200" placeholder="例如，商城最近为什么变慢了？请勿输入密码、密钥或原始日志。" @input="clearMatches"/>
   <div class="toolbar">
    <select v-model="mode" aria-label="调查范围" @change="change"><option value="business">从业务开始</option><option value="resource">指定资产</option>
     <option v-if="scope.id&&['metric','alert','job','build'].includes(mode)" :value="mode">{{scopes[mode]}}</option>
    </select>
    <template v-if="mode==='business'">
     <button :disabled="!question||busy" @click="resolve()"><Search/>匹配业务</button>
     <button class="link" :disabled="busy" @click="resolve(true)">浏览可选业务</button>
    </template>
   </div>
   <template v-if="mode==='business'&&found">
    <p v-if="!choices.length" class="notice">没有匹配到可见的业务。请核对别名、域名或直接选择资产。</p>
    <p v-else>{{choices.length>1?'匹配到多个业务，请确认要排查的环境':'请确认业务与环境'}}</p>
    <label v-for="c in choices" :key="c.business_id" class="option"><input type="radio" v-model="business" :value="c.business_id">{{c.name}} · {{c.environment}}<small>{{c.entries}} 个入口 · V{{c.revision}}</small></label>
   </template>
   <label v-if="mode==='resource'">可见资产<select v-model="target"><option value="">选择一个资产</option><option v-for="v in assets" :key="v.id" :value="v.id">{{v.name}} · {{v.data.environment}} · {{short(v.id)}}</option></select></label>
   <p v-if="mode==='metric'||mode==='alert'" class="notice">{{scope.name||short(scope.id)}} · {{mode==='metric'?scope.metric:'轮次 '+short(scope.episode)}}</p>
   <p v-if="mode==='job'||mode==='build'" class="notice">{{scopes[mode]}} · {{short(scope.id)}} · V{{scope.version}} · {{phases[scope.phase]}} · {{states[scope.state]}} · {{stamp(scope.ended_at)}}<br>按执行结束时间核对分类摘要，不读取原始输出。</p>
   <div class="fields" v-else>
    <label>调查窗口<select v-model.number="minutes"><option :value="0">使用组策略</option><option v-for="n in [5,15,30,60,180,360,720]" :key="n" :value="n">{{n}} 分钟</option></select></label>
    <label>截止时间（本机时间，留空为现在）<input type="datetime-local" v-model="cutoff"></label>
   </div>
   <small>只读调查不会执行命令。仅保留分类后的意图和证据引用，原问题不会写入会话。</small>
   <div class="toolbar"><span class="spacer"/><button class="primary" :disabled="!enabled||busy" @click="begin()"><Waypoints/>{{busy?'正在核验证据…':'确认范围并分析'}}</button></div>
  </section>
  <template v-if="run">
   <Report :key="run.id" :run="run" @again="begin(true,true)"/>
   <form class="card pad stack" @submit.prevent="begin(true)">
    <label>沿用范围，按最新时间重新取证<input v-model.trim="follow" maxlength="1200" placeholder="例如，当前 CPU 是否还有异常？" required></label>
    <div class="toolbar"><button :disabled="busy" class="primary"><MessagesSquare/>发起追问</button><small>每次都会重新核验权限</small></div>
   </form>
  </template>
 </div>
</div>
<Modal v-if="dialog" :title="dialog==='rename'?'修改标题':'删除整个会话'" @close="dialog=''" :busy="busy" @submit="save">
 <label v-if="dialog==='rename'">标题<input v-model.trim="title" required maxlength="80"></label>
 <p v-else>将删除此会话及全部关联调查结果，操作无法撤销。</p>
</Modal>
</template>
<style scoped>
.work{display:grid;grid-template-columns:minmax(260px,30%) minmax(0,1fr);gap:20px;align-items:start}
.records{grid-template-columns:minmax(0,1fr)}.work>*,.thread>*{min-width:0}.thread,.option{display:flex;align-items:center;gap:6px}.thread{border-radius:8px;padding:6px 4px}.open{flex:1;display:grid;justify-content:start;background:none;border:none;text-align:left;gap:5px;padding:6px}.open b{overflow:hidden;text-overflow:ellipsis}.thread:hover,.selected,.option{background:var(--tint)}.option{padding:12px;border-radius:8px;cursor:pointer}.option small{margin-left:auto}.history .input-wrap{width:100%}.records .input-wrap{max-width:320px}h2 svg{vertical-align:middle;color:var(--primary)}td small{display:block}
@media(max-width:980px){.work{grid-template-columns:minmax(0,1fr)}.work:not(.records) .history{order:2}}
</style>
