<script setup lang="ts">
import {ref,onMounted,onBeforeUnmount} from 'vue'
import {useRouter} from 'vue-router'
import {Bell} from '@lucide/vue'
import {api,safe,put,stamp,auth,type Row} from '../../api/platformV1'
import Modal from './Modal.vue'
import Empty from './Empty.vue'
const router=useRouter()
const open=ref(false),count=ref(0),items=ref<Row[]>([]),page=ref(1),total=ref(0)
async function check(){
 if(!auth.user||document.hidden)return
 try{count.value=(await api('notifications?unread=1&page_size=1')).total}catch{count.value=0}
}
function show(p=1){
 safe(async()=>{
  const result=await api('notifications?page='+p)
  items.value=result.items;page.value=p;total.value=result.total;open.value=true
 })
}
function read(v:Row){
 safe(async()=>{
  await put('notifications/'+v.id,{})
  open.value=false;await check();await router.push(v.path)
 })
}
onMounted(check)
const timer=window.setInterval(check,30000)
onBeforeUnmount(()=>clearInterval(timer))
</script>
<template>
<button class="icon bell" @click="show()" aria-label="通知中心"><Bell/><b v-if="count">{{count>99?'99+':count}}</b></button>
<Modal v-if="open" title="通知中心" readonly @close="open=false">
 <Empty v-if="!items.length" title="暂无新消息"/>
 <div class="stack">
  <button type="button" class="entry" v-for="v in items" :key="v.id" @click="read(v)">
   <span><i v-if="!v.read_at"></i>{{v.reference}}　{{v.state}}</span><small>{{stamp(v.occurred_at)}}</small>
  </button>
  <div v-if="total>20" class="block-head"><button type="button" :disabled="page===1" @click="show(page-1)">上一页</button><small>{{page}} / {{Math.ceil(total/20)}}</small><button type="button" :disabled="page*20>=total" @click="show(page+1)">下一页</button></div>
 </div>
</Modal>
</template>
<style scoped>
.bell{position:relative}.bell b{position:absolute;top:-3px;right:-4px;background:var(--red);color:white;border-radius:1em;font-size:10px;padding:1px 5px}
.entry{padding:12px;display:flex;flex-wrap:wrap;justify-content:space-between;white-space:normal}
.entry i{display:inline-block;width:7px;height:7px;border-radius:50%;background:var(--primary);margin-right:8px}
</style>
