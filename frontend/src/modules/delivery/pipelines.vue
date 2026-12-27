<script setup lang="ts">
import {ref} from 'vue'
import {useRouter} from 'vue-router'
import {Play,Plus,History,Search,Copy} from '@lucide/vue'
import {Modal,Empty,Pager,PageHeader,root,post,put,all,can,createGroups,api,safe,short,stamp,copy,useList,sync,steps,type Row} from './components/ui'
import RecipeEditor from './components/RecipeEditor.vue'
const {page,load,error,filter}=useList('pipelines')
const router=useRouter()
const dialog=ref(''),busy=ref(false),form=ref<Row>({}),current=ref<Row>({}),refs=ref<Row>({}),summary=ref('')
const repos=ref<Row[]>([]),nodes=ref<Row[]>([]),owners=ref<Row[]>([]),versions=ref<Row[]>([])
const titles:Row={create:'新建流水线',edit:'编辑流水线',build:'手动构建',history:'历史版本',rollback:'回滚为新版本',trigger:'触发授权'}
const allow=(v:Row,op:string)=>can('delivery.pipeline.'+op,v.id)&&can('delivery.group.'+op,v.group_id)
const endpoint=()=>root+'pipelines/'+current.value.id
const url=()=>location.origin+'/hooks/delivery/git?pipeline='+current.value.id
function paramDefaults(recipe:Row){
 const values:Row={}
 for(const p of (recipe.params||[])){
  let v=p.default??''
  if(p.type==='choice'&&!v)v=p.choices?.[0]??''
  if(p.type==='boolean'&&!v)v='false'
  values[p.name]=v
 }
 return values
}
async function choose(){
 const repo=repos.value.find(v=>v.id===form.value.repository_id)
 if(!repo)return
 form.value.branch=repo.data.branch;form.value.owner=''
 owners.value=await api(root+'projects/'+repo.data.project_id+'/owners')
}
function open(kind:string,row?:Row){
 safe(async()=>{
  form.value={};summary.value=''
  current.value=row||{}
  if(kind==='create'){
   repos.value=(await all(root+'repositories')).filter(r=>can('delivery.pipeline.create',r.group_id))
   form.value={enabled:true,description:'',repository_id:repos.value[0]?.id}
   await choose()
  }else if(kind==='history'){
   versions.value=await all(endpoint()+'/history')
  }else{
   current.value=await api(endpoint())
   const c=current.value.data
   if(kind==='edit'){
    const {locked,trigger,...content}=c
    form.value=content
    owners.value=await api(root+'projects/'+c.project_id+'/owners')
    nodes.value=can('delivery.project.build',c.project_id)?await api(root+'projects/'+c.project_id+'/nodes'):[]
    if(!content.recipe.region&&nodes.value.length)content.recipe.region=nodes.value[0]?.region
   }
   if(kind==='build'){
    refs.value=(await api(root+'repositories/'+c.repository_id)).refs
    form.value={ref:'refs/heads/'+c.branch,parameter:c.recipe.parameters[0],inputs:paramDefaults(c.recipe)}
   }
   if(kind==='trigger')form.value={enabled:c.trigger.configured,reference:''}
  }
  dialog.value=kind
 })
}
async function save(){
 busy.value=true
 await safe(async()=>{
  const revision=current.value.revision,op=dialog.value
  if(op==='create'){
   await post(root+'pipelines',form.value);await sync()
  }else if(op==='edit'||op==='rollback'){
   await put(endpoint(),{revision,summary:summary.value,...(op==='rollback'?{rollback:form.value.version}:{content:form.value})})
  }else if(op==='trigger')await put(endpoint()+'/trigger',{...form.value,revision})
  else if(op==='build'){
   const task=await post(endpoint()+'/builds',{...form.value,revision})
   await router.push('/delivery/builds?id='+task.id)
  }
  dialog.value=''
  if(op!=='build')await load()
 },'操作已完成')
 busy.value=false
}
</script>
<template>
<PageHeader title="构建流水线" description="每次编辑生成新的生效版本。构建中禁止修改和回滚。">
 <button class="primary" v-if="createGroups('delivery.pipeline.create').length" @click="open('create')"><Plus/>新建流水线</button>
</PageHeader>
<section class="card">
 <div class="toolbar"><input v-model.trim="filter.q" placeholder="流水线名称" @keyup.enter="load()"><select v-model="filter.state" @change="load()"><option value="">全部状态</option><option value="active">已启用</option><option value="disabled">已停用</option></select><button @click="load()"><Search/>查询</button></div>
 <Empty v-if="error||!page.total" :error="error" hint="先接入只读 Git 仓库，再创建流水线。"/>
 <div class="table-wrap" v-else><table><thead><tr><th>名称 / 默认分支</th><th>版本</th><th>运行环境</th><th>状态</th><th>操作</th></tr></thead>
 <tbody><tr v-for="v in page.items" :key="v.id"><td><strong>{{v.name}}</strong><p class="muted">{{v.data.branch}}</p></td><td>v{{v.revision}}</td>
 <td>{{v.data.recipe.mode==='native'?'原生':'容器'}} · {{v.data.recipe.region||'区域待配置'}}</td>
 <td><span class="tag" :class="{ok:v.state==='active'}">{{v.data.locked?'构建锁定':v.data.enabled?'启用':'停用'}}</span></td>
 <td><div class="row">
 <button v-if="allow(v,'build')&&v.data.enabled&&v.data.recipe.manual" :disabled="v.data.locked||!v.data.recipe.region" class="link" @click="open('build',v)"><Play/>构建</button>
 <button v-if="allow(v,'edit')" class="link" :disabled="v.data.locked" @click="open('edit',v)">编辑</button>
 <button v-if="allow(v,'history')" class="link" @click="open('history',v)"><History/>历史版本</button>
 <button v-if="allow(v,'manage')" class="link" :disabled="v.data.locked" @click="open('trigger',v)">触发授权</button>
 </div></td></tr></tbody></table></div>
 <Pager :page="page.page" :total="page.total" :size="12" @change="load"/>
