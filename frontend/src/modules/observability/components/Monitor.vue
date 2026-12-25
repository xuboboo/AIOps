<script setup lang="ts">
import {useRoute} from 'vue-router'
import {ref,computed,onMounted} from 'vue'
import {Activity,Plus,RefreshCw,Settings,Search,Link2} from '@lucide/vue'
import {safe,api,post,put,all,stamp,short,createGroups,can,auth,base,query,sync,notify,ApiError,type Row} from '../../../api/platformV1'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Modal from '../../../components/platform/Modal.vue'
import Empty from '../../../components/platform/Empty.vue'
import Pager from '../../../components/platform/Pager.vue'
import Trend from './Trend.vue'
const {page}=defineProps<{page:string}>()
const route=useRoute()
const root=base('observability')
const titles:Row={overview:'监控概览',infrastructure:'基础设施',instances:'监控管理',availability:'域名与可用性',models:'模型观测'}
const hints:Row={overview:'查看当前授权范围内的采样时间、采集状态和趋势',infrastructure:'把已登记的资产绑定到监控实例',instances:'核验监控后端、连接授权与存储身份',availability:'对已审批的 HTTPS 目标执行只读检查',models:'独立查看 GPU 与推理服务的运行指标'}
const states:Row={active:'启用',excluded:'不需要监控',disabled:'已停用',unavailable:'数据不可用',no_data:'暂无数据',partial:'存在采样缺口',fresh:'数据新鲜',stale:'断采',unconfigured:'当时未配置',loading:'查询中'}
const kind=page==='instances'?'instance':page==='availability'?'probe':'monitor'
const groups=computed(()=>createGroups('observability.'+kind+'.create'))
const dialog=ref(''),form=ref<Row>({}),busy=ref(false),failure=ref(false),metrics=ref<Row>({}),q=ref(''),period=ref(60)
const data=ref<Row>({items:[],page:1,page_size:10,total:0}),instances=ref<Row[]>([]),assets=ref<Row[]>([]),connections=ref<Row[]>([])
const results=ref<Row>({}),chosen=ref<Row>(),reading=ref<Row>(),metric=ref(''),fetching=ref(false)
const isMonitor=kind==='monitor'
const showStatus=page==='overview'||page==='models'
const providers:Row={prometheus:'Prometheus',signoz:'SigNoz',langfuse:'Langfuse',probe:'HTTPS 目标'}
const modalNames:Row={usage:'Langfuse · 最近一小时',instance:'登记监控实例',monitor:'绑定监控对象',probe:'登记探测目标',trend:'指标趋势',config:'采集配置',check:'探测结果',state:'调整监控状态',verify:'后端身份'}
const targets=computed(()=>assets.value.filter(v=>instances.value.find(i=>i.id===form.value.instance_id)?.group_id===v.group_id&&v.state==='active'&&can('observability.'+v.kind+'.read',v.id)))
const selected=computed(()=>connections.value.find(v=>v.id===form.value.connection_id))
const options=(v:Row)=>Object.keys(metrics.value).filter(k=>{
 if(v.data.provider==='langfuse')return false
 const desc=metrics.value[k]
 if(desc.kind==='signoz')return v.data.provider==='signoz'&&page!=='models'
 if(desc.kind==='gpu')return v.data.target_kind==='server'&&can('observability.server.gpu',v.data.target_id)
 return page!=='models'&&desc.kind===v.data.target_kind
})
let generation=0
async function request(v:Row,key:string,minutes:number){
 if(v.data.provider==='langfuse'&&v.state==='active'){
  try{
   const u=await api(root+'monitors/'+v.id+'/usage')
   if(u.usage.count_count==null)return {status:'unconfigured'}
   return {status:'fresh',unit:'次 / 小时',summary:{last:u.usage.count_count,last_at:u.until}}
  }catch{return {status:'unavailable'}}
 }
 if(!key||v.state!=='active')return {status:key?v.state:'unconfigured'}
 const frozen=route.query.monitor===v.id&&route.query.until&&route.query.from
 const until=frozen?new Date(String(route.query.until)):new Date()
 try{
  return await api(root+'monitors/'+v.id+'/window?'+query({metric:key,from:frozen?route.query.from:new Date(until.getTime()-minutes*60000).toISOString(),until:until.toISOString(),as_of:frozen?until.toISOString():undefined}))
 }catch(e){return {status:'unavailable',trace:e instanceof ApiError?e.trace:undefined}}
}
async function load(n=1){
 const current=++generation
 results.value={}
 failure.value=!await safe(async()=>{
  const out=await api(root+kind+'s?'+query({q:q.value,page:n,page_size:10}))
  if(current!==generation)return
  data.value=out
  if(showStatus){
   for(let i=0;i<out.items.length;i+=3){
    if(current!==generation)break
    await Promise.all(out.items.slice(i,i+3).map(async(v:Row)=>{
      const entry=await request(v,options(v)[0],period.value)
      if(current===generation)results.value[v.id]=entry
    }))
   }
  }
 })
}
function open(key:string,value:Row={}){form.value=value;dialog.value=key}
function channels(){
 form.value.connection_id='';connections.value=[]
 return safe(async()=>{connections.value=(await api<Row[]>(root+'connections?group='+form.value.group_id)).filter(v=>v.healthy&&(kind==='probe'?v.provider==='probe':v.provider!=='probe'&&providers[v.provider]))})
}
async function add(){
 if(isMonitor){
  open(kind,{interval_seconds:15})
  await safe(async()=>{
   instances.value=(await all(root+'instances')).filter(v=>v.state==='active'&&groups.value.some(g=>g.id===v.group_id))
   assets.value=await all(base('asset')+'resources')
   form.value.instance_id=instances.value[0]?.id
  })
 }else{
  open(kind,{group_id:groups.value[0].id,environment:kind==='probe'?'测试':undefined})
  await channels()
 }
}
async function submit(){
 busy.value=true
 await safe(async()=>{
  if(dialog.value==='state'){
   await put(root+'monitors/'+form.value.id,{state:form.value.state,revision:form.value.revision})
  }else await post(root+kind+'s',{...form.value,provider:kind==='instance'?selected.value?.provider:undefined})
  await sync();dialog.value='';notify('已保存');await load()
 })
 busy.value=false
}
function inspect(v:Row){
 if(isMonitor&&v.data.provider==='langfuse'){
  safe(async()=>{open('usage',await api(root+'monitors/'+v.id+'/usage'))})
  return
 }
 if(kind==='instance')safe(async()=>open('verify',await api(root+'instances/'+v.id)) as any)
 else if(kind==='probe')safe(async()=>open('check',await post(root+'probes/'+v.id+'/check')) as any)
 else{chosen.value=v;metric.value=options(v)[0];open('trend');trend()}
}
function config(v:Row){safe(async()=>{open('config',await api(root+'monitors/'+v.id+'/configuration'))})}
async function trend(){
 reading.value=undefined;fetching.value=true
 const v=chosen.value,k=metric.value
 if(v){
  const out=await request(v,k,period.value)
  if(k===metric.value&&v===chosen.value)reading.value=out
 }
 fetching.value=false
}
onMounted(async()=>{
 if(isMonitor)await safe(async()=>{metrics.value=await api(root+'metrics')})
 await load()
 if(isMonitor&&route.query.monitor){
  await safe(async()=>{
   const v=await api(root+'monitors/'+encodeURIComponent(String(route.query.monitor)))
   chosen.value=v
   metric.value=String(route.query.metric||options(v)[0])
   open('trend')
   await trend()
  })
 }
})
</script>
<template>
<PageHeader :title="titles[page]" :description="hints[page]">
 <button @click="load(data.page)"><RefreshCw/>刷新</button>
 <button v-if="groups.length&&!showStatus" class="primary" @click="add"><Plus/>{{modalNames[kind]}}</button>
