<script setup lang="ts">
import {ref,computed,onMounted} from 'vue'
import {RefreshCw,Plus,Save,Trash2,Copy,RotateCcw} from '@lucide/vue'
import {api,post,put,remove,notify,report,ApiError,base,stamp,short,can,copy,type Row} from '../../../api/platformV1'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Modal from '../../../components/platform/Modal.vue'
import Empty from '../../../components/platform/Empty.vue'

type TimeKey='group_wait_seconds'|'group_interval_seconds'|'repeat_interval_seconds'|'resolve_timeout_seconds'
type InhibitForm={key:number,source:string,target:string,equal:string}
type PolicyForm={group_by:string,group_wait_seconds:number|string,group_interval_seconds:number|string,repeat_interval_seconds:number|string,resolve_timeout_seconds:number|string,inhibit_rules:InhibitForm[]}
type SilenceForm={matchers:string,starts_at:string,ends_at:string,comment:string}

const root=base('alert')+'alertmanager'
const silencesUrl=root+'/silences'
const matcherRE=/^\s*([A-Za-z_][A-Za-z0-9_]{0,127})\s*(=~|!~|!=|=)\s*(.*?)\s*$/
const matcherPlaceholder=['alertname = HighCPU','aiops_environment = prod','instance =~ web-[0-9]+'].join('\n')
const timerFields:{key:TimeKey,label:string}[]=[
 {key:'group_wait_seconds',label:'分组等待（group_wait）'},
 {key:'group_interval_seconds',label:'分组间隔（group_interval）'},
 {key:'repeat_interval_seconds',label:'重复通知（repeat_interval）'},
 {key:'resolve_timeout_seconds',label:'恢复超时（resolve_timeout）'}
]
const sourceStates:Row={test:'测试',active:'启用',disabled:'停用'}
const silenceStates:Row={active:'生效中',pending:'待生效',expired:'已过期'}

const canRead=computed(()=>can('alert.alertmanager.read'))
const canConfigure=computed(()=>can('alert.alertmanager.configure'))
const canSilence=computed(()=>can('alert.alertmanager.silence'))
const canView=computed(()=>canRead.value||canConfigure.value||canSilence.value)
const canSilencesView=computed(()=>canRead.value||canSilence.value)

const loaded=ref(false),loading=ref(false),loadError=ref('')
const settings=ref<Row>({}),status=ref<Row>({}),sources=ref<Row[]>([]),duplicates=ref<string[]>([]),warnings=ref<string[]>([])
const form=ref<PolicyForm>(emptyPolicy()),baseline=ref(''),configError=ref('')
const saving=ref(false),applying=ref(false)
const silenceItems=ref<Row[]>([]),silenceTotal=ref(0),silenceLoading=ref(false),silenceError=ref('')
const showSilence=ref(false),creating=ref(false),silenceFormError=ref('')
const silenceForm=ref<SilenceForm>({matchers:'',starts_at:'',ends_at:'',comment:''})
const ending=ref<Row|null>(null),deleting=ref(false)
let ruleSeq=0

const refreshing=computed(()=>loading.value||silenceLoading.value)
const promAddress=computed(()=>{
 const port=String(status.value.public_port??'').trim()
 return port?'http://'+location.hostname+':'+port:''
})
const dirty=computed(()=>baseline.value!==''&&snapshot(form.value)!==baseline.value)

