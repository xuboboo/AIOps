<script setup lang="ts">
import {computed,ref,watch,onMounted,onBeforeUnmount,nextTick} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import {FileText,BookOpen,Star,Search,Plus,Settings,Folder,ChevronRight,ChevronDown,History,Trash2,Upload as UploadIcon,ArrowLeft,Download,Link2} from '@lucide/vue'
import {auth,api,all,base,can,createGroups,put,post,safe,query,notify,short,stamp,remove,sync,copy,saveFile,ApiError,type Row} from '../../api/platformV1'
import Empty from '../../components/platform/Empty.vue'
import {selectResource} from '../operations'
import Ask from '../../platform/Ask.vue'
import PageHeader from '../../components/platform/PageHeader.vue'
import Modal from '../../components/platform/Modal.vue'
import CheckList from '../../components/platform/CheckList.vue'
import Article from './components/Article.vue'
import Diff from './components/Diff.vue'
import Upload from './components/Upload.vue'
import ModelLink from './components/ModelLink.vue'
const modelDialog = ref('')

const root=base('knowledge'),libs=root+'libraries',route=useRoute(),router=useRouter()
const nav=(v:Row={})=>router.push({path:'/knowledge/home',query:v})
const pages=[['','全部可见'],['managed','我管理的'],['shared','与我共享的'],['recent','最近访问'],['favorites','我的收藏']]
const list=ref<Row[]>([]),tab=ref(''),businesses=ref<Row[]>([]),biz=ref(''),error=ref(false),busy=ref(false)
const search=ref(''),mode=ref(''),format=ref(''),since=ref(''),folder=ref(''),hits=ref<Row>(),collapsed=ref<string[]>([])
const space=ref<Row>(),article=ref<Row>(),trash=ref(false),selected=ref<string[]>([])
const library=computed(()=>space.value?.library),url=computed(()=>libs+'/'+library.value?.id)
const folders=computed<Row[]>(()=>space.value?.folders||[]),docs=computed<Row[]>(()=>space.value?.documents||[])
const doc=computed(()=>article.value?.document),ver=computed(()=>article.value?.version)
const index=computed(()=>docs.value.findIndex(d=>d.id===doc.value?.id))
const groups=computed(()=>createGroups('knowledge.library.create'))
const allowed=(p:string,id?:string)=>!!(id||library.value?.id)&&can('knowledge.library.'+p,id||library.value.id)
const manage=computed(()=>allowed('manage')),write=computed(()=>allowed('write'))
const docURL=(id:string)=>url.value+'/documents/'+id
const go=(id:string,version?:number,line?:number)=>nav({library:library.value.id,doc:id,version,line})
const line=computed(()=>Number(route.query.line)||0)
const size=(n:number)=>n>1024*1024?(n/1024/1024).toFixed(2)+' MiB':n>=1024?Math.ceil(n/1024)+' KiB':(n||0)+' B'
const tree=computed(()=>{
 const rows:Row[]=[]
 function visit(parent:string,depth:number){
  for(const f of folders.value.filter(f=>f.parent===parent)){
   rows.push({...f,depth,dir:true});if(!collapsed.value.includes(f.id))visit(f.id,depth+1)
  }
  for(const d of docs.value.filter(d=>d.folder===parent))rows.push({...d,depth})
 }
 visit('',0);return rows
})
function toggle(id:string){collapsed.value=collapsed.value.includes(id)?collapsed.value.filter(x=>x!==id):[...collapsed.value,id]}
async function load(){
 const q=route.query
 error.value=false;hits.value=undefined;article.value=undefined;selected.value=[]
 if(space.value?.library.id!==q.library){space.value=undefined;folder.value='';collapsed.value=[]}
 trash.value=q.trash==='1'
 const ok=await safe(async()=>{
  if(!q.library){
   list.value=await all(libs+'?'+query({...tab.value?{[tab.value]:1}:{},business_id:biz.value}))
   if(tab.value==='recent')list.value.sort((a,b)=>b.data.recent.localeCompare(a.data.recent))
   return
  }
  const path=libs+'/'+encodeURIComponent(String(q.library))
  const data=await api(path+(trash.value?'?trash=1':''))
  if(route.query!==q)return
  space.value=data
  if(q.doc&&!trash.value){
   const a=await api(path+'/documents/'+encodeURIComponent(String(q.doc))+'?'+query({version:q.version}))
   if(route.query===q)article.value=a
  }
  if(!q.doc&&!trash.value)await put(path+'/personal',{})
 })
 error.value=!ok
}
async function find(){
 if(!search.value.trim()){hits.value=undefined;return}
 await safe(async()=>{
  hits.value=undefined
  hits.value=await api(root+'search?'+query({q:search.value,in:mode.value,format:format.value,since:since.value?new Date(since.value).toISOString():undefined,library_id:library.value?.id,business_id:biz.value,folder:folder.value,page_size:100}))
 })
}
const dialog=ref(''),form=ref<Row>({}),preview=ref<Row>(),draft=ref<Row>(),conflict=ref<Row>(),draftState=ref('')
const titles:Record<string,string>={library:'知识库设置',create:'新建知识库',folder:'目录设置',write:'编写文档',history:'版本与差异',move:'移动文档',share:'可见范围',delete:'移到回收站',attachment:'上传附件',link:'关联业务'}
function open(key:string,value:Row={}){
 dialog.value=key;form.value=value;preview.value=undefined;draft.value=undefined;conflict.value=undefined;draftState.value=''
}
function editLibrary(v?:Row){
 open(v?'library':'create',{id:v?.id,name:v?.name||'',description:v?.data.description||'',owner:v?.data.owner||auth.user?.display_name,group_id:v?.group_id||groups.value[0]?.id,state:v?.state||'active',revision:v?.revision||0})
}
function editFolder(v?:Row){
 open('folder',{id:v?.id,name:v?.name||'',parent:v?.parent||'',position:v?.position||0,version:v?.version||0,restricted_to:v?.restricted_to||[]})
}
let timer=0
function close(){clearTimeout(timer);dialog.value=''}
async function edit(existing=false){
 if(!existing){open('write',{format:'md',name:'',text:'',summary:'',folder:folder.value});return}
 const id=doc.value.id
 open('write',{id,format:doc.value.format,name:ver.value.title,text:ver.value.text,base:ver.value.version,summary:''})
 await safe(async()=>{draft.value=await api(docURL(id)+'/draft')})
}
function changed(){
 clearTimeout(timer)
 const f=form.value
 if(!f.id||!f.text.trim())return
 draftState.value='等待暂存'
 timer=window.setTimeout(async()=>{
  if(dialog.value!=='write'||form.value!==f)return
  const ok=await safe(async()=>{await put(docURL(f.id)+'/draft',{text:f.text,base:f.base})})
  draftState.value=ok?'个人草稿已暂存':'暂存失败'
 },1000)
}
async function history(v:number){
 await safe(async()=>{
  const current=await api(docURL(doc.value.id)),old=await api(docURL(doc.value.id)+'?version='+v)
  open('history',{...current,old:old.version})
 })
}
async function submit(){
 if(busy.value)return
 busy.value=true;clearTimeout(timer)
 await safe(async()=>{
  const {id,...body}=form.value
  const type=dialog.value
  if(type==='create'||type==='library'){
   if(id)await put(libs+'/'+id,body);else await post(libs,body)
   await sync()
   if(body.state==='disabled'&&space.value){close();await nav();return}
  }else if(type==='folder'){
   if(id)await put(url.value+'/folders/'+id,body);else await post(url.value+'/folders',body)
  }else if(type==='write'){
   try{
    const record=id?await put(docURL(id),body):await post(url.value+'/documents',body)
    close();notify('已保存为 V'+record.version)
    if(id===doc.value?.id&&!route.query.version)await load()
    else await go(record.id)
    return
   }catch(e){
    if(e instanceof ApiError&&e.status===409&&id)conflict.value=(await api(docURL(id))).version
    throw e
   }
  }else if(type==='history'){
   const result=await put(docURL(id||body.document.id),{base:body.document.version,restore:body.old.version})
   close();await go(result.id,result.version);return
  }else if(type==='move'||type==='share'){
   const run=type==='move'?post:put
   const result=await run(type==='move'?url.value+'/move':docURL(id)+'/limits',{...body,confirm:preview.value?.confirm})
   if(!preview.value){preview.value=result;return}
  }else if(type==='delete'){
   await remove(docURL(id));close();await nav({library:library.value.id});return
  }else if(type==='attachment'){
   const f=body.file as File
   if(f.size>5*1024*1024)throw new ApiError('附件上限 5 MiB',400)
   const bytes=new Uint8Array(await f.arrayBuffer());let raw=''
   for(let i=0;i<bytes.length;i+=16384)raw+=String.fromCharCode(...bytes.slice(i,i+16384))
   await post(docURL(id)+'/attachments',{name:f.name,bytes:btoa(raw)})
  }else if(type==='link')await put(url.value+'/business',body)
  close();await load();notify('已保存')
 })
 busy.value=false
}
function download(file?:Row){
 safe(async()=>{
  if(!file){
   const data=await api(docURL(doc.value.id)+'?version='+ver.value.version+'&download=1')
   saveFile(data.version.title,data.version.text);return
  }
  const a=await api(docURL(doc.value.id)+'/attachments/'+file.id)
  const link=document.createElement('a');link.download=a.name
  link.href=URL.createObjectURL(new Blob([Uint8Array.from(atob(a.bytes),c=>c.charCodeAt(0))],{type:'application/octet-stream'}));link.click()
  setTimeout(()=>URL.revokeObjectURL(link.href),3000)
 })
}
function locate(position=1){copy(location.origin+'/knowledge/home?'+query({library:library.value.id,doc:doc.value.id,version:ver.value.version,line:position}))}
function startMove(ids:string[],folder='',pos=0){open('move',{documents:ids,folder,position:pos})}
const dragged=ref<Row>()
function drop(r:Row){
 const from=dragged.value;dragged.value=undefined
 if(!from||r.id===from.id)return
 if(!from.dir){startMove([from.id],r.dir?r.id:r.folder,r.dir?0:r.position-1);return}
 if(!r.dir||from.parent!==r.parent){notify('目录排序仅限同一个父目录','error');return}
 editFolder(from);form.value.position=r.position-1
}
const members=computed(()=>(auth.user?.groups||[]).map(g=>({id:g.id,name:g.name})))
onMounted(async()=>{
 biz.value=String(route.query.business_id||'')
 await load()
 if(auth.nav.some(e=>e.module==='asset'))await safe(async()=>{businesses.value=await all(base('asset')+'businesses')})
})
watch(()=>route.fullPath,()=>{modelDialog.value='';close();load()})
watch(tab,load)
onBeforeUnmount(()=>clearTimeout(timer))
</script>

