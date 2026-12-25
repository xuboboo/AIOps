<script setup lang="ts">
import {ref,onMounted,watch} from 'vue'
import {useRoute} from 'vue-router'
import {Plus,Search,Download,RefreshCw,ShieldCheck} from '@lucide/vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
import Modal from '../components/platform/Modal.vue'
import Pager from '../components/platform/Pager.vue'
import {api,auth,post,safe,remove,stamp,query,copy,short,saveFile,type Row,type Page} from '../api/platformV1'
const tab=ref(String(useRoute().query.tab||'audit'))
const credentials=ref<Row[]>([]),identities=ref<Row[]>([]),audits=ref<Page>(),form=ref<Row>({}),show=ref(''),busy=ref(false),failure=ref(false)
const filters=ref({request_id:'',q:'',module:'',result:''})
const kinds:Record<string,string>={password:'密码',key:'API 密钥',token:'令牌',certificate:'证书',ssh:'SSH 私钥',access_key:'AccessKey'}
const name=(id:string)=>auth.user?.groups.find(g=>g.id===id)?.name||short(id)
const results:Record<string,string>={allowed:'成功',denied:'已拒绝',failed:'失败'}
// Counts only: an audit row records the shape of a change, never its values.
const diff=(d?:Row)=>!d||!Object.keys(d).length?'—':(['added','removed','updated'] as string[]).filter(k=>d[k]).map(k=>({added:'新增',removed:'移除',updated:'更新'} as Row)[k]+' '+d[k]).join(' · ')
async function load(page=1){
 failure.value=!await safe(async()=>{
  if(tab.value==='audit')audits.value=await api('audit?'+query({...filters.value,page,page_size:15}))
  if(tab.value==='credentials')credentials.value=await api('credentials')
  if(tab.value==='identity')identities.value=await api('service-identities')
 })
}
function edit(v?:Row){
 show.value=v?'轮换凭据':'新增凭据'
 form.value={name:v?.name||'',group:v?.group_id||auth.user?.groups[0]?.id,kind:v?.kind||'password',days:90,secret:''}
}
async function create(){
 busy.value=true
 await safe(async()=>{await post('credentials',form.value);close();await load()},'凭据已安全保存')
 busy.value=false
}
function close(){show.value='';form.value={}}
function revoke(id:string,del=false){
 if(confirm(del?'删除此凭据？仍有引用时将阻止删除。':'吊销后所有使用方都需要重新授权，确认吊销？'))safe(async()=>{await(del?remove('credentials/'+id):post('credentials/'+id+'/revoke'));await load()})
}
function exportAudit(){saveFile('audit.json',JSON.stringify(audits.value?.items,null,2),'application/json')}
onMounted(()=>load());watch(tab,()=>load())
</script>
<template>
<PageHeader title="安全与审计" description="管理凭据与服务身份，按请求编号追踪操作结果。"><button @click="load()"><RefreshCw/>刷新</button></PageHeader>
<nav class="tabs"><button v-for="i in [['audit','审计日志'],['credentials','凭据管理'],['identity','服务身份'],['risk','危险操作控制']]" :key="i[0]" :class="{active:tab===i[0]}" @click="tab=i[0]">{{i[1]}}</button></nav>
<Empty v-if="failure" error/>
<section v-else-if="tab==='audit'" class="card">
 <form class="toolbar" @submit.prevent="load()">
  <div class="input-wrap"><Search/><input v-model.trim="filters.request_id" placeholder="完整请求编号"/></div>
  <input v-model.trim="filters.module" placeholder="来源模块"/>
  <input v-model.trim="filters.q" placeholder="操作名称"/>
  <select v-model="filters.result"><option value="">全部结果</option><option v-for="(label,key) in results" :key="key" :value="key">{{label}}</option></select>
  <button class="primary">查询</button><span class="spacer"/><button type="button" @click="exportAudit" :disabled="!audits?.items.length"><Download/>导出本页</button>
 </form>
 <div class="table-wrap" v-if="audits?.items?.length">
  <table><thead><tr><th>发生时间</th><th>来源</th><th>操作</th><th>变更</th><th>主体</th><th>结果</th><th>请求编号</th><th></th></tr></thead><tbody>
   <tr v-for="a in audits.items" :key="a.event_id"><td>{{stamp(a.occurred_at)}}</td><td>{{a.module}}</td><td class="mono">{{a.action}}</td>
   <td><small>{{diff(a.diff)}}</small></td>
   <td>{{auth.user?.id===a.actor?'本人':short(a.actor)}}</td><td><span class="tag" :class="a.result==='allowed'?'ok':'bad'">{{results[a.result]}}</span></td>
   <td><button class="link mono" @click="copy(a.request_id)" :title="a.request_id">{{short(a.request_id)}}…</button></td><td><button class="link" @click="show='审计详情';form=a">详情</button></td></tr>
  </tbody></table>
 </div><Empty v-else/>
 <Pager v-if="audits" :total="audits.total" :page="audits.page" :size="15" @change="load"/>
