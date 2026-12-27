<script setup lang="ts">
import {computed,ref,onMounted} from 'vue'
import {Plus,RefreshCw,Boxes} from '@lucide/vue'
import {Modal,Empty,PageHeader,base,all,root,can,createGroups,label,post,safe,sync,short,copy,type Row} from './components/ui'
const names:Row={project:'代码项目',application:'应用',environment:'部署环境'}
const lists=ref<Row>({project:[],application:[],environment:[]}),tab=ref('project'),modal=ref(false),busy=ref(false),failed=ref(false)
const paths:Row={project:'projects',application:'applications',environment:'environments'}
const servers=ref<Row[]>([]),accounts=ref<Row[]>([]),form=ref<Row>({}),q=ref('')
const filtered=computed(()=>lists.value[tab.value].filter((r:Row)=>r.name.toLowerCase().includes(q.value.toLowerCase())))
const groups=computed(()=>createGroups('delivery.'+tab.value+'.create'))
const app=computed(()=>lists.value.application.find((r:Row)=>r.id===form.value.application_id))
const matching=computed(()=>accounts.value.filter(a=>a.data.resource_id===form.value.server_id&&(a.data.purposes||[]).includes('delivery')))
async function load(){
 failed.value=!await safe(async()=>{
  const [project,application,environment]=await Promise.all(Object.values(paths).map(p=>all(root+p)))
  lists.value={project,application,environment}
 })
}
function add(){
 form.value={name:''}
 if(tab.value==='project')form.value.group_id=groups.value[0]?.id
 if(tab.value==='environment'){form.value.directory='/artifacts';safe(async()=>{[servers.value,accounts.value]=await Promise.all([all(base('asset')+'servers'),all(base('asset')+'accounts')])})}
 modal.value=true
}
async function submit(){
 busy.value=true
 await safe(async()=>{await post(root+paths[tab.value],form.value);modal.value=false;await sync();await load()},'已创建')
 busy.value=false
}
onMounted(load)
</script>
<template>
<PageHeader title="项目与应用" description="代码项目归集仓库与制品。部署环境绑定目标服务器、已授权的部署账号和目录，可按环境选择发布目标。">
 <button @click="load"><RefreshCw/>刷新</button><button v-if="groups.length" class="primary" @click="add"><Plus/>新建{{names[tab]}}</button>
</PageHeader>
<section class="card">
 <div class="toolbar"><div class="tabs"><button v-for="(name,k) in names" :key="k" :class="{active:k===tab}" @click="tab=String(k);q=''">{{name}} · {{lists[k].length}}</button></div><span class="spacer"/><input v-model.trim="q" placeholder="输入名称筛选"></div>
 <Empty v-if="failed||!filtered.length" :error="failed" :title="failed?'数据不可用':'暂无可见的'+names[tab]"/>
 <div v-else class="table-wrap"><table><thead><tr><th>{{names[tab]}}</th><th v-if="tab!=='project'">{{tab==='application'?'所属项目':'所属应用'}}</th><th v-if="tab==='environment'">目标 / 区域</th><th>所属组</th><th>资源 ID</th></tr></thead>
 <tbody><tr v-for="r in filtered" :key="r.id"><td><span class="row"><Boxes/> <b>{{r.name}}</b></span></td>
 <td v-if="tab!=='project'">{{tab==='application'?label(lists.project,r.data.project_id):label(lists.application,r.data.application_id)}}</td>
 <td v-if="tab==='environment'">{{short(r.data.server_id)}} · {{r.data.region}}<small>{{r.data.directory||'/artifacts'}}</small></td>
 <td>{{short(r.group_id)}}</td><td><button class="link" @click="copy(r.id)">{{short(r.id)}} · 复制</button></td>
 </tr></tbody></table></div>
</section>
<Modal v-if="modal" :title="'新建'+names[tab]" :busy="busy" @close="modal=false" @submit="submit">
 <div class="stack">
 <label>名称<input required maxlength="96" v-model.trim="form.name"></label>
 <label v-if="tab==='project'">所属组<select required v-model="form.group_id"><option v-for="g in groups" :value="g.id">{{g.name}}</option></select></label>
 <label v-else-if="tab==='application'">代码项目<select required v-model="form.project_id"><option v-for="r in lists.project.filter((p:Row)=>can('delivery.project.edit',p.id))" :value="r.id">{{r.name}}</option></select></label>
 <template v-else>
  <label>应用<select required v-model="form.application_id" @change="form.server_id=form.account_id=''"><option v-for="r in lists.application" :value="r.id">{{r.name}}</option></select></label>
  <label>目标服务器<select required v-model="form.server_id" @change="form.account_id=''"><option v-for="r in servers.filter(s=>s.group_id===app?.group_id&&can('delivery.server.release',s.id))" :value="r.id">{{r.name}}</option></select></label>
  <label>部署账号<select required v-model="form.account_id"><option v-for="a in matching" :value="a.id">{{a.name}} · {{short(a.id)}}</option></select></label>
  <label>部署目录（绝对路径）<input required v-model.trim="form.directory" placeholder="/opt/apps/your-service" maxlength="512"></label>
  <p class="notice">服务器、账号和目录由配置人员选择。平台保留审批、写占用、审计和部署回读；实际可写范围由所选账号在目标机上的权限决定，请只配置具备明确用途和最小权限的部署账号。</p>
 </template>
 </div>
</Modal>
</template>
