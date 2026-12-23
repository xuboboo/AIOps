<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {Upload,Copy,Search,Download} from '@lucide/vue'
import {fileData,downloadFile} from '../../api/files'
import {Modal,Empty,Pager,PageHeader,root,post,all,can,safe,short,stamp,copy,useList,type Row} from './components/ui'
const {page,load,error,filter}=useList('artifacts')
const projects=ref<Row[]>([]),project=ref(''),file=ref<File>(),upload=ref(false),busy=ref(false),retire=ref<Row>()
const size=(b:number)=>b>=1048576?(b/1048576).toFixed(2)+' MiB':b>=1024?(b/1024).toFixed(1)+' KiB':b+' B'
const kind:Row={file:'文件',binary:'二进制',oci:'OCI 归档'}
const config=ref<Row>()
function saveConfig(){
 busy.value=true
 safe(async()=>{
  await post(root+'artifacts/settings',config.value)
  config.value=undefined
  await load()
 },'配置已校验并归档').finally(()=>busy.value=false)
}
function submit(){
 if(!file.value)return
 busy.value=true
 safe(async()=>{
  const data=await fileData(file.value!)
  await post(root+'artifacts',{project_id:project.value,...data})
  file.value=undefined;upload.value=false;await load()
 },'已上传并回读校验').finally(()=>busy.value=false)
}
function clean(v:Row,confirm=false){
 busy.value=true
 safe(async()=>{
  const data=await post(root+'artifacts/'+v.id+'/retire',confirm?{digest:v.digest}:{})
  if(!confirm)retire.value={...v,...data}
  else{retire.value=undefined;await load()}
 }).finally(()=>busy.value=false)
}
onMounted(()=>safe(async()=>{projects.value=await all(root+'projects')}))
</script>
<template>
<PageHeader title="制品仓库" description="按授权项目浏览文件和构建归档。每次交付会重新核对 SHA-256 摘要。">
 <button v-if="can('delivery.project.upload')" @click="config={project_id:filter.project,name:'',content:'{\n  &quot;timeout_seconds&quot;: 30,\n  &quot;enabled&quot;: true\n}'}">新建配置</button>
 <button v-if="can('delivery.project.upload')" class="primary" @click="upload=true"><Upload/>上传文件</button></PageHeader>
<section class="card"><div class="toolbar">
 <input v-model="filter.q" placeholder="按名称搜索" @keyup.enter="load()">
 <select v-model="filter.project" @change="load()"><option :value="undefined">所有项目</option><option v-for="p in projects" :value="p.id">{{p.name}}</option></select>
 <select v-model="filter.kind" @change="load()"><option :value="undefined">所有类型</option><option v-for="(v,k) in kind" :value="k">{{v}}</option></select>
 <button @click="load()"><Search/>查询</button><span class="spacer"/><span class="muted">{{size(page.bytes||0)}}</span>
</div>
<Empty v-if="!page.total||error" :error="error"/>
<div v-else class="table-wrap"><table><thead><tr><th>名称 / 项目</th><th>类型 / 大小</th><th>来源</th><th>摘要</th><th>归档时间</th><th>操作</th></tr></thead><tbody>
<tr v-for="v in page.items" :key="v.id"><td><b>{{v.name}}</b><p class="muted">{{v.project}}</p></td><td>{{kind[v.kind]}} · {{size(v.bytes)}}</td>
<td><RouterLink v-if="v.build_id&&can('delivery.pipeline.log',v.pipeline_id)" :to="{path:'/delivery/builds',query:{id:v.build_id}}">v{{v.version}} · {{short(v.commit_id)}}</RouterLink><span v-else>{{v.build_id?'流水线':'手动上传'}}</span></td>
<td><button class="link" @click="copy(v.digest)" :title="v.digest">{{short(v.digest)}} <Copy/></button><p v-if="v.manifest"><button class="link" @click="copy('sha256:'+v.manifest)">清单 {{short(v.manifest)}}</button></p></td>
<td>{{stamp(v.created_at)}}</td>
<td><div class="row"><button class="link" v-if="can('delivery.project.download',v.project_id)" @click="safe(()=>downloadFile(root+'artifacts/'+v.id+'/download'))"><Download/>下载</button>
 <RouterLink v-if="v.kind!=='oci'&&can('delivery.release.create')&&can('delivery.project.use',v.project_id)" :to="{path:'/delivery/releases',query:{artifact:v.id}}">发布</RouterLink>
 <button v-if="can('delivery.project.clean',v.project_id)" class="link" @click="clean(v)">清理预览</button></div></td>
</tr></tbody></table></div>
<Pager :page="page.page" :total="page.total" :size="12" @change="load"/>
</section>
<Modal v-if="config" title="新建配置制品" :busy="busy" confirm="校验并归档" @close="config=undefined" @submit="saveConfig">
 <div class="stack">
 <label>所属项目<select required v-model="config.project_id"><option v-for="p in projects.filter(p=>can('delivery.project.upload',p.id)&&can('delivery.project.artifacts',p.id))" :key="p.id" :value="p.id">{{p.name}}</option></select></label>
 <label>配置名称（自动添加 .config.json）<input required maxlength="64" v-model.trim="config.name" placeholder="例如 gateway_settings"></label>
 <label>JSON 配置<textarea required rows="10" spellcheck="false" v-model="config.content"/></label>
 <p class="notice">仅支持单层对象、整数、布尔值与短字符串。不要填写口令、地址或密钥。归档后通过发布中心独立审批，更新测试目录中的版本指针。不会自动重启服务。</p>
 </div>
</Modal>
<Modal v-if="upload" title="手动归档" :busy="busy" @close="upload=false;file=undefined" @submit="submit">
 <div class="stack"><label>所属项目<select v-model="project" required><option v-for="p in projects.filter(p=>can('delivery.project.upload',p.id))" :value="p.id">{{p.name}}</option></select></label>
 <label>文件 · 最大 5 MiB<input type="file" required accept=".txt,.md,.zip,.tar,.json,.bin" @change="file=($event.target as HTMLInputElement).files?.[0]"></label>
 <p class="notice">仅归档原始文件，不会执行、解压或自动批准发布。</p></div>
</Modal>
<Modal v-if="retire" title="清理预览" :readonly="retire.protected" :busy="busy" @submit="clean(retire,true)" confirm="确认下架" @close="retire=undefined">
 <div class="stack"><b>{{retire.name}} · {{size(retire.bytes)}}</b>
 <p v-if="retire.protected" class="warning">已被发布或版本清单引用，禁止下架。</p><p v-else>将从可用制品中移除。对象仍在保留期内，本次不会释放存储容量。</p></div>
</Modal>
</template>
