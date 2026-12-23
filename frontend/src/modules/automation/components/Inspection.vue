<script setup lang="ts">
import {computed,ref} from 'vue'
import {api,base,safe,short,stamp,type Row} from '../../../api/platformV1'
const props=defineProps<{job:Row, canRepeat:boolean}>()
defineEmits(['repeat','compare'])
const risk=ref(''),check=ref(''),target=ref(''),delta=ref('')
const levels:Row={normal:'正常',warning:'警告',critical:'严重',unverified:'未核实'}
const changes:Row={baseline:'无可比结果',stable:'保持正常',new:'新增异常',persistent:'持续异常',recovered:'已恢复',unverified:'未核实'}
const checks:Row={space:'系统盘使用率',health:'健康响应',uptime:'运行时长'}
const targets=computed(()=>[...new Set<string>(props.job.steps.map((s:Row)=>s.server_id))])
function matches(s:Row){
 return (!risk.value||risk.value===s.assessment)&&(!check.value||check.value===s.check_name)&&(!target.value||target.value===s.server_id)&&(!delta.value||delta.value===s.change)
}
const filtered=computed(()=>props.job.steps.filter(matches))
async function download(){
 await safe(async()=>{
  const report=await api(base('automation')+'jobs/'+props.job.id)
  const rows=report.steps.filter(matches).map((s:Row)=>[s.server_id,checks[s.check_name],s.state,s.value,s.unit,levels[s.assessment],s.previous_value,changes[s.change],s.code])
  const cells=[['主机 ID','检查项','执行状态','读数','单位','风险','上次读数','变化','错误码'],...rows]
  const text=cells.map(r=>r.map((cell:unknown)=>'"'+String(cell??'').replace(/^[=+@-]/,"'$&").replaceAll('"','""')+'"').join(',')).join('\r\n')
  const a=document.createElement('a')
  a.href=URL.createObjectURL(new Blob(['\ufeff'+text],{type:'text/csv;charset=utf-8'}))
  a.download='inspection-'+report.id+'.csv'
  a.click()
  setTimeout(()=>URL.revokeObjectURL(a.href),1000)
 })
}
</script>
<template>
<section class="stack">
 <div class="block-head"><h2>资源检查结果</h2><button type="button" :disabled="!filtered.length" @click="download">导出筛选结果</button></div>
 <small>系统盘使用率 ≥ 80% 警告，≥ 90% 严重。运行不足 5 分钟提示近期重启。未取得有效读数的项目不判断为正常。</small>
 <button class="link" type="button" v-if="job.baseline" @click="$emit('compare',job.baseline.id)">上次作业 · V{{job.baseline.version}} · {{stamp(job.baseline.ended_at)}}</button>
 <small v-else>最近 20 次同用途作业中暂无可见的对比记录。</small>
 <div class="toolbar">
  <select v-model="target" aria-label="主机"><option value="">全部主机</option><option v-for="id in targets" :key="id" :value="id">{{short(id)}}</option></select>
  <select v-model="check" aria-label="检查项"><option value="">全部检查项</option><option v-for="(label,k) in checks" :key="k" :value="k">{{label}}</option></select>
  <select v-model="risk" aria-label="检查风险"><option value="">全部风险</option><option v-for="(label,k) in levels" :key="k" :value="k">{{label}}</option></select>
  <select v-model="delta" aria-label="结果变化"><option value="">全部变化</option><option v-for="(label,k) in changes" :key="k" :value="k">{{label}}</option></select>
 </div>
 <div class="table-wrap"><table>
 <thead><tr><th>主机</th><th>检查项</th><th>上次</th><th>本次</th><th>风险</th><th>变化</th><th v-if="canRepeat">操作</th></tr></thead>
 <tbody><tr v-for="s in filtered" :key="s.server_id+s.step">
 <td :title="s.server_id">{{short(s.server_id)}}</td><td>{{checks[s.check_name]}}</td><td>{{s.previous_value??'—'}}</td><td>{{s.value??'—'}} {{s.unit}}</td>
 <td><span :class="['tag',{ok:s.assessment==='normal',bad:['critical','warning'].includes(s.assessment)}]">{{levels[s.assessment]}}</span></td>
 <td>{{changes[s.change]}}</td>
 <td v-if="canRepeat"><button class="link" type="button" @click="$emit('repeat',s.server_id)">复查该主机</button></td>
 </tr></tbody></table></div>
 <p v-if="!filtered.length">没有符合条件的记录。</p>
</section>
</template>
