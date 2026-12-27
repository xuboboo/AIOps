<script setup lang="ts">
import {computed,nextTick,onMounted,onUnmounted,ref,watch} from 'vue'
import {useRoute} from 'vue-router'
import {RefreshCw,Plus,Sparkles,ChevronUp,ChevronDown,Search,ShieldCheck,Pause,Pencil,Info,ArrowRight,History,Wrench} from '@lucide/vue'
import {all,api,auth,base,can,createGroups,notify,post,put,query,report,safe,short,stamp,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Pager from '../../../components/platform/Pager.vue'
import Empty from '../../../components/platform/Empty.vue'
import CheckList from '../../../components/platform/CheckList.vue'

const route=useRoute(),root=base('automation')+'autonomy/'
const description='告警触发 → 已武装策略匹配 → 短期机器授权派生一次性作业 → 白名单动作执行 + 自动验证；默认需双人（创建人≠武装人）且授权 5 分钟～24 小时到期自动失效；所有执行进入既有审批、调度、审计、占用体系。'

const policyStates:Row={pending:'待武装',armed:'已武装',paused:'已暂停',expired:'已过期'}
const policyStateClass:Row={pending:'warn',armed:'ok',paused:'warn',expired:''}
const runStates:Row={dispatching:'待派发',running:'执行中',succeeded:'成功',failed:'失败',unknown:'待核验'}
const runStateClass:Row={dispatching:'warn',running:'blue',succeeded:'ok',failed:'bad',unknown:'warn'}
const diagnosisStatus:Row={baseline:'规则分析',insufficient:'证据不足',degraded:'已降级'}
const diagnosisClass:Row={baseline:'blue',insufficient:'warn',degraded:'warn'}
const stageLabels:Row={dispatching:'待派发',action:'执行白名单动作与后置验证',complete:'完成',failed:'失败',unknown:'待核验'}
const jobStates:Row={draft:'草稿',disabled:'停用',active:'已启用',pending:'待审批',accepted:'已通过',rejected:'已驳回',expired:'已过期',queued:'等待调度',waiting:'排队中',running:'执行中',cancelling:'取消中',cancelled:'已取消',succeeded:'成功',failed:'失败',partial:'部分完成',denied:'已拦截',timeout:'超时',unknown:'待核验',skipped:'未执行'}
const jobReasons:Row={connection:'网络连接失败',host_identity:'主机身份不匹配',account:'受限账号认证失败',authorization:'执行授权已失效',authorization_or_node:'授权、目标范围或节点状态已变化',approval:'审批失效',policy:'策略拦截',check_failed:'检查未通过',invalid_result:'输出不符合约定',stopped:'已停止后续步骤',lost_result:'未收到结果，需人工复核',unknown:'远端结果待核验',timeout:'步骤超时，需核实远端结果'}
const checkLabels:Row={health:'健康响应',uptime:'运行时长',space:'系统盘使用率'}
const engineLabels:Row={'go-ssh':'Go SSH','ansible-runner-v1':'Ansible Runner v1'}
const kindLabels:Row={metric:'指标',alert:'告警轮次',job:'作业报告',build:'构建记录',document:'操作文档'}
const phaseLabels:Row={dispatch:'调度',pull:'拉取代码',validate:'校验输入',dependencies:'核对依赖',compile:'编译',test:'测试',image:'构建镜像',archive:'归档',wait:'等待',inspection:'例行巡检',diagnosis:'故障排查',verification:'变更后验证'}
const evidenceStateLabels:Row={succeeded:'成功',failed:'失败',denied:'已拦截',timeout:'超时',unknown:'结果待核验',partial:'部分完成'}
const directionLabels:Row={high:'偏高',low:'偏低',within:'正常范围',unknown:'未知'}
const methodLabels:Row={mad:'中位数绝对偏差',threshold:'配置阈值',insufficient:'缺少可用基线'}
const severityOptions=['info','warning','error','critical']
const EDITABLE_STATES=['pending','paused','expired']
const ARMABLE_STATES=['pending','paused']
const MATCH_ID_RE=/^[a-zA-Z0-9_./:-]{1,96}$/

function qstr(value:unknown){return Array.isArray(value)?String(value[0]??''):(value==null?'':String(value))}
function errorText(error:unknown){return error instanceof Error?error.message:'请求未完成，请检查连接后重试'}
function isInt(value:unknown):value is number{return typeof value==='number'&&Number.isInteger(value)}
function uniqGroups(...lists:Row[][]){
 const seen=new Set<string>(),out:Row[]=[]
 for(const list of lists)for(const g of list||[]){if(g?.id&&!seen.has(g.id)){seen.add(g.id);out.push(g)}}
 return out
}
const remediateGroups=computed(()=>createGroups('automation.group.remediate'))
const armGroups=computed(()=>createGroups('automation.group.arm'))
const jobGroups=computed(()=>createGroups('automation.group.jobs'))
const groups=computed(()=>uniqGroups(remediateGroups.value,armGroups.value,jobGroups.value))
const canAnalyze=computed(()=>can('aiops.group.analyze'))
const canViewRuns=computed(()=>jobGroups.value.length>0)
function groupName(id?:string){return groups.value.find(g=>g.id===id)?.name||short(id)}

function duration(seconds:unknown){
 if(seconds==null||seconds==='')return '—'
 const n=Number(seconds)
 if(!Number.isFinite(n)||n<0)return '—'
 if(n===0)return '0 秒'
 if(n%3600===0&&n>=3600)return `${n/3600} 小时`
 if(n>=3600)return `${Math.floor(n/3600)} 小时 ${Math.round((n%3600)/60)} 分钟`
 if(n%60===0&&n>=60)return `${n/60} 分钟`
 if(n>=60)return `${Math.floor(n/60)} 分 ${n%60} 秒`
 return `${Math.round(n)} 秒`
}
function fmtValue(value:unknown){
 if(value==null||value==='')return '—'
 const n=Number(value)
 if(!Number.isFinite(n))return String(value)
 return Number.isInteger(n)?String(n):String(Number(n.toFixed(3)))
}
function valueText(value:unknown){return fmtValue(value)}
function actionText(action?:Row|null){
 if(!action)return ''
 const kind=String(action.kind||''),service=String(action.service||'')
 return service?`${kind}: ${service}`:kind
}
function actionTextList(actions:unknown){
 const list=Array.isArray(actions)?actions:[]
 const text=list.map(a=>actionText(a as Row)).filter(Boolean).join('、')
 return text||'—'
}
function checkText(checks:unknown){
 const list=Array.isArray(checks)?checks:[]
 const text=list.map(c=>checkLabels[String(c)]||String(c)).filter(Boolean).join(' → ')
 return text||'—'
}
function engineLabel(engine?:string){return engine?engineLabels[engine]||engine:'—'}
function matchSummary(p:Row){
 return `环境 ${p.match_environment||'任意'} · 规则 ${p.match_rule||'任意'} · 指标 ${p.match_metric||'任意'} · 级别 ${p.match_severity||'任意'}`
}
function targetList(targets:unknown):Row[]{return Array.isArray(targets)?targets as Row[]:[]}
function targetSummary(targets:unknown,max=2){
 const list=targetList(targets)
 if(!list.length)return '—'
 const head=list.slice(0,max).map(t=>short(t?.server_id)).join('、')
 return list.length>max?`${head} 等 ${list.length} 台`:head
}
function targetTitle(targets:unknown){
 return targetList(targets).map(t=>`${t?.server_id||''} / ${t?.account_id||''}`).join('\n')
}
function asList(value:unknown):string[]{
 if(Array.isArray(value))return value.map(v=>typeof v==='string'?v:(v==null?'':(typeof v==='object'?JSON.stringify(v):String(v)))).filter(Boolean)
 if(value==null||value==='')return []
 return [String(value)]
}
function listText(value:unknown,fallback='暂无'){const list=asList(value);return list.length?list.join('、'):fallback}

const now=ref(Date.now())
function remainingExpired(p:Row){
 const end=Date.parse(p.expires_at||'')
 return Number.isFinite(end)&&end<=now.value
}
function remainingText(p:Row){
 const end=Date.parse(p.expires_at||'')
 if(!Number.isFinite(end))return '到期时间未知'
 const left=end-now.value
 if(left<=0)return '已过期'
 const total=Math.floor(left/1000),h=Math.floor(total/3600),m=Math.floor((total%3600)/60),s=total%60
 return `剩余 ${String(h).padStart(2,'0')}:${String(m).padStart(2,'0')}:${String(s).padStart(2,'0')}`
}
function runDuration(r:Row){
 if(!r.ended_at)return '进行中'
 const ms=Date.parse(r.ended_at)-Date.parse(r.created_at)
 if(!Number.isFinite(ms)||ms<0)return '—'
 if(ms<1000)return `${Math.round(ms)} ms`
 if(ms<60000)return `${(ms/1000).toFixed(1)} 秒`
 const minutes=Math.floor(ms/60000),seconds=Math.round((ms%60000)/1000)
 if(seconds===60)return `${minutes+1} 分`
 return `${minutes} 分 ${seconds} 秒`
}
function actorText(actor?:string){return !actor?'系统':actor==='automation'?'自动化':short(actor)}

// ---------------------------------------------------------------- lists ----
const refreshing=ref(false),pausing=ref('')
const policyGroup=ref(''),policyState=ref(''),policyQ=ref('')
const policies=ref<Row>({items:[],total:0,page:1,page_size:10})
const policyLoading=ref(false),policyReady=ref(false),policyError=ref('')
let policySeq=0

async function loadPolicies(n=1,quiet=false){
 if(!groups.value.length){policies.value={items:[],total:0,page:1,page_size:10};policyError.value='';policyReady.value=true;return}
 const seq=++policySeq
 if(!quiet)policyLoading.value=true
 try{
  const out=await api<Row>(root+'policies?'+query({group:policyGroup.value,state:policyState.value,q:policyQ.value,page:n,page_size:10}))
  if(seq!==policySeq)return
  policies.value=out
  policyError.value=''
 }catch(error){
  if(seq!==policySeq)return
  if(!quiet){policyError.value=errorText(error);report(error)}
 }finally{
  if(seq===policySeq){policyLoading.value=false;policyReady.value=true}
 }
}

const runGroup=ref(''),runState=ref(''),runQ=ref(''),runPolicy=ref(''),runPolicyName=ref('')
const runs=ref<Row>({items:[],total:0,page:1,page_size:10})
const runLoading=ref(false),runsReady=ref(false),runError=ref('')
const runViewBusy=ref(''),runDetail=ref<Row|null>(null),runPlans=ref<Row>({})
const runsSection=ref<HTMLElement|null>(null)
let runSeq=0,runDetailSeq=0

async function loadRuns(n=1,quiet=false){
 if(!canViewRuns.value){runs.value={items:[],total:0,page:1,page_size:10};runError.value='';runsReady.value=true;return}
 const seq=++runSeq
 if(!quiet)runLoading.value=true
 try{
  const out=await api<Row>(root+'runs?'+query({group:runGroup.value,policy:runPolicy.value,state:runState.value,q:runQ.value,page:n,page_size:10}))
  if(seq!==runSeq)return
  runs.value=out
  runError.value=''
 }catch(error){
  if(seq!==runSeq)return
  if(!quiet){runError.value=errorText(error);report(error)}
 }finally{
  if(seq===runSeq){runLoading.value=false;runsReady.value=true}
 }
}

const runPolicyOptions=computed<{id:string,name:string}[]>(()=>{
 const map=new Map<string,string>()
 for(const p of policies.value.items)if(p.id)map.set(p.id,p.name||p.id)
 for(const r of runs.value.items)if(r.policy_id)map.set(r.policy_id,r.policy_name||map.get(r.policy_id)||r.policy_id)
 if(runPolicy.value)map.set(runPolicy.value,map.get(runPolicy.value)||runPolicyName.value||runPolicy.value)
 return [...map.entries()].map(([id,name])=>({id,name})).sort((a,b)=>a.name.localeCompare(b.name,'zh-CN'))
})

function changeRunGroup(){
 runPolicy.value=''
 runPolicyName.value=''
 void loadRuns(1)
}

const emptyPolicyHint=computed(()=>{
 if(policyGroup.value||policyState.value||policyQ.value)return '当前筛选条件下没有策略；可调整组、状态或关键词后重新查询。'
 if(remediateGroups.value.length)return '新建策略后需由另一名具有 automation.group.arm 权限的成员武装，才会在匹配告警时自动派生一次性作业。'
 return '当前账号仅可查看；创建和编辑策略需要 automation.group.remediate 组权限。'
})

const diagnosis=computed<Row|null>(()=>advice.value?.available&&advice.value?.diagnosis?advice.value.diagnosis as Row:null)
const causes=computed<Row[]>(()=>diagnosis.value&&Array.isArray(diagnosis.value.causes)?diagnosis.value.causes as Row[]:[])
const evidence=computed<Row[]>(()=>diagnosis.value&&Array.isArray(diagnosis.value.evidence)?diagnosis.value.evidence as Row[]:[])
const gaps=computed<string[]>(()=>asList(diagnosis.value?.gaps))
const runbooks=computed<Row[]>(()=>advice.value&&Array.isArray(advice.value.runbooks)?advice.value.runbooks as Row[]:[])

const adviceOpen=ref(false),adviceBusy=ref(false)
const adviceIncident=ref(''),adviceEpisode=ref(''),adviceGroup=ref(''),adviceMinutes=ref(60)
const advice=ref<Row|null>(null),adviceError=ref(''),adviceFetchedGroup=ref('')
let adviceSeq=0

const adviceGroupId=computed(()=>String(diagnosis.value?.group_id||adviceFetchedGroup.value||''))
const canBuildFromAdvice=computed(()=>!!adviceGroupId.value&&remediateGroups.value.some(g=>g.id===adviceGroupId.value))
const adviceGroupOptions=computed<Row[]>(()=>{
 const list=groups.value.slice()
 if(adviceGroup.value&&!list.some(g=>g.id===adviceGroup.value))list.unshift({id:adviceGroup.value,name:'告警所属组（当前无权限）'})
 return list
})

async function loadAdvice(){
 if(adviceBusy.value)return
 adviceError.value=''
 const gid=adviceGroup.value,incident=adviceIncident.value.trim(),episode=adviceEpisode.value.trim()
 const clear=()=>{advice.value=null;adviceFetchedGroup.value=''}
 if(!gid){clear();adviceError.value='请选择工作组后再获取 AI 建议。';return}
 if(!groups.value.some(g=>g.id===gid)){clear();adviceError.value='当前账号没有该组的自主处置权限，无法获取该组建议；请选择有权限的工作组。';return}
 if(!incident||!episode){clear();adviceError.value='请填写故障编号与告警轮次后再获取 AI 建议。';return}
 const seq=++adviceSeq
 adviceBusy.value=true
 try{
  const out=await api<Row>(root+'advice?'+query({group_id:gid,incident_id:incident,episode_id:episode,minutes:adviceMinutes.value}))
  if(seq!==adviceSeq)return
  adviceFetchedGroup.value=gid
  advice.value=out
 }catch(error){
  if(seq!==adviceSeq)return
  clear()
  adviceError.value=errorText(error)
  report(error)
 }finally{
  if(seq===adviceSeq)adviceBusy.value=false
 }
}

async function refreshAll(){
 if(refreshing.value)return
 refreshing.value=true
 try{
  const tasks:Promise<unknown>[]=[loadPolicies(policies.value.page||1)]
  if(canViewRuns.value)tasks.push(loadRuns(runs.value.page||1))
  if(canAnalyze.value&&adviceOpen.value&&(advice.value||adviceError.value))tasks.push(loadAdvice())
  await Promise.all(tasks)
 }finally{refreshing.value=false}
}
async function refreshAfterMutation(){
 const tasks:Promise<unknown>[]=[loadPolicies(policies.value.page||1)]
 if(canViewRuns.value)tasks.push(loadRuns(runs.value.page||1,true))
 await Promise.all(tasks)
}

// ------------------------------------------------------------ permissions ---
function canEditPolicy(p:Row){return EDITABLE_STATES.includes(p.state)&&can('automation.group.remediate',p.group_id)}
function canArmPolicy(p:Row){return ARMABLE_STATES.includes(p.state)&&!!auth.user?.id&&auth.user.id!==p.creator&&can('automation.group.arm',p.group_id)}
function canPausePolicy(p:Row){return p.state==='armed'&&(can('automation.group.remediate',p.group_id)||can('automation.group.arm',p.group_id))}
function canViewPolicyRuns(p:Row){return can('automation.group.jobs',p.group_id)}

async function viewPolicyRuns(p:Row){
 if(!canViewPolicyRuns(p))return
 runGroup.value=p.group_id
 runState.value=''
 runQ.value=''
 runPolicy.value=p.id
 runPolicyName.value=p.name||p.id
 await loadRuns(1)
 await nextTick()
 runsSection.value?.scrollIntoView({behavior:'smooth',block:'start'})
}

async function pausePolicy(p:Row){
 if(pausing.value||!canPausePolicy(p))return
 if(!confirm(`确定暂停策略“${p.name}”？\n暂停后告警将不再自动触发处置，未使用的长期机器授权会被撤销；再次启用需重新武装。`))return
 pausing.value=p.id
 const ok=await safe(async()=>{await post(root+'policies/'+encodeURIComponent(p.id)+'/pause',{revision:p.revision})},'策略已暂停，机器授权已失效')
 pausing.value=''
 if(ok)await refreshAfterMutation()
 else await loadPolicies(policies.value.page||1,true)
}

// ------------------------------------------------------------ arm modal -----
const armTarget=ref<Row|null>(null),armSeconds=ref(3600),arming=ref(false),armError=ref('')
const armExpiry=computed(()=>{
 const sec=Number(armSeconds.value)
 if(!Number.isFinite(sec)||sec<=0)return '—'
 return stamp(new Date(now.value+sec*1000).toISOString())
})
watch(armSeconds,()=>{armError.value=''})
function openArm(p:Row){
 if(!canArmPolicy(p)){
  if(p.creator===auth.user?.id)notify('武装人必须不同于创建人（需要第二人武装）','error')
  return
 }
 armError.value=''
 armSeconds.value=Number(p.arm_seconds)||3600
 armTarget.value={...p}
}
function closeArm(){
 if(arming.value)return
 armTarget.value=null
 armError.value=''
}
async function submitArm(){
 const p=armTarget.value
 if(!p||arming.value)return
 armError.value=''
 if(p.creator===auth.user?.id){armError.value='武装人不能是策略创建人（需要第二人武装）。';return}
 if(!can('automation.group.arm',p.group_id)){armError.value='当前账号没有该组的武装权限（automation.group.arm）。';return}
 if(!ARMABLE_STATES.includes(p.state)){armError.value='仅待武装或已暂停的策略可以武装，请刷新后重试。';return}
 const seconds=Number(armSeconds.value)
 if(!isInt(armSeconds.value)||seconds<300||seconds>86400){armError.value='武装时长须为 300–86400 秒之间的整数（5 分钟～24 小时）。';return}
 arming.value=true
 const ok=await safe(async()=>{await post(root+'policies/'+encodeURIComponent(p.id)+'/arm',{revision:p.revision,arm_seconds:seconds})},'策略已武装，授权到期前匹配告警将自动派生一次性作业')
 arming.value=false
 if(ok){
  closeArm()
  await refreshAfterMutation()
  return
 }
 // 保留模态展示后端消息；若策略已变化或不再可武装，刷新为最新状态或收起
 await loadPolicies(policies.value.page||1,true)
 const fresh=policies.value.items.find((x:Row)=>x.id===p.id)
 armTarget.value=fresh&&canArmPolicy(fresh)?fresh:null
}

// ----------------------------------------------------------- run detail -----
const detailSnapshot=computed<Row>(()=>runDetail.value?.alert_snapshot&&typeof runDetail.value.alert_snapshot==='object'?runDetail.value.alert_snapshot as Row:{})
const detailPlan=computed<Row>(()=>runDetail.value?.plan_summary&&typeof runDetail.value.plan_summary==='object'?runDetail.value.plan_summary as Row:{})
const detailPolicy=computed<Row>(()=>runDetail.value?.policy&&typeof runDetail.value.policy==='object'?runDetail.value.policy as Row:{})

async function openRun(id:string){
 if(!id)return
 const seq=++runDetailSeq
 runViewBusy.value=id
 await safe(async()=>{
  const row=await api<Row>(root+'runs/'+encodeURIComponent(id))
  if(seq!==runDetailSeq)return
  runDetail.value=row
  if(row.plan_summary)runPlans.value={...runPlans.value,[row.id]:row.plan_summary}
 })
 if(seq===runDetailSeq)runViewBusy.value=''
}

function runActionText(r:Row){
 const cached=runPlans.value[r.id]
 if(cached&&Array.isArray(cached.actions)&&cached.actions.length)return actionTextList(cached.actions)
 const direct=Array.isArray(r.actions)?r.actions:[]
 if(direct.length)return actionTextList(direct)
 const byPolicy=policies.value.items.find((p:Row)=>p.id===r.policy_id)
 if(byPolicy&&Array.isArray(byPolicy.actions)&&byPolicy.actions.length)return actionTextList(byPolicy.actions)
 const byTemplate=policies.value.items.find((p:Row)=>p.template_id===r.template_id&&Number(p.template_version)===Number(r.template_version))
 if(byTemplate&&Array.isArray(byTemplate.actions)&&byTemplate.actions.length)return actionTextList(byTemplate.actions)
 return '动作见运行详情'
}

// ------------------------------------------------- policy create/edit ------
const policyOpen=ref(false),editing=ref<Row|null>(null),form=ref<Row>(emptyForm(''))
const saving=ref(false),formError=ref('')
const catalog=ref<Row[]>([]),catalogLoading=ref(false),catalogError=ref('')
const servers=ref<Row[]>([]),accounts=ref<Row[]>([]),assetsLoading=ref(false),assetsError=ref('')
const selection=ref<string[]>([]),identities=ref<Row>({})
const templateMissing=ref(false),targetNotice=ref(''),restorePending=ref<Row[]|null>(null)
let catalogSeq=0,assetSeq=0

function emptyForm(group_id=''):Row{
 return {group_id,name:'',description:'',template_id:'',version:0,arm_seconds:3600,cooldown_seconds:1800,max_per_hour:1,priority:0,match_environment:'',match_rule:'',match_metric:'',match_severity:'',channels:['inbox'],batch_size:1,timeout_seconds:20}
}
function policyToForm(p:Row):Row{
 return {
  group_id:String(p.group_id||''),name:String(p.name||''),description:String(p.description||''),
  template_id:String(p.template_id||''),version:Number(p.template_version||0),
  arm_seconds:Number(p.arm_seconds??3600),cooldown_seconds:Number(p.cooldown_seconds??1800),max_per_hour:Number(p.max_per_hour??1),priority:Number(p.priority??0),
  match_environment:String(p.match_environment||''),match_rule:String(p.match_rule||''),match_metric:String(p.match_metric||''),match_severity:String(p.match_severity||''),
  channels:Array.isArray(p.channels)&&p.channels.length?p.channels.slice():['inbox'],
  batch_size:Number(p.batch_size??1),timeout_seconds:Number(p.timeout_seconds??20)
 }
}
const choices=computed(()=>servers.value
 .filter(a=>a.data?.test===true&&a.data?.environment==='测试'&&can('automation.server.execute',a.id))
 .map(a=>({id:String(a.id),name:String(a.name||short(a.id)),sub:[a.data?.address,a.data?.region].filter(Boolean).join(' · ')})))
const selectedTemplate=computed<Row|null>(()=>catalog.value.find(t=>t.id===form.value.template_id)||null)

function available(id:string){
 return accounts.value.filter(a=>a.data?.resource_id===id&&Array.isArray(a.data?.purposes)&&a.data.purposes.includes('automation')&&can('automation.account.use',a.id))
}
function serverName(id:string){return choices.value.find(c=>c.id===id)?.name||short(id)}

function clearResourceErrors(){
 catalogError.value=''
 assetsError.value=''
}
async function loadCatalog(gid:string){
 const seq=++catalogSeq
 catalogLoading.value=true
 catalogError.value=''
 catalog.value=[]
 try{
  const out=await api<Row>(root+'catalog?'+query({group_id:gid}))
  if(seq!==catalogSeq)return false
  catalog.value=Array.isArray(out.templates)?out.templates as Row[]:[]
  return true
 }catch(error){
  if(seq!==catalogSeq)return false
  catalogError.value=errorText(error)
  report(error)
  return false
 }finally{
  if(seq===catalogSeq)catalogLoading.value=false
 }
}
async function loadAssets(gid:string){
 const seq=++assetSeq
 assetsLoading.value=true
 assetsError.value=''
 servers.value=[]
 accounts.value=[]
 try{
  const prefix=base('asset'),filter='?'+query({group:gid,state:'active'})
  const [nodes,users]=await Promise.all([all<Row>(prefix+'servers'+filter),all<Row>(prefix+'accounts'+filter)])
  if(seq!==assetSeq)return false
  servers.value=nodes
  accounts.value=users.filter(u=>u.group_id===gid)
  return true
 }catch(error){
  if(seq!==assetSeq)return false
  assetsError.value=errorText(error)
  report(error)
  return false
 }finally{
  if(seq===assetSeq)assetsLoading.value=false
 }
}
async function loadGroupResources(gid:string){
 const [catalogOk,assetsOk]=await Promise.all([loadCatalog(gid),loadAssets(gid)])
 if(!policyOpen.value||form.value.group_id!==gid)return false
 if(catalogOk&&form.value.template_id){
  const found=catalog.value.find(t=>t.id===form.value.template_id)
  if(found){form.value.version=Number(found.version||0);templateMissing.value=false}
  else{form.value.template_id='';form.value.version=0;templateMissing.value=true}
 }
 return catalogOk&&assetsOk
}
function restoreTargets(targets:Row[]){
 const eligible=new Set(choices.value.map(c=>c.id))
 const next:string[]=[],ids:Row={}
 let dropped=0,missingAccount=0
 for(const t of targets||[]){
  if(!t?.server_id)continue
  if(!eligible.has(t.server_id)){dropped++;continue}
  if(!next.includes(t.server_id))next.push(t.server_id)
  if(t.account_id&&available(t.server_id).some(a=>a.id===t.account_id))ids[t.server_id]=t.account_id
  else missingAccount++
 }
 selection.value=next.slice(0,8)
 identities.value=ids
 const notes:string[]=[]
 if(dropped)notes.push(`${dropped} 台原目标已不在可用测试目标/权限范围内，已移除`)
 if(missingAccount)notes.push(`${missingAccount} 台原账号不可用，请重新选择`)
 targetNotice.value=notes.length?notes.join('；')+'。请核对后保存。':''
}

async function retryResources(){
 const gid=form.value.group_id
 if(!gid)return
 const ok=await loadGroupResources(gid)
 if(ok&&restorePending.value&&policyOpen.value){
  restoreTargets(restorePending.value)
  restorePending.value=null
 }
}
async function openPolicy(policy?:Row,preset?:{group_id?:string,template?:Row}){
 editing.value=policy||null
 formError.value=''
 templateMissing.value=false
 targetNotice.value=''
 restorePending.value=null
 selection.value=[]
 identities.value={}
 catalog.value=[]
 servers.value=[]
 accounts.value=[]
 catalogError.value=''
 assetsError.value=''
 catalogLoading.value=false
 assetsLoading.value=false
 if(policy){
  form.value=policyToForm(policy)
  restorePending.value=Array.isArray(policy.targets)?policy.targets.map((t:Row)=>({server_id:t.server_id,account_id:t.account_id})):[]
 }else{
  form.value=emptyForm(preset?.group_id||remediateGroups.value[0]?.id||'')
  if(preset?.template){
   form.value.template_id=String(preset.template.id||'')
   form.value.version=Number(preset.template.version||0)
  }
 }
 policyOpen.value=true
 if(!form.value.group_id)return
 const ok=await loadGroupResources(form.value.group_id)
 if(!policyOpen.value)return
 if(ok&&restorePending.value){
  restoreTargets(restorePending.value)
  restorePending.value=null
 }
}
function closePolicy(){
 if(saving.value)return
 policyOpen.value=false
 editing.value=null
 formError.value=''
 templateMissing.value=false
 targetNotice.value=''
 restorePending.value=null
}
function openCreate(){
 if(!remediateGroups.value.length){notify('需要 automation.group.remediate 权限才能新建策略','error');return}
 void openPolicy()
}
function createFromRunbook(rb:Row){
 const gid=adviceGroupId.value
 if(!gid||!remediateGroups.value.some(g=>g.id===gid)){notify('当前账号没有该组的新建策略权限','error');return}
 if(!rb?.id||!rb?.version){notify('该修复模板缺少版本信息，请刷新后重试','error');return}
 void openPolicy(undefined,{group_id:gid,template:rb})
}
async function openEdit(p:Row){
 if(!canEditPolicy(p))return
 let fresh:Row|undefined
 const ok=await safe(async()=>{fresh=await api<Row>(root+'policies/'+encodeURIComponent(p.id))})
 if(!ok||!fresh)return
 if(!can('automation.group.remediate',fresh.group_id)){notify('缺少该组策略编辑权限（automation.group.remediate）','error');return}
 if(!EDITABLE_STATES.includes(fresh.state)){notify('策略状态已变化，请刷新列表后重试','error');await loadPolicies(policies.value.page||1,true);return}
 await openPolicy(fresh)
}
function changePolicyGroup(){
 if(editing.value)return
 form.value.template_id=''
 form.value.version=0
 formError.value=''
 templateMissing.value=false
 targetNotice.value=''
 restorePending.value=null
 selection.value=[]
 identities.value={}
 catalog.value=[]
 servers.value=[]
 accounts.value=[]
 catalogError.value=''
 assetsError.value=''
 void loadGroupResources(form.value.group_id)
}
function chooseTemplate(){
 formError.value=''
 const t=selectedTemplate.value
 form.value.version=t?Number(t.version||0):0
 if(t)templateMissing.value=false
}
watch(selection,list=>{
 if(list.length>8){
  selection.value=list.slice(0,8)
  notify('每次最多选择 8 台测试目标','error')
 }
})

function validateForm(){
 const f=form.value
 if(!f.group_id||!remediateGroups.value.some(g=>g.id===f.group_id))return '请选择有新建/编辑权限的工作组'
 const name=String(f.name||'').trim()
 if(!name)return '请填写策略名称'
 if(name.length>120)return '策略名称最长 120 个字符'
 if(String(f.description||'').trim().length>1000)return '策略说明最长 1000 个字符'
 if(catalogLoading.value)return '修复模板目录仍在加载，请稍候再提交'
 if(catalogError.value)return '修复模板目录加载失败，请重试后再提交'
 if(templateMissing.value)return '原模板已不在当前组可用目录中，请重新选择修复模板'
 if(!catalog.value.length)return '该组暂无可用的已审核修复模板，无法创建策略'
 if(!f.template_id||!selectedTemplate.value)return '请选择修复模板'
 if(assetsLoading.value)return '测试目标仍在加载，请稍候再提交'
 if(assetsError.value)return '测试目标加载失败，请重试后再提交'
 if(!selection.value.length)return '请至少选择一台测试目标'
 if(selection.value.length>8)return '最多选择 8 台测试目标'
 const badServer=selection.value.find(id=>!choices.value.some(c=>c.id===id))
 if(badServer)return '所选目标已不在可用测试主机范围内，请重新选择'
 const badTarget=selection.value.find(id=>!identities.value[id]||!available(id).some(a=>a.id===identities.value[id]))
 if(badTarget)return `请为每台目标选择可用的执行账号（${serverName(badTarget)}）`
 if(!isInt(f.arm_seconds)||f.arm_seconds<300||f.arm_seconds>86400)return '授权窗口 arm_seconds 须为 300–86400 之间的整数（5 分钟～24 小时）'
 if(!isInt(f.cooldown_seconds)||f.cooldown_seconds<0||f.cooldown_seconds>86400)return '冷却时间 cooldown_seconds 须为 0–86400 之间的整数'
 if(!isInt(f.max_per_hour)||f.max_per_hour<1||f.max_per_hour>10)return '每小时最多执行次数 max_per_hour 须为 1–10 之间的整数'
 if(!isInt(f.priority)||f.priority<0||f.priority>100)return '优先级 priority 须为 0–100 之间的整数'
 const env=String(f.match_environment||'').trim()
 if(env.length>48)return '匹配环境最长 48 个字符'
 const rule=String(f.match_rule||'').trim()
 if(rule&&!MATCH_ID_RE.test(rule))return '外部规则 ID 仅支持字母、数字及 _ . / : -，最长 96 个字符'
 const metric=String(f.match_metric||'').trim()
 if(metric&&!MATCH_ID_RE.test(metric))return '匹配指标仅支持字母、数字及 _ . / : -，最长 96 个字符'
 if(f.match_severity&&!severityOptions.includes(String(f.match_severity)))return '匹配级别无效'
 return ''
}
function buildPolicyBody(){
 const f=form.value,t=selectedTemplate.value
 return {
  name:String(f.name||'').trim(),
  description:String(f.description||'').trim(),
  group_id:String(f.group_id||''),
  template_id:String(f.template_id||''),
  version:Number(t?.version||f.version||0),
  targets:selection.value.map(id=>({server_id:id,account_id:identities.value[id]})),
  match_environment:String(f.match_environment||'').trim(),
  match_rule:String(f.match_rule||'').trim(),
  match_metric:String(f.match_metric||'').trim(),
  match_severity:String(f.match_severity||''),
  priority:Number(f.priority),
  arm_seconds:Number(f.arm_seconds),
  cooldown_seconds:Number(f.cooldown_seconds),
  max_per_hour:Number(f.max_per_hour),
  channels:Array.isArray(f.channels)&&f.channels.length?[...f.channels]:['inbox'],
  batch_size:Number(f.batch_size||1),
  timeout_seconds:Number(f.timeout_seconds||20)
 }
}
async function savePolicy(){
 if(saving.value)return
 formError.value=''
 const message=validateForm()
 if(message){formError.value=message;return}
 const body=buildPolicyBody()
 const wasEdit=!!editing.value
 const editId=editing.value?.id||''
 const revision=Number(editing.value?.revision||0)
 const gid=form.value.group_id
 saving.value=true
 const ok=await safe(async()=>{
  if(wasEdit&&editId){
   const rest:Row={...body}
   delete rest.group_id
   await put(root+'policies/'+encodeURIComponent(editId),{...rest,revision})
  }else{
   await post(root+'policies',body)
  }
 },wasEdit?'策略已更新，待重新武装':'策略已创建，待武装')
 saving.value=false
 if(ok){
  closePolicy()
  policyGroup.value=gid
  policyState.value=''
  policyQ.value=''
  await loadPolicies(1)
  if(canViewRuns.value)await loadRuns(runs.value.page||1,true)
  return
 }
 if(wasEdit&&editing.value){
  await loadPolicies(policies.value.page||1,true)
  const fresh=policies.value.items.find((x:Row)=>x.id===editId)
  if(fresh)editing.value={...editing.value,revision:fresh.revision,state:fresh.state}
 }
}

// ------------------------------------------------------------- evidence ----
function kindLabel(kind?:string){return kind?kindLabels[kind]||kind:'—'}
function evidenceValue(e:Row){
 if(e.value!=null)return `${fmtValue(e.value)}${e.unit?' '+e.unit:''}`
 if(e.kind==='alert')return e.count!=null?`触发 ${e.count} 次`:'—'
 if(e.kind==='job'||e.kind==='build')return `通过 ${e.passed??0} / ${e.count??0} 项`
 return '—'
}
function evidenceExtra(e:Row){
 const parts:string[]=[]
 if(e.kind==='metric'){
  if(e.median!=null)parts.push('中位 '+fmtValue(e.median))
  if(e.previous_median!=null)parts.push('前期 '+fmtValue(e.previous_median))
  if(e.limit!=null)parts.push('限值 '+fmtValue(e.limit))
  if(e.count)parts.push(e.count+' 个样本')
  if(e.method)parts.push(methodLabels[e.method]||e.method)
 }
 if(e.kind==='alert'){
  if(e.recovered_at)parts.push('恢复于 '+stamp(e.recovered_at))
  else if(e.count!=null)parts.push('截止时未见恢复')
  if(e.first_abnormal)parts.push('越限 '+stamp(e.first_abnormal)+' 起')
 }
 if(e.gaps)parts.push('缺口 '+e.gaps+' 段')
 if(e.duration_seconds)parts.push('持续 '+e.duration_seconds+' 秒')
 if(e.kind==='document'&&e.line)parts.push('第 '+e.line+' 行')
 return parts.join(' · ')
}
function evidenceState(e:Row){
 const bits:string[]=[]
 if(e.phase)bits.push(phaseLabels[e.phase]||e.phase)
 if(e.state)bits.push(evidenceStateLabels[e.state]||e.state)
 return bits.join(' ')
}

// ---------------------------------------------------------------- clock -----
const expiryHandled=new Set<string>()
let clock=0
function tick(){
 now.value=Date.now()
 const due=policies.value.items.filter((p:Row)=>p.state==='armed'&&p.expires_at&&Date.parse(p.expires_at)<=now.value&&!expiryHandled.has(p.id+':'+p.expires_at))
 if(!due.length)return
 for(const p of due)expiryHandled.add(p.id+':'+p.expires_at)
 if(groups.value.length)void loadPolicies(policies.value.page||1,true)
}

watch(()=>route.query.id,id=>{
 if(!id){runDetail.value=null;return}
 if(groups.value.length)void openRun(qstr(id))
})

onMounted(async()=>{
 const q=route.query
 adviceIncident.value=qstr(q.incident)
 adviceEpisode.value=qstr(q.episode)
 const qGroup=qstr(q.group)
 adviceGroup.value=qGroup||groups.value[0]?.id||''
 adviceOpen.value=canAnalyze.value&&!!(adviceIncident.value&&adviceEpisode.value)
 await Promise.all([loadPolicies(1),canViewRuns.value?loadRuns(1):Promise.resolve()])
 if(route.query.id&&groups.value.length)await openRun(qstr(route.query.id))
 if(adviceOpen.value&&canAnalyze.value&&adviceIncident.value&&adviceEpisode.value&&adviceGroup.value)await loadAdvice()
 clock=window.setInterval(tick,1000)
 tick()
})
onUnmounted(()=>window.clearInterval(clock))
</script>
<template>
<PageHeader title="自主处置" :description="description">
 <button type="button" :disabled="refreshing" @click="refreshAll"><RefreshCw :class="{spin:refreshing}"/>刷新</button>
 <button v-if="remediateGroups.length" type="button" class="primary" @click="openCreate()"><Plus/>新建策略</button>
</PageHeader>

<Empty v-if="!groups.length" title="暂无授权的工作组" hint="请联系管理员为你的账号授予 automation.group.remediate（新建/编辑策略）、automation.group.arm（武装/暂停）或 automation.group.jobs（查看运行）等组权限。"/>

<div v-else class="stack">
 <section v-if="canAnalyze" class="card advice">
  <div class="block-head">
   <div class="advice-title">
    <h2><Sparkles/> AI 诊断建议 <span class="tag">只读 · 需人工确认</span></h2>
    <p>根据告警轮次与当前账号可见证据生成候选原因与取证清单；建议仅供参考，不会自动执行，建策略与武装仍按下方流程办理。</p>
   </div>
   <button type="button" class="link" :aria-expanded="adviceOpen" @click="adviceOpen=!adviceOpen">{{ adviceOpen?'收起':'展开' }}<component :is="adviceOpen?ChevronUp:ChevronDown"/></button>
  </div>
  <div v-if="adviceOpen" class="advice-body stack">
   <form class="fields advice-form" @submit.prevent="loadAdvice()">
    <label>故障编号 incident<input v-model.trim="adviceIncident" type="text" maxlength="96" placeholder="告警事件 ID" autocomplete="off"></label>
    <label>告警轮次 episode<input v-model.trim="adviceEpisode" type="text" maxlength="96" placeholder="告警轮次 ID" autocomplete="off"></label>
    <label>工作组 group<select v-model="adviceGroup" aria-label="建议所属工作组"><option v-for="g in adviceGroupOptions" :key="g.id" :value="g.id">{{ g.name }}</option></select></label>
    <label>分析窗口 minutes<select v-model.number="adviceMinutes" aria-label="分析窗口"><option v-for="n in [15,30,60,120,240]" :key="n" :value="n">{{ n }} 分钟</option></select></label>
    <div class="full toolbar advice-actions">
     <button type="submit" class="primary" :disabled="adviceBusy"><Sparkles/>{{ adviceBusy?'正在分析…':'获取 AI 建议' }}</button>
     <small>仅读取权限范围内的告警、指标、作业与知识证据，不执行任何命令；需要 aiops.group.analyze 权限。</small>
    </div>
   </form>

   <p v-if="adviceError" class="notice advice-gentle" role="status"><Info/><span>{{ adviceError }}</span></p>
   <p v-else-if="adviceBusy&&!advice" class="muted">正在获取 AI 诊断建议…</p>
   <p v-else-if="!advice" class="muted">填写故障编号、告警轮次并选择组后，点击「获取 AI 建议」。也可直接展开「新建策略」手动选择修复模板。</p>

   <template v-if="advice">
    <div v-if="!advice.available" class="notice advice-gentle" role="status">
     <Info/>
     <div>
      <b>AI 诊断建议暂不可用</b>
      <p>{{ advice.error || '需要 aiops.group.analyze 权限，或分析来源暂不可用。' }}</p>
      <p>这不影响策略管理与手动创建策略；可稍后重新获取，或直接从下方该组的修复模板开始。</p>
     </div>
    </div>
    <template v-else-if="diagnosis">
     <div class="advice-meta">
      <span :class="['tag',diagnosisClass[diagnosis.status]||'']">{{ diagnosisStatus[diagnosis.status]||diagnosis.status||'—' }}</span>
      <span>环境 <b>{{ diagnosis.environment||'—' }}</b></span>
      <span>目标 <b :title="diagnosis.target_id">{{ diagnosis.target_id?short(diagnosis.target_id):'—' }}</b></span>
      <span>工作组 <b>{{ groupName(adviceGroupId) }}</b></span>
      <span>时间窗口 <b>{{ diagnosis.window?.minutes??adviceMinutes }} 分钟</b>（{{ stamp(diagnosis.window?.from) }} 至 {{ stamp(diagnosis.window?.cutoff) }}）</span>
      <small>生成于 {{ stamp(diagnosis.generated_at) }} · 故障 {{ short(diagnosis.incident_id||adviceIncident) }} · 轮次 {{ short(diagnosis.episode_id||adviceEpisode) }}{{ diagnosis.queries!=null?' · 取证查询 '+diagnosis.queries+' 次':'' }}</small>
     </div>
     <p v-if="causes.length" class="advice-lead">优先核对：<b>{{ causes[0].alias||short(causes[0].resource_id) }}</b> 的 <b>{{ causes[0].cause }}</b>。{{ causes[0].check }}</p>
     <p v-else-if="diagnosis.status==='insufficient'" class="notice advice-gentle"><Info/><span>当前证据不足以提出候选原因；请核对告警范围与采集情况，不能据此判定无需处置。</span></p>
     <p v-if="diagnosis.status==='degraded'" class="notice advice-gentle"><Info/><span>分析已降级：取证查询预算耗尽或分析来源暂不可用，候选原因可能不完整，请结合人工检查核对。</span></p>
     <template v-if="causes.length">
      <h3>候选原因 <small>按规则分排序，分数不代表概率</small></h3>
      <div v-for="(c,i) in causes" :key="'cause-'+i" class="cause stack">
       <div class="block-head"><b>{{ Number(i)+1 }} · {{ c.alias||short(c.resource_id) }} · {{ c.cause }}</b><span class="tag">规则分 {{ c.score }}</span></div>
       <p><small>支持</small> {{ listText(c.supports,'暂无') }}</p>
       <p><small>反证或缓解</small> {{ listText(c.against,'暂无') }}</p>
       <p v-if="asList(c.missing).length"><small>缺失</small> {{ asList(c.missing).join(' · ') }}</p>
       <p v-if="c.check"><small>建议核对</small> {{ c.check }}</p>
      </div>
     </template>
     <h3>取证证据 <small>共 {{ evidence.length }} 条证据</small></h3>
     <div v-if="evidence.length" class="table-wrap evidence-scroll">
      <table>
       <thead><tr><th>来源 source</th><th>类型 kind</th><th>指标 metric</th><th>数值 value / unit</th><th>方向 direction</th><th>发生时间 occurred_at</th></tr></thead>
       <tbody><tr v-for="(e,i) in evidence" :key="e.evidence_id||i">
        <td :title="e.source_ref||''">{{ e.source||'—' }}<small v-if="e.evidence_id||e.version">{{ short(e.evidence_id) }}<template v-if="e.version"> · V{{ e.version }}</template></small></td>
        <td>{{ kindLabel(e.kind) }}<small v-if="evidenceState(e)">{{ evidenceState(e) }}</small></td>
        <td :title="e.alias||e.resource_id||''">{{ e.metric||'—' }}<small v-if="e.alias||e.resource_id">{{ e.alias||short(e.resource_id) }}</small></td>
        <td>{{ evidenceValue(e) }}<small v-if="evidenceExtra(e)" :title="evidenceExtra(e)">{{ evidenceExtra(e) }}</small></td>
        <td>{{ directionLabels[e.direction]||e.direction||'—' }}</td>
        <td>{{ stamp(e.occurred_at) }}<small v-if="e.available_at">可见 {{ stamp(e.available_at) }}</small></td>
       </tr></tbody>
      </table>
     </div>
     <p v-else class="muted">未取得可核验的证据。</p>
     <div v-if="gaps.length" class="notice advice-gentle"><Info/><div><b>局限与缺口</b><p v-for="(g,i) in gaps" :key="'gap-'+i">{{ g }}</p></div></div>
    </template>
    <p v-else-if="advice.available" class="muted">分析来源未返回诊断内容。</p>

    <div v-if="runbooks.length" class="runbooks stack">
     <h3><Wrench/> 该组可用修复模板 <small>{{ groupName(adviceGroupId) }} · 已审核白名单动作</small></h3>
     <div v-for="rb in runbooks" :key="rb.id" class="runbook stack">
      <div class="block-head"><b>{{ rb.name }} · V{{ rb.version }}</b><span class="toolbar"><span class="tag">{{ rb.risk||'—' }}</span><span class="tag">{{ engineLabel(rb.engine) }}</span></span></div>
      <p v-if="rb.summary">{{ rb.summary }}</p>
      <small>动作：{{ actionTextList(rb.actions) }}　后置检查：{{ checkText(rb.checks) }}</small>
      <div class="toolbar runbook-actions">
       <button v-if="canBuildFromAdvice" type="button" class="primary" @click="createFromRunbook(rb)"><Plus/>用此模板建策略</button>
       <small v-if="canBuildFromAdvice">按组匹配：将在工作组「{{ groupName(adviceGroupId) }}」中新建策略并预选此模板；创建后仍需其他有武装权限的成员武装。</small>
       <small v-else>当前账号在该组没有新建策略权限（automation.group.remediate），可联系有权限的成员用此模板创建。</small>
      </div>
     </div>
    </div>
    <p v-else class="muted">该组暂无含白名单动作的已审核修复模板，暂时无法创建自主处置策略。</p>
   </template>
  </div>
 </section>

 <section class="card">
  <form class="toolbar pad" @submit.prevent="loadPolicies(1)">
   <h2>策略列表</h2>
   <div class="input-wrap"><Search/><input v-model.trim="policyQ" type="search" placeholder="按策略名称或说明搜索" aria-label="搜索策略"></div>
   <select v-model="policyGroup" aria-label="按组筛选策略" @change="loadPolicies(1)"><option value="">全部可见组</option><option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option></select>
   <select v-model="policyState" aria-label="按状态筛选策略" @change="loadPolicies(1)"><option value="">全部状态</option><option v-for="(label,k) in policyStates" :key="k" :value="k">{{ label }}</option></select>
   <button :disabled="policyLoading">查询</button>
  </form>
  <Empty v-if="policyError" error title="策略列表暂不可用" :hint="policyError"/>
  <div v-else-if="policyLoading&&!policyReady" class="muted loading-inline">正在加载策略…</div>
  <Empty v-else-if="!policies.total" :title="policyReady?'暂无自主处置策略':'暂无可见策略'" :hint="emptyPolicyHint">
   <button v-if="remediateGroups.length" type="button" class="primary" @click="openCreate()"><Plus/>新建策略</button>
  </Empty>
  <template v-else>
   <div class="table-wrap">
    <table>
     <thead><tr><th>策略 / 组</th><th>匹配条件</th><th>修复模板 / 动作</th><th>目标 / 武装状态</th><th>冷却 / 限频</th><th>操作</th></tr></thead>
     <tbody>
      <tr v-for="p in policies.items" :key="p.id">
       <td><b>{{ p.name }}</b><small>{{ short(p.id) }} · {{ groupName(p.group_id) }}</small><small v-if="p.description" class="desc" :title="p.description">{{ p.description }}</small></td>
       <td>
        <small>环境 {{ p.match_environment||'任意' }} · 规则 {{ p.match_rule||'任意' }}</small>
        <small>指标 {{ p.match_metric||'任意' }} · 级别 {{ p.match_severity||'任意' }}</small>
        <small>优先级 {{ p.priority??'—' }}</small>
       </td>
       <td>
        <b>{{ p.template_name||'—' }} · V{{ p.template_version??'—' }}</b>
        <small>{{ p.risk||'—' }} · {{ engineLabel(p.engine) }}</small>
        <small class="action-line">动作 {{ actionTextList(p.actions) }}</small>
        <small>后置检查 {{ checkText(p.checks) }}</small>
       </td>
       <td>
        <div class="status-line"><span :class="['tag',policyStateClass[p.state]||'']">{{ policyStates[p.state]||p.state }}</span></div>
        <small :title="targetTitle(p.targets)">目标 {{ targetList(p.targets).length }} 台 · {{ targetSummary(p.targets) }}</small>
        <small :title="p.creator">创建人 {{ short(p.creator) }}{{ p.creator===auth.user?.id?'（我）':'' }}</small>
        <small :title="p.armed_by||''">武装人 {{ p.armed_by?short(p.armed_by):'—' }}</small>
        <small v-if="p.expires_at">到期 {{ stamp(p.expires_at) }}</small>
        <small v-if="p.state==='armed'" class="countdown" :class="{overdue:remainingExpired(p)}">{{ remainingText(p) }}</small>
        <small v-else-if="p.state==='expired'" class="expired-text">已过期</small>
        <small v-else-if="p.state==='paused'">已暂停，需重新武装</small>
        <small v-else>尚未武装，授权未生效</small>
        <small v-if="ARMABLE_STATES.includes(p.state)&&p.creator===auth.user?.id" class="warn-text">须由其他具备武装权限的成员武装</small>
       </td>
       <td>
        <small>冷却 {{ duration(p.cooldown_seconds) }}</small>
        <small>每小时最多 {{ p.max_per_hour??'—' }} 次</small>
        <small>每批 {{ p.batch_size??1 }} 台 · 超时 {{ p.timeout_seconds??20 }} 秒</small>
       </td>
       <td>
        <div class="row-actions">
         <button v-if="canEditPolicy(p)" type="button" class="link" :disabled="pausing===p.id" @click="openEdit(p)"><Pencil/>编辑</button>
         <button v-if="canArmPolicy(p)" type="button" class="link" :disabled="pausing===p.id" @click="openArm(p)"><ShieldCheck/>武装</button>
         <button v-if="canPausePolicy(p)" type="button" class="link" :disabled="pausing===p.id" @click="pausePolicy(p)"><Pause/>{{ pausing===p.id?'暂停中…':'暂停' }}</button>
         <button v-if="canViewPolicyRuns(p)" type="button" class="link" @click="viewPolicyRuns(p)"><History/>查看运行</button>
         <small v-if="!canEditPolicy(p)&&!canArmPolicy(p)&&!canPausePolicy(p)&&!canViewPolicyRuns(p)" class="muted">只读</small>
        </div>
       </td>
      </tr>
     </tbody>
    </table>
   </div>
   <Pager :page="policies.page" :size="policies.page_size" :total="policies.total" @change="loadPolicies"/>
  </template>
 </section>

 <section ref="runsSection" class="card runs-card">
  <template v-if="canViewRuns">
   <form class="toolbar pad" @submit.prevent="loadRuns(1)">
    <h2>运行记录</h2>
    <div class="input-wrap"><Search/><input v-model.trim="runQ" type="search" placeholder="策略名称、外部规则 ID、目标或故障编号" aria-label="搜索运行记录"></div>
    <select v-model="runGroup" aria-label="按组筛选运行" @change="changeRunGroup"><option value="">全部可见组</option><option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option></select>
    <select v-model="runState" aria-label="按状态筛选运行" @change="loadRuns(1)"><option value="">全部状态</option><option v-for="(label,k) in runStates" :key="k" :value="k">{{ label }}</option></select>
    <select v-model="runPolicy" aria-label="按策略筛选运行" @change="loadRuns(1)"><option value="">全部策略</option><option v-for="o in runPolicyOptions" :key="o.id" :value="o.id">{{ o.name }}</option></select>
    <button :disabled="runLoading">查询</button>
   </form>
   <Empty v-if="runError" error title="运行记录暂不可用" :hint="runError"/>
   <div v-else-if="runLoading&&!runsReady" class="muted loading-inline">正在加载运行记录…</div>
   <Empty v-else-if="!runs.total" title="暂无运行记录" hint="仅当已武装策略匹配到告警时才会派生运行；可在上方策略列表点击「查看运行」定位某条策略。"/>
   <template v-else>
    <div class="table-wrap">
     <table>
      <thead><tr><th>时间</th><th>策略 / 告警</th><th>模板 / 动作</th><th>状态</th><th>作业链接</th><th>耗时 / 结束时间</th><th>操作</th></tr></thead>
      <tbody>
       <tr v-for="r in runs.items" :key="r.id" class="clickable" @click="openRun(r.id)">
        <td>{{ stamp(r.created_at) }}<small>{{ short(r.id) }}</small></td>
        <td><b>{{ r.policy_name||'—' }}</b><small :title="r.external_id||''">{{ r.environment||'—' }} · {{ short(r.target_id) }} · {{ r.severity||'—' }} · {{ valueText(r.value) }}</small></td>
        <td><b>{{ r.template_name||'—' }} · V{{ r.template_version??'—' }}</b><small>{{ runActionText(r) }}</small></td>
        <td><span :class="['tag',runStateClass[r.state]||'']">{{ runStates[r.state]||r.state }}</span><small v-if="r.job_state||r.job_reason">作业 {{ r.job_state?(jobStates[r.job_state]||r.job_state):'—' }}{{ r.job_reason?' · '+(jobReasons[r.job_reason]||r.job_reason):'' }}</small></td>
        <td><router-link v-if="r.job_id" class="link" :to="{path:'/automation/jobs',query:{id:r.job_id}}" @click.stop>作业 {{ short(r.job_id) }}<ArrowRight/></router-link><span v-else>—</span></td>
        <td><span v-if="r.ended_at">{{ runDuration(r) }}</span><span v-else class="muted">进行中</span><small v-if="r.ended_at">结束 {{ stamp(r.ended_at) }}</small><small v-else>尚未结束</small></td>
        <td><button type="button" class="link" :disabled="runViewBusy===r.id" @click.stop="openRun(r.id)">{{ runViewBusy===r.id?'加载中…':'查看' }}<ArrowRight/></button></td>
       </tr>
      </tbody>
     </table>
    </div>
    <Pager :page="runs.page" :size="runs.page_size" :total="runs.total" @change="loadRuns"/>
   </template>
  </template>
  <template v-else>
   <div class="block-head"><h2>运行记录</h2></div>
   <Empty title="没有运行记录查看权限" hint="查看运行需要组内的 automation.group.jobs 权限；请联系管理员授予。"/>
  </template>
 </section>
</div>

<!-- ============================== 武装策略 Modal ============================== -->
<Modal v-if="armTarget" wide :busy="arming" title="武装策略" confirm="确认武装" @close="closeArm" @submit="submitArm">
 <div class="stack">
  <p class="notice advice-gentle"><ShieldCheck/><span>确认后将以当前登录用户 <b>{{ auth.user?.display_name||'—' }}</b> 的名义签发不超过 24 小时的短期机器授权；策略匹配到告警时将自动派生一次性作业，进入既有审批、调度、审计与占用体系。武装人必须不同于创建人，授权到期后自动失效。</span></p>
  <p v-if="armError" class="warning" role="alert">{{ armError }}</p>
  <h2>{{ armTarget.name }} <small>· {{ short(armTarget.id) }}</small></h2>
  <div class="facts">
   <div class="fact"><small>工作组</small><b>{{ groupName(armTarget.group_id) }}</b></div>
   <div class="fact"><small>创建人</small><b :title="armTarget.creator">{{ short(armTarget.creator) }}{{ armTarget.creator===auth.user?.id?'（我）':'' }}</b></div>
   <div class="fact"><small>武装人（当前登录用户）</small><b>{{ auth.user?.display_name||'—' }}</b></div>
   <div class="fact"><small>策略状态</small><b><span :class="['tag',policyStateClass[armTarget.state]||'']">{{ policyStates[armTarget.state]||armTarget.state }}</span></b></div>
   <div class="fact"><small>修复模板</small><b>{{ armTarget.template_name||'—' }} · V{{ armTarget.template_version??'—' }}</b><small>{{ armTarget.risk||'—' }} · {{ engineLabel(armTarget.engine) }}</small></div>
   <div class="fact"><small>白名单动作</small><b>{{ actionTextList(armTarget.actions) }}</b><small>后置检查 {{ checkText(armTarget.checks) }}</small></div>
   <div class="fact"><small>目标（{{ targetList(armTarget.targets).length }} 台）</small><b>{{ targetList(armTarget.targets).map((t:Row)=>short(t.server_id)+' / '+short(t.account_id)).join('；')||'—' }}</b></div>
   <div class="fact"><small>匹配条件</small><b>{{ matchSummary(armTarget) }}</b></div>
   <div class="fact"><small>冷却 / 限频</small><b>冷却 {{ duration(armTarget.cooldown_seconds) }} · 每小时最多 {{ armTarget.max_per_hour??'—' }} 次</b><small>每批 {{ armTarget.batch_size??1 }} 台 · 超时 {{ armTarget.timeout_seconds??20 }} 秒</small></div>
  </div>
  <label>武装时长 arm_seconds（秒）
    <input v-model.number="armSeconds" type="number" inputmode="numeric" aria-label="武装时长（秒）">
  </label>
  <small>输入 300–86400 秒（5 分钟～24 小时），默认使用策略保存的 {{ armTarget.arm_seconds??3600 }} 秒；当前为 {{ duration(armSeconds) }}，预计到期约 {{ armExpiry }}。</small>
  <p class="notice">武装操作按当前用户实名记录并审计；授权到期后策略自动失效，需重新武装。暂停策略会撤销未使用的长期机器授权。</p>
 </div>
</Modal>

<!-- ============================== 新建 / 编辑策略 Modal ============================== -->
<Modal v-if="policyOpen" wide :busy="saving" :title="editing?'编辑策略':'新建策略'" :confirm="editing?'保存修改':'创建策略'" @close="closePolicy" @submit="savePolicy">
 <div class="stack">
  <p v-if="formError" class="warning" role="alert">{{ formError }}</p>
  <p v-if="editing" class="notice">修改已武装前（待武装、已暂停或已过期）的策略后，策略会回到「待武装」并清空原武装信息，需由另一名具有武装权限的成员重新武装；创建人保持不变。</p>
  <h2>基本信息</h2>
  <div class="fields">
   <label>工作组
    <select v-model="form.group_id" :disabled="!!editing||saving" aria-label="工作组" @change="changePolicyGroup">
     <option v-for="g in remediateGroups" :key="g.id" :value="g.id">{{ g.name }}</option>
    </select>
    <small v-if="editing">编辑时冻结归属组，不可变更</small>
    <small v-else>仅列出你有 automation.group.remediate 权限的组</small>
   </label>
   <label>策略名称<input v-model.trim="form.name" type="text" maxlength="120" placeholder="例如：测试主机高负载重启 nginx" autocomplete="off"></label>
   <label class="full">说明<textarea v-model.trim="form.description" rows="2" maxlength="1000" placeholder="可选：说明策略用途、适用告警与注意事项"></textarea></label>
  </div>
  <h2>修复模板</h2>
  <div class="fields">
   <label class="full">修复模板
    <select v-model="form.template_id" :disabled="catalogLoading||!!catalogError||saving" aria-label="修复模板" @change="chooseTemplate">
     <option value="">{{ catalogLoading?'正在加载修复模板目录…':(catalog.length?'请选择已审核的修复模板':'该组暂无可用的修复模板') }}</option>
     <option v-for="t in catalog" :key="t.id" :value="t.id">{{ t.name }} · V{{ t.version }} · {{ t.risk }}</option>
    </select>
   </label>
  </div>
  <p v-if="catalogError" class="warning" role="alert">修复模板目录加载失败：{{ catalogError }} <button type="button" class="link" @click="retryResources">重试</button></p>
  <p v-else-if="templateMissing" class="warning" role="alert">原模板已不在当前组的可用修复模板目录中，请重新选择模板。</p>
  <div v-if="selectedTemplate" class="template-preview">
   <div class="block-head"><b>{{ selectedTemplate.name }} · V{{ selectedTemplate.version }}</b><span class="toolbar"><span class="tag">{{ selectedTemplate.risk||'—' }}</span><span class="tag">{{ engineLabel(selectedTemplate.engine) }}</span></span></div>
   <p v-if="selectedTemplate.summary">{{ selectedTemplate.summary }}</p>
   <p>动作 <code>{{ actionText((selectedTemplate.actions||[])[0]) }}</code>　后置检查 {{ checkText(selectedTemplate.checks) }}</p>
   <small>提交将携带 template_id={{ selectedTemplate.id }} · version={{ selectedTemplate.version }}；保存时使用模板当前生效版本。</small>
  </div>
  <p v-else-if="!catalogLoading&&!catalogError&&!catalog.length" class="notice">该组暂无已审核的含白名单动作模板。请先在「标准作业」创建 L2 修复模板并由另一人审核通过。</p>
  <h2>目标与账号</h2>
  <p class="notice">仅允许隔离测试主机：只显示标记为测试（data.test=true）、环境为「测试」且你拥有 automation.server.execute 权限的服务器。每台目标需选择一个用途包含 automation 且你拥有 automation.account.use 权限的账号；最多 8 台。生产目标门禁尚未开放。</p>
  <p v-if="targetNotice" class="notice" role="status">{{ targetNotice }}</p>
  <p v-if="assetsError" class="warning" role="alert">测试目标或账号加载失败：{{ assetsError }} <button type="button" class="link" @click="retryResources">重试</button></p>
  <div v-else-if="assetsLoading" class="muted">正在加载可选测试目标与账号…</div>
  <template v-else>
   <CheckList title="测试目标（可多选，最多 8 台）" :items="choices" v-model="selection"/>
   <div v-if="selection.length" class="fields">
    <label v-for="id in selection" :key="id">{{ serverName(id) }} · 执行账号
     <select v-model="identities[id]" aria-label="执行账号">
      <option :value="undefined">选择已认证账号</option>
      <option v-for="a in available(id)" :key="a.id" :value="a.id">{{ a.name }}</option>
     </select>
     <small v-if="!available(id).length">该目标暂无可用自动化账号</small>
    </label>
   </div>
   <small v-if="!choices.length">没有符合条件的测试主机：需同时满足 data.test=true、环境为「测试」且拥有 automation.server.execute 权限。</small>
  </template>
  <h2>匹配条件</h2>
  <div class="fields">
   <label>环境 match_environment<input v-model.trim="form.match_environment" type="text" maxlength="48" placeholder="留空=任意，例如 测试"></label>
   <label>外部规则 ID match_rule<input v-model.trim="form.match_rule" type="text" maxlength="96" placeholder="留空=任意，例如 host-load"></label>
   <label>指标 match_metric<input v-model.trim="form.match_metric" type="text" maxlength="96" placeholder="留空=任意，例如 system.cpu"></label>
   <label>级别 match_severity
    <select v-model="form.match_severity">
     <option value="">任意</option>
     <option v-for="s in severityOptions" :key="s" :value="s">{{ s }}</option>
    </select>
   </label>
    <label>优先级 priority（0–100）<input v-model.number="form.priority" type="number" inputmode="numeric"></label>
   <small class="full">环境、规则、指标、级别留空表示任意；优先级 0–100，数值越大越优先，仅在同组多个已武装策略同时匹配时用于排序。规则 ID 与指标仅支持字母、数字及 _ . / : -。</small>
  </div>
  <h2>授权与限频</h2>
  <div class="fields">
    <label>授权窗口 arm_seconds（秒）<input v-model.number="form.arm_seconds" type="number" inputmode="numeric"><small>300–86400 秒（5 分钟～24 小时），默认 3600；当前 ≈ {{ duration(form.arm_seconds) }}</small></label>
    <label>冷却 cooldown_seconds（秒）<input v-model.number="form.cooldown_seconds" type="number" inputmode="numeric"><small>0–86400 秒，默认 1800；同一策略同一目标在冷却期内不重复触发</small></label>
    <label>每小时最多执行次数 max_per_hour<input v-model.number="form.max_per_hour" type="number" inputmode="numeric"><small>1–10，默认 1</small></label>
  </div>
  <small>批量、超时与通知渠道使用默认值：每批 {{ form.batch_size||1 }} 台、单步超时 {{ form.timeout_seconds||20 }} 秒、站内信通知（inbox）；保存时随策略一并提交。</small>
 </div>
</Modal>

<!-- ============================== 运行详情 Modal ============================== -->
<Modal v-if="runDetail" title="运行详情" wide readonly @close="runDetail=null">
 <div class="stack">
  <div class="block-head">
   <div>
    <h2>{{ runDetail.policy_name||'—' }} · 运行 {{ short(runDetail.id) }}</h2>
    <small>创建 {{ stamp(runDetail.created_at) }} · 最近更新 {{ stamp(runDetail.updated_at) }}{{ runDetail.ended_at?' · 结束 '+stamp(runDetail.ended_at):'' }}</small>
   </div>
   <span :class="['tag',runStateClass[runDetail.state]||'']">{{ runStates[runDetail.state]||runDetail.state }}</span>
  </div>
  <p v-if="runDetail.detail" class="notice advice-gentle"><Info/><span>{{ runDetail.detail }}</span></p>
  <div class="facts">
   <div class="fact"><small>运行状态</small><b>{{ runStates[runDetail.state]||runDetail.state||'—' }}</b><small v-if="runDetail.stage">阶段 {{ stageLabels[runDetail.stage]||runDetail.stage }}</small></div>
   <div class="fact"><small>作业状态</small><b>{{ runDetail.job_state?(jobStates[runDetail.job_state]||runDetail.job_state):'—' }}</b><small v-if="runDetail.job_reason">{{ jobReasons[runDetail.job_reason]||runDetail.job_reason }}</small></div>
   <div class="fact"><small>作业（执行详情）</small><b>{{ runDetail.job_id?short(runDetail.job_id):'—' }}</b><router-link v-if="runDetail.job_id" class="inline" :to="{path:'/automation/jobs',query:{id:runDetail.job_id}}">查看执行作业<ArrowRight/></router-link></div>
   <div class="fact"><small>耗时 / 结束时间</small><b>{{ runDetail.ended_at?runDuration(runDetail):'进行中' }}</b><small>{{ runDetail.ended_at?'结束 '+stamp(runDetail.ended_at):'尚未结束' }}</small></div>
  </div>

  <h2>告警快照 alert_snapshot</h2>
  <div class="facts">
   <div class="fact"><small>故障编号 incident_id</small><b :title="detailSnapshot.incident_id">{{ detailSnapshot.incident_id?short(detailSnapshot.incident_id):'—' }}</b></div>
   <div class="fact"><small>告警轮次 episode_id</small><b :title="detailSnapshot.episode_id">{{ detailSnapshot.episode_id?short(detailSnapshot.episode_id):'—' }}</b></div>
   <div class="fact"><small>外部规则 ID external_id</small><b>{{ detailSnapshot.external_id||'—' }}</b><small v-if="detailSnapshot.rule_id">规则 {{ short(detailSnapshot.rule_id) }}</small></div>
   <div class="fact"><small>环境 environment</small><b>{{ detailSnapshot.environment||'—' }}</b></div>
   <div class="fact"><small>目标 target_id</small><b :title="detailSnapshot.target_id">{{ detailSnapshot.target_id?short(detailSnapshot.target_id):'—' }}</b></div>
   <div class="fact"><small>指标 metric</small><b>{{ detailSnapshot.metric||'—' }}</b></div>
   <div class="fact"><small>级别 severity</small><b>{{ detailSnapshot.severity||'—' }}</b></div>
   <div class="fact"><small>告警值 value</small><b>{{ valueText(detailSnapshot.value) }}</b></div>
   <div class="fact"><small>发生时间 occurred_at</small><b>{{ stamp(detailSnapshot.occurred_at) }}</b></div>
   <div class="fact"><small>工作组 group_id</small><b>{{ groupName(detailSnapshot.group_id||runDetail.group_id) }}</b></div>
  </div>

  <h2>策略与匹配 policy</h2>
  <div class="facts">
   <div class="fact"><small>策略</small><b>{{ detailPolicy.name||runDetail.policy_name||'—' }}<template v-if="detailPolicy.id||runDetail.policy_id"> · {{ short(detailPolicy.id||runDetail.policy_id) }}</template></b></div>
   <div class="fact"><small>创建人</small><b :title="detailPolicy.creator">{{ detailPolicy.creator?short(detailPolicy.creator):'—' }}</b></div>
   <div class="fact"><small>匹配条件</small><b>{{ detailPolicy.id?matchSummary(detailPolicy):'—' }}</b></div>
   <div class="fact"><small>优先级</small><b>{{ detailPolicy.priority??'—' }}</b></div>
   <div class="fact"><small>冷却 / 限频</small><b>冷却 {{ duration(detailPolicy.cooldown_seconds) }} · 每小时最多 {{ detailPolicy.max_per_hour??'—' }} 次</b></div>
  </div>

  <h2>冻结处置计划 plan_summary</h2>
  <div class="stack">
   <div class="block-head">
    <b>{{ detailPlan.name||runDetail.template_name||'—' }} · V{{ runDetail.template_version??'—' }}</b>
    <span class="toolbar"><span class="tag">{{ detailPlan.risk||'—' }}</span><span class="tag">{{ engineLabel(detailPlan.engine) }}</span></span>
   </div>
   <p>动作：<code>{{ actionTextList(detailPlan.actions) }}</code></p>
   <p>后置检查：{{ checkText(detailPlan.checks) }}</p>
   <p>目标（{{ targetList(detailPlan.targets).length }} 台）：{{ targetSummary(detailPlan.targets,8) }}</p>
  </div>

  <h2>事件时间线 events</h2>
  <ol v-if="Array.isArray(runDetail.events)&&runDetail.events.length" class="timeline">
   <li v-for="(e,i) in runDetail.events" :key="e.id||i">
    <span class="dot"></span>
    <div>
     <b>{{ runStates[e.state]||e.state||'—' }}</b><small>{{ stamp(e.at) }} · {{ actorText(e.actor) }}</small>
     <p v-if="e.note">{{ e.note }}</p>
    </div>
   </li>
  </ol>
  <p v-else class="muted">暂无事件记录。</p>
 </div>
 <template #extra><button type="button" :disabled="runViewBusy===runDetail.id" @click="openRun(runDetail.id)"><RefreshCw :class="{spin:runViewBusy===runDetail.id}"/>刷新</button></template>
</Modal>
</template>
<style scoped>
.stack{min-width:0}
.spin{animation:spin 1s linear infinite}
@keyframes spin{to{transform:rotate(360deg)}}
.advice-title h2{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.advice-title h2 svg{color:var(--primary)}
.advice-title p{max-width:980px}
.advice-body{padding:0 21px 22px}
.advice-body h3{display:flex;align-items:center;gap:8px;flex-wrap:wrap;font-size:15px}
.advice-body h3 small{font-weight:400;font-size:12px}
.advice-body h3 svg{color:var(--primary);width:16px;height:16px}
.advice-form{gap:14px}
.advice-actions{align-items:center}
.advice-gentle{display:flex;gap:10px;align-items:flex-start;color:var(--text);background:var(--tint);border:1px solid var(--edge)}
.advice-gentle>svg{flex:none;margin-top:3px;color:var(--primary)}
.advice-gentle b{display:block;color:var(--ink)}
.advice-gentle p{font-size:13px;line-height:1.75}
.advice-gentle span{overflow-wrap:anywhere}
.advice-meta{display:flex;flex-wrap:wrap;gap:6px 14px;align-items:center;font-size:13px;color:var(--muted)}
.advice-meta b{color:var(--text);font-weight:550}
.advice-meta small{display:block;flex-basis:100%;font-size:12px}
.advice-lead{font-size:15px;line-height:1.8;color:var(--ink);font-weight:550}
.cause{border-left:3px solid var(--primary);background:var(--tint);border-radius:6px;padding:12px 14px;gap:7px}
.cause .block-head{padding:0;flex-wrap:wrap;gap:8px}
.cause p{font-size:13px;overflow-wrap:anywhere}
.cause small{font-size:12px;color:var(--muted);margin-right:4px}
.evidence-scroll{max-height:440px;overflow:auto}
.evidence-scroll thead th{position:sticky;top:0;z-index:1}
.runbooks{margin-top:4px}
.runbook{border:1px solid var(--edge);border-radius:9px;padding:13px 14px;gap:7px}
.runbook .block-head{padding:0;flex-wrap:wrap;gap:8px}
.runbook p{font-size:13px;overflow-wrap:anywhere}
.runbook>small{display:block}
.runbook-actions{align-items:center;gap:8px}
.runbook-actions small{flex:1;min-width:220px;font-size:12px}
.desc{max-width:260px;overflow:hidden;text-overflow:ellipsis}
.action-line{color:var(--text)}
.status-line{margin-bottom:4px}
.countdown{color:var(--green);font-variant-numeric:tabular-nums}
.countdown.overdue{color:var(--amber)}
.expired-text{color:var(--amber)}
.warn-text{color:var(--amber)}
.row-actions{display:flex;flex-wrap:wrap;align-items:center;gap:2px 7px}
.row-actions button{margin-left:0!important}
.clickable{cursor:pointer}
.runs-card{scroll-margin-top:88px}
.loading-inline{padding:26px 21px;min-height:0}
.facts{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:11px 18px}
.fact{display:grid;gap:3px;min-width:0;align-content:start}
.fact small{font-size:12px;color:var(--muted);overflow-wrap:anywhere}
.fact b{font-weight:550;overflow-wrap:anywhere;color:var(--ink)}
.fact a{font-size:13px}
.fact .inline{gap:5px}
.timeline{list-style:none;margin:0;padding:0;display:grid;gap:0}
.timeline li{display:flex;gap:11px;padding:0 0 14px;position:relative}
.timeline li:not(:last-child)::before{content:"";position:absolute;left:4px;top:14px;bottom:-2px;width:1px;background:var(--edge)}
.timeline .dot{width:9px;height:9px;border-radius:50%;background:var(--primary);margin-top:5px;flex:none}
.timeline b{font-weight:550}
.timeline p{font-size:13px;color:var(--text);margin-top:2px;overflow-wrap:anywhere}
.timeline small{display:inline;margin-left:6px}
.template-preview{border:1px solid var(--edge);border-radius:9px;padding:12px 14px;background:var(--tint);display:grid;gap:6px}
.template-preview p{font-size:13px;overflow-wrap:anywhere}
.template-preview .block-head{padding:0;flex-wrap:wrap;gap:8px}
.template-preview small{display:block;font-size:12px;overflow-wrap:anywhere}
.template-preview code{font-size:12px}
.full{grid-column:1/-1}
.fields>small.full{line-height:1.7}
@media(max-width:720px){
 .advice-body{padding:0 15px 16px}
 .advice-title p{font-size:12px}
 .advice-form .toolbar{align-items:flex-start}
}
</style>