</section>
<section class="card" v-else-if="tab==='credentials'">
 <div class="block-head"><h2>凭据管理</h2><button class="primary" @click="edit()"><Plus/>新增凭据</button></div>
 <div class="table-wrap" v-if="credentials.length"><table><thead><tr><th>名称</th><th>所属组</th><th>类型</th><th>版本</th><th>引用</th><th>到期时间</th><th>操作</th></tr></thead>
  <tbody><tr v-for="k in credentials" :key="k.id"><td>{{k.name}} <span v-if="k.revoked_at" class="tag bad">已吊销</span></td><td>{{name(k.group_id)}}</td><td>{{kinds[k.kind]}}</td><td>v{{k.version}}</td><td>{{k.refs}}</td><td :class="{red:new Date(k.expires_at).getTime()-Date.now()<7*86400000}">{{stamp(k.expires_at)}}</td>
  <td><button class="link" @click="copy(k.id)">复制 ID</button><button class="link" @click="edit(k)">轮换</button><button class="link red" v-if="!k.revoked_at" @click="revoke(k.id)">吊销</button><button v-else class="link red" @click="revoke(k.id,true)">删除</button></td></tr></tbody>
 </table></div><Empty v-else hint="凭据加密托管，保存后仅提供引用。"/>
</section>
<section class="card" v-else-if="tab==='identity'">
 <div class="table-wrap"><table><thead><tr><th>服务</th><th>证书指纹 SHA-256</th><th>到期时间</th><th>状态</th></tr></thead>
 <tbody><tr v-for="i in identities" :key="i.cert_fingerprint"><td>{{i.name}}</td><td><button class="link mono" @click="copy(i.cert_fingerprint)">{{i.cert_fingerprint.slice(0,28)}}…</button></td><td>{{stamp(i.expires_at)}}</td><td><span class="tag" :class="{ok:!i.revoked_at}">{{i.revoked_at?'已吊销':'已登记'}}</span></td></tr></tbody></table></div>
</section>
<section class="card pad stack" v-else><h2 class="inline"><ShieldCheck/>执行安全基线</h2>
<p>仅允许已登记的目标、受控操作和冻结版本。权限或目标不明确时拒绝执行。人工访问、作业和发布各自核验。</p>
<div><button @click="filters.result='denied';tab='audit'">查看已拒绝请求</button></div></section>
<Modal :title="show" v-if="show" @close="close" :readonly="show==='审计详情'" :busy="busy" @submit="create">
 <template v-if="show==='审计详情'"><pre>{{JSON.stringify(form,null,2)}}</pre><button type="button" @click="filters.request_id=form.request_id;close();load()">追踪同一请求</button></template>
 <div v-else class="stack">
  <label>名称<input v-model="form.name" required :disabled="show==='轮换凭据'"/></label>
  <div class="fields"><label>授权组<select required v-model="form.group" :disabled="show==='轮换凭据'"><option v-for="g in auth.user?.groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label>凭据类型<select v-model="form.kind" :disabled="show==='轮换凭据'"><option v-for="(k,id) in kinds" :key="id" :value="id">{{k}}</option></select></label></div>
  <label>秘密值<input required type="password" v-model="form.secret" autocomplete="new-password"/></label>
  <label>有效期（天）<input type="number" min="1" max="3650" v-model.number="form.days" required/></label>
  <p class="warning">同组、同名、同类型会轮换原凭据并使旧租约失效。</p>
 </div>
</Modal>
</template>
