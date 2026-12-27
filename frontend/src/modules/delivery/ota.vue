<script setup lang="ts">
import {ref,computed,onMounted} from 'vue'
import {Plus,Copy,RefreshCw,ChevronRight,BookOpen} from '@lucide/vue'
import {Modal,Empty,PageHeader,all,auth,post,put,root,safe,sync,short,stamp,can,copy,status,createGroups,api,remove,type Row} from './components/ui'
import VersionForm from './components/VersionForm.vue'
const projects=ref<Row[]>([]),devices=ref<Row[]>([]),list=ref<Row[]>([]),codeProjects=ref<Row[]>([]),tokens=ref<Row[]>([]),issued=ref<Row>()
const id=ref(''),dialog=ref(''),tab=ref('packages'),q=ref(''),busy=ref(false),error=ref(false),form=ref<Row>({})
const project=computed(()=>projects.value.find(p=>p.id===id.value))
const address=computed(()=>location.origin+project.value?.data.path)
const automation=computed(()=>location.origin+(project.value?.data.automation_path||'/hooks/delivery/ota-project/packages?project='+id.value))
const families:Row={firmware:'设备固件',private:'私有化实例',desktop:'桌面客户端',mobile:'移动客户端'}
const tabs:Row={packages:'分发版本',terminals:'客户与终端',reports:'更新台账',access:'接口管理',activity:'访问记录'}
const next:Row={draft:'verifying',verifying:'frozen',frozen:'published',published:'stopped'}
const labels:Row={draft:'提交验证',verifying:'冻结清单',frozen:'发布版本',published:'停止分发'}
const titles:Row={create:'创建 OTA 项目',edit:'项目设置',terminal:'登记客户与终端',timeout:'终端超时告警',version:'核对冻结清单',toggle:'变更终端状态',token:'创建项目接口令牌'}
const permit=(op:string)=>can('delivery.ota.'+op,id.value)
const groups=computed(()=>createGroups('delivery.ota.create'))
const endpoint=()=>root+'ota/'+id.value
const shown=computed(()=>list.value.filter(v=>!q.value||[v.customer,v.name,v.data?.customer_name,v.data?.customer,v.version,v.operation,v.request_id,v.status,status[v.status||v.state]].some(a=>a?.includes(q.value))))
let rev=0
async function select(n:string){
 const gen=++rev
 tab.value=n;q.value='';list.value=[]
 if(!id.value)return
 error.value=!await safe(async()=>{
  let entries:Row[]=[]
  if(n==='access'){
   tokens.value=permit('manage')?((await api<Row>(endpoint()+'/tokens')).items||[]):[]
  }else entries=await all(endpoint()+'/'+n)
  if(gen===rev)list.value=entries
 })
}
async function load(){
 const ok=await safe(async()=>{
  const [otaProjects,codeProjectList]=await Promise.all([all(root+'ota'),all(root+'projects')])
  projects.value=otaProjects;codeProjects.value=codeProjectList
  if(!project.value)id.value=projects.value[0]?.id||''
  await select(tab.value)
 })
 if(!ok)error.value=true
}
function open(key:string,v?:Row){
 const p=project.value
 form.value=key==='create'?{environment:'测试',group_id:groups.value[0]?.id,artifact_project_id:''}:
 key==='edit'?{revision:p?.revision,name:p?.name,enabled:p?.state==='active'}:
 key==='timeout'?{threshold_seconds:p?.data.timeout.threshold_seconds,rule_id:p?.data.timeout.rule_id||''}:
 key==='terminal'?{family:'firmware',current:'0.0.0'}:key==='token'?{name:'',days:30}:v||{}
 dialog.value=key
}
function draft(){
 safe(async()=>{devices.value=await all(endpoint()+'/terminals');open('draft')})
}
async function save(){
 busy.value=true
 let issuedRow:Row|undefined
 await safe(async()=>{
  const f=form.value,path=endpoint()
  switch(dialog.value){
   case 'create':id.value=(await post(root+'ota',f)).id;break
   case 'edit':await put(path,f);break
   case 'terminal':await post(path+'/terminals',f);break
   case 'toggle':await put(root+'terminals/'+f.id,{revision:f.revision,enabled:f.state!=='active'});break
   case 'timeout':await put(path+'/timeout',f);break
    case 'version':await post(path+'/packages/'+f.id,{state:next[f.state],digest:f.digest});break
    case 'token':issuedRow=await post(path+'/tokens',{name:f.name,days:f.days});break
   }
  dialog.value='';if(issuedRow)issued.value=issuedRow;await sync();await load()
 },'已保存')
 busy.value=false
}
async function revokeToken(v:Row){
 if(!confirm('吊销后使用此令牌的自动化会立即失败，确认继续？'))return
 busy.value=true
 await safe(async()=>{await remove(endpoint()+'/tokens/'+v.id);await select('access')},'令牌已吊销')
 busy.value=false
}
const sample=computed(()=>JSON.stringify({operation:'check',terminal_id:'<终端资源 ID>',customer:'<客户标识>',family:'firmware',platform:'linux',arch:'arm64',current:'1.0.0'},null,2))
const automationSample=computed(()=>JSON.stringify({version:'1.0.0',notes:'自动化构建生成',family:'firmware',platform:'linux',arch:'amd64',customers:['<客户编号>'],percent:100,mandatory:false,items:[{artifact_id:'<制品 ID>',component:'agent',version:'1.0.0'}]},null,2))
onMounted(load)
</script>
<template>
<PageHeader title="OTA 交付" description="按项目冻结制品，向获准的客户和终端分发版本。安装、校验与回滚由业务客户端执行。">
 <button @click="load"><RefreshCw/>刷新</button><button class="primary" v-if="groups.length" @click="open('create')"><Plus/>创建项目</button></PageHeader>
