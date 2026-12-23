<script setup lang="ts">
import {computed,onMounted,ref} from 'vue'
import {useRoute} from 'vue-router'
const startTab=String(useRoute().query.tab)
import {Plus,Link,ShieldCheck,KeyRound} from '@lucide/vue'
import {api,put,post,remove,auth,safe,sync,short,copy,type Row} from '../api/platformV1'
import Modal from '../components/platform/Modal.vue'
import Empty from '../components/platform/Empty.vue'
import CheckList from '../components/platform/CheckList.vue'
const props=defineProps<{groups:Row[]}>()
const roles=ref<Row[]>([]),bindings=ref<Row[]>([]),policies=ref<Row[]>([]),permissions=ref<Row[]>([]),resources=ref<Row[]>([]),services=ref<Row[]>([]),modules=ref<Row[]>([]),conns=ref<Row[]>([])
const dialog=ref(''),form=ref<Row>({}),busy=ref(false),tab=ref(['scope','grants','policies'].includes(startTab)?startTab:'roles'),failure=ref(false),scopeGroup=ref('')
const types=computed(()=>['group',...new Set(resources.value.map(r=>r.resource_type)),...(conns.value.length?['connection']:[])])
const eligible=computed(()=>props.groups.filter(g=>g.enabled))
const selectedRole=computed(()=>roles.value.find(v=>v.id===form.value.role_id))
const resourceItems=computed(()=>form.value.resource_type==='connection'?conns.value.map(c=>({id:c.id,name:c.name})):resources.value.filter(v=>v.resource_type===form.value.resource_type).map(v=>({id:v.id,name:v.module+' · '+gname(v.group_id),sub:v.id})))
const gname=(id:string)=>props.groups.find(g=>g.id===id)?.name||'—'
const labels:Record<string,string>={read:'查看',create:'新建',update:'编辑',write:'写入',execute:'执行',transfer:'移交',approve:'审批',delete:'删除',use:'使用',publish:'发布',release:'发布',rollback:'回滚',manage:'管理',download:'下载',search:'检索',close:'关闭',resolve:'解析',probe:'探测',analyze:'分析',run:'运行',access:'访问'}
function permissionLabel(key:string){
 const [mod,kind,action]=key.split('.')
 return (modules.value.find(m=>m.id===mod)?.label||'基础平台')+' · '+kind+' · '+(labels[action]||action)
}
function edit(name:string,v:Row={}){form.value=JSON.parse(JSON.stringify(v));dialog.value=name}
function newBinding(role?:Row){
 edit('添加授权',{group_id:eligible.value[0]?.id,role_id:role?.id||'',resource_type:'group',resource_ids:[]})
}
async function load(){
 failure.value=!await safe(async()=>{
  const [rs,bs,pls,perms,res,sv,mods,cn]=await Promise.all(['roles','bindings','initial-policies','permissions','resources','services','module-catalog','connections'].map(p=>api(p)))
  roles.value=rs;bindings.value=bs;policies.value=pls;permissions.value=perms;resources.value=res;services.value=sv.filter((s:Row)=>s.purpose==='api');modules.value=mods.catalog.manifest;conns.value=cn
  if(!scopeGroup.value)scopeGroup.value=eligible.value[0]?.id||''
 })
}
async function change(fn:()=>Promise<unknown>){
 busy.value=true
 await safe(async()=>{await fn();dialog.value='';await sync();await load()},'权限已更新')
 busy.value=false
}
async function save(){
 const {id,name,description,permissions,role_id,group_id,resource_type,resource_ids}=form.value
 return change(()=>{
  if(dialog.value==='添加授权')return post('bindings',{role_id,group_id,resource_type,resource_ids:resource_type==='group'?[group_id]:resource_ids})
  return id?put('roles/'+id,{name,description,permissions}):post('roles',{name,description,permissions})
 })
}
function drop(path:string){if(confirm('确认移除此项？相关访问将在下一次检查时失效。'))change(()=>remove(path))}
onMounted(load)
</script>
<template>
<Empty v-if="failure" error/>
<section class="card" v-else>
 <div class="toolbar">
  <button v-for="t in [['roles','角色目录'],['grants','组授权'],['policies','首次读取'],['scope','服务范围']]" :key="t[0]" :class="{primary:tab===t[0]}" @click="tab=t[0]">{{t[1]}}</button>
  <span class="spacer"/><button @click="newBinding()"><Link/>添加授权</button><button class="primary" @click="edit('新增角色',{permissions:[]})"><Plus/>新增角色</button>
 </div>
 <div v-if="tab==='roles'">
  <div class="notice" style="margin:0 20px 18px">首次建档前，先确认模块的服务范围并启用对应的首次读取策略。为组绑定新建权限后，再按具体资源分配编辑、执行等操作。</div>
  <div class="table-wrap"><table><thead><tr><th>角色</th><th>类别</th><th>操作权限</th><th>授权组</th><th>操作</th></tr></thead>
  <tbody><tr v-for="r in roles" :key="r.id"><td><strong>{{r.name}}</strong><small>{{r.description}}</small></td>
   <td><span class="tag" :class="{blue:!r.builtin}">{{r.builtin?'内置':'自定义'}}</span></td>
   <td><button class="link" @click="edit('角色详情',r)">{{r.permissions.length}} 项</button></td>
   <td>{{[...new Set(bindings.filter(b=>b.role_id===r.id).map(b=>b.group_name))].join('、')||'—'}}</td>
   <td><button v-if="r.permissions.length" class="link" @click="newBinding(r)">授权</button>
   <button class="link" @click="edit('新增角色',{name:r.name+'副本',permissions:r.permissions,description:r.description})">复制</button>
   <template v-if="!r.builtin"><button class="link" @click="edit('编辑角色',r)">编辑</button><button class="link red" @click="drop('roles/'+r.id)">删除</button></template></td>
  </tr></tbody></table></div>
 </div>
 <div v-if="tab==='grants'">
  <div class="table-wrap" v-if="bindings.length"><table><thead><tr><th>授权组</th><th>角色</th><th>资源类型</th><th>资源 ID</th><th></th></tr></thead>
   <tbody><tr v-for="b in bindings" :key="b.id"><td>{{b.group_name}}</td><td>{{b.role_name}}</td><td>{{b.resource_type}}</td>
    <td><button class="link mono" @click="copy(b.resource_id)">{{b.resource_id}}</button></td><td><button class="link red" @click="drop('bindings/'+b.id)">撤销</button></td></tr></tbody>
  </table></div><Empty v-else title="尚未分配组授权"/>
 </div>
 <div v-if="tab==='policies'">
  <p class="muted" style="padding:0 20px 16px">启用后，新建资源的归属组会获得该资源的单项读取角色。停用后将阻止新的确认与移交，已有记录保留。</p>
  <div class="table-wrap" v-if="policies.length"><table><thead><tr><th>模块与类型</th><th>权限</th><th>状态</th><th></th></tr></thead>
   <tbody><tr v-for="p in policies" :key="p.permission"><td>{{permissionLabel(p.permission)}}</td><td class="mono">{{p.permission}}</td>
    <td><span class="tag" :class="{ok:p.enabled}">{{p.enabled?'启用':'停用'}}</span></td>
    <td><button class="link" :disabled="busy" @click="change(()=>put('initial-policies',{permission:p.permission,enabled:!p.enabled}))">{{p.enabled?'停用':'启用'}}</button></td></tr></tbody></table></div>
  <Empty v-else title="没有符合条件的资源类型"/>
 </div>
 <div v-if="tab==='scope'">
  <div class="toolbar"><label>选择组<select v-model="scopeGroup"><option v-for="g in eligible" :key="g.id" :value="g.id">{{g.name}}</option></select></label><span class="muted">服务范围约束模块能够代理的组，业务权限还需单独分配。</span></div>
  <div class="table-wrap"><table><thead><tr><th>服务</th><th>主组</th><th>附加组</th><th>当前组操作</th></tr></thead>
   <tbody><tr v-for="s in services" :key="s.id"><td>{{s.name}}</td><td>{{gname(s.group_id)}}</td><td>{{s.extra_groups.map(gname).join('、')||'—'}}</td>
    <td><span v-if="s.group_id===scopeGroup" class="tag ok">主组</span><button v-else class="link" :disabled="busy" @click="change(()=>put('services/'+s.id+'/groups/'+scopeGroup,{attached:!s.extra_groups.includes(scopeGroup)}))">{{s.extra_groups.includes(scopeGroup)?'移除范围':'添加范围'}}</button></td></tr></tbody>
  </table></div>
 </div>
