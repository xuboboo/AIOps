<script setup lang="ts">
import {onMounted,onBeforeUnmount,ref} from 'vue'
import {Terminal} from '@xterm/xterm'
import {FitAddon} from '@xterm/addon-fit'
import '@xterm/xterm/css/xterm.css'
import {FolderOpen,ArrowUpFromLine,ArrowDownToLine,LogOut} from '@lucide/vue'
import {stamp,saveFile,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
const {entry}=defineProps<{entry:Row}>()
const emit=defineEmits(['close'])
const mount=ref<HTMLElement>(),state=ref('connecting'),files=ref<string[]>([]),file=ref<File>(),name=ref(''),pending=ref(false)
const permitted=(op:string)=>entry.operations.includes(op)
const labels:Row={connecting:'等待身份核验',ready:'已连接',closed:'已结束'}
const reasons:Row={exit:'主动退出',idle:'空闲超时',interrupt:'已被中断',revoked:'访问授权已撤销',authorization:'授权核验失败',expired:'授权已到期',account:'账号不可用',host_identity:'主机指纹不匹配',connection:'目标连接失败',policy:'策略已变更',unknown:'远端结果未知，需核验'}
const terminal=new Terminal({fontSize:14,rows:15,cols:80,cursorBlink:true,scrollback:250,allowProposedApi:false,theme:{background:'#102432',foreground:'#deebf3',cursor:'#74d6c8'},convertEol:true})
const fit=new FitAddon()
let socket:WebSocket|undefined,observer:ResizeObserver|undefined,buffer='',disposed=false
const prompt=()=>terminal.write('\x1b[36mviewer › \x1b[0m')
function send(data:Row){
 if(!pending.value&&socket?.readyState===WebSocket.OPEN&&state.value==='ready'){
  socket.send(JSON.stringify(data));pending.value=true
 }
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
async function upload(){
 const f=file.value
 if(!f||f.size>256||!f.size){terminal.writeln('文件须为 1 至 256 字节');return}
 send({op:'upload',name:f.name,data:btoa(String.fromCharCode(...new Uint8Array(await f.arrayBuffer())))})
}
onMounted(()=>{
 terminal.loadAddon(fit);terminal.open(mount.value!)
 observer=new ResizeObserver(()=>{if(mount.value?.clientWidth)fit.fit()});observer.observe(mount.value!)
 terminal.onData(key)
 terminal.writeln('AIOps  /  受控运维访问')
 socket=new WebSocket('wss://'+location.host+'/api/bastion/v1/terminal')
 socket.onopen=()=>{
  socket?.send(JSON.stringify({session_id:entry.session_id,ticket:entry.ticket}))
  entry.ticket=''
 }
 socket.onmessage=evt=>{if(!disposed)frame(JSON.parse(evt.data))}
 socket.onclose=()=>end('disconnected')
})
onBeforeUnmount(()=>{disposed=true;observer?.disconnect();socket?.close();terminal.dispose()})
</script>
<template>
<Modal wide readonly :title="entry.mode==='readonly'?'Web SSH · 只读检查':'SFTP · 诊断报告'" @close="close">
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
</div>
</Modal>
</template>
<style scoped>
.console{border-radius:10px;background:#102432;padding:18px 14px}.screen{width:100%;height:min(36vh,330px);min-height:170px}.screen :deep(.xterm-helper-textarea){min-height:0;padding:0;border:0}fieldset{border:0;margin:0;padding:0}
</style>
