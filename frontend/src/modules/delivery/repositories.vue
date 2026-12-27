<script setup lang="ts">
import {ref} from 'vue'
import {Plus,GitBranch,RefreshCw} from '@lucide/vue'
import {Modal,Empty,PageHeader,Pager,root,api,all,can,createGroups,short,post,safe,sync,useList,type Row} from './components/ui'
const {page,load,error,filter}=useList('repositories')
const busy=ref(false),show=ref(false),form=ref<Row>({}),info=ref<Row>(),projects=ref<Row[]>([]),connections=ref<Row[]>([]),credentials=ref<Row[]>([])
function create(){
 safe(async()=>{
  projects.value=(await all(root+'projects')).filter(p=>can('delivery.project.edit',p.id)&&can('delivery.repository.create',p.group_id))
  form.value={branch:'main',project_id:projects.value[0]?.id,access:'direct',auth:'none'};show.value=true;await options()
 })
}
async function options(){
 const p=projects.value.find(x=>x.id===form.value.project_id)
 connections.value=[];form.value.connection_id=''
 credentials.value=[];form.value.credential_id=''
 if(p){
  connections.value=await api(root+'connections?group='+p.group_id)
  const all:Row[]=await api('/api/v1/credentials')
  credentials.value=all.filter(c=>c.group_id===p.group_id&&!c.revoked_at&&(!c.expires_at||Date.parse(c.expires_at)>Date.now()))
 }
}
function inspect(id:string){safe(async()=>{info.value=await api(root+'repositories/'+id)})}
async function submit(){
 busy.value=true
 await safe(async()=>{
  const f=form.value
  const payload:Row=f.access==='connection'
   ?{url:f.url,alias:f.alias,branch:f.branch,project_id:f.project_id,connection_id:f.connection_id}
   :{url:f.url,alias:f.alias,branch:f.branch,project_id:f.project_id,auth:f.auth||'none'}
  if(f.access!=='connection'){
   if(f.auth!=='none'){payload.credential_id=f.credential_id;if(f.username)payload.username=f.username}
   if(f.auth==='ssh')payload.ssh_host_key=f.ssh_host_key
   if(f.ca_pem)payload.ca_pem=f.ca_pem
  }
  await post(root+'repositories',payload);show.value=false;await sync();await load()
 },'仓库已核验并接入')
 busy.value=false
}
</script>
<template>
<PageHeader title="代码仓库" description="直接登记 HTTP(S)、SSH 或私有化 Git 仓库，读取并锁定实际提交。触发方式由各条流水线独立管理。">
 <button v-if="createGroups('delivery.repository.create').length" class="primary" @click="create"><Plus/>接入仓库</button></PageHeader>
<section class="card"><div class="toolbar"><input v-model="filter.q" @keyup.enter="load()" placeholder="搜索仓库别名"><button @click="load()"><RefreshCw/>查询</button></div>
<Empty v-if="error||!page.total" :error="error" hint="登记一个可读取的 Git 仓库地址后即可创建流水线。"/>
<div v-else class="table-wrap"><table><thead><tr><th>仓库别名</th><th>Git 地址</th><th>默认分支</th><th>接入时的提交</th><th>操作</th></tr></thead>
<tbody><tr v-for="r in page.items" :key="r.id"><td><strong>{{r.name}}</strong></td><td>{{r.data.url}}</td><td><span class="row"><GitBranch/>{{r.data.branch}}</span></td><td><code>{{short(r.data.last_commit)}}</code></td><td><button class="link" @click="inspect(r.id)">核验与查看</button></td></tr></tbody></table></div>
<Pager :page="page.page" :total="page.total" :size="12" @change="load"/></section>
<Modal v-if="show" title="接入 Git 仓库" @close="show=false" @submit="submit" :busy="busy"><div class="stack">
<label>认证与接入方式<select v-model="form.access" @change="form.connection_id='';form.credential_id='';form.auth='none'"><option value="direct">内置 Git 客户端（HTTPS / HTTP / SSH）</option><option value="connection">已核验只读连接适配器</option></select></label>
<label>Git 地址<input v-model.trim="form.url" required spellcheck="false" placeholder="https://git.example.org/team/service.git"></label>
<label>仓库别名<input v-model.trim="form.alias" required maxlength="80"></label>
<label>所属代码项目<select v-model="form.project_id" required @change="safe(options)"><option v-for="p in projects" :value="p.id">{{p.name}}</option></select></label>
<template v-if="form.access==='connection'">
<label>认证凭据所在的连接<select v-model="form.connection_id" required><option v-for="c in connections" :value="c.id">{{c.name}}</option></select></label>
<small class="muted" v-if="!connections.length">所选组没有可用的只读 Git 连接</small>
</template>
<template v-else>
 <label>仓库认证<select v-model="form.auth" @change="form.credential_id=''"><option value="none">公开仓库</option><option value="token">Token（HTTPS / HTTP）</option><option value="basic">用户名 + 密码（HTTPS / HTTP）</option><option value="ssh">SSH 私钥</option></select></label>
 <label v-if="form.auth!=='none'">平台托管凭据<select v-model="form.credential_id" required><option value="" disabled>请选择平台已登记的凭据</option><option v-for="c in credentials" :value="c.id">{{c.name}} · {{c.kind}}</option></select></label>
 <small class="muted" v-if="form.auth!=='none'&&!credentials.length">当前组没有可用凭据，请先在管理员凭据管理中添加。</small>
 <label v-if="form.auth==='token'||form.auth==='basic'">Git 用户名<input v-model.trim="form.username" :required="form.auth==='basic'" placeholder="Token 认证留空时使用 x-access-token"></label>
 <label v-if="form.auth==='ssh'">SSH 用户名<input v-model.trim="form.username" placeholder="留空时从 SSH 地址中读取"></label>
 <label v-if="form.auth==='ssh'">SSH 主机指纹<input v-model.trim="form.ssh_host_key" required spellcheck="false" placeholder="SHA256:...（ssh-keygen -lf 格式）"></label>
 <label v-if="form.auth==='token'||form.auth==='basic'||form.auth==='ssh'">自定义 CA 证书（可选）<textarea v-model.trim="form.ca_pem" rows="2" spellcheck="false" placeholder="-----BEGIN CERTIFICATE-----"></textarea></label>
 <p class="notice">HTTP 仓库使用明文传输凭据，仅限受信内网。凭据保存在平台凭据库，不会写入仓库记录。</p>
</template>
<label>默认构建分支<input v-model.trim="form.branch" required></label>
</div></Modal>
<Modal v-if="info" :title="info.repository.name" readonly wide @close="info=undefined">
<div class="stack"><span class="tag ok">连接正常</span><p>{{info.refs.url}}</p><p>最近提交 · {{info.refs.latest}}</p>
<div v-for="(refs,k) in {分支:info.refs.branches,标签:info.refs.tags}"><b>{{k}}</b><p class="muted" v-if="!Object.keys(refs).length">无记录</p><p v-for="(hash,refName) in refs">{{refName}} · <code>{{hash}}</code></p></div>
<details><summary>提交记录</summary><p v-for="hash in info.refs.commits"><code>{{hash}}</code></p></details></div>
</Modal>
</template>
