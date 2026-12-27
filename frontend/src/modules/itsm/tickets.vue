<script setup lang="ts">
import {ref,onMounted,watch,computed} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import {Plus,Settings2,Search,Paperclip,RefreshCw,ChevronRight,ListFilter} from '@lucide/vue'
import PageHeader from '../../components/platform/PageHeader.vue'
import Modal from '../../components/platform/Modal.vue'
import Empty from '../../components/platform/Empty.vue'
import Pager from '../../components/platform/Pager.vue'
import CheckList from '../../components/platform/CheckList.vue'
import {api,post,put,auth,safe,all,base,query,stamp,short,notify,type Row} from '../../api/platformV1'
import {uploadFile,downloadFile} from '../../api/files'
const url=base('itsm'),tickets=url+'tickets'
const router=useRouter(),route=useRoute()
const tabs:Row={mine:'我的申请',pending:'待我处理',history:'历史工单'}
const categories:Row={fault:'故障报修',resource:'资源申请',permission:'权限申请',operation:'运维操作',other:'其他'}
const statuses:Row={pending:'待处理',processing:'处理中',confirmation:'待确认',closed:'已关闭',withdrawn:'已撤回'}
const levels:Row={normal:'普通',high:'紧急',critical:'特急'}, queues:Row={unassigned:'待领取',assigned:'分派给我',confirm:'待我确认'}
const actions:Row={create:'提交申请',claim:'领取',assign:'分派或转派',comment:'补充说明',attach:'添加附件',submit:'提交处理结果',return:'退回处理',confirm:'确认解决',withdraw:'撤回申请',reopen:'重开处理',incident:'事件转单',recovered:'告警恢复',recurrence:'关单后复发',episode:'追加轮次',
 remind:'超时提醒',escalate:'超时升级',reclaim:'退回待分派',fallback:'转兜底组',assignment_issue:'分派异常',restored:'恢复待分派',applicant_unavailable:'申请人失效',applicant_available:'申请人恢复',reviewer_unavailable:'核验人失效',reviewer_available:'核验人恢复',handover:'指定核验人'}
