<script setup lang="ts">
import {ref} from 'vue'
import {UserRound,KeyRound,Eye,EyeOff,ArrowRight,ShieldCheck} from '@lucide/vue'
import Brand from '../components/platform/Brand.vue'
import {auth,login,ApiError} from '../api/platformV1'
const username=ref(''),password=ref(''),visible=ref(false),loading=ref(false),error=ref('')
const emit=defineEmits(['success'])
async function submit(){
  if(loading.value)return
  loading.value=true;error.value=''
  try{await login(username.value.trim(),password.value);emit('success')}
  catch(e){error.value=e instanceof ApiError?e.message:'无法连接平台，请稍后再试'}
  finally{loading.value=false;password.value=''}
}
const nodes=[[110,213],[230,151],[353,211],[474,151],[592,212],[474,275],[352,337],[230,275],[230,402],[476,403],[352,465],[110,340],[595,340]]
</script>
<template>
<main class="login">
 <section class="login-art">
  <Brand/>
  <div class="login-intro"><div class="micro"><i/> OPERATIONS PLATFORM</div>
   <h1>智能运维平台</h1><p>连接资产、监控与交付，追踪每一次操作。</p>
  </div>
  <svg v-if="!auth.site.login_background" class="network" viewBox="0 0 700 545" fill="none" aria-hidden="true">
   <defs>
    <pattern id="matrix" width="60" height="31" patternUnits="userSpaceOnUse"><path d="M0 0 60 31 M60 0 0 31" stroke="#77baf9" opacity=".14" stroke-width=".9"/></pattern>
    <linearGradient id="plate" x1="0%" y1="0%" x2="100%" y2="100%"><stop stop-color="#5bffed"/><stop offset="1" stop-color="#4184f9"/></linearGradient>
    <linearGradient id="edge" x1="0%" y1="0%" x2="100%" y2="0%"><stop stop-color="#397bc1"/><stop offset="0.5" stop-color="#29c2da"/><stop offset="1" stop-color="#274979"/></linearGradient>
    <radialGradient id="halo"><stop stop-color="#18e9da" stop-opacity=".45"/><stop offset="1" stop-color="#0bdde0" stop-opacity="0"/></radialGradient>
    <g id="slab"><path d="m-96 0 96 50 96-50v14L0 64l-96-50Z" fill="url(#edge)" stroke="#45bff0"/><path d="m-96 0 96-50 96 50L0 50Z" fill="#163761" stroke="#6aeaea" stroke-width="1.5"/></g>
   </defs>
   <path fill="url(#matrix)" d="M0 0h700v545H0Z"/>
   <g stroke="#639bdf" stroke-width="1.7" opacity=".85"><path d="m110 213 120-62 123 60 121-60 118 61-118 63 121 65-119 63-124 62-122-63-120-62 120-65-120-62Z"/>
   <path d="m230 151 244 124-122 62 124 66m-246-1 122-65-122-62 244-124m0 124-122 62" stroke="#53d9d0"/></g>
   <path d="M110 213 230 151 353 211 474 151 592 212 M230 275 110 340 230 402 352 465 476 403" stroke="#83f4e9" stroke-width="3" stroke-linecap="round" stroke-dasharray="1 9"/>
   <g v-for="([x,y],i) in nodes" :key="i" :transform="'translate('+x+' '+y+')'"><path d="m-16 0 16 8 16-8-16-8Z" fill="#0f2541" stroke="#41cbde"/><path d="m-6 0 6 3 6-3-6-3Z" fill="#99fff4"/><path d="M0-7v-30" stroke="#64aaff" stroke-dasharray="3 3"/></g>
   <ellipse cx="352" cy="278" rx="220" ry="111" fill="url(#halo)"/>
   <g transform="translate(352 253)">
    <use href="#slab" y="20"/><use href="#slab"/><use href="#slab" y="-20"/>
    <path d="m-95-20 95-50 95 50-95 50Z" fill="url(#plate)" opacity=".76"/>
    <path d="M-49-20h21l16-19 20 39 15-20h26" stroke="white" stroke-linejoin="round" stroke-width="5"/>
    <path d="M0-70v-91M-96-20v-94M96-20v-94" stroke="#48e7e5" stroke-dasharray="3 7"/>
    <circle cy="-161" r="4" fill="#6ef7e1"/>
   </g>
   <g v-for="([x,y],i) in [[110,213],[595,340],[230,402],[474,151]]" :key="'stack'+i" :transform="'translate('+x+' '+(y-11)+') scale(.43)'">
    <use href="#slab"/><use href="#slab" y="-26"/><use href="#slab" y="-52"/><path d="m-28-52 28-15 28 15-28 15Z" fill="url(#plate)"/>
   </g>
  </svg>
  <img v-else :src="auth.site.login_background" alt="" class="login-bg"/>
  <small>AI OPERATIONS &nbsp; / &nbsp; {{auth.site.company||'AIOps'}}</small>
 </section>
 <section class="login-pane">
  <form @submit.prevent="submit" class="login-form">
   <Brand class="mobile-brand"/>
   <h1>登录{{auth.site.title&&auth.site.title!=='AIOps'?' '+auth.site.title:' AIOps'}}</h1>
   <p class="sub">请使用组织账号访问运维工作台</p>
   <p v-if="auth.site.maintenance" class="warning">{{auth.site.maintenance_message}}</p>
   <label>账号<div class="input-wrap"><UserRound/><input required v-model="username" autocomplete="username" placeholder="请输入账号" maxlength="48" autofocus/></div></label>
   <label>密码<div class="input-wrap"><KeyRound/><input required v-model="password" :type="visible?'text':'password'" autocomplete="current-password" placeholder="请输入密码"/><button type="button" class="icon" @click="visible=!visible" :aria-label="visible?'隐藏密码':'显示密码'"><component :is="visible?EyeOff:Eye"/></button></div></label>
   <p class="error" role="alert" v-if="error">{{error}}</p>
   <button class="primary login-btn" :disabled="loading">{{loading?'正在验证…':'登录'}}<ArrowRight/></button>
   <div class="secure"><ShieldCheck/> 访问权限由所属组织管理</div>
  </form>
  <small>{{auth.site.copyright||'AIOps · 智能运维平台'}}</small>
 </section>
</main>
</template>