function emptyPolicy():PolicyForm{
 return {group_by:'',group_wait_seconds:30,group_interval_seconds:300,repeat_interval_seconds:14400,resolve_timeout_seconds:300,inhibit_rules:[]}
}
function snapshot(f:PolicyForm){
 return JSON.stringify([
  f.group_by,f.group_wait_seconds,f.group_interval_seconds,f.repeat_interval_seconds,f.resolve_timeout_seconds,
  f.inhibit_rules.map(r=>[r.source,r.target,r.equal])
 ])
}
function splitTags(text:unknown){
 const out:string[]=[]
 for(const part of String(text??'').split(/[,，]/)){
  const v=part.trim()
  if(v&&!out.includes(v))out.push(v)
 }
 return out
}
function matchersToText(list?:Row[]){
 return (list||[]).map((m:Row)=>`${m.name??''} ${m.operator??'='} ${m.value??''}`).join('\n')
}
function silenceMatcherText(m:Row){
 const operator=m.isRegex?(m.isEqual?'=~':'!~'):(m.isEqual?'=':'!=')
 return `${m.name??''} ${operator} ${m.value??''}`
}
function sourceStateClass(state:string){return state==='active'?'ok':state==='test'?'blue':''}
function silenceStateClass(state:string){return state==='active'?'ok':state==='pending'?'warn':''}
function isDuplicate(env?:string){return !!env&&duplicates.value.includes(String(env).trim())}
function routeReason(s:Row){
 if(s.state==='disabled')return '来源已停用'
 if(!String(s.environment??'').trim())return '未设置环境'
 if(isDuplicate(s.environment))return '同环境已有其他来源路由'
 return '未参与路由'
}
function localInput(d:Date){
 const p=(n:number)=>String(n).padStart(2,'0')
 return `${d.getFullYear()}-${p(d.getMonth()+1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`
}

function fillForm(s:Row){
 const rules:InhibitForm[]=(s.inhibit_rules||[]).map((r:Row)=>({
  key:++ruleSeq,
  source:matchersToText(r.source_matchers),
  target:matchersToText(r.target_matchers),
  equal:(r.equal||[]).join(', ')
 }))
 form.value={
  group_by:(s.group_by||[]).join(', '),
  group_wait_seconds:s.group_wait_seconds??30,
  group_interval_seconds:s.group_interval_seconds??300,
  repeat_interval_seconds:s.repeat_interval_seconds??14400,
  resolve_timeout_seconds:s.resolve_timeout_seconds??300,
  inhibit_rules:rules
 }
 baseline.value=snapshot(form.value)
 configError.value=''
}
function applyMain(result:Row,resetForm=false){
 settings.value=result.settings||{}
 status.value=result.status||{}
 sources.value=result.sources||[]
 duplicates.value=result.duplicates||[]
 warnings.value=result.warnings||[]
 if(resetForm)fillForm(settings.value)
}
async function loadMain(resetForm=true,quiet=false){
 loading.value=true
 loadError.value=''
 try{
  const result=await api<Row>(root)
  applyMain(result,resetForm)
  loaded.value=true
  return true
 }catch(error){
  loadError.value=error instanceof ApiError?error.message:'请求未完成，请检查连接后重试'
  if(!quiet)report(error)
  return false
 }finally{
  loading.value=false
 }
}
async function loadSilences(quiet=false){
 if(!canSilencesView.value)return true
 silenceLoading.value=true
 silenceError.value=''
 try{
  const result=await api<Row>(silencesUrl)
  silenceItems.value=result.items||[]
  silenceTotal.value=Number(result.total??silenceItems.value.length)
  return true
 }catch(error){
  silenceError.value=error instanceof ApiError?error.message:'请求未完成，请检查连接后重试'
  if(!quiet)report(error)
  return false
 }finally{
  silenceLoading.value=false
 }
}
async function reloadAll(){
 if(!canView.value||refreshing.value)return
 await loadMain(true)
 if(canSilencesView.value)await loadSilences()
}

