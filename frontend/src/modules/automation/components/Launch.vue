<script setup lang="ts">
import {computed,ref,onMounted} from 'vue'
import {all,api,post,safe,can,base,stamp,query,notify,type Row} from '../../../api/platformV1'
import Modal from '../../../components/platform/Modal.vue'
import CheckList from '../../../components/platform/CheckList.vue'
import Scope from './Scope.vue'
const props=defineProps<{template:Row}>()
const emit=defineEmits(['close','added'])
const root=base('automation'),v=props.template
const servers=ref<Row[]>([]),accounts=ref<Row[]>([]),collections=ref<Row[]>([]),selection=ref<string[]>([])
const busy=ref(false),preview=ref<Row>(),identities=ref<Row>({})
const spec=ref<Row>({template_id:v.id,version:v.data.active,batch_size:1,timeout_seconds:v.data.engine==='ansible-runner-v1'?30:15,collection_id:'',purpose:'inspection',channels:['inbox']})
const choices=computed(()=>servers.value.filter(a=>a.data.test&&a.data.environment==='测试'&&can('automation.server.execute',a.id)).map(a=>({id:a.id,name:a.name,sub:a.data.address+' · '+a.data.region})))
function available(id:string){return accounts.value.filter(a=>a.data.resource_id===id&&a.data.purposes.includes('automation')&&can('automation.account.use',a.id))}
function chooseCollection(){
 const col=collections.value.find(c=>c.id===spec.value.collection_id)
 selection.value=col?.data.members.slice()||[]
}
onMounted(async()=>{
 busy.value=true
 await safe(async()=>{
  const prefix=base('asset'),q='?'+query({group:v.group_id,state:'active'})
  const [nodes,users,lists]=await Promise.all([all(prefix+'servers'+q),all(prefix+'accounts'+q),all(prefix+'collections'+q)])
  servers.value=nodes
  accounts.value=users.filter(a=>a.group_id===v.group_id)
  if(v.retry){
   const previous=v.retry.snapshot.parameters
   Object.assign(spec.value,{purpose:previous.purpose,timeout_seconds:previous.timeout_seconds,batch_size:previous.batch_size})
   for(const {server_id,account_id} of previous.targets||[]){
    if(v.server&&v.server!==server_id)continue
    if(!choices.value.some(c=>c.id===server_id))continue
    selection.value.push(server_id)
    if(available(server_id).some(a=>a.id===account_id))identities.value[server_id]=account_id
   }
  }
  collections.value=lists.filter(c=>can('automation.collection.use',c.id))
 })
 busy.value=false
})
async function submit(){
 busy.value=true
 await safe(async()=>{
  if(!preview.value){
   if(!selection.value.length){notify('请选择至少一个测试目标','error');return}
   const targets=selection.value.map(id=>({server_id:id,account_id:identities.value[id]}))
   preview.value=await post(root+'preview',{...spec.value,targets})
  }else{
   const r=await post(root+'jobs',{preview:preview.value.id,digest:preview.value.digest})
   notify('已提交审批');emit('added',r.id)
  }
 })
 busy.value=false
}
</script>
<template>
<Modal wide :busy="busy" :title="preview?'确认执行范围':'发起标准作业'" :confirm="preview?'提交审批':'预检整单'" @submit="submit" @close="emit('close')">
 <div v-if="preview" class="stack">
  <Scope :plan="preview.plan"/>
  <p class="notice">预览有效至 {{stamp(preview.expires_at)}}。执行前将重新检查权限、脚本版本和主机身份。</p>
 </div>
 <div class="stack" v-else>
  <h2>{{v.name}} · V{{spec.version}}</h2>
  <p v-if="v.retry" class="notice">{{v.server?'复查会在该主机执行原模板的全部检查。':'重新申请会生成新作业。'}}已按当前权限预选 {{selection.length}} 台，原作业共 {{v.retry.snapshot.targets.length}} 台。请核对已成功的步骤并调整范围，重新预检和审批。</p>
  <div class="fields">
   <label>目的<select v-model="spec.purpose"><option value="inspection">例行巡检</option><option value="diagnosis">故障排查</option><option value="verification">变更后验证</option><option value="remediation">自主处置（白名单动作）</option></select></label>
   <label>目标来源<select v-model="spec.collection_id" @change="chooseCollection"><option value="">单独选择资产</option><option v-for="c in collections" :value="c.id" :key="c.id">{{c.name}}</option></select></label>
   <label>每批台数<input type="number" min="1" max="5" required v-model.number="spec.batch_size"></label>
   <label>单步超时（秒）<input type="number" min="2" max="45" required v-model.number="spec.timeout_seconds"></label>
  </div>
  <CheckList v-if="!spec.collection_id" title="测试资产" :items="choices" v-model="selection"/>
  <div class="fields">
   <label v-for="id in selection" :key="id">{{choices.find(c=>c.id===id)?.name||'该目标不适用'}} · 执行账号
    <select required v-model="identities[id]"><option :value="undefined">选择已认证账号</option>
     <option v-for="a in available(id)" :key="a.id" :value="a.id">{{a.name}}</option>
    </select>
   </label>
  </div>
  <p class="notice">只允许已核验的隔离测试主机和专用账号。审批冻结实际清单，集合新增成员不会自动加入。</p>
 </div>
 <template #extra><button v-if="preview" type="button" @click="preview=undefined">返回调整</button></template>
</Modal>
</template>
