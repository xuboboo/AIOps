<script setup lang="ts">
import {onMounted,onUnmounted,ref,computed} from 'vue'
import {useRoute} from 'vue-router'
import {Plus,RefreshCw,Copy} from '@lucide/vue'
import {root,Modal,Empty,Pager,PageHeader,api,all,auth,post,sync,can,copy,safe,label,short,stamp,status,active,useList,type Row} from './components/ui'
const {page,load,error,filter}=useList('releases')
const route=useRoute()
const apps=ref<Row[]>([]),envs=ref<Row[]>([]),files=ref<Row[]>([])
const comparison=ref<Row>()
async function compare(id:string){
 await safe(async()=>{
  const result=await api(root+'releases/'+id+'/settings')
  if(rec.value?.id===id&&rec.value.after===result.digest)comparison.value=result
 })
}
const rec=ref<Row>(),form=ref<Row>({}),dialog=ref(''),reason=ref(''),busy=ref(false)
const app=computed(()=>apps.value.find(v=>v.id===form.value.application_id))
const file=computed(()=>files.value.find(v=>v.id===form.value.artifact_id))
const canAct=(v:Row,op:string)=>can('delivery.release.'+op,v.id)
let timer=0,rev=0
function close(){
 rev++;comparison.value=undefined;clearTimeout(timer);rec.value=undefined;dialog.value='';reason.value=''
}
async function detail(id:string,poll=false){
 clearTimeout(timer)
 const n=++rev
 const ok=await safe(async()=>{
  const v=await api(root+'releases/'+encodeURIComponent(id))
  if(n!==rev)return
  rec.value=v;dialog.value='detail'
  if(active(v.state)||v.state==='pending')timer=window.setTimeout(()=>detail(id,true),3500)
  else if(poll)await load(page.value.page)
 })
 if(!ok&&n===rev)close()
}
function create(artifact?:string,build?:string){
 safe(async()=>{
  const [applications,environments,artifacts]=await Promise.all(['applications','environments','artifacts'].map(p=>all(root+p)))
  apps.value=applications;envs.value=environments;files.value=artifacts.filter(v=>v.kind!=='oci'&&can('delivery.project.use',v.project_id))
  form.value={action:'publish',build_id:build,artifact_id:artifact,application_id:artifact?applications.find(a=>a.data.project_id===files.value.find(f=>f.id===artifact)?.project_id)?.id:undefined}
  dialog.value='draft'
 })
}
async function submit(op:string,data:Row){
 busy.value=true
 await safe(async()=>{
  const id=rec.value?.id
  const out=await post(root+'releases'+(op?'/'+id+'/'+op:''),data)
  close();await sync();await load();await detail(out.id||id)
 },'操作已登记')
 busy.value=false
}
onMounted(()=>{
 const {id,artifact,build}=route.query
 if(typeof id==='string')detail(id)
 else if(typeof artifact==='string')create(artifact,typeof build==='string'?build:undefined)
})
onUnmounted(close)
</script>
<template>
<PageHeader title="发布中心" description="申请和审批由不同成员完成。回滚会创建新记录并指向前一版制品。">
<button @click="load(page.page)"><RefreshCw/>刷新</button><button v-if="can('delivery.release.create')" class="primary" @click="create()"><Plus/>新建申请</button>
</PageHeader>
<section class="card">
<div class="toolbar"><select v-model="filter.state" @change="load()"><option value="">全部状态</option>
<option v-for="s in ['draft','pending','queued','waiting','running','succeeded','failed','denied','cancelled','unknown','rejected']" :value="s">{{status[s]}}</option></select></div>
<Empty v-if="error||!page.total" :error="error"/>
<div class="table-wrap" v-else><table><thead><tr><th>应用 / 环境</th><th>动作</th><th>制品变更</th><th>申请人</th><th>申请时间</th><th>状态</th><th>操作</th></tr></thead><tbody>
<tr v-for="r in page.items" :key="r.id"><td><b>{{r.application}}</b> · {{r.environment}}</td><td>{{r.action==='publish'?'发布':'回滚'}}</td>
<td><code>{{short(r.before)}} → {{short(r.after)}}</code></td><td>{{short(r.actor)}}</td><td>{{stamp(r.created_at)}}</td>
<td><span class="tag" :class="{ok:r.state==='succeeded'}">{{status[r.state]}}</span> <small v-if="r.live">当前版本</small></td>
<td><button class="link" @click="detail(r.id)">{{r.state==='pending'&&canAct(r,'approve')?'查看与审批':'查看'}}</button></td>
</tr></tbody></table></div>
<Pager :page="page.page" :total="page.total" :size="12" @change="load"/></section>
<Modal v-if="dialog==='draft'" title="创建发布草稿" :busy="busy" confirm="创建草稿" @close="close" @submit="submit('',form)">
<div class="stack">
 <label>交付动作<select v-model="form.action" :disabled="!!form.build_id" @change="form.artifact_id='';form.application_id=form.environment_id=''"><option value="publish">发布制品</option><option value="rollback">回滚到前一版本</option></select></label>
 <label>应用<select v-model="form.application_id" required @change="form.environment_id='';if(!form.build_id)form.artifact_id=''">
  <option v-for="a in apps.filter(a=>can('delivery.application.'+form.action,a.id)&&(!form.build_id||a.data.project_id===file?.project_id))" :value="a.id">{{a.name}}</option></select></label>
 <label>部署环境<select v-model="form.environment_id" required><option v-for="e in envs.filter(e=>e.data.application_id===app?.id&&can('delivery.environment.'+form.action,e.id))" :value="e.id">{{e.name}} · {{e.data.region}} · {{e.data.directory||'/artifacts'}}</option></select></label>
 <label v-if="form.action==='publish'">归档制品<select v-model="form.artifact_id" required :disabled="!!form.build_id"><option v-for="f in files.filter(f=>f.project_id===app?.data.project_id)" :value="f.id">{{f.name}} · {{short(f.digest)}}</option></select></label>
 <code v-if="file">{{file.digest}}</code>
 <label>申请理由<input required v-model.trim="form.justification" maxlength="240"></label>
 <p class="notice">创建草稿后请按实际申请 ID 配置提交与审批权限。草稿不会触发执行。</p>