</section>
<Modal v-if="dialog" :title="dialog" :busy="busy" :readonly="dialog==='角色详情'" @close="dialog=''" @submit="save">
 <div v-if="dialog==='添加授权'" class="stack">
  <label>授权组<select required v-model="form.group_id"><option v-for="g in eligible" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>角色<select required v-model="form.role_id"><option disabled value="">请选择角色</option><option v-for="r in roles.filter(v=>v.permissions.length)" :key="r.id" :value="r.id">{{r.name}}</option></select></label>
  <p class="muted mono" style="overflow-wrap:anywhere">{{selectedRole?.permissions.join('、')}}</p>
  <label>资源类型<select required v-model="form.resource_type" @change="form.resource_ids=[]"><option v-for="k in types" :key="k" :value="k">{{k==='group'?'组本身（用于新建）':k}}</option></select></label>
  <CheckList v-if="form.resource_type!=='group'" v-model="form.resource_ids" :items="resourceItems" title="指定资源"/>
  <p v-else class="notice">授权范围仅为所选组本身。操作现有资产时，需要绑定对应的资源 ID。</p>
 </div>
 <div v-else-if="dialog==='角色详情'" class="stack"><h3>{{form.name}}</h3><p class="muted">{{form.description}}</p>
  <div v-for="p in form.permissions" :key="p">{{permissionLabel(p)}}<small> · {{p}}</small></div>
  <div v-for="b in bindings.filter(v=>v.role_id===form.id)" :key="b.id">{{b.group_name}} · {{b.resource_type}} · {{short(b.resource_id)}}</div>
 </div>
 <div v-else class="stack">
  <label>角色名称<input v-model="form.name" required/></label><label>职责说明<input v-model="form.description"/></label>
  <CheckList title="允许的操作" v-model="form.permissions" :items="permissions.map(v=>({id:v.permission,name:permissionLabel(v.permission),sub:v.permission}))"/>
 </div>
</Modal>
</template>
