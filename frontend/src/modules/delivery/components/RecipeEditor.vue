<script setup lang="ts">
import {computed,ref} from 'vue'
import {ArrowDown,ArrowUp,Trash2,Plus} from '@lucide/vue'
import {steps,type Row} from './ui'
const {model:r,nodes}=defineProps<{model:Row,nodes:Row[]}>()
const kind=ref('validate')
const parameters=computed({get:()=>r.parameters.join(', '),set:(s:string)=>r.parameters=s.split(/[,，]/).map(k=>k.trim()).filter(Boolean)})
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
  <label class="full">构建标记选项（逗号分隔，首项为默认值）<input v-model.lazy="parameters" required></label>
 </div>
 <div class="notice">仓库根目录只允许一个 main.go（package main 加一条 println 语句，不超过 180 字节）和可选的 README.md，其他文件和外部依赖会被拒绝。构建记录只保留制品摘要和各步骤结果码，不保存编译日志；“测试”步骤只在产物中查找标记。</div>
 <div class="notice">Linux / amd64 · Go 1.26.12 · 独立临时目录 · 无共享缓存。镜像步骤须有 BuildKit 能力，原生任务仅限专用节点。</div>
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
 <template v-if="r.mode==='container'"><label v-for="e in ['push','tag']" class="inline"><input type="checkbox" :value="e" v-model="r.events">Webhook · {{e}}</label></template></div>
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
</style>
