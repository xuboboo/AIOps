<script setup lang="ts">
import {ref,onMounted} from 'vue'
import {Save,History} from '@lucide/vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Modal from '../components/platform/Modal.vue'
import {api,put,post,all,auth,safe,sync,stamp,type Row} from '../api/platformV1'
const data=ref<Row>(),history=ref<Row[]>([]),version=ref<Row>(),busy=ref(false)
async function load(){data.value=await api('settings');history.value=await all('settings/history')}
async function apply(revert:boolean){
 busy.value=true
 await safe(async()=>{
  if(revert)await post('settings/rollback',{version:data.value?.version,target:version.value?.version})
  else await put('settings',data.value)
  version.value=undefined
  await new Promise(r=>setTimeout(r,160))
  await sync();await load()
 },revert?'已恢复为新版本':'设置已保存')
 busy.value=false
}
onMounted(()=>safe(load))
</script>
<template>
<PageHeader title="通用设置" description="维护平台外观、访问入口与维护状态。"><button class="primary" :disabled="busy||!data" form="settings"><Save/>保存设置</button></PageHeader>
<div class="settings-grid" v-if="data">
 <form class="stack" id="settings" @submit.prevent="apply(false)">
  <section class="card pad stack"><h2>平台信息</h2>
   <div class="row"><img v-if="auth.user?.company.logo" :src="auth.user.company.logo" width="32" alt=""/><strong>{{auth.user?.company.name}}</strong><span class="muted">{{auth.user?.company.timezone}}</span><router-link to="/org/company">编辑公司资料</router-link></div>
   <div class="fields">
   <label>浏览器标题<input required maxlength="80" v-model="data.title"/></label><label>版权信息<input v-model="data.copyright"/></label>
   <label>网站图标地址<input type="url" placeholder="https://" v-model="data.favicon"/></label><label>登录页背景地址<input type="url" placeholder="https://" v-model="data.login_background"/></label>
   </div>
  </section>
  <section class="card pad stack"><h2>基础配置</h2>
   <div class="fields"><label>平台地址<input type="url" v-model="data.base_url" required/></label><label>帮助文档地址<input type="url" v-model="data.help_url" placeholder="https://"/></label>
    <label>首页<select v-model="data.home"><option value="/">工作台</option><option v-for="n in auth.nav" :key="n.module+n.path" :value="'/'+n.module+'/'+n.path">{{n.label}}</option></select></label>
    <label>语言<select v-model="data.language"><option value="zh-CN">简体中文</option></select></label>
   </div><hr/>
   <label class="check"><input type="checkbox" v-model="data.maintenance"/>启用维护模式</label>
   <p class="muted">开启后仅管理员可以继续访问平台。</p>
   <label>维护提示<textarea v-model="data.maintenance_message" required/></label>
  </section>
 </form>
 <section class="card pad"><h2 class="inline"><History/>修改历史</h2>
  <div v-for="v in history" :key="v.version" class="row mt">
   <span class="tag" :class="{blue:v.version===data.version}">v{{v.version}}</span>
   <small>{{stamp(v.changed_at)}}</small><span class="spacer"/>
   <button class="link" @click="version=v">{{v.version===data.version?'当前':'比较'}}</button>
  </div>
 </section>
</div>
<Modal title="版本比较" v-if="version&&data" :busy="busy" :readonly="version.version===data.version" @close="version=undefined" @submit="apply(true)" confirm="恢复为新版本">
 <p class="notice">将 v{{data.version}} 与 v{{version.version}} 对比。回滚会同时恢复维护模式。</p>
 <div class="table-wrap mt"><table><thead><tr><th>字段</th><th>当前</th><th>所选版本</th></tr></thead><tbody>
 <tr v-for="k in Object.keys(version.body)" :key="k" :class="{blue:version.body[k]!==data[k]}"><td>{{k}}</td><td>{{data[k]}}</td><td>{{version.body[k]}}</td></tr>
 </tbody></table></div>
</Modal>
</template>
<style scoped>.settings-grid{display:grid;gap:20px;grid-template-columns:minmax(0,1.8fr) minmax(300px,1fr);align-items:start}@media(max-width:1100px){.settings-grid{grid-template-columns:1fr}}</style>
