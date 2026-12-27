<script setup lang="ts">
import {ref} from 'vue'
import {KeyRound,ShieldCheck} from '@lucide/vue'
import Brand from '../components/platform/Brand.vue'
import {auth,changeInitialPassword,ApiError} from '../api/platformV1'
const emit=defineEmits(['done'])
const current=ref(''),password=ref(''),confirm=ref(''),error=ref(''),loading=ref(false)
async function submit(){
 if(loading.value)return
 error.value=''
 if(password.value.length<12){error.value='新密码至少 12 个字符';return}
 if(password.value!==confirm.value){error.value='两次输入的新密码不一致';return}
 if(password.value===current.value){error.value='新密码不能与初始密码相同';return}
 loading.value=true
 try{
  await changeInitialPassword(current.value,password.value)
  emit('done')
 }catch(e){
  error.value=e instanceof ApiError?e.message:'修改未完成，请检查网络或重新登录后重试'
 }finally{
  loading.value=false;current.value='';password.value='';confirm.value=''
 }
}
</script>
<template>
<main class="first-login">
 <form class="first-card" @submit.prevent="submit">
  <Brand/>
  <span class="eyebrow">首次登录 · 安全确认</span>
  <h1>修改初始密码</h1>
  <p class="sub">{{auth.user?.display_name||'管理员'}}，当前账号仍使用初始密码。完成修改后才能进入平台；新密码至少 12 个字符，且不能与初始密码相同。</p>
  <label>初始密码<div class="input-wrap"><KeyRound/><input required v-model="current" type="password" autocomplete="current-password" placeholder="请输入当前初始密码" maxlength="72" autofocus/></div></label>
  <label>新密码<div class="input-wrap"><KeyRound/><input required v-model="password" type="password" autocomplete="new-password" minlength="12" maxlength="72" placeholder="至少 12 个字符"/></div></label>
  <label>确认新密码<div class="input-wrap"><KeyRound/><input required v-model="confirm" type="password" autocomplete="new-password" minlength="12" maxlength="72" placeholder="再次输入新密码"/></div></label>
  <p class="error" role="alert" v-if="error">{{error}}</p>
  <button class="primary first-submit" :disabled="loading">{{loading?'正在保存…':'保存并进入'}}</button>
  <p class="secure"><ShieldCheck/> 初始密码将立即失效，旧会话会被注销</p>
 </form>
</main>
</template>
<style scoped>
.first-login{min-height:100vh;display:grid;place-items:center;padding:32px 20px;background:radial-gradient(circle at 15% 20%,#d9f7f3 0,transparent 36%),radial-gradient(circle at 85% 85%,#dceafa 0,transparent 38%),#f6f9fc;color:#172b43}
.first-card{width:min(100%,480px);padding:34px 38px 30px;border:1px solid #d9e4ee;border-radius:20px;background:#fff;box-shadow:0 22px 70px rgba(21,47,77,.13);display:flex;flex-direction:column;gap:14px}
.eyebrow{margin-top:12px;font-size:12px;font-weight:700;letter-spacing:.12em;color:#0f8a83}
h1{font-size:27px;line-height:1.25;margin:0}
.sub{margin:0 0 6px;color:#5d7187;font-size:13px;line-height:1.8}
label{display:flex;flex-direction:column;gap:6px;font-size:13px;font-weight:600;color:#35506a}
.input-wrap{display:flex;align-items:center;gap:9px;padding:0 12px;border:1px solid #cfdae5;border-radius:10px;background:#f9fbfd}
.input-wrap:focus-within{border-color:#16aaa2;box-shadow:0 0 0 3px rgba(22,170,162,.13);background:#fff}
.input-wrap svg{width:16px;height:16px;color:#8ca0b5;flex:none}
.input-wrap input{flex:1;min-width:0;padding:12px 0;border:0;outline:0;background:transparent;font:inherit;color:#172b43}
.error{margin:0;padding:10px 12px;border-radius:9px;background:#fff1f0;color:#b83a31;font-size:13px;line-height:1.6}
.first-submit{margin-top:2px;padding:13px 18px;border:0;border-radius:10px;background:linear-gradient(110deg,#0e9d9c,#246fd9);color:#fff;font:inherit;font-weight:700;cursor:pointer}
.first-submit:disabled{opacity:.6;cursor:wait}
.secure{display:flex;align-items:center;justify-content:center;gap:6px;margin:2px 0 0;color:#73889e;font-size:12px}
.secure svg{width:14px;height:14px}
@media(max-width:520px){.first-card{padding:26px 22px 24px}}
</style>
