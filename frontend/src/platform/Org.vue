<script setup lang="ts">
import {ref,computed,onMounted,watch} from 'vue'
import {useRoute} from 'vue-router'
import {Plus,Search,LockKeyhole,Settings2,RefreshCw,UsersRound,KeyRound,ShieldCheck} from '@lucide/vue'
import {api,put,post,remove,all,auth,safe,sync,stamp,short,copy,type Row} from '../api/platformV1'
import PageHeader from '../components/platform/PageHeader.vue'
import Modal from '../components/platform/Modal.vue'
import Empty from '../components/platform/Empty.vue'
import CheckList from '../components/platform/CheckList.vue'
import Roles from './Roles.vue'
const route=useRoute()
const page=computed(()=>route.path.split('/')[2])
const groups=ref<Row[]>([]),users=ref<Row[]>([]),company=ref<Row>({}),sessions=ref<Row[]>([]),policies=ref<Row[]>([])
const tab=ref('company'),dialog=ref(''),busy=ref(false),form=ref<Row>({}),err=ref(false),q=ref(''),group=ref(''),state=ref(''),loading=ref(true)
const segments=[['company','公司'],['department','部门'],['project','项目'],['team','业务组']]
const shownGroups=computed(()=>groups.value.filter(g=>g.kind===tab.value&&g.name.includes(q.value)))
const shownUsers=computed(()=>users.value.filter(u=>(u.display_name+u.username).toLowerCase().includes(q.value.toLowerCase())&&(!group.value||u.groups.includes(group.value))&&(!state.value||String(u.enabled)===state.value)))
const person=(id:string)=>users.value.find(v=>v.id===id)?.display_name||'—'
const groupNames=(ids:string[])=>groups.value.filter(g=>ids.includes(g.id)).map(g=>g.name).join('、')||'—'
const userOptions=computed(()=>users.value.filter(u=>u.enabled).map(u=>({id:u.id,name:u.display_name,sub:u.username})))
const groupOptions=computed(()=>groups.value.filter(g=>g.enabled).map(g=>({id:g.id,name:g.name})))
function edit(title:string,v:Row={}){dialog.value=title;form.value=JSON.parse(JSON.stringify(v))}
async function load(){
 loading.value=true
 err.value=!await safe(async()=>{
  const [g,u,b]=await Promise.all([api('groups'),all('users'),api('company')]);groups.value=g;users.value=u;company.value=b
  if(page.value==='members'){sessions.value=await all('sessions');policies.value=await all('session-policy')}
 })
 loading.value=false
}
async function change(fn:()=>Promise<any>){
 busy.value=true;await safe(async()=>{await fn();dialog.value='';await sync();await load()},'已保存');busy.value=false
}
async function save(){
 const {id,username,display_name,contact,password,enabled,groups:membership,name,leader,kind,members,description,version,access_minutes,refresh_days}=form.value
 await change(async()=>{
  if(dialog.value==='重置密码')return post('users/'+id+'/reset',{password})
  if(dialog.value==='会话策略')return put('session-policy',{version,access_minutes,refresh_days})
  if(dialog.value==='编辑成员'||dialog.value==='新增成员'){
    if(id)return put('users/'+id,{display_name,contact,enabled,groups:membership})
    return post('users',{username,password,display_name,contact,groups:membership})
  }
  const data={kind,name,description,leader:leader||'',members,enabled,protected:form.value.protected}
  return id?put('groups/'+id,data):post('groups',data)
 })
}
async function saveCompany(){
 const {name,logo,timezone,description,version}=company.value
 await change(()=>put('company',{name,logo,timezone,description,version}))
}
function confirmEnd(id:string){if(confirm('立即结束此会话？'))change(()=>remove('sessions/'+id))}
function toggleMember(u:Row){if(confirm((u.enabled?'停用':'启用')+'此成员？'))change(()=>put('users/'+u.id,{display_name:u.display_name,contact:u.contact,enabled:!u.enabled}))}
watch(tab,()=>q.value='')
onMounted(load)
</script>
<template>
<PageHeader title="组织管理" description="维护组织资料、协作关系和成员的授权范围。"><button @click="load"><RefreshCw/>刷新</button></PageHeader>
<nav class="tabs"><router-link to="/org/company">公司</router-link><router-link to="/org/members">成员</router-link><router-link to="/org/roles">角色</router-link></nav>
<Empty v-if="err" error/><p v-else-if="loading" class="muted">正在读取组织信息…</p>
<template v-else-if="page==='company'">
 <section class="card pad">
  <div class="row"><button v-for="t in segments" :key="t[0]" :class="{primary:tab===t[0]}" @click="tab=t[0]">{{t[1]}}</button></div>
  <form class="stack mt" @submit.prevent="saveCompany" v-if="tab==='company'" style="max-width:680px">
   <div class="fields"><label>企业名称<input v-model="company.name" required maxlength="100"/></label>
   <label>企业时区<input v-model="company.timezone" required list="zones"/><datalist id="zones"><option>Asia/Shanghai</option><option>UTC</option><option>Asia/Tokyo</option><option>America/New_York</option></datalist></label></div>
   <label>企业 Logo 地址<input type="url" v-model="company.logo" placeholder="https://"/></label>
   <label>业务描述<textarea v-model="company.description" placeholder="介绍公司与业务范围"/></label>
   <div><button class="primary" :disabled="busy">保存资料</button></div>
  </form>
  <template v-else>
  <div class="toolbar mt"><div class="input-wrap"><Search/><input v-model="q" placeholder="按名称查找"/></div><span class="spacer"/>
   <button class="primary" @click="edit('新增分组',{kind:tab,name:'',members:[],description:'',enabled:true,protected:false,leader:''})"><Plus/>新增{{segments.find(t=>t[0]===tab)?.[1]}}</button>
  </div>
  <div class="table-wrap" v-if="shownGroups.length"><table><thead><tr><th>名称</th><th>负责人</th><th>成员</th><th>状态</th><th>操作</th></tr></thead><tbody>
   <tr v-for="g in shownGroups" :key="g.id"><td><strong>{{g.name}}</strong><small>{{g.description}}</small></td><td>{{person(g.leader)}}</td><td>{{g.members.length}} 人</td><td><span class="tag" :class="{ok:g.enabled}">{{g.enabled?'启用':'停用'}}</span></td>
   <td><button class="link" @click="edit('编辑分组',{...g,leader:g.leader||''})">编辑</button><button class="link" @click="copy(g.id)">复制 ID</button></td></tr>
  </tbody></table></div><Empty v-else/>
  </template>
 </section>