<template>
<PageHeader :title="library?.name||'知识空间'" :description="library?.data.description||'搜索操作手册、故障复盘和配置说明'">
 <button v-if="route.query.library" @click="nav()"><ArrowLeft/>全部知识库</button>
 <button v-if="manage" @click="editLibrary(library)"><Settings/>库设置</button>
 <button v-else-if="allowed('model')" @click="modelDialog=library.id"><Settings/>模型引用</button>
 <button v-if="manage" @click="nav({library:library.id,trash:trash?undefined:1})"><Trash2/>{{trash?'返回阅读':'回收站'}}</button>
 <button v-if="write&&!trash" @click="open('upload')"><UploadIcon/>导入</button>
 <button v-if="write&&!trash" class="primary" @click="edit()"><Plus/>编写文档</button>
 <button v-if="!route.query.library&&groups.length" class="primary" @click="editLibrary()"><Plus/>新建知识库</button>
</PageHeader>
<div class="stack book">
 <form class="card pad filters" @submit.prevent="find" v-if="!trash">
  <div class="input-wrap"><Search/><input type="search" v-model="search" :placeholder="library?'在当前库中检索':'搜索授权范围内的标题、正文或错误码'" @input="!search&&(hits=undefined)"></div>
  <select v-model="mode" aria-label="检索字段"><option value="">标题和正文</option><option value="title">仅标题</option><option value="body">仅正文</option></select>
  <select v-model="format" aria-label="文档格式"><option value="">全部格式</option><option value="md">Markdown</option><option value="txt">TXT</option></select>
  <select v-if="businesses.length||biz" v-model="biz" aria-label="业务范围" @change="!space&&load()"><option value="">全部业务</option><option v-for="b in businesses" :key="b.id" :value="b.id">{{b.name}} · {{b.data.environment}}</option></select>
  <select v-if="space" v-model="folder" aria-label="目录"><option value="">全部目录</option><option v-for="f in folders" :key="f.id" :value="f.id">{{f.path}}</option></select>
  <input type="date" v-model="since" aria-label="更新起始日期" title="更新起始日期">
  <button class="primary">搜索</button>
 </form>
 <section class="card pad stack" v-if="hits">
  <div class="block-head"><h2>找到 {{hits.total}} 篇文档</h2><button class="link" @click="hits=undefined">关闭搜索</button></div>
  <Ask v-if="auth.user?.admin&&hits.total" mode="knowledge" :context="hits.items.slice(0,4).map((v:Row,i:number)=>(i+1)+'. '+v.heading+' '+v.excerpt).join('\n')"/>
  <p class="warning" v-if="hits.unavailable">{{hits.unavailable}} 篇文档的索引不可用，仍可通过目录阅读。</p>
  <Empty v-if="!hits.total" title="没有匹配的文档" hint="请更换关键词或调整筛选条件"/>
  <div class="hit" v-for="h in hits.items" :key="h.document">
   <small>{{h.library}} / {{h.path||'库首页'}} · {{h.environment||'业务通用'}} · {{stamp(h.available_at)}}</small>
   <h2><button class="link" @click="nav({library:h.library_id,doc:h.document,line:h.position,version:h.version})">{{h.title}} · V{{h.version}}</button></h2>
   <p>{{h.heading}}　{{h.excerpt}}</p><small>原文第 {{h.position}} 行</small>
  </div>
 </section>
 <div class="tabs" v-if="!route.query.library"><button v-for="p in pages" :key="p[0]" :class="{active:tab===p[0]}" @click="tab=p[0]">{{p[1]}}</button></div>
 <Empty v-if="error" error title="当前内容不可用" hint="请检查访问权限、版本和服务状态"><button @click="load">重试</button></Empty>
 <template v-else-if="!route.query.library">
  <Empty v-if="!list.length" class="card" title="暂无可见知识库" hint="可新建团队知识库，或由管理员按组授予阅读权限。"/>
  <div class="shelf">
   <section v-for="v in list" :key="v.id" class="card pad stack">
    <div class="block-head"><span class="iconbox"><BookOpen/></span>
     <button class="link" v-if="auth.user?.admin" @click="selectResource(v)">授权</button>
     <button class="icon" v-if="allowed('manage',v.id)" @click="editLibrary(v)" aria-label="库设置"><Settings/></button>
     <button v-if="v.state==='active'" class="icon" @click="safe(async()=>{await put(libs+'/'+v.id+'/personal',{favorite:!v.data.favorite});await load()})" aria-label="收藏"><Star :style="v.data.favorite?{color:'var(--amber)',fill:'currentColor'}:{}"/></button>
    </div>
    <h2><button class="link" :disabled="v.state!=='active'" @click="nav({library:v.id})">{{v.name}}</button><small v-if="v.state!=='active'"> 已停用</small></h2>
    <p class="muted">{{v.data.description||'暂无说明'}}</p>
    <div class="block-head"><span class="tag">{{v.data.documents??'—'}} 篇</span><small>{{size(v.data.current_bytes)}}</small><span class="spacer"/><small>{{v.data.owner||'未指定负责人'}}</small></div>
    <small>更新于 {{stamp(v.data.last_update||v.updated_at)}}</small>
   </section>
  </div>
 </template>
 <div v-else-if="space&&!trash" class="columns">
  <section class="card pad contents">
   <div class="block-head"><button class="link" @click="nav({library:library.id})"><BookOpen/>库首页</button><button v-if="manage" class="icon" aria-label="新建目录" @click="editFolder()"><Plus/></button></div>
   <div v-for="t in tree" :key="t.id" class="branch" :class="{on:t.id===doc?.id}" :style="{paddingLeft:Math.min(t.depth,6)*12+'px'}" :draggable="manage" @dragstart="dragged=t" @dragover.prevent @drop.prevent="drop(t)">
    <template v-if="t.dir">
     <button class="link item" @click="toggle(t.id)"><component :is="collapsed.includes(t.id)?ChevronRight:ChevronDown"/><Folder/>{{t.name}}</button>
     <button v-if="manage" class="icon" @click="editFolder(t)" aria-label="编辑目录"><Settings/></button>
    </template>
    <template v-else>
     <input v-if="manage" v-model="selected" type="checkbox" :value="t.id" :aria-label="'选择 '+t.name">
     <button class="link item" @click="go(t.id)"><FileText/>{{t.name}}</button>
    </template>
   </div>
   <button v-if="selected.length" @click="startMove(selected)">移动 {{selected.length}} 篇文档</button>
   <p class="muted" v-if="!tree.length">暂无目录或文档</p>
  </section>
  <div class="card pad stack paper">
   <template v-if="article">
    <div class="block-head"><small>{{doc.path||'库首页'}} / {{ver.title}}</small><span class="spacer"/>
     <button class="link" @click="locate(line||1)"><Link2/>复制版本链接</button>
     <button v-if="allowed('download')" class="link" @click="download()"><Download/>原件</button>
    </div>
    <h1>{{ver.title}}</h1>
    <div class="block-head"><span class="tag">V{{ver.version}}</span><small>编辑人 {{short(ver.author)}} · {{stamp(ver.available_at)}}</small><span class="spacer"/>
     <button v-if="write&&ver.version===doc.version" @click="edit(true)">编辑</button>
     <button v-if="manage" @click="open('share',{id:doc.id,version:doc.version,restricted_to:[...doc.restricted_to]})">可见范围</button>
     <button v-if="write" class="icon" @click="open('delete',{id:doc.id})" aria-label="删除文档"><Trash2/></button>
    </div>
    <div v-if="ver.version!==doc.version" class="notice">正在阅读历史版本。<button class="link" @click="go(doc.id)">查看当前版 V{{doc.version}}</button></div>
    <Article :source="ver.text" :format="doc.format" :line="line" @locate="locate"/>
    <div class="block-head"><button class="link" :disabled="index<=0" @click="go(docs[index-1].id)">← 上一篇</button><span class="spacer"/><button class="link" :disabled="index===docs.length-1" @click="go(docs[index+1].id)">下一篇 →</button></div>
    <hr>
    <div class="block-head"><h2>附件</h2><button v-if="write" @click="open('attachment',{id:doc.id})" class="link">添加附件</button></div>
    <small v-if="!article.attachments.length">暂无附件</small>
    <div v-for="a in article.attachments" :key="a.id" class="block-head">{{a.name}} · {{size(a.bytes)}}<button v-if="allowed('download')" @click="download(a)"><Download/>下载</button></div>
    <div class="block-head"><h2><History/> 历史版本</h2><button v-if="manage" class="link" @click="safe(async()=>{await post(docURL(doc.id)+'/rebuild')},'已从原件重建索引')">从原件重建</button></div>
    <div class="block-head" v-for="v in article.history" :key="v.version">
     <button class="link" @click="go(doc.id,v.version)">V{{v.version}}</button>
     <small>{{stamp(v.available_at)}} · {{short(v.author)}}</small><span>{{v.summary}}</span><span class="spacer"/>
     <button v-if="v.version!==doc.version" class="link" @click="history(v.version)">对比当前版</button>
    </div>
   </template>
   <template v-else>
    <h2>{{library.name}}</h2><p>{{library.data.description||'暂无说明'}}</p>
    <div class="block-head"><small>维护人 {{library.data.owner||'未指定'}} · {{docs.length}} 篇文档 · 当前正文 {{size(docs.reduce((s,d)=>s+d.bytes,0))}}</small>
     <button v-if="manage&&businesses.length" class="link" @click="open('link',{business_id:businesses[0].id,attached:true})">关联业务</button>
    </div>
    <hr><h2>最近更新</h2>
    <Empty v-if="!docs.length" title="本库还没有可读文档"/>
    <div class="block-head" v-for="d in docs.slice().sort((a,b)=>b.updated_at.localeCompare(a.updated_at)).slice(0,12)" :key="d.id">
     <button class="link" @click="go(d.id)">{{d.name}}</button><small>V{{d.version}} · {{stamp(d.updated_at)}}</small>
    </div>
   </template>
  </div>
 </div>
 <section v-else-if="trash&&space" class="card pad stack"><h2>文档回收站</h2>
  <p class="notice">删除内容已退出搜索和阅读。未配置保留期限时持续保留，不自动清除。</p>
  <Empty title="回收站为空" v-if="!docs.length"/>
  <div v-for="d in docs" :key="d.id" class="block-head"><b>{{d.name}}</b><small>{{d.path}} · {{short(d.deleted_by)}} 于 {{stamp(d.deleted_at)}} 删除</small>
   <button @click="safe(async()=>{await post(docURL(d.id)+'/recover');await load()},'已恢复到原目录')">恢复</button></div>
 </section>
