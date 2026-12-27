<script setup lang="ts">
import {ref,computed,onMounted} from 'vue'
import {useRoute} from 'vue-router'
import {Plus,RefreshCw,Search,Upload,Download,Copy,History} from '@lucide/vue'
import {selectResource} from '../../operations'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Modal from '../../../components/platform/Modal.vue'
import Empty from '../../../components/platform/Empty.vue'
import Pager from '../../../components/platform/Pager.vue'
import CheckList from '../../../components/platform/CheckList.vue'
import {api,all,auth,base,can,createGroups,copy,query,post,put,remove,saveFile,safe,sync,stamp,short,type Row} from '../../../api/platformV1'
const props=defineProps<{page:string}>()
const route=useRoute()
const root=base('asset')
const keys:Record<string,string>={inventory:'server',business:'business',collections:'collection',accounts:'account',environments:'environment'}
const titles:Record<string,string>={inventory:'资产台账',business:'业务系统',collections:'资源集合',accounts:'账号关联',environments:'环境'}
const kindLabels:Record<string,string>={server:'服务器',database:'数据库',middleware:'中间件',application:'应用',business:'业务系统',collection:'集合',account:'账号关联',environment:'环境'}
const kinds=['server','database','middleware','application']
const stateLabel:Record<string,string>={active:'在用',maintenance:'维护中',retired:'已下线',disabled:'停用'}
const url:Record<string,string>={inventory:'resources',business:'businesses',collections:'collections',accounts:'accounts',environments:'environments'}
const kind=ref(keys[props.page]),q=ref(''),env=ref(''),filterKind=ref(''),state=ref('')
const seq=ref<Row[]>([]),assets=ref<Row[]>([]),credentials=ref<Row[]>([]),environments=ref<Row[]>([]),builtin=ref<string[]>([]),counts=ref<Row>({})
const form=ref<Row>({}),view=ref(''),history=ref<Row[]>([]),preview=ref<Row[]>([])
const pageNo=ref(1),total=ref(0),failed=ref(false),busy=ref(false),loading=ref(false),detail=ref<Row>(),result=ref<Row>()
const purposeLabels:Record<string,string>={observability:'监控',automation:'自动化运维',delivery:'持续交付',bastion:'人工访问'}
const hasBastionAccess=computed(()=>!!auth.user?.admin||auth.access.some((a:Row)=>String(a.permission).startsWith('bastion.')))
const attestedModules=['automation','bastion','delivery']
const attestation=ref<Row>(),attestForm=ref<Row>()
const createKinds=computed(()=> (props.page==='inventory'?kinds:[keys[props.page]]).filter(k=>can('asset.'+k+'.create')))
const groups=computed(()=>createGroups('asset.'+kind.value+'.create'))
const name=(id:string)=>auth.user?.groups.find(g=>g.id===id)?.name||short(id)
const environment=(id:string)=>environments.value.find(e=>e.id===id)?.name||id
const current=computed(()=>assets.value.filter(v=>!form.value.environment||v.data.environment===form.value.environment))
const options=computed(()=>current.value.map(v=>({id:v.id,name:v.name,sub:kindLabels[v.kind]+' · '+v.data.address})))
const permitted=(v:Row,action:string)=>can('asset.'+v.kind+'.'+action,v.id)
const hasDetails=computed(()=>['详情','变更历史','导入结果','主机证明'].includes(view.value))
const sample='name,address,network,port,environment,subtype,region,tags\nweb-01,192.0.2.10,lab,22,测试,Linux,本地,web|linux\n'
async function load(p=1){
 loading.value=true;pageNo.value=p
 failed.value=!await safe(async()=>{
  const e=await api(root+'environments')
  builtin.value=e.builtins;environments.value=e.items
  if(props.page==='environments'){seq.value=e.items;total.value=e.items.length;return}
  const res=await api(root+url[props.page]+'?'+query({q:q.value,kind:filterKind.value,environment:env.value,state:state.value,page:p,page_size:15}))
  seq.value=res.items;total.value=res.total
  if(props.page==='collections')counts.value=await api(root+'collections/system')
 })
 loading.value=false
}
function switchKind(){
 form.value.group_id=groups.value[0]?.id
 form.value.subtype=({server:'Linux',database:'PostgreSQL',middleware:'Redis',application:'Web'} as Row)[kind.value]
 form.value.port=({server:22,database:5432,middleware:6379,application:443} as Row)[kind.value]
}
async function edit(v?:Row){
 kind.value=v?.kind||createKinds.value[0]||keys[props.page]
 form.value={kind:kind.value,name:'',environment:builtin.value[1],network:'default',state:'active',members:[],mode:'static',filter:{},dependencies:[],aliases:[],entries:[],purposes:[],tags:[],group_id:groups.value[0]?.id}
 if(v){
  const data=JSON.parse(JSON.stringify(v))
  form.value={...data.data,id:v.id,name:v.name,group_id:v.group_id,revision:v.revision,state:v.state}
  form.value.dependencies=(v.data.dependencies||[]).map(({id,from,relation,status}:Row)=>({id,from,relation,status}))
  for(const k of ['aliases','entries','tags'])form.value[k+'Text']=(v.data[k]||[]).join(k==='entries'?'\n':'，')
 }else switchKind()
 await safe(async()=>{
  if(props.page!=='environments')assets.value=await all(root+'resources')
  if(props.page==='accounts')credentials.value=await api('credentials')
  preview.value=[];view.value=v?'编辑记录':'新增'+titles[props.page]
 })
}
function split(s?:string){return (s||'').split(/[，,\n]/).map(v=>v.trim()).filter(Boolean)}
function payload(){
 const f=form.value;const common={name:f.name,group_id:f.group_id,state:f.state,revision:f.revision}
 switch(props.page){
 case 'accounts':return {username:f.name,group_id:f.group_id,resource_id:f.resource_id,reference:'vault:'+f.credential,purposes:f.purposes}
 case 'business':return {...common,environment:f.environment,entries:split(f.entriesText),aliases:split(f.aliasesText),description:f.description,owner:f.owner,operator:f.operator,importance:f.importance,dependencies:f.dependencies}
 case 'collections':return {...common,mode:f.mode,filter:f.filter,members:f.members}
 case 'environments':return {name:f.name,group_id:f.group_id}
 default:return {...common,address:f.address,port:f.port,network:f.network,subtype:f.subtype,environment:f.environment,region:f.region,os:f.os,owner:f.owner,tags:split(f.tagsText),server_id:f.server_id||'',test:f.test||false,note:f.note}
 }
}
async function save(){
 if(view.value==='主机证明')return
 busy.value=true
 await safe(async()=>{
  if(view.value==='批量导入'){
    result.value=await post(root+'servers/import',form.value);view.value='导入结果'
  }else{
    const path=props.page==='inventory'?kind.value+'s':url[props.page]
    if(form.value.id)await put(root+path+'/'+form.value.id,payload())
    else await post(root+path,payload())
    view.value=''
  }
  await sync();await load()
 },'已保存')
 busy.value=false
}
async function drop(v:Row){
 if(confirm('确认移除「'+v.name+'」？有引用时不会删除。'))await safe(async()=>{await remove(root+(v.kind==='account'?'accounts':'resources')+'/'+v.id);await sync();await load()},'已移除')
}
function exportCsv(){safe(async()=>{const v=await api(root+'servers/export?'+query({q:q.value,environment:env.value,state:state.value}));saveFile('servers.csv','\ufeff'+v.csv,'text/csv;charset=utf-8')})}
function showHistory(v:Row){safe(async()=>{history.value=await all(root+'resources/'+v.id+'/history');view.value='变更历史'})}
function show(v:Row){detail.value=v;view.value='详情'}
// A host attestation is read from the account; address, port and region come from the server record.
async function attestations(v:Row){view.value='主机证明';detail.value=v;attestForm.value=undefined;attestation.value=undefined;await safe(async()=>{attestation.value=await api(root+'accounts/'+v.id+'/attestations')})}
function recorded(module:string){const x=attestation.value?.items.find((i:Row)=>i.module===module);return {found:!!x,row:x,label:!x?'未登记':!x.enabled?'已停用':x.credential_rotated?'签名凭据已轮换，请重新登记':x.executor_disabled?'执行服务未启用':x.valid?'有效':'已过期'}}
async function vouch(module:string,disable=false){
 const id=detail.value?.id
 if(!id)return
 busy.value=true
 await safe(async()=>{
  const path=root+'accounts/'+id+'/attestations/'+module
  if(disable)await remove(path)
  else await post(path,{host_key:attestForm.value?.host_key,principal:attestForm.value?.principal,days:attestForm.value?.days})
  attestForm.value=undefined
  attestation.value=await api(root+'accounts/'+id+'/attestations')
 },disable?'主机证明已停用':'主机证明已登记')
 busy.value=false
}
function previewCollection(){safe(async()=>{const f=form.value;const res=await post(root+'collections/preview',{filter:f.mode==='dynamic'?f.filter:{},members:f.mode==='static'?f.members:[]});preview.value=res.items})}
function upload(e:Event){const file=(e.target as HTMLInputElement).files?.[0];if(file)file.text().then(v=>form.value.csv=v)}
onMounted(async()=>{await load();if(route.query.id&&props.page==='inventory')safe(async()=>show(await api(root+'resources/'+route.query.id)))})
</script>
<template>
<PageHeader :title="titles[page]" :description="page==='inventory'?'每个资源只登记一次，按组共享。':page==='business'?'按环境维护业务入口、部署位置和依赖关系。':page==='collections'?'静态集合固定成员，动态集合按当前条件匹配。':page==='accounts'?'关联目标账号及用途，密码和密钥由平台托管。':'环境独立于资源类型。'">
 <button @click="load(pageNo)" :disabled="loading"><RefreshCw/>刷新</button>
 <router-link v-if="page==='inventory'&&hasBastionAccess" class="link" :to="{path:'/asset/bastion',query:{tab:'access'}}">运维访问</router-link>
 <template v-if="page==='inventory'">
  <button @click="exportCsv" v-if="can('asset.server.read')"><Download/>导出</button>
  <button v-if="can('asset.server.create')" @click="kind='server';form={group_id:createGroups('asset.server.create')[0]?.id,csv:''};view='批量导入'"><Upload/>导入</button>
 </template>
 <button v-if="createKinds.length" class="primary" @click="edit()"><Plus/>{{page==='inventory'?'登记资产':'新增'}}</button>
