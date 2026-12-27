<script setup lang="ts">
import {onMounted,ref} from 'vue'
import {RefreshCw,Search} from '@lucide/vue'
import {api,base,copy,query,safe,short,stamp,type Row} from '../../../api/platformV1'
import PageHeader from '../../../components/platform/PageHeader.vue'
import Empty from '../../../components/platform/Empty.vue'
import Pager from '../../../components/platform/Pager.vue'

const root=base('bastion')
const filters=ref<Row>({q:'',decision:'',actor:'',server:'',session:''})
const data=ref<Row>({items:[],total:0,page:1})
const error=ref(false)
const decision:Row={allowed:'已放行',blocked:'已阻断'}
const risk:Row={low:'低',high:'高'}

async function load(page=1){
  const ok=await safe(async()=>{data.value=await api(root+'commands?'+query({...filters.value,page,page_size:20}))})
  error.value=!ok
}
onMounted(()=>load())
</script>
<template>
<PageHeader title="命令记录" description="保留交互式 SSH 会话中提交的命令与阻断结果；原始终端流在会话审计中回放。">
  <button @click="load(data.page)"><RefreshCw/>刷新</button>
</PageHeader>
<section class="card">
  <div class="toolbar">
    <input v-model.trim="filters.q" placeholder="命令关键字" @keyup.enter="load()">
    <input v-model.trim="filters.actor" placeholder="用户 ID" @keyup.enter="load()">
    <input v-model.trim="filters.server" placeholder="资产 ID" @keyup.enter="load()">
    <input v-model.trim="filters.session" placeholder="会话 ID" @keyup.enter="load()">
    <select v-model="filters.decision" @change="load()">
      <option value="">全部结果</option>
      <option value="allowed">已放行</option>
      <option value="blocked">已阻断</option>
    </select>
    <button @click="load()"><Search/>查询</button>
  </div>
  <Empty v-if="error||!data.total" :error="error" hint="暂无命令记录"/>
  <div v-else class="table-wrap">
    <table>
      <thead><tr><th>时间</th><th>命令</th><th>结果 / 风险</th><th>用户 / 目标</th><th>会话</th></tr></thead>
      <tbody>
        <tr v-for="r in data.items" :key="r.id">
          <td>{{stamp(r.started_at)}}</td>
          <td><code class="command">{{r.command}}</code></td>
          <td><span class="tag" :class="{danger:r.decision==='blocked'}">{{decision[r.decision]||r.decision}}</span> · {{risk[r.risk]||r.risk}}<p class="muted">{{r.reason}}</p></td>
          <td>{{short(r.actor)}} / {{short(r.server_id)}} · {{short(r.account_id)}}</td>
          <td><button class="link" @click="copy(r.session_id)">{{short(r.session_id)}}</button></td>
        </tr>
      </tbody>
    </table>
  </div>
  <Pager :page="data.page" :total="data.total" :size="20" @change="load"/>
</section>
</template>
<style scoped>
.command{white-space:pre-wrap;overflow-wrap:anywhere;max-width:38rem;display:inline-block}
.danger{color:#a33}
</style>
