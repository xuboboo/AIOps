<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {Database,RefreshCw,Network,Boxes,Plus} from '@lucide/vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
import Modal from '../components/platform/Modal.vue'
import {auth,api,safe,post,put,sync,stamp,type Row} from '../api/platformV1'
const status=ref<Row>(),catalog=ref<Row>(),nodes=ref<Row[]>([]),tab=ref('modules'),busy=ref(false),error=ref(false),form=ref<Row>()
const states:Record<string,string>={ready:'就绪',disabled:'已停用',unavailable:'不可用'}
const pools:Record<string,string>={ops:'运维',build:'构建',release:'发布'}
async function load(){
 busy.value=true
 error.value=!await safe(async()=>{[status.value,catalog.value,nodes.value]=await Promise.all(['status','module-catalog','nodes'].map(p=>api(p)))})
 busy.value=false
}
function toggle(row:Row,isNode=false){
 const impact=isNode?'停用节点后不再领取新任务。':'停用即关闭模块入口和服务授权，进行中的任务可能需要人工核验。'
 if(!row.enabled||confirm(impact+'是否继续？'))safe(async()=>{await put((isNode?'nodes/':'modules/')+row.id,{enabled:!row.enabled});await sync();await load()})
}
function register(){safe(async()=>{
 const v=form.value!
 await post('nodes',{...v,targets:v.targets.split(',').map((t:string)=>t.trim()),capabilities:v.capabilities.split(',').map((t:string)=>t.trim())})
 form.value=undefined;await load()
})}
onMounted(load)
</script>
<template>
<PageHeader title="系统管理" description="查看当前部署、模块依赖与执行节点状态。"><button :disabled="busy" @click="load"><RefreshCw/>刷新</button></PageHeader>
<Empty v-if="error" error/>
<template v-else-if="status&&catalog">
 <div class="grid third">
  <div class="card pad"><h3 class="inline"><Database/>PostgreSQL</h3><h1 class="mt">{{(status.database.bytes/1048576).toFixed(1)}} <small>MiB</small></h1><p class="muted">{{status.database.version}}</p></div>
  <div class="card pad"><h3 class="inline"><Boxes/>模块目录</h3><h1 class="mt">v{{catalog.catalog.version}}</h1><p class="muted">上次发布 {{stamp(catalog.catalog.installed_at)}}</p></div>
  <div class="card pad"><h3 class="inline"><Network/>执行节点</h3><h1 class="mt">{{nodes.filter(n=>n.online&&n.enabled).length}} <small>/ {{nodes.length}}</small></h1><p class="muted">在线且已启用</p></div>
 </div>
 <nav class="tabs mt"><button v-for="t in [['modules','模块管理'],['nodes','执行节点']]" :key="t[0]" :class="{active:tab===t[0]}" @click="tab=t[0]">{{t[1]}}</button></nav>
 <section class="card" v-if="tab==='modules'">
  <div class="table-wrap" v-if="status.modules.length"><table><thead><tr><th>模块</th><th>版本</th><th>必需依赖</th><th>运行健康</th><th>操作</th></tr></thead>
   <tbody><tr v-for="m in status.modules" :key="m.id"><td><strong>{{m.label}}</strong><small>{{m.id}}</small></td><td>{{catalog.catalog.manifest.find((v:Row)=>v.id===m.id)?.version}}</td>
    <td>{{['platform',...m.requires].join('、')}}</td>
    <td><span class="tag" :class="{ok:m.state==='ready',bad:m.state==='unavailable'}">{{states[m.state]}}</span></td>
    <td><button class="link" @click="toggle(m)">{{m.enabled?'停用':'启用'}}</button></td></tr></tbody></table></div>
  <Empty v-else title="尚未安装业务模块"/>
 </section>
 <section class="card" v-else>
  <header class="block-head"><h2>执行节点</h2><button class="primary" @click="form={pool:'ops',capacity:1,region:'local'}"><Plus/>登记节点</button></header>
  <div class="table-wrap" v-if="nodes.length"><table><thead><tr><th>节点</th><th>用途</th><th>区域</th><th>能力</th><th>任务 / 并发</th><th>最近心跳</th><th>操作</th></tr></thead>
  <tbody><tr v-for="n in nodes" :key="n.id"><td>{{n.name}}</td><td>{{pools[n.pool]}}</td><td>{{n.region}}</td><td>{{n.capabilities.join('、')}}</td>
   <td>{{n.running}} / {{n.capacity}}</td><td>{{stamp(n.heartbeat)}} <span v-if="!n.online" class="tag warn">离线</span></td>
   <td><button class="link" @click="toggle(n,true)">{{n.enabled?'停用':'启用'}}</button></td></tr></tbody></table></div>
  <Empty v-else hint="请先为专用执行角色部署服务身份。"/>
 </section>
</template>
<Modal v-if="form" title="登记节点" @close="form=undefined" @submit="register">
 <div class="stack"><label>节点名称<input required v-model="form.name"/></label>
 <label>执行身份名称<input required v-model="form.service"/></label>
 <div class="fields"><label>执行池<select v-model="form.pool"><option v-for="(v,k) in pools" :key="k" :value="k">{{v}}</option></select></label>
 <label>网络区域<input required v-model="form.region"/></label>
 <label>能力（逗号分隔）<input required v-model="form.capabilities"/></label><label>最大并发<input required min="1" max="128" type="number" v-model.number="form.capacity"/></label></div>
 <label>目标或项目 UUID（逗号分隔）<textarea required v-model="form.targets"/></label></div>
</Modal>
</template>
