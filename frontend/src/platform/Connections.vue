<script setup lang="ts">
import {ref,computed,onMounted} from 'vue'
import {Plus,RefreshCw} from '@lucide/vue'
import Models from './Models.vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
import Modal from '../components/platform/Modal.vue'
import {api,auth,post,put,remove,stamp,safe,notify,copy,type Row} from '../api/platformV1'
const kinds=[['storage','存储服务'],['model','模型服务'],['message','消息通知'],['observability','可观测服务'],['other','其他连接']]
const kind=ref('storage'),connections=ref<Row[]>([]),targets=ref<Row[]>([]),models=ref<Row[]>([]),profiles=ref<Row[]>([]),credentials=ref<Row[]>([])
const show=ref(''),form=ref<Row>({}),busy=ref(false),failure=ref(false),current=ref<Row>()
const visible=computed(()=>connections.value.filter(c=>c.category===kind.value))
const profile=(id?:string)=>profiles.value.find(p=>p.id===id)
// A target credential has to be usable by the signed-in administrator.
const usable=computed(()=>credentials.value.filter(k=>!k.revoked_at&&k.kind!=='ssh'&&auth.user?.groups.some(g=>g.id===k.group_id)))
const targetForm=computed(()=>show.value==='登记目标'||show.value==='调整目标')
async function load(){failure.value=!await safe(async()=>{[connections.value,targets.value,models.value,profiles.value]=await Promise.all(['connections','connection-targets','models','target-profiles'].map(p=>api(p)))})}
function pick(){const p=profile(form.value.provider);form.value.port=p?.port;form.value.health_path='';form.value.login='';form.value.dbname=''}
function edit(title:string,row?:Row){
 show.value=title;current.value=row
 if(title==='新增连接')form.value={category:kind.value,name:'',target_id:'',description:''}
 else if(title==='引用管理')form.value={consumer:'',attached:true}
 else if(title==='登记目标')form.value={name:'',provider:'',host:'',port:undefined,login:'',dbname:'',health_path:'',credential_id:'',ca_pem:'',metrics_v1:false,fresh:false,group:auth.user?.groups[0]?.id,new_name:'',new_kind:'key',new_secret:'',new_days:90}
 else if(title==='调整目标')form.value={name:row?.name,provider:row?.provider,host:row?.host,port:row?.port,enabled:row?.enabled,login:row?.login,dbname:row?.dbname,credential_id:row?.credential_id,ca_pem:''}
 else form.value={connection_id:row?.id,name:'',model_id:'',kind:'chat',version:0,max_context:8192,max_output:1024,input_price:null,output_price:null,enabled:true}
 if(targetForm.value)safe(async()=>{credentials.value=await api('credentials')})
}
async function change(fn:()=>Promise<any>,message?:string){
 busy.value=true
 await safe(async()=>{await fn();show.value='';await load()},message)
 busy.value=false
}
async function saveTarget(){
 const f=form.value,p=profile(f.provider)!
 const fixed=(p.login?{login:f.login}:{}) as Row
 const named=(p.database?{dbname:f.dbname}:{}) as Row
 await change(async()=>{
  let credential=f.credential_id
  if(f.fresh)credential=(await post('credentials',{name:f.new_name,group:f.group,kind:f.new_kind,secret:f.new_secret,days:f.new_days})).id
  if(current.value)await put('connection-targets/'+current.value.id,{name:f.name,enabled:f.enabled,credential_id:credential,...fixed,...named,...(f.ca_pem.trim()?{ca_pem:f.ca_pem}:{})})
  else await post('connection-targets',{name:f.name,provider:f.provider,host:f.host,port:f.port,health_path:f.health_path,ca_pem:f.ca_pem,metrics_v1:!!f.metrics_v1,credential_id:credential,...fixed,...named})
 },'目标已登记')
}
function save(){
 if(targetForm.value)return saveTarget()
 if(show.value==='新增连接')return change(()=>post('connections',form.value))
 if(show.value==='引用管理')return change(()=>put('connections/'+current.value?.id+'/references',form.value))
 return change(()=>post('models',form.value))
}
function drop(c:Row){if(confirm('确认删除连接？外部数据将保留。'))change(()=>remove('connections/'+c.id))}
const db=ref<Row>()
function status(c:Row){
 busy.value=true
 safe(async()=>{db.value={...await post('connections/'+c.id+'/database-status'),name:c.name}}).finally(()=>busy.value=false)
}
function probe(c:Row){change(async()=>{const result=await post('connections/'+c.id+'/test');notify(result.healthy?'探测成功':'探测失败',result.healthy?'ok':'error')})}
onMounted(load)
</script>
<template>
<PageHeader title="连接管理" description="登记外部服务目标，再按模块及用途建立连接和引用。"><button @click="load"><RefreshCw/>刷新</button><button @click="edit('新增连接')"><Plus/>新增连接</button><button class="primary" @click="edit('登记目标')"><Plus/>登记目标</button></PageHeader>
<Models/>
<section class="card">
 <header class="block-head"><div><h2>连接目标</h2><p class="muted">每个目标绑定一个托管凭据和一份 CA 证书。允许的操作由目标类型固定，平台不接受自定义的请求地址或认证方式。</p></div></header>
 <div class="table-wrap" v-if="targets.length"><table><thead><tr><th>目标</th><th>类型</th><th>地址</th><th>凭据</th><th>允许的操作</th><th>连接</th><th>操作</th></tr></thead>
 <tbody><tr v-for="t in targets" :key="t.id"><td>{{t.name}}<small><span class="tag" :class="{ok:t.enabled}">{{t.enabled?'启用':'停用'}}</span></small></td>
 <td>{{profile(t.provider)?.label||t.provider}}</td>
 <td class="mono">{{t.host}}:{{t.port}}<small>{{t.health_path}}</small></td>
 <td>{{t.credential_name}}<small>{{stamp(t.credential_expires_at)}}</small><span v-if="t.credential_revoked_at" class="tag bad">已吊销</span></td>
 <td><span class="tag" v-for="o in t.operations" :key="o.module+o.operation" :title="o.verb+' '+o.path">{{o.module}}.{{o.operation}}</span><small v-if="!t.operations.length">无受控操作，仅用于探测或投递</small></td>
 <td>{{t.connections}}</td>
 <td><button class="link" @click="edit('调整目标',t)">调整</button><button class="link" @click="change(()=>put('connection-targets/'+t.id,{enabled:!t.enabled}))">{{t.enabled?'停用':'启用'}}</button></td>
