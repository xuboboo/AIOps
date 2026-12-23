<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {ArrowUpRight,ArrowRight,Server,TriangleAlert,Activity,BookOpenText,ClipboardList,Workflow,ShieldCheck,RefreshCw,Boxes,UsersRound,KeyRound,ChevronRight,Check,Clock3,Radio} from '@lucide/vue'
import {api,auth,base,stamp,sync,report,type Row} from '../api/platformV1'
import {landing} from '../modules/guide'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
const severity:Record<string,string>={critical:'紧急',error:'严重',warning:'警告',info:'提示'}
const queues:Record<string,string>={unassigned:'待领取',assigned:'分派给我',confirm:'待我确认'}
const cards=[
 {id:'asset',label:'受管主机',path:'servers',page:'inventory',icon:Server,color:'blue'},
 {id:'alert',label:'活动故障',path:'incidents?state=active',page:'incidents',icon:TriangleAlert,color:'orange'},
 {id:'observability',label:'监控对象',path:'monitors',page:'infrastructure',icon:Activity,color:'green'},
 {id:'alert',label:'告警规则',path:'rules',page:'rules',icon:Radio,color:'violet'},
 {id:'automation',label:'作业模板',path:'templates',page:'templates',icon:Workflow,color:'blue'},
 {id:'knowledge',label:'知识库',path:'libraries',page:'home',icon:BookOpenText,color:'green'}
]
const metrics=ref<Row>({}),status=ref<Row>(),history=ref<Row[]>([]),incidents=ref<Row[]>([]),tickets=ref<Row[]>([])
const updated=ref(''),busy=ref(false),errors=ref<string[]>([]),auditFailed=ref(false)
const shortcuts=[
 {to:'/org/members',icon:UsersRound,text:'管理成员',desc:'添加同事并分配所属组'},
 {to:'/org/roles',icon:KeyRound,text:'配置授权',desc:'选择组、允许的操作与资源'},
 {to:'/system',icon:Boxes,text:'进入业务模块',desc:'开通入口或进入业务页面'}
]
const routeFor=(id:string)=>landing(id)
function exactRoute(id:string,page:string){
 return auth.nav.some(n=>n.module===id&&n.path===page)?'/'+id+'/'+page:''
}
const healthy=computed(()=>status.value?.modules.filter((m:Row)=>m.state==='ready').length)
const newOrg=computed(()=>!auth.nav.length)
async function reload(){
 if(busy.value)return
 busy.value=true;errors.value=[];metrics.value={};status.value=undefined;history.value=[];incidents.value=[];tickets.value=[];auditFailed.value=false
 try{
  await sync()
  const tasks=cards.filter(card=>exactRoute(card.id,card.page)).map(async card=>{
   try{
    const res=await api(base(card.id)+card.path)
    if(typeof res.total!=='number')throw new Error()
    metrics.value[card.label]=res.total
    if(card.label==='活动故障')incidents.value=res.items.slice(0,5)
   }catch{errors.value.push(card.label)}
  })
  if(routeFor('itsm'))tasks.push(api(base('itsm')+'tickets?pending=1').then(v=>tickets.value=v.items.slice(0,5)).catch(()=>errors.value.push('我的待办')))
  if(auth.user?.admin){
   tasks.push(api('status').then(v=>status.value=v).catch(()=>errors.value.push('系统状态')))
   tasks.push(api('audit?page_size=5').then(v=>history.value=v.items).catch(()=>{auditFailed.value=true;errors.value.push('最近操作')}))
  }
  await Promise.all(tasks)
  updated.value=new Date().toLocaleTimeString('zh-CN',{hour12:false})
 }catch(e){report(e)}finally{busy.value=false}
}
const labels:Record<string,string>={'auth.login':'登录平台','auth.refresh':'续期会话','auth.logout':'退出登录','role.create':'新增角色','binding.create':'授予组权限','group.create':'新建组织分组','binding.revoke':'撤销组授权','server.create':'登记服务器','user.create':'新增成员','settings.update':'更新通用设置','policy.update':'修改首次读取策略','module.toggle':'切换模块状态','group.open_modules':'开通业务入口','resource.grant':'设置操作权限','account.list':'查看账号关联','environment.list':'查询环境','collection.list':'查询资源集合','server.list':'查看服务器','business.list':'查看业务系统','library.list':'查询知识库','monitor.list':'查看监控对象','incident.list':'查看告警','ticket.list':'查看工单','template.list':'查看作业模板','project.list':'查看项目','analysis.list':'查看分析记录'}
onMounted(reload)
</script>
<template>
<PageHeader title="工作台" :description="(auth.user?.display_name||'')+'，欢迎回来。以下为当前账号可见的运维数据。'">
 <span class="muted inline" v-if="updated"><Clock3/>{{updated}} 更新</span>
 <button :disabled="busy" @click="reload"><RefreshCw :class="{spin:busy}"/>刷新</button>
