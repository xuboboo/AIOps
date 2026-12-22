<script setup lang="ts">
import {onMounted,ref} from 'vue'
import {X} from '@lucide/vue'
import {toast} from '../../api/platformV1'
defineProps<{title:string,wide?:boolean,busy?:boolean,confirm?:string,readonly?:boolean}>()
const emit=defineEmits(['close','submit'])
const dialog=ref<HTMLDialogElement>()
onMounted(()=>dialog.value?.showModal())
</script>
<template>
<dialog ref="dialog" class="modal" :class="{wide}" @cancel.prevent="!busy&&emit('close')">
<form @submit.prevent="!busy&&emit('submit')">
 <header><h2>{{title}}</h2><button class="icon" type="button" aria-label="关闭" :disabled="busy" @click="emit('close')"><X/></button></header>
 <div class="modal-body"><slot/></div>
 <p class="warning" style="margin:0 20px 10px" v-if="toast?.kind==='error'" role="alert">{{toast.text}}<small v-if="toast.trace"> · {{toast.trace}}</small></p>
 <footer><slot name="extra"/><span class="spacer"/><button type="button" @click="emit('close')" :disabled="busy">{{readonly?'关闭':'取消'}}</button>
 <button v-if="!readonly" class="primary" :disabled="busy">{{busy?'处理中…':confirm||'保存'}}</button></footer>
</form>
</dialog>
</template>
