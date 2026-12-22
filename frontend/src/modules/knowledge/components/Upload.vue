<script setup lang="ts">
import {ref} from 'vue'
import {post,put,ApiError, type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
const props=defineProps<{url:string,folders:Row[],docs:Row[],manage:boolean}>()
const emit=defineEmits(['close','done'])
const folders=[...props.folders], docs=[...props.docs]
const files=ref<{file:File,status:string,path:string}[]>([]),mode=ref('skip'),dest=ref(''),busy=ref(false)
function select(event:Event){
 const list=(event.target as HTMLInputElement).files
 files.value=Array.from(list||[]).map(file=>({file,status:'等待导入',path:file.webkitRelativePath||file.name}))
}
async function upload(){
 busy.value=true
 try{
  for(const item of files.value){
   if(item.status==='可检索')continue
   try{
    item.status='读取中'
    const pieces=item.path.split('/')
    let name=pieces.pop()!,folder=dest.value
    const format=name.toLowerCase().split('.').pop()
    if(format!=='md'&&format!=='txt'||item.file.size>2097152){item.status='仅支持 2 MiB 内的 MD 和 TXT';continue}
    const text=new TextDecoder('utf-8',{fatal:true,ignoreBOM:true}).decode(await item.file.arrayBuffer())
    item.status='处理中'
    for(const part of pieces){
     const match=folders.find(f=>f.name===part&&f.parent===folder)
     if(match){folder=match.id;continue}
     const {id}=await post(props.url+'/folders',{name:part,parent:folder})
     folders.push({name:part,parent:folder,id});folder=id
    }
    const found=docs.find(d=>d.name===name&&d.folder===folder)
    if(found&&mode.value==='skip'){item.status='已跳过同名文件';continue}
    if(found&&mode.value==='version'){
     const v=await put(props.url+'/documents/'+found.id,{name,base:found.version,text,summary:'重新导入'})
     found.version=v.version
    }else{
     if(found)name=name.replace(/\.(md|txt)$/i,'-'+crypto.randomUUID().slice(0,6)+'.$1')
     const v=await post(props.url+'/documents',{name,folder,format,text,summary:'导入原件'})
     docs.push({...v,name,folder})
    }
    item.status='可检索'
   }catch(e){item.status=e instanceof ApiError?e.message:'文件读取失败，请检查编码后重试'}
  }
  emit('done')
 }finally{busy.value=false}
}
</script>
<template>
<Modal title="批量导入" :busy="busy" confirm="导入或重试失败项" @close="emit('close')" @submit="upload">
 <div class="fields">
  <label>目标目录<select v-model="dest"><option value="">库首页</option><option v-for="f in folders" :key="f.id" :value="f.id">{{f.path}}</option></select></label>
  <label>同名处理<select v-model="mode"><option value="skip">跳过</option><option value="rename">自动改名</option><option value="version">发布新版本</option></select></label>
  <label class="full">选择 UTF-8 文本文件<input accept=".md,.txt" type="file" multiple :disabled="busy" @change="select"></label>
  <label v-if="manage" class="full">或选择文件夹，保留相对路径<input type="file" webkitdirectory multiple :disabled="busy" @change="select"></label>
 </div>
 <div class="table-wrap" v-if="files.length"><table><thead><tr><th>文件</th><th>状态</th></tr></thead><tbody><tr v-for="f in files" :key="f.path"><td>{{f.path}}</td><td>{{f.status}}</td></tr></tbody></table></div>
</Modal>
</template>
