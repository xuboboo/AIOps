<script setup lang="ts">
import {ref,computed,onMounted} from 'vue'
import {Plus,RefreshCw} from '@lucide/vue'
import Models from './Models.vue'
import PageHeader from '../components/platform/PageHeader.vue'
import Empty from '../components/platform/Empty.vue'
import Modal from '../components/platform/Modal.vue'
import {api,post,put,remove,stamp,safe,notify,copy,type Row} from '../api/platformV1'
const kinds=[['storage','存储服务'],['model','模型服务'],['message','消息通知'],['observability','可观测服务'],['other','其他连接']]
const kind=ref('storage'),connections=ref<Row[]>([]),targets=ref<Row[]>([]),models=ref<Row[]>([])
const show=ref(''),form=ref<Row>({}),busy=ref(false),failure=ref(false),current=ref<Row>()
const visible=computed(()=>connections.value.filter(c=>c.category===kind.value))
async function load(){failure.value=!await safe(async()=>{[connections.value,targets.value,models.value]=await Promise.all(['connections','connection-targets','models'].map(p=>api(p)))})}
function edit(title:string,row?:Row){
 show.value=title;current.value=row
 if(title==='新增连接')form.value={category:kind.value,name:'',target_id:'',description:''}
 else if(title==='引用管理')form.value={consumer:'',attached:true}
 else form.value={connection_id:row?.id,name:'',model_id:'',kind:'chat',version:0,max_context:8192,max_output:1024,input_price:null,output_price:null,enabled:true}
}
async function change(fn:()=>Promise<any>){
 busy.value=true
 await safe(async()=>{await fn();show.value='';await load()})
 busy.value=false
}
function save(){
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
<PageHeader title="连接管理" description="选择已批准的目标，按模块及用途登记引用。"><button @click="load"><RefreshCw/>刷新</button><button class="primary" @click="edit('新增连接')"><Plus/>新增连接</button></PageHeader>
<Models/>
<nav class="tabs"><button v-for="k in kinds" :key="k[0]" :class="{active:k[0]===kind}" @click="kind=k[0]">{{k[1]}}</button></nav>
<section class="card">
 <div v-if="visible.length&&!failure" class="table-wrap"><table><thead><tr><th>连接 / 目标</th><th>类型</th><th>状态</th><th>上次探测</th><th>引用</th><th>操作</th></tr></thead>
 <tbody><tr v-for="c in visible" :key="c.id"><td>{{c.name}}<small>{{c.target_name}}</small></td><td>{{c.provider}}</td>
 <td><span class="tag" :class="{ok:c.enabled}">{{c.enabled?'启用':'停用'}}</span></td>
 <td>{{c.healthy===null?'未验证':c.healthy?'成功':'失败'}}<small>{{stamp(c.tested_at)}}</small></td><td>{{c.refs.length}}</td>
 <td><button class="link" :disabled="!c.enabled||busy" @click="probe(c)">测试</button><button v-if="c.provider==='postgres'" type="button" class="link" :disabled="!c.enabled||busy" @click="status(c)">数据库状态</button><button class="link" @click="edit('引用管理',c)">引用</button>
 <button class="link" @click="copy(c.id)">复制 ID</button>
 <button class="link" v-if="kind==='model'" @click="edit('登记模型',c)">添加模型</button>
 <button class="link" @click="change(()=>put('connections/'+c.id,{enabled:!c.enabled}))">{{c.enabled?'停用':'启用'}}</button><button class="link red" @click="drop(c)">删除</button></td>
 </tr></tbody></table></div>
 <Empty v-else :error="failure" :hint="failure?'':'先由部署管理员批准目标及证书，再新建连接。'"/>
</section>
<section v-if="kind==='model'" class="card">
 <header class="block-head"><h2>模型与价格版本</h2></header>
 <div class="table-wrap" v-if="models.length"><table><thead><tr><th>模型</th><th>版本</th><th>输入 / 输出单价</th><th>生效时间</th><th></th></tr></thead>
 <tbody><tr v-for="m in models" :key="m.model_id+m.version"><td>{{m.name}}<small>{{m.model_id}}</small></td><td>v{{m.version}}</td><td>{{m.input_price??'未知'}} / {{m.output_price??'未知'}}</td><td>{{stamp(m.effective_at)}}</td>
 <td><button class="link" @click="edit('登记模型');Object.assign(form,m);delete form.effective_at">新增版本</button></td></tr></tbody></table></div>
 <Empty v-else/></section>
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
<Modal v-if="show" :title="show" @close="show=''" @submit="save" :busy="busy" :readonly="show==='新增连接'&&!targets.length">
 <div v-if="show==='新增连接'" class="stack">
  <p class="notice" v-if="!targets.length">尚无获批目标。请先在安全与审计中托管凭据，由部署方登记可信目标。</p>
  <template v-else><label>名称<input v-model="form.name" required/></label>
  <label>已批准的目标<select v-model="form.target_id" required><option value="">请选择</option><option v-for="t in targets" :key="t.id" :value="t.id" :disabled="!t.enabled">{{t.name}} · {{t.provider}}</option></select></label>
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