function resetForm(){
 if(!canConfigure.value)return
 fillForm(settings.value)
}
function addRule(){
 if(!canConfigure.value||saving.value||applying.value)return
 form.value.inhibit_rules.push({key:++ruleSeq,source:'',target:'',equal:''})
 configError.value=''
}
function removeRule(i:number){
 if(!canConfigure.value||saving.value||applying.value)return
 form.value.inhibit_rules.splice(i,1)
 configError.value=''
}
function parseMatcherLines(text:string){
 const matchers:Row[]=[],errors:string[]=[]
 String(text??'').split(/\r?\n/).forEach((raw,i)=>{
  const line=raw.trim()
  if(!line)return
  const at=`第 ${i+1} 行`
  const m=matcherRE.exec(line)
  if(!m){errors.push(`${at}无法解析，应为“标签 操作符 值”，操作符支持 =、!=、=~、!~`);return}
  const [,name,operator,value]=m
  if(value===''){errors.push(`${at}：匹配值不能为空`);return}
  if(value.startsWith('=')){errors.push(`${at}：匹配符无效，仅支持 =、!=、=~、!~`);return}
  matchers.push({name,operator,value})
 })
 return {matchers,errors}
}
function buildInhibitRules(){
 const rules:Row[]=[],errors:string[]=[]
 form.value.inhibit_rules.forEach((r,i)=>{
  const at=`第 ${i+1} 条抑制规则`
  const source=parseMatcherLines(r.source),target=parseMatcherLines(r.target)
  if(!String(r.source??'').trim())errors.push(`${at}的源告警匹配（source_matchers）至少需要一行`)
  errors.push(...source.errors.map(e=>`${at}（源）：${e}`))
  if(!String(r.target??'').trim())errors.push(`${at}的被抑制告警匹配（target_matchers）至少需要一行`)
  errors.push(...target.errors.map(e=>`${at}（目标）：${e}`))
  rules.push({source_matchers:source.matchers,target_matchers:target.matchers,equal:splitTags(r.equal)})
 })
 return {rules,errors}
}
function buildPayload():Row|null{
 configError.value=''
 const errors:string[]=[]
 const times:Record<TimeKey,number>={group_wait_seconds:30,group_interval_seconds:300,repeat_interval_seconds:14400,resolve_timeout_seconds:300}
 for(const field of timerFields){
  const raw=form.value[field.key] as unknown
  const text=raw==null?'':String(raw).trim()
  const n=Number(text)
  if(text===''||!Number.isFinite(n)||!Number.isInteger(n)||n<0){
   errors.push(`请填写有效的${field.label}，单位为秒，需为非负整数`)
   continue
  }
  times[field.key]=n
 }
 const inhibit=buildInhibitRules()
 errors.push(...inhibit.errors)
 if(errors.length){
  configError.value=errors.join('\n')
  return null
 }
 return {
  revision:Number(settings.value.revision)||0,
  group_by:splitTags(form.value.group_by),
  group_wait_seconds:times.group_wait_seconds,
  group_interval_seconds:times.group_interval_seconds,
  repeat_interval_seconds:times.repeat_interval_seconds,
  resolve_timeout_seconds:times.resolve_timeout_seconds,
  inhibit_rules:inhibit.rules
 }
}
async function save(){
 if(!canConfigure.value||saving.value||applying.value)return
 const payload=buildPayload()
 if(!payload){
  if(configError.value)notify(configError.value.split('\n')[0],'error')
  return
 }
 saving.value=true
 try{
  const saved=await put<Row>(root,payload)
  applyMain(saved,true)
  const reloaded=await loadMain(true,true)
  notify(reloaded?'配置已保存':'配置已保存，但刷新最新状态失败：'+(loadError.value||'请稍后手动刷新'),reloaded?'ok':'error')
 }catch(error){
  if(error instanceof ApiError){
   notify(error.message,'error',error.trace)
   if(error.status===503)await loadMain(true,true)
  }else report(error)
 }finally{
  saving.value=false
 }
}
async function reapply(){
 if(!canConfigure.value||applying.value||saving.value)return
 applying.value=true
 try{
  const wasDirty=dirty.value
  const result=await post<Row>(root+'/apply')
  applyMain(result,!wasDirty)
  notify('配置已重新应用')
 }catch(error){
  report(error)
 }finally{
  applying.value=false
 }
}
function copyAddress(){
 if(promAddress.value)copy(promAddress.value)
}