</PageHeader>
<section v-if="page==='environments'||page==='collections'" class="card pad stack" style="margin-bottom:18px">
 <h2>{{page==='environments'?'内置环境':'系统自动集合'}}</h2>
 <div v-if="page==='environments'" class="row"><span class="tag blue" v-for="t in builtin" :key="t">{{t}}</span></div>
 <div class="row" v-else><span v-for="(count,key) in counts" :key="key" class="tag blue">{{environment(String(key).split('/')[0])}} · {{kindLabels[String(key).split('/')[1]]}}　{{count}}</span><small v-if="!Object.keys(counts).length">还没有可见资源</small></div>
</section>
<section class="card">
 <form v-if="page!=='environments'" class="toolbar" @submit.prevent="load()">
  <div class="input-wrap"><Search/><input v-model="q" :placeholder="page==='inventory'?'名称、地址或标签':'按名称查找'"/></div>
  <select v-if="page==='inventory'" v-model="filterKind"><option value="">全部类型</option><option v-for="k in kinds" :key="k" :value="k">{{kindLabels[k]}}</option></select>
  <select v-if="page==='inventory'||page==='business'" v-model="env"><option value="">全部环境</option><option v-for="e in builtin" :key="e">{{e}}</option><option v-for="e in environments" :key="e.id" :value="e.id">{{e.name}}</option></select>
  <select v-model="state"><option value="">全部状态</option><option v-for="(label,id) in stateLabel" :key="id" :value="id">{{label}}</option></select>
  <button>查询</button>
 </form>
 <Empty v-if="failed" error/>
 <div v-else-if="seq.length" class="table-wrap"><table>
 <thead><tr><th>名称 / 标识</th><th v-if="page==='inventory'">类型</th><th v-if="page!=='environments'">{{page==='inventory'?'管理地址':page==='business'?'入口':page==='accounts'?'用途':'可见成员'}}</th><th v-if="page==='inventory'||page==='business'">环境</th><th>归属组</th><th>状态</th><th>更新于</th><th>操作</th></tr></thead>
 <tbody><tr v-for="v in seq" :key="v.id"><td><button class="link" @click="show(v)">{{v.name}}</button><small>{{short(v.id)}} <button class="icon" aria-label="复制资源 ID" @click="copy(v.id)"><Copy style="width:13px"/></button></small></td>
 <td v-if="page==='inventory'">{{kindLabels[v.kind]}} · {{v.data.subtype}}</td>
 <td v-if="page!=='environments'">{{page==='inventory'?v.data.address+':'+v.data.port:page==='business'?v.data.entries?.[0]||'未登记':page==='accounts'?v.data.purposes.join('、'):v.data.members.length}}</td>
 <td v-if="page==='inventory'||page==='business'">{{environment(v.data.environment)}}</td><td>{{name(v.group_id)}}</td>
 <td><span class="tag" :class="{ok:v.state==='active'}">{{stateLabel[v.state]}}</span></td><td>{{stamp(v.updated_at)}}</td>
 <td><button v-if="permitted(v,'update')&&!['accounts','environments'].includes(page)" class="link" @click="edit(v)">编辑</button>
 <button v-if="page==='inventory'" class="link" @click="showHistory(v)">历史</button>
 <button v-if="auth.user?.admin" class="link" @click="selectResource(v)">授权</button>
 <router-link v-if="page==='inventory'&&v.kind==='server'&&hasBastionAccess" class="link" :to="{path:'/asset/bastion',query:{tab:'access',server:v.id}}">运维访问</router-link>
 <button v-if="page==='accounts'" class="link" @click="attestations(v)">主机证明</button>
 <button v-if="permitted(v,'delete')" class="link red" @click="drop(v)">移除</button><button v-else-if="page!=='inventory'" class="link" @click="show(v)">详情</button></td></tr></tbody>
 </table></div>
 <Empty v-else :title="loading?'正在读取…':page==='environments'?'没有自定义环境':'暂无可见记录'"/>
 <Pager v-if="page!=='environments'" :total="total" :page="pageNo" :size="15" @change="load"/>