const delivery:Row={sent:'已投递',failed:'失败',pending:'等待投递',cancelled:'已取消'}
const defaults:Row={ack_seconds:900,progress_seconds:14400,confirm_seconds:86400,escalate_seconds:300,owner:'',fallback_group:''}
const options=ref<Row>({groups:{},routes:[]}),target=ref<Row>({}),queryForm=ref<Row>({}),tab=ref('mine'),advanced=ref(false)
const page=ref<Row>({items:[],total:0,page:1,page_size:20}),error=ref(false),busy=ref(false),dialog=ref(''),form=ref<Row>({}),item=ref<Row>()
const businesses=ref<Row[]>([]),resources=ref<Row[]>([]),file=ref<File>(),historyAll=ref(false)
const groups=computed(()=>auth.user?.groups||[])
const permits=(action:string)=>groups.value.filter(g=>options.value.groups[g.id]?.[action])
const groupName=(id:string)=>groups.value.find(g=>g.id===id)?.name||short(id)
const person=(id?:string)=>id==='system'?'系统':id===auth.user?.id?'我':short(id)
const detailPath=()=>tickets+'/'+item.value?.id
function minutesValue(s:any){return s===undefined||s===null||s===''?0:Math.round(Number(s)/6)/10}
function secondsValue(m:any){const n=Number(m);return Number.isFinite(n)&&n>0?Math.round(n*60):0}
function setMinutes(p:Row={}){
 const d={...defaults,...p}
 form.value.ack_minutes=minutesValue(d.ack_seconds)
 form.value.progress_minutes=minutesValue(d.progress_seconds)
 form.value.confirm_minutes=minutesValue(d.confirm_seconds)
 form.value.escalate_minutes=Math.max(1,minutesValue(d.escalate_seconds))
 form.value.owner=d.owner||''
 form.value.fallback_group=d.fallback_group||''
}
function policyText(p:Row={}){
 const amount=(s:any)=>{const n=Number(s||0);return n<=0?'已停用':n>=3600?Math.round(n/3600)+' 小时':Math.round(n/60)+' 分钟'}
 return '未领取 '+amount(p.ack_seconds)+' · 无进展 '+amount(p.progress_seconds)+' · 待确认 '+amount(p.confirm_seconds)+' · 升级间隔 '+amount(p.escalate_seconds)
}
function date(s?:string){return s?new Date(s).toISOString():undefined}
async function load(n=1){
 const f={...queryForm.value},type=tab.value==='history'&&historyAll.value?'all':tab.value
 error.value=!await safe(async()=>{
  page.value=await api(tickets+'?'+query({...f,from:date(f.from),until:date(f.until),tab:type,page:n}))
 })
}
function change(key:string){
 tab.value=key;queryForm.value={};historyAll.value=false;router.replace({path:'/itsm/tickets',query:{tab:key}});load()
}
function close(){
 file.value=undefined
 if(item.value&&dialog.value!=='detail'){dialog.value='detail';return}
 item.value=undefined;dialog.value=''
 if(route.query.id)router.replace({path:'/itsm/tickets',query:{tab:tab.value}})
}
function detail(id:string){return router.push({path:'/itsm/tickets',query:{id,tab:tab.value}})}
async function read(){
 const id=route.query.id
 if(!id){item.value=undefined;dialog.value='';return}
 await safe(async()=>{
  item.value=undefined
  const data=await api(tickets+'/'+encodeURIComponent(String(id)))
  if(id===route.query.id){item.value=data;dialog.value='detail'}
 })
}
function open(op:string,data:Row={}){
 form.value=data;dialog.value=op;file.value=undefined;target.value={}
}
async function newTicket(){
 open('new',{title:'',description:'',group_id:permits('apply')[0]?.id,category:'fault',urgency:'normal'})
 if(auth.nav.some(n=>n.module==='asset'))await safe(async()=>{
  ;[businesses.value,resources.value]=await Promise.all([all(base('asset')+'businesses'),all(base('asset')+'resources')])
 })
}
function recipients(g:string){
 if(!g)return
 target.value={}
 safe(async()=>{
  const out=await api(url+'options?group='+g)
  if(form.value.group_id===g||form.value.handling_group===g){
   target.value=out
   if(dialog.value==='route'&&form.value.handling_group===g&&out.policy)setMinutes(out.policy)
  }
 })
}
function staff(op:string){
 if(op==='handover'){
  open('handover',{reviewer:'',note:''})
  recipients(item.value?.handling_group||'')
  return
 }
 form.value={};open(op,op==='assign'?{group_id:item.value?.handling_group,handler:''}:{})
 if(op==='assign')recipients(form.value.group_id)
}
function routeRule(v?:Row){
 const g=permits('configure')[0]?.id
 open('route',v?{...v}:{application_group:g,handling_group:g,category:'default',reviewer:'',channels:[],revision:0})
 setMinutes(v||{})
 recipients(form.value.handling_group)
}
const ownerList=computed(()=>{
 const list:Row[]=target.value.owners||target.value.handlers||[]
 return form.value.owner&&!list.some((u:Row)=>u.id===form.value.owner)?[...list,{id:form.value.owner,name:'当前负责人 · '+short(form.value.owner)}]:list
})
const fallbackList=computed(()=>{
 const list:Row[]=permits('configure')
 return form.value.fallback_group&&!list.some((g:Row)=>g.id===form.value.fallback_group)?[...list,{id:form.value.fallback_group,name:'兜底组 · '+short(form.value.fallback_group)}]:list
})
async function submit(){
 if(busy.value)return
 busy.value=true
 await safe(async()=>{
  const op=dialog.value,f=form.value
  if(op==='route'){
   const {ack_minutes,progress_minutes,confirm_minutes,escalate_minutes,...rule}=f
   await put(url+'routes',{...rule,ack_seconds:secondsValue(ack_minutes),progress_seconds:secondsValue(progress_minutes),confirm_seconds:secondsValue(confirm_minutes),escalate_seconds:Math.max(60,secondsValue(escalate_minutes))})
   options.value=await api(url+'options');dialog.value='routes';notify('分派规则已保存')
  }else if(op==='new'){
   const created=await post(tickets,{...f,expected_at:date(f.expected_at)})
   const upload=file.value
   file.value=undefined;dialog.value=''
   if(upload)await safe(async()=>{await uploadFile(tickets+'/'+created.id+'/attachments',upload)})
   tab.value='mine';queryForm.value={};await load();await detail(created.id)
  }else{
   if(op==='attach'&&file.value)await uploadFile(detailPath()+'/attachments',file.value)
   else await post(detailPath()+'/actions',{...f,action:op,revision:item.value?.revision})
   file.value=undefined;await read();await load(page.value.page)
  }
 })
 busy.value=false
}
function retry(id:string){safe(async()=>{await post(detailPath()+'/notifications/'+id+'/retry');await read()},'已重新排队')}
watch(()=>route.query.id,read)
onMounted(async()=>{
 await safe(async()=>{options.value=await api(url+'options')})
 if(route.query.incident_id){tab.value='history';historyAll.value=true;queryForm.value.incident_id=route.query.incident_id}
 else if(typeof route.query.tab==='string'&&Object.hasOwn(tabs,route.query.tab))tab.value=route.query.tab
 else if(!permits('apply').length||permits('handle').length)tab.value='pending'
 await load();await read()
})
</script>
<template>
<PageHeader title="运维工单中心" description="提交需求、跟进处理进度，查阅历史解决办法">
 <button v-if="permits('configure').length" @click="open('routes')"><Settings2/>分派与通知</button>
 <button class="primary" v-if="permits('apply').length" @click="newTicket"><Plus/>新建工单</button>