<section class="card">
 <div class="toolbar" v-if="projects.length">
  <select v-model="id" @change="select('packages')" aria-label="交付项目"><option v-for="p in projects" :value="p.id">{{p.name}} · {{p.data.environment}}</option></select>
  <template v-if="project"><span class="tag" :class="{ok:project.state==='active'}">{{status[project.state]}}</span><span class="spacer"/>
   <button v-if="permit('manage')" @click="open('edit')">项目设置</button>
   <button v-if="permit('manage')" @click="open('timeout')">超时告警 · {{project.data.timeout.threshold_seconds?'已开启':'关闭'}}</button>
  </template>
 </div>
 <Empty v-if="!project" :error="error" hint="创建项目后，可登记终端和选择要分发的制品。"/>
 <template v-else>
 <div class="toolbar"><div class="tabs">
 <template v-for="(name,k) in tabs"><button v-if="!['reports','activity'].includes(String(k))||permit('reports')" :class="{active:k===tab}" @click="select(String(k))">{{name}}</button></template></div>
 <span class="spacer"/>
 <button v-if="tab==='packages'&&permit('edit')" class="primary" @click="draft"><Plus/>新建版本</button>
 <button v-if="tab==='terminals'&&permit('manage')&&can('delivery.terminal.create',project.group_id)" class="primary" @click="open('terminal')"><Plus/>登记终端</button></div>
 <div v-if="tab==='access'" class="pad stack">
 <div class="block-head"><h3>项目专属接口</h3><button @click="copy(address)"><Copy/>复制地址</button></div>
 <code>{{address}}</code>
 <p>对以上地址发送 HTTPS POST，正文采用 JSON。每个操作使用该终端资源对应的受限令牌，通过 Authorization 请求头传入。</p>
 <div class="table-wrap"><table><thead><tr><th>操作</th><th>请求字段</th><th>所需权限</th></tr></thead>
 <tbody><tr v-for="(fields,op) in {check:'family, platform, arch, current',manifest:'task_id',authorize:'task_id, artifact_id',download:'task_id, artifact_id, ticket',report:'task_id, result, actual, step, code'}"><td>{{op}}</td><td>{{fields}}</td><td>delivery.terminal.{{op==='authorize'?'download':op}}</td></tr></tbody></table></div>
 <h3 class="row"><BookOpen/>检查更新示例</h3><pre>{{sample}}</pre>
 <p class="muted">所有请求均须包含 operation、terminal_id 与 customer。下载凭证有效期 90 秒，只能使用一次。上报前核对 SHA-256，失败时停止安装并报告错误码。</p>
 <hr>
 <div class="block-head"><h3>自动化项目接口</h3><button @click="copy(automation)"><Copy/>复制版本接口地址</button></div>
 <code>{{automation}}</code>
 <p>使用项目接口令牌访问，请求头为 <code>Authorization: Bearer &lt;token&gt;</code>，URL 必须带当前项目参数。令牌只作用于当前 OTA 项目和创建项目时绑定的代码项目。</p>
 <div class="table-wrap"><table><thead><tr><th>方法与路径</th><th>用途</th></tr></thead><tbody>
  <tr><td><code>GET /hooks/delivery/ota-project/packages?project={{id}}</code></td><td>查询版本与清单摘要</td></tr>
  <tr><td><code>POST /hooks/delivery/ota-project/packages?project={{id}}</code></td><td>使用已归档制品创建草稿版本</td></tr>
  <tr><td><code>POST /hooks/delivery/ota-project/transition?project={{id}}</code></td><td>按 package_id、digest、state 推进验证/冻结/发布/停止</td></tr>
  <tr><td><code>GET /hooks/delivery/ota-project/reports?project={{id}}</code></td><td>读取更新结果台账</td></tr>
 </tbody></table></div>
 <details><summary>创建版本体示例</summary><pre>{{automationSample}}</pre></details>
 <div class="block-head"><h3>项目接口令牌</h3><button v-if="permit('manage')" @click="open('token')"><Plus/>新建令牌</button></div>
 <div v-if="tokens.length" class="table-wrap"><table><thead><tr><th>名称</th><th>创建人</th><th>过期</th><th>最近使用</th><th>状态</th><th>操作</th></tr></thead>
  <tbody><tr v-for="t in tokens" :key="t.id"><td>{{t.name}}</td><td>{{short(t.created_by)}}</td><td>{{stamp(t.expires_at)}}</td><td>{{stamp(t.last_used_at)}}</td>
   <td><span class="tag" :class="{ok:!t.revoked_at}">{{t.revoked_at?'已吊销':'有效'}}</span></td>
   <td><button v-if="!t.revoked_at&&permit('manage')" class="link" @click="revokeToken(t)">吊销</button></td></tr></tbody></table></div>
 <p v-else class="muted">尚未创建项目接口令牌。</p>
 </div>
 <template v-else>
 <div class="toolbar"><input v-model.trim="q" placeholder="客户、终端、版本或状态"></div>
 <Empty v-if="error||!shown.length" :error="error"/>
 <div class="table-wrap" v-else><table v-if="tab==='packages'"><thead><tr><th>版本</th><th>类型 / 系统</th><th>组件</th><th>灰度</th><th>发布于</th><th>状态</th><th>操作</th></tr></thead>
 <tbody><tr v-for="r in shown" :key="r.id"><td><b>{{r.version}}</b></td><td>{{families[r.manifest.family]}} · {{r.manifest.platform}} / {{r.manifest.arch}}</td><td>{{r.manifest.items.length}}</td><td>{{r.manifest.percent}}%</td><td>{{stamp(r.published_at)}}</td>
 <td><span class="tag" :class="{ok:r.state==='published'}">{{status[r.state]}}</span></td><td><button class="link" @click="open('version',r)">核对清单<ChevronRight/></button></td></tr></tbody></table>
 <table v-else-if="tab==='terminals'"><thead><tr><th>客户</th><th>终端</th><th>类型 / 系统</th><th>已确认 / 目标</th><th>最后联系</th><th>状态</th><th>操作</th></tr></thead>
 <tbody><tr v-for="r in shown"><td>{{r.data.customer_name}} · {{r.data.customer}}</td><td>{{r.name}} <button class="link" @click="copy(r.id)"><Copy/>{{short(r.id)}}</button></td>
 <td>{{families[r.data.family]}} · {{r.data.platform}} / {{r.data.arch}}</td><td>{{r.data.ledger.confirmed}} → {{r.data.ledger.target||'—'}}</td>
 <td>{{stamp(r.data.ledger.last_contact)}}</td><td>{{r.data.ledger.round_start?'联系超时':status[r.state]}}</td>
 <td><button class="link" v-if="can('delivery.terminal.manage',r.id)&&permit('manage')" @click="open('toggle',r)">{{r.state==='active'?'停用':'启用'}}</button></td></tr></tbody></table>
 <table v-else-if="tab==='reports'"><thead><tr><th>客户 / 终端</th><th>任务</th><th>目标版本</th><th>尝试</th><th>最近下载</th><th>实际版本</th><th>结果</th></tr></thead>
 <tbody><tr v-for="r in shown"><td>{{r.customer}} · {{r.name}}</td><td>{{short(r.id)}}</td><td>{{r.version}}</td><td>{{r.attempt}}</td><td>{{stamp(r.downloaded_at)}}</td><td>{{r.reported_version||'—'}}</td><td>{{status[r.status]}} {{r.reason}}</td></tr></tbody></table>
 <table v-else><thead><tr><th>时间</th><th>终端</th><th>操作</th><th>结果</th><th>请求</th></tr></thead><tbody>
 <tr v-for="r in shown"><td>{{stamp(r.at)}}</td><td>{{short(r.terminal_id)}}</td><td>{{r.operation}}</td><td>{{r.outcome}}</td><td>{{r.request_id}}</td></tr>
 </tbody></table></div>
 </template></template>
