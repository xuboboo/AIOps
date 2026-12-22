<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {useRoute} from 'vue-router'
import PageHeader from '../components/platform/PageHeader.vue'
import Modal from '../components/platform/Modal.vue'
import Empty from '../components/platform/Empty.vue'
import {api,auth,put,post,safe,remove,clearSession,sync,copy,stamp,type Row} from '../api/platformV1'
const tab=ref(String(useRoute().query.tab||'profile')),pwd=ref({current:'',password:''})
const prefs=ref({density:auth.user?.prefs.density||'normal',theme:auth.user?.prefs.theme||'light'})
const tokens=ref<Row[]>([]),view=ref(''),scope=ref(0),name=ref(''),days=ref(30),secret=ref(''),usage=ref<Row[]>([])
async function load(){tokens.value=await api('tokens')}
function changePwd(){safe(async()=>{await put('me/password',pwd.value);clearSession()},'密码已更新，请重新登录')}
function save(){safe(async()=>{await put('me',prefs.value);await sync()},'偏好已保存')}
function revoke(id:string){if(confirm('立即吊销此令牌？'))safe(async()=>{await remove('tokens/'+id);await load()})}
function issue(id?:string){
 safe(async()=>{
  const g=auth.access[scope.value]
  const res=id?await post('tokens/'+id+'/rotate'):await post('tokens',{name:name.value,permission:g.permission,type:g.resource_type,id:g.resource_id,days:days.value})
  secret.value=res.token;view.value='复制令牌';await load()
 })
}
function showUsage(id:string){safe(async()=>{usage.value=await api('tokens/'+id+'/usage');view.value='使用记录'})}
onMounted(()=>safe(load))
</script>
<template>
<PageHeader title="个人资料" description="管理个人偏好、登录密码和 API 访问令牌。"/>
<nav class="tabs"><button v-for="t in [['profile','资料与偏好'],['password','修改密码'],['tokens','个人令牌']]" :key="t[0]" :class="{active:t[0]===tab}" @click="tab=t[0]">{{t[1]}}</button></nav>
<form class="card pad stack" v-if="tab==='profile'&&auth.user" style="max-width:720px" @submit.prevent="save">
 <h2>{{auth.user.display_name}} <small>{{auth.user.username}}</small></h2>
 <p>联系方式　{{auth.user.contact||'—'}}</p>
 <div class="row">所属组<span class="tag blue" v-for="g in auth.user.groups" :key="g.id">{{g.name}}</span></div>
 <div class="fields"><label>外观<select v-model="prefs.theme"><option value="light">浅色</option><option value="dark">深色</option></select></label>
 <label>列表密度<select v-model="prefs.density"><option value="normal">标准</option><option value="compact">紧凑</option></select></label></div>
 <div><button class="primary">保存偏好</button></div>
</form>
<form v-else-if="tab==='password'" class="card pad stack" style="max-width:520px" @submit.prevent="changePwd">
 <label>原密码<input v-model="pwd.current" type="password" required autocomplete="current-password"/></label>
 <label>新密码<input v-model="pwd.password" type="password" required minlength="12" autocomplete="new-password" placeholder="至少 12 个字符"/></label>
 <p class="muted">修改后需要重新登录。</p><div><button class="primary">更新密码</button></div>
</form>
<section v-else class="card">
 <div class="block-head"><h2>API 令牌</h2><button class="primary" @click="view='签发令牌'" :disabled="!auth.access.length">签发令牌</button></div>
 <div class="table-wrap" v-if="tokens.length"><table><thead><tr><th>名称</th><th>范围</th><th>到期时间</th><th>操作</th></tr></thead><tbody>
  <tr v-for="t in tokens" :key="t.id"><td>{{t.name}}</td><td>{{t.permission}}<small>{{t.resource_id}}</small></td><td>{{stamp(t.expires_at)}}</td>
  <td><button class="link" @click="showUsage(t.id)">记录</button><template v-if="!t.revoked_at"><button class="link" @click="issue(t.id)">轮换</button><button class="link red" @click="revoke(t.id)">吊销</button></template><span class="tag" v-else>已吊销</span></td></tr>
 </tbody></table></div><Empty v-else hint="需先通过所属组获得精确权限。"/>
</section>
<Modal v-if="view" :title="view" @close="view='';secret=''" :readonly="view!=='签发令牌'" @submit="issue()">
 <div v-if="view==='签发令牌'" class="stack"><label>名称<input required v-model="name"/></label>
 <label>单项授权<select v-model="scope"><option v-for="(a,i) in auth.access" :key="i" :value="i">{{a.permission}} · {{a.resource_id}}</option></select></label>
 <label>有效期（天）<input type="number" min="1" max="365" v-model.number="days" required/></label></div>
 <div v-else-if="secret"><p class="warning">令牌只显示一次，请安全保管。</p><pre>{{secret}}</pre><button type="button" @click="copy(secret)">复制</button></div>
 <template v-else><p v-for="(item,i) in usage" :key="i">{{stamp(item.occurred_at)}} · {{item.allowed?'允许':'拒绝'}} · {{item.request_id}}</p><Empty v-if="!usage.length"/></template>
</Modal>
</template>
