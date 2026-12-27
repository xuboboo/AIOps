<script setup lang="ts">
import {ref,computed,onMounted,watch} from 'vue'
import {useRouter,useRoute} from 'vue-router'
import {RefreshCw,Plus,Settings,Activity,ArrowUpRight,Search,BellOff,Clipboard} from '@lucide/vue'
import {api,auth,base,post,put,all,safe,stamp,short,can,createGroups,sync,query,copy,notify,type Row} from '../../../api/platformV1'
import Empty from '../../../components/platform/Empty.vue'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Modal from '../../../components/platform/Modal.vue'
import Pager from '../../../components/platform/Pager.vue'
import CheckList from '../../../components/platform/CheckList.vue'

const {page}=defineProps<{page:string}>()
const locationOrigin=location.origin
const root=base('alert'),route=useRoute(),router=useRouter()
const titles:Row={incidents:'当前告警',history:'历史告警',rules:'告警规则',sources:'外部告警接入'}
const hints:Row={incidents:'按故障轮次查看触发情况、确认状态和处理人',history:'核对每轮故障的持续时间、恢复信号和通知记录',rules:'引用来源端已生效的规则。阈值计算由来源端完成。',sources:'先验证触发与恢复样例，再按规则启用接收'}
const levels:Row={critical:'紧急',error:'严重',warning:'警告',info:'提示'}
const modes:Row={test:'测试',disabled:'停用',active:'启用'}
const states:Row={active:'活动告警',unacknowledged:'待确认',acknowledged:'已确认未恢复',failed:'通知异常',recovered:'已恢复',closed:'已关闭'}
const kinds:Row={signoz:'SigNoz',webhook:'通用 Webhook',automation:'自动化故障',delivery:'交付或终端异常',alertmanager:'Alertmanager（内置受管）'}
const methods:Row={bearer:'Bearer 令牌',timestamp_hmac:'时间戳与 HMAC 签名',hmac:'HMAC-SHA256 签名',managed:'平台托管'}
const actions:Row={ack:'确认告警',claim:'认领',assign:'转派',recover:'核验恢复',close:'关闭本轮',note:'处置说明',ticket:'转工单',fire:'首次触发',repeat:'持续触发',late:'迟到信号',notify:'通知',mute:'静默',route_error:'路由异常'}
const notices:Row={sent:'已投递',failed:'失败',pending:'等待投递',expired:'已过期'}
const forms:Row={source:'登记来源',rule:'引用外部规则',configure:'接入认证',silence:'限时静默',receipts:'接收与演练记录',edit:'规则通知与状态'}
const opts:Row={gt:'大于',lt:'小于',eq:'等于',event:'来源端判定'}
const list=ref<Row>({items:[],page:1,page_size:20,total:0}),q=ref<Row>({state:page==='incidents'?'active':''}),failed=ref(false)
const summary=computed(()=>list.value.summary||{})
const dialog=ref(''),form=ref<Row>({}),incident=ref<Row>(),busy=ref(false)
const sources=ref<Row[]>([]),targets=ref<Row[]>([]),credentials=ref<Row[]>([]),channels=ref<{id:string,name:string}[]>([])
const groups=computed(()=>createGroups(page==='sources'?'alert.source.create':'alert.rule.create'))
const isEvent=page==='incidents'||page==='history'
const selectedSource=computed(()=>sources.value.find(s=>s.id===form.value.source_id))
const allowed=(perm:string,id:string)=>can('alert.'+perm,id)
const permitted=computed(()=>sources.value.filter(s=>allowed('source.manage',s.id)&&groups.value.some(g=>g.id===s.group_id)&&s.state!=='active'))
const eventPath=()=>root+'incidents/'+incident.value?.id
const current=computed(()=>incident.value?.episode)
const controls=computed(()=>{
 const v=incident.value,a=current.value
 if(!v||!a)return []
 const out:string[]=[]
 if(allowed('rule.respond',v.rule_id)){
  if(!a.recovered_at){if(!a.ack_at)out.push('ack');if(!a.handler)out.push('claim');out.push('assign','recover')}
  if(a.recovered_at&&!a.closed_at)out.push('close')
  out.push('note')
 }
 if(!v.linked&&allowed('rule.ticket',v.rule_id))out.push('ticket')
 return out
})
function date(s:string){return s?new Date(s).toISOString():undefined}
async function load(n=1){
 failed.value=!await safe(async()=>{
  const filter={...q.value,page:n,from:date(q.value.from),until:date(q.value.until)}
  list.value=await api(root+(isEvent?'incidents':page)+'?'+query(filter))
 })
}
async function detail(){
 const id=route.query.id
 if(!id||!isEvent){dialog.value='';incident.value=undefined;return}
 await safe(async()=>{
  incident.value=undefined
  const result=await api(root+'incidents/'+encodeURIComponent(String(id))+'?'+query({episode_id:route.query.episode}))
  if(id===route.query.id){incident.value=result;dialog.value='detail'}
 })
}
function close(){
 if(incident.value&&dialog.value!=='detail'){dialog.value='detail';return}
 dialog.value='';incident.value=undefined
 if(route.query.id)router.replace({path:route.path})
}
function open(type:string,v:Row={}){dialog.value=type;form.value=v}
function launch(){
 if(page==='sources')open('source',{name:'',provider:'webhook',environment:'测试',group_id:groups.value[0]?.id})
 if(page==='rules')safe(async()=>{
   sources.value=await all(root+'sources')
   open('rule',{name:'',source_id:permitted.value[0]?.id,external_id:'',metric:'',severity:'warning',operator:'gt',duration_seconds:300,threshold:90,recovery:80,unit:'%',escalation_minutes:0,channels:[],recurrence_window_seconds:86400})
  await loadTargets()
 })
}
function selectEvent(kind:string){
 Object.assign(form.value,{metric:kind==='ota'?'ota_timeout':'build_failure',dimension:kind==='ota'?'terminal':'',operator:'event'})
 safe(loadTargets)
}
async function loadTargets(){
 targets.value=[];form.value.target_id='';form.value.channels=[]
 const s=selectedSource.value
 if(!s)return
 const path=({delivery:form.value.metric==='ota_timeout'?'delivery/v1/ota':'delivery/v1/projects',automation:'automation/v1/templates'} as Row)[s.data.provider]||'asset/v1/resources'
 targets.value=(await all('/api/'+path)).filter(t=>t.group_id===s.group_id&&t.state==='active'&&(!t.data.environment||s.data.environment===t.data.environment))
 await getChannels(s.group_id)
}
async function getChannels(group:string){
 channels.value=(await api<{id:string,name:string,healthy:boolean}[]>(root+'channels?group='+group)).filter(v=>v.healthy)
}
function configure(v:Row){safe(async()=>{
 credentials.value=(await api<Row[]>('credentials')).filter(k=>!k.revoked_at&&k.group_id===v.group_id&&['key','token'].includes(k.kind))
 open('configure',{id:v.id,revision:v.revision,method:'bearer',reference:''})
})}
function changeState(v:Row,state:string){
 safe(async()=>{await put(root+'sources/'+v.id,{state,revision:v.revision});await load(list.value.page)},'接入状态已更新')
}
function editRule(v:Row){
 safe(async()=>{await getChannels(v.group_id);open('edit',{id:v.id,state:v.state,revision:v.revision,channels:v.data.channels||[],escalation_minutes:v.data.escalation_minutes,recurrence_window_seconds:v.data.recurrence_window_seconds??86400})})
}
function receipts(id:string){
 safe(async()=>{const data=await api(root+'sources/'+id+'/receipts?page_size=100');open('receipts',{id,items:data.items})})
}
function replay(v:Row){
 safe(async()=>{await post(root+'sources/'+form.value.id+'/receipts/'+v.id);receipts(form.value.id)},'已重新匹配')
}
async function submit(){
 if(busy.value)return
 busy.value=true
 await safe(async()=>{
  const {id,...body}=form.value,key=dialog.value
  if(key==='source'||key==='rule'){
   await post(root+key+'s',body);await sync()
  }else if(key==='configure')await put(root+'sources/'+id,body)
  else if(key==='edit')await put(root+'rules/'+id,body)
  else if(key==='silence')await post(root+'rules/'+id+'/silences',{...body,start:date(body.start),end:date(body.end)})
  else{
   await post(eventPath()+'/actions',{action:key,episode_id:current.value.id,revision:current.value.revision,...body})
   await detail();await load(list.value.page);return
  }
  close();await load();notify('已保存')
 })
 busy.value=false
}
function retry(n:Row){
 safe(async()=>{await post(eventPath()+'/notices/'+n.id+'/retry');await detail()},'已重新排队')
}
function selectState(k:string){q.value.state=k;load()}
watch(()=>route.fullPath,detail)
onMounted(async()=>{await load();await detail()})
</script>
<template>
<PageHeader :title="titles[page]" :description="hints[page]">
 <button @click="load(list.page)"><RefreshCw/>刷新</button>
 <button class="primary" v-if="!isEvent&&groups.length" @click="launch"><Plus/>{{page==='rules'?'引用规则':'新增来源'}}</button>
