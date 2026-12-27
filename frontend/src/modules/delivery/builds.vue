<script setup lang="ts">
import {onMounted,onUnmounted,ref} from 'vue'
import {useRoute} from 'vue-router'
import {Search,RefreshCw,Square,CheckCircle2} from '@lucide/vue'
import {root,Modal,Empty,Pager,PageHeader,api,can,post,safe,steps,short,stamp,status,active,useList,type Row} from './components/ui'
const route=useRoute()
const {page,load,error,filter}=useList('builds')
const rec=ref<Row>(),reason=ref(''),busy=ref(false),dialog=ref('')
const reasons:Row={input_changed:'参数变更',duplicate:'重复提交',maintenance:'维护窗口',incident:'故障处理'}
const since=(r:Row)=>r.started_at?Math.max(0,Math.round((Date.parse(r.ended_at||'')||Date.now())/1000-Date.parse(r.started_at)/1000))+' 秒':'—'
let timer=0,revision=0
function close(){clearTimeout(timer);revision++;rec.value=undefined;dialog.value='';reason.value=''}
async function detail(id:string,poll=false){
 clearTimeout(timer)
 const index=++revision
 const ok=await safe(async()=>{
  const r=await api(root+'builds/'+encodeURIComponent(id))
  if(index!==revision)return
  rec.value=r
  if(!poll)dialog.value='detail'
  if(active(r.state))timer=window.setTimeout(()=>detail(id,true),2500)
  else if(poll)await load(page.value.page)
 })
 if(!ok&&index===revision)close()
}
function submit(path:string,payload:Row){
 busy.value=true
 safe(async()=>{
  const old=rec.value!.id
  const next=await post(root+'builds/'+old+'/'+path,payload)
  close();await load();await detail(next.id||old)
 }).finally(()=>busy.value=false)
}
onMounted(()=>{if(typeof route.query.id==='string')detail(route.query.id)})
onUnmounted(close)
</script>
<template>
<PageHeader title="构建记录" description="按流水线或请求编号检索。执行中的详情每 2.5 秒刷新，结束后保留步骤回执。">
 <button @click="load(page.page)"><RefreshCw/>刷新</button></PageHeader>
<section class="card"><div class="toolbar"><input v-model.trim="filter.q" @keyup.enter="load()" placeholder="流水线或请求编号">
<select v-model="filter.state" @change="load()"><option value="">全部状态</option><option v-for="s in ['queued','waiting','running','succeeded','failed','denied','cancelled','timeout','unknown']" :value="s">{{status[s]}}</option></select>
<button @click="load()"><Search/>查询</button></div>
<Empty v-if="error||!page.total" :error="error"/>
<div class="table-wrap" v-else><table><thead><tr><th>编号 / 流水线</th><th>触发方式</th><th>版本 / 提交</th><th>状态</th><th>排队时间</th><th>耗时</th><th>操作</th></tr></thead><tbody>
<tr v-for="v in page.items" :key="v.id"><td><b>#{{v.seq}} · {{v.name}}</b></td><td>{{v.trigger_type}}</td><td>v{{v.version}} · <code>{{short(v.commit_id)}}</code></td>
<td><span class="tag" :class="{ok:v.state==='succeeded'}">{{status[v.state]}}</span></td><td>{{stamp(v.queued_at)}}</td><td>{{since(v)}}</td>
<td><button class="link" v-if="can('delivery.pipeline.log',v.pipeline_id)" @click="detail(v.id)">构建日志</button></td></tr></tbody></table></div>
<Pager :total="page.total" :size="12" :page="page.page" @change="load"/>
</section>
<Modal v-if="rec&&dialog==='detail'" wide readonly :title="'构建 #'+rec.seq+' · '+status[rec.state]" @close="close">
<div class="stack">
<div class="row"><b>流水线 v{{rec.version}}</b><span class="tag">{{rec.trigger_type}}</span><span>{{rec.parameter}}</span><span class="spacer"/><span>{{since(rec)}}</span></div>
<div v-if="Object.keys(rec.inputs||{}).length" class="card pad"><b>构建参数</b>
 <p v-for="(v,k) in rec.inputs" :key="k"><code>{{k}}</code> = <span class="param-value">{{v}}</span></p></div>