</PageHeader>
<div class="tabs"><button v-for="(label,key) in tabs" :key="key" :class="{active:tab===key}" @click="change(String(key))">{{label}}</button></div>
<section class="card">
 <form class="pad stack" @submit.prevent="load()">
  <div class="toolbar">
   <div class="input-wrap"><Search/><input v-model="queryForm.q" type="search" placeholder="单号、标题或处理结果"></div>
   <select v-model="queryForm.category" aria-label="类型"><option :value="undefined">全部类型</option><option v-for="(v,k) in categories" :key="k" :value="k">{{v}}</option></select>
   <select v-if="tab==='pending'" v-model="queryForm.queue" aria-label="待办"><option :value="undefined">全部待办</option><option v-for="(v,k) in queues" :key="k" :value="k">{{v}}</option></select>
   <select v-else v-model="queryForm.status" aria-label="状态"><option :value="undefined">{{tab==='history'&&!historyAll?'已关闭或已撤回':'全部状态'}}</option><option v-for="(v,k) in statuses" :key="k" :value="k">{{v}}</option></select>
   <button type="button" @click="advanced=!advanced"><ListFilter/>更多条件</button><button class="primary">查询</button>
   <button type="button" class="icon" @click="load(page.page)" aria-label="刷新"><RefreshCw/></button>
  </div>
  <label v-if="tab==='history'" class="check"><input type="checkbox" v-model="historyAll" @change="load()">包括仍在处理的全部授权记录</label>
  <div v-if="advanced" class="fields">
   <label>申请人 ID<input v-model="queryForm.applicant"></label><label>处理人 ID<input v-model="queryForm.handler"></label>
   <label>处理组<select v-model="queryForm.group"><option :value="undefined">不限</option><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
   <label>关联业务 ID<input v-model="queryForm.business_id"></label>
   <label>起始时间<input type="datetime-local" v-model="queryForm.from"></label><label>结束时间之前<input type="datetime-local" v-model="queryForm.until"></label>
   <label class="check"><input type="checkbox" v-model="queryForm.time" true-value="closed" false-value="created">按关闭时间筛选</label>
  </div>
 </form>
 <Empty v-if="error" error/><Empty v-else-if="!page.items.length" :title="tab==='pending'?'暂无待办工单':'暂无匹配的工单'" :hint="tab==='mine'&&permits('apply').length?'点击右上角新建工单。已关闭的申请也可在历史工单中检索。':tab==='pending'?'可领取的工单、分派给你的任务和待确认的处理结果会显示在这里。':'请更换筛选条件。'"/>
 <div v-else class="table-wrap"><table><thead><tr><th>工单号与标题</th><th>类型</th><th>状态</th><th>申请人</th><th>处理人 / 组</th><th>提交时间</th><th></th></tr></thead>
 <tbody><tr v-for="v in page.items" :key="v.id"><td><button class="link" @click="detail(v.id)">{{v.title}}</button><small class="subline">{{v.number}}</small></td>
 <td>{{categories[v.category]}}<small class="subline">{{levels[v.urgency]}}</small></td><td><span class="tag" :class="{ok:v.status==='closed'}">{{queues[v.queue]||statuses[v.status]}}</span>
  <span v-if="v.overdue" class="tag warn">已超期</span><span v-if="v.assignment_issue" class="tag bad">分派异常</span>
  <span v-else-if="v.fallback_waiting" class="tag warn">待兜底</span><span v-else-if="v.fallback_used&&!['closed','withdrawn'].includes(v.status)" class="tag blue">兜底处理中</span>
  <span v-if="v.applicant_invalid" class="tag bad">申请人失效</span><span v-if="v.reviewer_invalid" class="tag bad">核验人失效</span><span v-if="v.handover" class="tag blue">已交接核验人</span></td>
 <td>{{v.applicant?person(v.applicant):'告警联动'}}</td><td>{{person(v.handler)}}<small class="subline">{{groupName(v.handling_group)}}</small></td>
 <td>{{stamp(v.created_at)}}</td><td><button class="icon" aria-label="查看工单" @click="detail(v.id)"><ChevronRight/></button></td></tr></tbody></table></div>
 <Pager :page="page.page" :size="page.page_size" :total="page.total" @change="load"/>
