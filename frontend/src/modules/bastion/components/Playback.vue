<script setup lang="ts">
import {ref,onMounted,onBeforeUnmount} from 'vue'
import {create,type Player} from 'asciinema-player'
import 'asciinema-player/dist/bundle/asciinema-player.css'
import Modal from '../../../components/platform/Modal.vue'
import {stamp,short,type Row} from '../../../api/platformV1'
const {info}=defineProps<{info:Row}>()
defineEmits(['close'])
const screen=ref<HTMLElement>()
let player:Player|undefined
onMounted(()=>{player=create({data:info.data,parser:'asciicast'},screen.value!,{preload:true,autoPlay:false,fit:'width',idleTimeLimit:2})})
onBeforeUnmount(()=>player?.dispose())
</script>
<template><Modal wide readonly title="会话录像" @close="$emit('close')">
<div class="stack"><div ref="screen"></div><p class="muted">摘要已校验 · {{short(info.digest)}} · 保留至 {{stamp(info.retain_until)}}</p>
<p>只回放获准操作、拦截标记及脱敏结果，已记录本次查看。</p></div></Modal></template>