</template>
<template v-else-if="page==='members'">
 <section class="card">
 <div class="toolbar">
  <div class="input-wrap"><Search/><input v-model="q" placeholder="姓名或账号"/></div>
  <select v-model="group"><option value="">全部组</option><option v-for="g in groups" :key="g.id" :value="g.id">{{g.name}}</option></select>
  <select v-model="state"><option value="">全部状态</option><option value="true">启用</option><option value="false">停用</option></select>
  <span class="spacer"/><button @click="edit('会话策略',policies[0])"><Settings2/>会话策略</button>
  <button @click="edit('在线会话')"><UsersRound/>在线会话</button>
  <button class="primary" @click="edit('新增成员',{contact:'',groups:[]})"><Plus/>新增成员</button>
 </div>
 <div class="table-wrap" v-if="shownUsers.length"><table><thead><tr><th>成员 / 账号</th><th>所属部门与项目</th><th>有效角色</th><th>状态</th><th>上次登录</th><th>操作</th></tr></thead><tbody>
  <tr v-for="u in shownUsers" :key="u.id"><td><strong>{{u.display_name}}</strong><small>{{u.username}}</small></td>
  <td :title="groupNames(u.groups)">{{groupNames(u.groups)}}</td>
  <td :title="u.roles.join('、')">{{u.admin?'超级管理员':u.roles.filter((i:string)=>!i.startsWith('initial:')).join('、')||'普通成员'}}</td>
  <td><span class="tag" :class="{ok:u.enabled}">{{u.enabled?'启用':'停用'}}</span></td><td>{{stamp(u.last_login)}}</td>
  <td><template v-if="!u.admin"><button class="link" @click="edit('编辑成员',u)">编辑</button><button class="link" @click="edit('重置密码',u)">重置密码</button>
  <button class="link" @click="toggleMember(u)">{{u.enabled?'停用':'启用'}}</button></template>
  <button v-if="u.locked_until" class="link" @click="change(()=>post('users/'+u.id+'/unlock'))">解锁</button><button class="link" @click="copy(u.id)">复制 ID</button></td></tr>
 </tbody></table></div><Empty v-else/>
 </section>