<div class="card pad"><p>{{rec.ref}} · <code>{{rec.commit_id}}</code></p><p class="muted">节点 {{short(rec.node_id)}} · {{stamp(rec.started_at)}} — {{stamp(rec.ended_at)}}</p>
<p class="muted">请求 {{rec.request_id}} · 发起人 {{short(rec.actor)}}</p></div>
<div v-if="rec.cancellation||rec.cancel_reason" class="notice">{{short(rec.cancelled_by)}} 于 {{stamp(rec.cancelled_at)}} 中断 · {{reasons[rec.cancel_reason]}}</div>
<div v-if="rec.diagnosis" class="notice"><b>{{steps[rec.phase]||'调度'}} · {{rec.diagnosis.category}} / {{rec.reason}}</b><p>{{rec.diagnosis.advice}} · {{rec.diagnosis.can_retry?'可在排查后重跑':'请先核查原因'}}</p></div>
<div v-for="s in rec.steps" :key="s.step" class="step">
 <div class="row"><CheckCircle2 v-if="s.state==='succeeded'"/><b>{{s.step}} · {{steps[s.kind]}}</b><small>{{s.mode}} · {{since(s)}}</small><span class="spacer"/><span class="tag" :class="{ok:s.state==='succeeded'}">{{status[s.state]}}</span></div>
 <code v-if="s.output">{{s.output}} · {{s.evidence.tool}} {{s.evidence.digest}}</code>
</div>
<article v-for="a in rec.artifacts" :key="a.id"><div class="row"><b>{{a.name}}</b><span>{{a.bytes}} B</span><span class="spacer"/>
<RouterLink v-if="a.kind!=='oci'&&can('delivery.release.create')" :to="{path:'/delivery/releases',query:{build:rec.id,artifact:a.id}}">用此制品发布</RouterLink></div>
<code>{{a.digest}}</code></article>
<details><summary>通知与执行历史</summary><p v-for="n in rec.notices">{{stamp(n.created_at)}} · {{short(n.recipient)}} · {{n.channel}} · {{n.status}}</p>
<p v-for="e in rec.events">{{stamp(e.at)}} · {{e.stage}} · {{status[e.state]||e.state}}</p></details>
<div class="row" v-if="rec.ended_at&&['failed','timeout','denied'].includes(rec.state)&&can('delivery.pipeline.analyze',rec.pipeline_id)&&can('delivery.group.analyze',rec.group_id)"><RouterLink v-if="can('aiops.group.analyze',rec.group_id)" :to="{path:'/aiops/analysis',query:{build:rec.id}}">发起只读排查</RouterLink></div>
</div>
<template #extra>
<button type="button" v-if="active(rec.state)&&rec.state!=='cancelling'&&can('delivery.pipeline.cancel',rec.pipeline_id)" @click="dialog='cancel'"><Square/>中断</button>
<template v-if="!active(rec.state)&&rec.state!=='unknown'&&can('delivery.pipeline.retry',rec.pipeline_id)">
<button type="button" :disabled="busy" @click="submit('retry',{mode:'commit'})">按原提交重跑</button>
<button type="button" :disabled="busy" @click="submit('retry',{mode:'latest'})">读取最新分支</button>
</template></template>
</Modal>
<Modal v-else-if="rec&&dialog==='cancel'" title="中断构建" :busy="busy" confirm="确认中断" @submit="submit('cancel',{reason})" @close="close">
<label>中断原因<select required v-model="reason"><option v-for="(v,k) in reasons" :value="k">{{v}}</option></select></label>
<p class="notice">正在运行的步骤需等待停止确认。结果不明时，构建锁会保留。</p>
</Modal>
</template>
<style scoped>.step{padding-bottom:8px;border-bottom:1px solid var(--line)}code{overflow-wrap:anywhere;font-size:12px}.step svg{color:#12846c}.param-value{white-space:pre-wrap;overflow-wrap:anywhere}</style>
