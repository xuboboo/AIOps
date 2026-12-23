<script setup lang="ts">
import {computed,onMounted,ref,watch} from 'vue'
import {useRouter} from 'vue-router'
import {Check,ArrowRight} from '@lucide/vue'
import {api,auth,post,safe,sync,type Row} from '../api/platformV1'
import {guides,landing,starter} from '../modules/guide'
import Modal from '../components/platform/Modal.vue'
const props=defineProps<{modules:Row[],target:string}>()
const emit=defineEmits(['close','saved'])
const router=useRouter()
const group=ref(auth.user?.groups[0]?.id||''),services=ref<Row[]>([]),policies=ref<Row[]>([])
const loading=ref(true),busy=ref(false),selected=ref<string[]>([]),saved=ref(false),failed=ref(false)
const choices=computed(()=>props.modules.filter(m=>m.state==='ready'&&starter(m).length))
function available(id:string){
 return services.value.some(s=>s.name===id&&s.purpose==='api'&&s.enabled&&
 (s.group_id===group.value||s.extra_groups?.includes(group.value)))
}
const eligible=computed(()=>choices.value.filter(m=>available(m.id)))
const items=computed(()=>eligible.value.filter(m=>selected.value.includes(m.id)))
const permissions=computed(()=>items.value.flatMap(m=>starter(m)))
const firstRead=computed(()=>permissions.value.filter(p=>p.endsWith('.create')).map(p=>p.slice(0,-7)+'.read'))
const changes=computed(()=>firstRead.value.filter(p=>!policies.value.some(v=>v.permission===p&&v.enabled)))
function selectAll(){
 selected.value=eligible.value.map(m=>m.id)
}
function choose(){
 selected.value=eligible.value.filter(m=>props.target==='all'?!landing(m.id):props.target===m.id).map(m=>m.id)
}
watch(group,choose)
onMounted(async()=>{
 failed.value=!await safe(async()=>{
  ;[services.value,policies.value]=await Promise.all([api('services'),api('initial-policies')])
  choose()
 })
 loading.value=false
})
async function submit(){
 if(!items.value.length||busy.value||loading.value)return
 busy.value=true
 await safe(async()=>{
  await post('module-access',{group_id:group.value,permissions:permissions.value,first_read:firstRead.value})
  await sync()
  saved.value=true
  emit('saved')
 })
 busy.value=false
}
function close(){if(!busy.value)emit('close')}
function go(path:string){close();router.push(path)}
</script>
<template>
<Modal :title="saved?'业务入口已开通':'开通业务入口'" wide :busy="busy" :readonly="loading||failed||saved||!items.length" :confirm="'确认开通 '+items.length+' 个模块'" @submit="submit" @close="close">
 <p v-if="loading">正在核对服务范围和组成员关系…</p>
 <p v-else-if="failed" class="warning">暂时无法读取权限，请关闭后重试。</p>
 <div v-else-if="saved" class="stack">
  <p class="notice">左侧业务菜单已更新。点击下面的入口开始操作，需要审批或执行时再按资源授权。</p>
  <div class="options">
   <button v-for="m in items" :key="m.id" type="button" class="option" @click="go(landing(m.id,true)||'/org/roles')">
    <Check/><span><strong>{{m.label}}</strong><small>{{landing(m.id)?guides[m.id].first:'检查角色与服务范围'}}</small></span><ArrowRight/>
   </button>
  </div>
 </div>
 <div v-else-if="!auth.user?.groups.length" class="stack"><p>当前账号还没有加入任何组。请先在成员管理中分配所属组。</p><button type="button" @click="go('/org/members')">管理成员</button></div>
 <div v-else class="stack">
  <label>授权给以下组的所有成员<select v-model="group" :disabled="busy"><option v-for="g in auth.user?.groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <div class="row"><strong>选择业务模块</strong><span class="spacer"/><button class="link" type="button" @click="selectAll" :disabled="busy">全选可用模块</button><button class="link" type="button" @click="selected=[]" :disabled="busy">清空</button></div>
  <div class="options">
   <label class="option" v-for="m in choices" :key="m.id" :class="{picked:selected.includes(m.id),locked:!available(m.id)}">
    <input type="checkbox" v-model="selected" :value="m.id" :disabled="!available(m.id)||busy"/>
    <span><strong>{{m.label}}</strong><small>{{available(m.id)?guides[m.id].first:'当前组不在服务范围内'}}</small></span>
   </label>
  </div>
  <div class="warning" v-if="choices.length!==eligible.length">部分模块未覆盖这个组。请在<button class="link" type="button" @click="go('/org/roles?tab=scope')">角色 → 服务范围</button>核对后再试。</div>
  <p v-if="!choices.length" class="notice">没有可开通的业务模块，请先检查启用状态和服务健康。</p>
  <div v-if="items.length" class="notice">为全组添加所选模块的入门角色。{{firstRead.length?'新建资源时，创建组将获得首次读取权限。':''}}不会授予审批、远程执行、发布或现有资源的访问权限。<strong v-if="changes.length">将开启 {{changes.length}} 项全平台首次读取策略，影响所有已有新建权限的组。</strong></div>
  <details v-if="items.length"><summary>查看本次权限明细（{{permissions.length}} 项）</summary>
   <p v-for="m in items" :key="m.id">{{m.label}} · {{starter(m).join('、')}}</p>
   <p v-if="changes.length">开启首次读取 · {{changes.join('、')}}</p>
  </details>
 </div>
</Modal>
</template>
<style scoped>
.options{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
.option{min-width:0;white-space:normal;text-align:left;display:flex;flex-direction:row;align-items:center;justify-content:flex-start;padding:11px 13px;gap:11px;border-radius:9px;border:1px solid var(--edge);cursor:pointer}
.option small{display:block;margin-top:3px;font-size:12px}.option strong{font-size:14px;color:var(--ink)}
.option svg{color:var(--primary);flex:none}.option svg:last-child{margin-left:auto}
.option.picked{background:var(--soft);border-color:var(--primary)}.locked{opacity:.6;cursor:not-allowed}
details{font-size:13px;color:var(--muted);overflow-wrap:anywhere}details p{margin:7px 0}summary{cursor:pointer}
@media(max-width:640px){.options{grid-template-columns:1fr}}
</style>