function openSilence(){
 if(!canSilence.value||creating.value)return
 const now=new Date()
 const start=new Date(now.getFullYear(),now.getMonth(),now.getDate(),now.getHours(),now.getMinutes(),0,0)
 const end=new Date(start.getTime()+3600000)
 silenceForm.value={matchers:'',starts_at:localInput(start),ends_at:localInput(end),comment:''}
 silenceFormError.value=''
 showSilence.value=true
}
function closeSilence(){
 if(creating.value)return
 showSilence.value=false
 silenceFormError.value=''
}
function validateSilence(){
 const errors:string[]=[]
 const text=String(silenceForm.value.matchers??'')
 if(!text.trim())errors.push('请至少填写一行匹配器（每行一个 label op value）')
 const parsed=parseMatcherLines(text)
 errors.push(...parsed.errors)
 for(const m of parsed.matchers){
  if(m.operator==='=~'||m.operator==='!~'){
   try{new RegExp(m.value)}catch{errors.push(`匹配器“${m.name} ${m.operator} ${m.value}”的正则表达式无效`)}
  }
 }
 const startRaw=silenceForm.value.starts_at,endRaw=silenceForm.value.ends_at
 const start=startRaw?new Date(startRaw):null,end=endRaw?new Date(endRaw):null
 const validStart=!!start&&!Number.isNaN(start.getTime())
 const validEnd=!!end&&!Number.isNaN(end.getTime())
 if(!validStart)errors.push('请填写有效的开始时间')
 if(!validEnd)errors.push('请填写有效的结束时间')
 if(validStart&&validEnd&&start&&end){
  if(end.getTime()<=start.getTime())errors.push('结束时间必须晚于开始时间')
  if(end.getTime()<=Date.now())errors.push('结束时间必须晚于当前时间')
 }
 const comment=String(silenceForm.value.comment??'').trim()
 if(!comment)errors.push('请填写静默原因')
 else if(comment.length>300)errors.push('静默原因不能超过 300 个字符')
 return {matchers:parsed.matchers,errors,comment}
}
async function submitSilence(){
 if(creating.value||!canSilence.value)return
 const check=validateSilence()
 if(check.errors.length){silenceFormError.value=check.errors.join('\n');return}
 creating.value=true
 try{
  await post<Row>(silencesUrl,{
   matchers:check.matchers,
   starts_at:new Date(silenceForm.value.starts_at).toISOString(),
   ends_at:new Date(silenceForm.value.ends_at).toISOString(),
   comment:check.comment
  })
  showSilence.value=false
  silenceFormError.value=''
  const reloaded=await loadSilences(true)
  notify(reloaded?'静默已创建':'静默已创建，但刷新列表失败：'+(silenceError.value||'请稍后手动刷新'),reloaded?'ok':'error')
 }catch(error){
  report(error)
 }finally{
  creating.value=false
 }
}
function closeEnd(){
 if(deleting.value)return
 ending.value=null
}
async function confirmEnd(){
 if(!ending.value||deleting.value||!canSilence.value)return
 const id=ending.value.id
 deleting.value=true
 try{
  await remove(silencesUrl+'/'+encodeURIComponent(id))
  ending.value=null
  const reloaded=await loadSilences(true)
  notify(reloaded?'静默已结束':'静默已结束，但刷新列表失败：'+(silenceError.value||'请稍后手动刷新'),reloaded?'ok':'error')
 }catch(error){
  report(error)
  if(error instanceof ApiError&&error.status===404){
   ending.value=null
   await loadSilences(true)
  }
 }finally{
  deleting.value=false
 }
}

onMounted(async()=>{if(canView.value)await reloadAll()})
</script>
<template>
<PageHeader title="Alertmanager 策略" description="内置受管 Alertmanager：分组、抑制降噪、静默与配置热加载统一在平台完成，无需单独编辑 Alertmanager 配置">
 <button type="button" v-if="canView" :disabled="refreshing" @click="reloadAll"><RefreshCw/>刷新</button>
 <button type="button" class="primary" v-if="canConfigure" :disabled="!loaded||refreshing||saving||applying" @click="save"><Save/>{{saving?'保存中…':'保存配置'}}</button>
</PageHeader>
<div v-if="!canView" class="stack">
 <section class="card">
  <Empty title="无权查看 Alertmanager 策略" hint="需要 alert.alertmanager.read、alert.alertmanager.configure 或 alert.alertmanager.silence 权限；请联系管理员授权。"/>
 </section>