</PageHeader>
<div class="warning" v-if="errors.length">部分数据不可用（{{errors.join('、')}}），请检查模块或稍后刷新。</div>
<div class="card onboard" v-if="newOrg&&auth.user?.admin">
 <div class="block-head"><div><h2>开始使用 AIOps</h2><p>先为所在组开通业务入口。完成后，左侧就能进入资产台账、知识库、工单等业务页面。</p></div>
 <router-link to="/system?open=all" class="btn primary">开通业务入口 <ArrowRight/></router-link></div>
 <div class="quick-grid"><router-link v-for="item in shortcuts" :key="item.to" :to="item.to">
 <span class="tile"><component :is="item.icon"/></span><span><strong>{{item.text}}</strong><small>{{item.desc}}</small></span><ChevronRight/></router-link></div>
</div>
<div class="notice" v-else-if="newOrg">当前账号尚未获得业务模块权限，请联系组织管理员分配。</div>
<div v-if="!newOrg" class="metrics">
 <component :is="exactRoute(c.id,c.page)?'router-link':'div'" :to="exactRoute(c.id,c.page)" v-for="c in cards" :key="c.label" class="card metric">
  <div class="row"><span :class="'tile '+c.color"><component :is="c.icon"/></span>{{c.label}}<ArrowUpRight v-if="exactRoute(c.id,c.page)" class="corner"/></div>
  <b>{{metrics[c.label]??'—'}}</b><small v-if="metrics[c.label]==null">{{busy?'正在读取':exactRoute(c.id,c.page)?'数据不可用':'未开放'}}</small>
 </component>
</div>
<div class="dash-columns" v-if="!newOrg||auth.user?.admin">
 <div class="stack">
  <section class="card" v-if="!newOrg">
   <header class="block-head"><h2 class="inline"><TriangleAlert/>活动故障</h2><router-link v-if="exactRoute('alert','incidents')" :to="exactRoute('alert','incidents')" class="inline">查看全部 <ArrowRight/></router-link></header>
   <div class="table-wrap" v-if="incidents.length"><table><thead><tr><th>故障</th><th>等级</th><th>最近更新</th></tr></thead>
   <tbody><tr v-for="i in incidents" :key="i.id"><td><router-link :to="{path:'/alert/incidents',query:{id:i.id,episode:i.episode.id}}">{{i.name}}</router-link><small>{{i.environment}} · {{i.metric}}</small></td><td><span class="tag" :class="i.episode.severity==='critical'?'bad':'warn'">{{severity[i.episode.severity]||i.episode.severity}}</span></td><td>{{stamp(i.episode.last_seen)}}</td></tr></tbody></table></div>
   <Empty v-else :title="errors.includes('活动故障')?'数据不可用':exactRoute('alert','incidents')?'暂无活动故障':'告警模块未开放'" :error="errors.includes('活动故障')"/>
  </section>
  <section class="card" v-if="routeFor('itsm')">
   <header class="block-head"><h2 class="inline"><ClipboardList/>工单待办</h2><router-link to="/itsm/tickets?tab=pending" class="inline">前往处理 <ArrowRight/></router-link></header>
   <router-link class="list-item todo" v-for="ticket in tickets" :key="ticket.id" :to="{path:'/itsm/tickets',query:{tab:'pending',id:ticket.id}}"><span><strong>{{ticket.title}}</strong><small>{{ticket.number}} · {{stamp(ticket.updated_at)}}</small></span><span class="tag warn">{{queues[ticket.queue]||'待处理'}}</span></router-link>
   <Empty v-if="!tickets.length" :error="errors.includes('我的待办')"/>
  </section>
  <section class="card" v-if="auth.user?.admin">
   <header class="block-head"><h2 class="inline"><ShieldCheck/>最近操作</h2><router-link to="/security?tab=audit" class="inline">全部审计 <ArrowRight/></router-link></header>
   <div class="table-wrap" v-if="history.length"><table><thead><tr><th>操作</th><th>来源</th><th>结果</th><th>时间</th></tr></thead>
    <tbody><tr v-for="event in history" :key="event.event_id"><td>{{labels[event.action]||event.action}}</td><td>{{event.module}}</td><td><span class="tag" :class="event.result==='allowed'?'ok':'bad'">{{event.result==='allowed'?'成功':event.result==='denied'?'已拒绝':'失败'}}</span></td><td>{{stamp(event.occurred_at)}}</td></tr></tbody>
   </table></div><Empty v-else :error="auditFailed"/>
  </section>
 </div>
 <section class="card" v-if="auth.user?.admin">
  <header class="block-head"><h2 class="inline"><Activity/>模块运行状态</h2><router-link to="/system" class="inline">详情 <ArrowRight/></router-link></header>
  <template v-if="status?.modules?.length">
   <div class="capacity"><b>{{healthy}}<small> / {{status.modules.length}}</small></b><span>模块就绪</span><div class="bar"><i v-for="m in status.modules" :key="m.id" :class="m.state"></i></div></div>
   <router-link class="list-item module-line" v-for="m in status.modules" :key="m.id" :to="m.state==='ready'?(routeFor(m.id)||'/system?open='+m.id):'/system'"><span class="inline">{{m.label}}<ChevronRight/></span><span :class="['status',m.state]"><i/>{{m.state==='ready'?(routeFor(m.id)?'进入':'开通入口'):m.state==='disabled'?'已停用':'不可用'}}</span></router-link>
  </template>
  <Empty v-else :title="status?'尚未安装业务模块':busy?'正在读取':'数据不可用'" :error="!busy&&!status"/>
 </section>
 <section class="card" v-else><header class="block-head"><h2>业务入口</h2></header><router-link class="list-item" v-for="n in auth.nav" :key="n.path" :to="'/'+n.module+'/'+n.path">{{n.module_label}} · {{n.label}}<ChevronRight/></router-link></section>
