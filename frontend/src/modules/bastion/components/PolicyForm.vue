<script setup lang="ts">
import {onMounted,computed,ref} from 'vue'
import {base,all,api,post,put,can,sync,safe,short,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
const {row}=defineProps<{row:Row}>()
const emit=defineEmits(['close','saved'])
const root=base('bastion')+'policies'
const local=(s?:string|number)=>{const d=new Date(s||Date.now());return new Date(+d-d.getTimezoneOffset()*60000).toISOString().slice(0,19)}
const form=ref<Row>(row.id?{...structuredClone(JSON.parse(JSON.stringify(row.data))),name:row.name,revision:row.revision,state:row.state,starts_at:local(row.data.starts_at),ends_at:local(row.data.ends_at)}:
 {state:'disabled',mode:'readonly',starts_at:local(),ends_at:local(Date.now()+86400000),max_seconds:900,idle_seconds:120,operations:['connect'],recording:true,retention_days:7,require_ticket:false,allow_parallel:false})
const servers=ref<Row[]>([]),accounts=ref<Row[]>([]),busy=ref(false)
const matching=computed(()=>accounts.value.filter(a=>a.data.resource_id===form.value.server_id&&a.data.purposes.includes('bastion')&&['viewer','exchange'].includes(a.name)))
function choose(){
 form.value.mode=matching.value.find(a=>a.id===form.value.account_id)?.name==='exchange'?'files':'readonly'
 form.value.operations=['connect']
}
const types=computed<Row>(()=>form.value.mode==='files'?{list:'读取目录',upload:'上传报告',download:'下载报告'}:{command:'只读检查'})
function save(){
 busy.value=true
 safe(async()=>{
  const f=form.value
  const body={...f,starts_at:new Date(f.starts_at).toISOString(),ends_at:new Date(f.ends_at).toISOString()}
  if(row.id)await put(root+'/'+row.id,body);else await post(root,body)
  await sync();emit('saved')
 },'访问策略已保存').finally(()=>busy.value=false)
}
onMounted(()=>safe(async()=>{
 if(row.id)return
 servers.value=(await all(base('asset')+'servers')).filter(v=>v.data.test&&v.state==='active'&&can('bastion.server.configure',v.id)&&can('bastion.policy.create',v.group_id))
 accounts.value=await all(base('asset')+'accounts')
}))
</script>
<template>
<Modal :title="row.id?'调整访问策略':'新建访问策略'" wide @close="emit('close')" @submit="save" :busy="busy">
<div class="stack">
 <div class="fields">
  <label>策略名称<input required v-model.trim="form.name" maxlength="100"></label>
  <label>人工访问<select v-model="form.state"><option value="disabled">已停用</option><option value="active">启用</option><option value="unneeded">不需要</option></select></label>
  <template v-if="!row.id">
  <label>测试服务器<select v-model="form.server_id" required @change="form.account_id='';choose()"><option v-for="s in servers" :value="s.id">{{s.name}} · {{s.data.region}}</option></select></label>
  <label>人工运维账号<select required v-model="form.account_id" @change="choose"><option v-for="a in matching" :value="a.id">{{a.name}} · {{short(a.id)}}</option></select></label>
  </template>
  <p class="full" v-else>服务器 {{form.server_id}} · 账号 {{short(form.account_id)}}</p>
  <label>生效时间<input type="datetime-local" step="1" required v-model="form.starts_at"></label><label>截止时间<input type="datetime-local" step="1" required v-model="form.ends_at"></label>
  <label>最长会话（秒）<input type="number" min="5" max="3600" required v-model.number="form.max_seconds"></label><label>空闲关闭（秒）<input type="number" min="3" :max="form.max_seconds" required v-model.number="form.idle_seconds"></label>
 </div>
 <div class="row"><b>操作上限</b><label class="inline"><input type="checkbox" checked disabled>连接</label><label v-for="(name,k) in types" class="inline"><input type="checkbox" v-model="form.operations" :value="k">{{name}}</label></div>
 <div class="row"><label class="inline"><input type="checkbox" v-model="form.require_ticket">必须关联工单</label><label class="inline"><input type="checkbox" v-model="form.allow_parallel">允许并发</label><label class="inline"><input type="checkbox" v-model="form.recording">强制录像</label>
 <label v-if="form.recording">保留天数<input type="number" min="1" max="365" required v-model.number="form.retention_days"></label></div>
 <p class="notice">始终要求单级审批和操作审计。调整策略即撤销在途授权，现有会话也会断开。</p>
 <p class="notice">当前仅支持标记为“隔离测试”的服务器：只读模式使用 viewer 账号，文件模式使用 exchange 账号，并需先在“资产与配置 → 账号关联”登记主机证明。会话只能执行健康、运行时长、磁盘三项检查，或列出、上传、下载 report-N.json，没有交互式终端；会话记录按操作生成回放，不是终端录像。</p>
</div></Modal>
</template>