</PageHeader>
<div class="stack">
 <div v-if="isEvent" class="stats">
  <button v-for="k in ['active','unacknowledged','acknowledged','failed']" :key="k" :class="['card','pad',{chosen:q.state===k}]" @click="selectState(k)"><span>{{states[k]}}</span><b>{{failed?'—':summary[k]??'—'}}</b></button>
 </div>
 <section class="card">
 <form class="toolbar pad" @submit.prevent="load()">
  <div class="input-wrap"><Search/><input v-model="q.q" type="search" :placeholder="isEvent?'按规则、维度或目标 ID 搜索':'搜索名称'"></div>
  <template v-if="isEvent">
   <select v-model="q.state" aria-label="事件状态"><option value="">全部状态</option><option v-for="(v,k) in states" :key="k" :value="k">{{v}}</option></select>
   <select v-model="q.severity" aria-label="级别"><option :value="undefined">全部级别</option><option v-for="(v,k) in levels" :key="k" :value="k">{{v}}</option></select>
   <input placeholder="环境" v-model.trim="q.environment">
   <input v-if="page==='history'" type="datetime-local" aria-label="起始时间" v-model="q.from">
   <input v-if="page==='history'" type="datetime-local" aria-label="截止时间" v-model="q.until">
  </template>
  <button>查询</button>
 </form>
 <Empty v-if="failed" error/><Empty v-else-if="!list.items.length" :title="isEvent?'暂无符合条件的告警':'暂无可见记录'"/>
 <div class="table-wrap" v-else-if="isEvent">
  <table><thead><tr><th>规则与目标</th><th>级别</th><th>状态</th><th>当前值 / 阈值</th><th>次数</th><th>首次触发</th><th>最近触发</th><th>处理人</th></tr></thead>
  <tbody><tr v-for="i in list.items" :key="i.episode.id">
   <td><button class="link" @click="router.push({path:route.path,query:{id:i.id,episode:i.episode.id}})">{{i.name}}</button><small>{{i.environment}} · {{short(i.target)}} {{i.dimension}}</small></td>
   <td><span :class="['tag',i.episode.severity]">{{levels[i.episode.severity]}}</span></td><td>{{states[i.state]}}</td>
   <td>{{i.episode.value??'—'}} / {{i.threshold}} {{i.unit}}</td><td>{{i.episode.count}}</td>
   <td>{{stamp(i.episode.since)}}</td><td>{{stamp(i.episode.last_seen)}}</td><td>{{short(i.episode.handler)}}</td>
  </tr></tbody></table>
 </div>
 <div class="table-wrap" v-else-if="page==='sources'">
  <table><thead><tr><th>来源</th><th>环境</th><th>状态</th><th>认证方式</th><th>最近接收</th><th>待核验</th><th>操作</th></tr></thead>
   <tbody><tr v-for="s in list.items" :key="s.id">
    <td>{{s.name}}<small>{{kinds[s.data.provider]}}</small></td><td>{{s.data.environment}}</td><td>{{modes[s.state]}}</td>
    <td>{{s.data.configured?methods[s.data.auth]:['automation','delivery'].includes(s.data.provider)?'消息服务身份':'未配置'}}</td>
    <td>{{stamp(s.data.stats.last_received)}}</td><td>{{s.data.stats.pending}}</td>
    <td><div class="toolbar" v-if="allowed('source.manage',s.id)">
     <template v-if="['signoz','webhook'].includes(s.data.provider)">
      <button class="icon" title="复制接收地址" @click="copy(locationOrigin+s.data.endpoint)"><Clipboard/></button>
      <button class="link" v-if="s.state!=='active'" @click="configure(s)">认证</button>
     </template>
     <button class="link" @click="receipts(s.id)">记录</button>
     <button class="link" v-if="s.state==='test'" @click="changeState(s,'active')">启用</button>
     <button class="link" v-else @click="changeState(s,'test')">切回测试</button>
     <button class="link" v-if="s.state!=='disabled'" @click="changeState(s,'disabled')">停用</button>
    </div></td>
   </tr></tbody></table>
 </div>
 <div class="table-wrap" v-else><table>
  <thead><tr><th>规则</th><th>类型</th><th>来源规则 ID</th><th>环境与目标</th><th>来源条件</th><th>状态</th><th>操作</th></tr></thead>
  <tbody><tr v-for="v in list.items" :key="v.id"><td>{{v.name}}<small>{{levels[v.data.severity]}}</small></td><td>只接收</td><td>{{v.data.external_id}}</td><td>{{v.data.environment}} · {{short(v.data.target_id)}}</td>
   <td>{{v.data.metric}} {{opts[v.data.operator]}} {{v.data.threshold}}{{v.data.unit}}<small>持续 {{v.data.duration_seconds}} 秒 · 复发窗口 {{v.data.recurrence_window_seconds??86400}} 秒</small></td>
   <td>{{modes[v.state]}}<small v-if="v.data.silences.length">{{v.data.silences.length}} 个静默窗口</small></td>
   <td><div v-if="allowed('rule.manage',v.id)" class="toolbar">
    <button class="icon" title="规则状态与通知" @click="editRule(v)"><Settings/></button>
    <button class="icon" title="静默" @click="open('silence',{id:v.id})"><BellOff/></button>
   </div></td>
  </tr></tbody>
 </table></div>
 <Pager :page="list.page" :total="list.total" :size="list.page_size" @change="load"/>
 </section>