</div>

<ModelLink v-if="modelDialog" :id="modelDialog" @close="modelDialog=''"/>
<Upload v-if="dialog==='upload'" :url="url" :docs="docs" :folders="folders" :manage="manage" @done="load" @close="close"/>
<Modal v-else-if="dialog" :title="titles[dialog]" :busy="busy" :wide="['write','history'].includes(dialog)" @close="close" @submit="submit" :readonly="dialog==='history'&&!write||preview?.conflict"
 :confirm="({write:'保存版本',history:'恢复为新版本',delete:'确认移入回收站',move:preview?'确认移动':'预览影响',share:preview?'确认更改':'预览权限'} as Row)[dialog]">
 <div v-if="['library','create'].includes(dialog)" class="fields">
  <label>名称<input required maxlength="100" v-model.trim="form.name"></label>
  <label>负责人<input v-model="form.owner" maxlength="80"></label>
  <label class="full">用途<textarea v-model="form.description" maxlength="500"></textarea></label>
  <label v-if="!form.id">归属组<select required v-model="form.group_id"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>状态<select v-model="form.state"><option value="active">启用</option><option value="disabled">停用</option></select></label>
  <p class="notice full">负责人不会自动获得权限。请通过平台角色授权组成员。</p>
  <div class="full" v-if="form.id&&allowed('model',form.id)"><button type="button" @click="modelDialog=form.id"><Settings/>模型引用</button><p class="muted">独立选择本库的系统模型和用途。普通搜索、正文阅读和导入均不调用模型。</p></div>
 </div>
 <div v-if="dialog==='folder'" class="fields">
  <label>目录名称<input v-model="form.name" required></label>
  <label>阅读顺序<input type="number" v-model.number="form.position"></label>
  <label v-if="!form.id" class="full">上级目录<select v-model="form.parent"><option value="">库首页</option><option v-for="f in folders" :key="f.id" :value="f.id">{{f.path}}</option></select></label>
  <CheckList class="full" :items="members" v-model="form.restricted_to" title="收窄到指定组，留空继承"/>
 </div>
 <div v-if="dialog==='write'" class="stack">
  <div class="fields">
   <label>标题<input v-model="form.name" required maxlength="160"></label>
   <label>格式<select v-model="form.format" :disabled="!!form.id"><option value="md">Markdown</option><option value="txt">纯文本</option></select></label>
   <label v-if="!form.id" class="full">目录<select v-model="form.folder"><option value="">库首页</option><option v-for="f in folders" :key="f.id" :value="f.id">{{f.path}}</option></select></label>
  </div>
  <div class="notice" v-if="draft?.exists&&draft.text!==form.text">发现个人草稿，基于 V{{draft.base}} · {{stamp(draft.updated_at)}}<button type="button" class="link" @click="form.text=draft?.text;form.base=draft?.base">载入草稿</button></div>
  <label>正文 {{draftState}}<textarea class="mono" style="height:30vh" required v-model="form.text" @input="changed"></textarea></label>
  <details><summary>预览正文</summary><Article :source="form.text" :format="form.format"/></details>
  <label>修改说明<input v-model="form.summary" maxlength="160"></label>
  <div v-if="conflict" class="stack"><p class="warning">以下是与当前 V{{conflict.version}} 的差异。请合并修改后再次保存。</p>
   <Diff :before="conflict.text" :after="form.text"/>
   <button type="button" @click="form.base=conflict?.version;conflict=undefined">已核对差异，基于最新版继续</button>
  </div>
 </div>
 <div v-if="dialog==='history'" class="stack"><p>从 V{{form.version.version}} 恢复到 V{{form.old.version}} 将新增一个版本。</p>
  <Diff :before="form.version.text" :after="form.old.text"/></div>
 <div v-if="dialog==='move'" class="stack">
  <label>将 {{form.documents.length}} 篇文档移动到<select v-model="form.folder" @change="preview=undefined"><option value="">库首页</option><option v-for="f in folders" :key="f.id" :value="f.id">{{f.path}}</option></select></label>
  <label>起始顺序<input type="number" v-model.number="form.position" @input="preview=undefined"></label>
  <p class="notice">保留原目录限制，并叠加目标目录的限制。跨库移动未开放。</p>
  <div v-if="preview"><div v-for="p in preview.items" :key="p.id">{{p.name}} · {{p.from||'库首页'}} → {{preview.target||'库首页'}} · {{p.conflict?'同名冲突':p.after?.length?'限制至 '+p.after.map(short).join('、'):'继承库权限'}}</div></div>
 </div>
 <div v-if="dialog==='share'" class="stack">
  <CheckList :items="members" v-model="form.restricted_to" @update:model-value="preview=undefined" title="限制可见组，留空继承"/>
  <p class="notice">仅对已有库阅读权限的组生效，继续受父目录限制。</p>
  <p v-if="preview">原范围 {{preview.before?.map(short).join('、')||'继承'}} → 新范围 {{preview.after?.map(short).join('、')||'继承'}}</p>
 </div>
 <p class="warning" v-if="dialog==='delete'">《{{doc.name}}》及其历史版本和附件将立即停止对外提供。</p>
 <label v-if="dialog==='attachment'">仅供下载，不会解析或进入索引<input type="file" required @change="form.file=($event.target as HTMLInputElement).files?.[0]"></label>
 <div v-if="dialog==='link'" class="fields">
  <label>业务及环境<select v-model="form.business_id" required><option v-for="b in businesses" :key="b.id" :value="b.id">{{b.name}} · {{b.data.environment}}</option></select></label>
  <label>操作<select v-model="form.attached"><option :value="true">关联</option><option :value="false">解除关联</option></select></label>
  <p class="notice full">关联提供导航和检索筛选，不改变授权。</p>
 </div>
