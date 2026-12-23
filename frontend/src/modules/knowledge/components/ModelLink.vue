<script setup lang="ts">
import {computed, onMounted, ref} from 'vue'
import {ShieldCheck, Unlink, Pause, Copy} from '@lucide/vue'
import Modal from '../../../components/platform/Modal.vue'
import {api, auth, base, copy, put, safe, stamp, type Row} from '../../../api/platformV1'
const props = defineProps<{id:string}>()
const emit=defineEmits(['close'])
const endpoint=base('knowledge')+'libraries/'+props.id+'/model'
const state=ref<Row>(),busy=ref(false),failed=ref(false)
const model=ref(''),features=ref<string[]>([]),enabled=ref(false)
const uses=[['deep_search','SAG-Wiki 深入检索'],['qa','知识问答'],['summary','文档总结']]
const choice=computed(()=>state.value?.options.find((m:Row)=>m.model_id===model.value))
const group=(id:string)=>auth.user?.groups.find(g=>g.id===id)?.name||id
async function load(id=''){
 busy.value=true
 state.value=undefined
 failed.value=!await safe(async()=>{
   const data=await api(endpoint+(id?'?group_id='+encodeURIComponent(id):''))
   model.value=data.config.model_id
   features.value=[...data.config.features]
   enabled.value=data.visible&&data.config.enabled
   state.value=data
 })
 busy.value=false
}
async function save(operation:string){
 if(busy.value||!state.value)return
 let input:Row={revision:state.value.config.revision,operation}
 if(operation==='bind'){
   if(!choice.value?.healthy||!features.value.length)return
   Object.assign(input,{group_id:state.value.config.group_id,model_id:model.value,model_version:choice.value.version,enabled:enabled.value,features:features.value})
 }else if(operation==='detach'&&!confirm('确认解除本库模型引用？历史变更保留，普通搜索不受影响。'))return
 busy.value=true
 const ok=await safe(async()=>{await put(endpoint,input)},operation==='detach'?'已解除本库引用':operation==='disable'?'已停用增强，保留引用':'已保存引用，模型调用仍受安全策略限制')
 busy.value=false
 if(ok)emit('close')
}
onMounted(()=>load())
</script>

<template>
<Modal title="知识库设置 · 模型引用" :busy="busy" readonly @close="emit('close')">
 <div v-if="state" class="stack">
  <div class="row">
   <strong>本库引用</strong>
   <span class="tag">{{!state.bound?'未绑定':!state.visible?'当前组不可用':state.config.enabled?'已配置，等待安全审批':'已停用'}}</span>
   <span class="spacer"/>
   <button type="button" class="link" @click="copy('knowledge/'+id)"><Copy/>复制引用标识</button>
  </div>
  <div class="notice"><ShieldCheck/> 外发安全验收尚未通过。保存配置后不会发送文档或问题。普通阅读、导入和搜索不调用模型。</div>
  <p v-if="state.bound&&!state.visible" class="warning">所选组无权使用当前引用，或模型版本已变更。系统不会自动切换模型。</p>
  <label v-if="state.groups.length>1">授权组
   <select :value="state.config.group_id" @change="load(($event.target as HTMLSelectElement).value)">
    <option v-for="g in state.groups" :key="g" :value="g">{{group(g)}}</option>
   </select>
  </label>
  <template v-if="state.options.length">
   <label>系统模型
    <select v-model="model">
     <option value="" disabled>选择已授权的对话模型</option>
     <option v-for="m in state.options" :key="m.model_id" :value="m.model_id" :disabled="!m.healthy">{{m.name}} · v{{m.version}} · {{m.healthy?'连接正常':'连接未通过检查'}}</option>
    </select>
   </label>
   <fieldset class="card pad stack">
    <legend>适用功能</legend>
    <label class="check" v-for="[key,label] in uses" :key="key"><input type="checkbox" v-model="features" :value="key"/>{{label}}</label>
   </fieldset>
   <label class="check"><input type="checkbox" v-model="enabled"/>启用模型增强（仍需外发审批）</label>
  </template>
  <p v-else class="muted">没有可选的对话模型。请将本库引用标识交给连接管理员，登记引用并为同一组授权使用该连接。</p>
  <details v-if="state.history.length"><summary>最近变更</summary>
   <p v-for="v in state.history" :key="v.revision">v{{v.revision}} · {{stamp(v.changed_at)}} · {{!v.bound?'解除引用':v.enabled?'配置增强':'保留引用，关闭增强'}}</p>
  </details>
  <div class="row">
   <button type="button" class="link red" v-if="state.bound" :disabled="busy" @click="save('detach')"><Unlink/>解除引用</button>
   <button type="button" v-if="state.config.enabled" :disabled="busy" @click="save('disable')"><Pause/>停用</button>
   <span class="spacer"/>
   <button class="primary" type="button" :disabled="busy||!choice?.healthy||!features.length" @click="save('bind')">保存引用</button>
  </div>
 </div>
 <p v-else-if="failed" role="alert">无法读取当前授权和模型信息。<button type="button" @click="load()">重新加载</button></p>
 <p v-else>正在核对模型授权…</p>
</Modal>
</template>