</div>
<div v-else class="stack">
 <section v-if="!loaded" class="card">
  <Empty v-if="loading" title="正在加载 Alertmanager 策略…"/>
  <Empty v-else error title="Alertmanager 策略加载失败" :hint="loadError||'请检查服务状态后重试。'">
   <button type="button" @click="reloadAll">重新加载</button>
  </Empty>
 </section>
 <template v-else>
  <section class="card">
   <div class="block-head">
    <div>
     <h2>Alertmanager 运行状态</h2>
     <p>平台生成路由、接收器与抑制配置并热加载到内置 Alertmanager；在下方维护策略即可，无需直接编辑 Alertmanager 配置文件。</p>
    </div>
    <button type="button" v-if="canConfigure" :disabled="applying||saving||loading" @click="reapply"><RotateCcw/>{{applying?'应用中…':'重新应用配置'}}</button>
   </div>
   <div class="pad stack">
    <p v-if="status.error" class="warning" role="alert">{{status.error}}</p>
    <p v-if="settings.apply_error" class="warning" role="alert"><strong>最近一次应用失败：</strong>{{settings.apply_error}}</p>
    <p v-if="status.token_configured===false" class="warning" role="alert"><strong>Alertmanager 接入令牌未初始化。</strong>请先完成令牌初始化并重新应用配置，否则平台无法应用策略，也无法接收 Alertmanager 转发的告警通知。</p>
    <div class="summary">
     <div class="stat"><small>可达性</small><span :class="['tag',status.reachable?'ok':'bad']">{{status.reachable?'可达':'不可达'}}</span></div>
     <div class="stat"><small>版本</small><strong>{{status.version||'—'}}</strong></div>
     <div class="stat"><small>运行时长（uptime）</small><strong>{{status.uptime||'—'}}</strong></div>
     <div class="stat"><small>配置哈希</small><code :title="settings.config_hash||undefined">{{short(settings.config_hash)}}</code></div>
     <div class="stat"><small>已应用时间</small><span>{{stamp(settings.applied_at)}}</span></div>
    </div>
    <div class="write">
     <div>
      <h3>Prometheus 写入地址</h3>
      <p class="muted">Prometheus 的 <code>alerting.alertmanagers</code> 需指向该地址；告警经内置 Alertmanager 分组、抑制与静默后，再回调平台进入 T05。</p>
     </div>
     <div class="address">
      <code>{{promAddress||'—'}}</code>
      <button type="button" class="icon" title="复制 Prometheus 写入地址" aria-label="复制 Prometheus 写入地址" :disabled="!promAddress" @click="copyAddress"><Copy/></button>
     </div>
    </div>
    <p class="notice">Prometheus 告警需携带标签 <code>aiops_environment</code>、<code>aiops_target_id</code>、<code>aiops_rule_id</code>（可选 <code>aiops_dimension</code>），并在 annotations 中提供 <code>value</code>、<code>observed_at</code>，平台才能完成环境归属、目标关联与事件归一。</p>
    <p class="notice">分组/抑制/静默由本页管理，T05 规则仍在告警规则页维护。</p>
   </div>
  </section>

  <section class="card">
   <div class="block-head">
    <div>
     <h2>Alertmanager 来源</h2>
     <p>每个 Alertmanager 来源对应一个接收器；状态为“测试”或“启用”的来源才参与路由，同一环境只为一个来源生成路由。</p>
    </div>
    <router-link class="btn" to="/alert/sources">外部告警接入</router-link>
   </div>
   <div class="pad stack">
    <p v-for="(w,i) in warnings" :key="'warning-'+i" class="warning" role="alert">{{w}}</p>
    <p v-if="duplicates.length" class="warning" role="alert"><strong>来源环境重复：</strong>{{duplicates.join('、')}} 存在多个可路由的 Alertmanager 来源，仅其中一个会生成路由。请合并或停用多余来源，避免漏收或重复通知。</p>
    <Empty v-if="!sources.length" title="尚未配置 Alertmanager 来源" hint="请前往“外部告警接入”新增类型为 Alertmanager 的来源并填写实际环境，保存后返回本页刷新。">
     <router-link class="btn primary" to="/alert/sources">前往外部告警接入</router-link>
    </Empty>
    <div v-else class="table-wrap">
     <table>
      <thead><tr><th>名称</th><th>环境</th><th>状态</th><th>接收器</th><th>是否已路由</th></tr></thead>
      <tbody>
       <tr v-for="s in sources" :key="s.id">
        <td><strong>{{s.name}}</strong><small>{{short(s.id)}}</small></td>
        <td>{{s.environment||'—'}}<span v-if="isDuplicate(s.environment)" class="tag warn dup">环境重复</span></td>
        <td><span :class="['tag',sourceStateClass(s.state)]">{{sourceStates[s.state]||s.state}}</span></td>
        <td class="receiver"><code>{{s.receiver||'—'}}</code></td>
        <td><span :class="['tag',s.route_active?'ok':'']">{{s.route_active?'已路由':'未路由'}}</span><small v-if="!s.route_active">{{routeReason(s)}}</small></td>
       </tr>
      </tbody>
     </table>
    </div>
   </div>
  </section>

  <section class="card">
   <div class="block-head">
    <div>
     <h2 class="inline">分组与降噪配置 <span class="tag">配置版本 V{{settings.revision}}</span><span v-if="dirty" class="tag warn">有未保存修改</span></h2>
     <p>修改后点击页首「保存配置」，保存会校验并立即热加载到内置 Alertmanager。{{canConfigure?'':'当前账号没有配置权限（alert.alertmanager.configure），仅可查看。'}}</p>
    </div>
    <button type="button" v-if="canConfigure&&dirty" :disabled="saving||applying||loading" @click="resetForm">撤销修改</button>
   </div>
   <div class="pad stack">
    <p v-if="configError" class="warning config-error" role="alert">{{configError}}</p>
    <div class="fields">
     <label class="full">分组标签（group_by）
      <input v-model="form.group_by" :disabled="!canConfigure" placeholder="alertname, aiops_environment, aiops_target_id" spellcheck="false" autocomplete="off">
      <small>多个标签用英文逗号分隔；留空表示全部告警聚合为同一分组（不按标签分组）。</small>
     </label>
    </div>
    <div class="times">
     <label>分组等待（group_wait）
      <span class="unit"><input type="number" min="0" step="1" inputmode="numeric" v-model.number="form.group_wait_seconds" :disabled="!canConfigure"><i>秒</i></span>
      <small>告警首次进入分组后的等待时间，用于合并同组后续告警；默认 30 秒。</small>
     </label>
     <label>分组间隔（group_interval）
      <span class="unit"><input type="number" min="0" step="1" inputmode="numeric" v-model.number="form.group_interval_seconds" :disabled="!canConfigure"><i>秒</i></span>
      <small>同一分组再次发送通知的最小间隔；默认 300 秒。</small>
     </label>
     <label>重复通知（repeat_interval）
      <span class="unit"><input type="number" min="0" step="1" inputmode="numeric" v-model.number="form.repeat_interval_seconds" :disabled="!canConfigure"><i>秒</i></span>
      <small>告警未恢复时的重复通知间隔；默认 14400 秒。</small>
     </label>
     <label>恢复超时（resolve_timeout）
      <span class="unit"><input type="number" min="0" step="1" inputmode="numeric" v-model.number="form.resolve_timeout_seconds" :disabled="!canConfigure"><i>秒</i></span>
      <small>告警源不再发送恢复信号时，判定恢复的等待时间；默认 300 秒。</small>
     </label>
    </div>
    <div class="rules">
     <div class="rules-head">
      <div>
       <h3>抑制规则（inhibit_rules）</h3>
       <p class="muted">源告警匹配命中后，若与被抑制告警在“相同标签”上的值一致，则抑制被抑制告警的通知。每条规则至少填写一行源告警匹配与一行被抑制告警匹配；抑制规则列表可以为空。</p>
      </div>
      <button type="button" v-if="canConfigure" :disabled="saving||applying||loading" @click="addRule"><Plus/>添加抑制规则</button>
     </div>
     <p v-if="!form.inhibit_rules.length" class="notice">当前没有抑制规则。列表允许为空，直接保存即可。</p>
     <div v-for="(r,i) in form.inhibit_rules" :key="r.key" class="rule">
      <div class="rule-head">
       <b>抑制规则 {{i+1}}</b>
       <span v-if="!canConfigure" class="tag">只读</span>
       <span class="spacer"/>
       <button type="button" v-if="canConfigure" class="icon" :disabled="saving||applying||loading" title="删除抑制规则" aria-label="删除抑制规则" @click="removeRule(i)"><Trash2/></button>
      </div>
      <div class="fields">
       <label>源告警匹配（source_matchers）
        <textarea v-model="r.source" rows="3" :disabled="!canConfigure" spellcheck="false" :placeholder="matcherPlaceholder"></textarea>
        <small>每行一个 <code>label op value</code>，op 支持 =、!=、=~、!~；value 为操作符后的全部内容，可含空格。例如 <code>aiops_environment = prod</code>（prod 仅为示例，请按实际环境填写）。</small>
       </label>
       <label>被抑制告警匹配（target_matchers）
        <textarea v-model="r.target" rows="3" :disabled="!canConfigure" spellcheck="false" :placeholder="matcherPlaceholder"></textarea>
        <small>每行一个 <code>label op value</code>，op 支持 =、!=、=~、!~；值可含空格，按原样匹配。</small>
       </label>
       <label class="full">相同标签（equal）
        <input v-model="r.equal" :disabled="!canConfigure" placeholder="aiops_environment, aiops_target_id" spellcheck="false" autocomplete="off">
        <small>源告警与被抑制告警在这些标签上的值相同时才触发抑制；多个标签用逗号分隔，可留空。</small>
       </label>
      </div>
     </div>
    </div>
   </div>
  </section>

  <section v-if="canSilencesView" class="card">
   <div class="block-head">
    <div>
     <h2 class="inline">静默管理 <span class="tag">共 {{silenceTotal}} 条</span><span v-if="!canSilence" class="tag">只读</span></h2>
     <p>静默保存在 Alertmanager 中，直接作用于通知；生效中与待生效的静默可以在此创建或结束。</p>
    </div>
    <button type="button" class="primary" v-if="canSilence" :disabled="silenceLoading||creating||deleting" @click="openSilence"><Plus/>新建静默</button>
   </div>
   <div class="pad stack">
    <p class="notice">Alertmanager 静默会阻止通知到达 T05；T05 规则内的限时静默仅在平台内静音通知，两者作用不同。计划内维护窗口建议使用 Alertmanager 静默；只需在平台内限时静音通知时使用规则静默。</p>
    <p v-if="silenceError&&silenceItems.length" class="warning" role="alert">静默列表刷新失败：{{silenceError}} <button type="button" class="link" @click="loadSilences()">重试</button></p>
    <Empty v-if="silenceLoading&&!silenceItems.length" title="正在加载静默…"/>
    <Empty v-else-if="silenceError&&!silenceItems.length" error title="静默列表加载失败" :hint="silenceError">
     <button type="button" @click="loadSilences()">重新加载</button>
    </Empty>
    <Empty v-else-if="!silenceItems.length" title="暂无静默" :hint="canSilence?'点击“新建静默”，按匹配器在指定时间窗口内暂停通知。':'当前没有生效中或待生效的静默。'"/>
    <div v-else class="table-wrap">
     <table>
      <thead><tr><th>匹配器</th><th>状态</th><th>开始时间</th><th>结束时间</th><th>原因</th><th>创建人</th><th>操作</th></tr></thead>
      <tbody>
       <tr v-for="v in silenceItems" :key="v.id">
        <td><div class="matchers"><code v-for="(m,mi) in (v.matchers||[])" :key="mi">{{silenceMatcherText(m)}}</code></div></td>
        <td><span :class="['tag',silenceStateClass(v.state)]">{{silenceStates[v.state]||v.state}}</span></td>
        <td>{{stamp(v.startsAt)}}</td>
        <td>{{stamp(v.endsAt)}}</td>
        <td class="comment">{{v.comment}}</td>
        <td><span :title="v.createdBy||undefined">{{short(v.createdBy)}}</span></td>
        <td><button type="button" v-if="canSilence&&(v.state==='active'||v.state==='pending')" class="link red" @click="ending=v">结束静默</button><span v-else class="muted">—</span></td>
       </tr>
      </tbody>
     </table>
    </div>
   </div>
  </section>
 </template>
