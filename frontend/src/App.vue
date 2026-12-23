<script setup lang="ts">
import {computed,onMounted,onUnmounted,ref,watch} from 'vue'
import {useRoute,useRouter} from 'vue-router'
import {LayoutDashboard,MonitorCog,BookOpenText,FolderGit2,Bot,PanelsTopLeft,ScrollText,Activity,Server,Shield,Terminal,Settings2,Building2,Unplug,ShieldCheck,SlidersHorizontal,ChevronsUpDown,LogOut,PanelLeftClose,PanelLeftOpen,CheckCircle2,AlertCircle,X,ChevronRight,UserRound,Menu,Search,Command,KeyRound} from '@lucide/vue'
import {guides} from './modules/guide'
import Brand from './components/platform/Brand.vue'
import Modal from './components/platform/Modal.vue'
import {auth,bootstrap,logout,safe,sync,toast} from './api/platformV1'
import Inbox from './components/platform/Inbox.vue'
import Login from './platform/Login.vue'
const route=useRoute(),router=useRouter()
const collapsed=ref(false),mobileOpen=ref(false),menu=ref(false),searchOpen=ref(false),q=ref('')
const icons:Record<string,any>={asset:Server,observability:Activity,automation:MonitorCog,delivery:FolderGit2,alert:PanelsTopLeft,aiops:Bot,knowledge:BookOpenText,itsm:ScrollText,bastion:Terminal}
const settings=[
 {url:'/settings',label:'通用设置',icon:Settings2},{url:'/org/company',label:'组织管理',icon:Building2},
 {url:'/connections',label:'连接管理',icon:Unplug},{url:'/security',label:'安全与审计',icon:ShieldCheck},
 {url:'/system',label:'系统管理',icon:SlidersHorizontal}
]
const entries=computed(()=>auth.nav.map(n=>({url:'/'+n.module+'/'+n.path,label:n.module_label,icon:icons[n.module]||Shield})).filter((entry,i,all)=>all.findIndex(e=>e.label===entry.label)===i))
const links=computed(()=>[
 {url:'/',label:'工作台',icon:LayoutDashboard},
 ...auth.nav.map(n=>({url:'/'+n.module+'/'+n.path,label:n.module_label+' · '+n.label,icon:icons[n.module]||Shield})),
 ...(auth.user?.admin?settings:[]),
 {url:'/profile',label:'个人资料',icon:UserRound}
].filter(it=>it.label.toLowerCase().includes(q.value.toLowerCase())))
const current=computed(()=>auth.nav.find(n=>'/'+n.module+'/'+n.path===route.path))
const active=computed(()=>current.value?.module_label||route.meta.label)
const allowed=computed(()=>!!auth.user && (!route.meta.admin||auth.user.admin) && (!route.meta.business||!!current.value))
const pages=computed(()=>auth.nav.filter(n=>n.module===current.value?.module))
function close(){mobileOpen.value=false;menu.value=false;searchOpen.value=false;q.value=''}
function navigate(url:string){close();router.push(url)}
async function check(){
 if(!auth.user||document.hidden)return
 await safe(sync)
 if(!allowed.value)await router.replace('/')
}
function key(e:KeyboardEvent){
 if(e.key==='Escape')close()
 if(auth.user&&e.key.toLowerCase()==='k'&&(e.ctrlKey||e.metaKey)){e.preventDefault();searchOpen.value=true}
}
watch(()=>route.fullPath,close)
let timer=0
onMounted(async()=>{
 await bootstrap()
 if(auth.user&&!allowed.value)router.replace('/')
 window.addEventListener('keydown',key)
 document.addEventListener('visibilitychange',check)
 timer=window.setInterval(check,30000)
})
onUnmounted(()=>{window.removeEventListener('keydown',key);document.removeEventListener('visibilitychange',check);clearInterval(timer)})
</script>
<template>
<div v-if="auth.checking" class="loading">正在连接 AIOps…</div>
<Login v-else-if="!auth.user" @success="router.replace(allowed?route.fullPath:'/')"/>
<div class="shell" v-else :class="{collapsed,expanded:mobileOpen}" @click="menu=false">
 <div class="shade" @click="close"></div>
 <aside class="sidebar">
  <router-link class="brand-line" to="/"><Brand/><button class="icon mobile" aria-label="关闭导航" @click.prevent="close"><X/></button></router-link>
  <nav>
   <router-link to="/" class="nav-link" title="工作台"><LayoutDashboard/><span>工作台</span></router-link>
   <template v-if="entries.length"><div class="nav-section">业务模块</div>
   <router-link v-for="entry in entries" :key="entry.url" :to="entry.url" :title="entry.label" class="nav-link" :class="{active:current?.module_label===entry.label}"><component :is="entry.icon"/><span>{{entry.label}}</span></router-link></template>
   <template v-if="auth.user.admin">
    <template v-if="!entries.length"><div class="nav-section">业务模块</div>
     <router-link to="/system?open=all" class="nav-link" title="开通业务入口"><KeyRound/><span>开通业务入口</span></router-link></template>
    <div class="nav-section">平台设置</div>
    <router-link v-for="section in settings" :key="section.url" class="nav-link" :title="section.label" :to="section.url" :class="{active:section.url.includes('/org/')&&route.path.startsWith('/org/')}"><component :is="section.icon"/><span>{{section.label}}</span></router-link>
   </template>
  </nav>
  <div class="user-block">
   <div class="popover" v-if="menu">
    <button @click="navigate('/profile')"><UserRound/>个人资料与偏好</button>
    <button @click="navigate('/profile?tab=tokens')"><KeyRound/>个人令牌</button>
    <button @click="safe(logout)"><LogOut/>退出登录</button>
   </div>
   <button class="account" @click.stop="menu=!menu" title="账号菜单"><b>{{auth.user.display_name[0]}}</b><span><strong>{{auth.user.display_name}}</strong><small>{{auth.user.username}}</small></span><ChevronsUpDown/></button>
  </div>
 </aside>
 <main class="workspace">
  <header class="topbar">
   <button class="icon desktop" @click="collapsed=!collapsed" aria-label="切换导航"><component :is="collapsed?PanelLeftOpen:PanelLeftClose"/></button>
   <button class="icon mobile" aria-label="打开导航" @click="mobileOpen=true"><Menu/></button>
   <span class="separator"></span>
   <span class="org-label"><Building2/>{{auth.user.company.name}}</span><ChevronRight class="crumb"/><strong>{{active}}</strong>
   <span class="spacer"></span>
   <button class="quick" @click="searchOpen=true" aria-label="查找页面"><Search/><span>查找页面</span><kbd><Command/> K</kbd></button>
   <Inbox/>
   <button class="avatar" aria-label="个人资料" @click="navigate('/profile')">{{auth.user.display_name[0]}}</button>
  </header>
  <div class="content">
   <p v-if="auth.user.settings.body.maintenance" class="warning">维护模式已开启，普通用户暂时无法访问</p>
   <nav v-if="pages.length>1" class="tabs"><router-link v-for="p in pages" :key="p.path" :to="'/'+p.module+'/'+p.path">{{p.label}}</router-link></nav>
   <details v-if="current&&guides[current.module]" :key="current.module" class="module-help">
    <summary>如何使用{{current.module_label}} · {{guides[current.module].first}}</summary>
    <ol><li v-for="step in guides[current.module].steps" :key="step">{{step}}</li></ol>
    <router-link v-if="auth.user.admin" to="/org/roles?tab=grants">按组和资源管理权限</router-link>
   </details>
   <router-view v-if="allowed" :key="route.path"/>
  </div>
 </main>
 <Modal v-if="searchOpen" title="查找页面" readonly @close="close">
  <input placeholder="输入页面名称" autofocus v-model="q" @keydown.enter.prevent="links[0]&&navigate(links[0].url)"/>
  <div class="search-results"><button v-for="l in links" :key="l.url" @click="navigate(l.url)" type="button"><component :is="l.icon"/>{{l.label}}<span class="spacer"/><ChevronRight/></button><p v-if="!links.length">没有匹配的页面</p></div>
 </Modal>
</div>
<div v-if="toast" class="toast" :class="toast.kind" role="status"><component :is="toast.kind==='ok'?CheckCircle2:AlertCircle"/><span>{{toast.text}}<small v-if="toast.trace">请求编号 {{toast.trace}}</small></span><button class="icon" @click="toast=null" aria-label="收起通知"><X/></button></div>
</template>
<style scoped>
.module-help{margin:0 0 16px;font-size:13px;color:var(--muted);line-height:1.8}
.module-help summary{cursor:pointer;color:var(--primary);width:fit-content}
.module-help[open]{padding:13px 18px;background:var(--paper);border:1px solid var(--edge);border-radius:10px}
.module-help ol{padding-left:20px;margin:6px 0}
</style>
