<script setup lang="ts">
import {computed,ref} from 'vue'
import {stamp,type Row} from '../../../api/platformV1'
const props=defineProps<{data:Row}>()
const chosen=ref<Row>()
const range=computed(()=>{
 const s=props.data.summary
 const min=s.min,max=s.max
 const margin=Math.max((max-min)*.12,0.01)
 return {lo:Math.max(min-margin,0),hi:max+margin}
})
const num=(s:number)=>Number(s.toFixed(3)).toLocaleString()
const xs=(s:string)=>new Date(s).getTime()
const x=(t:string)=>50+690*(xs(t)-xs(props.data.from))/(xs(props.data.until)-xs(props.data.from))
const y=(n:number)=>20+172*(range.value.hi-n)/(range.value.hi-range.value.lo)
const points=computed(()=>{
 const samples=props.data.samples as Row[]
 return samples.map((s,i)=>((!i||xs(s.at)-xs(samples[i-1].at)>props.data.interval_seconds*1500)?'M':'L')+x(s.at)+' '+y(s.value)).join(' ')
})
function hover(e:PointerEvent){
 const rect=(e.currentTarget as SVGElement).getBoundingClientRect()
 const pos=760*(e.clientX-rect.left)/rect.width
 let d=Infinity
 for(const sample of props.data.samples){const gap=Math.abs(x(sample.at)-pos);if(gap<d){d=gap;chosen.value=sample}}
}
</script>
<template>
<div class="stack">
 <svg viewBox="0 0 760 224" role="img" aria-label="指标时间趋势，断采区间留空" @pointermove="hover" @pointerleave="chosen=undefined">
  <g v-for="k in [0,.25,.5,.75,1]" :key="k"><line x1="50" x2="740" :y1="20+172*k" :y2="20+172*k" stroke="var(--edge)"/><text x="45" text-anchor="end" :y="24+172*k">{{num(range.hi-(range.hi-range.lo)*k)}}</text></g>
  <rect v-for="(g,i) in data.gaps" :key="i" :x="x(g.from)" y="20" :width="Math.max(0,x(g.until)-x(g.from))" height="172" fill="var(--muted)" opacity=".09"/>
  <path :d="points" fill="none" stroke="var(--primary)" stroke-linejoin="round" stroke-width="2.6"/>
  <g v-if="data.samples.length<=200"><circle v-for="v in data.samples" :key="v.at" :cx="x(v.at)" :cy="y(v.value)" r="3" fill="var(--primary)"/></g>
  <g v-if="chosen"><line :x1="x(chosen.at)" :x2="x(chosen.at)" y1="20" y2="192" stroke="var(--green)" stroke-dasharray="4 4"/><circle :cx="x(chosen.at)" :cy="y(chosen.value)" r="5" fill="var(--green)"/></g>
  <text x="50" y="215">{{stamp(data.from)}}</text><text x="740" y="215" text-anchor="end">{{stamp(data.until)}}</text>
 </svg>
 <p class="notice" v-if="chosen">{{num(chosen.value)}} {{data.unit}} · 采样于 {{stamp(chosen.at)}} · 可见于 {{stamp(chosen.available_at)}}</p>
 <div class="block-head"><span>最新 {{num(data.summary.last)}} {{data.unit}}</span><span>平均 {{num(data.summary.mean)}}</span><span>范围 {{num(data.summary.min)}} – {{num(data.summary.max)}}</span><span>{{data.samples.length}} 个样本</span></div>
 <small>采样间隔 {{data.interval_seconds}} 秒 · 缺口 {{data.gaps.length}} 段 · 灰色为无采样区间</small>
</div>
</template>
<style scoped>
svg{width:100%!important;height:auto!important;display:block;overflow:visible}
text{font:11px system-ui;fill:var(--muted)}
.block-head{gap:10px;flex-wrap:wrap}
</style>