</div>
</Modal>
<Modal v-if="rec" :title="(rec.action==='publish'?'发布':'回滚')+' · '+status[rec.state]" wide readonly :busy="busy" @close="close">
<div class="stack">
 <div class="row"><b>{{label(apps,rec.application_id)}} · {{label(envs,rec.environment_id)}}</b><span class="spacer"/><button type="button" class="link" @click="copy(rec.id)"><Copy/>申请 ID {{short(rec.id)}}</button></div>
 <p>{{rec.justification}}</p>
 <section class="stack" v-if="rec.configuration&&can('delivery.project.download',rec.project_id)">
  <button type="button" @click="compare(rec.id)">核对配置变更</button>
  <template v-if="comparison">
   <p v-if="!comparison.changes.length">配置字段未变化。</p>
   <div v-else class="table-wrap"><table><thead><tr><th>字段</th><th>变化</th><th>发布前</th><th>发布后</th></tr></thead>
    <tbody><tr v-for="v in comparison.changes" :key="v.field"><td>{{v.field}}</td><td>{{v.operation==='added'?'新增':v.operation==='removed'?'移除':'修改'}}</td><td>{{v.before==null?'—':JSON.stringify(v.before)}}</td><td>{{v.after==null?'—':JSON.stringify(v.after)}}</td></tr></tbody>
   </table></div>
  </template>
 </section>
 <div class="card pad stack">
 <span class="muted">变更前</span><code>{{rec.before||'首次发布'}}</code>
 <span class="muted">目标 SHA-256</span><code>{{rec.after}}</code>
 <strong v-if="rec.proof.readback">远端文件与版本指针回读一致</strong>
 <p v-if="rec.reason" class="warning">执行结果 · {{rec.reason}}</p>
 </div>
 <p>区域 {{rec.region}} · 目标 {{short(rec.server_id)}} · 账号 {{short(rec.account_id)}} · 目录 {{rec.directory||'/artifacts'}} · 执行节点 {{short(rec.node_id)}}</p>
 <small>申请人 {{short(rec.actor)}} · 审批人 {{short(rec.reviewer)}} · {{rec.decision||'尚无审批意见'}}</small>
 <p v-if="rec.cancel_reason">取消原因 · {{rec.cancel_reason}}</p>
 <div v-for="e in rec.events" class="row"><small>{{stamp(e.at)}}</small><span>{{e.stage}}</span><span class="spacer"/><span class="tag">{{status[e.state]||e.state}}</span></div>
 <label v-if="rec.state==='pending'&&canAct(rec,'approve')||canAct(rec,'cancel')&&['queued','waiting','running','draft'].includes(rec.state)">审批意见或取消原因<input maxlength="160" v-model.trim="reason"></label>
 <p v-if="rec.state==='draft'&&!canAct(rec,'create')" class="notice">等待授权。请由管理员为实际申请 ID 绑定提交权限，授权后刷新页面。</p>
</div>
<template #extra>
<button v-if="['draft','pending','queued','waiting','running'].includes(rec.state)&&canAct(rec,'cancel')" type="button" :disabled="busy||!reason" @click="submit('cancel',{reason})">取消申请</button>
<button type="button" v-if="rec.state==='draft'&&rec.actor===auth.user?.id&&canAct(rec,'create')" class="primary" :disabled="busy" @click="submit('submit',{digest:rec.digest})">提交审批</button>
<template v-if="rec.state==='pending'&&rec.actor!==auth.user?.id&&canAct(rec,'approve')">
<button type="button" :disabled="busy||!reason" @click="submit('approval',{allow:false,digest:rec.digest,reason})">驳回</button>
<button type="button" class="primary" :disabled="busy||!reason" @click="submit('approval',{allow:true,digest:rec.digest,reason})">批准发布</button>
</template></template>
</Modal>
</template>
<style scoped>code{overflow-wrap:anywhere}</style>