</div>

<Modal v-if="dialog==='detail'&&incident&&current" :title="incident.name" readonly wide @close="close">
 <div class="stack">
  <div class="block-head"><b>AL-{{short(incident.id)}} · {{states[incident.state]}}</b><span class="tag">{{levels[current.severity]}}</span><span class="spacer"/>
   <button type="button" class="icon" aria-label="刷新详情" @click="detail"><RefreshCw/></button></div>
  <p class="notice">{{incident.metric}}　{{current.value??'暂无观测值'}} {{incident.unit}}　·　来源条件 {{opts[incident.operator]}} {{incident.threshold}}{{incident.unit}} 持续 {{incident.duration_seconds}} 秒</p>
  <div class="fields"><span>环境　{{incident.environment}}</span><span>目标　{{short(incident.target)}} {{incident.dimension}}</span>
   <span>首次触发　{{stamp(current.since)}}</span><span>最近触发　{{stamp(current.last_seen)}}</span>
   <span>确认时间　{{stamp(current.ack_at)}}</span><span>恢复时间　{{stamp(current.recovered_at)}}</span>
   <span>累计次数　{{current.count}}</span><span>处理人　{{short(current.handler)}}</span>
   <span>轮次规则版本　V{{current.rule_version??incident.rule_version??1}}</span><span>复发窗口　{{current.recurrence_window_seconds??86400}} 秒</span>
  </div>
  <div class="toolbar"><button type="button" v-for="k in controls" :key="k" @click="open(k)" :class="{primary:k==='claim'}">{{actions[k]}}</button>
   <button v-if="incident.linked&&auth.nav.some(n=>n.module==='itsm')" type="button" @click="router.push({path:'/itsm/tickets',query:{incident_id:incident.id}})">关联工单<ArrowUpRight/></button>
  <button v-if="auth.nav.some(n=>n.module==='aiops')" type="button" @click="router.push({path:'/aiops/assistant',query:{incident:incident.id,episode:current.id}})">只读分析<ArrowUpRight/></button>
  <button v-if="auth.nav.some(n=>n.module==='automation'&&n.path==='autonomy')" type="button" @click="router.push({path:'/automation/autonomy',query:{group:incident.group_id,incident:incident.id,episode:current.id}})">AI 自主处置<ArrowUpRight/></button>
  </div>
  <h2>轮次与处置</h2>
  <div class="toolbar"><button type="button" v-for="e in incident.episodes" :key="e.id" :class="{primary:e.id===current.id}" @click="router.replace({path:route.path,query:{id:incident?.id,episode:e.id}})">{{short(e.id)}} · {{stamp(e.since)}}</button></div>
  <div v-for="s in incident.timeline.filter((v:Row)=>v.episode_id===current.id)" :key="s.event_id" class="block-head">
   <small>{{stamp(s.at)}}</small><b>{{actions[s.action]||s.action}}</b><span>{{s.note}}</span><span class="spacer"/><small>{{short(s.actor)}}</small>
  </div>
  <details><summary>通知记录（{{incident.notifications.length}}）</summary>
   <div v-for="n in incident.notifications" :key="n.id" class="block-head">
    <span>{{n.state}} · {{short(n.recipient)}} · {{n.channel==='inbox'?'站内消息':short(n.channel)}}</span><small>{{notices[n.status]}} · {{n.attempts}} 次</small>
    <button type="button" v-if="allowed('rule.respond',incident.rule_id)&&n.status==='failed'" @click="retry(n)">重试</button>
   </div>
  </details>
 </div>