</div>

<Modal v-if="showSilence" title="新建静默" :busy="creating" @close="closeSilence" @submit="submitSilence">
 <div class="stack">
  <p v-if="silenceFormError" class="warning silence-error" role="alert">{{silenceFormError}}</p>
  <label>匹配器（每行一个）
   <textarea v-model="silenceForm.matchers" rows="4" spellcheck="false" :placeholder="matcherPlaceholder"></textarea>
   <small>每行一个 <code>label op value</code>，支持 =、!=、=~、!~；也可写成 <code>label=value</code>（按 = 解析）。操作符后的全部内容为匹配值，可含空格与正则（例如 <code>instance =~ web-[0-9]+</code>）；<code>prod</code> 仅为示例环境。</small>
  </label>
  <div class="fields">
   <label>开始时间<input type="datetime-local" v-model="silenceForm.starts_at"></label>
   <label>结束时间<input type="datetime-local" v-model="silenceForm.ends_at"></label>
  </div>
  <p class="muted">开始时间默认为当前时间；结束时间必须晚于当前时间和开始时间。</p>
  <label>静默原因（comment）<textarea v-model="silenceForm.comment" rows="3" maxlength="300" placeholder="说明为什么静默，例如：计划内变更窗口"></textarea><small>必填，最多 300 个字符。{{silenceForm.comment.length}}/300</small></label>
  <p class="notice">Alertmanager 静默会阻止通知到达 T05；T05 规则内的限时静默仅在平台内静音通知，两者作用不同。</p>
 </div>
