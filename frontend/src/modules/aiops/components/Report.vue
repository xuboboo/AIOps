<script setup lang="ts">
import {ref,computed} from 'vue'
import Reading from './Reading.vue'
import Ask from '../../../platform/Ask.vue'
import {useRouter} from 'vue-router'
import {phases,states,categories} from './taskLabels'
import {ExternalLink,ThumbsUp,ThumbsDown,History,Search,FileText} from '@lucide/vue'
import {auth,api,base,put,can,safe,stamp,short,type Row} from '../../../api/platformV1'
const props=defineProps<{run:Row}>()
const emit=defineEmits(['again'])
const router=useRouter()
const comment=ref(''),type=ref('missing'),status=ref<boolean>()
const labels:Row={metric:'指标',alert:'故障轮次',document:'操作知识',build:'构建记录',job:'作业报告'}
const result:Row={insufficient:'证据不足',baseline:'本地规则分析',degraded:'已降级'}
const ordered=computed(()=>props.run.evidence.filter((e:Row)=>e.kind!=='document').sort((a:Row,b:Row)=>a.occurred_at.localeCompare(b.occurred_at)))
const references=computed(()=>props.run.evidence.filter((e:Row)=>e.kind==='document'))
const round=(v?:number)=>v==null?'—':Number(v.toFixed(3))
const voted=ref(!!props.run.feedback.length)
async function submit(){
 const ok=await safe(async()=>{await put(base('aiops')+'runs/'+props.run.id+'/feedback',{helpful:status.value,category:status.value?'helpful':type.value,suggestion:comment.value})},'反馈已记录，不会自动成为根因标签')
 if(ok)voted.value=true
}
function jump(v:Row){
 if(v.kind==='build')router.push({path:'/delivery/builds',query:{id:v.source_ref}})
 if(v.kind==='job')router.push({path:'/automation/jobs',query:{id:v.source_ref}})
 if(v.kind==='document')router.push({path:'/knowledge/home',query:{library:v.library_id,doc:v.source_ref,version:v.version,line:v.line}})
 if(v.kind==='alert')router.push({path:'/alert/history',query:{id:v.incident_id,episode:v.episode_id}})
 if(v.kind==='metric')router.push({path:'/observability/infrastructure',query:{monitor:v.source_ref,metric:v.metric,until:props.run.analysis_cutoff,from:props.run.window_start}})
}
</script>
<template>
<section class="card pad stack report">
 <div class="block-head"><h2>{{run.scope.intent}}{{run.scope.environment?'调查 · '+run.scope.environment:''}}</h2><span class="tag">{{result[run.status]}}</span></div>
 <small v-if="run.source==='job'||run.source==='build'">记录编号 {{short(run.scope.build_id||run.scope.job_id)}} · 截止 {{stamp(run.analysis_cutoff)}}</small>
 <small v-else>窗口 {{stamp(run.window_start)}} 至 {{stamp(run.analysis_cutoff)}} · 对比前 {{run.scope.minutes}} 分钟</small>
 <p v-if="run.candidates.length" class="lead">优先核对 {{run.candidates[0].alias}} 的 {{run.candidates[0].cause}}。{{run.candidates[0].check}}。</p>
 <p v-else-if="run.source==='job'&&ordered[0]?.state==='succeeded'" class="notice">本次作业成功，{{ordered[0].passed||0}} / {{ordered[0].count||0}} 项检查通过。可查看来源核对每个步骤。</p>
 <p v-else class="notice">当前证据不足以提出候选原因。请核对业务范围和采集情况，不能据此判定已恢复。</p>
 <div class="toolbar"><span v-for="t in run.scope.targets" :key="t.id" class="tag">{{t.relation}} · {{short(t.id)}} · V{{t.revision}}</span></div>
 <template v-if="run.candidates.length">
  <h2>候选排查顺序</h2><small>以下为推断。规则分用于排序，不表示概率。</small>
  <div class="candidate" v-for="(c,i) in run.candidates" :key="c.resource_id+c.cause">
   <b>{{Number(i)+1}}　{{c.alias}} · {{short(c.resource_id)}} · {{c.cause}}</b>
   <p>支持 {{c.supports.join('、')}}　反证或缓解 {{c.against.join('、')||'暂无'}}　规则分 {{c.score}}</p>
   <small v-if="c.missing.length">{{c.missing.join(' · ')}}</small>
  </div>
 </template>
 <Reading v-if="run.assist?.model" :run="run"/>
 <Ask v-else-if="auth.user?.admin" mode="analysis" :local="run.candidates.map((c:Row)=>[c.alias,c.cause,c.check].join(' · ')).join('\n') || (run.source==='job'&&ordered[0]?.state==='succeeded'?'作业成功，请核对各步骤的检查结果。':'证据不足，请检查采集范围和时间窗口。')" :context="run.evidence.slice(0,10).map((e:Row)=>[e.evidence_id,e.alias,e.metric,e.value,e.unit,e.state,e.phase,e.direction].filter(x=>x!=null).join(' ')).join('\n')"/>
 <h2>事实与时间线</h2>
 <div v-for="e in ordered" :key="e.evidence_id" class="evidence">
  <div class="block-head"><b>{{e.evidence_id}}　{{labels[e.kind]}} · {{e.alias}} · {{categories[e.metric]||e.metric}}</b>
   <button class="link" @click="jump(e)">查看来源<ExternalLink/></button></div>
  <p v-if="e.kind==='metric'">最新 {{round(e.value)}} {{e.unit}} · 本期中位数 {{round(e.median)}} · 前期 {{round(e.previous_median)}} · {{e.count}} 个样本</p>
  <p v-else-if="e.kind==='job'||e.kind==='build'">{{phases[e.phase]}} · {{states[e.state]}}<span v-if="e.kind==='job'"> · 通过 {{e.passed||0}} / {{e.count||0}} 项</span></p>
  <p v-else>轮次 {{short(e.episode_id)}} · 触发 {{e.count}} 次 · {{e.recovered_at?'恢复于 '+stamp(e.recovered_at):'截止时未见恢复'}}</p>
  <small v-if="e.kind==='metric'">{{e.method==='mad'?'中位数绝对偏差':e.method==='threshold'?'历史不足或偏差为零，使用配置阈值':'缺少可用基线'}} {{round(e.limit)}} · 缺口 {{e.gaps||0}} 段 <span v-if="e.first_abnormal">· 越限 {{stamp(e.first_abnormal)}} 至 {{stamp(e.last_abnormal)}} · 已观察 {{e.duration_seconds||0}} 秒</span></small>
  <small>发生 {{stamp(e.occurred_at)}} · 可见 {{stamp(e.available_at)}} · 来源 {{e.source}} V{{e.version}}</small>
 </div>
 <p class="muted" v-if="!ordered.length">未取得可核验的异常观测。</p>
 <template v-if="references.length">
  <h2>参考手册</h2><small>仅供检查方法参考，不能作为本次故障的发生证据。</small>
  <button class="link" v-for="e in references" :key="e.evidence_id" @click="jump(e)"><FileText/>{{e.evidence_id}} · 文档 {{short(e.source_ref)}} V{{e.version}} · 原文第 {{e.line}} 行</button>
 </template>
 <div class="notice"><b>局限与缺失信息</b><p v-for="gap in run.missing" :key="gap">{{gap}}</p></div>
 <details><summary>调用追踪与版本</summary><small>分析 {{run.id}} · 追踪 {{run.trace_id}} · {{run.rule_version}} · 策略 V{{run.policy_version}} · {{run.duration_ms}} ms</small>
  <div class="block-head" v-for="s in run.spans" :key="s.started_at"><span>{{s.name}}</span><small>{{s.duration_ms}} ms</small></div>
 </details>
 <div class="toolbar">
  <template v-if="can('aiops.group.feedback',run.group_id)&&!voted">
   <button @click="status=true;submit()"><ThumbsUp/>有帮助</button><button @click="status=false"><ThumbsDown/>需要纠正</button>
  </template>
  <small v-if="voted">已反馈</small><span class="spacer"/><button @click="emit('again')"><History/>查看最新状态</button>
 </div>
 <form v-if="!voted&&status===false" class="stack" @submit.prevent="submit">
  <select v-model="type"><option value="missing">缺少依据</option><option value="wrong_scope">范围错误</option><option value="ranking">排序问题</option><option value="other">其他</option></select>
  <input v-model="comment" placeholder="可选纠正建议，请勿输入敏感内容" maxlength="80"><button>提交反馈</button>
 </form>
</section>
</template>
<style scoped>
.report{overflow-wrap:anywhere}.report small{display:block}.report .block-head{flex-wrap:wrap;gap:8px}
.candidate,.evidence{padding:14px 16px;border-left:3px solid var(--primary);background:var(--tint);display:grid;gap:6px;border-radius:5px}.evidence{border-left-color:var(--green)}
.lead{font-size:16px;line-height:1.8;color:var(--ink);font-weight:550}
summary{cursor:pointer;margin-bottom:8px}
</style>
