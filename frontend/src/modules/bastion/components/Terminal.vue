<script setup lang="ts">
import {computed,onMounted,onBeforeUnmount,ref} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {FolderOpen,ArrowUpFromLine,ArrowDownToLine,LogOut,RefreshCw} from '@lucide/vue'
import {stamp,saveFile,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
const {entry}=defineProps<{entry:Row}>()
const emit=defineEmits(['close'])
const interactive=entry.mode==='ssh'
const hasFiles=computed(()=>interactive&&['list','upload','download'].some(op=>entry.operations.includes(op)))
const mount=ref<HTMLElement>(),state=ref('connecting'),files=ref<string[]>([]),file=ref<File>(),name=ref(''),pending=ref(false)
const path=ref('.'),entries=ref<Row[]>([]),sshFile=ref<File>(),fileNote=ref(''),fileRoot=ref('')
const downloads=new Map<string,{name:string,size:number,chunks:Uint8Array[]}>()
const permitted=(op:string)=>entry.operations.includes(op)
const labels:Row={connecting:'等待身份核验',ready:'已连接',closed:'已结束'}
const reasons:Row={exit:'主动退出',idle:'空闲超时',interrupt:'已被中断',revoked:'访问授权已撤销',authorization:'授权核验失败',expired:'授权已到期',account:'账号不可用',host_identity:'主机指纹不匹配',connection:'目标连接失败',policy:'策略已变更',unknown:'远端结果未知，需核验',storage:'审计存储写入失败',disconnected:'连接已断开'}
const terminal=new Terminal({fontSize:14,rows:interactive?26:15,cols:interactive?100:80,cursorBlink:true,scrollback:interactive?1000:250,allowProposedApi:false,theme:{background:'#102432',foreground:'#deebf3',cursor:'#74d6c8'},convertEol:true})
const fit=new FitAddon()
let socket:WebSocket|undefined,observer:ResizeObserver|undefined,resizeHook:any,disposed=false
const prompt=()=>terminal.write('\x1b[36mviewer › \x1b[0m')
function toBase64(bytes:Uint8Array){
  let s=''
  for(let i=0;i<bytes.length;i+=0x8000)s+=String.fromCharCode(...bytes.subarray(i,i+0x8000))
  return btoa(s)
}
function fromBase64(s:string){
  const raw=atob(s||''),out=new Uint8Array(raw.length)
  for(let i=0;i<raw.length;i++)out[i]=raw.charCodeAt(i)
  return out
}
function newID(){
  try{return crypto.randomUUID()}catch{
    return 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g,c=>{
      const v=Math.floor(Math.random()*16);return (c==='x'?v:(v&3)|8).toString(16)
    })
  }
}
function raw(data:Row){
  if(socket?.readyState===WebSocket.OPEN&&state.value==='ready')socket.send(JSON.stringify(data))
}
function send(data:Row){
  if(!pending.value&&socket?.readyState===WebSocket.OPEN&&state.value==='ready'){
    socket.send(JSON.stringify(data));pending.value=true
  }
}
function sendInput(text:string){
  if(!interactive||state.value!=='ready'||!permitted('command'))return
  const bytes=new TextEncoder().encode(text)
  for(let i=0;i<bytes.length;i+=4096)raw({op:'input',data:toBase64(bytes.subarray(i,i+4096))})
}
function close(){
  if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({op:'exit'}))
  socket?.close()
  emit('close')
}
function end(reason:string){
  if(state.value==='closed'||disposed)return
  state.value='closed';pending.value=false
  terminal.writeln('\r\n[会话结束] '+(reasons[reason]||'连接已断开，不能恢复旧会话'))
}
function frame(payload:Row){
  if(payload.type==='ready'){
    state.value='ready'
    terminal.writeln('目标身份已核验  ·  '+(entry.recording?'录像已启用':'会话留痕已启用'))
    if(entry.mode==='readonly'){
      terminal.writeln(permitted('command')?'可用检查   health   space   uptime     退出   exit':'仅允许连接，未授权执行检查')
      prompt();terminal.focus()
    }else terminal.writeln('受限目录 /files   ·   仅可交换单个规范 JSON 诊断报告')
  }else if(payload.type==='closed'){
    end(payload.reason)
  }else if(payload.type==='result'){
    pending.value=false
    if(payload.status==='succeeded'){
      terminal.writeln([payload.name,payload.output,payload.sha256].filter(Boolean).join('  '))
      if(payload.files)files.value=payload.files
      if(payload.data&&payload.op==='download')saveFile(payload.name,atob(payload.data),'application/json')
    }else terminal.writeln('\x1b[33m'+(payload.status==='denied'?'已拦截，未授权或输入不符合策略':'操作未完成 · '+payload.output)+'\x1b[0m')
    if(entry.mode==='readonly')prompt()
  }
}
function saveDownload(fileName:string,chunks:Uint8Array[]){
  const blob=new Blob(chunks.map(chunk=>new Uint8Array(chunk)),{type:'application/octet-stream'})
  const link=document.createElement('a'),url=URL.createObjectURL(blob)
  link.href=url;link.download=fileName.split('/').pop()||fileName;link.click()
  setTimeout(()=>URL.revokeObjectURL(url),500)
}
function listFiles(){if(!interactive||!permitted('list'))return;fileNote.value='读取目录中…';raw({op:'list',name:path.value||'.'})}
function enterDir(item:Row){
  if(!item.dir)return
  path.value=item.path||item.name
  listFiles()
}
function parentDir(){
  if(!path.value||path.value==='.')return
  const cut=path.value.lastIndexOf('/')
  path.value=cut<0?'.':path.value.slice(0,cut)
  listFiles()
}
function downloadItem(item:Row){
  if(!permitted('download')||item.dir)return
  const id=newID()
  downloads.set(id,{name:item.path||item.name,size:item.size,chunks:[]})
  fileNote.value='正在下载 '+(item.path||item.name)
  raw({op:'download',transfer_id:id,name:item.path||item.name})
}
async function uploadSSH(){
  const f=sshFile.value
  if(!f||!permitted('upload'))return
  if(f.size>64*1024*1024){fileNote.value='单文件不能超过 64 MiB';return}
  const id=newID(),base=path.value==='.'?'':path.value+'/'
  const target=(base+f.name).replace(/^\.\//,'')
  fileNote.value='正在上传 '+target
  raw({op:'upload.start',transfer_id:id,name:target,size:f.size})
  for(let offset=0;offset<f.size;offset+=64*1024){
    const bytes=new Uint8Array(await f.slice(offset,offset+64*1024).arrayBuffer())
    if(socket?.readyState!==WebSocket.OPEN||state.value!=='ready'){fileNote.value='连接已断开';return}
    raw({op:'upload.chunk',transfer_id:id,offset,data:toBase64(bytes)})
  }
  raw({op:'upload.end',transfer_id:id})
  sshFile.value=undefined
}
function interactiveFrame(payload:Row){
  if(payload.type==='ready'){
    state.value='ready';fileRoot.value=payload.file_root||'/'
    terminal.writeln('AIOps SSH 交互会话已建立  ·  '+(entry.recording?'完整终端录像与命令记录已启用':'会话留痕已启用'))
    terminal.focus()
  }else if(payload.type==='output'){
    terminal.write(fromBase64(payload.data))
  }else if(payload.type==='closed'){
    end(payload.reason)
  }else if(payload.type==='file.list'){
    path.value=payload.path||'.';entries.value=payload.items||[];fileNote.value=''
  }else if(payload.type==='file.started'){
    if(payload.op==='download')downloads.set(payload.id,{name:payload.name,size:payload.size,chunks:[]})
    if(payload.op==='upload')fileNote.value='正在上传 '+payload.name
  }else if(payload.type==='file.chunk'){
    const d=downloads.get(payload.id);if(d)d.chunks.push(fromBase64(payload.data))
  }else if(payload.type==='file.done'){
    const d=downloads.get(payload.id)
    if(payload.op==='download'&&d){saveDownload(payload.name,d.chunks);downloads.delete(payload.id);fileNote.value='已下载 '+payload.name}
    if(payload.op==='upload'){fileNote.value='已上传 '+payload.name;if(permitted('list'))listFiles()}
  }else if(payload.type==='file.error'){
    if(payload.id)downloads.delete(payload.id)
    fileNote.value=payload.message||'文件操作失败'
  }
}
function key(input:string){
  if(state.value!=='ready'||entry.mode!=='readonly'||pending.value)return
  if(input==='\r'){
    const raw=buffer;buffer='';terminal.write('\r\n')
    if(!raw){prompt();return}
    if(raw==='exit'){close();return}
    if(['health','space','uptime'].includes(raw))send({op:'command',name:raw})
    else send({op:'blocked'})
  }else if(input==='\x7f'){
    if(buffer.length){buffer=buffer.slice(0,-1);terminal.write('\b \b')}
  }else if(/^[a-z]{1,16}$/.test(input)&&buffer.length+input.length<=16){
    buffer+=input;terminal.write(input)
  }else{
    buffer='';terminal.write('\r\n');send({op:'blocked'})
  }
}
let buffer=''
async function upload(){
  const f=file.value
  if(!f||f.size>256||!f.size){terminal.writeln('文件须为 1 至 256 字节');return}
  send({op:'upload',name:f.name,data:toBase64(new Uint8Array(await f.arrayBuffer()))})
}
onMounted(()=>{
  terminal.loadAddon(fit);terminal.open(mount.value!)
  observer=new ResizeObserver(()=>{if(mount.value?.clientWidth)fit.fit()});observer.observe(mount.value!)
  if(interactive){
    terminal.onData(sendInput)
    resizeHook=terminal.onResize(({cols,rows})=>raw({op:'resize',cols,rows}))
    fit.fit()
  }else terminal.onData(key)
  terminal.writeln('AIOps  /  受控运维访问')
  socket=new WebSocket((location.protocol==='https:'?'wss://':'ws://')+location.host+'/api/bastion/v1/terminal')
  socket.onopen=()=>{
    const hello:Row={session_id:entry.session_id,ticket:entry.ticket}
    if(interactive){hello.cols=terminal.cols;hello.rows=terminal.rows}
    socket?.send(JSON.stringify(hello));entry.ticket=''
  }
  socket.onmessage=evt=>{if(!disposed){const payload=JSON.parse(evt.data);if(interactive)interactiveFrame(payload);else frame(payload)}}
  socket.onclose=()=>end('disconnected')
})
onBeforeUnmount(()=>{disposed=true;observer?.disconnect();resizeHook?.dispose();socket?.close();terminal.dispose()})
</script>
<template>
<Modal wide readonly :title="interactive?'SSH 交互会话':(entry.mode==='readonly'?'Web SSH · 只读检查':'SFTP · 诊断报告')" @close="close">
<div class="stack">
<div class="row"><span class="tag" :class="{ok:state==='ready'}">{{labels[state]}}</span><small>最晚结束 {{stamp(entry.expires_at)}}</small><span class="spacer"/><button type="button" @click="close"><LogOut/>退出</button></div>
<div class="console"><div class="screen" ref="mount"></div></div>
<template v-if="entry.mode==='files'">
 <p class="muted">文件名格式为 report-数字.json，最大 256 字节。文件需采用以下紧凑格式，禁止覆盖。</p>
 <code>{"health":1,"space":20,"uptime":120}</code>
 <fieldset :disabled="pending||state!=='ready'" class="stack">
  <div class="row" v-if="permitted('list')"><button type="button" @click="send({op:'list'})"><FolderOpen/>读取目录</button>
  <button type="button" class="link" v-for="f in files" @click="name=f">{{f}}</button></div>
  <div class="row" v-if="permitted('download')"><input placeholder="输入报告文件名" v-model.trim="name"><button type="button" :disabled="!name" @click="send({op:'download',name})"><ArrowDownToLine/>下载</button></div>
  <div class="row" v-if="permitted('upload')"><input type="file" accept=".json" @change="file=($event.target as HTMLInputElement).files?.[0]"><button type="button" @click="upload" :disabled="!file"><ArrowUpFromLine/>上传</button></div>
 </fieldset>
</template>
<template v-if="interactive">
 <p class="muted">完整交互式 SSH（PTY）。所有键盘输入、输出和阻断结果都会被记录；关闭或退出后可在“会话审计”回放。</p>
 <template v-if="hasFiles">
  <div class="stack">
   <div class="row"><b>SFTP 文件管理</b><small class="muted">根目录 {{fileRoot}} · 当前 {{path}}</small></div>
   <div class="row">
    <button type="button" :disabled="!permitted('list')" @click="listFiles"><RefreshCw/>刷新</button>
    <button type="button" :disabled="!permitted('list')||path==='.'" @click="parentDir"><FolderOpen/>上级</button>
    <input v-model.trim="path" placeholder="相对根目录的路径" @keyup.enter="listFiles">
   </div>
   <div v-if="entries.length" class="item-list">
    <button v-for="e in entries" :key="e.path" type="button" class="file-row" @click="e.dir?enterDir(e):downloadItem(e)">{{e.dir?'📁 ':'📄 '}}{{e.name}} <small>{{e.dir?'':e.size}}</small></button>
   </div>
   <div v-if="permitted('upload')" class="row">
    <input type="file" @change="sshFile=($event.target as HTMLInputElement).files?.[0]">
    <button type="button" :disabled="!sshFile" @click="uploadSSH"><ArrowUpFromLine/>上传到当前目录</button>
   </div>
   <p class="muted">{{fileNote}}</p>
  </div>
 </template>
 <p v-else class="muted">该会话未授权 SFTP 文件操作；仍可使用终端命令。</p>
</template>
</div>
</Modal>
</template>
<style scoped>
.console{border-radius:10px;background:#102432;padding:18px 14px}.screen{width:100%;height:min(46vh,440px);min-height:200px}.screen :deep(.xterm-helper-textarea){min-height:0;padding:0;border:0}fieldset{border:0;margin:0;padding:0}
.item-list{display:flex;flex-direction:column;gap:2px;max-height:180px;overflow:auto;border:1px solid var(--line,#dbe4ea);border-radius:8px;padding:4px}
.file-row{display:flex;justify-content:space-between;width:100%;text-align:left;background:none;border:0;padding:4px 6px;cursor:pointer;color:inherit}
.file-row:hover{background:var(--soft,#f1f6f8)}
</style>