</Modal>
<Modal v-if="ending" title="结束静默" :busy="deleting" confirm="确认结束" @close="closeEnd" @submit="confirmEnd">
 <div class="stack">
  <p>确定结束以下 Alertmanager 静默吗？结束后匹配该静默的告警将恢复通知，操作不可撤销。</p>
  <div class="matchers"><code v-for="(m,mi) in (ending?.matchers||[])" :key="mi">{{silenceMatcherText(m)}}</code></div>
  <div class="fields">
   <span>状态　{{silenceStates[ending?.state]||ending?.state}}</span>
   <span>结束时间　{{stamp(ending?.endsAt)}}</span>
   <span class="full">原因　{{ending?.comment}}</span>
  </div>
 </div>
</Modal>
</template>
<style scoped>
.stack>.warning{margin:0}
.config-error,.silence-error{white-space:pre-line}
h2.inline{flex-wrap:wrap}
.summary{display:grid;grid-template-columns:repeat(auto-fit,minmax(150px,1fr));gap:12px}
.stat{display:flex;flex-direction:column;align-items:flex-start;gap:5px;background:var(--tint);border:1px solid var(--edge);border-radius:9px;padding:11px 13px;min-width:0}
.stat small{font-size:12px}
.stat strong,.stat>span:not(.tag),.stat code{font-size:15px;font-weight:600;color:var(--ink);overflow-wrap:anywhere}
.stat code{font-weight:500}
.write{display:flex;align-items:center;justify-content:space-between;gap:14px;flex-wrap:wrap;padding:14px 16px;border:1px dashed var(--edge);border-radius:9px;background:var(--tint)}
.write h3{margin-bottom:4px}
.write p{font-size:13px;line-height:1.7}
.address{display:flex;align-items:center;gap:6px;min-width:0;background:var(--paper);border:1px solid var(--edge);border-radius:8px;padding:5px 8px 5px 12px}
.address code{font-size:14px;font-weight:500;color:var(--ink);white-space:normal;overflow-wrap:anywhere;min-width:0}
.times{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:14px}
.unit{position:relative;display:block}
.unit input{padding-right:40px}
.unit i{position:absolute;right:11px;top:50%;transform:translateY(-50%);font-style:normal;font-size:12px;color:var(--muted);pointer-events:none}
.rules{display:grid;gap:12px;min-width:0}
.rules-head{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}
.rules-head p{margin-top:4px}
.rule{border:1px solid var(--edge);border-radius:10px;padding:15px 16px;background:var(--tint);display:grid;gap:12px;min-width:0}
.rule-head{display:flex;align-items:center;gap:8px}
.rule textarea{min-height:88px}
.rule-head button.icon:hover{color:var(--red)}
.dup{margin-left:6px}
td.receiver{white-space:normal;max-width:280px;overflow-wrap:anywhere}
td.comment{white-space:normal;overflow-wrap:anywhere;min-width:160px;max-width:320px;line-height:1.65}
.matchers{display:flex;flex-direction:column;align-items:flex-start;gap:4px;white-space:normal;min-width:170px;max-width:340px}
.matchers code{display:inline-block;max-width:100%;padding:2px 6px;border:1px solid var(--edge);border-radius:5px;background:var(--tint);font-size:12px;color:var(--text);overflow-wrap:anywhere}
@media(max-width:1100px){.times{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:720px){.times{grid-template-columns:1fr}}
</style>