</PageHeader>
<div class="stack">
 <p v-if="page==='models'" class="notice">运行指标仅在获授权且已采集时提供。Langfuse 按监控绑定统计最近一小时调用量、Token 和费用。</p>
 <section class="card">
  <form class="toolbar pad" @submit.prevent="load()">
   <div class="input-wrap"><Search/><input type="search" placeholder="按名称搜索" v-model="q"></div>
   <select v-if="showStatus" v-model.number="period" aria-label="观测窗口" @change="load()">
    <option v-for="v in [15,60,360,1440]" :key="v" :value="v">最近 {{v>=60?v/60+' 小时':v+' 分钟'}}</option>
   </select>
   <button>查询</button>
  </form>
  <Empty v-if="failure" error/>
  <Empty v-else-if="!data.total" title="暂无授权对象" :hint="kind==='instance'?'需先在连接管理中登记经审批的后端。':'请核对监控绑定及相关对象授权。'"/>
  <div v-else class="table-wrap">
   <table><thead><tr>
    <th>名称</th><th>来源</th><th v-if="isMonitor">采集间隔</th><th>状态</th>
    <template v-if="showStatus"><th>最新样本</th><th>采样时间</th></template>
    <template v-if="kind==='instance'"><th>监控对象</th><th>核验时间</th></template>
    <th>操作</th>
   </tr></thead>
   <tbody><tr v-for="v in data.items" :key="v.id">
    <td><b>{{v.name}}</b><small>{{v.data.environment}} · {{short(v.id)}}</small></td>
    <td>{{providers[v.data.provider]}}<small v-if="isMonitor">{{short(v.data.instance_id)}}</small></td>
    <td v-if="isMonitor">{{v.data.interval_seconds}} 秒</td>
    <td><span class="tag" :class="{ok:results[v.id]?.status==='fresh'}">{{states[showStatus?results[v.id]?.status||'loading':v.state]}}</span></td>
    <template v-if="showStatus">
     <td>{{results[v.id]?.summary?.last??'—'}} {{results[v.id]?.unit}}<small>{{metrics[results[v.id]?.metric]?.name}}</small></td>
     <td>{{stamp(results[v.id]?.summary?.last_at)}}</td>
    </template>
    <template v-if="kind==='instance'"><td>{{v.data.monitors}}</td><td>{{stamp(v.data.verified_at)}}</td></template>
    <td><div class="toolbar">
     <button class="link" @click="inspect(v)"><Activity/>{{isMonitor?(v.data.provider==='langfuse'?'调用与费用':'趋势'):kind==='instance'?'核验身份':'检查'}}</button>
     <template v-if="isMonitor&&can('observability.monitor.manage',v.id)">
      <button class="icon" v-if="v.data.provider==='prometheus'" title="采集配置" @click="config(v)"><Link2/></button>
      <button class="icon" title="调整状态" @click="open('state',{id:v.id,state:v.state,revision:v.revision})"><Settings/></button>
     </template>
    </div></td>
   </tr></tbody></table>
  </div>
  <Pager :page="data.page" :size="data.page_size" :total="data.total" @change="load"/>
 </section>
