<script setup lang="ts">
import {computed,ref,onMounted,onBeforeUnmount,defineAsyncComponent} from 'vue'
import {Plus,ShieldCheck,RefreshCw,Search,Monitor,History,Play,Square} from '@lucide/vue'
import {auth,api,post,all,safe,can,base,query,stamp,short,copy,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
import Empty from '../../../components/platform/Empty.vue'
import Pager from '../../../components/platform/Pager.vue'
import PageHeader from '../../../components/platform/PageHeader.vue'
import PolicyForm from './PolicyForm.vue'
const Terminal=defineAsyncComponent(()=>import('./Terminal.vue'))
const Playback=defineAsyncComponent(()=>import('./Playback.vue'))
const {page}=defineProps<{page:string}>()
const root=base('bastion')
const names:Row={policies:'访问策略',access:'运维访问',requests:'访问申请',sessions:'在线会话',audit:'会话审计'}
const descriptions:Row={policies:'引用资产台账中的服务器和账号，限制有效窗口和允许的操作。',access:'仅显示可见的运维目标。监控与自动化配置不会授予登录权限。',requests:'审批只允许缩小申请范围。每个申请只能建立一次会话。',sessions:'仅显示获准查看的活动会话，每 5 秒自动刷新。',audit:'按会话追溯审批、操作和文件交换。查看与回放本身也会留痕。'}
const status:Row={active:'已启用',outside:'未在时段内',unavailable:'目标不可用',unneeded:'不需要',disabled:'已停用',approved:'已通过',rejected:'已拒绝',more:'待补充',pending:'待审',revoked:'已撤销',consumed:'已领取',issued:'待连接',opening:'连接中',closed:'已结束',denied:'已拦截',succeeded:'成功',failed:'失败',unknown:'待核验'}
const reasons:Row={exit:'主动退出',expired:'授权过期',idle:'空闲超时',disconnected:'断开连接',revoked:'授权失效',interrupt:'强制中断',policy:'策略变更',host_identity:'目标身份不符',unknown:'待核验',connection:'连接失败',authorization:'授权拒绝'}
const labels:Row={connect:'连接',command:'只读检查',list:'读取目录',upload:'上传',download:'下载',blocked:'拒绝输入'}
const sshLabels:Row={connect:'连接',command:'执行命令',list:'读取目录',upload:'上传文件',download:'下载文件',blocked:'拒绝输入'}
const titles:Row={apply:'发起访问申请',review:'审批访问申请',supplement:'补充申请',revoke:'撤销访问授权',terminate:'中断会话',history:'策略历史',detail:'会话详情',request:'申请详情'}
const local=(s:string|number)=>{const d=new Date(s);return new Date(+d-d.getTimezoneOffset()*60000).toISOString().slice(0,19)}
const data=ref<Row>({items:[],total:0,page:1}),error=ref(false),busy=ref(false),dialog=ref(''),f=ref<Row>({}),selected=ref<Row>({}),filters=ref<Row>({state:''})
const operations=ref<Row[]>([]),entry=ref<Row>(),playback=ref<Row>(),auditFilter=ref<Row>({kind:'',status:'',risk:''})
const commands=ref<Row[]>([])
const detailed=computed(()=>operations.value.filter(op=>Object.entries(auditFilter.value).every(([k,v])=>!v||op[k]===v)))
const selectedMode=computed(()=>selected.value?.mode||selected.value?.data?.mode||'')
const modeLabel=(mode:string)=>mode==='ssh'?'SSH 交互':mode==='readonly'?'Web SSH · 只读':'SFTP · 报告'
const opLabel=(key:string,mode?:string)=>((mode==='ssh'?sshLabels:labels)[key]||key)
const online=page==='sessions',audit=page==='audit',sessions=online||audit,req=page==='requests'
const allow=(op:string,id:string)=>can('bastion.server.'+op,id)
const mine=(r:Row)=>r.actor===auth.user?.id
let timer=0,gen=0
async function load(n=1){
 const seq=++gen;clearTimeout(timer)
 const ok=await safe(async()=>{
  const q={...filters.value,page:n,page_size:12,online:online||undefined}
  const result=await api(root+(sessions?'sessions':page)+'?'+query(q))
  if(seq===gen)data.value=result
 })
 if(gen===seq){
  error.value=!ok
  if(online&&ok)timer=window.setTimeout(()=>load(n),5000)
 }
}
function close(){selected.value={};dialog.value='';operations.value=[];commands.value=[];playback.value=undefined}
function open(op:string,row:Row={}){
 selected.value=row;f.value={revision:row.revision}
 if(op==='apply')f.value={policy_id:row.id,start:local(Math.max(Date.now(),+new Date(row.data.starts_at))),end:local(Math.min(Date.now()+1800000,+new Date(row.data.ends_at))),operations:['connect']}
 if(op==='review')Object.assign(f.value,{state:'approved',start:local(row.requested_from),end:local(row.requested_to),operations:[...row.operations]})
 dialog.value=op
}
function show(op:string,row:Row){
 safe(async()=>{
  if(op==='history')open(op,{history:await all(root+'policies/'+row.id+'/history')})
  else if(op==='detail'){
    const path=root+'sessions/'+row.id
    const x=await api(path)
    operations.value=allow('audit',row.server_id)&&allow('history',row.server_id)?await all(path+'/operations'):[]
    commands.value=x.mode==='ssh'&&allow('audit',row.server_id)&&allow('history',row.server_id)?await all(path+'/commands'):[]
   auditFilter.value={kind:'',status:'',risk:''}
   open(op,x)
  }else if(op==='playback'){
   playback.value=await post(root+'sessions/'+row.id+'/playback',{})
   dialog.value=op
  }
 })
}
function start(row:Row){
 busy.value=true
 safe(async()=>{entry.value=await post(root+'requests/'+row.id+'/start',{revision:row.revision});await load()}).finally(()=>busy.value=false)
}
async function save(){
 busy.value=true
 await safe(async()=>{
  const action=dialog.value,body={...f.value}
  if(body.start){body.start=new Date(body.start).toISOString();body.end=new Date(body.end).toISOString()}
  if(['revoke','terminate'].includes(action))delete body.revision
  const path=action==='apply'?'requests':(action==='terminate'?'sessions/':'requests/')+selected.value.id+'/'+action
  await post(root+path,body)
  close();await load()
 },'操作已登记')
 busy.value=false
}
onMounted(()=>load());onBeforeUnmount(()=>{++gen;clearTimeout(timer)})
</script>
<template>
<PageHeader :title="names[page]" :description="descriptions[page]"><button @click="load(data.page)"><RefreshCw/>刷新</button>
 <button class="primary" v-if="page==='policies'&&can('bastion.policy.create')" @click="open('policy')"><Plus/>新建策略</button>
 <RouterLink v-if="page==='access'&&can('bastion.server.apply')" to="/asset/bastion?tab=requests">我的申请</RouterLink>
</PageHeader>
<section class="card">
 <div class="toolbar">
  <template v-if="sessions">
   <input v-model.trim="filters.actor" placeholder="用户 ID" @keyup.enter="load()">
   <input v-model.trim="filters.server" placeholder="资产 ID" @keyup.enter="load()">
   <input v-model.trim="filters.session" placeholder="会话 ID" @keyup.enter="load()">
  </template>
  <select v-else-if="req" v-model="filters.state" @change="load()"><option value="">全部申请</option><option v-for="k in ['pending','approved','more','rejected','consumed','revoked']" :value="k">{{status[k]}}</option></select>
  <input v-else v-model.trim="filters.q" placeholder="策略名称" @keyup.enter="load()">
  <button @click="load()"><Search/>查询</button>
 </div>
 <details v-if="audit" class="pad"><summary>更多查询条件</summary>
 <div class="fields"><label v-for="(title,k) in {group:'用户组',account:'账号',ticket:'工单',incident:'事件'}">{{title}} ID<input v-model.trim="filters[k]"></label>
 <label>开始于<input type="datetime-local" v-model="filters.from"></label><label>截止至<input type="datetime-local" v-model="filters.until"></label></div>
 <button @click="load()">应用筛选</button></details>
 <Empty v-if="error||!data.total" :error="error" :hint="page==='access'?'请先从资产中选择受控测试主机，并启用人工访问策略。':''"/>
 <div v-else class="table-wrap">
 <table v-if="sessions"><thead><tr><th>会话 / 策略</th><th>用户 / 目标</th><th>开始时间</th><th>结束时间</th><th>结果</th><th>操作</th></tr></thead><tbody>
 <tr v-for="r in data.items" :key="r.id"><td><button class="link" @click="copy(r.id)">{{short(r.id)}}</button> · {{r.policy}}<small v-if="r.mode==='ssh'"> · SSH 交互</small></td><td>{{short(r.actor)}} / {{short(r.server_id)}}</td><td>{{stamp(r.started_at)}}</td><td>{{stamp(r.ended_at)}}</td>
 <td>{{r.state==='active'?'在线':status[r.state]}} {{reasons[r.reason]||r.reason}}</td>
 <td><div class="row"><button class="link" @click="show('detail',r)">详情</button>
 <button v-if="!r.ended_at&&!r.terminated_at&&(mine(r)||allow('terminate',r.server_id))" class="link" @click="open('terminate',r)"><Square/>中断</button>
 <button class="link" v-if="r.recorded&&allow('playback',r.server_id)&&allow('audit',r.server_id)" @click="show('playback',r)"><Play/>回放</button>
 </div></td></tr></tbody></table>
 <table v-else-if="req"><thead><tr><th>策略 / 申请人</th><th>操作范围</th><th>开始 / 截止</th><th>状态</th><th>操作</th></tr></thead><tbody>
 <tr v-for="r in data.items" :key="r.id"><td><b>{{r.policy}}</b><p class="muted">{{mine(r)?'我':r.actor}}</p></td>
 <td>{{(r.allowed||r.operations).map((x:string)=>opLabel(x,r.mode)).join(' · ')}}</td>
 <td>{{stamp(r.valid_from||r.requested_from)}}<p class="muted">{{stamp(r.valid_to||r.requested_to)}}</p></td>
 <td><span class="tag" :class="{ok:r.state==='approved'&&!r.expired}">{{r.expired&&['approved','pending'].includes(r.state)?'已过期':status[r.state]}}</span></td>
 <td><div class="row"><button class="link" @click="open('request',r)">详情</button>
 <button v-if="!r.expired&&mine(r)&&r.state==='approved'" class="primary" :disabled="busy" @click="start(r)"><Monitor/>建立会话</button>
 <button class="link" v-if="!r.expired&&r.state==='pending'&&!mine(r)&&allow('approve',r.server_id)" @click="open('review',r)">审批</button>
 <button class="link" v-if="!r.expired&&r.state==='more'&&mine(r)" @click="open('supplement',r)">补充</button>
 <button class="link" v-if="!r.expired&&['approved','pending','more'].includes(r.state)" @click="open('revoke',r)">撤销</button>
 </div></td></tr></tbody></table>
 <table v-else><thead><tr><th>策略</th><th>目标 / 账号</th><th>访问方式</th><th>访问截止</th><th>状态</th><th>操作</th></tr></thead>
 <tbody><tr v-for="r in data.items" :key="r.id"><td><b>{{r.name}}</b> · v{{r.revision}}</td>
 <td>{{r.data.resource?.name||short(r.data.server_id)}} / {{r.data.resource?.username||short(r.data.account_id)}}</td>
 <td>{{modeLabel(r.data.mode)}}<small v-if="r.data.recording"> · 录像</small></td>
 <td>{{stamp(r.data.ends_at)}}</td><td><span class="tag" :class="{ok:(r.data.availability||r.state)==='active'}">{{status[r.data.availability||r.state]}}</span></td>
 <td><button v-if="page==='access'&&allow('apply',r.data.server_id)" class="link" :disabled="r.data.availability!=='active'" @click="open('apply',r)"><ShieldCheck/>申请访问</button>
 <div class="row" v-if="page==='policies'&&can('bastion.policy.manage',r.id)"><button class="link" @click="open('policy',r)">编辑</button><button class="link" @click="show('history',r)"><History/>历史</button></div>
 </td></tr></tbody></table>
 </div>
 <Pager :page="data.page" :total="data.total" :size="12" @change="load"/>
</section>
<PolicyForm v-if="dialog==='policy'" :row="selected" @close="close" @saved="close();load()"/>
<Playback v-else-if="dialog==='playback'&&playback" :info="playback" @close="close"/>
<Modal v-else-if="dialog" :title="titles[dialog]" :busy="busy" :wide="dialog==='detail'" :readonly="['detail','history','request'].includes(dialog)" @close="close" @submit="save">
<div class="stack">
 <template v-if="dialog==='apply'">
  <b>{{selected.data.resource.name}} / {{selected.data.resource.username}}</b>
  <label>访问原因<textarea v-model.trim="f.reason" maxlength="240" rows="2" required></textarea></label>
  <label>工单 ID {{selected.data.require_ticket?'（必填）':'（可选）'}}<input v-model.trim="f.ticket_id" :required="selected.data.require_ticket"></label>
  <label>关联故障事件 ID（可选）<input v-model.trim="f.incident_id"></label>
 </template>
 <template v-if="['review','request','detail'].includes(dialog)">
  <b>{{selected.policy}} · {{short(selected.server_id)}} / {{short(selected.account_id)}}</b>
  <p>{{selected.justification||selected.reason}}</p>
  <p class="muted">工单 {{selected.ticket_id||'—'}} · 事件 {{selected.incident_id||'—'}}</p>
  <div v-for="e in selected.history||selected.reviews" class="card pad"><small>{{stamp(e.at)}} · {{short(e.actor)}} · {{status[e.state]||e.state}}</small><p>{{e.remarks}}</p></div>
 </template>
 <template v-if="dialog==='review'">
  <label>审批结果<select v-model="f.state"><option value="approved">通过</option><option value="more">要求补充</option><option value="rejected">拒绝</option></select></label>
  <label>审批意见<input v-model.trim="f.remarks" maxlength="240" required></label>
 </template>
 <template v-if="dialog==='apply'||dialog==='review'&&f.state==='approved'">
  <div class="fields"><label>开始时间<input type="datetime-local" step="1" v-model="f.start" required></label><label>结束时间<input type="datetime-local" step="1" v-model="f.end" required></label></div>
  <div class="row"><label v-for="op in selected.operations||selected.data.operations" class="inline"><input type="checkbox" v-model="f.operations" :value="op" :disabled="op==='connect'">{{opLabel(op,selectedMode)}}</label></div>
  <p class="notice">请确认访问范围、操作与时段；请勿在原因或备注中填写凭据。SSH 交互会话会保留命令记录与完整终端录像。</p>
 </template>
 <label v-if="['supplement','revoke','terminate'].includes(dialog)">{{dialog==='supplement'?'补充原因':'操作原因'}}<input required v-model.trim="f.reason" maxlength="160"></label>
 <article v-if="dialog==='history'" v-for="v in selected.history" class="card pad stack">
  <b>v{{v.revision}} · {{status[v.snapshot.state]}}</b><p>{{stamp(v.known_at)}} · {{short(v.actor)}}</p><pre>{{JSON.stringify(v.snapshot.data,null,2)}}</pre>
 </article>
 <template v-if="dialog==='detail'">
  <p>会话 {{selected.id}} · {{modeLabel(selected.mode)}}</p>
  <p class="muted">申请人 {{selected.actor}} · 审批人 {{selected.reviewer}}</p>
  <p>{{stamp(selected.started_at)}} — {{stamp(selected.ended_at)}} · {{reasons[selected.reason]||selected.reason}}</p>
  <p v-if="selected.terminated_by">中断人 {{selected.terminated_by}}</p>
  <template v-if="commands.length">
   <h4>SSH 命令记录（{{commands.length}}）</h4>
   <div class="table-wrap"><table><thead><tr><th>时间</th><th>命令</th><th>结果</th><th>风险</th></tr></thead><tbody>
    <tr v-for="c in commands" :key="c.id"><td>{{stamp(c.started_at)}}</td><td><code class="command">{{c.command}}</code></td>
    <td>{{c.decision==='blocked'?'已阻断':'已放行'}} <small v-if="c.reason">{{c.reason}}</small></td><td>{{c.risk==='high'?'高':'低'}}</td></tr>
   </tbody></table></div>
  </template>
  <template v-if="operations.length">
   <div class="row">
    <select v-model="auditFilter.kind"><option value="">全部操作</option><option v-for="(v,k) in labels" :value="k">{{v}}</option></select>
    <select v-model="auditFilter.status"><option value="">全部结果</option><option v-for="k in ['succeeded','denied','failed','unknown']" :value="k">{{status[k]}}</option></select>
    <select v-model="auditFilter.risk"><option value="">所有风险</option><option value="high">高风险</option><option value="low">低风险</option></select>
   </div>
   <div class="table-wrap"><table><thead><tr><th>时间</th><th>操作</th><th>结果</th><th>脱敏回执</th></tr></thead><tbody>
    <tr v-for="op in detailed"><td>{{stamp(op.started_at)}}</td><td>{{opLabel(op.kind,selected.mode)}} · {{op.label}}</td>
    <td>{{status[op.status]}}</td><td>{{op.output}} <button class="link" v-if="op.sha256" @click="copy(op.sha256)" type="button">{{short(op.sha256)}}</button></td></tr></tbody>
   </table></div>
  </template>
  <details v-if="selected.views"><summary>录像查看记录 · {{selected.views.length}}</summary><p v-for="x in selected.views">{{stamp(x.at)}} · {{x.actor}}</p></details>
 </template>
</div>
</Modal>
<Terminal v-if="entry" :entry="entry" @close="entry=undefined;load()"/>
</template>
<style scoped>pre{white-space:pre-wrap;overflow-wrap:anywhere}.toolbar input{min-width:120px}.command{white-space:pre-wrap;overflow-wrap:anywhere}</style>