</template>
<Roles v-else :groups="groups"/>
<Modal v-if="dialog" :title="dialog" :busy="busy" @close="dialog=''" @submit="save" :readonly="dialog==='在线会话'" :wide="dialog==='在线会话'">
 <div v-if="dialog.includes('分组')" class="stack">
  <label>名称<input required v-model="form.name"/></label><label>负责人<select v-model="form.leader"><option value="">未指定</option><option v-for="u in userOptions" :key="u.id" :value="u.id">{{u.name}} · {{u.sub}}</option></select></label>
  <label>说明<input v-model="form.description"/></label>
  <CheckList v-model="form.members" :items="userOptions" title="组内成员"/>
  <div class="row"><label class="check"><input type="checkbox" v-model="form.protected"/>仅管理员可调整成员</label>
  <label class="check"><input type="checkbox" v-model="form.enabled"/>启用</label></div>
 </div>
 <div v-else-if="dialog==='在线会话'" class="table-wrap"><table><thead><tr><th>账号</th><th>签发时间</th><th>访问截止</th><th></th></tr></thead><tbody>
 <tr v-for="v in sessions" :key="v.id"><td>{{v.username}}</td><td>{{stamp(v.issued_at)}}</td><td>{{stamp(v.access_until)}}</td><td><span v-if="v.current">当前会话</span><button class="link red" type="button" v-else @click="confirmEnd(v.id)">强制下线</button></td></tr></tbody></table></div>
 <div v-else-if="dialog==='会话策略'" class="stack">
  <label>访问有效期（5–1440 分钟）<input type="number" min="5" max="1440" v-model.number="form.access_minutes" required/></label>
  <label>续期窗口（1–30 天）<input type="number" min="1" max="30" v-model.number="form.refresh_days" required/></label>
  <div class="notice">对新登录和续期生效。要立即结束现有访问，请在在线会话中强制下线。</div>
  <h3>历史版本</h3><div class="row" v-for="p in policies.slice(0,5)" :key="p.version">v{{p.version}} · {{p.access_minutes}} 分钟 / {{p.refresh_days}} 天
   <button type="button" class="link" @click="form.access_minutes=p.access_minutes;form.refresh_days=p.refresh_days">填入</button></div>
 </div>
 <div v-else class="stack">
  <template v-if="dialog!=='重置密码'">
   <label>账号<input required v-model="form.username" :disabled="!!form.id" autocomplete="off" pattern="[A-Za-z0-9_.\-]+"/></label>
   <label>姓名<input required v-model="form.display_name"/></label>
   <label>联系方式<input v-model="form.contact"/></label>
   <CheckList v-model="form.groups" :items="groupOptions" title="所属部门与项目"/>
  </template>
  <label v-if="!form.id||dialog==='重置密码'">新密码<input required type="password" minlength="12" maxlength="72" autocomplete="new-password" placeholder="至少 12 个字符" v-model="form.password"/></label>
 </div>
</Modal>
</template>