</div>

<Modal v-if="dialog" :title="modalNames[dialog]" :busy="busy" :wide="dialog==='trend'" :readonly="['trend','verify','check','config','usage'].includes(dialog)" @close="dialog=''" @submit="submit">
 <div class="stack" v-if="dialog==='trend'&&chosen">
  <div class="toolbar">
   <select v-model="metric" aria-label="指标" @change="trend"><option v-for="k in options(chosen)" :key="k" :value="k">{{metrics[k].name}}（{{metrics[k].unit}}）</option></select>
   <select v-if="!route.query.until" aria-label="窗口" v-model.number="period" @change="trend"><option v-for="v in [15,60,360,1440]" :key="v" :value="v">{{v}} 分钟</option></select>
   <span class="tag">{{states[reading?.status||'loading']}}</span>
   <router-link v-if="metric&&can('aiops.group.analyze',chosen.group_id)" :to="{path:'/aiops/assistant',query:{monitor:chosen.id,metric}}">只读分析</router-link>
  </div>
  <small v-if="route.query.until">按分析截止时间回放 · {{stamp(String(route.query.until))}}</small>
  <Trend v-if="reading?.summary" :data="reading" :key="reading.as_of"/>
  <Empty v-else :error="reading?.status==='unavailable'" :title="fetching?'正在读取…':states[reading?.status]" :hint="reading?.trace?'请求编号 '+reading.trace:'仅显示当前授权范围内的已验证样本'"/>
 </div>
 <div class="stack" v-else-if="dialog==='monitor'">
  <label>实例<select required v-model="form.instance_id" @change="form.target_id=undefined"><option v-for="i in instances" :key="i.id" :value="i.id">{{i.name}}</option></select></label>
  <label>同组资产<select required v-model="form.target_id"><option v-for="a in targets" :key="a.id" :value="a.id">{{a.name}} · {{a.data.environment}}</option></select></label>
  <label>采样间隔（秒）<input required type="number" min="5" max="3600" v-model.number="form.interval_seconds"></label>
  <p class="notice">绑定后，需单独授权采集和访问动作。此操作不会在目标主机安装软件。</p>
 </div>
 <div class="stack" v-else-if="dialog==='instance'||dialog==='probe'">
  <label>名称<input required v-model.trim="form.name"></label>
  <label>归属组<select v-model="form.group_id" @change="channels"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>已经测试的连接<select required v-model="form.connection_id"><option value="">选择连接</option><option v-for="v in connections" :key="v.id" :value="v.id">{{v.name}} · {{providers[v.provider]}}</option></select></label>
  <label v-if="dialog==='probe'">环境<input required v-model="form.environment"></label>
  <p class="notice">只显示本组有权使用、已登记模块引用且连通性测试通过的目标。探测只在手动点击时执行，平台不定时运行。</p>
 </div>
 <label v-else-if="dialog==='state'">状态<select v-model="form.state"><option value="active">启用</option><option value="disabled">停用</option><option value="excluded">不需要监控</option></select></label>
 <div class="stack" v-else-if="dialog==='check'"><h2>HTTPS {{form.http_status}}</h2><p>首字节 {{form.ttfb_ms}} ms · 总耗时 {{form.elapsed_ms}} ms</p>
  <p>证书有效期至 {{stamp(form.certificate_expires_at)}}</p><small>检查时间 {{stamp(form.at)}}，代表当前探测点的访问情况。</small></div>
 <div class="stack" v-else-if="dialog==='usage'">
  <p>{{stamp(form.from)}} 至 {{stamp(form.until)}}</p>
  <p>观测名称　{{form.name}}</p>
  <p v-if="form.usage.count_count==null" class="notice">暂无匹配的观测。请在埋点中设置上述观测名称。</p>
  <template v-else>
   <p>调用次数　{{form.usage.count_count}}</p>
   <p>输入 Token　{{form.usage.sum_inputTokens??'未上报'}}</p>
   <p>输出 Token　{{form.usage.sum_outputTokens??'未上报'}}</p>
   <p>总费用　{{form.usage.sum_totalCost??'未上报'}}</p>
  </template>
 </div>
 <div class="stack" v-else-if="dialog==='verify'"><span class="tag ok">身份匹配</span>
  <p>存储标识　{{form.data.storage_id}}</p><small>服务端证书 SHA-256</small><pre>{{form.data.fingerprint}}</pre></div>
 <div v-else-if="dialog==='config'"><p class="notice">以下为配置引用与支持指标。平台不会在此显示采集密钥。</p><pre>{{JSON.stringify(form,null,2)}}</pre></div>
</Modal>
</template>
<style scoped>td small{display:block;margin-top:3px}.toolbar>select{max-width:260px}pre{overflow-wrap:anywhere;white-space:pre-wrap}</style>
