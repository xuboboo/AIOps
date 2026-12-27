<script setup lang="ts">
import {ref,onMounted,computed,watch} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import ModuleAccess from './ModuleAccess.vue'
import {guides,landing,starter} from '../modules/guide'
import {Database,RefreshCw,Network,Boxes,Plus,ArrowRight,KeyRound} from '@lucide/vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
import Modal from '../components/platform/Modal.vue'
import {auth,api,safe,post,put,sync,stamp,notify,type Row} from '../api/platformV1'
const status=ref<Row>(),catalog=ref<Row>(),nodes=ref<Row[]>([]),delivery=ref<Row[]>([]),unknown=ref<Row[]>([]),tab=ref('modules'),busy=ref(false),error=ref(false),form=ref<Row>()
const unknownForm=ref<Row>(),unknownAction=ref(''),unknownText=ref(''),unknownBusy=ref(false)
const route=useRoute(),router=useRouter(),target=ref('')
const modules=computed<Row[]>(()=> (catalog.value?.catalog.manifest||[]).map((m:Row)=>({...m,...status.value?.modules.find((s:Row)=>s.id===m.id)})).filter((m:Row)=>m.state).sort((a:Row,b:Row)=>a.order-b.order))
const pending=computed(()=>modules.value.filter(m=>m.state==='ready'&&!landing(m.id)&&starter(m).length))
function closeAccess(){
 target.value=''
 if(route.query.open)router.replace('/system')
}
const jobs=ref<Row[]>(),node=ref<Row>()
const inspect=(n:Row)=>safe(async()=>{jobs.value=await api('nodes/'+n.id+'/jobs');node.value=n})
const edit=(n:Row)=>form.value={id:n.id,targets:n.targets.join(','),region:n.region,capabilities:n.capabilities.join(','),capacity:n.capacity}
const result:Row={waiting:'排队',running:'执行中',cancelling:'取消中',unknown:'待核验',denied:'已拦截',partial:'部分完成',succeeded:'完成',failed:'失败',timeout:'超时',cancelled:'已取消'}
const states:Record<string,string>={ready:'就绪',disabled:'已停用',unavailable:'不可用'}
const pools:Record<string,string>={ops:'运维',build:'构建',release:'发布'}
async function load(){
 busy.value=true
 error.value=!await safe(async()=>{
  const [s,c,n,d,u]=await Promise.all([api<Row>('status'),api<Row>('module-catalog'),api<Row[]>('nodes'),api<Row>('delivery'),api<Row>('unknown?page_size=100')])
  status.value=s;catalog.value=c;nodes.value=n;delivery.value=d.modules||[];unknown.value=u.items||[]
 })
 busy.value=false
}
// Each module keeps its own outbox and reports its queue to the platform. An
// event that could not be handed over stays there; only an administrator can
// ask the module to put it back into the queue.
async function loadDelivery(){await safe(async()=>{delivery.value=(await api<Row>('delivery')).modules||[]})}
function openUnknown(u:Row,action:string){unknownForm.value=u;unknownAction.value=action;unknownText.value=''}
const unknownTitle=computed(()=>unknownAction.value==='propose'?'提交待核验事项证据':'复核待核验事项')
async function submitUnknown(){
 if(unknownBusy.value||!unknownForm.value)return
 const u=unknownForm.value,base='unknown/'+u.kind+'/'+encodeURIComponent(u.case_id)
 unknownBusy.value=true
 await safe(async()=>{
  if(unknownAction.value==='propose')await post(base+'/propose',{evidence:unknownText.value})
  else if(unknownAction.value==='approve')await post(base+'/approve',{evidence:unknownText.value,note:''})
  else await post(base+'/reject',{note:unknownText.value})
  unknownForm.value=undefined;unknownText.value='';await load()
  notify(unknownAction.value==='approve'?'已通过复核：占用与调度容量已释放':unknownAction.value==='reject'?'提案已驳回':'核验提案已提交，等待另一名管理员复核')
 })
 unknownBusy.value=false
}
function retry(m:Row){
 if(!confirm('将「'+(m.label||m.id)+'」的 '+m.dead+' 条死信重新排队？内容不被接受的事件会再次进入死信。'))return
 safe(async()=>{await post('delivery/'+m.id+'/retry');notify('已请求重投，模块会在下一次上报时执行');setTimeout(loadDelivery,6000)})
}
const waited=(seconds?:number|null)=>seconds==null?'—':seconds<120?Math.round(seconds)+' 秒前':seconds<7200?Math.round(seconds/60)+' 分钟前':Math.round(seconds/3600)+' 小时前'
function toggle(row:Row,isNode=false){
 const impact=isNode?'停用节点后不再领取新任务。':'停用即关闭模块入口和服务授权，进行中的任务可能需要人工核验。'
 if(!row.enabled||confirm(impact+'是否继续？'))safe(async()=>{await put((isNode?'nodes/':'modules/')+row.id,{enabled:!row.enabled});await sync();await load()})
}
function register(){safe(async()=>{
 const v=form.value!
 const {id,...rest}=v
 const data={...rest,targets:v.targets.split(',').map((t:string)=>t.trim()),capabilities:v.capabilities.split(',').map((t:string)=>t.trim())}
 if(id)await put('nodes/'+id+'/scope',data)
 else await post('nodes',data)
 form.value=undefined;await load()
})}
function fromLink(){
 const id=route.query.open
 if(id==='all'||modules.value.some(m=>m.id===id&&m.state==='ready'))target.value=String(id)
}
watch(()=>route.query.open,fromLink)
onMounted(async()=>{await load();fromLink()})
</script>
<template>
<PageHeader title="系统管理" description="从这里进入业务模块、配置组权限或管理执行节点。"><button v-if="modules.some(m=>m.state==='ready')" class="primary" @click="target='all'"><KeyRound/>开通业务入口</button><button :disabled="busy" @click="load"><RefreshCw/>刷新</button></PageHeader>
<Empty v-if="error" error/>
<template v-else-if="status&&catalog">
 <div class="grid third">
  <div class="card pad"><h3 class="inline"><Database/>PostgreSQL</h3><h1 class="mt">{{(status.database.bytes/1048576).toFixed(1)}} <small>MiB</small></h1><p class="muted">{{status.database.version}}</p></div>
  <div class="card pad"><h3 class="inline"><Boxes/>模块目录</h3><h1 class="mt">v{{catalog.catalog.version}}</h1><p class="muted">上次发布 {{stamp(catalog.catalog.installed_at)}}</p></div>
  <div class="card pad"><h3 class="inline"><Network/>执行节点</h3><h1 class="mt">{{nodes.filter(n=>n.online&&n.enabled).length}} <small>/ {{nodes.length}}</small></h1><p class="muted">在线且已启用</p></div>
 </div>
 <nav class="tabs mt"><button v-for="t in [['modules','模块管理'],['nodes','执行节点'],['unknown','待核验'],['delivery','投递状态']]" :key="t[0]" :class="{active:tab===t[0]}" @click="tab=t[0]">{{t[1]}}<template v-if="t[0]==='unknown'&&unknown.length"> · {{unknown.length}}</template></button></nav>
 <section class="card" v-if="tab==='modules'">
  <header class="block-head" v-if="modules.length"><div><h2>业务模块</h2><p class="muted">{{modules.filter(m=>landing(m.id)).length}} / {{modules.length}} 个模块已向你开放{{pending.length?'。服务就绪后，还需要为所在组开通业务入口。':'。点击模块名称进入业务页面。'}}</p></div>
   <router-link class="btn" to="/org/roles?tab=grants">管理组授权</router-link></header>
  <div class="table-wrap" v-if="status.modules.length"><table><thead><tr><th>模块</th><th>可以做什么</th><th>服务状态</th><th>业务入口</th><th>服务管理</th></tr></thead>
   <tbody><tr v-for="m in modules" :key="m.id"><td>
     <router-link v-if="landing(m.id)&&m.state==='ready'" :to="landing(m.id)"><strong>{{m.label}}</strong></router-link>
     <button class="link" v-else-if="m.state==='ready'&&starter(m).length" @click="target=m.id"><strong>{{m.label}}</strong></button>
     <strong v-else>{{m.label}}</strong><small>{{m.id}} · v{{m.version}}</small></td>
    <td>{{guides[m.id]?.first||m.label}}<small>依赖 {{['platform',...m.requires].join('、')}}</small></td>
    <td><span class="tag" :class="{ok:m.state==='ready',bad:m.state==='unavailable'}">{{states[m.state]}}</span></td>
    <td><span v-if="m.state!=='ready'" class="muted">{{m.enabled?'请检查服务':'请先启用'}}</span>
     <router-link v-else-if="landing(m.id)" class="inline" :to="landing(m.id)">进入模块 <ArrowRight/></router-link>
     <button v-else-if="starter(m).length" @click="target=m.id">开通入口</button>
     <router-link v-else to="/org/roles">配置权限</router-link></td>
    <td><button class="link" @click="toggle(m)">{{m.enabled?'停用':'启用'}}</button></td></tr></tbody></table></div>
  <Empty v-else title="尚未安装业务模块"/>
 </section>
 <section class="card" v-else-if="tab==='nodes'">
  <header class="block-head"><h2>执行节点</h2><button class="primary" @click="form={pool:'ops',capacity:1,region:'local'}"><Plus/>登记节点</button></header>
  <div class="table-wrap" v-if="nodes.length"><table><thead><tr><th>节点</th><th>用途</th><th>区域</th><th>能力</th><th>任务 / 并发</th><th>最近心跳</th><th>操作</th></tr></thead>
  <tbody><tr v-for="n in nodes" :key="n.id"><td><button class="link" @click="inspect(n)">{{n.name}}</button><small>{{n.os}} {{n.arch}} · {{n.version}}</small></td><td>{{pools[n.pool]}}</td><td>{{n.region}}</td><td>{{n.capabilities.join('、')}}</td>
   <td>{{n.running}} / {{n.capacity}}</td><td>{{stamp(n.heartbeat)}} <span v-if="!n.online" class="tag warn">离线</span></td>
   <td><button v-if="!n.enabled" class="link" @click="edit(n)">调整</button><button class="link" @click="toggle(n,true)">{{n.enabled?'停用':'启用'}}</button></td></tr></tbody></table></div>
  <Empty v-else hint="请先为专用执行角色部署服务身份。"/>
 </section>
 <section class="card" v-else-if="tab==='delivery'">
  <header class="block-head"><div><h2>审计与事件投递</h2><p class="muted">各模块每 5 秒上报一次本地队列，操作审计经该队列转交平台。重试若干次后仍未送达的事件成为死信并保留在模块的队列里，不会静默丢失。</p></div><button @click="loadDelivery"><RefreshCw/>刷新</button></header>
  <div class="table-wrap" v-if="delivery.length"><table><thead><tr><th>模块</th><th>上报</th><th>待投递</th><th>最早等待</th><th>死信</th><th>失败的通知</th><th>最近死信</th><th>操作</th></tr></thead>
   <tbody><tr v-for="m in delivery" :key="m.id"><td>{{m.label||m.id}}<small>{{m.id}}</small></td>
    <td><span class="tag" :class="{ok:m.state==='ready',bad:m.state!=='ready'}">{{m.state==='ready'?'正常':'30 秒内未上报'}}</span><small v-if="m.reported_at">{{stamp(m.reported_at)}}</small></td>
    <td>{{m.pending??'—'}}</td><td>{{waited(m.oldest_seconds)}}</td>
    <td><span class="tag" :class="{bad:m.dead>0}">{{m.dead??'—'}}</span></td><td>{{m.failed_notices??'—'}}</td>
    <td><small v-for="s in m.samples||[]" :key="s.event_id">{{s.type}} · {{stamp(s.occurred_at)}} · {{s.attempts}} 次<template v-if="s.last_error"> · {{s.last_error}}</template></small><span v-if="!m.samples?.length">—</span></td>
    <td><button v-if="m.dead>0" class="link" :disabled="m.requeue" @click="retry(m)">{{m.requeue?'等待模块领取':'重投'}}</button></td></tr></tbody></table></div>
  <Empty v-else hint="没有已启用的模块。"/>
 </section>
 <section class="card" v-else-if="tab==='unknown'">
  <header class="block-head"><div><h2>待核验的占用与任务</h2><p class="muted">租约过期或执行结果未知后，占用/节点容量不会自动释放。须先由一名管理员提交现场核验证据，再由另一名管理员复核通过；任务原结果保持未知，不伪造成功或失败。</p></div><button @click="load"><RefreshCw/>刷新</button></header>
  <div class="table-wrap" v-if="unknown.length"><table><thead><tr><th>类型</th><th>模块 / 任务</th><th>占用范围</th><th>进入待核验</th><th>核验提案</th><th>操作</th></tr></thead>
   <tbody><tr v-for="u in unknown" :key="u.kind+':'+u.case_id"><td><span class="tag warn">{{u.kind==='occupancy'?'资源占用':'执行任务'}}</span></td>
    <td><strong>{{u.module}}</strong><small>{{u.job_id}}</small></td>
    <td><small v-for="s in u.scopes||[]" :key="s">{{s}}<br/></small><small v-if="u.reason" class="muted">原因：{{u.reason}}</small></td>
    <td>{{stamp(u.since)}}</td>
    <td><template v-if="u.review_id"><strong>{{u.proposed_by_name||u.proposed_by}}</strong><small>{{stamp(u.proposed_at)}}</small><small>{{u.evidence}}</small></template><span v-else class="muted">尚无提案</span></td>
    <td><template v-if="!u.review_id"><button class="link" @click="openUnknown(u,'propose')">提交核验提案</button></template>
     <template v-else-if="u.proposed_by===auth.user?.id"><span class="muted">等待另一名管理员复核</span></template>
     <template v-else><button class="link" @click="openUnknown(u,'approve')">复核通过并释放</button><button class="link" @click="openUnknown(u,'reject')">驳回</button></template></td></tr></tbody></table></div>
  <Empty v-else title="当前没有待核验的事项" hint="占用租约过期或执行结果未知时，会汇总到这里等待双人核验。"/>
 </section>
