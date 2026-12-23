<script setup lang="ts">
import {ref,computed,onMounted,watch} from 'vue'
import {KeyRound} from '@lucide/vue'
import {useRouter} from 'vue-router'
import {api,auth,post,sync,safe,notify,short,type Row,type Entry} from '../api/platformV1'
import {resourceLabels,actionLabels,defaultType,namedResources} from '../modules/operations'
import Modal from '../components/platform/Modal.vue'
const props=defineProps<{entry:Entry,focus?:Row}>()
const emit=defineEmits(['close','saved'])
const router=useRouter(),mod=props.entry.module
const failed=ref(false),busy=ref(false),loaded=ref(false),loadingNames=ref(false),noNames=ref(false)
const actions=ref<string[]>([]),resources=ref<Row[]>([]),conns=ref<Row[]>([]),groups=ref<Row[]>([]),names=ref<Record<string,string>>({})
const group=ref(''),kind=ref(''),target=ref(''),selected=ref<string[]>([]),search=ref('')
const types=computed(()=>[...new Set(actions.value.filter(p=>!p.endsWith('.create')).map(p=>p.split('.')[1]))])
const owner=computed(()=>actions.value.includes(mod+'.'+kind.value+'.create')?mod:'asset')
const choices=computed<Row[]>(()=>{
 if(!group.value||!kind.value)return []
 if(kind.value==='group')return groups.value.filter(g=>g.id===group.value)
 if(kind.value==='connection')return conns.value.filter(c=>c.enabled&&c.refs?.includes(mod+'/'+group.value))
 return resources.value.filter(r=>r.module===owner.value&&r.group_id===group.value&&r.resource_type===kind.value)
   .map(r=>({id:r.id,name:names.value[r.id]||(props.focus?.id===r.id?props.focus?.name:'')}))
})
const matches=computed(()=>choices.value.filter(r=>!search.value||((r.name||'')+' '+r.id).toLowerCase().includes(search.value.toLowerCase())))
const current=computed(()=>choices.value.find(r=>r.id===target.value))
const keys=computed(()=>actions.value.filter(p=>p.split('.')[1]===kind.value&&(!p.endsWith('.create')||kind.value==='release')))
const includes=(p:string)=>auth.access.some(a=>a.group_id===group.value&&a.permission===p&&a.resource_id===target.value&&a.resource_type===kind.value)
function title(p:string){return actionLabels[p.split('.')[2]]||p.split('.')[2]}
const authorized=computed(()=>keys.value.filter(includes))
let last=0
async function readNames(){
 const seq=++last
 names.value={};noNames.value=false;loadingNames.value=false
 if(!kind.value||['connection','group'].includes(kind.value)||!choices.value.length)return
 loadingNames.value=true
 try{
  const rows=await namedResources(owner.value,kind.value)
  if(seq===last)names.value=Object.fromEntries(rows.map(r=>[r.id,r.name||r.title||r.alias||r.data?.alias||'']))
 }catch{if(seq===last)noNames.value=true}
 finally{if(seq===last)loadingNames.value=false}
}
function reset(){
 selected.value=[];search.value=''
 target.value=choices.value.find(r=>r.id===props.focus?.id)?.id||(choices.value.length===1?choices.value[0].id:'')
 readNames()
}
watch([kind,group],reset)
watch(target,()=>selected.value=[])
watch(search,()=>{if(!matches.value.some(r=>r.id===target.value))target.value=matches.value.length===1?matches.value[0].id:''})
onMounted(async()=>{
 loaded.value=await safe(async()=>{
  const [perms,index,services,connections]=await Promise.all(['permissions','resources','services','connections'].map(p=>api(p)))
  const service=services.find((s:Row)=>s.name===mod&&s.purpose==='api'&&s.enabled)
  groups.value=(auth.user?.groups||[]).filter(g=>service&&(g.id===service.group_id||service.extra_groups?.includes(g.id)))
  actions.value=perms.map((r:Row)=>r.permission).filter((p:string)=>p.startsWith(mod+'.'))
  resources.value=index;conns.value=connections
  group.value=groups.value.find(g=>g.id===props.focus?.group_id)?.id||groups.value[0]?.id||''
  const preferred=props.focus?.kind||defaultType(props.entry.path)
  kind.value=types.value.includes(preferred)?preferred:types.value[0]||''
 })
 failed.value=!loaded.value
})
function manage(){
 if(busy.value)return
 emit('close');router.push('/org/roles?tab=grants')
}
async function save(){
 if(!current.value||busy.value||!selected.value.length)return
 busy.value=true
 await safe(async()=>{
  const result=await post('module-access/actions',{group_id:group.value,module:mod,resource_type:kind.value,resource_id:target.value,permissions:selected.value})
  await sync()
  notify(result.added?'已为该组添加 '+result.added+' 项操作权限':'该组已有这些权限')
  emit('saved')
 })
 busy.value=false
}
</script>
<template>
<Modal wide :title="entry.module_label+' · 设置操作权限'" :busy="busy" :confirm="'确认授权 '+selected.length+' 项'" :readonly="!loaded||!current||!selected.length" @close="emit('close')" @submit="save">
 <div v-if="loaded" class="stack">
  <div v-if="!groups.length" class="notice">当前账号没有可用的服务范围，请在组织管理中核对所在组和服务范围。</div>
  <template v-else>
   <div class="fields">
    <label>授权给组内所有成员<select v-model="group" :disabled="busy"><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
    <label>操作对象类型<select v-model="kind" :disabled="busy"><option v-for="k in types" :key="k" :value="k">{{resourceLabels[k]||k}}</option></select></label>
   </div>
   <label v-if="choices.length>5">查找对象<input v-model.trim="search" :disabled="busy" placeholder="按名称或资源编号筛选"/></label>
   <label v-if="choices.length">授权对象<select v-model="target" required :disabled="busy">
    <option value="" disabled>{{loadingNames?'正在读取名称…':matches.length?'请选择具体对象':'没有匹配的对象'}}</option>
    <option v-for="r in matches" :key="r.id" :value="r.id">{{r.name||'资源'}} · {{short(r.id)}}</option>
   </select><small v-if="current">{{current.id}}</small></label>
   <p v-else class="notice">{{kind==='connection'?'请先在连接管理中为本模块和当前组添加连接引用。':'当前组还没有此类对象。请先创建或切换对象类型。'}}</p>
   <p v-if="noNames" class="warning">未能加载对象名称，请按资源编号核对。</p>
   <template v-if="current">
    <div><h3>选择要添加的权限</h3><p class="muted">已授权的 {{authorized.length}} 项显示为灰色。可在组授权中查看来源或撤销。</p></div>
    <div class="perm-list">
     <label v-for="p in keys" :key="p" :class="{granted:includes(p)}">
      <input type="checkbox" :disabled="busy||includes(p)" :checked="includes(p)||selected.includes(p)" @change="selected=selected.includes(p)?selected.filter(v=>v!==p):[...selected,p]"/>
      <span>{{title(p)}}<small>{{p}}</small></span>
     </label>
    </div>
    <p class="warning" v-if="selected.length">“{{groups.find(g=>g.id===group)?.name}}”的所有成员将获得对“{{current.name||short(current.id)}}”的{{selected.map(title).join('、')}}权限。授权立即生效。</p>
   </template>
  </template>
 </div>
 <p v-else-if="failed" class="warning">权限目录读取失败，请关闭后重试。</p>
 <p v-else class="muted">正在核对组、操作权限和可用对象…</p>
 <template #extra><button type="button" class="link" @click="manage" :disabled="busy"><KeyRound/>管理组授权</button></template>
</Modal>
</template>
<style scoped>
.perm-list{display:grid;gap:9px;grid-template-columns:repeat(2,minmax(0,1fr))}
.perm-list label{flex-direction:row;align-items:center;border-radius:8px;padding:10px 12px;border:1px solid var(--edge);cursor:pointer;gap:12px}
.perm-list label:has(input:checked){background:var(--soft);border-color:var(--primary)}
.perm-list label.granted{background:var(--bg);border-color:var(--edge);opacity:.7;cursor:default}
small{display:block;font-size:12px;overflow-wrap:anywhere}
@media(max-width:600px){.perm-list{grid-template-columns:1fr}}
</style>