</Modal>
<Modal v-else-if="dialog==='receipts'" :title="forms.receipts" readonly wide @close="close">
 <div class="stack">
  <p class="notice">仅保留映射字段。触发和恢复需具有相同的目标、规则与起始时间。测试记录不进入正式统计。</p>
  <Empty v-if="!form.items.length" title="尚未收到信号"/>
  <details v-for="v in form.items" :key="v.id">
   <summary>{{stamp(v.received_at)}} · {{modes[v.stage]}} · {{v.kind}} · {{v.reason||'已匹配'}}</summary>
   <pre>{{JSON.stringify(v.fields,null,2)}}</pre><button type="button" v-if="v.reason" @click="replay(v)">按当前映射重放</button>
  </details>
 </div>
</Modal>
<Modal v-else-if="dialog" :title="forms[dialog]||actions[dialog]" :busy="busy" @close="close" @submit="submit">
 <div class="fields" v-if="dialog==='source'">
  <label>来源名称<input required v-model.trim="form.name"></label>
  <label>类型<select v-model="form.provider"><option v-for="(v,k) in kinds" :key="k" :value="k">{{v}}</option></select></label>
  <label>归属组<select v-model="form.group_id"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>环境<input required v-model="form.environment"></label>
  <label>负责人<input v-model="form.owner"></label>
  <label v-if="form.provider==='signoz'">可观测实例 ID<input required v-model="form.instance"></label>
  <p class="notice full">来源默认进入测试状态。为来源分配管理权限后，配置认证和规则。</p>
 </div>
 <div class="stack" v-else-if="dialog==='configure'">
  <label>认证方式<select v-model="form.method"><option v-for="(v,k) in methods" :key="k" :value="k">{{v}}</option></select></label>
  <label>专用凭据<select required v-model="form.reference"><option value="" disabled>从本组托管凭据选择</option><option v-for="c in credentials" :key="c.id" :value="'vault:'+c.id">{{c.name}} · V{{c.version}}</option></select></label>
  <p class="notice">使用长度至少 24 字节的专用密钥或令牌。回调需按单条告警提供 aiops_target_id、aiops_rule_id、aiops_environment 标签和 startsAt，恢复时同时提供 endsAt。</p>
 </div>
 <div v-else-if="dialog==='rule'||dialog==='edit'" class="fields">
  <template v-if="dialog==='rule'">
   <p v-if="!permitted.length" class="warning full">需要处于测试或停用状态的来源，以及同组来源管理和规则创建权限。</p>
   <label>名称<input required v-model="form.name"></label>
   <label>来源<select required v-model="form.source_id" @change="safe(loadTargets)"><option v-for="s in permitted" :key="s.id" :value="s.id">{{s.name}}</option></select></label>
   <label>来源规则 ID<input required v-model="form.external_id" placeholder="稳定规则标识"></label>
   <label v-if="selectedSource?.data.provider==='delivery'">事件类型<select :value="form.metric==='ota_timeout'?'ota':'job'" @change="selectEvent(($event.target as HTMLSelectElement).value)"><option value="job">项目构建异常</option><option value="ota">终端超时</option></select></label>
   <label>目标<select required v-model="form.target_id"><option value="">选择已授权目标</option><option v-for="v in targets" :key="v.id" :value="v.id">{{v.name}} · {{short(v.id)}}</option></select></label>
   <label>指标名<input required v-model="form.metric"></label>
   <label>单位<input v-model="form.unit"></label>
   <label>条件<select v-model="form.operator"><option v-for="(v,k) in opts" :key="k" :value="k">{{v}}</option></select></label>
   <label>阈值<input type="number" step="any" v-model.number="form.threshold"></label>
   <label>持续秒数<input type="number" min="0" max="86400" v-model.number="form.duration_seconds"></label>
   <label>恢复阈值<input type="number" step="any" v-model.number="form.recovery"></label>
   <label>级别<select v-model="form.severity"><option v-for="(v,k) in levels" :key="k" :value="k">{{v}}</option></select></label>
   <label>稳定维度名称（可选）<input v-model="form.dimension" placeholder="例如 mountpoint"></label>
   <p class="notice full">平台只接收来源端判定后推送的告警。阈值、持续秒数和恢复阈值用于展示与事件关联，平台不会据此自行计算或触发告警。</p>
  </template>
  <label v-else>状态<select v-model="form.state"><option value="active">启用</option><option value="disabled">停用</option></select></label>
  <label>未确认升级时间（分钟，0 关闭）<input type="number" min="0" max="1440" v-model.number="form.escalation_minutes"></label>
  <label>复发关联窗口（秒，86400 = 24 小时，0 = 每次恢复后新建）<input required type="number" min="0" max="31622400" step="1" v-model.number="form.recurrence_window_seconds"></label>
  <p class="notice full">间隔小于窗口 W 时沿用原故障事件并新增轮次；达到或超过 W 时新建事件与新轮次。调整窗口只对之后开启的轮次生效，已开启轮次的窗口与规则版本保持固定。</p>
  <CheckList class="full" :items="channels" title="站内通知以外的可用渠道" v-model="form.channels"/>
 </div>
 <div v-else-if="dialog==='silence'" class="fields">
  <label>开始时间<input required type="datetime-local" v-model="form.start"></label>
  <label>结束时间<input required type="datetime-local" v-model="form.end"></label>
  <label class="full">静默原因<input required v-model="form.reason" maxlength="300"></label>
 </div>
 <div v-else class="stack">
  <p class="notice" v-if="dialog==='ticket'">将该业务事件及其轮次提交给工单中心。需要工单中心已配置接收组和核验人。</p>
  <label v-if="dialog==='assign'">处理人<select v-model="form.handler" required><option v-for="u in incident?.operators" :key="u.id" :value="u.id">{{u.name}} · {{short(u.id)}}</option></select></label>
  <label v-if="dialog!=='ticket'">说明<input v-model="form.note" :required="['note','recover'].includes(dialog)" maxlength="800" placeholder="请填写核验依据或处置情况"></label>
 </div>
</Modal>
</template>
<style scoped>
.stats{display:grid;grid-template-columns:repeat(4,1fr);gap:14px}
.stats button{display:flex;align-items:flex-start;flex-direction:column;color:var(--muted);gap:5px}
.stats button.chosen{border-color:var(--primary);background:var(--soft)}.stats b{font-size:26px;color:var(--ink)}
td small{display:block;margin-top:4px}.tag.critical,.tag.error{color:var(--red);background:color-mix(in srgb,var(--red) 10%,var(--paper))}
section .toolbar>input{max-width:190px}summary{cursor:pointer;padding:7px 0;font-weight:500}
.block-head{flex-wrap:wrap;gap:8px}
@media(max-width:800px){.stats{grid-template-columns:repeat(2,1fr)}}
</style>