</section>

<Modal v-if="dialog==='detail'&&item" :title="item.number" wide readonly @close="close">
 <div class="stack">
  <div class="block-head"><h2>{{item.title}}</h2><span class="tag">{{statuses[item.status]}}</span>
   <span v-if="item.overdue" class="tag warn">已超期</span><span v-if="item.assignment_issue" class="tag bad">分派异常</span>
   <span v-else-if="item.fallback_waiting" class="tag warn">待兜底</span><span v-else-if="item.fallback_used&&!['closed','withdrawn'].includes(item.status)" class="tag blue">兜底处理中</span>
   <span v-if="item.applicant_invalid" class="tag bad">申请人失效</span><span v-if="item.reviewer_invalid" class="tag bad">核验人失效</span><span v-if="item.handover" class="tag blue">已交接核验人</span></div>
  <small>{{categories[item.category]}} · {{levels[item.urgency]}} · {{stamp(item.created_at)}} · 申请人 {{item.applicant?person(item.applicant):'告警联动'}}</small>
  <div class="description">{{item.description}}</div>
  <div class="fields">
   <span>处理组　{{groupName(item.handling_group)}}</span><span>处理人　{{person(item.handler)}}</span>
   <span v-if="item.expected_at">期望完成　{{stamp(item.expected_at)}}</span><span v-if="item.closed_at">关闭时间　{{stamp(item.closed_at)}}</span>
   <span v-if="item.business_id">业务引用　{{short(item.business_id)}}</span><span v-if="item.resource_id">资产引用　{{short(item.resource_id)}}</span>
   <span v-if="item.reviewer">核验人　{{person(item.reviewer)}}</span>
   <span v-if="item.policy">提醒策略　{{policyText(item.policy)}}</span>
   <span v-if="item.policy?.owner">组负责人 / 兜底联系人　{{person(item.policy.owner)}}</span>
   <span v-if="item.policy?.fallback_group">兜底组　{{groupName(item.policy.fallback_group)}}</span>
   <span v-if="item.fallback_from">原处理组　{{groupName(item.fallback_from)}}</span>
   <span v-if="item.assignment_issue&&item.assignment_reason">分派异常原因　{{item.assignment_reason}}</span>
  </div>
  <div class="notice description" v-if="item.result">处理结果　{{item.result}}</div>
  <div class="toolbar"><button type="button" v-for="op in item.actions.filter((a:string)=>a!=='retry')" :key="op" :class="{primary:['claim','submit','confirm','reopen','handover'].includes(op)}" @click="staff(op)">{{actions[op]}}</button></div>
  <div class="toolbar" v-if="item.attachments.length"><button type="button" v-for="a in item.attachments" :key="a.id" @click="safe(()=>downloadFile(detailPath()+'/attachments/'+a.id))"><Paperclip/>{{a.name}} · {{Math.ceil(a.bytes/1024)}} KiB</button></div>
  <details v-if="item.episodes.length" open><summary>故障轮次 · {{short(item.incident_id)}}</summary>
   <div v-for="e in item.episodes" :key="e.episode_id">{{short(e.episode_id)}} · {{stamp(e.occurred_at)}} · {{e.recovered_at?'恢复于 '+stamp(e.recovered_at):'未收到恢复'}}</div>
  </details>
  <h2>处理时间线</h2>
  <div class="timeline">
   <div v-for="e in item.timeline" :key="e.id">
    <strong>{{actions[e.action]||e.action}}</strong>　<small>{{person(e.actor)}} · {{stamp(e.at)}} · {{statuses[e.after_state]}} {{e.handler?' · 处理人 '+person(e.handler):''}}</small>
    <p class="description" v-if="e.note">{{e.note}}</p>
   </div>
  </div>
  <details><summary>通知记录（{{item.notifications.length}}）</summary>
   <button type="button" class="link" @click="read">刷新投递结果</button>
   <div v-for="n in item.notifications" :key="n.id" class="block-head">
    <span>{{n.state}} · {{person(n.recipient)}} · {{n.channel==='inbox'?'站内消息':short(n.channel)}}</span><small>{{delivery[n.status]}} · {{n.attempts}} 次</small>
    <button type="button" v-if="item.actions.includes('retry')&&n.status!=='sent'" class="link" @click="retry(n.id)">重试</button>
   </div>
  </details>
 </div>