</section>
<Modal v-if="view" :title="view" :busy="busy" @close="view=''" @submit="save" :wide="page==='business'||page==='inventory'" :readonly="hasDetails">
 <div v-if="view==='批量导入'" class="stack">
  <div class="row"><button type="button" @click="saveFile('servers.csv','\ufeff'+sample,'text/csv')">下载模板</button><small>UTF-8 CSV，每次最多 100 条</small></div>
  <label>归属组<select required v-model="form.group_id"><option v-for="g in groups" :value="g.id" :key="g.id">{{g.name}}</option></select></label>
  <input type="file" accept=".csv" @change="upload"/><textarea required v-model="form.csv" :placeholder="sample" rows="6"/>
 </div>
 <p v-else-if="view==='导入结果'">已新增 {{result?.created}} 条。重复行号 {{result?.duplicates?.join('、')||'无'}}。</p>
 <div v-else-if="view==='变更历史'" class="stack"><div v-for="v in history" :key="v.revision"><b>v{{v.revision}}　{{v.name}}</b> · {{stamp(v.updated_at)}}<p class="muted">{{v.data.address}}:{{v.data.port}} · {{environment(v.data.environment)}} · {{stateLabel[v.state]}} · {{v.data.tags?.join('、')}}</p></div></div>
 <div v-else-if="view==='详情'&&detail" class="stack">
  <h2>{{detail.name}} <span class="tag blue">v{{detail.revision}}</span></h2><small class="mono">{{detail.id}}</small>
  <p v-if="detail.kind==='server'&&hasBastionAccess"><router-link :to="{path:'/asset/bastion',query:{tab:'access',server:detail.id}}" @click="view=''">前往运维访问 ↗</router-link></p>
  <div class="fields"><p>归属组　{{name(detail.group_id)}}</p><p>状态　{{stateLabel[detail.state]}}</p></div>
  <template v-if="detail.kind==='business'"><p>入口　{{detail.data.entries.join('、')||'未登记'}}</p><p>别名　{{detail.data.aliases.join('、')||'—'}}</p>
   <h3>已登记依赖</h3><div class="row" v-for="d in detail.data.dependencies" :key="d.id"><span>{{detail.data.dependencies.find((x:Row)=>x.id===d.from)?.name||detail.name}}</span><small>{{d.relation}} → </small><router-link :to="'/asset/inventory?id='+d.id">{{d.name}}</router-link><span class="tag">{{d.status==='confirmed'?'已确认':'待核实'}}</span></div>
  </template>
  <div v-else-if="detail.kind==='collection'" class="stack"><p>可见成员 {{detail.data.members.length}}</p><router-link v-for="id in detail.data.members" :key="id" :to="'/asset/inventory?id='+id">{{id}}</router-link></div>
  <div v-else class="fields"><p v-for="[k,v] in Object.entries(detail.data).filter(([,v])=>!!v)" :key="k" style="overflow-wrap:anywhere"><small>{{({address:'地址',environment:'环境',subtype:'类型',owner:'负责人',tags:'标签',region:'区域',network:'网络域',port:'端口',os:'系统',test:'隔离测试',note:'备注',resource_id:'关联资源',purposes:'用途',server_id:'服务器'} as Row)[k]||k}}</small>　{{Array.isArray(v)?v.join('、'):v}}</p></div>
 </div>
 <div v-else-if="view==='主机证明'&&detail" class="stack">
  <div class="fields"><p>服务器　{{attestation?.server.name}}</p><p>管理地址　{{attestation?.server.address}}:{{attestation?.server.port}} · {{attestation?.server.region||'未设置区域'}}</p></div>
  <p class="warning" v-if="attestation&&!attestation.eligible">{{attestation.reason}}</p>
  <p class="notice">只登记你在目标机上核对过的 ED25519 主机公钥指纹（<span class="mono">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</span>）。该账号在目标机上必须保持强制命令限制，平台无法远程核实这一点。</p>
  <div class="table-wrap" v-if="attestation"><table><thead><tr><th>用途</th><th>状态</th><th>主体 / 指纹</th><th>操作</th></tr></thead><tbody>
   <tr v-for="m in attestedModules.filter(x=>detail?.data.purposes.includes(x))" :key="m">
    <td>{{purposeLabels[m]}}</td>
    <td><span class="tag" :class="{ok:recorded(m).row?.valid}">{{recorded(m).label}}</span><small v-if="recorded(m).found">有效至 {{stamp(recorded(m).row.expires_at)}}</small></td>
    <td><small>{{recorded(m).row?.principal||'—'}}</small><small class="mono">{{recorded(m).row?.host_key||'—'}}</small></td>
    <td><template v-if="can('asset.account.create',detail.group_id)&&attestation?.eligible">
     <button class="link" @click="attestForm={module:m,host_key:'',principal:recorded(m).row?.principal||'',days:30}">{{recorded(m).found?'续期':'登记'}}</button>
     <button v-if="recorded(m).found&&recorded(m).row?.enabled" class="link red" :disabled="busy" @click="vouch(m,true)">停用</button></template><small v-else>需要该组的账号新建权限</small></td></tr>
  </tbody></table></div>
  <div class="fields full" v-if="attestForm">
   <label class="full">主机公钥指纹<input v-model.trim="attestForm.host_key" maxlength="100" placeholder="SHA256:…"></label>
   <label>证书主体<input v-model.trim="attestForm.principal" maxlength="96" placeholder="目标机上该账号的 principal"></label>
   <label>有效期（天，不超过签名凭据）<input type="number" min="1" max="365" v-model.number="attestForm.days"></label>
   <div class="full"><button type="button" class="primary" :disabled="busy||attestForm.host_key.length<50||!attestForm.principal" @click="vouch(attestForm.module)">确认已核对并登记</button></div>
  </div>
 </div>
 <div v-else class="fields">
  <label v-if="page==='inventory'">类型<select v-model="kind" :disabled="!!form.id" @change="switchKind"><option v-for="k in form.id?[kind]:createKinds" :key="k" :value="k">{{kindLabels[k]}}</option></select></label>
  <label>{{page==='accounts'?'目标账号':'名称'}}<input required maxlength="120" v-model="form.name"/></label>
  <label>归属组<select v-model="form.group_id" required :disabled="!!form.id"><option v-for="g in form.id?auth.user?.groups:groups" :key="g.id" :value="g.id">{{g.name}}</option></select></label>
  <label v-if="page==='inventory'||page==='business'">环境<select v-model="form.environment" :disabled="page==='business'&&!!form.id" required><option v-for="t in builtin" :key="t">{{t}}</option><option v-for="t in environments" :key="t.id" :value="t.id">{{t.name}}</option></select></label>
  <template v-if="page==='inventory'">
   <label>网络域<input required v-model="form.network" placeholder="例如 office-vpc"/></label>
   <label>子类型<input required v-model="form.subtype" placeholder="Linux、PostgreSQL 等"/></label>
   <label>地址<input required v-model="form.address" placeholder="主机名或 IP"/></label>
   <label>端口<input type="number" min="1" max="65535" v-model.number="form.port" required/></label>
   <label v-if="kind!=='server'">关联主机<select v-model="form.server_id" @change="form.address=assets.find(a=>a.id===form.server_id)?.data.address||form.address"><option value="">无</option><option v-for="a in current.filter(a=>a.kind==='server')" :key="a.id" :value="a.id">{{a.name}}</option></select></label>
   <label>区域<input v-model="form.region"/></label><label>操作系统<input v-model="form.os"/></label>
   <label>标签<input v-model="form.tagsText" placeholder="用逗号分隔"/></label>
   <label>负责人<input v-model="form.owner"/></label>
   <label>生命周期<select v-model="form.state"><option value="active">在用</option><option value="maintenance">维护中</option><option value="retired">已下线</option></select></label>
   <label class="check"><input type="checkbox" v-model="form.test"/>隔离测试资源</label><label class="full">备注<input v-model="form.note"/></label>
  </template>
  <template v-if="page==='business'">
   <label>业务别名<input v-model="form.aliasesText" placeholder="逗号分隔"/></label><label>重要等级<input v-model="form.importance"/></label>
   <label>业务负责人<input v-model="form.owner"/></label><label>运维负责人<input v-model="form.operator"/></label>
   <label>业务入口（每行一个）<textarea placeholder="https://mall.example.com/" v-model="form.entriesText"/></label>
   <label>状态<select v-model="form.state"><option value="active">在用</option><option value="disabled">停用</option></select></label>
   <div class="full"><button type="button" @click="form.dependencies.push({id:'',from:'',relation:'依赖',status:'pending'})"><Plus/>新增关系</button></div>
   <div class="row full" v-for="(d,i) in form.dependencies" :key="i">
    <select v-model="d.from" style="width:25%"><option value="">业务入口</option><option v-for="a in current" :key="a.id" :value="a.id">{{a.name}}</option></select>
    <select v-model="d.relation" style="width:18%"><option v-for="k in ['入口','部署于','依赖','转发至','运行于','代理至']" :key="k">{{k}}</option></select>
    <select required v-model="d.id" style="width:25%"><option value="">资源</option><option v-for="a in current" :key="a.id" :value="a.id">{{a.name}}</option></select>
    <select v-model="d.status" style="width:16%"><option value="pending">待确认</option><option value="confirmed">已确认</option><option value="expired">已过期</option></select>
    <button type="button" class="link red" @click="form.dependencies.splice(i,1)">移除</button>
   </div>
  </template>
  <template v-if="page==='collections'">
   <label>集合类型<select v-model="form.mode"><option value="static">静态集合</option><option value="dynamic">动态集合</option></select></label>
   <label>状态<select v-model="form.state"><option value="active">启用</option><option value="disabled">停用</option></select></label>
   <CheckList v-if="form.mode==='static'" class="full" v-model="form.members" :items="assets.map(v=>({id:v.id,name:v.name,sub:v.data.address}))" title="选择成员"/>
   <template v-else><label>资源类型<select v-model="form.filter.kind"><option value="">不限</option><option v-for="k in kinds" :key="k" :value="k">{{kindLabels[k]}}</option></select></label>
   <label>环境<select v-model="form.filter.environment"><option value="">不限</option><option v-for="k in builtin" :key="k">{{k}}</option></select></label>
   <label>标签<input v-model="form.filter.tag"/></label><label>区域<input v-model="form.filter.region"/></label></template>
   <div class="full"><button type="button" @click="previewCollection">预览匹配</button><p class="muted">{{preview.map(v=>v.name).join('、')}}</p></div>
  </template>
  <template v-if="page==='accounts'">
   <label>目标资产<select v-model="form.resource_id" required><option v-for="a in assets.filter(v=>v.group_id===form.group_id)" :key="a.id" :value="a.id">{{a.name}}</option></select></label>
   <label>凭据引用<select v-model="form.credential" required><option v-for="c in credentials.filter(v=>v.group_id===form.group_id&&!v.revoked_at)" :key="c.id" :value="c.id">{{c.name}}</option></select></label>
   <CheckList v-model="form.purposes" class="full" title="用途" :items="[{id:'observability',name:'监控'},{id:'automation',name:'自动化'},{id:'delivery',name:'交付'},{id:'bastion',name:'人工访问'}]"/>
  </template>
 </div>
</Modal>
</template>
