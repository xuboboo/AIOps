<script setup lang="ts">
import {short,type Row} from '../../../api/platformV1'
defineProps<{plan:Row}>()
const labels:Row={health:'服务检查',uptime:'运行时长',space:'系统盘占用'}
</script>
<template>
<div class="stack">
 <div class="block-head"><h2>{{plan.name}} · V{{plan.parameters.version}}</h2><span class="tag">{{plan.risk}} · 只读</span></div>
 <p>{{plan.program.engine==='ansible-runner-v1'?'Ansible Runner v1':'Go SSH'}} · 每批 {{plan.parameters.batch_size}} 台 · 每步 {{plan.parameters.timeout_seconds}} 秒 · 任一步骤失败后停止后续批次</p>
 <p>检查顺序　{{plan.program.checks.map((key:string)=>labels[key]).join(' → ')}}</p>
 <small>脚本 SHA-256　{{plan.script_digest}}</small>
 <div class="table-wrap"><table>
  <thead><tr><th>批次</th><th>测试资产</th><th>区域</th><th>执行账号</th><th>主机指纹</th></tr></thead>
  <tbody><tr v-for="(t,i) in plan.targets" :key="t.host.server_id"><td>{{Math.floor(Number(i)/plan.parameters.batch_size)+1}}</td>
   <td>{{t.host.address}} · {{short(t.host.server_id)}}<small>资产 V{{t.host_revision}}</small></td>
   <td>{{t.host.region}}</td><td>{{t.host.username}} · {{short(t.host.account_id)}}<small>凭据 V{{t.host.credential_version}}</small></td>
   <td><code>{{t.host.host_key}}</code></td>
  </tr></tbody>
 </table></div>
</div>
</template>
<style scoped>small,code{display:block;overflow-wrap:anywhere;white-space:normal}code{max-width:15rem}</style>