</tr></tbody></table></div>
 <Empty v-else :error="failure" :hint="failure?'':'还没有登记任何目标。'"/>
</section>
<nav class="tabs mt"><button v-for="k in kinds" :key="k[0]" :class="{active:k[0]===kind}" @click="kind=k[0]">{{k[1]}}</button></nav>
<section class="card">
 <div v-if="visible.length&&!failure" class="table-wrap"><table><thead><tr><th>连接 / 目标</th><th>类型</th><th>状态</th><th>上次探测</th><th>引用</th><th>操作</th></tr></thead>
 <tbody><tr v-for="c in visible" :key="c.id"><td>{{c.name}}<small>{{c.target_name}}</small></td><td>{{profile(c.provider)?.label||c.provider}}</td>
 <td><span class="tag" :class="{ok:c.enabled}">{{c.enabled?'启用':'停用'}}</span></td>
 <td>{{c.healthy===null?'未验证':c.healthy?'成功':'失败'}}<small>{{stamp(c.tested_at)}}</small></td><td>{{c.refs.length}}</td>
 <td><button class="link" :disabled="!c.enabled||busy" @click="probe(c)">测试</button><button v-if="c.provider==='postgres'" type="button" class="link" :disabled="!c.enabled||busy" @click="status(c)">数据库状态</button><button class="link" @click="edit('引用管理',c)">引用</button>
 <button class="link" @click="copy(c.id)">复制 ID</button>
 <button class="link" v-if="kind==='model'" @click="edit('登记模型',c)">添加模型</button>
 <button class="link" @click="change(()=>put('connections/'+c.id,{enabled:!c.enabled}))">{{c.enabled?'停用':'启用'}}</button><button class="link red" @click="drop(c)">删除</button></td>
 </tr></tbody></table></div>
 <Empty v-else :error="failure" :hint="failure?'':'先登记目标，再新建连接并测试连通性。'"/>
</section>
<section v-if="kind==='model'" class="card">
 <header class="block-head"><h2>模型与价格版本</h2></header>
 <div class="table-wrap" v-if="models.length"><table><thead><tr><th>模型</th><th>版本</th><th>输入 / 输出单价</th><th>生效时间</th><th></th></tr></thead>
 <tbody><tr v-for="m in models" :key="m.model_id+m.version"><td>{{m.name}}<small>{{m.model_id}}</small></td><td>v{{m.version}}</td><td>{{m.input_price??'未知'}} / {{m.output_price??'未知'}}</td><td>{{stamp(m.effective_at)}}</td>
 <td><button class="link" @click="edit('登记模型');Object.assign(form,m);delete form.effective_at">新增版本</button></td></tr></tbody></table></div>
 <Empty v-else/>
</section>
<Modal v-if="db" title="PostgreSQL 数据库状态" readonly @close="db=undefined">
 <div class="stack">
  <h2>{{db.name}} · {{db.version}}</h2>
  <p>{{db.replica?'恢复中或只读副本':'非恢复状态'}} · 已运行 {{Math.floor(db.uptime_seconds/60)}} 分钟</p>
  <p>数据库占用 {{(db.bytes/1048576).toFixed(2)}} MiB</p>
  <p>当前连接 {{db.connections}} · 可见的活跃连接（不含本次检查） {{db.active}}</p>
  <p>统计周期内死锁 {{db.deadlocks}} 次</p>
  <small>采集时间 {{stamp(db.checked_at)}}。统计结果受数据库账号可见范围限制。</small>
 </div>