</Modal>
</template>
<style scoped>
.filters,.branch{display:flex;align-items:center;gap:9px}.filters{flex-wrap:wrap}
.filters select,.filters input[type=date]{width:auto;max-width:180px}.filters .input-wrap{flex:1;min-width:200px}
.shelf{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(276px,100%),1fr));gap:16px}
.shelf h2 button,.hit h2 button{font-size:17px;padding:0;white-space:normal;text-align:left;overflow-wrap:anywhere}
.shelf .card p{min-height:3em;overflow-wrap:anywhere}
.iconbox{width:40px;height:40px;display:grid;place-items:center;color:var(--primary);background:var(--soft);border-radius:10px;margin-right:auto}
.iconbox svg{width:23px;height:23px}
.hit{border-top:1px solid var(--edge);padding:15px 0;overflow-wrap:anywhere}
.columns{display:grid;grid-template-columns:minmax(205px,24%) minmax(0,1fr);gap:16px;align-items:start}
.contents{position:sticky;top:12px;max-height:76vh;overflow:auto}.branch{border-radius:7px;gap:4px;min-height:36px}
.branch.on{background:var(--soft)}.branch .item{flex:1;justify-content:start;color:var(--text);white-space:normal;overflow-wrap:anywhere;text-align:left}
.branch.on .item{color:var(--primary)}.branch:hover{background:var(--hover)}
.paper{padding:clamp(16px,2vw,34px);min-height:390px;min-width:0;overflow-wrap:anywhere}
.book .block-head{flex-wrap:wrap;gap:8px}
@media(max-width:800px){.columns{grid-template-columns:1fr}.contents{position:static;max-height:265px}.filters .input-wrap{flex-basis:100%}}
</style>