</section>
<Modal v-if="dialog" :title="titles[dialog]" :readonly="dialog==='history'" :busy="busy" :wide="['edit','history'].includes(dialog)" @close="dialog=''" @submit="save" :confirm="dialog==='build'?'开始构建':'确认保存'">
 <div class="stack">
 <template v-if="['create','edit'].includes(dialog)">
  <div class="fields">
   <label>流水线名称<input v-model.trim="form.name" maxlength="80" required></label>
   <label v-if="dialog==='create'">关联代码仓库<select required v-model="form.repository_id" @change="safe(choose)"><option v-for="r in repos" :value="r.id">{{r.name}}</option></select></label>
   <label>默认构建分支<input v-model.trim="form.branch" required></label>
   <label>仓库开发负责人<select required v-model="form.owner"><option v-for="o in owners" :value="o.id">{{o.name}}</option></select></label>
   <label class="inline"><input type="checkbox" v-model="form.enabled">启用流水线</label>
   <label class="full">流水线说明<textarea v-model="form.description" maxlength="600"></textarea></label>
  </div>
  <RecipeEditor v-if="form.recipe" :model="form.recipe" :nodes="nodes"/>
 </template>
 <template v-if="dialog==='history'">
  <article v-for="v in versions" :key="v.version" class="card pad stack">
   <div class="row"><b>v{{v.version}}</b><span class="tag" :class="{ok:v.state==='active'}">{{v.state==='active'?'生效中':'历史版本'}}</span>
   <small>{{stamp(v.at)}} · {{short(v.actor)}}</small><span class="spacer"/>
   <button type="button" class="link" v-if="v.state!=='active'&&allow(current,'rollback')" :disabled="current.data.locked" @click="form=v;dialog='rollback'">回滚至此版本</button></div>
   <p>{{v.summary}} <span v-if="v.restored_from">· 恢复自 v{{v.restored_from}}</span></p>
   <p class="muted">{{v.content.name}} · {{v.content.branch}} · {{v.content.recipe.steps.map((s:Row)=>steps[s.kind]).join(' → ')}}</p>
   <details><summary>配置和摘要</summary><p>{{v.actor}}</p><code>{{v.digest}}</code><pre>{{JSON.stringify(v.content,null,2)}}</pre></details>
  </article>
 </template>
 <p v-if="dialog==='rollback'" class="notice">将从 v{{form.version}} 创建 v{{current.revision+1}}。原始版本及所有历史构建均会保留。</p>
 <label v-if="['edit','rollback'].includes(dialog)">变更说明<input required maxlength="160" v-model.trim="summary"></label>
 <template v-if="dialog==='trigger'">
  <div class="row"><input readonly :value="url()"><button type="button" @click="copy(url())"><Copy/>复制</button></div>
  <p>下次调度 · {{stamp(current.data.trigger.next_trigger)}}</p>
  <p class="notice">自动触发授权最长 24 小时。版本变更、权限失效或原会话撤销后，请重新核验。</p>
  <label class="inline"><input type="checkbox" v-model="form.enabled">启用本版本的定时任务和 Webhook</label>
  <label v-if="form.enabled&&current.data.recipe.events.length">签名凭据引用<input required v-model.trim="form.reference" placeholder="vault:凭据 ID"></label>
 </template>
 <template v-if="dialog==='build'">
  <b>{{current.name}} · v{{current.revision}}</b>
  <label>代码版本<select required v-model="form.ref"><optgroup label="分支"><option v-for="(_,key) in refs.branches" :value="'refs/heads/'+key">{{key}}</option></optgroup>
   <optgroup label="标签"><option v-for="(_,key) in refs.tags" :value="'refs/tags/'+key">{{key}}</option></optgroup>
   <optgroup label="提交"><option v-for="hash in refs.commits">{{hash}}</option></optgroup></select></label>
  <label>构建标记<select required v-model="form.parameter"><option v-for="s in current.data.recipe.parameters">{{s}}</option></select></label>
  <template v-if="(current.data.recipe.params||[]).length">
   <div v-for="p in current.data.recipe.params" :key="p.name" class="param-input">
    <label>{{p.label||p.name}}<small v-if="p.required"> *</small>
     <textarea v-if="p.type==='text'" v-model="form.inputs[p.name]" rows="2" :required="p.required"></textarea>
     <select v-else-if="p.type==='choice'" v-model="form.inputs[p.name]"><option v-for="v in p.choices" :value="v">{{v}}</option></select>
     <select v-else-if="p.type==='boolean'" v-model="form.inputs[p.name]"><option value="true">true</option><option value="false">false</option></select>
     <input v-else v-model="form.inputs[p.name]" :required="p.required" maxlength="1024">
     <small class="muted" v-if="p.help">{{p.help}}</small>
    </label>
   </div>
  </template>
  <small>提交时会重新读取远端，并锁定实际提交与生效版本。</small>
 </template>
 </div>
</Modal>
</template>
<style scoped>pre,code{white-space:pre-wrap;overflow-wrap:anywhere}.param-input textarea,.param-input input,.param-input select{width:100%}</style>
