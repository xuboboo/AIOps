<script setup lang="ts">
import {onMounted,computed,ref,watch} from 'vue'
import {base,all,post,put,can,sync,safe,short,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
const {row}=defineProps<{row:Row}>()
const emit=defineEmits(['close','saved'])
const root=base('bastion')+'policies'
const local=(s?:string|number)=>{const d=new Date(s||Date.now());return new Date(+d-d.getTimezoneOffset()*60000).toISOString().slice(0,19)}
const form=ref<Row>(row.id?{...structuredClone(JSON.parse(JSON.stringify(row.data))),name:row.name,revision:row.revision,state:row.state,starts_at:local(row.data.starts_at),ends_at:local(row.data.ends_at)}:
 {state:'disabled',mode:'readonly',starts_at:local(),ends_at:local(Date.now()+86400000),max_seconds:900,idle_seconds:120,operations:['connect'],file_root:'/',deny_commands:[],recording:true,retention_days:7,require_ticket:false,allow_parallel:false})
const denyText=ref<string>(((row.id?row.data.deny_commands:[])||[]).join('\n'))
const servers=ref<Row[]>([]),accounts=ref<Row[]>([]),busy=ref(false)
const matching=computed(()=>accounts.value.filter(a=>a.data.resource_id===form.value.server_id&&a.data.purposes.includes('bastion')))
const types=computed<Row>(()=>form.value.mode==='files'?{list:'读取目录',upload:'上传报告',download:'下载报告'}:
 form.value.mode==='ssh'?{command:'执行命令',list:'读取目录',upload:'上传文件',download:'下载文件'}:{command:'只读检查'})
function modeChanged(){
  const allowed=Object.keys(types.value)
  const next=(form.value.operations||[]).filter((o:string)=>o==='connect'||allowed.includes(o))
  if(!next.includes('connect'))next.unshift('connect')
  if(form.value.mode==='ssh'&&!next.includes('command'))next.push('command')
  form.value.operations=next
  if(form.value.mode==='ssh'){
    form.value.recording=true
    if(!form.value.file_root)form.value.file_root='/'
  }
}
function choose(){
  const name=matching.value.find(a=>a.id===form.value.account_id)?.name
  form.value.mode=name==='viewer'?'readonly':name==='exchange'?'files':'ssh'
  form.value.operations=['connect']
  modeChanged()
}
watch(()=>form.value.mode,()=>{if(form.value.mode==='ssh')form.value.recording=true})
function save(){
  busy.value=true
  safe(async()=>{
    const f=form.value
    const body:Row={...f,starts_at:new Date(f.starts_at).toISOString(),ends_at:new Date(f.ends_at).toISOString()}
    if(body.mode==='ssh'){
      body.deny_commands=denyText.value.split(/\r?\n/).map((s:string)=>s.trim()).filter(Boolean)
      body.recording=true
    }
    if(row.id)await put(root+'/'+row.id,body);else await post(root,body)
    await sync();emit('saved')
  },'访问策略已保存').finally(()=>busy.value=false)
}
onMounted(()=>safe(async()=>{
  if(row.id)return
  servers.value=(await all(base('asset')+'servers')).filter(v=>v.state==='active'&&can('bastion.server.configure',v.id)&&can('bastion.policy.create',v.group_id))
  accounts.value=await all(base('asset')+'accounts')
}))
</script>
<template>
<Modal :title="row.id?'调整访问策略':'新建访问策略'" wide @close="emit('close')" @submit="save" :busy="busy">
<div class="stack">
  <div class="fields">
   <label>策略名称<input required v-model.trim="form.name" maxlength="100"></label>
   <label>人工访问<select v-model="form.state"><option value="disabled">已停用</option><option value="active">启用</option><option value="unneeded">不需要</option></select></label>
   <label>访问方式<select v-model="form.mode" :disabled="!!row.id" @change="modeChanged">
    <option value="ssh">SSH 交互</option><option value="readonly">Web SSH · 只读检查</option><option value="files">SFTP · 报告交换</option>
   </select></label>
   <template v-if="!row.id">
   <label>服务器<select v-model="form.server_id" required @change="form.account_id='';choose()"><option v-for="s in servers" :value="s.id">{{s.name}} · {{s.data.region}}</option></select></label>
   <label>人工运维账号<select required v-model="form.account_id" @change="choose"><option v-for="a in matching" :value="a.id">{{a.name}} · {{short(a.id)}}</option></select></label>
   </template>
   <p class="full" v-else>服务器 {{form.server_id}} · 账号 {{short(form.account_id)}}</p>
   <label>生效时间<input type="datetime-local" step="1" required v-model="form.starts_at"></label><label>截止时间<input type="datetime-local" step="1" required v-model="form.ends_at"></label>
   <label>最长会话（秒）<input type="number" min="5" :max="form.mode==='ssh'?86400:3600" required v-model.number="form.max_seconds"></label><label>空闲关闭（秒）<input type="number" min="3" :max="form.max_seconds" required v-model.number="form.idle_seconds"></label>
  </div>
  <div class="row"><b>操作上限</b><label class="inline"><input type="checkbox" checked disabled>连接</label><label v-for="(name,k) in types" class="inline"><input type="checkbox" v-model="form.operations" :value="k" :disabled="form.mode==='ssh'&&k==='command'">{{name}}</label></div>
  <template v-if="form.mode==='ssh'">
   <label>SFTP 根目录（文件管理范围）<input v-model.trim="form.file_root" placeholder="/" maxlength="1024"></label>
   <p class="muted">列表、上传、下载只能访问该目录及其子目录，符号链接逃逸会被拒绝。</p>
   <label>禁止命令（每行一个正则表达式）<textarea v-model="denyText" rows="3" maxlength="8192" placeholder="(?i)\\brm\\s+-rf\\s+/&#10;\\b(shutdown|reboot)\\b"></textarea></label>
   <p class="muted">提交时先匹配禁止规则，命中后命令不会送达远端，并会写入“命令记录”。SSH 会话强制保留完整终端录像与命令记录。</p>
  </template>
  <div class="row"><label class="inline"><input type="checkbox" v-model="form.require_ticket">必须关联工单</label><label class="inline"><input type="checkbox" v-model="form.allow_parallel">允许并发</label><label class="inline"><input type="checkbox" v-model="form.recording" :disabled="form.mode==='ssh'">强制录像</label>
   <label v-if="form.recording">保留天数<input type="number" min="1" max="365" required v-model.number="form.retention_days"></label></div>
  <p class="notice">始终要求单级审批和操作审计。调整策略即撤销在途授权，现有会话也会断开。</p>
  <p class="notice">SSH 交互模式可访问已登记主机证明、账号用途含 bastion 的活动服务器，不再限定“隔离测试”；账号用户名与访问方式须匹配。只读模式仍使用 viewer 账号并只允许 health、运行时长、磁盘三项检查；文件模式仍使用 exchange 账号的 report-N.json 报告交换。执行权限仍受平台授权与审批约束。</p>
</div></Modal>
</template>
