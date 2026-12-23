<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {Plus,Trash2} from '@lucide/vue'
import {Modal,all,post,can,root,safe,short,type Row} from './ui'
const {project,terminals}=defineProps<{project:Row,terminals:Row[]}>()
const emit=defineEmits(['close','saved'])
const files=ref<Row[]>([]),busy=ref(false),opens=ref(''),versions=ref(''),example=ref<Row>()
const form=ref<Row>({customers:[],terminals:[],mandatory:false,percent:100,items:[{component:'app'}]})
const devices=computed(()=>terminals.filter(t=>t.data.arch===form.value.arch&&t.data.platform===form.value.platform&&t.data.family===form.value.family))
const customers=computed(()=>Object.fromEntries(devices.value.map(t=>[t.data.customer,t.data.customer_name])))
function target(){
 const {arch,platform,family}=example.value!.data
 Object.assign(form.value,{arch,platform,family,customers:[example.value!.data.customer],terminals:[]})
}
function save(){
 busy.value=true
 safe(async()=>{
  await post(root+'ota/'+project.id+'/packages',{...form.value,opens:opens.value?new Date(opens.value).toISOString():undefined,from:versions.value.split(/[,，]/).map(x=>x.trim()).filter(Boolean)})
  emit('saved')
 },'已建立版本草稿').finally(()=>busy.value=false)
}
onMounted(()=>safe(async()=>{files.value=(await all(root+'artifacts')).filter(f=>can('delivery.project.use',f.project_id)&&f.group_id===project.group_id)}))
</script>
<template>
<Modal wide title="新建分发版本" :busy="busy" @close="emit('close')" @submit="save">
<div class="stack">
 <div class="fields">
 <label>版本号<input v-model.trim="form.version" placeholder="1.2.0" required></label>
 <label>终端类型与系统<select required v-model="example" @change="target"><option v-for="t in terminals" :value="t">{{t.name}} · {{t.data.family}} / {{t.data.platform}} / {{t.data.arch}}</option></select></label>
 <label class="full">更新说明<textarea required v-model.trim="form.notes" maxlength="1600"></textarea></label>
 <label>适用当前版本<input v-model.trim="versions" placeholder="逗号分隔，留空不限制"></label>
 <label>前置版本<input v-model.trim="form.requires" placeholder="可选"></label>
 <label>开放时间<input type="datetime-local" v-model="opens"></label>
 <label>灰度比例（%）<input type="number" min="1" max="100" v-model.number="form.percent" required></label>
 </div>
 <div v-if="devices.length"><b>客户范围</b><div class="row"><label v-for="(name,k) in customers" class="inline"><input type="checkbox" v-model="form.customers" :value="k" @change="form.terminals=[]">{{name}} · {{k}}</label></div></div>
 <details v-if="devices.length"><summary>限定终端（默认覆盖以上客户的同类型终端）</summary>
 <div class="row"><label class="inline" v-for="t in devices.filter(t=>form.customers.includes(t.data.customer))"><input type="checkbox" v-model="form.terminals" :value="t.id">{{t.name}}</label></div></details>
 <label class="inline"><input type="checkbox" v-model="form.mandatory">标记为强制更新，由业务客户端执行</label>
 <div class="block-head"><h3>组件清单</h3><button type="button" :disabled="form.items.length>=16" @click="form.items.push({})"><Plus/>添加组件</button></div>
 <div class="fields" v-for="(part,i) in form.items">
  <label>组件名<input v-model.trim="part.component" required></label><label>组件版本<input v-model.trim="part.version" required></label>
  <div class="row full"><select v-model="part.artifact_id" required aria-label="选择制品"><option v-for="f in files" :value="f.id">{{f.project}} / {{f.name}} · {{short(f.digest)}}</option></select>
   <button class="icon" type="button" aria-label="移除组件" :disabled="form.items.length===1" @click="form.items.splice(i,1)"><Trash2/></button></div>
 </div>
 <p class="notice">制品与分发策略按版本锁定。修改内容请另建版本。</p>
</div></Modal>
</template>
