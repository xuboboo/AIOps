<script setup lang="ts">
import {ChevronLeft,ChevronRight} from '@lucide/vue'
defineProps<{total:number,page:number,size:number}>()
const emit=defineEmits<{change:[page:number]}>()
</script>
<template>
<footer class="pager"><span>共 {{total}} 条</span><span class="spacer"/><button class="icon" :disabled="page<=1" aria-label="上一页" @click="emit('change',page-1)"><ChevronLeft/></button>
<b>{{page}}</b><span>/ {{Math.max(1,Math.ceil(total/size))}}</span>
<button class="icon" :disabled="page*size>=total" aria-label="下一页" @click="emit('change',page+1)"><ChevronRight/></button></footer>
</template>
