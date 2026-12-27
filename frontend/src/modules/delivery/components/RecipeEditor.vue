<script setup lang="ts">
import {computed,ref} from 'vue'
import {ArrowDown,ArrowUp,Trash2,Plus} from '@lucide/vue'
import {steps,type Row} from './ui'
const {model:r,nodes}=defineProps<{model:Row,nodes:Row[]}>()
const kind=ref('validate')
const parameters=computed({get:()=>r.parameters.join(', '),set:(s:string)=>r.parameters=s.split(/[,，]/).map(k=>k.trim()).filter(Boolean)})
const paramTypes:Row={string:'文本 String',text:'多行 Text',boolean:'布尔 Boolean',choice:'选项 Choice'}
function addParam(){if(!r.params)r.params=[];r.params.push({name:'',label:'',type:'string',default:'',required:false})}
function choicesText(p:Row){return (p.choices||[]).join(', ')}
function setChoices(p:Row,s:string){p.choices=s.split(/[,，]/).map(x=>x.trim()).filter(Boolean)}
function move(i:number,n:number){r.steps.splice(i+n,0,...r.steps.splice(i,1))}
function pick(){
 const n=nodes.find(n=>n.id===r.node_id)
 if(n)r.region=n.region
}
</script>
<template>
<section class="stack">
 <div class="block-head"><h3>构建步骤</h3><span class="muted">当前仅接受单文件 Go 示例程序</span></div>
 <div class="fields">
  <label>运行环境<select v-model="r.mode" @change="r.node_id='';r.events=[]"><option value="container">容器构建</option><option value="native">指定节点原生构建</option></select></label>
  <label>构建节点<select v-model="r.node_id" :required="r.mode==='native'" @change="pick"><option v-if="r.mode==='container'" value="">由调度器匹配区域</option>
   <option v-for="n in nodes" :key="n.id" :value="n.id" :disabled="!n.online||!n.capabilities.includes(r.mode+'-package')">{{n.name}} · {{n.region}} · {{n.os}}/{{n.arch}} {{n.online?'':'离线'}}</option></select></label>
  <label>节点区域<input v-model.trim="r.region" :readonly="!!r.node_id" placeholder="填写已登记的网络区域" required></label>
  <label>构建超时（秒）<input v-model.number="r.timeout_seconds" type="number" min="5" max="600" required></label>
  <label>Go 构建包路径<input v-model.trim="r.target" placeholder="留空为仓库根目录，如 cmd/server"></label>
  <label class="full">构建标记选项（逗号分隔，首项为默认值）<input v-model.lazy="parameters" required></label>
 </div>
 <div class="notice">直接 Git 仓库使用多文件 Go 构建：源码进入隔离临时目录，不联网拉取依赖；第三方依赖仅接受随仓库提供的 vendor。单文件旧仓库仍按原白名单运行。构建记录保留步骤结果码与制品摘要，不保存编译日志。</div>
 <div class="notice">Linux / amd64 · Go 1.26.12 · 独立临时目录 · 无共享缓存。镜像步骤须有 BuildKit 能力，原生任务仅限专用节点。</div>
 <div class="block-head"><h3>选项参数</h3><small class="muted">手动构建时填写，默认值和输入都进入入队快照</small></div>
 <p class="muted">参数会在构建包中通过只读 map <code>AIOpsBuildParams[name]</code> 注入；密码等秘密不要作为普通参数保存。</p>
 <div v-for="(p,i) in (r.params||[])" :key="i" class="param">
  <div class="fields">
   <label>参数名<input v-model.trim="p.name" required maxlength="32" pattern="[A-Za-z_][A-Za-z0-9_]*" placeholder="version"></label>
   <label>显示名<input v-model.trim="p.label" maxlength="80" placeholder="发布版本"></label>
   <label>类型<select v-model="p.type" @change="p.choices=[];p.default=''"><option v-for="(v,k) in paramTypes" :value="k">{{v}}</option></select></label>
   <label v-if="p.type==='choice'">可选值（逗号分隔）<input :value="choicesText(p)" @input="setChoices(p,($event.target as HTMLInputElement).value)" required></label>
   <label>默认值
    <select v-if="p.type==='boolean'" v-model="p.default"><option value="">false</option><option value="true">true</option></select>
    <select v-else-if="p.type==='choice'" v-model="p.default"><option value="">首个选项</option><option v-for="v in p.choices" :value="v">{{v}}</option></select>
    <textarea v-else-if="p.type==='text'" v-model="p.default" rows="2"></textarea>
    <input v-else v-model="p.default">
   </label>
   <label class="full">参数说明<input v-model.trim="p.help" maxlength="240"></label>
   <label class="inline"><input type="checkbox" v-model="p.required">必填（文本 / 多行）</label>
   <button type="button" class="link" @click="r.params.splice(i,1)"><Trash2/>移除参数</button>
  </div>
 </div>
 <div class="row"><button type="button" @click="addParam"><Plus/>添加选项参数</button></div>
 <div class="step-row" v-for="(s,i) in r.steps" :key="i">
  <b>{{Number(i)+1}}</b><span>{{steps[s.kind]}}</span>
  <input v-if="s.kind==='wait'" type="number" min="1" max="60" required v-model.number="s.seconds" aria-label="等待秒数">
  <input v-else-if="s.kind==='test'" v-model="s.expected" placeholder="在二进制中查找标记（可选）" aria-label="标记">
  <span v-else class="spacer"/>
  <button type="button" class="icon" :disabled="Number(i)<=1" @click="move(Number(i),-1)" aria-label="上移"><ArrowUp/></button>
  <button type="button" class="icon" :disabled="!i||Number(i)===r.steps.length-1" @click="move(Number(i),1)" aria-label="下移"><ArrowDown/></button>
  <button type="button" class="icon" :disabled="!i" @click="r.steps.splice(i,1)" aria-label="移除步骤"><Trash2/></button>
 </div>
 <div class="row"><select v-model="kind" aria-label="步骤类型"><option v-for="k in Object.keys(steps).filter(x=>x!=='pull')" :value="k">{{steps[k]}}</option></select>
  <button type="button" @click="r.steps.push(kind==='wait'?{kind,seconds:5}:{kind})"><Plus/>添加步骤</button></div>
 <h3>触发条件</h3><div class="row"><label class="inline"><input type="checkbox" v-model="r.manual">允许手动构建</label>
 <template><label v-for="e in ['push','tag']" class="inline"><input type="checkbox" :value="e" v-model="r.events">Webhook · {{e}}</label></template></div>
 <div class="fields">
 <label v-if="r.events.length">匹配分支或标签<input v-model.trim="r.ref" placeholder="留空按默认规则"></label>
 <label v-if="r.events.length">变更文件<select v-model="r.path"><option value="">所有文件</option><option>main.go</option><option>README.md</option></select></label>
 <label>定时间隔（分钟，0 表示关闭）<input type="number" v-model.number="r.interval_minutes" min="0" max="1440" required></label>
 <label class="inline"><input type="checkbox" v-model="r.skip_unchanged">定时构建跳过无变化提交</label>
 </div>
 <p class="muted">保存新版本将撤销旧的自动触发授权。请在“触发授权”中单独启用。</p>
</section>
</template>
<style scoped>
.step-row{display:flex;align-items:center;gap:8px;border-bottom:1px solid var(--line);padding:0 0 8px}
.step-row b{color:var(--accent);width:24px}.step-row span{flex-shrink:0}.step-row input{width:auto;flex:1;min-width:50px}
.param{border:1px solid var(--line);border-radius:8px;padding:10px}
</style>
