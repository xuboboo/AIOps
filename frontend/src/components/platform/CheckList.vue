<script setup lang="ts">
import {computed,ref} from 'vue'
const props=defineProps<{items:{id:string,name:string,sub?:string}[],title?:string}>()
const model=defineModel<string[]>({required:true})
const term=ref('')
const visible=computed(()=>props.items.filter(v=>(v.name+' '+(v.sub||'')).toLowerCase().includes(term.value.trim().toLowerCase())))
</script>
<template>
<section class="choices">
 <header><b>{{title||'选择'}}</b><small>已选 {{model.length}}</small><span class="spacer"/><button type="button" class="link" @click="model=[]">清空</button></header>
 <input type="search" v-if="items.length>7" v-model="term" placeholder="按名称筛选"/>
 <div><label class="check" v-for="item in visible" :key="item.id"><input type="checkbox" :value="item.id" v-model="model"/><span>{{item.name}}<small v-if="item.sub">{{item.sub}}</small></span></label>
 <p class="muted" v-if="!visible.length">暂无可选项</p></div>
</section>
</template>
<style scoped>
.choices{min-width:0;border:1px solid var(--edge);border-radius:9px;padding:13px}
header{display:flex;gap:8px;align-items:center;margin-bottom:8px}header small{font-size:12px}
.choices>div{overflow:auto;max-height:215px;display:grid;gap:5px;margin-top:8px}
label{padding:4px 3px;overflow-wrap:anywhere}label:hover{background:var(--tint)}small{display:block;font-size:11px}
</style>
