<script setup lang="ts">
import {computed,ref,onMounted,onUnmounted} from 'vue'
import {useRoute} from 'vue-router'
import {Play,Plus,RefreshCw,Search,History,ShieldCheck,ArrowRight,Square} from '@lucide/vue'
import {all,api,post,safe,can,base,auth,stamp,short,notify,query,createGroups,sync,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Pager from '../../../components/platform/Pager.vue'
import Empty from '../../../components/platform/Empty.vue'
import Inspection from './Inspection.vue'
import Launch from './Launch.vue'
import Scope from './Scope.vue'
const {page}=defineProps<{page:string}>()
const route=useRoute(),root=base('automation')
const names:Row={templates:'标准作业',workbench:'自动化工作台',approvals:'作业审批',jobs:'执行记录'}
const states:Row={draft:'草稿',disabled:'停用',active:'已启用',pending:'待审批',accepted:'已通过',rejected:'已驳回',expired:'已过期',queued:'等待调度',waiting:'排队中',running:'执行中',cancelling:'取消中',cancelled:'已取消',succeeded:'成功',failed:'失败',partial:'部分完成',denied:'已拦截',timeout:'超时',unknown:'待核验',skipped:'未执行'}
const errors:Row={connection:'网络连接失败',host_identity:'主机身份不匹配',account:'受限账号认证失败',authorization:'执行授权已失效',authorization_or_node:'授权、目标范围或节点状态已变化',approval:'审批失效',policy:'策略拦截',check_failed:'检查未通过',invalid_result:'输出不符合约定',stopped:'已停止后续步骤',lost_result:'未收到结果，需人工复核',unknown:'远端结果待核验',timeout:'步骤超时，需核实远端结果'}
const checks:Row={health:'健康响应',uptime:'运行时长',space:'系统盘使用率'}
const days=ref(30),reference=ref(0)
const rankings=ref<{name:string,count:number}[]>([]),failures=ref<{name:string,count:number}[]>([])
function top(items:Row[],key:(item:Row)=>string,name:(item:Row)=>string){
 const frequencies=new Map<string,{name:string,count:number}>()
 for(const item of items){
  const id=key(item),entry=frequencies.get(id)||{name:name(item),count:0}
  entry.count++
  frequencies.set(id,entry)
 }
 return [...frequencies.values()].sort((a,b)=>b.count-a.count).slice(0,5)
}
function compareProgram(program:Row){
 const original=version.value?.data.versions.find((v:Row)=>v.version===reference.value)?.program
 if(!original)return ''
 const differences=[]
 if(original.engine!==program.engine)differences.push('引擎 '+original.engine+' → '+program.engine)
 if(original.risk!==program.risk)differences.push('风险 '+original.risk+' → '+program.risk)
 if(original.checks.join()!==program.checks.join())differences.push('步骤 '+original.checks.map((k:string)=>checks[k]).join('、')+' → '+program.checks.map((k:string)=>checks[k]).join('、'))
 const actionText=(p:Row)=>(p.actions||[]).map((a:Row)=>a.kind+':'+a.service).join(',')||'无'
 if(actionText(original)!==actionText(program))differences.push('白名单动作 '+actionText(original)+' → '+actionText(program))
 return differences.join('；')||'执行内容相同'
}
const data=ref<Row>({page:1,page_size:10,total:0,items:[]}),counts=ref<Row>({}),q=ref(''),filter=ref('')
const groups=computed(()=>createGroups('automation.template.create'))
const templates=page==='templates',approval=page==='approvals'
const error=ref(false),busy=ref(false),dialog=ref(''),form=ref<Row>({}),version=ref<Row>(),job=ref<Row>(),launch=ref<Row>()
const reviewable=computed(()=>job.value?.state==='pending'&&job.value.actor!==auth.user?.id&&can('automation.template.approve',job.value.template_id)&&job.value.snapshot.targets.every((t:Row)=>can('automation.server.approve',t.host.server_id)&&can('automation.account.approve',t.host.account_id)))
const pending=(v:Row)=>['queued','waiting','running','cancelling'].includes(v.state)
const allowCancel=(v:Row)=>['pending','queued','waiting','running'].includes(v.state)&&can('automation.group.'+(auth.user?.id===v.actor?'cancel':'supervise'),v.group_id)
const versions=ref<Row[]>([])
let timer=0
const stateList=['pending','queued','waiting','running','succeeded','failed','denied','partial','unknown','cancelled','expired','rejected']
async function load(n=1){
 const path=templates?'templates':'jobs'
 error.value=!await safe(async()=>{
  data.value=await api(root+path+'?'+query({page:n,page_size:10,q:q.value,state:approval?'pending':filter.value}))
  if(page==='workbench'){
   const cutoff=Date.now()-days.value*86400000
   const items=(await all(root+'jobs')).filter(v=>Date.parse(v.created_at)>=cutoff)
   const completed=items.filter(v=>['succeeded','partial','failed','unknown','timeout'].includes(v.state))
   const durations=completed.filter(v=>v.started_at&&v.ended_at).map(v=>Date.parse(v.ended_at)-Date.parse(v.started_at))
   rankings.value=top(items,v=>v.template_id,v=>v.snapshot.name)
   failures.value=top(items.filter(v=>['failed','partial','denied','unknown','timeout'].includes(v.state)),v=>v.reason,v=>errors[v.reason]||v.reason||'未返回原因')
   counts.value={finding:items.filter(v=>v.finding).length,rate:completed.length?(100*completed.filter(v=>v.state==='succeeded').length/completed.length).toFixed(1)+'%':'—',duration:durations.length?(durations.reduce((a,b)=>a+b,0)/durations.length/1000).toFixed(1)+' 秒':'—',running:items.filter(pending).length,pending:items.filter(v=>v.state==='pending').length,succeeded:items.filter(v=>v.state==='succeeded').length,failed:items.filter(v=>['failed','partial','denied','unknown','timeout'].includes(v.state)).length}
  }
  if(approval){
   const list=await all(root+'templates')
   const groups=await Promise.all(list.filter(v=>can('automation.template.review',v.id)).map(v=>api(root+'templates/'+v.id)))
   versions.value=groups.filter(v=>v.data.versions.some((s:Row)=>s.review==='pending'))
  }
 })
}
function close(){clearTimeout(timer);dialog.value='';version.value=job.value=undefined}
function edit(v?:Row,script?:Row){
 const copy=script?JSON.parse(JSON.stringify(script.program)):{engine:'go-ssh',risk:'L1',checks:['health']}
 form.value={name:v?.name,group_id:v?.group_id||groups.value[0]?.id,id:v?.id,revision:v?.revision,program:copy}
 dialog.value='edit'
}
function toggleAction(e:Event){
 const on=(e.target as HTMLInputElement).checked
 if(on)form.value.program.actions=[{kind:'restart-service',service:''}]
 else delete form.value.program.actions
}
function setActionService(e:Event){
 if(form.value.program.actions?.[0])form.value.program.actions[0].service=(e.target as HTMLInputElement).value.trim()
}
async function inspect(v:Row){
 await safe(async()=>{version.value=await api(root+'templates/'+v.id);reference.value=version.value?.data.active||version.value?.data.versions.at(-1)?.version;dialog.value='versions'})
}
async function detail(id:string,refresh=false){
 clearTimeout(timer)
 const ok=await safe(async()=>{
  const row=await api(root+'jobs/'+encodeURIComponent(id))
  if(refresh&&job.value?.id!==id)return
  job.value=row;dialog.value='detail'
  if(pending(row))timer=window.setTimeout(()=>detail(id,true),3000)
 })
 if(!ok)close()
}
async function change(path:string,payload:Row,msg:string){
 busy.value=true
 const ok=await safe(async()=>{await post(root+path,payload);await sync()},msg)
 busy.value=false
 if(ok){close();await load()}
}
function save(){
 const {id,...rest}=form.value
 return change(id?'templates/'+id+'/versions':'templates',rest,'脚本版本已提交审核')
}
function review(s:Row,decision:string){
 if(!version.value)return
 const v=version.value
 if(decision==='disable'&&!confirm('已引用此版本的任务将无法继续，确定停用？'))return
 return change('templates/'+v.id+'/review',{version:s.version,decision,digest:s.digest,revision:v.revision},'已记录版本决定')
}
function approve(accept:boolean){
 if(job.value)return change('jobs/'+job.value.id+'/approval',{digest:job.value.digest,accept},accept?'已进入调度':'已驳回')
}
async function retry(previous:Row,server?:string){
 busy.value=true
 await safe(async()=>{
  const t=await api(root+'templates/'+previous.template_id)
  if(!t.data.active||t.data.active!==previous.version){notify('原模板版本不再生效，请从模板页重新发起','error');return}
  close()
  launch.value={...t,retry:previous,server}
 })
 busy.value=false
}
function interrupt(v:Row){
 if(confirm('已完成的步骤将保留，尚未确认的远端结果需要核验。确定申请取消？'))change('jobs/'+v.id+'/cancel',{},'已登记取消请求')
}
onMounted(async()=>{await load();if(route.query.id&&!templates)await detail(String(route.query.id))})
onUnmounted(close)
</script>
<template>
<PageHeader :title="names[page]" description="在授权的测试资源上运行审核过的标准检查">
 <button @click="load(data.page)"><RefreshCw/>刷新</button>
 <button v-if="templates&&groups.length" class="primary" @click="edit()"><Plus/>新建作业模板</button>
 <router-link v-if="page==='workbench'&&can('automation.template.read')" to="/automation/templates">选择作业<ArrowRight/></router-link>
</PageHeader>
<div class="stack">
 <div v-if="page==='workbench'" class="toolbar"><b>按提交时间统计</b><select v-model.number="days" aria-label="统计范围" @change="load()"><option v-for="d in [1,7,30,90]" :value="d" :key="d">近 {{d}} 天</option></select><small>执行成功率按已结束的执行计算，不含取消和审批拦截。下方列表保留全部历史。</small></div>
 <div v-if="page==='workbench'" class="summary">
  <section class="card pad" v-for="(label,k) in {running:'执行与排队',pending:'待审批',succeeded:'成功',failed:'失败、拦截或待核验',finding:'存在资源风险的作业',rate:'执行成功率',duration:'平均执行耗时'}" :key="k"><small>{{label}}</small><h2>{{counts[k]??'—'}}</h2></section>
 </div>
 <div class="fields" v-if="page==='workbench'&&!error">
  <section v-for="block in [{title:'高频作业',rows:rankings},{title:'失败及拦截原因',rows:failures}]" :key="block.title" class="card stack pad">
   <h2>{{block.title}}</h2><small v-if="!block.rows.length">所选时间内暂无记录</small>
   <div class="block-head" v-for="(row,index) in block.rows" :key="index"><span>{{row.name}}</span><strong>{{row.count}} 次</strong></div>
  </section>
 </div>
 <section class="card stack pad" v-if="approval">
  <h2>待审核脚本</h2>
  <span v-if="!versions.length" class="muted">暂无待审核版本</span>
  <div class="block-head" v-for="v in versions" :key="v.id"><strong>{{v.name}}</strong><button @click="inspect(v)">核对版本</button></div>
 </section>
 <section class="card">
  <form class="toolbar pad" @submit.prevent="load()">
   <h2 v-if="approval">待审批作业</h2>
   <div class="input-wrap"><Search/><input v-model.trim="q" type="search" :placeholder="templates?'按模板名称搜索':'模板名称或请求编号'"></div>
   <select v-if="!approval" v-model="filter" @change="load()" aria-label="按状态筛选"><option value="">全部状态</option><option v-for="key in templates?['active','draft','disabled']:stateList" :key="key" :value="key">{{states[key]}}</option></select>
   <button>查询</button>
  </form>
  <Empty v-if="error" error/>
  <Empty v-else-if="!data.total" :title="templates?'暂无可见模板':'暂无可见任务'" :hint="templates?'创建模板后需由其他审核人确认版本。':'查看任务需同时有模板、相关资产与账号的作业读取权限。'"/>
  <div v-else class="table-wrap">
   <table v-if="templates"><thead><tr><th>作业模板</th><th>生效版本</th><th>风险</th><th>状态</th><th>最近更新</th><th>操作</th></tr></thead>
    <tbody><tr v-for="v in data.items" :key="v.id">
     <td><b>{{v.name}}</b><small>{{short(v.id)}} · {{v.data.active?(v.data.engine==='ansible-runner-v1'?'Ansible Runner v1':'Go SSH'):'待审核'}}</small></td><td>{{v.data.active?'V'+v.data.active:'—'}}</td><td>{{v.data.risk||'—'}}</td><td>{{states[v.state]}}</td><td>{{stamp(v.updated_at)}}</td>
     <td><div class="toolbar"><button class="link" @click="inspect(v)"><History/>版本</button>
      <button v-if="v.data.active&&can('automation.template.execute',v.id)&&can('automation.group.run',v.group_id)" @click="launch=v"><Play/>发起</button></div></td>
    </tr></tbody>
   </table>
   <table v-else><thead><tr><th>作业</th><th>实际目标</th><th>风险</th><th>状态</th><th>提交时间</th><th>操作</th></tr></thead>
    <tbody><tr v-for="v in data.items" :key="v.id">
     <td><b>{{v.snapshot.name}}</b><small>{{short(v.id)}} · V{{v.version}}</small></td>
     <td>{{v.snapshot.targets.length}} 台 · {{Math.ceil(v.snapshot.targets.length/v.snapshot.parameters.batch_size)}} 批</td>
     <td>{{v.snapshot.risk}}</td><td><span :class="['tag',{ok:v.state==='succeeded',bad:['denied','failed','partial','unknown'].includes(v.state)}]">{{states[v.state]}}</span> <span class="tag bad" v-if="v.finding">资源风险</span></td>
     <td>{{stamp(v.created_at)}}</td>
     <td><div class="toolbar"><button class="link" @click="detail(v.id)">{{approval?'核对审批':'详情'}}<ArrowRight/></button>
      <button v-if="allowCancel(v)" class="link" @click="interrupt(v)"><Square/>取消</button></div></td>
    </tr></tbody>
   </table>
  </div>
  <Pager :page="data.page" :size="data.page_size" :total="data.total" @change="load"/>
 </section>
</div>
<Launch v-if="launch" :template="launch" @close="launch=undefined" @added="id=>{launch=undefined;detail(id);load()}"/>
<Modal v-if="dialog==='edit'" :busy="busy" :title="form.id?'新增冻结版本':'新建作业模板'" @close="close" @submit="save" confirm="提交审核">
 <div class="stack">
  <label>名称<input :disabled="!!form.id" v-model.trim="form.name" required maxlength="72"></label>
  <label v-if="!form.id">工作组<select v-model="form.group_id"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>执行引擎<select v-model="form.program.engine"><option value="go-ssh">Go SSH</option><option value="ansible-runner-v1">Ansible Runner · 受控巡检 v1</option></select></label>
  <label>风险等级<select v-model="form.program.risk"><option value="L1">L1 · 低</option><option value="L2">L2 · 一般</option></select></label>
  <h2>标准检查步骤</h2>
  <label class="check" v-for="(label,k) in checks" :key="k"><input type="checkbox" v-model="form.program.checks" :value="k">{{label}}</label>
  <small>按选择顺序执行　{{form.program.checks.map((k:string)=>checks[k]).join(' → ')}}</small>
  <template v-if="form.program.engine==='go-ssh' && form.program.risk==='L2'">
   <h2>可选白名单动作（仅自主处置）</h2>
   <label class="check"><input type="checkbox" :checked="form.program.actions?.length===1" @change="toggleAction">重启服务（先执行该动作，再运行上方标准检查作为后置验证）</label>
   <label v-if="form.program.actions?.length">服务名<input :value="form.program.actions[0]?.service||''" @input="setActionService" required maxlength="64" placeholder="例如 nginx 或 api-worker@prod" spellcheck="false"></label>
   <small>动作模板必须为 Go SSH + L2，并至少勾选一项后置检查；经独立审核后才可用于自主处置策略。动作只能选择需求中预审的白名单助手，不允许任意命令/参数。</small>
  </template>
  <p class="notice">标准检查只有健康、运行时长、磁盘三项，只能在已登记主机证明的隔离测试主机上执行。未经验证的脚本、命令行和引擎仍不开放；重启服务仅能通过白名单助手执行，生产主机门禁未开放。</p>
</div>
</Modal>
<Modal v-if="dialog==='versions'&&version" :busy="busy" :title="version.name+' · 版本记录'" wide readonly @close="close">
 <div class="stack">
  <label v-if="version.data.versions.length>1">对比基准<select v-model.number="reference"><option v-for="item in version.data.versions" :key="item.version" :value="item.version">V{{item.version}}</option></select></label>
  <section class="card pad stack" v-for="v in version.data.versions" :key="v.version">
   <div class="block-head"><b>V{{v.version}} · {{v.program.risk}} · {{v.program.engine}}</b><span class="tag">{{states[v.review]}}{{v.review==='accepted'&&!v.enabled?' · 已停用':''}}</span></div>
   <p>{{v.program.checks.map((k:string)=>checks[k]).join(' → ')}}</p>
   <p v-if="reference&&reference!==v.version" class="notice">对比 V{{reference}}　{{compareProgram(v.program)}}</p>
   <small>作者 {{short(v.author)}} · {{stamp(v.created_at)}}　审核人 {{short(v.reviewer)}} · {{stamp(v.reviewed_at)}}</small>
   <small>SHA-256 {{v.digest}}</small>
   <div class="toolbar">
    <template v-if="v.review==='pending'&&can('automation.template.review',version.id)&&v.author!==auth.user?.id">
     <button type="button" :disabled="busy" @click="review(v,'rejected')">驳回</button>
     <button class="primary" type="button" :disabled="busy" @click="review(v,'accepted')"><ShieldCheck/>审核通过</button>
    </template>
    <button v-if="can('automation.template.edit',version.id)" type="button" @click="edit(version,v)">基于此版修改</button>
    <button v-if="groups.some(g=>g.id===version?.group_id)" type="button" @click="edit(undefined,v);form.name=version.name+' 副本';form.group_id=version.group_id">复制为新模板</button>
    <button v-if="v.enabled&&can('automation.template.disable',version.id)" type="button" @click="review(v,'disable')">停用此版</button>
   </div>
  </section>
 </div>
</Modal>
<Modal v-if="dialog==='detail'&&job" title="作业详情" :busy="busy" wide readonly @close="close">
 <div class="stack">
  <div class="block-head"><b>{{states[job.state]}} · {{short(job.id)}}</b><button type="button" class="link" @click="detail(job.id)"><RefreshCw/>更新进度</button></div>
  <router-link class="inline" v-if="job.ended_at&&['succeeded','failed','timeout','partial','denied','unknown'].includes(job.state)&&can('aiops.group.analyze',job.group_id)" :to="{path:'/aiops/analysis',query:{job:job.id}}">{{job.state==='succeeded'?'解读作业报告':'排查作业异常'}}<ArrowRight/></router-link>
  <p v-if="job.reason" class="warning">{{errors[job.reason]||job.reason}}</p>
  <Inspection v-if="job.ended_at" :key="job.id" :job="job" :can-repeat="['succeeded','partial','failed'].includes(job.state)&&can('automation.template.execute',job.template_id)&&can('automation.group.run',job.group_id)" @compare="detail" @repeat="retry(job,$event)"/>
  <Scope :plan="job.snapshot"/>
  <small>发起人 {{short(job.actor)}}　审批人 {{short(job.reviewer)}}　执行节点 {{short(job.node_id)}}</small>
  <small>请求 {{job.request_id}}　批准范围 SHA-256 {{job.digest}}</small>
  <p v-if="reviewable" class="notice">审批仅适用于上述版本和范围。有效期至 {{stamp(job.expires_at)}}。</p>
  <div class="table-wrap">
   <table><thead><tr><th>批次</th><th>主机</th><th>检查项</th><th>结果</th><th>耗时</th></tr></thead>
    <tbody><tr v-for="v in job.steps" :key="v.server_id+v.step">
     <td>{{v.batch}}</td><td>{{short(v.server_id)}}</td><td>{{v.step}} · {{checks[v.check_name]}}</td>
     <td>{{v.state==='pending'?'等待':states[v.state]}} {{v.value??''}} {{v.unit}}<small>{{errors[v.code]}}</small></td>
     <td>{{v.duration_ms==null?'—':v.duration_ms+' ms'}}</td>
    </tr></tbody>
   </table>
  </div>
  <details><summary>状态时间线与通知</summary>
   <p v-for="e in job.events" :key="e.id">{{stamp(e.at)}} · {{states[e.state]}} · {{e.actor.slice(0,12)}}</p>
   <p v-for="e in job.notices" :key="e.id">{{e.channel==='inbox'?'站内信':'外部渠道'}} · {{e.status==='sent'?'已发送':e.status==='failed'?'投递失败':'等待投递'}}</p>
  </details>
 </div>
 <template #extra>
  <button v-if="['failed','partial'].includes(job.state)&&job.actor===auth.user?.id&&can('automation.template.execute',job.template_id)&&can('automation.group.run',job.snapshot.group_id)" :disabled="busy" type="button" @click="retry(job)">重新预检并申请</button>
  <template v-if="reviewable">
   <button :disabled="busy" type="button" @click="approve(false)">驳回</button>
   <button :disabled="busy" type="button" class="primary" @click="approve(true)">批准并排队</button>
  </template>
  <button v-else-if="allowCancel(job)" :disabled="busy" type="button" @click="interrupt(job)">申请取消</button>
 </template>
</Modal>
</template>
<style scoped>
.summary{display:grid;grid-template-columns:repeat(auto-fit,minmax(155px,1fr));gap:12px}.summary h2{font-size:27px;margin-top:8px}
small{display:block;overflow-wrap:anywhere}summary{cursor:pointer;margin-bottom:8px}
</style>