</template>
<ModuleAccess v-if="target" :target="target" :modules="modules" @close="closeAccess"/>
<Modal v-if="node&&jobs" :title="node.name+' · 任务摘要'" readonly wide @close="node=undefined">
 <div class="stack">
  <p>{{node.region}} · {{node.targets.length}} 个允许目标 · 最近 100 项任务</p>
  <div class="toolbar"><span class="tag" v-for="(v,k) in node.tools" :key="k">{{k}} · {{v}}</span></div>
  <div v-if="jobs.length" class="table-wrap"><table><thead><tr><th>模块</th><th>状态</th><th>时间</th><th>请求编号</th></tr></thead>
   <tbody><tr v-for="j in jobs" :key="j.job_id"><td>{{j.module}}</td><td>{{result[j.state]}}</td><td>{{stamp(j.created_at)}}</td><td>{{j.request_id}}</td></tr></tbody>
  </table></div>
  <Empty v-else title="暂无任务"/>
 </div>
</Modal>
<Modal v-if="form" :title="form.id?'调整节点范围':'登记节点'" @close="form=undefined" @submit="register">
 <div class="stack"><label v-if="!form.id">节点名称<input required v-model="form.name"/></label>
 <label v-if="!form.id">执行身份名称<input required v-model="form.service"/></label>
 <div class="fields"><label v-if="!form.id">执行池<select v-model="form.pool"><option v-for="(v,k) in pools" :key="k" :value="k">{{v}}</option></select></label>
 <label>网络区域<input required v-model="form.region"/></label>
 <label>能力（逗号分隔）<input required v-model="form.capabilities"/></label><label>最大并发<input required min="1" max="128" type="number" v-model.number="form.capacity"/></label></div>
 <label>目标或项目 UUID（逗号分隔）<textarea required v-model="form.targets"/></label></div>
</Modal>
<Modal v-if="unknownForm" :title="unknownTitle" :busy="unknownBusy" :confirm="unknownAction==='approve'?'通过并释放':unknownAction==='reject'?'驳回提案':'提交提案'" @close="unknownForm=undefined" @submit="submitUnknown">
 <div class="stack"><p class="muted">{{unknownForm.module}} · {{unknownForm.job_id}}</p><p class="muted">范围：{{(unknownForm.scopes||[]).join('、')}}</p>
  <p v-if="unknownAction==='approve'" class="warning">确认后：该任务关联的占用与 unknown 调度容量会释放，任务原记录仍为“待核验”，不会改成成功/失败。提交人不能复核自己的提案。</p>
  <label>{{unknownAction==='reject'?'驳回原因':'现场核验证据'}}<textarea required v-model.trim="unknownText" rows="5" maxlength="2000" placeholder="填写已核实的现场状态、只读证据或操作依据；不要写入密码、令牌或原文日志"></textarea></label></div>
</Modal>
</template>
