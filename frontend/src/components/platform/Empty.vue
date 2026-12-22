<script setup lang="ts">
import {Inbox,CloudOff} from '@lucide/vue'
defineProps<{error?:boolean,title?:string,hint?:string}>()
</script>
<template>
<div class="empty"><component :is="error?CloudOff:Inbox"/><strong>{{title||(error?'数据不可用':'暂无记录')}}</strong><span v-if="hint">{{hint}}</span><slot/></div>
</template>