</section>
<VersionForm v-if="dialog==='draft'&&project" :project="project" :terminals="devices" @close="dialog=''" @saved="dialog='';load()"/>
<Modal v-else-if="dialog" :title="titles[dialog]" :busy="busy" :readonly="dialog==='version'&&(!next[form.state]||!permit(form.state==='draft'?'edit':'publish'))" :confirm="dialog==='version'?labels[form.state]:'确认保存'" @close="dialog=''" @submit="save">
<div class="stack">
 <template v-if="dialog==='create'||dialog==='edit'">
  <label>项目名称<input required v-model.trim="form.name" maxlength="96"></label>
  <template v-if="dialog==='create'"><label>所属组<select v-model="form.group_id" required @change="form.artifact_project_id=''"><option v-for="g in groups" :value="g.id">{{g.name}}</option></select></label>
  <label>目标环境<select v-model="form.environment"><option>测试</option><option>生产</option></select></label>
  <label>制品来源项目（可选）<select v-model="form.artifact_project_id"><option value="">暂不绑定</option><option v-for="p in codeProjects.filter(p=>p.group_id===form.group_id)" :value="p.id">{{p.name}}</option></select></label>
  <p class="notice">绑定代码项目后，项目接口令牌只能使用该项目的制品创建 OTA 版本；未绑定时只能由页面内操作创建版本。</p></template>
  <label v-else class="inline"><input type="checkbox" v-model="form.enabled">启用项目接口</label>
 </template>
 <template v-if="dialog==='terminal'">
  <div class="fields"><label>客户名称<input required v-model.trim="form.customer_name"></label><label>客户编号<input required v-model.trim="form.customer"></label>
   <label>终端标识<input required v-model.trim="form.name"></label><label>终端类型<select v-model="form.family"><option v-for="(name,k) in families" :value="k">{{name}}</option></select></label>
   <label>平台<input required v-model.trim="form.platform" placeholder="linux"></label><label>架构<input required v-model.trim="form.arch" placeholder="arm64"></label></div>
  <label>初始确认版本<input required v-model.trim="form.current"></label>
 </template>
 <p v-if="dialog==='toggle'">确认{{form.state==='active'?'停用':'重新启用'}}终端 {{form.name}}？</p>
 <template v-if="dialog==='timeout'">
 <p class="notice">默认关闭。阈值为 0 时停止新告警。恢复联系只结束失联轮次。</p>
 <label>超时时间（秒）<input required type="number" v-model.number="form.threshold_seconds" min="0"></label>
 <label v-if="form.threshold_seconds">T05 规则 ID<input required v-model.trim="form.rule_id" placeholder="ota_timeout · terminal"></label>
 </template>
 <template v-if="dialog==='version'">
 <b>{{form.version}} · {{status[form.state]}}</b><p>{{form.manifest.notes}}</p><p>{{form.manifest.platform}} / {{form.manifest.arch}} · {{form.manifest.mandatory?'强制':'可选'}} · {{form.manifest.percent}}%</p>
 <p>客户 {{form.manifest.customers.join('、')}} · 前置版本 {{form.manifest.requires||'不限'}}</p>
 <div class="card pad" v-for="p in form.manifest.items"><b>{{p.component}} · {{p.version}}</b><p>{{p.name}} · {{p.bytes}} B</p><code>{{p.sha256}}</code></div>
  <p>清单 SHA-256</p><code>{{form.digest}}</code><p v-if="form.state==='published'" class="notice">停止后不再允许下载，已安装终端不会自动回退。</p>
  </template>
  <template v-if="dialog==='token'">
   <label>令牌名称<input required v-model.trim="form.name" maxlength="80" placeholder="ci-nightly"></label>
   <label>有效期（天）<input required type="number" v-model.number="form.days" min="1" max="365"></label>
   <p class="notice">令牌明文只在创建后显示一次；创建时使用当前登录身份，之后可以吊销，自动构建应使用专用令牌。</p>
  </template>
</div>
</Modal>
<Modal v-if="issued" title="项目接口令牌已生成" readonly wide @close="issued=undefined">
 <div class="stack">
  <p class=warning>请立即复制并妥善保存，本页关闭后无法再次查看明文。</p>
  <label>令牌名称<input :value="issued.name" readonly></label>
  <label>Bearer 令牌<textarea :value="issued.token" readonly rows="2"></textarea></label>
  <button type="button" @click="copy(issued.token)"><Copy/>复制令牌</button>
  <p class="muted">接口地址：{{automation}}</p>
 </div>
</Modal>
</template>
<style scoped>pre,code{white-space:pre-wrap;overflow-wrap:anywhere}pre{padding:16px;border-radius:10px;background:#142534;color:#d3e9ec}</style>
