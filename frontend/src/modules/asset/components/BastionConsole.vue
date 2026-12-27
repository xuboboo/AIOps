<script setup lang="ts">
import {ref,watch} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import Desk from '../../bastion/components/Desk.vue'
import CommandLog from '../../bastion/components/CommandLog.vue'

const tabs=[
  {id:'access',label:'运维访问'},
  {id:'requests',label:'访问申请'},
  {id:'sessions',label:'在线会话'},
  {id:'audit',label:'会话审计'},
  {id:'commands',label:'命令记录'},
  {id:'policies',label:'访问策略'},
]
const route=useRoute(),router=useRouter()
const valid=(name:unknown)=>typeof name==='string'&&tabs.some(t=>t.id===name)
const active=ref(valid(route.query.tab)?String(route.query.tab):'access')
watch(()=>route.query.tab,t=>{if(valid(t))active.value=String(t)})
function choose(id:string){
  active.value=id
  router.replace({path:route.path,query:{...route.query,tab:id}})
}
</script>
<template>
<div class="bastion-console">
  <nav class="tabs" aria-label="运维访问导航">
    <button v-for="t in tabs" :key="t.id" type="button" class="tab" :class="{active:active===t.id}" @click="choose(t.id)">{{t.label}}</button>
  </nav>
  <CommandLog v-if="active==='commands'" :key="active"/>
  <Desk v-else :page="active" :key="active"/>
</div>
</template>
<style scoped>
.bastion-console>.tabs{display:flex;gap:4px;flex-wrap:wrap;margin:0 0 12px;border-bottom:1px solid var(--edge,#dbe4ea);padding-bottom:8px}
.bastion-console>.tab{border:0;background:transparent;color:var(--muted,#637282);padding:6px 12px;border-radius:8px;cursor:pointer;font:inherit}
.bastion-console>.tab:hover{background:var(--soft,#f1f6f8)}
.bastion-console>.tab.active{background:var(--primary,#0c7c86);color:#fff}
</style>