</div>
</template>
<style scoped>
.onboard{margin-bottom:20px;padding:4px 3px 20px;overflow:hidden;background:linear-gradient(105deg,var(--paper) 45%,var(--soft))}
.quick-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));padding:0 22px;gap:16px}
.quick-grid a,.list-item{display:flex;align-items:center;color:var(--text);gap:12px}
.quick-grid a{padding:15px;border:1px solid var(--edge);border-radius:10px;background:var(--paper)}.quick-grid a:hover,.metric[href]:hover{border-color:#90b3ec;box-shadow:0 2px 12px #1c60db0d}
.todo strong{font-weight:500;color:var(--primary)}
.todo small{display:block;margin-top:4px}
.todo:hover strong{text-decoration:underline}
.todo .tag{flex:none}
.quick-grid strong{font-weight:550}.quick-grid small{display:block;font-size:12px;margin-top:3px}
.quick-grid a>svg,.corner{margin-left:auto;color:var(--muted);width:15px}
.metrics{display:grid;grid-template-columns:repeat(6,minmax(0,1fr));gap:13px;margin-bottom:19px}
.metric{padding:17px;margin:0!important;color:var(--text);font-size:13px}
.metric b,.capacity b{font-size:29px;display:inline-block;line-height:1.3;color:var(--ink);margin:14px 8px 0 0;font-weight:600;font-variant-numeric:tabular-nums}
.metric small{font-size:11px}.tile{display:grid;place-items:center;border-radius:9px;width:34px;height:34px;background:var(--soft);color:var(--primary);flex:none}.tile svg{width:18px;height:18px}
.tile.orange{color:#de823e;background:#ff962c18}.tile.green{color:var(--green);background:#009d9020}.tile.violet{color:#8b69dc;background:#9b64ff1c}
.dash-columns{display:grid;grid-template-columns:minmax(0,1.85fr) minmax(280px,1fr);gap:18px;align-items:start;margin-top:19px}
.dash-columns .stack{gap:18px}.block-head a{font-size:12px}.block-head a svg{width:14px}
.list-item{margin:0 21px;padding:11px 0;border-top:1px solid var(--edge);justify-content:space-between;font-size:13px}
.capacity{padding:0 21px 19px;color:var(--muted);font-size:12px}.capacity b{margin-top:0}
.bar{display:flex;gap:4px;margin-top:12px}.bar i{flex:1;height:6px;border-radius:3px}
.status{font-size:12px;color:var(--muted);display:flex;gap:7px;align-items:center}
.module-line:hover,.module-line:hover .status{color:var(--primary)}
.status i{width:7px;height:7px;border-radius:50%}
.bar i,.status i{background:#9baaaf}.bar i.ready,.ready i{background:#18af90}.bar i.unavailable,.unavailable i{background:#d15b65}
.spin{animation:rotate 1.2s linear infinite}@keyframes rotate{to{transform:rotate(1turn)}}
@media(max-width:1360px){.metrics{grid-template-columns:repeat(3,minmax(0,1fr))}.quick-grid a{padding:12px}.quick-grid{gap:10px}}
@media(max-width:1010px){.dash-columns{grid-template-columns:1fr}.quick-grid{grid-template-columns:1fr}}
@media(max-width:640px){.metrics{grid-template-columns:1fr 1fr;gap:10px}.metric{padding:13px}.metric .corner{display:none}.metric .row{gap:6px}.quick-grid{padding:0 14px}}
</style>