</Modal>
<Modal v-else-if="dialog==='routes'" title="分派与通知" readonly @close="close">
 <div class="stack">
  <p class="notice">按申请组和类型分派。未配置时，日常申请进入本组待分派队列。站内消息始终启用，外部渠道须先在平台获授权。</p>
  <button type="button" @click="routeRule()">添加规则</button>
  <div v-for="r in options.routes" :key="r.application_group+r.category" class="block-head">
   <span>{{groupName(r.application_group)}} · {{categories[r.category]||'默认'}} → {{groupName(r.handling_group)}}</span>
   <button type="button" @click="routeRule(r)">编辑</button>
  </div>
 </div>
</Modal>
<Modal v-else-if="dialog" :title="dialog==='new'?'新建工单':dialog==='route'?'分派规则':actions[dialog]" :busy="busy" @close="close" @submit="submit" :confirm="dialog==='new'?'提交申请':'确定'">
 <div v-if="dialog==='new'" class="fields">
  <label>类型<select v-model="form.category"><option v-for="(v,k) in categories" :key="k" :value="k">{{v}}</option></select></label>
  <label>申请组<select v-model="form.group_id"><option v-for="g in permits('apply')" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label class="full">标题<input v-model.trim="form.title" required maxlength="160" placeholder="例如，申请测试数据库"></label>
  <label class="full">需求描述<textarea required v-model="form.description" maxlength="8000" placeholder="请说明用途、影响范围和期望结果，不要填写密码或密钥"></textarea></label>
  <label>紧急程度<select v-model="form.urgency"><option v-for="(v,k) in levels" :key="k" :value="k">{{v}}</option></select></label>
  <label>期望完成时间<input type="datetime-local" v-model="form.expected_at"></label>
  <label v-if="businesses.length">关联业务<select v-model="form.business_id"><option value="">无</option><option v-for="b in businesses" :key="b.id" :value="b.id">{{b.name}}</option></select></label>
  <label v-if="resources.length">关联资产<select v-model="form.resource_id"><option value="">无</option><option v-for="b in resources" :key="b.id" :value="b.id">{{b.name}}</option></select></label>
 </div>
 <div class="stack" v-if="dialog==='route'">
  <label>申请组<select v-model="form.application_group" :disabled="!!form.revision"><option v-for="g in permits('configure')" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>类型<select v-model="form.category" :disabled="!!form.revision"><option value="default">默认</option><option v-for="(v,k) in categories" :key="k" :value="k">{{v}}</option></select></label>
  <label>接收组<select v-model="form.handling_group" @change="form.reviewer='';recipients(form.handling_group)"><option v-for="g in permits('configure')" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>故障单核验人<select v-model="form.reviewer"><option value="">未指定，禁止事件自动转入</option><option v-for="u in target.reviewers" :key="u.id" :value="u.id">{{u.name}} · {{short(u.id)}}</option></select></label>
  <div class="fields">
   <label>未领取提醒（分钟）<input type="number" min="0" step="1" v-model.number="form.ack_minutes"></label>
   <label>处理中无进展（分钟）<input type="number" min="0" step="1" v-model.number="form.progress_minutes"></label>
   <label>待确认提醒（分钟）<input type="number" min="0" step="1" v-model.number="form.confirm_minutes"></label>
   <label>升级间隔（分钟）<input type="number" min="1" step="1" v-model.number="form.escalate_minutes"></label>
  </div>
  <label>组负责人 / 兜底联系人<select v-model="form.owner"><option value="">未指定</option><option v-for="u in ownerList" :key="u.id" :value="u.id">{{u.name}} · {{short(u.id)}}</option></select></label>
  <label>兜底组<select v-model="form.fallback_group"><option value="">未配置（超时不再转兜底）</option><option v-for="g in fallbackList" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <p class="notice">超期望完成时间到期立即提醒，无需阈值；未领取、无进展、待确认填 0 表示停用该类提醒。每类提醒每轮只发送一次，升级时先通知组负责人/兜底联系人，随后转入授权兜底组待分派；提醒、升级与移交不自动关单、审批或执行操作。</p>
  <CheckList v-if="form.application_group===form.handling_group" :items="(target.channels||[]).filter((c:Row)=>c.healthy)" v-model="form.channels" title="组内额外通知渠道"/>
 </div>
  <div v-if="dialog==='assign'" class="fields">
  <label>接收组<select v-model="form.group_id" @change="form.handler='';recipients(form.group_id)"><option v-for="g in permits('handle')" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>处理人<select v-model="form.handler"><option value="">进入待领取队列</option><option v-for="u in target.handlers" :key="u.id" :value="u.id" :disabled="u.id===item?.applicant||u.id===item?.reviewer">{{u.name}} · {{short(u.id)}}</option></select></label>
  </div>
  <div v-if="dialog==='handover'" class="fields">
   <label>新核验人<select v-model="form.reviewer" required><option value="">请选择授权核验人</option><option v-for="u in target.reviewers" :key="u.id" :value="u.id" :disabled="u.id===item?.handler||u.id===item?.applicant">{{u.name}} · {{short(u.id)}}</option></select></label>
  </div>
 <label v-if="dialog==='new'||dialog==='attach'">附件或截图（最多 5 MiB）<input type="file" :required="dialog==='attach'" @change="file=($event.target as HTMLInputElement).files?.[0]"></label>
 <template v-if="!['new','route','attach'].includes(dialog)">
  <p class="notice" v-if="dialog==='confirm'">确认解决将关闭工单。工单操作不会开通权限或执行任务。</p>
  <label>{{dialog==='submit'?'处理结果与解决办法':dialog==='reopen'||dialog==='return'?'原因':dialog==='handover'?'交接原因':'处理说明'}}<textarea v-model="form.note" :required="['comment','submit','return','reopen','handover'].includes(dialog)" maxlength="8000"></textarea></label>
 </template>
</Modal>
</template>
<style scoped>
.subline{display:block;font-size:12px;margin-top:4px}
.description{white-space:pre-wrap;overflow-wrap:anywhere;line-height:1.7}
.timeline{padding-left:10px}.timeline>div{position:relative;padding:0 0 20px 20px;border-left:1px solid var(--edge)}
.timeline>div:before{content:'';position:absolute;left:-5px;top:6px;width:9px;height:9px;border-radius:50%;background:var(--primary)}
.timeline .description{margin-top:7px;color:var(--text)}
summary{cursor:pointer;font-weight:600;padding:8px 0}
.block-head{gap:10px;flex-wrap:wrap}
</style>
