<script setup lang="ts">
import {ref} from 'vue'
import {Plus,GitBranch,RefreshCw} from '@lucide/vue'
import {Modal,Empty,PageHeader,Pager,root,api,all,can,createGroups,short,post,safe,sync,useList,type Row} from './components/ui'
const {page,load,error,filter}=useList('repositories')
const busy=ref(false),show=ref(false),form=ref<Row>({}),info=ref<Row>(),projects=ref<Row[]>([]),connections=ref<Row[]>([])
function create(){
 safe(async()=>{
  projects.value=(await all(root+'projects')).filter(p=>can('delivery.project.edit',p.id)&&can('delivery.repository.create',p.group_id))
  form.value={branch:'main',project_id:projects.value[0]?.id};show.value=true;await options()
 })
}
async function options(){
 const p=projects.value.find(x=>x.id===form.value.project_id)
 connections.value=[];form.value.connection_id=''
 if(p)connections.value=await api(root+'connections?group='+p.group_id)
}
function inspect(id:string){safe(async()=>{info.value=await api(root+'repositories/'+id)})}
async function submit(){
 busy.value=true
 await safe(async()=>{await post(root+'repositories',form.value);show.value=false;await sync();await load()},'仓库已核验并接入')
 busy.value=false
}
</script>
<template>
<PageHeader title="代码仓库" description="从已验证的只读 Git 连接同步分支、标签和最近提交。触发方式由各条流水线独立管理。">
 <button v-if="createGroups('delivery.repository.create').length" class="primary" @click="create"><Plus/>接入仓库</button></PageHeader>
<section class="card"><div class="toolbar"><input v-model="filter.q" @keyup.enter="load()" placeholder="搜索仓库别名"><button @click="load()"><RefreshCw/>查询</button></div>
<Empty v-if="error||!page.total" :error="error" hint="需先在系统管理中完成 Git 连接测试，并授权指定组使用。"/>
<div v-else class="table-wrap"><table><thead><tr><th>仓库别名</th><th>Git 地址</th><th>默认分支</th><th>接入时的提交</th><th>操作</th></tr></thead>
<tbody><tr v-for="r in page.items" :key="r.id"><td><strong>{{r.name}}</strong></td><td>{{r.data.url}}</td><td><span class="row"><GitBranch/>{{r.data.branch}}</span></td><td><code>{{short(r.data.last_commit)}}</code></td><td><button class="link" @click="inspect(r.id)">核验与查看</button></td></tr></tbody></table></div>
<Pager :page="page.page" :total="page.total" :size="12" @change="load"/></section>
<Modal v-if="show" title="接入 Git 仓库" @close="show=false" @submit="submit" :busy="busy"><div class="stack">
<label>Git 地址<input type="url" v-model.trim="form.url" required placeholder="https://git.example.org/team/service.git"></label>
<label>仓库别名<input v-model.trim="form.alias" required maxlength="80"></label>
<label>所属代码项目<select v-model="form.project_id" required @change="safe(options)"><option v-for="p in projects" :value="p.id">{{p.name}}</option></select></label>
<label>认证凭据所在的连接<select v-model="form.connection_id" required><option v-for="c in connections" :value="c.id">{{c.name}}</option></select></label>
<small class="muted" v-if="!connections.length">所选组没有可用的只读 Git 连接</small>
<label>默认构建分支<input v-model.trim="form.branch" required></label>
</div></Modal>
<Modal v-if="info" :title="info.repository.name" readonly wide @close="info=undefined">
<div class="stack"><span class="tag ok">连接正常</span><p>{{info.refs.url}}</p><p>最近提交 · {{info.refs.latest}}</p>
<div v-for="(refs,k) in {分支:info.refs.branches,标签:info.refs.tags}"><b>{{k}}</b><p class="muted" v-if="!Object.keys(refs).length">无记录</p><p v-for="(hash,refName) in refs">{{refName}} · <code>{{hash}}</code></p></div>
<details><summary>提交记录</summary><p v-for="hash in info.refs.commits"><code>{{hash}}</code></p></details></div>
</Modal>
</template>