</Modal>
<Modal v-if="show" :title="show" @close="show=''" @submit="save" :busy="busy" :readonly="show==='新增连接'&&!targets.length" :wide="targetForm">
 <div v-if="targetForm" class="stack">
  <div class="fields">
   <template v-if="!current">
    <label>类型<select v-model="form.provider" required @change="pick"><option value="">请选择</option><option v-for="p in profiles" :key="p.id" :value="p.id">{{p.label}}</option></select></label>
    <label>DNS 主机名<input v-model.trim="form.host" required maxlength="253" placeholder="prom.example.com"></label>
   </template>
   <label>名称<input v-model.trim="form.name" required maxlength="80"></label>
   <label>端口<input type="number" min="1" max="65535" required v-model.number="form.port" :disabled="!!current"></label>
   <label v-if="profile(form.provider)?.login">登录名<input v-model.trim="form.login" required maxlength="150" :placeholder="form.provider==='langfuse'?'项目公钥 pk-lf-…':'只读账号'"></label>
   <label v-if="profile(form.provider)?.database">数据库名<input v-model.trim="form.dbname" required maxlength="63"></label>
   <label v-if="profile(form.provider)?.https&&!profile(form.provider)?.health_fixed" class="full">探测路径<input v-model.trim="form.health_path" maxlength="200" :placeholder="profile(form.provider)?.health||'例如 /healthz'" :required="!profile(form.provider)?.health"></label>
   <label v-if="current">状态<select v-model="form.enabled"><option :value="true">启用</option><option :value="false">停用</option></select></label>
  </div>
  <div v-if="profile(form.provider)?.operations.length"><h3>登记后允许的操作</h3>
   <div class="row"><span class="tag" v-for="o in profile(form.provider)?.operations" :key="o.operation">{{o.module}}.{{o.operation}} · {{o.verb}} {{o.path}}</span></div></div>
  <label class="check" v-if="form.provider==='langfuse'&&!current"><input type="checkbox" v-model="form.metrics_v1"/>自托管 v3，使用 /api/public/metrics</label>
  <label>凭据<select v-model="form.credential_id" :required="!form.fresh"><option value="">请选择</option><option v-for="k in usable" :key="k.id" :value="k.id">{{k.name}} · {{k.kind}} v{{k.version}}</option></select></label>
  <label class="check"><input type="checkbox" v-model="form.fresh" @change="form.credential_id=''"/>同时托管一个新凭据</label>
  <div class="fields" v-if="form.fresh">
   <label>所属组<select v-model="form.group"><option v-for="g in auth.user?.groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
   <label>凭据名称<input v-model.trim="form.new_name" required maxlength="72"></label>
   <label>类型<select v-model="form.new_kind"><option value="key">API 密钥</option><option value="password">密码</option><option value="token">令牌</option></select></label>
   <label>有效期（天）<input type="number" min="1" max="3650" v-model.number="form.new_days"></label>
   <label class="full">秘密值<input type="password" autocomplete="new-password" v-model="form.new_secret" required/></label>
  </div>
  <label v-if="!current">CA 证书（PEM，仅公开证书）<textarea v-model="form.ca_pem" rows="6" required placeholder="-----BEGIN CERTIFICATE-----" spellcheck="false"></textarea></label>
  <label v-else>更换 CA 证书（留空保持不变）<textarea v-model="form.ca_pem" rows="4" spellcheck="false"></textarea></label>
  <p class="notice">连接始终使用 HTTPS 或 TLS，并按该 CA 和主机名校验证书。地址使用 DNS 名称，登记后主机名和端口不能修改；更换服务请新建目标。</p>
 </div>
 <div v-else-if="show==='新增连接'" class="stack">
  <p class="notice" v-if="!targets.length">尚无目标。请先登记目标，再建立连接。</p>
  <template v-else><label>名称<input v-model="form.name" required/></label>
  <label>目标<select v-model="form.target_id" required><option value="">请选择</option><option v-for="t in targets" :key="t.id" :value="t.id" :disabled="!t.enabled">{{t.name}} · {{profile(t.provider)?.label||t.provider}} · {{t.host}}:{{t.port}}</option></select></label>
  <label>备注<input v-model="form.description"/></label></template>
 </div>
 <div class="stack" v-else-if="show==='引用管理'">
  <p v-for="ref in current?.refs" :key="ref">{{ref}}</p>
  <label>引用标识<input required placeholder="模块/资源标识" v-model="form.consumer"/></label>
  <label class="check"><input type="checkbox" v-model="form.attached"/>登记引用，取消勾选将解除引用</label>
 </div>
 <div v-else class="fields">
  <label>模型名称<input v-model="form.name" required/></label><label>模型 ID<input v-model="form.model_id" required/></label>
  <label>上下文长度<input type="number" min="1" v-model.number="form.max_context" required/></label>
  <label>最大输出<input type="number" min="1" v-model.number="form.max_output" required/></label>
  <label>输入单价<input type="number" step="any" min="0" placeholder="未知" v-model.number="form.input_price"/></label>
  <label>输出单价<input type="number" step="any" min="0" placeholder="未知" v-model.number="form.output_price"/></label>
  <label class="check"><input type="checkbox" v-model="form.enabled"/>启用</label>
 </div>
</Modal>
</template>
